package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/kubepilot/kubepilot/internal/identity"
	utilvalidation "k8s.io/apimachinery/pkg/util/validation"
)

type CredentialProfile struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Type      string    `json:"type"`
	SecretRef string    `json:"secret_ref"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}
type Host struct {
	ID                  string  `json:"id"`
	Name                string  `json:"name"`
	Address             string  `json:"address"`
	Username            string  `json:"username"`
	Region              string  `json:"region"`
	Zone                string  `json:"zone,omitempty"`
	OS                  string  `json:"os,omitempty"`
	Arch                string  `json:"arch,omitempty"`
	Status              string  `json:"status"`
	HostKeyFingerprint  string  `json:"host_key_fingerprint,omitempty"`
	SSHPort             int     `json:"ssh_port"`
	CredentialProfileID string  `json:"credential_profile_id"`
	BastionProfileID    *string `json:"bastion_profile_id,omitempty"`
	ResourceVersion     int64   `json:"resource_version"`
	LastError           string  `json:"last_error,omitempty"`
}
type Cluster struct {
	ID                string          `json:"id"`
	Name              string          `json:"name"`
	Distribution      string          `json:"distribution"`
	KubernetesVersion string          `json:"kubernetes_version"`
	Region            string          `json:"region"`
	Status            string          `json:"status"`
	AgentID           string          `json:"agent_id,omitempty"`
	HealthSummary     json.RawMessage `json:"health_summary"`
	ResourceVersion   int64           `json:"resource_version"`
	CreatedAt         time.Time       `json:"created_at"`
	UpdatedAt         time.Time       `json:"updated_at"`
}
type ProvisioningTask struct {
	ID          string    `json:"id"`
	ClusterID   string    `json:"cluster_id"`
	Status      string    `json:"status"`
	OperationID string    `json:"operation_id"`
	CurrentStep int       `json:"current_step"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}
type Artifact struct {
	ID              string          `json:"id"`
	ApplicationID   string          `json:"application_id"`
	ImageRepository string          `json:"image_repository"`
	ImageDigest     string          `json:"image_digest"`
	DisplayTag      string          `json:"display_tag,omitempty"`
	CommitSHA       string          `json:"commit_sha,omitempty"`
	ScanStatus      string          `json:"scan_status"`
	SignatureStatus string          `json:"signature_status"`
	TestStatus      string          `json:"test_status"`
	Metadata        json.RawMessage `json:"metadata"`
	CreatedAt       time.Time       `json:"created_at"`
}
type Release struct {
	ID                  string          `json:"id"`
	ApplicationID       string          `json:"application_id"`
	EnvironmentID       string          `json:"environment_id"`
	ArtifactID          string          `json:"artifact_id"`
	Strategy            string          `json:"strategy"`
	Status              string          `json:"status"`
	Revision            int64           `json:"revision"`
	RequestedBy         string          `json:"requested_by"`
	ReservationID       *string         `json:"reservation_id,omitempty"`
	RollbackOfReleaseID *string         `json:"rollback_of_release_id,omitempty"`
	RollbackTargetID    *string         `json:"rollback_target_release_id,omitempty"`
	DesiredSpec         json.RawMessage `json:"desired_spec"`
	ResourceVersion     int64           `json:"resource_version"`
	CreatedAt           time.Time       `json:"created_at"`
	UpdatedAt           time.Time       `json:"updated_at"`
}
type Approval struct {
	ID               string     `json:"id"`
	ReleaseID        string     `json:"release_id"`
	RequestedBy      string     `json:"requested_by"`
	ApproverID       *string    `json:"approver_id,omitempty"`
	Status           string     `json:"status"`
	Decision         string     `json:"decision,omitempty"`
	Comment          string     `json:"comment,omitempty"`
	SnapshotChecksum string     `json:"snapshot_checksum"`
	ExpiresAt        time.Time  `json:"expires_at"`
	DecidedAt        *time.Time `json:"decided_at,omitempty"`
	RevokedAt        *time.Time `json:"revoked_at,omitempty"`
	RevokeReason     string     `json:"revoke_reason,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
}
type Exposure struct {
	ID              string `json:"id"`
	ApplicationID   string `json:"application_id"`
	EnvironmentID   string `json:"environment_id"`
	Type            string `json:"type"`
	Protocol        string `json:"protocol"`
	Status          string `json:"status"`
	ServicePort     int    `json:"service_port"`
	ResourceVersion int64  `json:"resource_version"`
}
type DomainBinding struct {
	ID                string          `json:"id"`
	ExposureID        string          `json:"exposure_id"`
	FQDN              string          `json:"fqdn"`
	DomainType        string          `json:"domain_type"`
	OwnershipStatus   string          `json:"ownership_status"`
	VerificationName  string          `json:"verification_record_name,omitempty"`
	VerificationValue string          `json:"verification_record_value,omitempty"`
	VerifiedAt        *time.Time      `json:"verified_at,omitempty"`
	Status            string          `json:"status"`
	DNSStatus         string          `json:"dns_status"`
	TLSStatus         string          `json:"tls_status"`
	GatewayStatus     string          `json:"gateway_status"`
	BackendStatus     string          `json:"backend_status"`
	ServiceName       string          `json:"service_name,omitempty"`
	RouteName         string          `json:"route_name,omitempty"`
	CertificateName   string          `json:"certificate_name,omitempty"`
	LastReconciledAt  *time.Time      `json:"last_reconciled_at,omitempty"`
	Diagnostics       json.RawMessage `json:"diagnostics"`
	ResourceVersion   int64           `json:"resource_version"`
}
type ApplicationVolume struct {
	ID                     string     `json:"id"`
	ApplicationID          string     `json:"application_id"`
	EnvironmentID          string     `json:"environment_id"`
	Name                   string     `json:"name"`
	Type                   string     `json:"type"`
	AccessMode             string     `json:"access_mode"`
	MountPath              string     `json:"mount_path"`
	ExistingClaim          string     `json:"existing_claim,omitempty"`
	RetentionPolicy        string     `json:"retention_policy"`
	Status                 string     `json:"status"`
	CapacityBytes          int64      `json:"capacity_bytes"`
	RequestedCapacityBytes int64      `json:"requested_capacity_bytes"`
	ObservedCapacityBytes  int64      `json:"observed_capacity_bytes"`
	ExpansionStatus        string     `json:"expansion_status"`
	StorageProfileID       *string    `json:"storage_profile_id,omitempty"`
	ResourceVersion        int64      `json:"resource_version"`
	DetachedAt             *time.Time `json:"detached_at,omitempty"`
	DeletedAt              *time.Time `json:"deleted_at,omitempty"`
}

func (s *Store) ListCredentialProfiles(ctx context.Context, p identity.Principal) ([]CredentialProfile, error) {
	if err := s.requireAllowed(ctx, p, "infrastructure", "read"); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT id,name,type,secret_ref,status,created_at FROM credential_profiles ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []CredentialProfile{}
	for rows.Next() {
		var v CredentialProfile
		if err := rows.Scan(&v.ID, &v.Name, &v.Type, &v.SecretRef, &v.Status, &v.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

func (s *Store) CreateCredentialProfile(ctx context.Context, p identity.Principal, name, typ, secretRef string, cmd Command) (CredentialProfile, error) {
	if err := s.requireAllowed(ctx, p, "infrastructure", "manage"); err != nil {
		return CredentialProfile{}, err
	}
	if strings.TrimSpace(name) == "" || strings.TrimSpace(secretRef) == "" || !map[string]bool{"password": true, "private_key": true, "platform_key": true, "vault": true}[typ] {
		return CredentialProfile{}, fmt.Errorf("%w: invalid credential profile", ErrInvalidInput)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return CredentialProfile{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "credential.create", cmd)
	if err != nil {
		return CredentialProfile{}, err
	}
	if replay != nil {
		var v CredentialProfile
		return v, json.Unmarshal(replay, &v)
	}
	var v CredentialProfile
	err = tx.QueryRow(ctx, `INSERT INTO credential_profiles(id,name,type,secret_ref) VALUES($1,$2,$3,$4) RETURNING id,name,type,secret_ref,status,created_at`, uuid.NewString(), name, typ, secretRef).Scan(&v.ID, &v.Name, &v.Type, &v.SecretRef, &v.Status, &v.CreatedAt)
	if err != nil {
		return v, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "credential.create", "credential_profile", v.ID, cmd, map[string]string{"name": name, "type": typ}); err != nil {
		return v, err
	}
	if err = completeIdempotency(ctx, tx, p, "credential.create", cmd, 201, v.ID, v); err != nil {
		return v, err
	}
	return v, tx.Commit(ctx)
}

func (s *Store) ListHosts(ctx context.Context, p identity.Principal) ([]Host, error) {
	if err := s.requireAllowed(ctx, p, "host", "read"); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT id,name,address,ssh_port,username,credential_profile_id,bastion_profile_id,host_key_fingerprint,os,arch,region,zone,status,last_error,resource_version FROM hosts ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Host{}
	for rows.Next() {
		var v Host
		if err := rows.Scan(&v.ID, &v.Name, &v.Address, &v.SSHPort, &v.Username, &v.CredentialProfileID, &v.BastionProfileID, &v.HostKeyFingerprint, &v.OS, &v.Arch, &v.Region, &v.Zone, &v.Status, &v.LastError, &v.ResourceVersion); err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

func (s *Store) CreateHost(ctx context.Context, p identity.Principal, input Host, cmd Command) (Host, error) {
	if err := s.requireAllowed(ctx, p, "host", "manage"); err != nil {
		return Host{}, err
	}
	if input.Name == "" || input.Address == "" || input.Username == "" || input.CredentialProfileID == "" || input.Region == "" {
		return Host{}, fmt.Errorf("%w: host name, address, username, credential_profile_id and region are required", ErrInvalidInput)
	}
	if input.SSHPort == 0 {
		input.SSHPort = 22
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return Host{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "host.create", cmd)
	if err != nil {
		return Host{}, err
	}
	if replay != nil {
		var v Host
		return v, json.Unmarshal(replay, &v)
	}
	err = tx.QueryRow(ctx, `INSERT INTO hosts(id,name,address,ssh_port,username,credential_profile_id,bastion_profile_id,region,zone,status) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,'unknown') RETURNING id,name,address,ssh_port,username,credential_profile_id,bastion_profile_id,COALESCE(host_key_fingerprint,''),COALESCE(os,''),COALESCE(arch,''),region,COALESCE(zone,''),status,COALESCE(last_error,''),resource_version`, uuid.NewString(), input.Name, input.Address, input.SSHPort, input.Username, input.CredentialProfileID, input.BastionProfileID, input.Region, input.Zone).Scan(&input.ID, &input.Name, &input.Address, &input.SSHPort, &input.Username, &input.CredentialProfileID, &input.BastionProfileID, &input.HostKeyFingerprint, &input.OS, &input.Arch, &input.Region, &input.Zone, &input.Status, &input.LastError, &input.ResourceVersion)
	if err != nil {
		return Host{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "host.create", "host", input.ID, cmd, map[string]string{"address": input.Address, "region": input.Region}); err != nil {
		return Host{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "host.create", cmd, 201, input.ID, input); err != nil {
		return Host{}, err
	}
	return input, tx.Commit(ctx)
}

func (s *Store) ListClusters(ctx context.Context, p identity.Principal) ([]Cluster, error) {
	if err := s.requireAllowed(ctx, p, "cluster", "read"); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT id,name,distribution,kubernetes_version,region,status,COALESCE(agent_id,''),health_summary,resource_version,created_at,updated_at FROM clusters ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Cluster{}
	for rows.Next() {
		var v Cluster
		if err := rows.Scan(&v.ID, &v.Name, &v.Distribution, &v.KubernetesVersion, &v.Region, &v.Status, &v.AgentID, &v.HealthSummary, &v.ResourceVersion, &v.CreatedAt, &v.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

func (s *Store) CreateCluster(ctx context.Context, p identity.Principal, input Cluster, hostIDs []string, cmd Command) (Cluster, Operation, error) {
	if err := s.requireAllowed(ctx, p, "cluster", "manage"); err != nil {
		return Cluster{}, Operation{}, err
	}
	if input.Name == "" || input.KubernetesVersion == "" || input.Region == "" {
		return Cluster{}, Operation{}, fmt.Errorf("%w: cluster name, version and region are required", ErrInvalidInput)
	}
	if input.Distribution == "" {
		input.Distribution = "rke2"
	}
	if input.HealthSummary == nil {
		input.HealthSummary = []byte(`{}`)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return Cluster{}, Operation{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "cluster.create", cmd)
	if err != nil {
		return Cluster{}, Operation{}, err
	}
	if replay != nil {
		var v struct {
			Cluster   Cluster   `json:"cluster"`
			Operation Operation `json:"operation"`
		}
		if err = json.Unmarshal(replay, &v); err != nil {
			return Cluster{}, Operation{}, err
		}
		return v.Cluster, v.Operation, nil
	}
	clusterID := uuid.NewString()
	err = tx.QueryRow(ctx, `INSERT INTO clusters(id,name,distribution,kubernetes_version,region,health_summary) VALUES($1,$2,$3,$4,$5,$6) RETURNING id,name,distribution,kubernetes_version,region,status,COALESCE(agent_id,''),health_summary,resource_version,created_at,updated_at`, clusterID, input.Name, input.Distribution, input.KubernetesVersion, input.Region, input.HealthSummary).Scan(&input.ID, &input.Name, &input.Distribution, &input.KubernetesVersion, &input.Region, &input.Status, &input.AgentID, &input.HealthSummary, &input.ResourceVersion, &input.CreatedAt, &input.UpdatedAt)
	if err != nil {
		return Cluster{}, Operation{}, err
	}
	for i, h := range hostIDs {
		role := "worker"
		if i == 0 {
			role = "server"
		}
		if _, err = tx.Exec(ctx, `INSERT INTO cluster_hosts(cluster_id,host_id,role) VALUES($1,$2,$3)`, clusterID, h, role); err != nil {
			return Cluster{}, Operation{}, err
		}
	}
	op := Operation{ID: uuid.NewString(), ResourceType: "cluster", ResourceID: &clusterID, OperationType: "cluster.provision", Status: "pending", Progress: 0, IdempotencyKey: cmd.IdempotencyKey}
	err = tx.QueryRow(ctx, `INSERT INTO operations(id,tenant_id,actor_id,request_id,resource_type,resource_id,operation_type,status,progress,idempotency_key,request_hash) VALUES($1,$2,$3,$4,$5,$6,$7,'pending',0,$8,$9) RETURNING created_at,updated_at`, op.ID, p.TenantID, p.UserID, cmd.RequestID, op.ResourceType, clusterID, op.OperationType, cmd.IdempotencyKey, cmd.RequestHash).Scan(&op.CreatedAt, &op.UpdatedAt)
	if err != nil {
		return Cluster{}, Operation{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO operation_events(operation_id,sequence,status,progress,message) VALUES($1,1,'pending',0,'cluster provisioning queued')`, op.ID)
	if err != nil {
		return Cluster{}, Operation{}, err
	}
	taskID := uuid.NewString()
	_, err = tx.Exec(ctx, `INSERT INTO provisioning_tasks(id,cluster_id,operation_id,type,input_hash) VALUES($1,$2,$3,'cluster_provision',$4)`, taskID, clusterID, op.ID, cmd.RequestHash)
	if err != nil {
		return Cluster{}, Operation{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "cluster.create", "cluster", clusterID, cmd, map[string]any{"host_ids": hostIDs, "operation_id": op.ID}); err != nil {
		return Cluster{}, Operation{}, err
	}
	payload, _ := json.Marshal(map[string]any{"cluster": input, "operation": op})
	if _, err = tx.Exec(ctx, `UPDATE idempotency_records SET response_status=202,response_body=$1,resource_id=$2,completed_at=now() WHERE tenant_id=$3 AND operation='cluster.create' AND idempotency_key=$4`, payload, clusterID, p.TenantID, cmd.IdempotencyKey); err != nil {
		return Cluster{}, Operation{}, err
	}
	return input, op, tx.Commit(ctx)
}

func (s *Store) GetProvisioningTask(ctx context.Context, p identity.Principal, id string) (ProvisioningTask, error) {
	if err := s.requireAllowed(ctx, p, "provisioning", "read"); err != nil {
		return ProvisioningTask{}, err
	}
	var v ProvisioningTask
	err := s.DB.QueryRow(ctx, `SELECT pt.id,pt.cluster_id,pt.status,pt.operation_id,pt.current_step,pt.created_at,pt.updated_at FROM provisioning_tasks pt JOIN operations o ON o.id=pt.operation_id WHERE pt.id=$1 AND o.tenant_id=$2`, id, p.TenantID).Scan(&v.ID, &v.ClusterID, &v.Status, &v.OperationID, &v.CurrentStep, &v.CreatedAt, &v.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, ErrNotFound
	}
	return v, err
}

func (s *Store) CreateArtifact(ctx context.Context, p identity.Principal, input Artifact, cmd Command) (Artifact, error) {
	if err := s.requireAllowed(ctx, p, "artifact", "create"); err != nil {
		return Artifact{}, err
	}
	if input.ApplicationID == "" || input.ImageRepository == "" || !strings.HasPrefix(input.ImageDigest, "sha256:") {
		return Artifact{}, fmt.Errorf("%w: immutable image digest is required", ErrInvalidInput)
	}
	if input.Metadata == nil {
		input.Metadata = []byte(`{}`)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return Artifact{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "artifact.create", cmd)
	if err != nil {
		return Artifact{}, err
	}
	if replay != nil {
		var v Artifact
		return v, json.Unmarshal(replay, &v)
	}
	err = tx.QueryRow(ctx, `INSERT INTO artifacts(id,tenant_id,application_id,image_repository,image_digest,display_tag,commit_sha,metadata) VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id,application_id,image_repository,image_digest,COALESCE(display_tag,''),COALESCE(commit_sha,''),scan_status,signature_status,test_status,metadata,created_at`, uuid.NewString(), p.TenantID, input.ApplicationID, input.ImageRepository, input.ImageDigest, input.DisplayTag, input.CommitSHA, input.Metadata).Scan(&input.ID, &input.ApplicationID, &input.ImageRepository, &input.ImageDigest, &input.DisplayTag, &input.CommitSHA, &input.ScanStatus, &input.SignatureStatus, &input.TestStatus, &input.Metadata, &input.CreatedAt)
	if err != nil {
		return Artifact{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "artifact.create", "artifact", input.ID, cmd, map[string]string{"digest": input.ImageDigest}); err != nil {
		return Artifact{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "artifact.create", cmd, 201, input.ID, input); err != nil {
		return Artifact{}, err
	}
	return input, tx.Commit(ctx)
}

func (s *Store) ListArtifacts(ctx context.Context, p identity.Principal, applicationID string) ([]Artifact, error) {
	if err := s.requireAllowed(ctx, p, "artifact", "read"); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT id,application_id,image_repository,image_digest,COALESCE(display_tag,''),COALESCE(commit_sha,''),scan_status,signature_status,test_status,metadata,created_at FROM artifacts WHERE tenant_id=$1 AND (NULLIF($2,'')::uuid IS NULL OR application_id=NULLIF($2,'')::uuid) ORDER BY created_at DESC`, p.TenantID, applicationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Artifact{}
	for rows.Next() {
		var v Artifact
		if err := rows.Scan(&v.ID, &v.ApplicationID, &v.ImageRepository, &v.ImageDigest, &v.DisplayTag, &v.CommitSHA, &v.ScanStatus, &v.SignatureStatus, &v.TestStatus, &v.Metadata, &v.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

func (s *Store) CreateRelease(ctx context.Context, p identity.Principal, input Release, cmd Command) (Release, error) {
	if err := s.requireAllowed(ctx, p, "release", "create"); err != nil {
		return Release{}, err
	}
	if input.ApplicationID == "" || input.EnvironmentID == "" || input.ArtifactID == "" {
		return Release{}, fmt.Errorf("%w: application, environment and artifact are required", ErrInvalidInput)
	}
	if input.Strategy == "" {
		input.Strategy = "rolling"
	}
	if input.DesiredSpec == nil {
		input.DesiredSpec = []byte(`{}`)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return Release{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "release.create", cmd)
	if err != nil {
		return Release{}, err
	}
	if replay != nil {
		var v Release
		return v, json.Unmarshal(replay, &v)
	}
	volumeRefs, err := snapshotReleaseVolumes(ctx, tx, p.TenantID, input.ApplicationID, input.EnvironmentID, input.DesiredSpec)
	if err != nil {
		return Release{}, err
	}
	configRefs, err := json.Marshal(volumeRefs)
	if err != nil {
		return Release{}, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO releases(id,tenant_id,application_id,environment_id,artifact_id,revision,strategy,requested_by,desired_spec) SELECT $1,$2,$3,$4,$5,COALESCE(max(revision),0)+1,$6,$7,$8 FROM releases WHERE tenant_id=$2 AND application_id=$3 AND environment_id=$4 RETURNING id,application_id,environment_id,artifact_id,revision,strategy,status,requested_by,reservation_id,rollback_of_release_id,rollback_target_release_id,desired_spec,resource_version,created_at,updated_at`, uuid.NewString(), p.TenantID, input.ApplicationID, input.EnvironmentID, input.ArtifactID, input.Strategy, p.UserID, input.DesiredSpec).Scan(&input.ID, &input.ApplicationID, &input.EnvironmentID, &input.ArtifactID, &input.Revision, &input.Strategy, &input.Status, &input.RequestedBy, &input.ReservationID, &input.RollbackOfReleaseID, &input.RollbackTargetID, &input.DesiredSpec, &input.ResourceVersion, &input.CreatedAt, &input.UpdatedAt)
	if err != nil {
		return Release{}, err
	}
	checksumSource := append(append(append([]byte(nil), input.DesiredSpec...), []byte(input.ArtifactID)...), configRefs...)
	checksum := fmt.Sprintf("%x", uuid.NewSHA1(uuid.Nil, checksumSource))
	if _, err = tx.Exec(ctx, `INSERT INTO release_snapshots(release_id,manifest,image_digest,config_refs,checksum) SELECT $1,$2,a.image_digest,$3,$4 FROM artifacts a WHERE a.id=$5 AND a.tenant_id=$6`, input.ID, input.DesiredSpec, configRefs, checksum, input.ArtifactID, p.TenantID); err != nil {
		return Release{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "release.create", "release", input.ID, cmd, map[string]any{"revision": input.Revision, "artifact_id": input.ArtifactID}); err != nil {
		return Release{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "release.create", cmd, 201, input.ID, input); err != nil {
		return Release{}, err
	}
	return input, tx.Commit(ctx)
}

func (s *Store) ListReleases(ctx context.Context, p identity.Principal, applicationID string) ([]Release, error) {
	if err := s.requireAllowed(ctx, p, "release", "read"); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT id,application_id,environment_id,artifact_id,revision,strategy,status,requested_by,reservation_id,rollback_of_release_id,rollback_target_release_id,desired_spec,resource_version,created_at,updated_at FROM releases WHERE tenant_id=$1 AND (NULLIF($2,'')::uuid IS NULL OR application_id=NULLIF($2,'')::uuid) ORDER BY created_at DESC`, p.TenantID, applicationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Release{}
	for rows.Next() {
		var v Release
		if err := rows.Scan(&v.ID, &v.ApplicationID, &v.EnvironmentID, &v.ArtifactID, &v.Revision, &v.Strategy, &v.Status, &v.RequestedBy, &v.ReservationID, &v.RollbackOfReleaseID, &v.RollbackTargetID, &v.DesiredSpec, &v.ResourceVersion, &v.CreatedAt, &v.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

func (s *Store) TransitionRelease(ctx context.Context, p identity.Principal, id, event string, cmd Command) (Release, error) {
	permission := event
	if event != "submit" && event != "execute" && event != "rollback" {
		return Release{}, fmt.Errorf("%w: unsupported release event", ErrInvalidInput)
	}
	if err := s.requireAllowed(ctx, p, "release", permission); err != nil {
		return Release{}, err
	}
	next := map[string]string{"submit": "awaiting_approval", "execute": "deploying", "rollback": "rolling_back"}[event]
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return Release{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "release."+event+":"+id, cmd)
	if err != nil {
		return Release{}, err
	}
	if replay != nil {
		var v Release
		return v, json.Unmarshal(replay, &v)
	}
	if event == "submit" {
		var environmentType, governanceChecksum string
		var windowStart, windowEnd *time.Time
		var verified bool
		err = tx.QueryRow(ctx, `SELECT e.type,r.governance_checksum,r.release_window_start,r.release_window_end,
			COALESCE((SELECT tv.result='passed' FROM test_verifications tv WHERE tv.release_id=r.id AND tv.tenant_id=r.tenant_id AND tv.snapshot_checksum=r.governance_checksum AND tv.expires_at>now() ORDER BY tv.created_at DESC,tv.id DESC LIMIT 1),false)
			FROM releases r JOIN environments e ON e.id=r.environment_id WHERE r.id=$1 AND r.tenant_id=$2`, id, p.TenantID).
			Scan(&environmentType, &governanceChecksum, &windowStart, &windowEnd, &verified)
		if errors.Is(err, pgx.ErrNoRows) {
			return Release{}, ErrNotFound
		}
		if err != nil {
			return Release{}, err
		}
		if environmentType != "production" {
			next = "ready"
		} else if governanceChecksum == "" || windowStart == nil || windowEnd == nil || !verified {
			return Release{}, fmt.Errorf("%w: production submission requires a current window and passed test verification bound to the release snapshot", ErrConflict)
		}
	}
	var reservationID string
	if event == "execute" {
		var requester, environmentType string
		var approved, verified, windowOpen bool
		err = tx.QueryRow(ctx, `SELECT r.requested_by,e.type,
			EXISTS(SELECT 1 FROM approvals a WHERE a.release_id=r.id AND a.status='approved' AND a.snapshot_checksum=r.governance_checksum AND a.expires_at>now() AND a.approver_id<>$3),
			COALESCE((SELECT tv.result='passed' FROM test_verifications tv WHERE tv.release_id=r.id AND tv.tenant_id=r.tenant_id AND tv.snapshot_checksum=r.governance_checksum AND tv.expires_at>now() ORDER BY tv.created_at DESC,tv.id DESC LIMIT 1),false),
			COALESCE(now() BETWEEN r.release_window_start AND r.release_window_end,false)
			FROM releases r JOIN environments e ON e.id=r.environment_id WHERE r.id=$1 AND r.tenant_id=$2`, id, p.TenantID, p.UserID).
			Scan(&requester, &environmentType, &approved, &verified, &windowOpen)
		if errors.Is(err, pgx.ErrNoRows) {
			return Release{}, ErrNotFound
		}
		if err != nil {
			return Release{}, err
		}
		if environmentType == "production" && (!approved || !verified || !windowOpen || requester == p.UserID) {
			return Release{}, fmt.Errorf("%w: production execution requires current verification, an open release window, and approval by an identity different from requester and executor", ErrConflict)
		}
		reservation, reserveErr := reserveReleaseCapacity(ctx, tx, p, id, 15*time.Minute)
		if reserveErr != nil {
			return Release{}, reserveErr
		}
		reservationID = reservation.ID
	}
	if event == "rollback" {
		v, rollbackErr := createExecutableRollback(ctx, tx, p, id, cmd)
		if rollbackErr != nil {
			return Release{}, rollbackErr
		}
		if err = completeIdempotency(ctx, tx, p, "release.rollback:"+id, cmd, 201, v.ID, v); err != nil {
			return Release{}, err
		}
		return v, tx.Commit(ctx)
	}
	var v Release
	err = tx.QueryRow(ctx, `UPDATE releases SET status=$1, submitted_at=CASE WHEN $1='awaiting_approval' THEN now() ELSE submitted_at END, started_at=CASE WHEN $1='deploying' THEN now() ELSE started_at END, execution_requested_by=CASE WHEN $1='deploying' THEN $4::uuid ELSE execution_requested_by END, updated_at=now(), resource_version=resource_version+1 WHERE id=$2 AND tenant_id=$3 AND status IN ('draft','awaiting_approval','ready','failed','succeeded') RETURNING id,application_id,environment_id,artifact_id,revision,strategy,status,requested_by,reservation_id,rollback_of_release_id,rollback_target_release_id,desired_spec,resource_version,created_at,updated_at`, next, id, p.TenantID, p.UserID).Scan(&v.ID, &v.ApplicationID, &v.EnvironmentID, &v.ArtifactID, &v.Revision, &v.Strategy, &v.Status, &v.RequestedBy, &v.ReservationID, &v.RollbackOfReleaseID, &v.RollbackTargetID, &v.DesiredSpec, &v.ResourceVersion, &v.CreatedAt, &v.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Release{}, fmt.Errorf("%w: release cannot transition from its current state", ErrConflict)
	}
	if err != nil {
		return Release{}, err
	}
	if event == "submit" && next == "awaiting_approval" {
		_, err = tx.Exec(ctx, `INSERT INTO approvals(id,tenant_id,release_id,requested_by,snapshot_checksum,expires_at)
			SELECT $1,$2,r.id,$3,r.governance_checksum,LEAST(r.release_window_end,now()+interval '24 hours') FROM releases r WHERE r.id=$4
			ON CONFLICT (release_id) WHERE status='pending' DO NOTHING`, uuid.NewString(), p.TenantID, p.UserID, id)
		if err != nil {
			return Release{}, err
		}
	}
	summary := map[string]string{"status": next}
	if reservationID != "" {
		summary["reservation_id"] = reservationID
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "release."+event, "release", id, cmd, summary); err != nil {
		return Release{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "release."+event+":"+id, cmd, 200, id, v); err != nil {
		return Release{}, err
	}
	return v, tx.Commit(ctx)
}

func (s *Store) ListApprovals(ctx context.Context, p identity.Principal) ([]Approval, error) {
	if err := s.requireAllowed(ctx, p, "approval", "read"); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT id,release_id,requested_by,approver_id,status,COALESCE(decision,''),COALESCE(comment,''),snapshot_checksum,expires_at,decided_at,revoked_at,COALESCE(revoke_reason,''),created_at FROM approvals WHERE tenant_id=$1 ORDER BY created_at DESC`, p.TenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Approval{}
	for rows.Next() {
		var v Approval
		if err := rows.Scan(&v.ID, &v.ReleaseID, &v.RequestedBy, &v.ApproverID, &v.Status, &v.Decision, &v.Comment, &v.SnapshotChecksum, &v.ExpiresAt, &v.DecidedAt, &v.RevokedAt, &v.RevokeReason, &v.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

func (s *Store) DecideApproval(ctx context.Context, p identity.Principal, id, decision, comment string, cmd Command) (Approval, error) {
	if decision != "approved" && decision != "rejected" {
		return Approval{}, fmt.Errorf("%w: decision must be approved or rejected", ErrInvalidInput)
	}
	permission := "approve"
	if decision == "rejected" {
		permission = "reject"
	}
	if err := s.requireAllowed(ctx, p, "approval", permission); err != nil {
		return Approval{}, err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return Approval{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "approval.decide:"+id, cmd)
	if err != nil {
		return Approval{}, err
	}
	if replay != nil {
		var v Approval
		return v, json.Unmarshal(replay, &v)
	}
	var v Approval
	err = tx.QueryRow(ctx, `UPDATE approvals a SET approver_id=$1,status=$2,decision=$2,comment=$3,decided_at=now()
		FROM releases r WHERE a.id=$4 AND a.tenant_id=$5 AND r.id=a.release_id AND r.tenant_id=a.tenant_id AND r.status='awaiting_approval'
		AND a.status='pending' AND a.expires_at>now() AND a.requested_by<>$1 AND a.snapshot_checksum=r.governance_checksum
		RETURNING a.id,a.release_id,a.requested_by,a.approver_id,a.status,a.decision,a.comment,a.snapshot_checksum,a.expires_at,a.decided_at,a.revoked_at,COALESCE(a.revoke_reason,''),a.created_at`, p.UserID, decision, comment, id, p.TenantID).
		Scan(&v.ID, &v.ReleaseID, &v.RequestedBy, &v.ApproverID, &v.Status, &v.Decision, &v.Comment, &v.SnapshotChecksum, &v.ExpiresAt, &v.DecidedAt, &v.RevokedAt, &v.RevokeReason, &v.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Approval{}, fmt.Errorf("%w: approval is expired, already decided, or self-approval was attempted", ErrConflict)
	}
	if err != nil {
		return Approval{}, err
	}
	releaseStatus := "ready"
	if decision == "rejected" {
		releaseStatus = "rejected"
	}
	if _, err = tx.Exec(ctx, `UPDATE releases SET status=$1,approved_at=CASE WHEN $1='ready' THEN now() ELSE approved_at END,updated_at=now(),resource_version=resource_version+1 WHERE id=$2 AND tenant_id=$3 AND status='awaiting_approval'`, releaseStatus, v.ReleaseID, p.TenantID); err != nil {
		return Approval{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "approval.decide", "approval", id, cmd, map[string]string{"decision": decision, "release_id": v.ReleaseID}); err != nil {
		return Approval{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "approval.decide:"+id, cmd, 200, id, v); err != nil {
		return Approval{}, err
	}
	return v, tx.Commit(ctx)
}

func (s *Store) ListExposures(ctx context.Context, p identity.Principal, applicationID string) ([]Exposure, error) {
	if err := s.requireAllowed(ctx, p, "exposure", "read"); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT id,application_id,environment_id,type,protocol,service_port,status,resource_version FROM exposures WHERE tenant_id=$1 AND (NULLIF($2,'')::uuid IS NULL OR application_id=NULLIF($2,'')::uuid) ORDER BY created_at DESC`, p.TenantID, applicationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Exposure{}
	for rows.Next() {
		var v Exposure
		if err := rows.Scan(&v.ID, &v.ApplicationID, &v.EnvironmentID, &v.Type, &v.Protocol, &v.ServicePort, &v.Status, &v.ResourceVersion); err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

func (s *Store) CreateExposure(ctx context.Context, p identity.Principal, input Exposure, fqdn string, cmd Command) (Exposure, DomainBinding, error) {
	if err := s.requireAllowed(ctx, p, "exposure", "manage"); err != nil {
		return Exposure{}, DomainBinding{}, err
	}
	if input.ApplicationID == "" || input.EnvironmentID == "" || input.Type == "" || input.Protocol == "" || input.ServicePort < 1 || input.ServicePort > 65535 || (input.Type == "public" && input.Protocol != "http" && input.Protocol != "https") {
		return Exposure{}, DomainBinding{}, fmt.Errorf("%w: invalid exposure", ErrInvalidInput)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return Exposure{}, DomainBinding{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "exposure.create", cmd)
	if err != nil {
		return Exposure{}, DomainBinding{}, err
	}
	if replay != nil {
		var v struct {
			Exposure Exposure      `json:"exposure"`
			Domain   DomainBinding `json:"domain"`
		}
		if err = json.Unmarshal(replay, &v); err != nil {
			return Exposure{}, DomainBinding{}, err
		}
		return v.Exposure, v.Domain, nil
	}
	var applicationSlug string
	err = tx.QueryRow(ctx, `SELECT a.slug FROM applications a JOIN environments e ON e.id=$2 AND e.tenant_id=a.tenant_id AND e.project_id=a.project_id WHERE a.id=$1 AND a.tenant_id=$3 AND a.status='active' AND e.status<>'unavailable'`, input.ApplicationID, input.EnvironmentID, p.TenantID).Scan(&applicationSlug)
	if errors.Is(err, pgx.ErrNoRows) {
		return Exposure{}, DomainBinding{}, ErrNotFound
	}
	if err != nil {
		return Exposure{}, DomainBinding{}, err
	}
	id := uuid.NewString()
	err = tx.QueryRow(ctx, `INSERT INTO exposures(id,tenant_id,application_id,environment_id,type,protocol,service_port,status) VALUES($1,$2,$3,$4,$5,$6,$7,'draft') RETURNING id,application_id,environment_id,type,protocol,service_port,status,resource_version`, id, p.TenantID, input.ApplicationID, input.EnvironmentID, input.Type, input.Protocol, input.ServicePort).Scan(&input.ID, &input.ApplicationID, &input.EnvironmentID, &input.Type, &input.Protocol, &input.ServicePort, &input.Status, &input.ResourceVersion)
	if err != nil {
		return Exposure{}, DomainBinding{}, err
	}
	domain := DomainBinding{}
	if input.Type == "public" {
		domain, err = s.createDomainBinding(ctx, tx, id, applicationSlug, fqdn)
		if err != nil {
			return Exposure{}, DomainBinding{}, err
		}
	} else if strings.TrimSpace(fqdn) != "" {
		return Exposure{}, DomainBinding{}, fmt.Errorf("%w: only public exposures accept a domain", ErrInvalidInput)
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "exposure.create", "exposure", id, cmd, map[string]any{"fqdn": fqdn}); err != nil {
		return Exposure{}, DomainBinding{}, err
	}
	payload, _ := json.Marshal(map[string]any{"exposure": input, "domain": domain})
	if _, err = tx.Exec(ctx, `UPDATE idempotency_records SET response_status=201,response_body=$1,resource_id=$2,completed_at=now() WHERE tenant_id=$3 AND operation='exposure.create' AND idempotency_key=$4`, payload, id, p.TenantID, cmd.IdempotencyKey); err != nil {
		return Exposure{}, DomainBinding{}, err
	}
	return input, domain, tx.Commit(ctx)
}

func (s *Store) ListVolumes(ctx context.Context, p identity.Principal, applicationID, environmentID string) ([]ApplicationVolume, error) {
	if err := s.requireAllowed(ctx, p, "volume", "read"); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT av.id,av.application_id,av.environment_id,av.name,av.type,av.capacity_bytes,av.requested_capacity_bytes,
		COALESCE(vb.capacity_bytes,0),av.expansion_status,av.access_mode,av.mount_path,av.storage_profile_id,COALESCE(av.existing_claim,''),av.retention_policy,av.status,av.resource_version,av.detached_at,av.deleted_at
		FROM application_volumes av LEFT JOIN volume_bindings vb ON vb.volume_id=av.id
		WHERE av.tenant_id=$1 AND (NULLIF($2,'')::uuid IS NULL OR av.application_id=NULLIF($2,'')::uuid) AND (NULLIF($3,'')::uuid IS NULL OR av.environment_id=NULLIF($3,'')::uuid)
		ORDER BY av.created_at DESC`, p.TenantID, applicationID, environmentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []ApplicationVolume{}
	for rows.Next() {
		var v ApplicationVolume
		if err := rows.Scan(&v.ID, &v.ApplicationID, &v.EnvironmentID, &v.Name, &v.Type, &v.CapacityBytes, &v.RequestedCapacityBytes, &v.ObservedCapacityBytes, &v.ExpansionStatus, &v.AccessMode, &v.MountPath, &v.StorageProfileID, &v.ExistingClaim, &v.RetentionPolicy, &v.Status, &v.ResourceVersion, &v.DetachedAt, &v.DeletedAt); err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

func (s *Store) CreateVolume(ctx context.Context, p identity.Principal, input ApplicationVolume, cmd Command) (ApplicationVolume, error) {
	if err := s.requireAllowed(ctx, p, "volume", "manage"); err != nil {
		return ApplicationVolume{}, err
	}
	if input.ApplicationID == "" || input.EnvironmentID == "" || strings.TrimSpace(input.Name) == "" || !safeVolumeMountPath(input.MountPath) || input.CapacityBytes < 1 {
		return ApplicationVolume{}, fmt.Errorf("%w: invalid application volume", ErrInvalidInput)
	}
	if input.Type == "" {
		input.Type = "dynamic"
	}
	if input.AccessMode == "" {
		input.AccessMode = "RWO"
	}
	if input.RetentionPolicy == "" {
		input.RetentionPolicy = "retain"
	}
	if (input.Type != "dynamic" && input.Type != "existing") || (input.AccessMode != "RWO" && input.AccessMode != "RWX") || (input.RetentionPolicy != "retain" && input.RetentionPolicy != "delete") {
		return ApplicationVolume{}, fmt.Errorf("%w: invalid volume type, access mode or retention policy", ErrInvalidInput)
	}
	if input.Type == "dynamic" && (input.StorageProfileID == nil || strings.TrimSpace(input.ExistingClaim) != "") {
		return ApplicationVolume{}, fmt.Errorf("%w: dynamic volume requires a StorageProfile and cannot use an existing claim", ErrInvalidInput)
	}
	if input.Type == "existing" && (len(utilvalidation.IsDNS1123Subdomain(input.ExistingClaim)) != 0 || input.StorageProfileID != nil) {
		return ApplicationVolume{}, fmt.Errorf("%w: existing volume requires an existing claim and cannot select a StorageProfile", ErrInvalidInput)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return ApplicationVolume{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "volume.create", cmd)
	if err != nil {
		return ApplicationVolume{}, err
	}
	if replay != nil {
		var v ApplicationVolume
		return v, json.Unmarshal(replay, &v)
	}
	var validScope bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1 FROM applications a JOIN environments e ON e.id=$2 AND e.tenant_id=a.tenant_id AND e.project_id=a.project_id
		WHERE a.id=$1 AND a.tenant_id=$3 AND a.status='active' AND e.status<>'unavailable')`, input.ApplicationID, input.EnvironmentID, p.TenantID).Scan(&validScope)
	if err != nil {
		return ApplicationVolume{}, err
	}
	if !validScope {
		return ApplicationVolume{}, ErrNotFound
	}
	if input.Type == "dynamic" {
		err = tx.QueryRow(ctx, `SELECT EXISTS(
			SELECT 1 FROM storage_profiles sp JOIN placement_targets pt ON pt.cluster_id=sp.cluster_id
			WHERE sp.id=$1 AND sp.status='active' AND pt.tenant_id=$2 AND pt.environment_id=$3 AND pt.status='available')`,
			*input.StorageProfileID, p.TenantID, input.EnvironmentID).Scan(&validScope)
		if err != nil {
			return ApplicationVolume{}, err
		}
		if !validScope {
			return ApplicationVolume{}, fmt.Errorf("%w: StorageProfile is not available to this environment", ErrInvalidInput)
		}
	}
	err = tx.QueryRow(ctx, `INSERT INTO application_volumes(id,tenant_id,application_id,environment_id,name,type,capacity_bytes,requested_capacity_bytes,access_mode,mount_path,storage_profile_id,existing_claim,retention_policy,status) VALUES($1,$2,$3,$4,$5,$6,$7,$7,$8,$9,$10,$11,$12,'pending') RETURNING id,application_id,environment_id,name,type,capacity_bytes,requested_capacity_bytes,0,'idle',access_mode,mount_path,storage_profile_id,COALESCE(existing_claim,''),retention_policy,status,resource_version`, uuid.NewString(), p.TenantID, input.ApplicationID, input.EnvironmentID, input.Name, input.Type, input.CapacityBytes, input.AccessMode, input.MountPath, input.StorageProfileID, input.ExistingClaim, input.RetentionPolicy).Scan(&input.ID, &input.ApplicationID, &input.EnvironmentID, &input.Name, &input.Type, &input.CapacityBytes, &input.RequestedCapacityBytes, &input.ObservedCapacityBytes, &input.ExpansionStatus, &input.AccessMode, &input.MountPath, &input.StorageProfileID, &input.ExistingClaim, &input.RetentionPolicy, &input.Status, &input.ResourceVersion)
	if err != nil {
		return ApplicationVolume{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "volume.create", "application_volume", input.ID, cmd, map[string]any{"access_mode": input.AccessMode, "capacity_bytes": input.CapacityBytes}); err != nil {
		return ApplicationVolume{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "volume.create", cmd, 201, input.ID, input); err != nil {
		return ApplicationVolume{}, err
	}
	return input, tx.Commit(ctx)
}
