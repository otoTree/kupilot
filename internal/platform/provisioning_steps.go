package platform

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var ErrProvisioningCancelled = errors.New("provisioning task cancelled")

type ProvisioningStep struct {
	ID              string     `json:"id"`
	TaskID          string     `json:"task_id"`
	HostID          *string    `json:"host_id,omitempty"`
	StepOrder       int        `json:"step_order"`
	Name            string     `json:"name"`
	Status          string     `json:"status"`
	Attempt         int        `json:"attempt"`
	LeaseGeneration int64      `json:"lease_generation,omitempty"`
	SanitizedLogRef string     `json:"sanitized_log_ref,omitempty"`
	ErrorCode       string     `json:"error_code,omitempty"`
	ErrorMessage    string     `json:"error_message,omitempty"`
	StartedAt       *time.Time `json:"started_at,omitempty"`
	FinishedAt      *time.Time `json:"finished_at,omitempty"`
}

func (s *Store) ClaimProvisioningStep(ctx context.Context, taskID string, stepOrder int, hostID *string, name string) (ProvisioningStep, error) {
	return s.claimProvisioningStep(ctx, taskID, stepOrder, hostID, name, ProvisioningLease{})
}

func (s *Store) ClaimProvisioningStepWithLease(ctx context.Context, taskID string, stepOrder int, hostID *string, name string, lease ProvisioningLease) (ProvisioningStep, error) {
	if strings.TrimSpace(lease.Owner) == "" || lease.Generation < 1 {
		return ProvisioningStep{}, ErrInvalidInput
	}
	return s.claimProvisioningStep(ctx, taskID, stepOrder, hostID, name, lease)
}

func (s *Store) claimProvisioningStep(ctx context.Context, taskID string, stepOrder int, hostID *string, name string, lease ProvisioningLease) (ProvisioningStep, error) {
	if err := validateID(taskID); err != nil || stepOrder < 1 || strings.TrimSpace(name) == "" {
		return ProvisioningStep{}, ErrInvalidInput
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return ProvisioningStep{}, err
	}
	defer tx.Rollback(ctx)
	var taskStatus, operationID, operationStatus, leaseOwner string
	var leaseExpiresAt *time.Time
	var leaseGeneration int64
	if err = tx.QueryRow(ctx, `SELECT pt.status,pt.operation_id,o.status,COALESCE(pt.lease_owner,''),pt.lease_expires_at,pt.lease_generation FROM provisioning_tasks pt JOIN operations o ON o.id=pt.operation_id WHERE pt.id=$1 FOR UPDATE OF pt,o`, taskID).Scan(&taskStatus, &operationID, &operationStatus, &leaseOwner, &leaseExpiresAt, &leaseGeneration); errors.Is(err, pgx.ErrNoRows) {
		return ProvisioningStep{}, ErrNotFound
	} else if err != nil {
		return ProvisioningStep{}, err
	}
	if lease.Generation > 0 {
		if leaseOwner != lease.Owner || leaseGeneration != lease.Generation || leaseExpiresAt == nil || !leaseExpiresAt.After(time.Now()) {
			return ProvisioningStep{}, ErrProvisioningLeaseLost
		}
	} else if leaseOwner != "" && leaseExpiresAt != nil && leaseExpiresAt.After(time.Now()) {
		return ProvisioningStep{}, ErrProvisioningLeaseHeld
	}
	if taskStatus == "cancelled" || taskStatus == "cancelling" || operationStatus == "cancelled" || operationStatus == "cancelling" {
		if taskStatus != "cancelled" {
			if _, err = tx.Exec(ctx, `UPDATE provisioning_tasks SET status='cancelled',updated_at=now() WHERE id=$1`, taskID); err != nil {
				return ProvisioningStep{}, err
			}
		}
		if operationStatus != "cancelled" {
			if _, err = tx.Exec(ctx, `UPDATE operations SET status='cancelled',progress=100,updated_at=now() WHERE id=$1`, operationID); err != nil {
				return ProvisioningStep{}, err
			}
		}
		if taskStatus != "cancelled" || operationStatus != "cancelled" {
			if err = appendProvisioningOperationEvent(ctx, tx, operationID, "cancelled", 100, "provisioning task cancelled"); err != nil {
				return ProvisioningStep{}, err
			}
		}
		if err = tx.Commit(ctx); err != nil {
			return ProvisioningStep{}, err
		}
		return ProvisioningStep{}, ErrProvisioningCancelled
	}
	taskSucceeded := taskStatus == "succeeded" || operationStatus == "succeeded"
	var step ProvisioningStep
	err = tx.QueryRow(ctx, `SELECT id,task_id,host_id,step_order,name,status,attempt,lease_generation,COALESCE(sanitized_log_ref,''),COALESCE(error_code,''),COALESCE(error_message,''),started_at,finished_at FROM provisioning_steps WHERE task_id=$1 AND step_order=$2 AND host_id IS NOT DISTINCT FROM $3 FOR UPDATE`, taskID, stepOrder, hostID).Scan(&step.ID, &step.TaskID, &step.HostID, &step.StepOrder, &step.Name, &step.Status, &step.Attempt, &step.LeaseGeneration, &step.SanitizedLogRef, &step.ErrorCode, &step.ErrorMessage, &step.StartedAt, &step.FinishedAt)
	if taskSucceeded {
		if err == nil && step.Status == "succeeded" && step.Name == strings.TrimSpace(name) {
			return step, tx.Commit(ctx)
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return ProvisioningStep{}, err
		}
		return ProvisioningStep{}, ErrConflict
	}
	if errors.Is(err, pgx.ErrNoRows) {
		step.ID = uuid.NewString()
		step.TaskID = taskID
		step.HostID = hostID
		step.StepOrder = stepOrder
		step.Name = name
		step.Status = "running"
		step.Attempt = 1
		step.LeaseGeneration = lease.Generation
		err = tx.QueryRow(ctx, `INSERT INTO provisioning_steps(id,task_id,host_id,step_order,name,status,attempt,lease_generation,started_at) VALUES($1,$2,$3,$4,$5,'running',1,$6,now()) RETURNING started_at`, step.ID, taskID, hostID, stepOrder, name, lease.Generation).Scan(&step.StartedAt)
	} else if err == nil && step.Status == "running" {
		return ProvisioningStep{}, ErrConflict
	} else if err == nil && step.Name != strings.TrimSpace(name) {
		return ProvisioningStep{}, ErrConflict
	} else if err == nil && step.Status != "succeeded" {
		step.Status = "running"
		step.Attempt++
		step.SanitizedLogRef = ""
		step.ErrorCode = ""
		step.ErrorMessage = ""
		step.FinishedAt = nil
		step.LeaseGeneration = lease.Generation
		err = tx.QueryRow(ctx, `UPDATE provisioning_steps SET status='running',attempt=attempt+1,lease_generation=$2,started_at=COALESCE(started_at,now()),finished_at=NULL,sanitized_log_ref=NULL,error_code=NULL,error_message=NULL WHERE id=$1 RETURNING started_at`, step.ID, lease.Generation).Scan(&step.StartedAt)
	}
	if err != nil {
		return ProvisioningStep{}, err
	}
	if step.Status != "succeeded" {
		if _, err = tx.Exec(ctx, `UPDATE provisioning_tasks SET status='running',current_step=$2,updated_at=now() WHERE id=$1`, taskID, stepOrder); err != nil {
			return ProvisioningStep{}, err
		}
		if _, err = tx.Exec(ctx, `UPDATE operations SET status='running',updated_at=now() WHERE id=$1`, operationID); err != nil {
			return ProvisioningStep{}, err
		}
		message := fmt.Sprintf("provisioning step %d running (attempt %d)", stepOrder, step.Attempt)
		if err = appendProvisioningOperationEvent(ctx, tx, operationID, "running", 0, message); err != nil {
			return ProvisioningStep{}, err
		}
	}
	return step, tx.Commit(ctx)
}

func (s *Store) CompleteProvisioningStep(ctx context.Context, stepID, status, logRef, errorCode, errorMessage string) error {
	return s.completeProvisioningStep(ctx, stepID, status, logRef, errorCode, errorMessage, 0)
}

func (s *Store) CompleteProvisioningStepWithLease(ctx context.Context, stepID, status, logRef, errorCode, errorMessage string, lease ProvisioningLease) error {
	if strings.TrimSpace(lease.Owner) == "" || lease.Generation < 1 {
		return ErrInvalidInput
	}
	return s.completeProvisioningStep(ctx, stepID, status, logRef, errorCode, errorMessage, lease.Generation)
}

func (s *Store) completeProvisioningStep(ctx context.Context, stepID, status, logRef, errorCode, errorMessage string, generation int64) error {
	if err := validateID(stepID); err != nil || (status != "succeeded" && status != "failed" && status != "cancelled") {
		return ErrInvalidInput
	}
	if len(logRef) > 512 || (logRef != "" && (!strings.HasPrefix(logRef, "provisioning://") || strings.ContainsAny(logRef, "\r\n\t "))) || len(errorCode) > 120 || len(errorMessage) > 500 {
		return ErrInvalidInput
	}
	errorCode, errorMessage = sanitizeProvisioningResult(errorCode, errorMessage)
	tag, err := s.DB.Exec(ctx, `UPDATE provisioning_steps s SET status=$2,sanitized_log_ref=NULLIF($3,''),error_code=NULLIF($4,''),error_message=NULLIF($5,''),finished_at=now() FROM provisioning_tasks t WHERE s.id=$1 AND s.status='running' AND s.lease_generation=$6 AND t.id=s.task_id AND ($6=0 OR (t.lease_generation=$6 AND t.lease_expires_at>now()))`, stepID, status, logRef, errorCode, errorMessage, generation)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	var existingStatus string
	var existingGeneration, taskGeneration int64
	var taskLeaseExpiry *time.Time
	if err = s.DB.QueryRow(ctx, `SELECT s.status,s.lease_generation,t.lease_generation,t.lease_expires_at FROM provisioning_steps s JOIN provisioning_tasks t ON t.id=s.task_id WHERE s.id=$1`, stepID).Scan(&existingStatus, &existingGeneration, &taskGeneration, &taskLeaseExpiry); errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if existingGeneration != generation || (generation > 0 && (taskGeneration != generation || taskLeaseExpiry == nil || !taskLeaseExpiry.After(time.Now()))) {
		return ErrProvisioningLeaseLost
	}
	return ErrConflict
}

func (s *Store) SetProvisioningTaskStatus(ctx context.Context, taskID, status string) error {
	return s.setProvisioningTaskStatus(ctx, taskID, status, ProvisioningLease{})
}

func (s *Store) SetProvisioningTaskStatusWithLease(ctx context.Context, taskID, status string, lease ProvisioningLease) error {
	if strings.TrimSpace(lease.Owner) == "" || lease.Generation < 1 {
		return ErrInvalidInput
	}
	return s.setProvisioningTaskStatus(ctx, taskID, status, lease)
}

func (s *Store) setProvisioningTaskStatus(ctx context.Context, taskID, status string, lease ProvisioningLease) error {
	if err := validateID(taskID); err != nil {
		return err
	}
	operationStatus := map[string]string{"running": "running", "succeeded": "succeeded", "failed": "failed", "cancelling": "cancelling", "cancelled": "cancelled"}[status]
	if operationStatus == "" {
		return ErrInvalidInput
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var taskStatus, operationID, currentOperationStatus, leaseOwner string
	var leaseExpiresAt *time.Time
	var leaseGeneration int64
	if err = tx.QueryRow(ctx, `SELECT pt.status,pt.operation_id,o.status,COALESCE(pt.lease_owner,''),pt.lease_expires_at,pt.lease_generation FROM provisioning_tasks pt JOIN operations o ON o.id=pt.operation_id WHERE pt.id=$1 FOR UPDATE OF pt,o`, taskID).Scan(&taskStatus, &operationID, &currentOperationStatus, &leaseOwner, &leaseExpiresAt, &leaseGeneration); errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if lease.Generation > 0 {
		if leaseOwner != lease.Owner || leaseGeneration != lease.Generation || leaseExpiresAt == nil || !leaseExpiresAt.After(time.Now()) {
			return ErrProvisioningLeaseLost
		}
	} else if leaseOwner != "" && leaseExpiresAt != nil && leaseExpiresAt.After(time.Now()) {
		return ErrProvisioningLeaseHeld
	}
	cancellationWon := currentOperationStatus == "cancelling" || currentOperationStatus == "cancelled" || taskStatus == "cancelling" || taskStatus == "cancelled"
	if cancellationWon && status != "cancelled" {
		status = "cancelled"
		operationStatus = "cancelled"
	}
	if (taskStatus == "succeeded" && status != "succeeded") || (taskStatus == "cancelled" && status != "cancelled") {
		if taskStatus == "cancelled" {
			return ErrProvisioningCancelled
		}
		return ErrConflict
	}
	progress := 0
	if status == "succeeded" || status == "failed" || status == "cancelled" {
		progress = 100
	}
	if _, err = tx.Exec(ctx, `UPDATE provisioning_tasks SET status=$2,updated_at=now() WHERE id=$1`, taskID, status); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE operations SET status=$2,progress=$3,updated_at=now() WHERE id=$1`, operationID, operationStatus, progress); err != nil {
		return err
	}
	if taskStatus != status || currentOperationStatus != operationStatus {
		message := map[string]string{
			"running":    "provisioning task running",
			"succeeded":  "provisioning task succeeded",
			"failed":     "provisioning task failed",
			"cancelling": "provisioning task cancellation requested",
			"cancelled":  "provisioning task cancelled",
		}[status]
		if err = appendProvisioningOperationEvent(ctx, tx, operationID, operationStatus, progress, message); err != nil {
			return err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	if cancellationWon {
		return ErrProvisioningCancelled
	}
	return nil
}

func appendProvisioningOperationEvent(ctx context.Context, tx pgx.Tx, operationID, status string, progress int, message string) error {
	var sequence int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(max(sequence),0)+1 FROM operation_events WHERE operation_id=$1`, operationID).Scan(&sequence); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO operation_events(operation_id,sequence,status,progress,message) VALUES($1,$2,$3,$4,$5)`, operationID, sequence, status, progress, message)
	return err
}

func sanitizeProvisioningResult(code, message string) (string, string) {
	text := strings.ToLower(message)
	for _, marker := range []string{"private key", "-----begin", "password", "passphrase", "token", "secret", "authorization", "bearer", "api_key", "apikey", "access_key", "kubeconfig"} {
		if strings.Contains(text, marker) {
			return "PROVISIONING_STEP_FAILED", "provisioning step failed"
		}
	}
	return code, message
}
