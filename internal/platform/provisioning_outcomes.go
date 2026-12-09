package platform

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *Store) ApplyProvisioningResourceOutcome(ctx context.Context, taskID, outcome, errorCode string, lease ProvisioningLease) error {
	if err := validateID(taskID); err != nil || strings.TrimSpace(lease.Owner) == "" || lease.Generation < 1 {
		return ErrInvalidInput
	}
	if outcome != "succeeded" && outcome != "failed" && outcome != "cancelled" {
		return ErrInvalidInput
	}
	if len(errorCode) > 120 {
		return ErrInvalidInput
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var clusterID, owner, currentClusterStatus, taskStatus, operationID, operationStatus string
	var generation int64
	var expiresAt *time.Time
	err = tx.QueryRow(ctx, `SELECT pt.cluster_id,COALESCE(pt.lease_owner,''),pt.lease_generation,pt.lease_expires_at,c.status,pt.status,pt.operation_id,o.status FROM provisioning_tasks pt JOIN clusters c ON c.id=pt.cluster_id JOIN operations o ON o.id=pt.operation_id WHERE pt.id=$1 FOR UPDATE OF pt,c,o`, taskID).Scan(&clusterID, &owner, &generation, &expiresAt, &currentClusterStatus, &taskStatus, &operationID, &operationStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if owner != lease.Owner || generation != lease.Generation || expiresAt == nil || !expiresAt.After(time.Now()) {
		return ErrProvisioningLeaseLost
	}
	if operationStatus == "cancelling" || operationStatus == "cancelled" || taskStatus == "cancelling" || taskStatus == "cancelled" {
		outcome = "cancelled"
		errorCode = "PROVISIONING_CANCELLED"
	}
	targetTaskStatus := outcome
	targetOperationStatus := outcome
	if (outcome == "succeeded" && (currentClusterStatus == "awaiting_agent" || currentClusterStatus == "ready") && taskStatus == targetTaskStatus && operationStatus == targetOperationStatus) || (outcome == "failed" && currentClusterStatus == "failed" && taskStatus == targetTaskStatus && operationStatus == targetOperationStatus) || (outcome == "cancelled" && currentClusterStatus == "cancelled" && taskStatus == targetTaskStatus && operationStatus == targetOperationStatus) {
		return tx.Commit(ctx)
	}
	clusterStatus := map[string]string{"succeeded": "awaiting_agent", "failed": "failed", "cancelled": "cancelled"}[outcome]
	hostBindingStatus := map[string]string{"succeeded": "ready", "failed": "failed", "cancelled": "cancelled"}[outcome]
	hostStatus := map[string]string{"succeeded": "ready", "failed": "error", "cancelled": "available"}[outcome]
	lastError := ""
	if outcome == "failed" {
		lastError = errorCode
		if lastError == "" {
			lastError = "PROVISIONING_FAILED"
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE clusters SET status=$2,updated_at=now(),resource_version=resource_version+1 WHERE id=$1`, clusterID, clusterStatus); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE cluster_hosts SET status=$2 WHERE cluster_id=$1`, clusterID, hostBindingStatus); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE hosts SET status=$2,last_error=NULLIF($3,''),updated_at=now(),resource_version=resource_version+1 WHERE id IN (SELECT host_id FROM cluster_hosts WHERE cluster_id=$1)`, clusterID, hostStatus, lastError); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE provisioning_tasks SET status=$2,updated_at=now() WHERE id=$1`, taskID, targetTaskStatus); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE operations SET status=$2,progress=100,updated_at=now() WHERE id=$1`, operationID, targetOperationStatus); err != nil {
		return err
	}
	if taskStatus != targetTaskStatus || operationStatus != targetOperationStatus {
		if err = appendProvisioningOperationEvent(ctx, tx, operationID, targetOperationStatus, 100, "provisioning task "+targetOperationStatus); err != nil {
			return err
		}
	}
	payload, err := json.Marshal(map[string]any{"task_id": taskID, "cluster_id": clusterID, "status": clusterStatus, "error_code": lastError})
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO outbox_events(event_id,aggregate_type,aggregate_id,event_type,payload) VALUES($1,'cluster',$2,$3,$4)`, uuid.NewString(), clusterID, "cluster.provisioning."+outcome+".v1", payload); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
