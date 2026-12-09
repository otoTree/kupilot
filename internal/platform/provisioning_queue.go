package platform

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kubepilot/kubepilot/internal/identity"
)

type ProvisioningQueueItem struct {
	TaskID    string
	Principal identity.Principal
	CreatedAt time.Time
}

func (s *Store) NextProvisioningTask(ctx context.Context) (ProvisioningQueueItem, bool, error) {
	var item ProvisioningQueueItem
	err := s.DB.QueryRow(ctx, `
		SELECT pt.id,o.tenant_id,o.actor_id,pt.created_at
		FROM provisioning_tasks pt
		JOIN operations o ON o.id=pt.operation_id
		WHERE pt.status IN ('pending','running')
		  AND o.status IN ('pending','running')
		  AND (pt.lease_owner IS NULL OR pt.lease_expires_at<=now())
		ORDER BY pt.created_at,pt.id
		LIMIT 1`).Scan(&item.TaskID, &item.Principal.TenantID, &item.Principal.UserID, &item.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ProvisioningQueueItem{}, false, nil
	}
	if err != nil {
		return ProvisioningQueueItem{}, false, err
	}
	return item, true, nil
}
