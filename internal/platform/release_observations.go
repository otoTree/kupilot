package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kubepilot/kubepilot/internal/identity"
)

// ReleaseObservation is a tenant-safe projection built from durable Agent
// summaries. It intentionally omits the physical cluster, namespace, Pod IPs,
// node names and free-form Kubernetes Event messages.
type ReleaseObservation struct {
	ReleaseID  string                       `json:"release_id"`
	Status     string                       `json:"status"`
	Workload   *ReleaseObservationResource  `json:"workload,omitempty"`
	Pods       []ReleaseObservationResource `json:"pods"`
	Events     []ReleaseObservationResource `json:"events"`
	Metrics    ReleaseObservationMetrics    `json:"metrics"`
	ObservedAt *time.Time                   `json:"observed_at,omitempty"`
}

type ReleaseObservationResource struct {
	Kind            string          `json:"kind"`
	Name            string          `json:"name"`
	ResourceVersion string          `json:"resource_version"`
	Summary         json.RawMessage `json:"summary"`
	LastSeenAt      time.Time       `json:"last_seen_at"`
}

type ReleaseObservationMetrics struct {
	DesiredReplicas   int64 `json:"desired_replicas"`
	ReadyReplicas     int64 `json:"ready_replicas"`
	PodCount          int64 `json:"pod_count"`
	ReadyPods         int64 `json:"ready_pods"`
	ContainerRestarts int64 `json:"container_restarts"`
}

type releaseObservationRow struct {
	resource ReleaseObservationResource
	fields   map[string]any
}

func (s *Store) GetReleaseObservation(ctx context.Context, principal identity.Principal, releaseID string) (ReleaseObservation, error) {
	if err := s.requireAllowed(ctx, principal, "release", "read"); err != nil {
		return ReleaseObservation{}, err
	}
	if validateID(releaseID) != nil {
		return ReleaseObservation{}, fmt.Errorf("%w: invalid release ID", ErrInvalidInput)
	}
	var status, applicationSlug, workloadKind, environmentID string
	var clusterID *string
	err := s.DB.QueryRow(ctx, `SELECT r.status,a.slug,a.workload_kind,r.environment_id,pt.cluster_id
		FROM releases r JOIN applications a ON a.id=r.application_id
		LEFT JOIN placement_reservations pr ON pr.id=r.reservation_id
		LEFT JOIN placement_targets pt ON pt.id=pr.target_id
		WHERE r.id=$1 AND r.tenant_id=$2`, releaseID, principal.TenantID).
		Scan(&status, &applicationSlug, &workloadKind, &environmentID, &clusterID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ReleaseObservation{}, ErrNotFound
	}
	if err != nil {
		return ReleaseObservation{}, err
	}
	observation := ReleaseObservation{ReleaseID: releaseID, Status: status, Pods: []ReleaseObservationResource{}, Events: []ReleaseObservationResource{}}
	if clusterID == nil {
		return observation, nil
	}
	namespace := "kupilot-" + environmentID[:8]
	rows, err := s.DB.Query(ctx, `SELECT kind,name,resource_version,summary,last_seen_at
		FROM cluster_resource_summaries
		WHERE cluster_id=$1 AND namespace=$2 AND deleted=false AND kind IN ('Deployment','StatefulSet','Pod','Event')
		ORDER BY kind,name`, *clusterID, namespace)
	if err != nil {
		return ReleaseObservation{}, err
	}
	defer rows.Close()
	resources := make([]releaseObservationRow, 0)
	for rows.Next() {
		var row releaseObservationRow
		if err = rows.Scan(&row.resource.Kind, &row.resource.Name, &row.resource.ResourceVersion, &row.resource.Summary, &row.resource.LastSeenAt); err != nil {
			return ReleaseObservation{}, err
		}
		if err = json.Unmarshal(row.resource.Summary, &row.fields); err != nil {
			return ReleaseObservation{}, fmt.Errorf("decode persisted %s summary: %w", row.resource.Kind, err)
		}
		row.resource.Summary, err = tenantSafeObservationSummary(row.resource.Kind, row.fields)
		if err != nil {
			return ReleaseObservation{}, err
		}
		resources = append(resources, row)
	}
	if err = rows.Err(); err != nil {
		return ReleaseObservation{}, err
	}
	correlatedNames := map[string]struct{}{applicationSlug: {}}
	for _, row := range resources {
		if stringField(row.fields, "release_id") != releaseID {
			continue
		}
		switch row.resource.Kind {
		case workloadKind:
			if row.resource.Name != applicationSlug {
				continue
			}
			resource := row.resource
			observation.Workload = &resource
			observation.Metrics.DesiredReplicas = integerField(row.fields, "desired_replicas")
			observation.Metrics.ReadyReplicas = integerField(row.fields, "ready_replicas")
			observeLatest(&observation, row.resource.LastSeenAt)
		case "Pod":
			observation.Pods = append(observation.Pods, row.resource)
			observation.Metrics.PodCount++
			if stringField(row.fields, "phase") == "Running" && allContainersReady(row.fields["containers"]) {
				observation.Metrics.ReadyPods++
			}
			observation.Metrics.ContainerRestarts += containerRestarts(row.fields["containers"])
			correlatedNames[row.resource.Name] = struct{}{}
			observeLatest(&observation, row.resource.LastSeenAt)
		}
	}
	for _, row := range resources {
		if row.resource.Kind != "Event" {
			continue
		}
		regarding, _ := row.fields["regarding"].(map[string]any)
		_, nameMatch := correlatedNames[stringField(regarding, "name")]
		if !nameMatch {
			continue
		}
		observation.Events = append(observation.Events, row.resource)
		observeLatest(&observation, row.resource.LastSeenAt)
	}
	return observation, nil
}

func observeLatest(observation *ReleaseObservation, value time.Time) {
	if observation.ObservedAt == nil || value.After(*observation.ObservedAt) {
		observed := value
		observation.ObservedAt = &observed
	}
}

func stringField(value map[string]any, key string) string {
	text, _ := value[key].(string)
	return text
}

func integerField(value map[string]any, key string) int64 {
	switch number := value[key].(type) {
	case float64:
		return int64(number)
	case json.Number:
		result, _ := number.Int64()
		return result
	default:
		return 0
	}
}

func allContainersReady(value any) bool {
	containers, ok := value.([]any)
	if !ok || len(containers) == 0 {
		return false
	}
	for _, value := range containers {
		container, ok := value.(map[string]any)
		ready, _ := container["ready"].(bool)
		if !ok || !ready {
			return false
		}
	}
	return true
}

func containerRestarts(value any) int64 {
	containers, _ := value.([]any)
	var restarts int64
	for _, value := range containers {
		container, _ := value.(map[string]any)
		restarts += integerField(container, "restart_count")
	}
	return restarts
}

func tenantSafeObservationSummary(kind string, fields map[string]any) (json.RawMessage, error) {
	var projection map[string]any
	switch kind {
	case "Deployment", "StatefulSet":
		projection = map[string]any{
			"generation": integerField(fields, "generation"), "observed_generation": integerField(fields, "observed_generation"),
			"desired_replicas": integerField(fields, "desired_replicas"), "updated_replicas": integerField(fields, "updated_replicas"),
			"ready_replicas": integerField(fields, "ready_replicas"), "available_replicas": integerField(fields, "available_replicas"),
			"conditions": safeConditions(fields["conditions"]),
		}
	case "Pod":
		projection = map[string]any{
			"phase": stringField(fields, "phase"), "reason": stringField(fields, "reason"),
			"containers": safeContainers(fields["containers"]), "conditions": safeConditions(fields["conditions"]),
		}
	case "Event":
		regarding, _ := fields["regarding"].(map[string]any)
		projection = map[string]any{
			"type": stringField(fields, "type"), "reason": stringField(fields, "reason"),
			"action": stringField(fields, "action"), "count": integerField(fields, "count"),
			"regarding": map[string]string{"api_version": stringField(regarding, "api_version"), "kind": stringField(regarding, "kind"), "name": stringField(regarding, "name")},
		}
	default:
		return nil, fmt.Errorf("unsupported release observation kind %s", kind)
	}
	encoded, err := json.Marshal(projection)
	return encoded, err
}

func safeConditions(value any) []map[string]string {
	conditions, _ := value.([]any)
	result := make([]map[string]string, 0, len(conditions))
	for _, value := range conditions {
		condition, ok := value.(map[string]any)
		if !ok {
			continue
		}
		result = append(result, map[string]string{"type": stringField(condition, "type"), "status": stringField(condition, "status"), "reason": stringField(condition, "reason")})
	}
	return result
}

func safeContainers(value any) []map[string]any {
	containers, _ := value.([]any)
	result := make([]map[string]any, 0, len(containers))
	for _, value := range containers {
		container, ok := value.(map[string]any)
		if !ok {
			continue
		}
		state, _ := container["state"].(map[string]any)
		result = append(result, map[string]any{
			"name": stringField(container, "name"), "ready": container["ready"] == true,
			"restart_count": integerField(container, "restart_count"),
			"state":         map[string]string{"status": stringField(state, "status"), "reason": stringField(state, "reason"), "exit_code": stringField(state, "exit_code")},
		})
	}
	return result
}
