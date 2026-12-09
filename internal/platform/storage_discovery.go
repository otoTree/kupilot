package platform

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type discoveredStorageClass struct {
	Provisioner       string   `json:"provisioner"`
	ReclaimPolicy     string   `json:"reclaim_policy"`
	VolumeBindingMode string   `json:"volume_binding_mode"`
	AllowExpansion    bool     `json:"allow_expansion"`
	AccessModes       []string `json:"access_modes"`
}

func reconcileStorageClassResource(ctx context.Context, tx pgx.Tx, clusterID string, resource AgentResourceSummaryInput) error {
	if resource.Kind != "StorageClass" {
		return nil
	}
	if resource.Namespace != "" {
		return ErrAgentMessageState
	}
	if resource.Deleted {
		rows, err := tx.Query(ctx, `UPDATE storage_profiles SET status='unavailable',last_discovered_at=now(),resource_version=resource_version+1
			WHERE cluster_id=$1 AND storage_class=$2 AND discovery_source='agent' AND status<>'unavailable' RETURNING id`, clusterID, resource.Name)
		if err != nil {
			return err
		}
		ids := []string{}
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, id := range ids {
			if err = writeStorageDiscoveryOutbox(ctx, tx, id, "storage_profile.unavailable.v1", clusterID, resource.Name); err != nil {
				return err
			}
		}
		return nil
	}
	var summary discoveredStorageClass
	decoder := json.NewDecoder(strings.NewReader(string(resource.Summary)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&summary); err != nil || !validDiscoveredStorageClass(summary) {
		return fmt.Errorf("%w: invalid StorageClass summary", ErrAgentMessageState)
	}
	profileName := boundedKubernetesName("auto-" + clusterID[:8] + "-" + resource.Name)
	profileID := uuid.NewString()
	var changedID string
	err := tx.QueryRow(ctx, `INSERT INTO storage_profiles(id,name,display_name,access_modes,capabilities,status,cluster_id,storage_class,allow_expansion,discovery_source,provisioner,volume_binding_mode,discovered_uid,last_discovered_at)
		VALUES($1,$2,$3,$4,'{}','active',$5,$3,$6,'agent',$7,$8,$9,now())
		ON CONFLICT(cluster_id,storage_class) WHERE cluster_id IS NOT NULL DO UPDATE SET access_modes=EXCLUDED.access_modes,allow_expansion=EXCLUDED.allow_expansion,
			status='active',provisioner=EXCLUDED.provisioner,volume_binding_mode=EXCLUDED.volume_binding_mode,discovered_uid=EXCLUDED.discovered_uid,
			last_discovered_at=now(),resource_version=storage_profiles.resource_version+1
		WHERE storage_profiles.discovery_source='agent' AND (storage_profiles.access_modes,storage_profiles.allow_expansion,storage_profiles.status,storage_profiles.provisioner,storage_profiles.volume_binding_mode,storage_profiles.discovered_uid)
			IS DISTINCT FROM (EXCLUDED.access_modes,EXCLUDED.allow_expansion,EXCLUDED.status,EXCLUDED.provisioner,EXCLUDED.volume_binding_mode,EXCLUDED.discovered_uid)
		RETURNING id`, profileID, profileName, resource.Name, summary.AccessModes, clusterID, summary.AllowExpansion, summary.Provisioner, summary.VolumeBindingMode, resource.UID).Scan(&changedID)
	if err == pgx.ErrNoRows {
		_, err = tx.Exec(ctx, `UPDATE storage_profiles SET last_discovered_at=now() WHERE cluster_id=$1 AND storage_class=$2 AND discovery_source='agent'`, clusterID, resource.Name)
		return err
	}
	if err != nil {
		return err
	}
	return writeStorageDiscoveryOutbox(ctx, tx, changedID, "storage_profile.discovered.v1", clusterID, resource.Name)
}

func reconcileMissingStorageClasses(ctx context.Context, tx pgx.Tx, clusterID string) error {
	rows, err := tx.Query(ctx, `UPDATE storage_profiles sp SET status='unavailable',last_discovered_at=now(),resource_version=resource_version+1
		WHERE sp.cluster_id=$1 AND sp.discovery_source='agent' AND sp.status<>'unavailable'
		AND NOT EXISTS(SELECT 1 FROM cluster_resource_summaries cr WHERE cr.cluster_id=sp.cluster_id AND cr.kind='StorageClass' AND cr.name=sp.storage_class AND cr.deleted=false)
		RETURNING sp.id,sp.storage_class`, clusterID)
	if err != nil {
		return err
	}
	type missing struct{ id, storageClass string }
	items := []missing{}
	for rows.Next() {
		var id, storageClass string
		if err = rows.Scan(&id, &storageClass); err != nil {
			rows.Close()
			return err
		}
		items = append(items, missing{id: id, storageClass: storageClass})
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, item := range items {
		if err = writeStorageDiscoveryOutbox(ctx, tx, item.id, "storage_profile.unavailable.v1", clusterID, item.storageClass); err != nil {
			return err
		}
	}
	return nil
}

func validDiscoveredStorageClass(item discoveredStorageClass) bool {
	if strings.TrimSpace(item.Provisioner) == "" || len(item.Provisioner) > 253 || (item.ReclaimPolicy != "Delete" && item.ReclaimPolicy != "Retain") || (item.VolumeBindingMode != "Immediate" && item.VolumeBindingMode != "WaitForFirstConsumer") || len(item.AccessModes) == 0 {
		return false
	}
	for _, mode := range item.AccessModes {
		if mode != "RWO" && mode != "RWX" {
			return false
		}
	}
	return true
}

func writeStorageDiscoveryOutbox(ctx context.Context, tx pgx.Tx, profileID, eventType, clusterID, storageClass string) error {
	_, err := tx.Exec(ctx, `INSERT INTO outbox_events(event_id,aggregate_type,aggregate_id,event_type,payload)
		VALUES($1,'storage_profile',$2,$3,jsonb_build_object('cluster_id',$4::text,'storage_class',$5::text))`, uuid.NewString(), profileID, eventType, clusterID, storageClass)
	return err
}
