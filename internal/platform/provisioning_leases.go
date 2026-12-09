package platform

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	ErrProvisioningLeaseHeld = errors.New("provisioning task lease is held by another worker")
	ErrProvisioningLeaseLost = errors.New("provisioning task lease was lost")
)

type ProvisioningLease struct {
	Owner      string
	Generation int64
	ExpiresAt  time.Time
}

func (s *Store) AcquireProvisioningTaskLease(ctx context.Context, taskID, owner string, ttl time.Duration) (ProvisioningLease, error) {
	if err := validateProvisioningLeaseInput(taskID, owner, ttl); err != nil {
		return ProvisioningLease{}, err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return ProvisioningLease{}, err
	}
	defer tx.Rollback(ctx)
	var taskStatus, operationID, operationStatus, currentOwner string
	var currentExpiry *time.Time
	var currentGeneration int64
	err = tx.QueryRow(ctx, `SELECT pt.status,pt.operation_id,o.status,COALESCE(pt.lease_owner,''),pt.lease_expires_at,pt.lease_generation FROM provisioning_tasks pt JOIN operations o ON o.id=pt.operation_id WHERE pt.id=$1 FOR UPDATE OF pt,o`, taskID).Scan(&taskStatus, &operationID, &operationStatus, &currentOwner, &currentExpiry, &currentGeneration)
	if errors.Is(err, pgx.ErrNoRows) {
		return ProvisioningLease{}, ErrNotFound
	}
	if err != nil {
		return ProvisioningLease{}, err
	}
	if taskStatus == "cancelled" || taskStatus == "cancelling" || operationStatus == "cancelled" || operationStatus == "cancelling" {
		return ProvisioningLease{}, ErrProvisioningCancelled
	}
	now := time.Now()
	if currentOwner != "" && currentOwner != owner && currentExpiry != nil && currentExpiry.After(now) {
		return ProvisioningLease{}, ErrProvisioningLeaseHeld
	}
	generation := currentGeneration
	if currentOwner != owner || currentExpiry == nil || !currentExpiry.After(now) {
		generation++
		if generation < 1 {
			generation = 1
		}
		if _, err = tx.Exec(ctx, `UPDATE provisioning_steps SET status='failed',error_code='PROVISIONING_LEASE_EXPIRED',error_message='worker lease expired',finished_at=now() WHERE task_id=$1 AND status='running' AND lease_generation<>$2`, taskID, generation); err != nil {
			return ProvisioningLease{}, err
		}
	}
	var expiresAt time.Time
	err = tx.QueryRow(ctx, `UPDATE provisioning_tasks SET lease_owner=$2,lease_expires_at=now()+$3::interval,lease_generation=$4,updated_at=now() WHERE id=$1 RETURNING lease_expires_at`, taskID, owner, ttl.String(), generation).Scan(&expiresAt)
	if err != nil {
		return ProvisioningLease{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ProvisioningLease{}, err
	}
	return ProvisioningLease{Owner: owner, Generation: generation, ExpiresAt: expiresAt}, nil
}

func (s *Store) RenewProvisioningTaskLease(ctx context.Context, taskID string, lease ProvisioningLease, ttl time.Duration) (ProvisioningLease, error) {
	if err := validateProvisioningLeaseInput(taskID, lease.Owner, ttl); err != nil || lease.Generation < 1 {
		if err != nil {
			return ProvisioningLease{}, err
		}
		return ProvisioningLease{}, ErrInvalidInput
	}
	var expiresAt time.Time
	err := s.DB.QueryRow(ctx, `UPDATE provisioning_tasks SET lease_expires_at=now()+$4::interval,updated_at=now() WHERE id=$1 AND lease_owner=$2 AND lease_generation=$3 AND lease_expires_at>now() RETURNING lease_expires_at`, taskID, lease.Owner, lease.Generation, ttl.String()).Scan(&expiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ProvisioningLease{}, ErrProvisioningLeaseLost
	}
	if err != nil {
		return ProvisioningLease{}, err
	}
	lease.ExpiresAt = expiresAt
	return lease, nil
}

func (s *Store) ReleaseProvisioningTaskLease(ctx context.Context, taskID string, lease ProvisioningLease) error {
	if err := validateID(taskID); err != nil || strings.TrimSpace(lease.Owner) == "" || lease.Generation < 1 {
		return ErrInvalidInput
	}
	_, err := s.DB.Exec(ctx, `UPDATE provisioning_tasks SET lease_owner=NULL,lease_expires_at=NULL,updated_at=now() WHERE id=$1 AND lease_owner=$2 AND lease_generation=$3`, taskID, lease.Owner, lease.Generation)
	return err
}

func validateProvisioningLeaseInput(taskID, owner string, ttl time.Duration) error {
	if err := validateID(taskID); err != nil || strings.TrimSpace(owner) == "" || len(owner) > 120 || strings.ContainsAny(owner, "\r\n\x00") {
		return ErrInvalidInput
	}
	if ttl < 50*time.Millisecond || ttl > 10*time.Minute {
		return fmt.Errorf("%w: lease TTL must be between 50ms and 10m", ErrInvalidInput)
	}
	return nil
}
