package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/kubepilot/kubepilot/internal/providers"
)

type ExposureDNSWork struct {
	ExposureID string
	FQDN       string
	WorkerID   string
	Generation int64
	Attempts   int
}

func (s *Store) ClaimNextExposureDNS(ctx context.Context, workerID string, leaseTTL time.Duration) (ExposureDNSWork, bool, error) {
	if workerID == "" || leaseTTL <= 0 {
		return ExposureDNSWork{}, false, ErrInvalidInput
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return ExposureDNSWork{}, false, err
	}
	defer tx.Rollback(ctx)
	var item ExposureDNSWork
	err = tx.QueryRow(ctx, `WITH candidate AS (
		SELECT e.id FROM exposures e JOIN domain_bindings db ON db.exposure_id=e.id
		WHERE e.status='gateway_ready' AND db.ownership_status='verified' AND db.gateway_status='ready' AND db.backend_status='ready'
		AND db.tls_status IN ('ready','not_applicable') AND db.dns_status IN ('pending','failed')
		AND (e.dns_next_attempt_at IS NULL OR e.dns_next_attempt_at<=now())
		AND (e.dns_worker_lease_expires_at IS NULL OR e.dns_worker_lease_expires_at<=now())
		ORDER BY e.updated_at FOR UPDATE OF e SKIP LOCKED LIMIT 1)
		UPDATE exposures e SET dns_worker_owner=$1,dns_worker_lease_expires_at=now()+$2::interval,dns_worker_generation=dns_worker_generation+1,dns_attempts=dns_attempts+1,updated_at=now()
		FROM candidate,domain_bindings db WHERE e.id=candidate.id AND db.exposure_id=e.id
		RETURNING e.id,db.fqdn,e.dns_worker_generation,e.dns_attempts`, workerID, leaseTTL.String()).Scan(&item.ExposureID, &item.FQDN, &item.Generation, &item.Attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return ExposureDNSWork{}, false, tx.Commit(ctx)
	}
	if err != nil {
		return ExposureDNSWork{}, false, err
	}
	item.WorkerID = workerID
	return item, true, tx.Commit(ctx)
}

func (s *Store) ReconcileExposureDNSWork(ctx context.Context, item ExposureDNSWork, provider providers.DNSProvider, gatewayTarget string) error {
	if validateID(item.ExposureID) != nil || item.WorkerID == "" || item.Generation < 1 || provider == nil || !fqdnPattern.MatchString(gatewayTarget) {
		return ErrInvalidInput
	}
	var current bool
	if err := s.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM exposures WHERE id=$1 AND dns_worker_owner=$2 AND dns_worker_generation=$3 AND dns_worker_lease_expires_at>now())`, item.ExposureID, item.WorkerID, item.Generation).Scan(&current); err != nil {
		return err
	}
	if !current {
		return ErrReleaseLease
	}
	record := providers.DNSRecord{Name: item.FQDN, Type: "CNAME", Value: gatewayTarget, TTL: 60}
	if err := provider.Upsert(ctx, record); err != nil {
		return s.failExposureDNSWork(ctx, item, "DNS_UPSERT_FAILED", err)
	}
	records, err := provider.Lookup(ctx, item.FQDN, "CNAME")
	if err != nil || len(records) != 1 || records[0].Value != gatewayTarget {
		return s.failExposureDNSWork(ctx, item, "DNS_VERIFICATION_FAILED", fmt.Errorf("DNS record verification failed"))
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	result, err := tx.Exec(ctx, `UPDATE exposures SET status='active',dns_worker_owner=NULL,dns_worker_lease_expires_at=NULL,dns_next_attempt_at=NULL,updated_at=now(),resource_version=resource_version+1 WHERE id=$1 AND dns_worker_owner=$2 AND dns_worker_generation=$3 AND dns_worker_lease_expires_at>now()`, item.ExposureID, item.WorkerID, item.Generation)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrReleaseLease
	}
	diagnostic, _ := json.Marshal(map[string]any{"dns": map[string]any{"status": "ready", "record_type": "CNAME", "verified": true}})
	if _, err = tx.Exec(ctx, `UPDATE domain_bindings SET status='active',dns_status='ready',diagnostics=diagnostics||$2::jsonb,updated_at=now(),resource_version=resource_version+1 WHERE exposure_id=$1`, item.ExposureID, diagnostic); err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"fqdn": item.FQDN, "record_type": "CNAME", "verified": true})
	if _, err = tx.Exec(ctx, `INSERT INTO outbox_events(event_id,aggregate_type,aggregate_id,event_type,payload) VALUES($1,'exposure',$2,'exposure.dns_ready.v1',$3)`, uuid.NewString(), item.ExposureID, payload); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) failExposureDNSWork(ctx context.Context, item ExposureDNSWork, code string, cause error) error {
	delay := time.Duration(min(item.Attempts, 6)*10) * time.Second
	result, err := s.DB.Exec(ctx, `UPDATE exposures SET dns_worker_owner=NULL,dns_worker_lease_expires_at=NULL,dns_next_attempt_at=now()+$4::interval,updated_at=now() WHERE id=$1 AND dns_worker_owner=$2 AND dns_worker_generation=$3`, item.ExposureID, item.WorkerID, item.Generation, delay.String())
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrReleaseLease
	}
	_, _ = s.DB.Exec(ctx, `UPDATE domain_bindings SET dns_status='failed',diagnostics=diagnostics||jsonb_build_object('dns',jsonb_build_object('status','failed','code',$2::text)),updated_at=now(),resource_version=resource_version+1 WHERE exposure_id=$1`, item.ExposureID, code)
	return cause
}
