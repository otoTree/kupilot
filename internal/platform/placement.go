package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/kubepilot/kubepilot/internal/identity"
)

type ResourceRequest struct {
	CPUMillis   int64 `json:"cpu_millis"`
	MemoryBytes int64 `json:"memory_bytes"`
	Replicas    int   `json:"replicas"`
}

type PlacementTarget struct {
	ID              string          `json:"id"`
	EnvironmentID   string          `json:"environment_id"`
	ClusterID       string          `json:"cluster_id,omitempty"`
	Region          string          `json:"region"`
	Capabilities    json.RawMessage `json:"capabilities"`
	Status          string          `json:"status"`
	Capacity        ResourceRequest `json:"capacity"`
	Available       ResourceRequest `json:"available"`
	ResourceVersion int64           `json:"resource_version"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
}

type QuotaPolicy struct {
	ID              string          `json:"id"`
	EnvironmentID   *string         `json:"environment_id,omitempty"`
	Limit           ResourceRequest `json:"limit"`
	Used            ResourceRequest `json:"used"`
	ResourceVersion int64           `json:"resource_version"`
}

type PlacementReservation struct {
	ID          string          `json:"id"`
	ReleaseID   string          `json:"release_id"`
	TargetID    string          `json:"target_id"`
	Resources   ResourceRequest `json:"resources"`
	Status      string          `json:"status"`
	ExpiresAt   time.Time       `json:"expires_at"`
	CommittedAt *time.Time      `json:"committed_at,omitempty"`
	ReleasedAt  *time.Time      `json:"released_at,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
}

type releasePlacementSpec struct {
	PlacementTargetID    string          `json:"placement_target_id"`
	CPUMillis            int64           `json:"cpu_millis"`
	MemoryBytes          int64           `json:"memory_bytes"`
	Replicas             int             `json:"replicas"`
	RequiredCapabilities json.RawMessage `json:"required_capabilities"`
}

func (s *Store) CreatePlacementTarget(ctx context.Context, p identity.Principal, input PlacementTarget, cmd Command) (PlacementTarget, error) {
	if err := s.requireAllowed(ctx, p, "infrastructure", "manage"); err != nil {
		return PlacementTarget{}, err
	}
	if input.EnvironmentID == "" || input.ClusterID == "" || input.Region == "" || !validResources(input.Capacity) {
		return PlacementTarget{}, fmt.Errorf("%w: environment, cluster, region and positive capacity are required", ErrInvalidInput)
	}
	if len(input.Capabilities) == 0 {
		input.Capabilities = []byte(`{}`)
	}
	if !json.Valid(input.Capabilities) {
		return PlacementTarget{}, fmt.Errorf("%w: capabilities must be valid JSON", ErrInvalidInput)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return PlacementTarget{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "placement_target.create", cmd)
	if err != nil {
		return PlacementTarget{}, err
	}
	if replay != nil {
		var item PlacementTarget
		return item, json.Unmarshal(replay, &item)
	}
	input.ID = uuid.NewString()
	err = tx.QueryRow(ctx, `INSERT INTO placement_targets(id,tenant_id,environment_id,cluster_id,region,capabilities,status,cpu_millis,memory_bytes,replicas)
		SELECT $1,$2,e.id,c.id,$5,$6,'available',$7,$8,$9 FROM environments e JOIN clusters c ON c.id=$4
		JOIN provisioning_tasks task ON task.cluster_id=c.id JOIN operations o ON o.id=task.operation_id AND o.tenant_id=e.tenant_id
		WHERE e.id=$3 AND e.tenant_id=$2 AND c.status='ready'
		RETURNING id,environment_id,cluster_id,region,capabilities,status,cpu_millis,memory_bytes,replicas,cpu_millis,memory_bytes,replicas,resource_version,created_at,updated_at`,
		input.ID, p.TenantID, input.EnvironmentID, input.ClusterID, input.Region, input.Capabilities, input.Capacity.CPUMillis, input.Capacity.MemoryBytes, input.Capacity.Replicas).
		Scan(&input.ID, &input.EnvironmentID, &input.ClusterID, &input.Region, &input.Capabilities, &input.Status,
			&input.Capacity.CPUMillis, &input.Capacity.MemoryBytes, &input.Capacity.Replicas,
			&input.Available.CPUMillis, &input.Available.MemoryBytes, &input.Available.Replicas,
			&input.ResourceVersion, &input.CreatedAt, &input.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return PlacementTarget{}, fmt.Errorf("%w: environment or ready cluster was not found", ErrInvalidInput)
	}
	if err != nil {
		return PlacementTarget{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "placement_target.create", "placement_target", input.ID, cmd, map[string]any{"environment_id": input.EnvironmentID, "cluster_id": input.ClusterID, "capacity": input.Capacity}); err != nil {
		return PlacementTarget{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "placement_target.create", cmd, 201, input.ID, input); err != nil {
		return PlacementTarget{}, err
	}
	return input, tx.Commit(ctx)
}

func (s *Store) ListPlacementTargets(ctx context.Context, p identity.Principal, environmentID string, requested ResourceRequest, required json.RawMessage, includeCluster bool) ([]PlacementTarget, error) {
	if err := s.requireAllowed(ctx, p, "placement", "read"); err != nil {
		return nil, err
	}
	if environmentID == "" || requested.CPUMillis < 0 || requested.MemoryBytes < 0 || requested.Replicas < 0 {
		return nil, fmt.Errorf("%w: environment and non-negative resource request are required", ErrInvalidInput)
	}
	if len(required) == 0 {
		required = []byte(`{}`)
	}
	if !json.Valid(required) {
		return nil, fmt.Errorf("%w: required capabilities must be valid JSON", ErrInvalidInput)
	}
	rows, err := s.DB.Query(ctx, `WITH usage AS (
		SELECT target_id,COALESCE(sum(cpu_millis),0) cpu,COALESCE(sum(memory_bytes),0) memory,COALESCE(sum(replicas),0) replicas
		FROM placement_reservations WHERE tenant_id=$1 AND status IN ('reserved','committed') AND (status='committed' OR expires_at>now()) GROUP BY target_id)
		SELECT pt.id,pt.environment_id,pt.cluster_id,pt.region,pt.capabilities,pt.status,pt.cpu_millis,pt.memory_bytes,pt.replicas,
		pt.cpu_millis-COALESCE(u.cpu,0),pt.memory_bytes-COALESCE(u.memory,0),pt.replicas-COALESCE(u.replicas,0),pt.resource_version,pt.created_at,pt.updated_at
		FROM placement_targets pt JOIN clusters c ON c.id=pt.cluster_id LEFT JOIN usage u ON u.target_id=pt.id
		WHERE pt.tenant_id=$1 AND pt.environment_id=$2 AND pt.status='available' AND c.status='ready' AND pt.capabilities @> $6::jsonb
		AND pt.cpu_millis-COALESCE(u.cpu,0)>=$3 AND pt.memory_bytes-COALESCE(u.memory,0)>=$4 AND pt.replicas-COALESCE(u.replicas,0)>=$5
		ORDER BY pt.region,pt.created_at`, p.TenantID, environmentID, requested.CPUMillis, requested.MemoryBytes, requested.Replicas, required)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []PlacementTarget{}
	for rows.Next() {
		var item PlacementTarget
		if err := rows.Scan(&item.ID, &item.EnvironmentID, &item.ClusterID, &item.Region, &item.Capabilities, &item.Status,
			&item.Capacity.CPUMillis, &item.Capacity.MemoryBytes, &item.Capacity.Replicas,
			&item.Available.CPUMillis, &item.Available.MemoryBytes, &item.Available.Replicas,
			&item.ResourceVersion, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		if !includeCluster {
			item.ClusterID = ""
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) UpsertQuotaPolicy(ctx context.Context, p identity.Principal, environmentID string, limit ResourceRequest, expectedVersion int64, cmd Command) (QuotaPolicy, error) {
	if err := s.requireAllowed(ctx, p, "infrastructure", "manage"); err != nil {
		return QuotaPolicy{}, err
	}
	if environmentID == "" || !validResources(limit) || expectedVersion < 0 {
		return QuotaPolicy{}, fmt.Errorf("%w: environment, positive limit and resource version are required", ErrInvalidInput)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return QuotaPolicy{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "quota.upsert:"+environmentID, cmd)
	if err != nil {
		return QuotaPolicy{}, err
	}
	if replay != nil {
		var item QuotaPolicy
		return item, json.Unmarshal(replay, &item)
	}
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, p.TenantID+":"+environmentID); err != nil {
		return QuotaPolicy{}, err
	}
	var currentID string
	var currentVersion int64
	err = tx.QueryRow(ctx, `SELECT id,resource_version FROM quota_policies WHERE tenant_id=$1 AND environment_id=$2 FOR UPDATE`, p.TenantID, environmentID).Scan(&currentID, &currentVersion)
	var item QuotaPolicy
	item.EnvironmentID = &environmentID
	item.Limit = limit
	switch {
	case errors.Is(err, pgx.ErrNoRows) && expectedVersion == 0:
		err = tx.QueryRow(ctx, `INSERT INTO quota_policies(id,tenant_id,environment_id,cpu_millis,memory_bytes,replicas)
			SELECT $1,$2,e.id,$4,$5,$6 FROM environments e WHERE e.id=$3 AND e.tenant_id=$2
			RETURNING id,resource_version`, uuid.NewString(), p.TenantID, environmentID, limit.CPUMillis, limit.MemoryBytes, limit.Replicas).Scan(&item.ID, &item.ResourceVersion)
	case errors.Is(err, pgx.ErrNoRows):
		return QuotaPolicy{}, ErrConflict
	case err != nil:
		return QuotaPolicy{}, err
	case currentVersion != expectedVersion:
		return QuotaPolicy{}, ErrConflict
	default:
		item.ID = currentID
		err = tx.QueryRow(ctx, `UPDATE quota_policies SET cpu_millis=$1,memory_bytes=$2,replicas=$3,resource_version=resource_version+1 WHERE id=$4 RETURNING resource_version`, limit.CPUMillis, limit.MemoryBytes, limit.Replicas, currentID).Scan(&item.ResourceVersion)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return QuotaPolicy{}, ErrNotFound
	}
	if err != nil {
		return QuotaPolicy{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "quota.upsert", "quota_policy", item.ID, cmd, map[string]any{"environment_id": environmentID, "limit": limit}); err != nil {
		return QuotaPolicy{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "quota.upsert:"+environmentID, cmd, 200, item.ID, item); err != nil {
		return QuotaPolicy{}, err
	}
	return item, tx.Commit(ctx)
}

func (s *Store) GetQuotaPolicy(ctx context.Context, p identity.Principal, environmentID string) (QuotaPolicy, error) {
	if err := s.requireAllowed(ctx, p, "quota", "read"); err != nil {
		return QuotaPolicy{}, err
	}
	var item QuotaPolicy
	item.EnvironmentID = &environmentID
	err := s.DB.QueryRow(ctx, `SELECT q.id,q.cpu_millis,q.memory_bytes,q.replicas,q.resource_version,
		COALESCE(sum(r.cpu_millis) FILTER (WHERE r.status IN ('reserved','committed') AND (r.status='committed' OR r.expires_at>now())),0),
		COALESCE(sum(r.memory_bytes) FILTER (WHERE r.status IN ('reserved','committed') AND (r.status='committed' OR r.expires_at>now())),0),
		COALESCE(sum(r.replicas) FILTER (WHERE r.status IN ('reserved','committed') AND (r.status='committed' OR r.expires_at>now())),0)
		FROM quota_policies q LEFT JOIN placement_targets rt ON rt.environment_id=q.environment_id LEFT JOIN placement_reservations r ON r.tenant_id=q.tenant_id AND r.target_id=rt.id
		WHERE q.tenant_id=$1 AND q.environment_id=$2 GROUP BY q.id`, p.TenantID, environmentID).
		Scan(&item.ID, &item.Limit.CPUMillis, &item.Limit.MemoryBytes, &item.Limit.Replicas, &item.ResourceVersion, &item.Used.CPUMillis, &item.Used.MemoryBytes, &item.Used.Replicas)
	if errors.Is(err, pgx.ErrNoRows) {
		return QuotaPolicy{}, ErrNotFound
	}
	return item, err
}

func reserveReleaseCapacity(ctx context.Context, tx pgx.Tx, p identity.Principal, releaseID string, ttl time.Duration) (PlacementReservation, error) {
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, p.TenantID); err != nil {
		return PlacementReservation{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE placement_reservations SET status='expired' WHERE tenant_id=$1 AND status='reserved' AND expires_at<=now()`, p.TenantID); err != nil {
		return PlacementReservation{}, err
	}
	var environmentID string
	var desired json.RawMessage
	var existingID *string
	err := tx.QueryRow(ctx, `SELECT environment_id,desired_spec,reservation_id FROM releases WHERE id=$1 AND tenant_id=$2 AND status='ready' FOR UPDATE`, releaseID, p.TenantID).Scan(&environmentID, &desired, &existingID)
	if errors.Is(err, pgx.ErrNoRows) {
		return PlacementReservation{}, fmt.Errorf("%w: release is not ready", ErrConflict)
	}
	if err != nil {
		return PlacementReservation{}, err
	}
	if existingID != nil {
		return loadReservation(ctx, tx, p.TenantID, *existingID)
	}
	var spec releasePlacementSpec
	if err := json.Unmarshal(desired, &spec); err != nil || spec.PlacementTargetID == "" || !validResources(ResourceRequest{spec.CPUMillis, spec.MemoryBytes, spec.Replicas}) {
		return PlacementReservation{}, fmt.Errorf("%w: desired_spec requires placement_target_id and positive resources", ErrInvalidInput)
	}
	request := ResourceRequest{CPUMillis: spec.CPUMillis, MemoryBytes: spec.MemoryBytes, Replicas: spec.Replicas}
	if len(spec.RequiredCapabilities) == 0 || string(spec.RequiredCapabilities) == "null" {
		spec.RequiredCapabilities = []byte(`{}`)
	}
	var quota ResourceRequest
	err = tx.QueryRow(ctx, `SELECT cpu_millis,memory_bytes,replicas FROM quota_policies WHERE tenant_id=$1 AND environment_id=$2 FOR UPDATE`, p.TenantID, environmentID).Scan(&quota.CPUMillis, &quota.MemoryBytes, &quota.Replicas)
	if errors.Is(err, pgx.ErrNoRows) {
		return PlacementReservation{}, fmt.Errorf("%w: environment quota is not configured", ErrConflict)
	}
	if err != nil {
		return PlacementReservation{}, err
	}
	var tenantUsed ResourceRequest
	if err = tx.QueryRow(ctx, `SELECT COALESCE(sum(r.cpu_millis),0),COALESCE(sum(r.memory_bytes),0),COALESCE(sum(r.replicas),0) FROM placement_reservations r JOIN placement_targets pt ON pt.id=r.target_id WHERE r.tenant_id=$1 AND pt.environment_id=$2 AND r.status IN ('reserved','committed')`, p.TenantID, environmentID).Scan(&tenantUsed.CPUMillis, &tenantUsed.MemoryBytes, &tenantUsed.Replicas); err != nil {
		return PlacementReservation{}, err
	}
	if !fits(quota, tenantUsed, request) {
		return PlacementReservation{}, fmt.Errorf("%w: tenant quota exceeded", ErrConflict)
	}
	var capacity, targetUsed ResourceRequest
	err = tx.QueryRow(ctx, `SELECT pt.cpu_millis,pt.memory_bytes,pt.replicas,
		COALESCE(sum(r.cpu_millis) FILTER (WHERE r.status IN ('reserved','committed')),0),COALESCE(sum(r.memory_bytes) FILTER (WHERE r.status IN ('reserved','committed')),0),COALESCE(sum(r.replicas) FILTER (WHERE r.status IN ('reserved','committed')),0)
		FROM placement_targets pt JOIN clusters c ON c.id=pt.cluster_id LEFT JOIN placement_reservations r ON r.target_id=pt.id
		WHERE pt.id=$1 AND pt.tenant_id=$2 AND pt.environment_id=$3 AND pt.status='available' AND c.status='ready' AND pt.capabilities @> $4::jsonb GROUP BY pt.id`, spec.PlacementTargetID, p.TenantID, environmentID, spec.RequiredCapabilities).
		Scan(&capacity.CPUMillis, &capacity.MemoryBytes, &capacity.Replicas, &targetUsed.CPUMillis, &targetUsed.MemoryBytes, &targetUsed.Replicas)
	if errors.Is(err, pgx.ErrNoRows) {
		return PlacementReservation{}, fmt.Errorf("%w: placement target is unavailable or lacks capabilities", ErrConflict)
	}
	if err != nil {
		return PlacementReservation{}, err
	}
	if !fits(capacity, targetUsed, request) {
		return PlacementReservation{}, fmt.Errorf("%w: placement target capacity exceeded", ErrConflict)
	}
	item := PlacementReservation{ID: uuid.NewString(), ReleaseID: releaseID, TargetID: spec.PlacementTargetID, Resources: request}
	resources, _ := json.Marshal(request)
	err = tx.QueryRow(ctx, `INSERT INTO placement_reservations(id,tenant_id,target_id,release_id,resources,status,expires_at,cpu_millis,memory_bytes,replicas)
		VALUES($1,$2,$3,$4,$5,'reserved',now()+make_interval(secs=>$6),$7,$8,$9)
		RETURNING status,expires_at,committed_at,released_at,created_at`, item.ID, p.TenantID, item.TargetID, releaseID, resources, int64(ttl/time.Second), request.CPUMillis, request.MemoryBytes, request.Replicas).
		Scan(&item.Status, &item.ExpiresAt, &item.CommittedAt, &item.ReleasedAt, &item.CreatedAt)
	if err != nil {
		return PlacementReservation{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE releases SET reservation_id=$1 WHERE id=$2`, item.ID, releaseID); err != nil {
		return PlacementReservation{}, err
	}
	return item, nil
}

func loadReservation(ctx context.Context, tx pgx.Tx, tenantID, id string) (PlacementReservation, error) {
	var item PlacementReservation
	err := tx.QueryRow(ctx, `SELECT id,release_id,target_id,cpu_millis,memory_bytes,replicas,status,expires_at,committed_at,released_at,created_at FROM placement_reservations WHERE id=$1 AND tenant_id=$2`, id, tenantID).
		Scan(&item.ID, &item.ReleaseID, &item.TargetID, &item.Resources.CPUMillis, &item.Resources.MemoryBytes, &item.Resources.Replicas, &item.Status, &item.ExpiresAt, &item.CommittedAt, &item.ReleasedAt, &item.CreatedAt)
	return item, err
}

func validResources(value ResourceRequest) bool {
	return value.CPUMillis > 0 && value.MemoryBytes > 0 && value.Replicas > 0
}

func fits(limit, used, requested ResourceRequest) bool {
	return used.CPUMillis <= limit.CPUMillis-requested.CPUMillis && used.MemoryBytes <= limit.MemoryBytes-requested.MemoryBytes && int64(used.Replicas) <= int64(limit.Replicas-requested.Replicas)
}
