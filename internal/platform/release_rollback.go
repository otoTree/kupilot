package platform

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/kubepilot/kubepilot/internal/identity"
)

func createExecutableRollback(ctx context.Context, tx pgx.Tx, principal identity.Principal, sourceID string, cmd Command) (Release, error) {
	var source Release
	var sourceCommandID *string
	err := tx.QueryRow(ctx, `SELECT r.id,r.application_id,r.environment_id,r.artifact_id,r.revision,r.strategy,r.status,r.requested_by,
		r.reservation_id,r.rollback_of_release_id,r.rollback_target_release_id,r.desired_spec,r.resource_version,r.created_at,r.updated_at,r.command_id
		FROM releases r WHERE r.id=$1 AND r.tenant_id=$2
		AND r.status IN ('deploying','observing','failed','succeeded','paused')
		AND r.revision=(SELECT max(latest.revision) FROM releases latest WHERE latest.tenant_id=r.tenant_id AND latest.application_id=r.application_id AND latest.environment_id=r.environment_id)
		FOR UPDATE OF r`, sourceID, principal.TenantID).
		Scan(&source.ID, &source.ApplicationID, &source.EnvironmentID, &source.ArtifactID, &source.Revision, &source.Strategy, &source.Status, &source.RequestedBy,
			&source.ReservationID, &source.RollbackOfReleaseID, &source.RollbackTargetID, &source.DesiredSpec, &source.ResourceVersion, &source.CreatedAt, &source.UpdatedAt, &sourceCommandID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Release{}, fmt.Errorf("%w: only the latest active release can be rolled back", ErrConflict)
	}
	if err != nil {
		return Release{}, err
	}

	var target Release
	var targetReportChecksum string
	err = tx.QueryRow(ctx, `SELECT r.id,r.application_id,r.environment_id,r.artifact_id,r.revision,r.strategy,r.status,r.requested_by,
		r.reservation_id,r.rollback_of_release_id,r.rollback_target_release_id,r.desired_spec,r.resource_version,r.created_at,r.updated_at,rr.checksum
		FROM releases r JOIN release_reports rr ON rr.release_id=r.id AND rr.tenant_id=r.tenant_id
		WHERE r.tenant_id=$1 AND r.application_id=$2 AND r.environment_id=$3 AND r.revision<$4
		AND r.status IN ('succeeded','rolled_back') ORDER BY r.revision DESC LIMIT 1 FOR UPDATE OF r`, principal.TenantID, source.ApplicationID, source.EnvironmentID, source.Revision).
		Scan(&target.ID, &target.ApplicationID, &target.EnvironmentID, &target.ArtifactID, &target.Revision, &target.Strategy, &target.Status, &target.RequestedBy,
			&target.ReservationID, &target.RollbackOfReleaseID, &target.RollbackTargetID, &target.DesiredSpec, &target.ResourceVersion, &target.CreatedAt, &target.UpdatedAt, &targetReportChecksum)
	if errors.Is(err, pgx.ErrNoRows) {
		return Release{}, fmt.Errorf("%w: no prior successful release with an immutable report is available", ErrConflict)
	}
	if err != nil {
		return Release{}, err
	}

	var replacedReservationID *string
	err = tx.QueryRow(ctx, `SELECT pr.id FROM placement_reservations pr JOIN releases r ON r.id=pr.release_id
		WHERE pr.tenant_id=$1 AND r.application_id=$2 AND r.environment_id=$3 AND pr.status='committed'
		ORDER BY pr.committed_at DESC,pr.created_at DESC LIMIT 1 FOR UPDATE OF pr`, principal.TenantID, source.ApplicationID, source.EnvironmentID).
		Scan(&replacedReservationID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Release{}, err
	}
	if replacedReservationID != nil {
		if _, err = tx.Exec(ctx, `UPDATE placement_reservations SET status='released',released_at=now() WHERE id=$1 AND status='committed'`, *replacedReservationID); err != nil {
			return Release{}, err
		}
	}

	rollbackID := uuid.NewString()
	var rollback Release
	err = tx.QueryRow(ctx, `INSERT INTO releases(id,tenant_id,application_id,environment_id,artifact_id,revision,strategy,status,requested_by,
		rollback_of_release_id,rollback_target_release_id,rollback_replaced_reservation_id,rollback_source_status,desired_spec,execution_requested_by)
		SELECT $1,$2,$3,$4,$5,COALESCE(max(revision),0)+1,$6,'ready',$7,$8,$9,$10,$11,$12,$7
		FROM releases WHERE tenant_id=$2 AND application_id=$3 AND environment_id=$4
		RETURNING id,application_id,environment_id,artifact_id,revision,strategy,status,requested_by,reservation_id,
		rollback_of_release_id,rollback_target_release_id,desired_spec,resource_version,created_at,updated_at`,
		rollbackID, principal.TenantID, source.ApplicationID, source.EnvironmentID, target.ArtifactID, target.Strategy, principal.UserID,
		source.ID, target.ID, replacedReservationID, source.Status, target.DesiredSpec).
		Scan(&rollback.ID, &rollback.ApplicationID, &rollback.EnvironmentID, &rollback.ArtifactID, &rollback.Revision, &rollback.Strategy, &rollback.Status, &rollback.RequestedBy,
			&rollback.ReservationID, &rollback.RollbackOfReleaseID, &rollback.RollbackTargetID, &rollback.DesiredSpec, &rollback.ResourceVersion, &rollback.CreatedAt, &rollback.UpdatedAt)
	if err != nil {
		return Release{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO release_snapshots(release_id,manifest,image_digest,config_refs,checksum)
		SELECT $1,manifest,image_digest,config_refs,checksum FROM release_snapshots WHERE release_id=$2`, rollback.ID, target.ID); err != nil {
		return Release{}, err
	}
	reservation, err := reserveReleaseCapacity(ctx, tx, principal, rollback.ID, 15*time.Minute)
	if err != nil {
		return Release{}, err
	}
	err = tx.QueryRow(ctx, `UPDATE releases SET status='deploying',started_at=now(),updated_at=now(),resource_version=resource_version+1 WHERE id=$1
		RETURNING status,reservation_id,resource_version,updated_at`, rollback.ID).
		Scan(&rollback.Status, &rollback.ReservationID, &rollback.ResourceVersion, &rollback.UpdatedAt)
	if err != nil {
		return Release{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE releases SET status='rolling_back',worker_owner=NULL,worker_lease_expires_at=NULL,
		worker_lease_generation=worker_lease_generation+1,updated_at=now(),resource_version=resource_version+1 WHERE id=$1`, source.ID); err != nil {
		return Release{}, err
	}
	if sourceCommandID != nil {
		var operationID string
		err = tx.QueryRow(ctx, `UPDATE agent_commands SET status='cancelled',completed_at=now(),lease_until=NULL,updated_at=now(),resource_version=resource_version+1
			WHERE id=$1 AND status IN ('queued','leased') RETURNING operation_id`, *sourceCommandID).Scan(&operationID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Release{}, err
		}
		if operationID != "" {
			if _, err = tx.Exec(ctx, `UPDATE operations SET status='cancelled',progress=100,error='{"code":"RELEASE_ROLLBACK_STARTED"}'::jsonb,updated_at=now() WHERE id=$1 AND status IN ('pending','running')`, operationID); err != nil {
				return Release{}, err
			}
		}
	}
	if err = writeAuditAndOutbox(ctx, tx, principal, "release.rollback", "release", rollback.ID, cmd, map[string]any{
		"rollback_of_release_id": source.ID, "rollback_target_release_id": target.ID, "target_revision": target.Revision,
		"target_report_checksum": targetReportChecksum, "reservation_id": reservation.ID,
	}); err != nil {
		return Release{}, err
	}
	return rollback, nil
}
