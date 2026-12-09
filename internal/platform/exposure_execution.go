package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/kubepilot/kubepilot/internal/identity"
)

var fqdnPattern = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

type ExposureStatus struct {
	Exposure    Exposure      `json:"exposure"`
	Domain      DomainBinding `json:"domain"`
	OperationID string        `json:"operation_id,omitempty"`
}

type ExposureSubmission struct {
	Exposure  Exposure      `json:"exposure"`
	Domain    DomainBinding `json:"domain"`
	Operation Operation     `json:"operation"`
}

func (s *Store) PublishExposure(ctx context.Context, principal identity.Principal, exposureID string, cmd Command) (ExposureSubmission, error) {
	if err := s.requireAllowed(ctx, principal, "exposure", "manage"); err != nil {
		return ExposureSubmission{}, err
	}
	if validateID(exposureID) != nil {
		return ExposureSubmission{}, ErrInvalidInput
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return ExposureSubmission{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, principal, "exposure.publish:"+exposureID, cmd)
	if err != nil {
		return ExposureSubmission{}, err
	}
	if replay != nil {
		var submission ExposureSubmission
		if err = json.Unmarshal(replay, &submission); err != nil {
			return ExposureSubmission{}, err
		}
		return submission, nil
	}

	var submission ExposureSubmission
	var applicationSlug, environmentID, clusterID, agentID string
	err = tx.QueryRow(ctx, `SELECT e.id,e.application_id,e.environment_id,e.type,e.protocol,e.service_port,e.status,e.resource_version,
		db.id,db.exposure_id,db.fqdn,db.domain_type,db.ownership_status,COALESCE(db.verification_record_name,''),db.verified_at,db.status,db.dns_status,db.tls_status,db.gateway_status,db.backend_status,
		COALESCE(db.service_name,''),COALESCE(db.route_name,''),db.diagnostics,db.resource_version,
		a.slug,r.environment_id,pt.cluster_id,c.agent_id
		FROM exposures e JOIN domain_bindings db ON db.exposure_id=e.id
		JOIN applications a ON a.id=e.application_id AND a.tenant_id=e.tenant_id
		JOIN LATERAL (SELECT release.* FROM releases release JOIN placement_reservations reservation ON reservation.id=release.reservation_id AND reservation.status='committed'
			WHERE release.tenant_id=e.tenant_id AND release.application_id=e.application_id AND release.environment_id=e.environment_id
			AND release.status IN ('observing','succeeded','paused') ORDER BY release.revision DESC LIMIT 1) r ON true
		JOIN placement_reservations pr ON pr.id=r.reservation_id JOIN placement_targets pt ON pt.id=pr.target_id
		JOIN clusters c ON c.id=pt.cluster_id AND c.status='ready' AND COALESCE(c.agent_id,'')<>''
		WHERE e.id=$1 AND e.tenant_id=$2 FOR UPDATE OF e,db`, exposureID, principal.TenantID).
		Scan(&submission.Exposure.ID, &submission.Exposure.ApplicationID, &submission.Exposure.EnvironmentID, &submission.Exposure.Type, &submission.Exposure.Protocol, &submission.Exposure.ServicePort, &submission.Exposure.Status, &submission.Exposure.ResourceVersion,
			&submission.Domain.ID, &submission.Domain.ExposureID, &submission.Domain.FQDN, &submission.Domain.DomainType, &submission.Domain.OwnershipStatus, &submission.Domain.VerificationName, &submission.Domain.VerifiedAt, &submission.Domain.Status, &submission.Domain.DNSStatus, &submission.Domain.TLSStatus, &submission.Domain.GatewayStatus, &submission.Domain.BackendStatus,
			&submission.Domain.ServiceName, &submission.Domain.RouteName, &submission.Domain.Diagnostics, &submission.Domain.ResourceVersion,
			&applicationSlug, &environmentID, &clusterID, &agentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ExposureSubmission{}, fmt.Errorf("%w: exposure requires a domain and an active release on a connected cluster", ErrConflict)
	}
	if err != nil {
		return ExposureSubmission{}, err
	}
	if submission.Exposure.Type != "public" || (submission.Exposure.Protocol != "http" && submission.Exposure.Protocol != "https") || len(submission.Domain.FQDN) > 253 || !fqdnPattern.MatchString(submission.Domain.FQDN) {
		return ExposureSubmission{}, fmt.Errorf("%w: public HTTP exposure requires a valid FQDN", ErrInvalidInput)
	}
	if submission.Domain.OwnershipStatus != "verified" {
		return ExposureSubmission{}, fmt.Errorf("%w: custom domain ownership must be verified before publishing", ErrConflict)
	}
	if submission.Exposure.Status != "draft" && submission.Exposure.Status != "failed" && submission.Exposure.Status != "reconciling" && submission.Exposure.Status != "gateway_ready" {
		return ExposureSubmission{}, fmt.Errorf("%w: exposure is already publishing or active", ErrConflict)
	}

	serviceName := boundedKubernetesName(applicationSlug + "-svc")
	routeName := boundedKubernetesName(applicationSlug + "-route")
	certificateName := ""
	if submission.Exposure.Protocol == "https" {
		certificateName = boundedKubernetesName(applicationSlug + "-cert")
	}
	namespace := "kupilot-" + environmentID[:8]
	payload, _ := json.Marshal(map[string]any{
		"exposure_id": exposureID, "application_id": submission.Exposure.ApplicationID,
		"service_name": serviceName, "route_name": routeName, "fqdn": submission.Domain.FQDN,
		"service_port": submission.Exposure.ServicePort, "protocol": submission.Exposure.Protocol,
		"gateway_name": "kupilot-shared", "gateway_namespace": "kupilot-system", "gateway_section": submission.Exposure.Protocol,
		"certificate_name": certificateName, "issuer_name": "kupilot-dns01", "issuer_kind": "ClusterIssuer",
	})
	commandID, operationID := uuid.NewString(), uuid.NewString()
	deadline := time.Now().UTC().Add(10 * time.Minute)
	cmd.OperationID = &operationID
	err = tx.QueryRow(ctx, `INSERT INTO operations(id,tenant_id,actor_id,request_id,resource_type,resource_id,operation_type,status,progress,idempotency_key,request_hash)
		VALUES($1,$2,$3,$4,'exposure',$5,'exposure.publish','pending',0,$6,$7)
		RETURNING id,resource_type,resource_id,operation_type,status,progress,result,error,created_at,updated_at,idempotency_key`, operationID, principal.TenantID, principal.UserID, cmd.RequestID, exposureID, cmd.IdempotencyKey, cmd.RequestHash).
		Scan(&submission.Operation.ID, &submission.Operation.ResourceType, &submission.Operation.ResourceID, &submission.Operation.OperationType, &submission.Operation.Status, &submission.Operation.Progress, &submission.Operation.Result, &submission.Operation.Error, &submission.Operation.CreatedAt, &submission.Operation.UpdatedAt, &submission.Operation.IdempotencyKey)
	if err != nil {
		return ExposureSubmission{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO operation_events(operation_id,sequence,status,progress,message) VALUES($1,1,'pending',0,'Exposure Gateway command queued')`, operationID); err != nil {
		return ExposureSubmission{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO agent_commands(id,tenant_id,cluster_id,agent_id,operation_id,requested_by,type,namespace,payload,deadline)
		VALUES($1,$2,$3,$4,$5,$6,'apply_exposure.v1',$7,$8,$9)`, commandID, principal.TenantID, clusterID, agentID, operationID, principal.UserID, namespace, payload, deadline); err != nil {
		return ExposureSubmission{}, err
	}
	if submission.Exposure.Protocol == "https" {
		if _, err = tx.Exec(ctx, `INSERT INTO certificates(id,domain_binding_id,issuer,secret_ref,status) VALUES($1,$2,'ClusterIssuer/kupilot-dns01',$3,'pending')
			ON CONFLICT(domain_binding_id) DO UPDATE SET issuer=EXCLUDED.issuer,secret_ref=EXCLUDED.secret_ref,status=CASE WHEN certificates.status='ready' THEN certificates.status ELSE 'pending' END,updated_at=now()`, uuid.NewString(), submission.Domain.ID, "k8s://"+namespace+"/"+certificateName+"-tls"); err != nil {
			return ExposureSubmission{}, err
		}
	}
	err = tx.QueryRow(ctx, `UPDATE exposures SET status='provisioning',command_id=$1,operation_id=$2,failure_code=NULL,failure_message=NULL,updated_at=now(),resource_version=resource_version+1 WHERE id=$3
		RETURNING status,resource_version`, commandID, operationID, exposureID).Scan(&submission.Exposure.Status, &submission.Exposure.ResourceVersion)
	if err != nil {
		return ExposureSubmission{}, err
	}
	err = tx.QueryRow(ctx, `UPDATE domain_bindings SET status='provisioning',gateway_status='provisioning',backend_status='provisioning',tls_status=CASE WHEN $3<>'' THEN 'provisioning' ELSE tls_status END,service_name=$1,route_name=$2,certificate_name=NULLIF($3,''),diagnostics='{}',updated_at=now(),resource_version=resource_version+1 WHERE id=$4
		RETURNING status,gateway_status,backend_status,tls_status,service_name,route_name,COALESCE(certificate_name,''),diagnostics,resource_version`, serviceName, routeName, certificateName, submission.Domain.ID).
		Scan(&submission.Domain.Status, &submission.Domain.GatewayStatus, &submission.Domain.BackendStatus, &submission.Domain.TLSStatus, &submission.Domain.ServiceName, &submission.Domain.RouteName, &submission.Domain.CertificateName, &submission.Domain.Diagnostics, &submission.Domain.ResourceVersion)
	if err != nil {
		return ExposureSubmission{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, principal, "exposure.publish", "exposure", exposureID, cmd, map[string]any{"fqdn": submission.Domain.FQDN, "operation_id": operationID}); err != nil {
		return ExposureSubmission{}, err
	}
	if err = completeIdempotency(ctx, tx, principal, "exposure.publish:"+exposureID, cmd, 202, exposureID, submission); err != nil {
		return ExposureSubmission{}, err
	}
	return submission, tx.Commit(ctx)
}

func (s *Store) GetExposureStatus(ctx context.Context, principal identity.Principal, exposureID string) (ExposureStatus, error) {
	if err := s.requireAllowed(ctx, principal, "exposure", "read"); err != nil {
		return ExposureStatus{}, err
	}
	if validateID(exposureID) != nil {
		return ExposureStatus{}, ErrInvalidInput
	}
	var status ExposureStatus
	err := s.DB.QueryRow(ctx, `SELECT e.id,e.application_id,e.environment_id,e.type,e.protocol,e.service_port,e.status,e.resource_version,COALESCE(e.operation_id::text,''),
		db.id,db.exposure_id,db.fqdn,db.domain_type,db.ownership_status,COALESCE(db.verification_record_name,''),db.verified_at,db.status,db.dns_status,db.tls_status,db.gateway_status,db.backend_status,
		COALESCE(db.service_name,''),COALESCE(db.route_name,''),COALESCE(db.certificate_name,''),db.last_reconciled_at,db.diagnostics,db.resource_version
		FROM exposures e JOIN domain_bindings db ON db.exposure_id=e.id WHERE e.id=$1 AND e.tenant_id=$2`, exposureID, principal.TenantID).
		Scan(&status.Exposure.ID, &status.Exposure.ApplicationID, &status.Exposure.EnvironmentID, &status.Exposure.Type, &status.Exposure.Protocol, &status.Exposure.ServicePort, &status.Exposure.Status, &status.Exposure.ResourceVersion, &status.OperationID,
			&status.Domain.ID, &status.Domain.ExposureID, &status.Domain.FQDN, &status.Domain.DomainType, &status.Domain.OwnershipStatus, &status.Domain.VerificationName, &status.Domain.VerifiedAt, &status.Domain.Status, &status.Domain.DNSStatus, &status.Domain.TLSStatus, &status.Domain.GatewayStatus, &status.Domain.BackendStatus,
			&status.Domain.ServiceName, &status.Domain.RouteName, &status.Domain.CertificateName, &status.Domain.LastReconciledAt, &status.Domain.Diagnostics, &status.Domain.ResourceVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return ExposureStatus{}, ErrNotFound
	}
	if err == nil && status.Domain.DomainType == "custom" {
		status.Domain.VerificationValue = domainVerificationValue(status.Domain.ID)
	}
	return status, err
}

func boundedKubernetesName(value string) string {
	value = strings.Trim(strings.ToLower(value), "-")
	if len(value) > 63 {
		value = strings.TrimRight(value[:63], "-")
	}
	return value
}
