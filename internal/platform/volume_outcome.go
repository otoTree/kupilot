package platform

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func applyVolumeCommandOutcome(ctx context.Context, tx pgx.Tx, command AgentCommand, status string) error {
	if command.Type != "apply_volume.v1" && command.Type != "bind_existing_volume.v1" && command.Type != "expand_volume.v1" && command.Type != "delete_volume.v1" {
		return nil
	}
	var volumeID string
	err := tx.QueryRow(ctx, `SELECT id FROM application_volumes WHERE command_id=$1 FOR UPDATE`, command.ID).Scan(&volumeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrAgentMessageState
	}
	if err != nil {
		return err
	}
	eventType := "volume.provision_failed.v1"
	if command.Type == "delete_volume.v1" {
		if status == "succeeded" {
			var payload struct {
				VolumeID string `json:"volume_id"`
				PVCName  string `json:"pvc_name"`
				ClaimUID string `json:"claim_uid"`
			}
			var result struct {
				VolumeID  string `json:"volume_id"`
				Status    string `json:"status"`
				ExecCount int    `json:"execution_count"`
			}
			if json.Unmarshal(command.Payload, &payload) != nil || json.Unmarshal(command.Result, &result) != nil || payload.VolumeID != volumeID || payload.PVCName == "" || uuid.Validate(payload.ClaimUID) != nil || result.VolumeID != volumeID || result.Status != "deleted" || result.ExecCount != 1 {
				return ErrAgentMessageState
			}
			if _, err = tx.Exec(ctx, `UPDATE volume_bindings SET status='deleted',last_seen_at=now(),resource_version=resource_version+1 WHERE volume_id=$1 AND status='deleting'`, volumeID); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `UPDATE application_volumes SET status='deleted',deleted_at=now(),failure_code=NULL,failure_message=NULL,updated_at=now(),resource_version=resource_version+1 WHERE id=$1 AND status='deleting'`, volumeID); err != nil {
				return err
			}
			eventType = "volume.deleted.v1"
		} else {
			if _, err = tx.Exec(ctx, `UPDATE volume_bindings SET status='retained',resource_version=resource_version+1 WHERE volume_id=$1 AND status='deleting'`, volumeID); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `UPDATE application_volumes SET status='detached',failure_code='VOLUME_DELETE_FAILED',failure_message='Agent rejected permanent PVC deletion',updated_at=now(),resource_version=resource_version+1 WHERE id=$1 AND status='deleting'`, volumeID); err != nil {
				return err
			}
			eventType = "volume.delete_failed.v1"
		}
		_, err = tx.Exec(ctx, `INSERT INTO outbox_events(event_id,aggregate_type,aggregate_id,event_type,payload)
			VALUES($1,'application_volume',$2,$3,jsonb_build_object('command_id',$4::text,'status',$5::text))`, uuid.NewString(), volumeID, eventType, command.ID, status)
		return err
	}
	if command.Type == "expand_volume.v1" {
		if status == "succeeded" {
			var payload struct {
				VolumeID      string `json:"volume_id"`
				PVCName       string `json:"pvc_name"`
				CapacityBytes int64  `json:"capacity_bytes"`
			}
			var result struct {
				VolumeID      string `json:"volume_id"`
				Status        string `json:"status"`
				CapacityBytes int64  `json:"capacity_bytes"`
				ExecCount     int    `json:"execution_count"`
			}
			if json.Unmarshal(command.Payload, &payload) != nil || json.Unmarshal(command.Result, &result) != nil || payload.VolumeID != volumeID || payload.PVCName == "" || payload.CapacityBytes < 1 || result.VolumeID != volumeID || result.Status != "expanded" || result.CapacityBytes < payload.CapacityBytes || result.ExecCount != 1 {
				return ErrAgentMessageState
			}
			if _, err = tx.Exec(ctx, `UPDATE volume_bindings SET capacity_bytes=$1,status='bound',last_seen_at=now(),resource_version=resource_version+1 WHERE volume_id=$2`, result.CapacityBytes, volumeID); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `UPDATE application_volumes SET capacity_bytes=$1,requested_capacity_bytes=$1,expansion_status='succeeded',failure_code=NULL,failure_message=NULL,updated_at=now(),resource_version=resource_version+1 WHERE id=$2 AND expansion_status='expanding'`, result.CapacityBytes, volumeID); err != nil {
				return err
			}
			eventType = "volume.expanded.v1"
		} else {
			if _, err = tx.Exec(ctx, `UPDATE application_volumes SET expansion_status='failed',failure_code='VOLUME_EXPANSION_FAILED',failure_message='Agent could not observe the requested PVC capacity',updated_at=now(),resource_version=resource_version+1 WHERE id=$1 AND expansion_status='expanding'`, volumeID); err != nil {
				return err
			}
			eventType = "volume.expansion_failed.v1"
		}
		_, err = tx.Exec(ctx, `INSERT INTO outbox_events(event_id,aggregate_type,aggregate_id,event_type,payload)
			VALUES($1,'application_volume',$2,$3,jsonb_build_object('command_id',$4::text,'status',$5::text))`, uuid.NewString(), volumeID, eventType, command.ID, status)
		return err
	}
	if status == "succeeded" {
		var payload struct {
			VolumeID      string `json:"volume_id"`
			PVCName       string `json:"pvc_name"`
			StorageClass  string `json:"storage_class"`
			CapacityBytes int64  `json:"capacity_bytes"`
			AccessMode    string `json:"access_mode"`
		}
		if err = json.Unmarshal(command.Payload, &payload); err != nil || payload.VolumeID != volumeID || payload.PVCName == "" {
			return ErrAgentMessageState
		}
		var result struct {
			VolumeID      string `json:"volume_id"`
			Status        string `json:"status"`
			CapacityBytes int64  `json:"capacity_bytes"`
			ClaimUID      string `json:"claim_uid"`
			ExecCount     int    `json:"execution_count"`
		}
		if err = json.Unmarshal(command.Result, &result); err != nil || result.VolumeID != volumeID || result.Status != "bound" || result.CapacityBytes < payload.CapacityBytes || result.ExecCount != 1 {
			return ErrAgentMessageState
		}
		diagnostics, _ := json.Marshal(map[string]any{"claim_uid": result.ClaimUID, "storage_class": payload.StorageClass, "binding_type": map[bool]string{true: "existing", false: "dynamic"}[command.Type == "bind_existing_volume.v1"]})
		if _, err = tx.Exec(ctx, `INSERT INTO volume_bindings(volume_id,cluster_id,namespace,pvc_name,status,last_seen_at,diagnostics,capacity_bytes)
			VALUES($1,$2,$3,$4,'bound',now(),$5,$6)
			ON CONFLICT(volume_id) DO UPDATE SET cluster_id=EXCLUDED.cluster_id,namespace=EXCLUDED.namespace,pvc_name=EXCLUDED.pvc_name,
			status='bound',last_seen_at=now(),diagnostics=EXCLUDED.diagnostics,capacity_bytes=EXCLUDED.capacity_bytes,resource_version=volume_bindings.resource_version+1`,
			volumeID, command.ClusterID, command.Namespace, payload.PVCName, diagnostics, result.CapacityBytes); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE application_volumes SET status='bound',failure_code=NULL,failure_message=NULL,updated_at=now(),resource_version=resource_version+1 WHERE id=$1 AND status='provisioning'`, volumeID); err != nil {
			return err
		}
		eventType = "volume.bound.v1"
	} else {
		if _, err = tx.Exec(ctx, `UPDATE application_volumes SET status='failed',failure_code='VOLUME_BIND_FAILED',failure_message='Agent rejected PVC validation or apply',updated_at=now(),resource_version=resource_version+1 WHERE id=$1 AND status='provisioning'`, volumeID); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO outbox_events(event_id,aggregate_type,aggregate_id,event_type,payload)
		VALUES($1,'application_volume',$2,$3,jsonb_build_object('command_id',$4::text,'status',$5::text))`,
		uuid.NewString(), volumeID, eventType, command.ID, status)
	return err
}

func agentOperationResult(commandType string, result json.RawMessage) json.RawMessage {
	if (commandType != "apply_volume.v1" && commandType != "bind_existing_volume.v1" && commandType != "expand_volume.v1" && commandType != "delete_volume.v1") || len(result) == 0 {
		return result
	}
	var internal struct {
		VolumeID     string `json:"volume_id"`
		Status       string `json:"status"`
		Capacity     int64  `json:"capacity_bytes"`
		AccessMode   string `json:"access_mode"`
		ExecutionCnt int    `json:"execution_count"`
	}
	if json.Unmarshal(result, &internal) != nil {
		return json.RawMessage(`{"status":"failed"}`)
	}
	projected, _ := json.Marshal(map[string]any{
		"volume_id":       internal.VolumeID,
		"status":          internal.Status,
		"capacity_bytes":  internal.Capacity,
		"access_mode":     internal.AccessMode,
		"execution_count": internal.ExecutionCnt,
	})
	return projected
}
