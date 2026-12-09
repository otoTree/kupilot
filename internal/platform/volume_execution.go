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
	utilvalidation "k8s.io/apimachinery/pkg/util/validation"
)

type StorageProfile struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	DisplayName     string   `json:"display_name"`
	StorageClass    string   `json:"storage_class"`
	AccessModes     []string `json:"access_modes"`
	AllowExpansion  bool     `json:"allow_expansion"`
	Status          string   `json:"status"`
	ResourceVersion int64    `json:"resource_version"`
}

type VolumeSubmission struct {
	Volume    ApplicationVolume `json:"volume"`
	Operation Operation         `json:"operation"`
}

func (s *Store) CreateStorageProfile(ctx context.Context, p identity.Principal, clusterID string, input StorageProfile, cmd Command) (StorageProfile, error) {
	if err := s.requireAllowed(ctx, p, "infrastructure", "manage"); err != nil {
		return StorageProfile{}, err
	}
	if validateID(clusterID) != nil || !validStorageProfile(input) {
		return StorageProfile{}, fmt.Errorf("%w: invalid StorageProfile", ErrInvalidInput)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return StorageProfile{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "storage_profile.create", cmd)
	if err != nil {
		return StorageProfile{}, err
	}
	if replay != nil {
		var item StorageProfile
		return item, json.Unmarshal(replay, &item)
	}
	input.ID = uuid.NewString()
	err = tx.QueryRow(ctx, `INSERT INTO storage_profiles(id,name,display_name,access_modes,capabilities,status,cluster_id,storage_class,allow_expansion)
		SELECT $1,$2,$3,$4,'{}','active',$5,$6,$7
		WHERE EXISTS(SELECT 1 FROM clusters WHERE id=$5 AND status='ready' AND COALESCE(agent_id,'')<>'')
		RETURNING id,name,display_name,storage_class,access_modes,allow_expansion,status,resource_version`,
		input.ID, input.Name, input.DisplayName, input.AccessModes, clusterID, input.StorageClass, input.AllowExpansion).
		Scan(&input.ID, &input.Name, &input.DisplayName, &input.StorageClass, &input.AccessModes, &input.AllowExpansion, &input.Status, &input.ResourceVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return StorageProfile{}, fmt.Errorf("%w: ready connected cluster was not found", ErrNotFound)
	}
	if err != nil {
		return StorageProfile{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "storage_profile.create", "storage_profile", input.ID, cmd, map[string]any{"name": input.Name, "cluster_id": clusterID}); err != nil {
		return StorageProfile{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "storage_profile.create", cmd, 201, input.ID, input); err != nil {
		return StorageProfile{}, err
	}
	return input, tx.Commit(ctx)
}

func (s *Store) ListStorageProfiles(ctx context.Context, p identity.Principal, environmentID string) ([]StorageProfile, error) {
	if err := s.requireAllowed(ctx, p, "volume", "read"); err != nil {
		return nil, err
	}
	if validateID(environmentID) != nil {
		return nil, fmt.Errorf("%w: environment_id is required", ErrInvalidInput)
	}
	rows, err := s.DB.Query(ctx, `SELECT DISTINCT sp.id,sp.name,sp.display_name,sp.storage_class,sp.access_modes,sp.allow_expansion,sp.status,sp.resource_version
		FROM storage_profiles sp
		JOIN placement_targets pt ON pt.cluster_id=sp.cluster_id AND pt.status='available'
		JOIN environments e ON e.id=pt.environment_id AND e.tenant_id=pt.tenant_id
		WHERE pt.tenant_id=$1 AND pt.environment_id=$2 AND sp.status='active'
		ORDER BY sp.display_name,sp.id`, p.TenantID, environmentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []StorageProfile{}
	for rows.Next() {
		var item StorageProfile
		if err = rows.Scan(&item.ID, &item.Name, &item.DisplayName, &item.StorageClass, &item.AccessModes, &item.AllowExpansion, &item.Status, &item.ResourceVersion); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) ProvisionVolume(ctx context.Context, p identity.Principal, id string, cmd Command) (VolumeSubmission, error) {
	if err := s.requireAllowed(ctx, p, "volume", "manage"); err != nil {
		return VolumeSubmission{}, err
	}
	if validateID(id) != nil {
		return VolumeSubmission{}, ErrInvalidInput
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return VolumeSubmission{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "volume.provision:"+id, cmd)
	if err != nil {
		return VolumeSubmission{}, err
	}
	if replay != nil {
		var submission VolumeSubmission
		return submission, json.Unmarshal(replay, &submission)
	}

	var submission VolumeSubmission
	var clusterID, agentID string
	var releaseReplicas int
	err = tx.QueryRow(ctx, `SELECT av.id,av.application_id,av.environment_id,av.name,av.type,av.capacity_bytes,av.access_mode,av.mount_path,av.storage_profile_id,
		COALESCE(av.existing_claim,''),av.retention_policy,av.status,av.resource_version,pt.cluster_id,c.agent_id,
		COALESCE((r.desired_spec->>'replicas')::integer,1)
		FROM application_volumes av
		JOIN releases r ON r.application_id=av.application_id AND r.environment_id=av.environment_id AND r.status IN ('observing','succeeded','paused')
		JOIN placement_reservations pr ON pr.id=r.reservation_id AND pr.status='committed'
		JOIN placement_targets pt ON pt.id=pr.target_id AND pt.tenant_id=av.tenant_id
		JOIN clusters c ON c.id=pt.cluster_id AND c.status='ready' AND COALESCE(c.agent_id,'')<>''
		WHERE av.id=$1 AND av.tenant_id=$2 AND av.type IN ('dynamic','existing') AND av.status IN ('pending','failed')
		ORDER BY r.revision DESC LIMIT 1 FOR UPDATE OF av`, id, p.TenantID).
		Scan(&submission.Volume.ID, &submission.Volume.ApplicationID, &submission.Volume.EnvironmentID, &submission.Volume.Name,
			&submission.Volume.Type, &submission.Volume.CapacityBytes, &submission.Volume.AccessMode, &submission.Volume.MountPath,
			&submission.Volume.StorageProfileID, &submission.Volume.ExistingClaim, &submission.Volume.RetentionPolicy,
			&submission.Volume.Status, &submission.Volume.ResourceVersion, &clusterID, &agentID, &releaseReplicas)
	if errors.Is(err, pgx.ErrNoRows) {
		return VolumeSubmission{}, fmt.Errorf("%w: no compatible committed placement", ErrConflict)
	}
	if err != nil {
		return VolumeSubmission{}, err
	}
	if submission.Volume.AccessMode == "RWO" && releaseReplicas > 1 {
		return VolumeSubmission{}, fmt.Errorf("%w: RWO volume cannot be attached to a multi-replica release", ErrConflict)
	}

	commandType := "bind_existing_volume.v1"
	pvcName := submission.Volume.ExistingClaim
	payloadValues := map[string]any{
		"volume_id": id, "pvc_name": pvcName, "capacity_bytes": submission.Volume.CapacityBytes, "access_mode": submission.Volume.AccessMode,
	}
	if submission.Volume.Type == "dynamic" {
		if submission.Volume.StorageProfileID == nil {
			return VolumeSubmission{}, fmt.Errorf("%w: dynamic volume has no StorageProfile", ErrConflict)
		}
		var storageClass string
		var modes []string
		err = tx.QueryRow(ctx, `SELECT storage_class,access_modes FROM storage_profiles WHERE id=$1 AND cluster_id=$2 AND status='active'`, *submission.Volume.StorageProfileID, clusterID).Scan(&storageClass, &modes)
		if errors.Is(err, pgx.ErrNoRows) {
			return VolumeSubmission{}, fmt.Errorf("%w: StorageProfile does not match the committed placement", ErrConflict)
		}
		if err != nil {
			return VolumeSubmission{}, err
		}
		if !containsString(modes, submission.Volume.AccessMode) {
			return VolumeSubmission{}, fmt.Errorf("%w: access mode unsupported by StorageProfile", ErrConflict)
		}
		commandType = "apply_volume.v1"
		pvcName = boundedKubernetesName(submission.Volume.Name + "-" + id[:8])
		payloadValues["pvc_name"] = pvcName
		payloadValues["storage_class"] = storageClass
	}
	namespace := "kupilot-" + submission.Volume.EnvironmentID[:8]
	commandID, operationID := uuid.NewString(), uuid.NewString()
	payload, err := json.Marshal(payloadValues)
	if err != nil {
		return VolumeSubmission{}, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO operations(id,tenant_id,actor_id,request_id,resource_type,resource_id,operation_type,status,progress,idempotency_key,request_hash)
		VALUES($1,$2,$3,$4,'volume',$5,'volume.provision','pending',0,$6,$7)
		RETURNING id,resource_type,resource_id,operation_type,status,progress,result,error,created_at,updated_at,idempotency_key`,
		operationID, p.TenantID, p.UserID, cmd.RequestID, id, cmd.IdempotencyKey, cmd.RequestHash).
		Scan(&submission.Operation.ID, &submission.Operation.ResourceType, &submission.Operation.ResourceID, &submission.Operation.OperationType,
			&submission.Operation.Status, &submission.Operation.Progress, &submission.Operation.Result, &submission.Operation.Error,
			&submission.Operation.CreatedAt, &submission.Operation.UpdatedAt, &submission.Operation.IdempotencyKey)
	if err != nil {
		return VolumeSubmission{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO agent_commands(id,tenant_id,cluster_id,agent_id,operation_id,requested_by,type,namespace,payload,deadline)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, commandID, p.TenantID, clusterID, agentID, operationID, p.UserID, commandType, namespace, payload, time.Now().Add(10*time.Minute)); err != nil {
		return VolumeSubmission{}, err
	}
	err = tx.QueryRow(ctx, `UPDATE application_volumes SET status='provisioning',command_id=$1,operation_id=$2,failure_code=NULL,failure_message=NULL,updated_at=now(),resource_version=resource_version+1
		WHERE id=$3 RETURNING status,resource_version`, commandID, operationID, id).
		Scan(&submission.Volume.Status, &submission.Volume.ResourceVersion)
	if err != nil {
		return VolumeSubmission{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO operation_events(operation_id,sequence,status,progress,message) VALUES($1,1,'pending',0,$2)`, operationID, map[string]string{"apply_volume.v1": "PVC apply queued", "bind_existing_volume.v1": "Existing PVC validation queued"}[commandType]); err != nil {
		return VolumeSubmission{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "volume.provision", "application_volume", id, cmd, map[string]any{"operation_id": operationID}); err != nil {
		return VolumeSubmission{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "volume.provision:"+id, cmd, 202, id, submission); err != nil {
		return VolumeSubmission{}, err
	}
	return submission, tx.Commit(ctx)
}

func (s *Store) ExpandVolume(ctx context.Context, p identity.Principal, id string, capacityBytes, expectedVersion int64, cmd Command) (VolumeSubmission, error) {
	if err := s.requireAllowed(ctx, p, "volume", "manage"); err != nil {
		return VolumeSubmission{}, err
	}
	if validateID(id) != nil || capacityBytes < 1 || expectedVersion < 1 {
		return VolumeSubmission{}, fmt.Errorf("%w: volume, larger capacity and resource version are required", ErrInvalidInput)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return VolumeSubmission{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "volume.expand:"+id, cmd)
	if err != nil {
		return VolumeSubmission{}, err
	}
	if replay != nil {
		var submission VolumeSubmission
		return submission, json.Unmarshal(replay, &submission)
	}
	var submission VolumeSubmission
	var clusterID, agentID, namespace, pvcName string
	var allowExpansion bool
	err = tx.QueryRow(ctx, `SELECT av.id,av.application_id,av.environment_id,av.name,av.type,av.capacity_bytes,av.requested_capacity_bytes,
		vb.capacity_bytes,av.expansion_status,av.access_mode,av.mount_path,av.storage_profile_id,COALESCE(av.existing_claim,''),av.retention_policy,av.status,av.resource_version,
		vb.cluster_id,c.agent_id,vb.namespace,vb.pvc_name,sp.allow_expansion
		FROM application_volumes av
		JOIN volume_bindings vb ON vb.volume_id=av.id AND vb.status='bound'
		JOIN clusters c ON c.id=vb.cluster_id AND c.status='ready' AND COALESCE(c.agent_id,'')<>''
		JOIN storage_profiles sp ON sp.id=av.storage_profile_id AND sp.cluster_id=vb.cluster_id AND sp.status='active'
		WHERE av.id=$1 AND av.tenant_id=$2 AND av.type='dynamic' AND av.status='bound'
		FOR UPDATE OF av,vb`, id, p.TenantID).
		Scan(&submission.Volume.ID, &submission.Volume.ApplicationID, &submission.Volume.EnvironmentID, &submission.Volume.Name,
			&submission.Volume.Type, &submission.Volume.CapacityBytes, &submission.Volume.RequestedCapacityBytes,
			&submission.Volume.ObservedCapacityBytes, &submission.Volume.ExpansionStatus, &submission.Volume.AccessMode,
			&submission.Volume.MountPath, &submission.Volume.StorageProfileID, &submission.Volume.ExistingClaim,
			&submission.Volume.RetentionPolicy, &submission.Volume.Status, &submission.Volume.ResourceVersion,
			&clusterID, &agentID, &namespace, &pvcName, &allowExpansion)
	if errors.Is(err, pgx.ErrNoRows) {
		return VolumeSubmission{}, fmt.Errorf("%w: only a bound dynamic volume can be expanded", ErrStateConflict)
	}
	if err != nil {
		return VolumeSubmission{}, err
	}
	if submission.Volume.ResourceVersion != expectedVersion {
		return VolumeSubmission{}, ErrConflict
	}
	if !allowExpansion {
		return VolumeSubmission{}, fmt.Errorf("%w: StorageProfile does not allow expansion", ErrStateConflict)
	}
	if capacityBytes <= submission.Volume.CapacityBytes || capacityBytes <= submission.Volume.ObservedCapacityBytes {
		return VolumeSubmission{}, fmt.Errorf("%w: volume capacity cannot shrink or remain unchanged", ErrStateConflict)
	}
	if submission.Volume.ExpansionStatus == "expanding" {
		return VolumeSubmission{}, fmt.Errorf("%w: volume expansion is already running", ErrStateConflict)
	}
	commandID, operationID := uuid.NewString(), uuid.NewString()
	payload, _ := json.Marshal(map[string]any{"volume_id": id, "pvc_name": pvcName, "capacity_bytes": capacityBytes})
	err = tx.QueryRow(ctx, `INSERT INTO operations(id,tenant_id,actor_id,request_id,resource_type,resource_id,operation_type,status,progress,idempotency_key,request_hash)
		VALUES($1,$2,$3,$4,'volume',$5,'volume.expand','pending',0,$6,$7)
		RETURNING id,resource_type,resource_id,operation_type,status,progress,result,error,created_at,updated_at,idempotency_key`,
		operationID, p.TenantID, p.UserID, cmd.RequestID, id, cmd.IdempotencyKey, cmd.RequestHash).
		Scan(&submission.Operation.ID, &submission.Operation.ResourceType, &submission.Operation.ResourceID, &submission.Operation.OperationType,
			&submission.Operation.Status, &submission.Operation.Progress, &submission.Operation.Result, &submission.Operation.Error,
			&submission.Operation.CreatedAt, &submission.Operation.UpdatedAt, &submission.Operation.IdempotencyKey)
	if err != nil {
		return VolumeSubmission{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO agent_commands(id,tenant_id,cluster_id,agent_id,operation_id,requested_by,type,namespace,payload,deadline)
		VALUES($1,$2,$3,$4,$5,$6,'expand_volume.v1',$7,$8,$9)`, commandID, p.TenantID, clusterID, agentID, operationID, p.UserID, namespace, payload, time.Now().Add(10*time.Minute)); err != nil {
		return VolumeSubmission{}, err
	}
	err = tx.QueryRow(ctx, `UPDATE application_volumes SET requested_capacity_bytes=$1,expansion_status='expanding',command_id=$2,operation_id=$3,
		failure_code=NULL,failure_message=NULL,updated_at=now(),resource_version=resource_version+1 WHERE id=$4
		RETURNING requested_capacity_bytes,expansion_status,resource_version`, capacityBytes, commandID, operationID, id).
		Scan(&submission.Volume.RequestedCapacityBytes, &submission.Volume.ExpansionStatus, &submission.Volume.ResourceVersion)
	if err != nil {
		return VolumeSubmission{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO operation_events(operation_id,sequence,status,progress,message) VALUES($1,1,'pending',0,'PVC expansion queued')`, operationID); err != nil {
		return VolumeSubmission{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "volume.expand", "application_volume", id, cmd, map[string]any{"operation_id": operationID, "capacity_bytes": capacityBytes}); err != nil {
		return VolumeSubmission{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "volume.expand:"+id, cmd, 202, id, submission); err != nil {
		return VolumeSubmission{}, err
	}
	return submission, tx.Commit(ctx)
}

func validStorageProfile(input StorageProfile) bool {
	if strings.TrimSpace(input.Name) == "" || strings.TrimSpace(input.DisplayName) == "" || len(utilvalidation.IsDNS1123Subdomain(input.StorageClass)) != 0 || len(input.AccessModes) == 0 {
		return false
	}
	for _, mode := range input.AccessModes {
		if mode != "RWO" && mode != "RWX" {
			return false
		}
	}
	return true
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}
