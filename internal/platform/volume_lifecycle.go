package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/kubepilot/kubepilot/internal/identity"
)

func (s *Store) DetachVolume(ctx context.Context, p identity.Principal, id string, expectedVersion int64, cmd Command) (ApplicationVolume, error) {
	if err := s.requireAllowed(ctx, p, "volume", "manage"); err != nil {
		return ApplicationVolume{}, err
	}
	if validateID(id) != nil || expectedVersion < 1 {
		return ApplicationVolume{}, fmt.Errorf("%w: volume and resource version are required", ErrInvalidInput)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return ApplicationVolume{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "volume.detach:"+id, cmd)
	if err != nil {
		return ApplicationVolume{}, err
	}
	if replay != nil {
		var item ApplicationVolume
		return item, json.Unmarshal(replay, &item)
	}
	var item ApplicationVolume
	err = tx.QueryRow(ctx, `SELECT av.id,av.application_id,av.environment_id,av.name,av.type,av.capacity_bytes,av.requested_capacity_bytes,
		vb.capacity_bytes,av.expansion_status,av.access_mode,av.mount_path,av.storage_profile_id,COALESCE(av.existing_claim,''),av.retention_policy,av.status,av.resource_version,av.detached_at,av.deleted_at
		FROM application_volumes av JOIN volume_bindings vb ON vb.volume_id=av.id AND vb.status='bound'
		WHERE av.id=$1 AND av.tenant_id=$2 AND av.status='bound' FOR UPDATE OF av,vb`, id, p.TenantID).
		Scan(&item.ID, &item.ApplicationID, &item.EnvironmentID, &item.Name, &item.Type, &item.CapacityBytes, &item.RequestedCapacityBytes,
			&item.ObservedCapacityBytes, &item.ExpansionStatus, &item.AccessMode, &item.MountPath, &item.StorageProfileID,
			&item.ExistingClaim, &item.RetentionPolicy, &item.Status, &item.ResourceVersion, &item.DetachedAt, &item.DeletedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ApplicationVolume{}, fmt.Errorf("%w: only a bound volume can be detached", ErrStateConflict)
	}
	if err != nil {
		return ApplicationVolume{}, err
	}
	if item.ResourceVersion != expectedVersion {
		return ApplicationVolume{}, ErrConflict
	}
	err = tx.QueryRow(ctx, `UPDATE application_volumes SET status='detached',detached_at=now(),command_id=NULL,operation_id=NULL,
		updated_at=now(),resource_version=resource_version+1 WHERE id=$1 RETURNING status,detached_at,resource_version`, id).
		Scan(&item.Status, &item.DetachedAt, &item.ResourceVersion)
	if err != nil {
		return ApplicationVolume{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE volume_bindings SET status='retained',last_seen_at=now(),resource_version=resource_version+1 WHERE volume_id=$1`, id); err != nil {
		return ApplicationVolume{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "volume.detach", "application_volume", id, cmd, map[string]any{"retention_policy": item.RetentionPolicy}); err != nil {
		return ApplicationVolume{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "volume.detach:"+id, cmd, 200, id, item); err != nil {
		return ApplicationVolume{}, err
	}
	return item, tx.Commit(ctx)
}

func (s *Store) DeleteVolume(ctx context.Context, p identity.Principal, id, confirmationName string, expectedVersion int64, cmd Command) (VolumeSubmission, error) {
	if err := s.requireAllowed(ctx, p, "volume", "manage"); err != nil {
		return VolumeSubmission{}, err
	}
	if validateID(id) != nil || confirmationName == "" || expectedVersion < 1 {
		return VolumeSubmission{}, fmt.Errorf("%w: volume, exact confirmation name and resource version are required", ErrInvalidInput)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return VolumeSubmission{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "volume.delete:"+id, cmd)
	if err != nil {
		return VolumeSubmission{}, err
	}
	if replay != nil {
		var submission VolumeSubmission
		return submission, json.Unmarshal(replay, &submission)
	}
	var submission VolumeSubmission
	var clusterID, agentID, namespace, pvcName, claimUID string
	err = tx.QueryRow(ctx, `SELECT av.id,av.application_id,av.environment_id,av.name,av.type,av.capacity_bytes,av.requested_capacity_bytes,
		vb.capacity_bytes,av.expansion_status,av.access_mode,av.mount_path,av.storage_profile_id,COALESCE(av.existing_claim,''),av.retention_policy,av.status,av.resource_version,av.detached_at,av.deleted_at,
		vb.cluster_id,c.agent_id,vb.namespace,vb.pvc_name,COALESCE(vb.diagnostics->>'claim_uid','')
		FROM application_volumes av
		JOIN volume_bindings vb ON vb.volume_id=av.id AND vb.status='retained'
		JOIN clusters c ON c.id=vb.cluster_id AND c.status='ready' AND COALESCE(c.agent_id,'')<>''
		WHERE av.id=$1 AND av.tenant_id=$2 AND av.type='dynamic' AND av.status='detached'
		AND NOT EXISTS(
			SELECT 1 FROM releases r JOIN release_snapshots rs ON rs.release_id=r.id
			WHERE r.application_id=av.application_id AND r.environment_id=av.environment_id
			AND r.status IN ('draft','ready','deploying','observing','paused')
			AND rs.config_refs @> jsonb_build_array(jsonb_build_object('volume_id',av.id::text))
		)
		FOR UPDATE OF av,vb`, id, p.TenantID).
		Scan(&submission.Volume.ID, &submission.Volume.ApplicationID, &submission.Volume.EnvironmentID, &submission.Volume.Name,
			&submission.Volume.Type, &submission.Volume.CapacityBytes, &submission.Volume.RequestedCapacityBytes,
			&submission.Volume.ObservedCapacityBytes, &submission.Volume.ExpansionStatus, &submission.Volume.AccessMode,
			&submission.Volume.MountPath, &submission.Volume.StorageProfileID, &submission.Volume.ExistingClaim,
			&submission.Volume.RetentionPolicy, &submission.Volume.Status, &submission.Volume.ResourceVersion,
			&submission.Volume.DetachedAt, &submission.Volume.DeletedAt, &clusterID, &agentID, &namespace, &pvcName, &claimUID)
	if errors.Is(err, pgx.ErrNoRows) {
		return VolumeSubmission{}, fmt.Errorf("%w: only a detached dynamic volume can be permanently deleted", ErrStateConflict)
	}
	if err != nil {
		return VolumeSubmission{}, err
	}
	if submission.Volume.ResourceVersion != expectedVersion {
		return VolumeSubmission{}, ErrConflict
	}
	if confirmationName != submission.Volume.Name {
		return VolumeSubmission{}, fmt.Errorf("%w: confirmation name does not match the volume", ErrInvalidInput)
	}
	if uuid.Validate(claimUID) != nil {
		return VolumeSubmission{}, fmt.Errorf("%w: retained PVC identity is unavailable", ErrStateConflict)
	}
	commandID, operationID := uuid.NewString(), uuid.NewString()
	payload, _ := json.Marshal(map[string]any{"volume_id": id, "pvc_name": pvcName, "claim_uid": claimUID})
	err = tx.QueryRow(ctx, `INSERT INTO operations(id,tenant_id,actor_id,request_id,resource_type,resource_id,operation_type,status,progress,idempotency_key,request_hash)
		VALUES($1,$2,$3,$4,'volume',$5,'volume.delete','pending',0,$6,$7)
		RETURNING id,resource_type,resource_id,operation_type,status,progress,result,error,created_at,updated_at,idempotency_key`,
		operationID, p.TenantID, p.UserID, cmd.RequestID, id, cmd.IdempotencyKey, cmd.RequestHash).
		Scan(&submission.Operation.ID, &submission.Operation.ResourceType, &submission.Operation.ResourceID, &submission.Operation.OperationType,
			&submission.Operation.Status, &submission.Operation.Progress, &submission.Operation.Result, &submission.Operation.Error,
			&submission.Operation.CreatedAt, &submission.Operation.UpdatedAt, &submission.Operation.IdempotencyKey)
	if err != nil {
		return VolumeSubmission{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO agent_commands(id,tenant_id,cluster_id,agent_id,operation_id,requested_by,type,namespace,payload,deadline)
		VALUES($1,$2,$3,$4,$5,$6,'delete_volume.v1',$7,$8,$9)`, commandID, p.TenantID, clusterID, agentID, operationID, p.UserID, namespace, payload, time.Now().Add(10*time.Minute)); err != nil {
		return VolumeSubmission{}, err
	}
	err = tx.QueryRow(ctx, `UPDATE application_volumes SET status='deleting',command_id=$1,operation_id=$2,failure_code=NULL,failure_message=NULL,
		updated_at=now(),resource_version=resource_version+1 WHERE id=$3 RETURNING status,resource_version`, commandID, operationID, id).
		Scan(&submission.Volume.Status, &submission.Volume.ResourceVersion)
	if err != nil {
		return VolumeSubmission{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE volume_bindings SET status='deleting',resource_version=resource_version+1 WHERE volume_id=$1`, id); err != nil {
		return VolumeSubmission{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO operation_events(operation_id,sequence,status,progress,message) VALUES($1,1,'pending',0,'Permanent PVC deletion queued')`, operationID); err != nil {
		return VolumeSubmission{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "volume.delete", "application_volume", id, cmd, map[string]any{"operation_id": operationID, "confirmation_name": confirmationName}); err != nil {
		return VolumeSubmission{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "volume.delete:"+id, cmd, 202, id, submission); err != nil {
		return VolumeSubmission{}, err
	}
	return submission, tx.Commit(ctx)
}
