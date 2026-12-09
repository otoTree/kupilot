package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type releaseVolumeMount struct {
	VolumeID   string `json:"volume_id"`
	Name       string `json:"name"`
	PVCName    string `json:"pvc_name"`
	MountPath  string `json:"mount_path"`
	AccessMode string `json:"access_mode"`
}

func snapshotReleaseVolumes(ctx context.Context, tx pgx.Tx, tenantID, applicationID, environmentID string, desired json.RawMessage) ([]releaseVolumeMount, error) {
	rows, err := tx.Query(ctx, `SELECT av.id,av.name,vb.pvc_name,av.mount_path,av.access_mode,vb.cluster_id
		FROM application_volumes av JOIN volume_bindings vb ON vb.volume_id=av.id AND vb.status='bound'
		WHERE av.tenant_id=$1 AND av.application_id=$2 AND av.environment_id=$3 AND av.status='bound'
		ORDER BY av.name,av.id`, tenantID, applicationID, environmentID)
	if err != nil {
		return nil, err
	}
	type boundVolume struct {
		releaseVolumeMount
		clusterID string
	}
	bound := []boundVolume{}
	for rows.Next() {
		var item boundVolume
		if err = rows.Scan(&item.VolumeID, &item.Name, &item.PVCName, &item.MountPath, &item.AccessMode, &item.clusterID); err != nil {
			rows.Close()
			return nil, err
		}
		bound = append(bound, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(bound) == 0 {
		return []releaseVolumeMount{}, nil
	}
	if len(bound) > 16 {
		return nil, fmt.Errorf("%w: a release supports at most 16 bound volumes", ErrConflict)
	}
	var spec releasePlacementSpec
	if err = json.Unmarshal(desired, &spec); err != nil || uuid.Validate(spec.PlacementTargetID) != nil {
		return nil, fmt.Errorf("%w: bound volumes require an explicit placement target", ErrConflict)
	}
	var targetClusterID string
	err = tx.QueryRow(ctx, `SELECT cluster_id FROM placement_targets WHERE id=$1 AND tenant_id=$2 AND environment_id=$3 AND status='available'`, spec.PlacementTargetID, tenantID, environmentID).Scan(&targetClusterID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("%w: bound volumes do not have a compatible placement target", ErrConflict)
	}
	if err != nil {
		return nil, err
	}
	items := make([]releaseVolumeMount, 0, len(bound))
	mountPaths := map[string]struct{}{}
	for _, volume := range bound {
		if volume.clusterID != targetClusterID {
			return nil, fmt.Errorf("%w: a bound volume belongs to a different cluster", ErrConflict)
		}
		if volume.AccessMode == "RWO" && spec.Replicas > 1 {
			return nil, fmt.Errorf("%w: RWO volume cannot be attached to a multi-replica release", ErrConflict)
		}
		if _, exists := mountPaths[volume.MountPath]; exists || !safeVolumeMountPath(volume.MountPath) {
			return nil, fmt.Errorf("%w: volume mount paths must be unique and safe", ErrConflict)
		}
		mountPaths[volume.MountPath] = struct{}{}
		volume.Name = boundedKubernetesName(volume.Name)
		items = append(items, volume.releaseVolumeMount)
	}
	return items, nil
}

func safeVolumeMountPath(value string) bool {
	if value != strings.TrimSpace(value) {
		return false
	}
	if !strings.HasPrefix(value, "/") || value == "/" || strings.Contains(value, "..") {
		return false
	}
	for _, prefix := range []string{"/proc", "/sys", "/dev", "/etc/kubernetes", "/var/run/secrets"} {
		if value == prefix || strings.HasPrefix(value, prefix+"/") {
			return false
		}
	}
	return true
}
