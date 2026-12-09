package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/kubepilot/kubepilot/internal/providers"
)

// ReconcileExposureDNS is the provider boundary used by the DNS worker. Tests
// run the same contract with FakeDNS; production must inject a non-simulator
// provider such as AliDNS.
func (s *Store) ReconcileExposureDNS(ctx context.Context, exposureID string, provider providers.DNSProvider, gatewayTarget string) (ExposureStatus, error) {
	if validateID(exposureID) != nil || provider == nil || len(gatewayTarget) > 253 || !fqdnPattern.MatchString(gatewayTarget) {
		return ExposureStatus{}, ErrInvalidInput
	}
	var fqdn string
	err := s.DB.QueryRow(ctx, `SELECT db.fqdn FROM exposures e JOIN domain_bindings db ON db.exposure_id=e.id WHERE e.id=$1 AND e.type='public' AND e.status='gateway_ready' AND db.gateway_status='ready' AND db.backend_status='ready'`, exposureID).Scan(&fqdn)
	if errors.Is(err, pgx.ErrNoRows) {
		return ExposureStatus{}, fmt.Errorf("%w: Gateway and Backend must be ready before DNS", ErrConflict)
	}
	if err != nil {
		return ExposureStatus{}, err
	}
	record := providers.DNSRecord{Name: fqdn, Type: "CNAME", Value: gatewayTarget, TTL: 60}
	if err = provider.Upsert(ctx, record); err != nil {
		_, _ = s.DB.Exec(ctx, `UPDATE domain_bindings SET dns_status='failed',diagnostics=diagnostics||'{"dns":{"code":"DNS_UPSERT_FAILED"}}'::jsonb,updated_at=now(),resource_version=resource_version+1 WHERE exposure_id=$1`, exposureID)
		return ExposureStatus{}, err
	}
	records, err := provider.Lookup(ctx, fqdn, "CNAME")
	if err != nil || len(records) != 1 || records[0].Value != gatewayTarget {
		_, _ = s.DB.Exec(ctx, `UPDATE domain_bindings SET dns_status='failed',diagnostics=diagnostics||'{"dns":{"code":"DNS_VERIFICATION_FAILED"}}'::jsonb,updated_at=now(),resource_version=resource_version+1 WHERE exposure_id=$1`, exposureID)
		return ExposureStatus{}, fmt.Errorf("DNS record verification failed")
	}
	diagnostic, _ := json.Marshal(map[string]any{"dns": map[string]any{"record_type": "CNAME", "verified": true}})
	if _, err = s.DB.Exec(ctx, `UPDATE domain_bindings SET dns_status='ready',diagnostics=diagnostics||$2::jsonb,updated_at=now(),resource_version=resource_version+1 WHERE exposure_id=$1`, exposureID, diagnostic); err != nil {
		return ExposureStatus{}, err
	}
	if _, err = s.DB.Exec(ctx, `WITH activated AS (UPDATE domain_bindings SET status='active',updated_at=now(),resource_version=resource_version+1 WHERE exposure_id=$1 AND gateway_status='ready' AND backend_status='ready' AND tls_status IN ('ready','not_applicable') RETURNING exposure_id) UPDATE exposures SET status='active',updated_at=now(),resource_version=resource_version+1 WHERE id IN (SELECT exposure_id FROM activated)`, exposureID); err != nil {
		return ExposureStatus{}, err
	}
	payload, _ := json.Marshal(map[string]any{"fqdn": fqdn, "record_type": "CNAME", "verified": true})
	if _, err = s.DB.Exec(ctx, `INSERT INTO outbox_events(event_id,aggregate_type,aggregate_id,event_type,payload) VALUES($1,'exposure',$2,'exposure.dns_ready.v1',$3)`, uuid.NewString(), exposureID, payload); err != nil {
		return ExposureStatus{}, err
	}
	// The worker has already resolved tenant ownership above; this internal
	// projection deliberately bypasses end-user RBAC while retaining tenant
	// scoping in GetExposureStatus for external reads.
	var status ExposureStatus
	err = s.DB.QueryRow(ctx, `SELECT e.id,e.application_id,e.environment_id,e.type,e.protocol,e.service_port,e.status,e.resource_version,COALESCE(e.operation_id::text,''),
		db.id,db.exposure_id,db.fqdn,db.domain_type,db.ownership_status,COALESCE(db.verification_record_name,''),db.verified_at,db.status,db.dns_status,db.tls_status,db.gateway_status,db.backend_status,COALESCE(db.service_name,''),COALESCE(db.route_name,''),COALESCE(db.certificate_name,''),db.last_reconciled_at,db.diagnostics,db.resource_version
		FROM exposures e JOIN domain_bindings db ON db.exposure_id=e.id WHERE e.id=$1`, exposureID).
		Scan(&status.Exposure.ID, &status.Exposure.ApplicationID, &status.Exposure.EnvironmentID, &status.Exposure.Type, &status.Exposure.Protocol, &status.Exposure.ServicePort, &status.Exposure.Status, &status.Exposure.ResourceVersion, &status.OperationID,
			&status.Domain.ID, &status.Domain.ExposureID, &status.Domain.FQDN, &status.Domain.DomainType, &status.Domain.OwnershipStatus, &status.Domain.VerificationName, &status.Domain.VerifiedAt, &status.Domain.Status, &status.Domain.DNSStatus, &status.Domain.TLSStatus, &status.Domain.GatewayStatus, &status.Domain.BackendStatus, &status.Domain.ServiceName, &status.Domain.RouteName, &status.Domain.CertificateName, &status.Domain.LastReconciledAt, &status.Domain.Diagnostics, &status.Domain.ResourceVersion)
	return status, err
}
