package platform

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/kubepilot/kubepilot/internal/identity"
)

type ClusterResourceSummary struct {
	ClusterID       string          `json:"cluster_id"`
	APIVersion      string          `json:"api_version"`
	Kind            string          `json:"kind"`
	Namespace       string          `json:"namespace"`
	Name            string          `json:"name"`
	UID             string          `json:"uid"`
	ResourceVersion string          `json:"resource_version"`
	Summary         json.RawMessage `json:"summary"`
	SnapshotID      string          `json:"snapshot_id"`
	Deleted         bool            `json:"deleted"`
	LastSeenAt      time.Time       `json:"last_seen_at"`
}

func (s *Store) ListClusterResourceSummaries(ctx context.Context, principal identity.Principal, clusterID, kind, namespace string, includeDeleted bool) ([]ClusterResourceSummary, error) {
	if err := validateID(clusterID); err != nil {
		return nil, err
	}
	if err := s.requireAllowed(ctx, principal, "cluster_resource", "read"); err != nil {
		return nil, err
	}
	kind = strings.TrimSpace(kind)
	namespace = strings.TrimSpace(namespace)
	rows, err := s.DB.Query(ctx, `SELECT cluster_id,api_version,kind,namespace,name,uid,resource_version,summary,snapshot_id,deleted,last_seen_at FROM cluster_resource_summaries WHERE cluster_id=$1 AND ($2='' OR kind=$2) AND ($3='' OR namespace=$3) AND ($4 OR deleted=false) ORDER BY kind,namespace,name`, clusterID, kind, namespace, includeDeleted)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]ClusterResourceSummary, 0)
	for rows.Next() {
		var item ClusterResourceSummary
		if err := rows.Scan(&item.ClusterID, &item.APIVersion, &item.Kind, &item.Namespace, &item.Name, &item.UID, &item.ResourceVersion, &item.Summary, &item.SnapshotID, &item.Deleted, &item.LastSeenAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
