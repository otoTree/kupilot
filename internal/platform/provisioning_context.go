package platform

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/kubepilot/kubepilot/internal/identity"
)

type ProvisioningHost struct {
	Host Host
	Role string
}

type ProvisioningExecutionContext struct {
	Task    ProvisioningTask
	Cluster Cluster
	Hosts   []ProvisioningHost
}

func (s *Store) GetProvisioningExecutionContext(ctx context.Context, principal identity.Principal, taskID string) (ProvisioningExecutionContext, error) {
	if err := validateID(taskID); err != nil {
		return ProvisioningExecutionContext{}, err
	}
	if err := s.requireAllowed(ctx, principal, "provisioning", "manage"); err != nil {
		return ProvisioningExecutionContext{}, err
	}
	var result ProvisioningExecutionContext
	err := s.DB.QueryRow(ctx, `
		SELECT pt.id,pt.cluster_id,pt.status,pt.operation_id,pt.current_step,pt.created_at,pt.updated_at,
		       c.id,c.name,c.distribution,c.kubernetes_version,c.region,c.status,COALESCE(c.agent_id,''),c.health_summary,c.resource_version,c.created_at,c.updated_at
		FROM provisioning_tasks pt
		JOIN operations o ON o.id=pt.operation_id
		JOIN clusters c ON c.id=pt.cluster_id
		WHERE pt.id=$1 AND o.tenant_id=$2`, taskID, principal.TenantID).Scan(
		&result.Task.ID, &result.Task.ClusterID, &result.Task.Status, &result.Task.OperationID, &result.Task.CurrentStep, &result.Task.CreatedAt, &result.Task.UpdatedAt,
		&result.Cluster.ID, &result.Cluster.Name, &result.Cluster.Distribution, &result.Cluster.KubernetesVersion, &result.Cluster.Region, &result.Cluster.Status, &result.Cluster.AgentID, &result.Cluster.HealthSummary, &result.Cluster.ResourceVersion, &result.Cluster.CreatedAt, &result.Cluster.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return ProvisioningExecutionContext{}, ErrNotFound
	}
	if err != nil {
		return ProvisioningExecutionContext{}, err
	}
	rows, err := s.DB.Query(ctx, `
		SELECT h.id,h.name,h.address,h.username,h.region,COALESCE(h.zone,''),COALESCE(h.os,''),COALESCE(h.arch,''),h.status,
		       COALESCE(h.host_key_fingerprint,''),h.ssh_port,h.credential_profile_id,h.bastion_profile_id,h.resource_version,COALESCE(h.last_error,''),ch.role
		FROM cluster_hosts ch JOIN hosts h ON h.id=ch.host_id
		WHERE ch.cluster_id=$1
		ORDER BY CASE ch.role WHEN 'server' THEN 0 ELSE 1 END,h.id`, result.Cluster.ID)
	if err != nil {
		return ProvisioningExecutionContext{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var item ProvisioningHost
		if err := rows.Scan(&item.Host.ID, &item.Host.Name, &item.Host.Address, &item.Host.Username, &item.Host.Region, &item.Host.Zone, &item.Host.OS, &item.Host.Arch, &item.Host.Status, &item.Host.HostKeyFingerprint, &item.Host.SSHPort, &item.Host.CredentialProfileID, &item.Host.BastionProfileID, &item.Host.ResourceVersion, &item.Host.LastError, &item.Role); err != nil {
			return ProvisioningExecutionContext{}, err
		}
		result.Hosts = append(result.Hosts, item)
	}
	return result, rows.Err()
}
