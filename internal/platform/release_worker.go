package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/kubepilot/kubepilot/internal/identity"
)

type ReleaseWorkLease struct {
	Owner      string
	Generation int64
	ExpiresAt  time.Time
}

type ReleaseWorkItem struct {
	ReleaseID string
	TenantID  string
	ActorID   string
	ClusterID string
	AgentID   string
	Namespace string
	Payload   json.RawMessage
	Lease     ReleaseWorkLease
}

func (s *Store) ClaimNextReleaseWork(ctx context.Context, owner string, ttl time.Duration) (ReleaseWorkItem, bool, error) {
	if strings.TrimSpace(owner) == "" || ttl <= 0 {
		return ReleaseWorkItem{}, false, fmt.Errorf("invalid release worker lease")
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return ReleaseWorkItem{}, false, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `WITH expired AS (
		UPDATE placement_reservations SET status='expired',released_at=now()
		WHERE status='reserved' AND expires_at<=now() RETURNING release_id)
		UPDATE releases SET status='failed',failure_code='RESERVATION_EXPIRED',failure_message='release reservation expired before dispatch',finished_at=now(),updated_at=now(),resource_version=resource_version+1
		WHERE id IN (SELECT release_id FROM expired) AND status='deploying'`); err != nil {
		return ReleaseWorkItem{}, false, err
	}
	var item ReleaseWorkItem
	var desired, configRefs json.RawMessage
	var applicationID, environmentID, applicationSlug, workloadKind, imageRepository, imageDigest, snapshotChecksum string
	err = tx.QueryRow(ctx, `SELECT r.id,r.tenant_id,COALESCE(r.execution_requested_by,r.requested_by),pt.cluster_id,c.agent_id,r.desired_spec,
		r.application_id,r.environment_id,a.slug,a.workload_kind,ar.image_repository,ar.image_digest,rs.checksum,rs.config_refs
		FROM releases r JOIN placement_reservations pr ON pr.id=r.reservation_id AND pr.status='reserved' AND pr.expires_at>now()
		JOIN placement_targets pt ON pt.id=pr.target_id JOIN clusters c ON c.id=pt.cluster_id AND c.status='ready' AND COALESCE(c.agent_id,'')<>''
		JOIN applications a ON a.id=r.application_id JOIN artifacts ar ON ar.id=r.artifact_id JOIN release_snapshots rs ON rs.release_id=r.id
		WHERE r.status='deploying' AND r.command_id IS NULL AND (r.worker_owner IS NULL OR r.worker_owner=$1 OR r.worker_lease_expires_at<=now())
		ORDER BY r.created_at,r.id FOR UPDATE OF r SKIP LOCKED LIMIT 1`, owner).
		Scan(&item.ReleaseID, &item.TenantID, &item.ActorID, &item.ClusterID, &item.AgentID, &desired,
			&applicationID, &environmentID, &applicationSlug, &workloadKind, &imageRepository, &imageDigest, &snapshotChecksum, &configRefs)
	if errors.Is(err, pgx.ErrNoRows) {
		return ReleaseWorkItem{}, false, tx.Commit(ctx)
	}
	if err != nil {
		return ReleaseWorkItem{}, false, err
	}
	var spec releasePlacementSpec
	if err = json.Unmarshal(desired, &spec); err != nil || !validResources(ResourceRequest{CPUMillis: spec.CPUMillis, MemoryBytes: spec.MemoryBytes, Replicas: spec.Replicas}) {
		return ReleaseWorkItem{}, false, fmt.Errorf("invalid persisted release spec")
	}
	volumes := []releaseVolumeMount{}
	if err = json.Unmarshal(configRefs, &volumes); err != nil || !validReleaseVolumeMounts(volumes, spec.Replicas) {
		return ReleaseWorkItem{}, false, fmt.Errorf("invalid persisted release volume snapshot")
	}
	item.Namespace = "kupilot-" + strings.ReplaceAll(environmentID[:8], "_", "-")
	item.Payload, err = json.Marshal(map[string]any{
		"release_id": item.ReleaseID, "application_id": applicationID, "environment_id": environmentID,
		"name": applicationSlug, "workload_kind": workloadKind, "image": imageRepository + "@" + imageDigest,
		"replicas": spec.Replicas, "cpu_millis": spec.CPUMillis, "memory_bytes": spec.MemoryBytes,
		"snapshot_checksum": snapshotChecksum,
		"volumes":           volumes,
	})
	if err != nil {
		return ReleaseWorkItem{}, false, err
	}
	err = tx.QueryRow(ctx, `UPDATE releases SET worker_owner=$1,worker_lease_expires_at=now()+make_interval(secs=>$2),worker_lease_generation=worker_lease_generation+1,worker_attempts=worker_attempts+1,last_worker_error=NULL WHERE id=$3 RETURNING worker_lease_generation,worker_lease_expires_at`, owner, int64(ttl/time.Second), item.ReleaseID).Scan(&item.Lease.Generation, &item.Lease.ExpiresAt)
	if err != nil {
		return ReleaseWorkItem{}, false, err
	}
	item.Lease.Owner = owner
	return item, true, tx.Commit(ctx)
}

func validReleaseVolumeMounts(items []releaseVolumeMount, replicas int) bool {
	if len(items) > 16 {
		return false
	}
	names, paths := map[string]struct{}{}, map[string]struct{}{}
	for _, item := range items {
		if uuid.Validate(item.VolumeID) != nil || item.Name == "" || item.PVCName == "" || !safeVolumeMountPath(item.MountPath) || (item.AccessMode != "RWO" && item.AccessMode != "RWX") || (item.AccessMode == "RWO" && replicas > 1) {
			return false
		}
		if _, exists := names[item.Name]; exists {
			return false
		}
		if _, exists := paths[item.MountPath]; exists {
			return false
		}
		names[item.Name], paths[item.MountPath] = struct{}{}, struct{}{}
	}
	return true
}

func (s *Store) EnqueueReleaseApply(ctx context.Context, item ReleaseWorkItem, ttl time.Duration) (string, error) {
	if item.ReleaseID == "" || item.TenantID == "" || item.ActorID == "" || item.ClusterID == "" || item.AgentID == "" || item.Namespace == "" || len(item.Payload) == 0 || ttl <= 0 {
		return "", fmt.Errorf("invalid release work item")
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	var existing *string
	err = tx.QueryRow(ctx, `SELECT command_id FROM releases WHERE id=$1 AND tenant_id=$2 AND status='deploying' AND worker_owner=$3 AND worker_lease_generation=$4 AND worker_lease_expires_at>now() FOR UPDATE`, item.ReleaseID, item.TenantID, item.Lease.Owner, item.Lease.Generation).Scan(&existing)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrReleaseLease
	}
	if err != nil {
		return "", err
	}
	if existing != nil {
		return *existing, tx.Commit(ctx)
	}
	commandID, operationID := uuid.NewString(), uuid.NewString()
	deadline := time.Now().UTC().Add(ttl)
	if _, err = tx.Exec(ctx, `INSERT INTO operations(id,tenant_id,actor_id,request_id,resource_type,resource_id,operation_type,status,progress,idempotency_key,request_hash)
		VALUES($1,$2,$3,$4,'release',$5,'release.apply','pending',0,$6,$6)`, operationID, item.TenantID, item.ActorID, "release-worker-"+item.ReleaseID, item.ReleaseID, commandID); err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO operation_events(operation_id,sequence,status,progress,message) VALUES($1,1,'pending',0,'Release apply command queued')`, operationID); err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO agent_commands(id,tenant_id,cluster_id,agent_id,operation_id,requested_by,type,namespace,payload,deadline)
		VALUES($1,$2,$3,$4,$5,$6,'apply_release.v1',$7,$8,$9)`, commandID, item.TenantID, item.ClusterID, item.AgentID, operationID, item.ActorID, item.Namespace, item.Payload, deadline); err != nil {
		return "", err
	}
	result, err := tx.Exec(ctx, `UPDATE releases SET command_id=$1,worker_owner=NULL,worker_lease_expires_at=NULL,updated_at=now(),resource_version=resource_version+1 WHERE id=$2 AND worker_owner=$3 AND worker_lease_generation=$4`, commandID, item.ReleaseID, item.Lease.Owner, item.Lease.Generation)
	if err != nil {
		return "", err
	}
	if result.RowsAffected() != 1 {
		return "", ErrReleaseLease
	}
	principal := identity.Principal{TenantID: item.TenantID, UserID: item.ActorID}
	command := Command{RequestID: "release-worker-" + item.ReleaseID, IdempotencyKey: commandID, RequestHash: commandID, OperationID: &operationID}
	if err = writeAuditAndOutbox(ctx, tx, principal, "release.apply_queued", "release", item.ReleaseID, command, map[string]any{"command_id": commandID, "cluster_id": item.ClusterID, "operation_id": operationID}); err != nil {
		return "", err
	}
	return commandID, tx.Commit(ctx)
}

func applyReleaseCommandOutcome(ctx context.Context, tx pgx.Tx, command AgentCommand, status string, inputError json.RawMessage) error {
	if command.Type != "apply_release.v1" {
		return nil
	}
	var releaseID, reservationID string
	var rollbackOfID, rollbackTargetID, replacedReservationID *string
	var rollbackSourceStatus string
	err := tx.QueryRow(ctx, `SELECT id,reservation_id,rollback_of_release_id,rollback_target_release_id,rollback_replaced_reservation_id,COALESCE(rollback_source_status,'')
		FROM releases WHERE command_id=$1 FOR UPDATE`, command.ID).
		Scan(&releaseID, &reservationID, &rollbackOfID, &rollbackTargetID, &replacedReservationID, &rollbackSourceStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrAgentMessageState
	}
	if err != nil {
		return err
	}
	eventType := "release.apply_succeeded.v1"
	if status == "succeeded" {
		if _, err = tx.Exec(ctx, `UPDATE placement_reservations SET status='committed',committed_at=now() WHERE id=$1 AND status='reserved'`, reservationID); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE releases SET status='observing',updated_at=now(),resource_version=resource_version+1 WHERE id=$1 AND status='deploying'`, releaseID); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE placement_reservations old SET status='released',released_at=now()
			FROM releases current, releases previous
			WHERE current.id=$1 AND previous.application_id=current.application_id AND previous.environment_id=current.environment_id
			AND old.release_id=previous.id AND old.id<>$2 AND old.status='committed'`, releaseID, reservationID); err != nil {
			return err
		}
		if rollbackOfID != nil {
			if _, err = tx.Exec(ctx, `WITH RECURSIVE rollback_chain AS (
				SELECT id,rollback_of_release_id FROM releases WHERE id=$1
				UNION ALL SELECT parent.id,parent.rollback_of_release_id FROM releases parent JOIN rollback_chain child ON parent.id=child.rollback_of_release_id)
				UPDATE releases SET status='rolled_back',finished_at=now(),updated_at=now(),resource_version=resource_version+1
				WHERE id IN (SELECT id FROM rollback_chain) AND status IN ('rolling_back','deploying','observing','paused','failed')`, *rollbackOfID); err != nil {
				return err
			}
		}
	} else {
		eventType = "release.apply_failed.v1"
		if _, err = tx.Exec(ctx, `UPDATE placement_reservations SET status='released',released_at=now() WHERE id=$1 AND status='reserved'`, reservationID); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE releases SET status='failed',failure_code='APPLY_RELEASE_FAILED',failure_message='Agent rejected release apply',finished_at=now(),updated_at=now(),resource_version=resource_version+1 WHERE id=$1 AND status='deploying'`, releaseID); err != nil {
			return err
		}
		if replacedReservationID != nil {
			if _, err = tx.Exec(ctx, `UPDATE placement_reservations SET status='committed',released_at=NULL WHERE id=$1 AND status='released'`, *replacedReservationID); err != nil {
				return err
			}
		}
		if rollbackOfID != nil && rollbackSourceStatus != "" {
			if _, err = tx.Exec(ctx, `UPDATE releases SET status=$2,finished_at=NULL,updated_at=now(),resource_version=resource_version+1 WHERE id=$1 AND status='rolling_back'`, *rollbackOfID, rollbackSourceStatus); err != nil {
				return err
			}
		}
	}
	payload := map[string]any{"command_id": command.ID, "status": status}
	if rollbackOfID != nil {
		payload["rollback_of_release_id"] = *rollbackOfID
	}
	if rollbackTargetID != nil {
		payload["rollback_target_release_id"] = *rollbackTargetID
	}
	if len(inputError) > 0 {
		payload["error"] = json.RawMessage(inputError)
	}
	encoded, _ := json.Marshal(payload)
	_, err = tx.Exec(ctx, `INSERT INTO outbox_events(event_id,aggregate_type,aggregate_id,event_type,payload) VALUES($1,'release',$2,$3,$4)`, uuid.NewString(), releaseID, eventType, encoded)
	return err
}
