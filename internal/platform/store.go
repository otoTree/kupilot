package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/pki"
	"github.com/kubepilot/kubepilot/internal/providers"
	"github.com/redis/go-redis/v9"
)

var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`)

var (
	ErrForbidden     = errors.New("permission denied")
	ErrInvalidInput  = errors.New("invalid input")
	ErrNotFound      = errors.New("resource not found")
	ErrConflict      = errors.New("resource version conflict")
	ErrStateConflict = errors.New("resource state conflict")
	ErrIdempotency   = errors.New("idempotency key reused")
	ErrReleaseLease  = errors.New("release worker lease lost")
)

type Command struct {
	RequestID      string
	IdempotencyKey string
	RequestHash    string
	SourceIP       string
	UserAgent      string
	TraceID        string
	OperationID    *string
}

type Store struct {
	DB                  *pgxpool.Pool
	Cache               *redis.Client
	AgentCA             *pki.Authority
	DNS                 providers.DNSProvider
	ManagedDomainSuffix string
}
type User struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Status      string `json:"status"`
}
type Tenant struct {
	ID     string `json:"id"`
	Slug   string `json:"slug"`
	Name   string `json:"name"`
	Status string `json:"status"`
}
type TenantOption struct {
	ID     string `json:"id"`
	Slug   string `json:"slug"`
	Name   string `json:"name"`
	Status string `json:"status"`
}
type Project struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	Slug            string    `json:"slug"`
	Status          string    `json:"status"`
	ResourceVersion int64     `json:"resource_version"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}
type Environment struct {
	ID              string `json:"id"`
	ProjectID       string `json:"project_id"`
	Name            string `json:"name"`
	Type            string `json:"type"`
	Status          string `json:"status"`
	ResourceVersion int64  `json:"resource_version"`
}
type Application struct {
	ID              string `json:"id"`
	ProjectID       string `json:"project_id"`
	Name            string `json:"name"`
	Slug            string `json:"slug"`
	WorkloadKind    string `json:"workload_kind"`
	Status          string `json:"status"`
	ResourceVersion int64  `json:"resource_version"`
}
type AuditEvent struct {
	ID            string          `json:"id"`
	OccurredAt    time.Time       `json:"occurred_at"`
	ActorID       *string         `json:"actor_id"`
	ActorType     string          `json:"actor_type"`
	Action        string          `json:"action"`
	ResourceType  string          `json:"resource_type"`
	ResourceID    *string         `json:"resource_id"`
	Result        string          `json:"result"`
	RequestID     string          `json:"request_id"`
	ChangeSummary json.RawMessage `json:"change_summary"`
	SourceIP      string          `json:"source_ip,omitempty"`
	UserAgent     string          `json:"user_agent,omitempty"`
	TraceID       string          `json:"trace_id,omitempty"`
	ErrorCode     string          `json:"error_code,omitempty"`
	OperationID   *string         `json:"operation_id,omitempty"`
}
type Operation struct {
	ID             string          `json:"id"`
	ResourceType   string          `json:"resource_type"`
	ResourceID     *string         `json:"resource_id"`
	OperationType  string          `json:"operation_type"`
	Status         string          `json:"status"`
	Progress       int             `json:"progress"`
	Result         json.RawMessage `json:"result,omitempty"`
	Error          json.RawMessage `json:"error,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
	IdempotencyKey string          `json:"-"`
}
type OperationEvent struct {
	Sequence  int64           `json:"sequence"`
	Status    string          `json:"status"`
	Progress  int             `json:"progress"`
	Message   string          `json:"message"`
	Data      json.RawMessage `json:"data"`
	CreatedAt time.Time       `json:"created_at"`
}
type Member struct {
	UserID      string   `json:"user_id"`
	Email       string   `json:"email"`
	DisplayName string   `json:"display_name"`
	Status      string   `json:"status"`
	Roles       []string `json:"roles"`
}
type Permission struct {
	Resource string `json:"resource"`
	Action   string `json:"action"`
}
type Role struct {
	ID              string       `json:"id"`
	Code            string       `json:"code"`
	Name            string       `json:"name"`
	System          bool         `json:"system"`
	ResourceVersion int64        `json:"resource_version"`
	Permissions     []Permission `json:"permissions"`
}
type RoleBinding struct {
	ID            string  `json:"id"`
	UserID        string  `json:"user_id"`
	RoleID        string  `json:"role_id"`
	ProjectID     *string `json:"project_id,omitempty"`
	EnvironmentID *string `json:"environment_id,omitempty"`
}

const httpStatusCreated = 201

func (s *Store) ResolvePrincipal(ctx context.Context, subject, requestedTenant string) (identity.Principal, error) {
	var principal identity.Principal
	principal.Subject = subject
	query := `SELECT u.id,tm.tenant_id FROM users u JOIN tenant_members tm ON tm.user_id=u.id AND tm.status='active' JOIN tenants t ON t.id=tm.tenant_id AND t.status='active' WHERE u.idp_subject=$1 AND u.status='active'`
	args := []any{subject}
	if requestedTenant != "" {
		query += ` AND tm.tenant_id=$2`
		args = append(args, requestedTenant)
	}
	query += ` ORDER BY tm.joined_at LIMIT 1`
	err := s.DB.QueryRow(ctx, query, args...).Scan(&principal.UserID, &principal.TenantID)
	if err != nil {
		return identity.Principal{}, err
	}
	_, _ = s.DB.Exec(ctx, `UPDATE users SET last_login_at=now(),updated_at=now() WHERE id=$1`, principal.UserID)
	return principal, nil
}

func (s *Store) Me(ctx context.Context, p identity.Principal) (User, Tenant, []string, error) {
	var user User
	var tenant Tenant
	err := s.DB.QueryRow(ctx, `SELECT u.id,u.email,u.display_name,u.status,t.id,t.slug,t.name,t.status FROM users u JOIN tenant_members tm ON tm.user_id=u.id AND tm.status='active' JOIN tenants t ON t.id=tm.tenant_id WHERE u.id=$1 AND t.id=$2`, p.UserID, p.TenantID).Scan(&user.ID, &user.Email, &user.DisplayName, &user.Status, &tenant.ID, &tenant.Slug, &tenant.Name, &tenant.Status)
	if err != nil {
		return user, tenant, nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT DISTINCT r.code FROM role_bindings rb JOIN roles r ON r.id=rb.role_id WHERE rb.user_id=$1 AND rb.tenant_id=$2 ORDER BY r.code`, p.UserID, p.TenantID)
	if err != nil {
		return user, tenant, nil, err
	}
	defer rows.Close()
	roles := []string{}
	for rows.Next() {
		var role string
		if err := rows.Scan(&role); err != nil {
			return user, tenant, nil, err
		}
		roles = append(roles, role)
	}
	return user, tenant, roles, rows.Err()
}

func (s *Store) ListTenants(ctx context.Context, p identity.Principal) ([]TenantOption, error) {
	rows, err := s.DB.Query(ctx, `SELECT t.id,t.slug,t.name,t.status FROM tenant_members tm JOIN tenants t ON t.id=tm.tenant_id WHERE tm.user_id=$1 AND tm.status='active' AND t.status='active' ORDER BY tm.joined_at`, p.UserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []TenantOption{}
	for rows.Next() {
		var item TenantOption
		if err := rows.Scan(&item.ID, &item.Slug, &item.Name, &item.Status); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) Allowed(ctx context.Context, p identity.Principal, resource, action string) (bool, error) {
	return s.AllowedFor(ctx, p, resource, action, nil, nil)
}

func (s *Store) AllowedFor(ctx context.Context, p identity.Principal, resource, action string, projectID, environmentID *string) (bool, error) {
	var version int64
	if err := s.DB.QueryRow(ctx, `SELECT authz_version FROM tenants WHERE id=$1`, p.TenantID).Scan(&version); err != nil {
		return false, err
	}
	projectScope, environmentScope := "*", "*"
	if projectID != nil {
		projectScope = *projectID
	}
	if environmentID != nil {
		environmentScope = *environmentID
	}
	cacheKey := fmt.Sprintf("kupilot:authz:%s:%d:%s:%s:%s:%s:%s", p.TenantID, version, p.UserID, resource, action, projectScope, environmentScope)
	if s.Cache != nil {
		if value, err := s.Cache.Get(ctx, cacheKey).Result(); err == nil {
			return value == "1", nil
		}
	}
	var allowed bool
	err := s.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM role_bindings rb JOIN role_permissions rp ON rp.role_id=rb.role_id WHERE rb.tenant_id=$1 AND rb.user_id=$2 AND rp.resource_type=$3 AND rp.action=$4 AND (rb.project_id IS NULL OR rb.project_id=$5) AND (rb.environment_id IS NULL OR rb.environment_id=$6))`, p.TenantID, p.UserID, resource, action, projectID, environmentID).Scan(&allowed)
	if err == nil && s.Cache != nil {
		_ = s.Cache.Set(ctx, cacheKey, map[bool]string{true: "1", false: "0"}[allowed], 5*time.Minute).Err()
	}
	return allowed, err
}

func (s *Store) ListProjects(ctx context.Context, p identity.Principal) ([]Project, error) {
	rows, err := s.DB.Query(ctx, `SELECT p.id,p.name,p.slug,p.status,p.resource_version,p.created_at,p.updated_at FROM projects p WHERE p.tenant_id=$1 AND p.deleted_at IS NULL AND EXISTS(SELECT 1 FROM role_bindings rb JOIN role_permissions rp ON rp.role_id=rb.role_id WHERE rb.tenant_id=$1 AND rb.user_id=$2 AND rp.resource_type='project' AND rp.action='read' AND (rb.project_id IS NULL OR rb.project_id=p.id) AND rb.environment_id IS NULL) ORDER BY p.updated_at DESC`, p.TenantID, p.UserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Project{}
	for rows.Next() {
		var v Project
		if err := rows.Scan(&v.ID, &v.Name, &v.Slug, &v.Status, &v.ResourceVersion, &v.CreatedAt, &v.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

func (s *Store) CreateProject(ctx context.Context, p identity.Principal, name, slug string, cmd Command) (Project, error) {
	name = strings.TrimSpace(name)
	slug = strings.TrimSpace(strings.ToLower(slug))
	if name == "" || !slugPattern.MatchString(slug) {
		return Project{}, fmt.Errorf("%w: project name and slug are required; slug must contain 3-63 lowercase letters, numbers, or hyphens", ErrInvalidInput)
	}
	if err := s.requireAllowed(ctx, p, "project", "create"); err != nil {
		return Project{}, err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return Project{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "project.create", cmd)
	if err != nil {
		return Project{}, err
	}
	if replay != nil {
		var item Project
		return item, json.Unmarshal(replay, &item)
	}
	id := uuid.NewString()
	var v Project
	err = tx.QueryRow(ctx, `INSERT INTO projects(id,tenant_id,name,slug) VALUES($1,$2,$3,$4) RETURNING id,name,slug,status,resource_version,created_at,updated_at`, id, p.TenantID, name, slug).Scan(&v.ID, &v.Name, &v.Slug, &v.Status, &v.ResourceVersion, &v.CreatedAt, &v.UpdatedAt)
	if err != nil {
		return Project{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "project.create", "project", id, cmd, map[string]string{"name": name, "slug": slug}); err != nil {
		return Project{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "project.create", cmd, httpStatusCreated, id, v); err != nil {
		return Project{}, err
	}
	return v, tx.Commit(ctx)
}

func (s *Store) ListEnvironments(ctx context.Context, p identity.Principal, projectID string) ([]Environment, error) {
	if err := validateID(projectID); err != nil {
		return nil, err
	}
	if err := s.requireAllowedFor(ctx, p, "environment", "read", &projectID, nil); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT id,project_id,name,type,status,resource_version FROM environments WHERE tenant_id=$1 AND project_id=$2 ORDER BY type`, p.TenantID, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Environment{}
	for rows.Next() {
		var v Environment
		if err := rows.Scan(&v.ID, &v.ProjectID, &v.Name, &v.Type, &v.Status, &v.ResourceVersion); err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

func (s *Store) CreateEnvironment(ctx context.Context, p identity.Principal, projectID, name, typ string, cmd Command) (Environment, error) {
	if err := validateID(projectID); err != nil {
		return Environment{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return Environment{}, fmt.Errorf("%w: environment name is required", ErrInvalidInput)
	}
	if err := s.requireAllowedFor(ctx, p, "environment", "manage", &projectID, nil); err != nil {
		return Environment{}, err
	}
	if typ != "development" && typ != "test" && typ != "staging" && typ != "production" {
		return Environment{}, fmt.Errorf("%w: invalid environment type", ErrInvalidInput)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return Environment{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "environment.create", cmd)
	if err != nil {
		return Environment{}, err
	}
	if replay != nil {
		var item Environment
		return item, json.Unmarshal(replay, &item)
	}
	id := uuid.NewString()
	var v Environment
	err = tx.QueryRow(ctx, `INSERT INTO environments(id,tenant_id,project_id,name,type) SELECT $1,$2,id,$3,$4 FROM projects WHERE id=$5 AND tenant_id=$2 RETURNING id,project_id,name,type,status,resource_version`, id, p.TenantID, name, typ, projectID).Scan(&v.ID, &v.ProjectID, &v.Name, &v.Type, &v.Status, &v.ResourceVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return Environment{}, ErrNotFound
	}
	if err != nil {
		return Environment{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "environment.create", "environment", id, cmd, map[string]string{"project_id": projectID, "type": typ}); err != nil {
		return Environment{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "environment.create", cmd, httpStatusCreated, id, v); err != nil {
		return Environment{}, err
	}
	return v, tx.Commit(ctx)
}

func (s *Store) ListApplications(ctx context.Context, p identity.Principal, projectID string) ([]Application, error) {
	if projectID != "" {
		if err := validateID(projectID); err != nil {
			return nil, err
		}
	}
	if projectID == "" {
		if err := s.requireAllowed(ctx, p, "application", "read"); err != nil {
			return nil, err
		}
	} else if err := s.requireAllowedFor(ctx, p, "application", "read", &projectID, nil); err != nil {
		return nil, err
	}
	query := `SELECT id,project_id,name,slug,workload_kind,status,resource_version FROM applications WHERE tenant_id=$1 AND deleted_at IS NULL ORDER BY updated_at DESC`
	args := []any{p.TenantID}
	if projectID != "" {
		query = `SELECT id,project_id,name,slug,workload_kind,status,resource_version FROM applications WHERE tenant_id=$1 AND project_id=$2 AND deleted_at IS NULL ORDER BY updated_at DESC`
		args = append(args, projectID)
	}
	rows, err := s.DB.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Application{}
	for rows.Next() {
		var v Application
		if err := rows.Scan(&v.ID, &v.ProjectID, &v.Name, &v.Slug, &v.WorkloadKind, &v.Status, &v.ResourceVersion); err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

func (s *Store) CreateApplication(ctx context.Context, p identity.Principal, projectID, name, slug, kind string, cmd Command) (Application, error) {
	if err := validateID(projectID); err != nil {
		return Application{}, err
	}
	name = strings.TrimSpace(name)
	slug = strings.TrimSpace(strings.ToLower(slug))
	if name == "" {
		return Application{}, fmt.Errorf("%w: application name is required", ErrInvalidInput)
	}
	if err := s.requireAllowedFor(ctx, p, "application", "create", &projectID, nil); err != nil {
		return Application{}, err
	}
	if !slugPattern.MatchString(slug) {
		return Application{}, fmt.Errorf("%w: invalid application slug", ErrInvalidInput)
	}
	if kind != "Deployment" && kind != "StatefulSet" && kind != "CronJob" {
		return Application{}, fmt.Errorf("%w: invalid workload kind", ErrInvalidInput)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return Application{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "application.create", cmd)
	if err != nil {
		return Application{}, err
	}
	if replay != nil {
		var item Application
		return item, json.Unmarshal(replay, &item)
	}
	id := uuid.NewString()
	var v Application
	err = tx.QueryRow(ctx, `INSERT INTO applications(id,tenant_id,project_id,name,slug,workload_kind) SELECT $1,$2,id,$3,$4,$5 FROM projects WHERE id=$6 AND tenant_id=$2 RETURNING id,project_id,name,slug,workload_kind,status,resource_version`, id, p.TenantID, name, slug, kind, projectID).Scan(&v.ID, &v.ProjectID, &v.Name, &v.Slug, &v.WorkloadKind, &v.Status, &v.ResourceVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return Application{}, ErrNotFound
	}
	if err != nil {
		return Application{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "application.create", "application", id, cmd, map[string]string{"project_id": projectID, "kind": kind}); err != nil {
		return Application{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "application.create", cmd, httpStatusCreated, id, v); err != nil {
		return Application{}, err
	}
	return v, tx.Commit(ctx)
}

func (s *Store) ListAuditEvents(ctx context.Context, p identity.Principal, limit int) ([]AuditEvent, error) {
	if err := s.requireAllowed(ctx, p, "audit", "read"); err != nil {
		return nil, err
	}
	if limit < 1 || limit > 100 {
		limit = 50
	}
	rows, err := s.DB.Query(ctx, `SELECT id,occurred_at,actor_id,actor_type,action,resource_type,resource_id,result,request_id,change_summary,COALESCE(source_ip,''),COALESCE(user_agent,''),COALESCE(trace_id,''),COALESCE(error_code,''),operation_id FROM audit_events WHERE tenant_id=$1 ORDER BY occurred_at DESC LIMIT $2`, p.TenantID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []AuditEvent{}
	for rows.Next() {
		var item AuditEvent
		if err := rows.Scan(&item.ID, &item.OccurredAt, &item.ActorID, &item.ActorType, &item.Action, &item.ResourceType, &item.ResourceID, &item.Result, &item.RequestID, &item.ChangeSummary, &item.SourceIP, &item.UserAgent, &item.TraceID, &item.ErrorCode, &item.OperationID); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) ListMembers(ctx context.Context, p identity.Principal) ([]Member, error) {
	if err := s.requireAllowed(ctx, p, "member", "manage"); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT u.id,u.email,u.display_name,tm.status,COALESCE(array_agg(DISTINCT r.code) FILTER (WHERE r.code IS NOT NULL),'{}') FROM tenant_members tm JOIN users u ON u.id=tm.user_id LEFT JOIN role_bindings rb ON rb.tenant_id=tm.tenant_id AND rb.user_id=tm.user_id LEFT JOIN roles r ON r.id=rb.role_id WHERE tm.tenant_id=$1 GROUP BY u.id,u.email,u.display_name,tm.status ORDER BY u.display_name`, p.TenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Member{}
	for rows.Next() {
		var item Member
		if err := rows.Scan(&item.UserID, &item.Email, &item.DisplayName, &item.Status, &item.Roles); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) ListRoles(ctx context.Context, p identity.Principal) ([]Role, error) {
	if err := s.requireAllowed(ctx, p, "role", "manage"); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT r.id,r.code,r.name,r.system,r.resource_version,COALESCE(jsonb_agg(jsonb_build_object('resource',rp.resource_type,'action',rp.action) ORDER BY rp.resource_type,rp.action) FILTER (WHERE rp.role_id IS NOT NULL),'[]'::jsonb) FROM roles r LEFT JOIN role_permissions rp ON rp.role_id=r.id WHERE r.tenant_id=$1 GROUP BY r.id ORDER BY r.system DESC,r.name`, p.TenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Role{}
	for rows.Next() {
		var item Role
		var permissions []byte
		if err := rows.Scan(&item.ID, &item.Code, &item.Name, &item.System, &item.ResourceVersion, &permissions); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(permissions, &item.Permissions); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) CreateRole(ctx context.Context, p identity.Principal, code, name string, permissions []Permission, cmd Command) (Role, error) {
	code, name = strings.TrimSpace(strings.ToLower(code)), strings.TrimSpace(name)
	if !slugPattern.MatchString(code) || name == "" || len(permissions) == 0 {
		return Role{}, fmt.Errorf("%w: invalid role", ErrInvalidInput)
	}
	if err := s.requireAllowed(ctx, p, "role", "manage"); err != nil {
		return Role{}, err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return Role{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "role.create", cmd)
	if err != nil {
		return Role{}, err
	}
	if replay != nil {
		var item Role
		return item, json.Unmarshal(replay, &item)
	}
	item := Role{ID: uuid.NewString(), Code: code, Name: name, Permissions: permissions, ResourceVersion: 1}
	if _, err = tx.Exec(ctx, `INSERT INTO roles(id,tenant_id,code,name,system) VALUES($1,$2,$3,$4,false)`, item.ID, p.TenantID, code, name); err != nil {
		return Role{}, err
	}
	for _, permission := range permissions {
		if permission.Resource == "" || permission.Action == "" {
			return Role{}, fmt.Errorf("%w: invalid permission", ErrInvalidInput)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO role_permissions(role_id,resource_type,action) VALUES($1,$2,$3)`, item.ID, permission.Resource, permission.Action); err != nil {
			return Role{}, err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE tenants SET authz_version=authz_version+1,updated_at=now() WHERE id=$1`, p.TenantID); err != nil {
		return Role{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "role.create", "role", item.ID, cmd, map[string]any{"code": code, "permissions": permissions}); err != nil {
		return Role{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "role.create", cmd, httpStatusCreated, item.ID, item); err != nil {
		return Role{}, err
	}
	return item, tx.Commit(ctx)
}

func (s *Store) CreateRoleBinding(ctx context.Context, p identity.Principal, userID, roleID string, projectID, environmentID *string, cmd Command) (RoleBinding, error) {
	if err := validateID(userID); err != nil {
		return RoleBinding{}, err
	}
	if err := validateID(roleID); err != nil {
		return RoleBinding{}, err
	}
	if projectID != nil {
		if err := validateID(*projectID); err != nil {
			return RoleBinding{}, err
		}
	}
	if environmentID != nil {
		if err := validateID(*environmentID); err != nil {
			return RoleBinding{}, err
		}
	}
	if err := s.requireAllowed(ctx, p, "role", "manage"); err != nil {
		return RoleBinding{}, err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return RoleBinding{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "role_binding.create", cmd)
	if err != nil {
		return RoleBinding{}, err
	}
	if replay != nil {
		var item RoleBinding
		return item, json.Unmarshal(replay, &item)
	}
	var valid bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM tenant_members tm JOIN roles r ON r.tenant_id=tm.tenant_id WHERE tm.tenant_id=$1 AND tm.user_id=$2 AND tm.status='active' AND r.id=$3 AND ($4::uuid IS NULL OR EXISTS(SELECT 1 FROM projects p WHERE p.id=$4 AND p.tenant_id=$1)) AND ($5::uuid IS NULL OR EXISTS(SELECT 1 FROM environments e WHERE e.id=$5 AND e.tenant_id=$1 AND ($4::uuid IS NULL OR e.project_id=$4))))`, p.TenantID, userID, roleID, projectID, environmentID).Scan(&valid)
	if err != nil {
		return RoleBinding{}, err
	}
	if !valid {
		return RoleBinding{}, ErrNotFound
	}
	item := RoleBinding{ID: uuid.NewString(), UserID: userID, RoleID: roleID, ProjectID: projectID, EnvironmentID: environmentID}
	if _, err = tx.Exec(ctx, `INSERT INTO role_bindings(id,tenant_id,user_id,role_id,project_id,environment_id) VALUES($1,$2,$3,$4,$5,$6)`, item.ID, p.TenantID, userID, roleID, projectID, environmentID); err != nil {
		return RoleBinding{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE tenants SET authz_version=authz_version+1,updated_at=now() WHERE id=$1`, p.TenantID); err != nil {
		return RoleBinding{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "role_binding.create", "role_binding", item.ID, cmd, item); err != nil {
		return RoleBinding{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "role_binding.create", cmd, httpStatusCreated, item.ID, item); err != nil {
		return RoleBinding{}, err
	}
	return item, tx.Commit(ctx)
}

func (s *Store) UpdateRole(ctx context.Context, p identity.Principal, id, name string, permissions []Permission, expectedVersion int64, cmd Command) (Role, error) {
	if err := validateID(id); err != nil {
		return Role{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" || len(permissions) == 0 || expectedVersion < 1 {
		return Role{}, fmt.Errorf("%w: invalid role update", ErrInvalidInput)
	}
	if err := s.requireAllowed(ctx, p, "role", "manage"); err != nil {
		return Role{}, err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return Role{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "role.update:"+id, cmd)
	if err != nil {
		return Role{}, err
	}
	if replay != nil {
		var item Role
		return item, json.Unmarshal(replay, &item)
	}
	var item Role
	err = tx.QueryRow(ctx, `UPDATE roles SET name=$1,updated_at=now(),resource_version=resource_version+1 WHERE id=$2 AND tenant_id=$3 AND system=false AND resource_version=$4 RETURNING id,code,name,system,resource_version`, name, id, p.TenantID, expectedVersion).Scan(&item.ID, &item.Code, &item.Name, &item.System, &item.ResourceVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		var exists bool
		if queryErr := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM roles WHERE id=$1 AND tenant_id=$2 AND system=false)`, id, p.TenantID).Scan(&exists); queryErr != nil {
			return Role{}, queryErr
		}
		if exists {
			return Role{}, ErrConflict
		}
		return Role{}, ErrNotFound
	}
	if err != nil {
		return Role{}, err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM role_permissions WHERE role_id=$1`, id); err != nil {
		return Role{}, err
	}
	for _, permission := range permissions {
		if permission.Resource == "" || permission.Action == "" {
			return Role{}, fmt.Errorf("%w: invalid permission", ErrInvalidInput)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO role_permissions(role_id,resource_type,action) VALUES($1,$2,$3)`, id, permission.Resource, permission.Action); err != nil {
			return Role{}, err
		}
	}
	item.Permissions = permissions
	if _, err = tx.Exec(ctx, `UPDATE tenants SET authz_version=authz_version+1,updated_at=now() WHERE id=$1`, p.TenantID); err != nil {
		return Role{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "role.update", "role", id, cmd, map[string]any{"name": name, "permissions": permissions}); err != nil {
		return Role{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "role.update:"+id, cmd, 200, id, item); err != nil {
		return Role{}, err
	}
	return item, tx.Commit(ctx)
}

func (s *Store) DeleteRoleBinding(ctx context.Context, p identity.Principal, id string, cmd Command) error {
	if err := validateID(id); err != nil {
		return err
	}
	if err := s.requireAllowed(ctx, p, "role", "manage"); err != nil {
		return err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "role_binding.delete:"+id, cmd)
	if err != nil {
		return err
	}
	if replay != nil {
		return nil
	}
	result, err := tx.Exec(ctx, `DELETE FROM role_bindings WHERE id=$1 AND tenant_id=$2`, id, p.TenantID)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err = tx.Exec(ctx, `UPDATE tenants SET authz_version=authz_version+1,updated_at=now() WHERE id=$1`, p.TenantID); err != nil {
		return err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "role_binding.delete", "role_binding", id, cmd, map[string]any{}); err != nil {
		return err
	}
	if err = completeIdempotency(ctx, tx, p, "role_binding.delete:"+id, cmd, 204, id, map[string]any{"deleted": true}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) UpdateEnvironment(ctx context.Context, p identity.Principal, id, name, status string, expectedVersion int64, cmd Command) (Environment, error) {
	if err := validateID(id); err != nil {
		return Environment{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" || expectedVersion < 1 || (status != "active" && status != "maintenance" && status != "readonly" && status != "unavailable") {
		return Environment{}, fmt.Errorf("%w: invalid environment update", ErrInvalidInput)
	}
	var projectID string
	if err := s.DB.QueryRow(ctx, `SELECT project_id FROM environments WHERE id=$1 AND tenant_id=$2`, id, p.TenantID).Scan(&projectID); errors.Is(err, pgx.ErrNoRows) {
		return Environment{}, ErrNotFound
	} else if err != nil {
		return Environment{}, err
	}
	if err := s.requireAllowedFor(ctx, p, "environment", "manage", &projectID, &id); err != nil {
		return Environment{}, err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return Environment{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "environment.update:"+id, cmd)
	if err != nil {
		return Environment{}, err
	}
	if replay != nil {
		var item Environment
		return item, json.Unmarshal(replay, &item)
	}
	var item Environment
	err = tx.QueryRow(ctx, `UPDATE environments SET name=$1,status=$2,updated_at=now(),resource_version=resource_version+1 WHERE id=$3 AND tenant_id=$4 AND resource_version=$5 RETURNING id,project_id,name,type,status,resource_version`, name, status, id, p.TenantID, expectedVersion).Scan(&item.ID, &item.ProjectID, &item.Name, &item.Type, &item.Status, &item.ResourceVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return Environment{}, ErrConflict
	} else if err != nil {
		return Environment{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "environment.update", "environment", id, cmd, map[string]any{"name": name, "status": status}); err != nil {
		return Environment{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "environment.update:"+id, cmd, 200, id, item); err != nil {
		return Environment{}, err
	}
	return item, tx.Commit(ctx)
}

func (s *Store) UpdateApplication(ctx context.Context, p identity.Principal, id, name, status, kind string, expectedVersion int64, cmd Command) (Application, error) {
	if err := validateID(id); err != nil {
		return Application{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" || expectedVersion < 1 || (status != "active" && status != "disabled" && status != "archived") || (kind != "Deployment" && kind != "StatefulSet" && kind != "CronJob") {
		return Application{}, fmt.Errorf("%w: invalid application update", ErrInvalidInput)
	}
	var projectID string
	if err := s.DB.QueryRow(ctx, `SELECT project_id FROM applications WHERE id=$1 AND tenant_id=$2 AND deleted_at IS NULL`, id, p.TenantID).Scan(&projectID); errors.Is(err, pgx.ErrNoRows) {
		return Application{}, ErrNotFound
	} else if err != nil {
		return Application{}, err
	}
	if err := s.requireAllowedFor(ctx, p, "application", "update", &projectID, nil); err != nil {
		return Application{}, err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return Application{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "application.update:"+id, cmd)
	if err != nil {
		return Application{}, err
	}
	if replay != nil {
		var item Application
		return item, json.Unmarshal(replay, &item)
	}
	var item Application
	err = tx.QueryRow(ctx, `UPDATE applications SET name=$1,status=$2,workload_kind=$3,updated_at=now(),resource_version=resource_version+1 WHERE id=$4 AND tenant_id=$5 AND resource_version=$6 AND deleted_at IS NULL RETURNING id,project_id,name,slug,workload_kind,status,resource_version`, name, status, kind, id, p.TenantID, expectedVersion).Scan(&item.ID, &item.ProjectID, &item.Name, &item.Slug, &item.WorkloadKind, &item.Status, &item.ResourceVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return Application{}, ErrConflict
	} else if err != nil {
		return Application{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "application.update", "application", id, cmd, map[string]any{"name": name, "status": status, "kind": kind}); err != nil {
		return Application{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "application.update:"+id, cmd, 200, id, item); err != nil {
		return Application{}, err
	}
	return item, tx.Commit(ctx)
}

func (s *Store) RecordRequestFailure(ctx context.Context, p identity.Principal, action, requestID, sourceIP, userAgent, traceID, errorCode string) {
	_, _ = s.DB.Exec(ctx, `INSERT INTO audit_events(id,tenant_id,actor_id,actor_type,action,resource_type,result,request_id,source_ip,user_agent,trace_id,error_code,change_summary) VALUES($1,$2,$3,'user',$4,'http_request','failure',$5,$6,$7,$8,$9,'{}'::jsonb)`, uuid.NewString(), p.TenantID, p.UserID, action, requestID, sourceIP, userAgent, traceID, errorCode)
}

func (s *Store) UpdateProject(ctx context.Context, p identity.Principal, id, name, status string, expectedVersion int64, cmd Command) (Project, error) {
	if err := validateID(id); err != nil {
		return Project{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" || (status != "active" && status != "archived") || expectedVersion < 1 {
		return Project{}, fmt.Errorf("%w: invalid project update", ErrInvalidInput)
	}
	if err := s.requireAllowedFor(ctx, p, "project", "update", &id, nil); err != nil {
		return Project{}, err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return Project{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "project.update:"+id, cmd)
	if err != nil {
		return Project{}, err
	}
	if replay != nil {
		var item Project
		return item, json.Unmarshal(replay, &item)
	}
	var item Project
	err = tx.QueryRow(ctx, `UPDATE projects SET name=$1,status=$2,updated_at=now(),resource_version=resource_version+1 WHERE id=$3 AND tenant_id=$4 AND resource_version=$5 AND deleted_at IS NULL RETURNING id,name,slug,status,resource_version,created_at,updated_at`, name, status, id, p.TenantID, expectedVersion).Scan(&item.ID, &item.Name, &item.Slug, &item.Status, &item.ResourceVersion, &item.CreatedAt, &item.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		var exists bool
		if queryErr := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM projects WHERE id=$1 AND tenant_id=$2 AND deleted_at IS NULL)`, id, p.TenantID).Scan(&exists); queryErr != nil {
			return Project{}, queryErr
		}
		if exists {
			return Project{}, ErrConflict
		}
		return Project{}, ErrNotFound
	}
	if err != nil {
		return Project{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "project.update", "project", id, cmd, map[string]any{"name": name, "status": status, "resource_version": item.ResourceVersion}); err != nil {
		return Project{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "project.update:"+id, cmd, 200, id, item); err != nil {
		return Project{}, err
	}
	return item, tx.Commit(ctx)
}

func (s *Store) GetOperation(ctx context.Context, p identity.Principal, id string) (Operation, error) {
	if err := validateID(id); err != nil {
		return Operation{}, err
	}
	if err := s.requireAllowed(ctx, p, "operation", "read"); err != nil {
		return Operation{}, err
	}
	var item Operation
	err := s.DB.QueryRow(ctx, `SELECT id,resource_type,resource_id,operation_type,status,progress,result,error,created_at,updated_at,idempotency_key FROM operations WHERE id=$1 AND tenant_id=$2`, id, p.TenantID).Scan(&item.ID, &item.ResourceType, &item.ResourceID, &item.OperationType, &item.Status, &item.Progress, &item.Result, &item.Error, &item.CreatedAt, &item.UpdatedAt, &item.IdempotencyKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return Operation{}, ErrNotFound
	}
	return item, err
}

func (s *Store) ListOperationEvents(ctx context.Context, p identity.Principal, id string, after int64) ([]OperationEvent, error) {
	if _, err := s.GetOperation(ctx, p, id); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT sequence,status,progress,message,data,created_at FROM operation_events WHERE operation_id=$1 AND sequence>$2 ORDER BY sequence LIMIT 200`, id, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []OperationEvent{}
	for rows.Next() {
		var item OperationEvent
		if err := rows.Scan(&item.Sequence, &item.Status, &item.Progress, &item.Message, &item.Data, &item.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) CancelOperation(ctx context.Context, p identity.Principal, id string, cmd Command) (Operation, error) {
	if err := validateID(id); err != nil {
		return Operation{}, err
	}
	if err := s.requireAllowed(ctx, p, "operation", "cancel"); err != nil {
		return Operation{}, err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return Operation{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "operation.cancel:"+id, cmd)
	if err != nil {
		return Operation{}, err
	}
	if replay != nil {
		var item Operation
		return item, json.Unmarshal(replay, &item)
	}
	var item Operation
	err = tx.QueryRow(ctx, `UPDATE operations SET status=CASE status WHEN 'pending' THEN 'cancelled' WHEN 'running' THEN 'cancelling' END,updated_at=now() WHERE id=$1 AND tenant_id=$2 AND status IN ('pending','running') RETURNING id,resource_type,resource_id,operation_type,status,progress,result,error,created_at,updated_at,idempotency_key`, id, p.TenantID).Scan(&item.ID, &item.ResourceType, &item.ResourceID, &item.OperationType, &item.Status, &item.Progress, &item.Result, &item.Error, &item.CreatedAt, &item.UpdatedAt, &item.IdempotencyKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return Operation{}, fmt.Errorf("%w: operation cannot be cancelled", ErrConflict)
	}
	if err != nil {
		return Operation{}, err
	}
	var sequence int64
	if err = tx.QueryRow(ctx, `SELECT COALESCE(max(sequence),0)+1 FROM operation_events WHERE operation_id=$1`, id).Scan(&sequence); err != nil {
		return Operation{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO operation_events(operation_id,sequence,status,progress,message) VALUES($1,$2,$3,$4,'cancellation requested')`, id, sequence, item.Status, item.Progress); err != nil {
		return Operation{}, err
	}
	if err = writeAuditAndOutbox(ctx, tx, p, "operation.cancel", "operation", id, cmd, map[string]any{"status": item.Status}); err != nil {
		return Operation{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "operation.cancel:"+id, cmd, 200, id, item); err != nil {
		return Operation{}, err
	}
	return item, tx.Commit(ctx)
}

func (s *Store) CreateOperation(ctx context.Context, p identity.Principal, resourceType, operationType string, resourceID *string, cmd Command) (Operation, error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return Operation{}, err
	}
	defer tx.Rollback(ctx)
	replay, err := claimIdempotency(ctx, tx, p, "operation.create:"+operationType, cmd)
	if err != nil {
		return Operation{}, err
	}
	if replay != nil {
		var item Operation
		return item, json.Unmarshal(replay, &item)
	}
	id := uuid.NewString()
	var item Operation
	err = tx.QueryRow(ctx, `INSERT INTO operations(id,tenant_id,actor_id,request_id,resource_type,resource_id,operation_type,status,progress,idempotency_key,request_hash) VALUES($1,$2,$3,$4,$5,$6,$7,'pending',0,$8,$9) RETURNING id,resource_type,resource_id,operation_type,status,progress,result,error,created_at,updated_at,idempotency_key`, id, p.TenantID, p.UserID, cmd.RequestID, resourceType, resourceID, operationType, cmd.IdempotencyKey, cmd.RequestHash).Scan(&item.ID, &item.ResourceType, &item.ResourceID, &item.OperationType, &item.Status, &item.Progress, &item.Result, &item.Error, &item.CreatedAt, &item.UpdatedAt, &item.IdempotencyKey)
	if err != nil {
		return Operation{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO operation_events(operation_id,sequence,status,progress,message) VALUES($1,1,'pending',0,'operation accepted')`, id); err != nil {
		return Operation{}, err
	}
	if err = completeIdempotency(ctx, tx, p, "operation.create:"+operationType, cmd, 202, id, item); err != nil {
		return Operation{}, err
	}
	return item, tx.Commit(ctx)
}

func (s *Store) requireAllowed(ctx context.Context, p identity.Principal, resource, action string) error {
	allowed, err := s.Allowed(ctx, p, resource, action)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrForbidden
	}
	return nil
}

func (s *Store) requireAllowedFor(ctx context.Context, p identity.Principal, resource, action string, projectID, environmentID *string) error {
	allowed, err := s.AllowedFor(ctx, p, resource, action, projectID, environmentID)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrForbidden
	}
	return nil
}

func validateID(id string) error {
	if _, err := uuid.Parse(id); err != nil {
		return fmt.Errorf("%w: invalid resource id", ErrInvalidInput)
	}
	return nil
}

func writeAuditAndOutbox(ctx context.Context, tx pgx.Tx, p identity.Principal, action, resourceType, resourceID string, cmd Command, summary any) error {
	payload, _ := json.Marshal(summary)
	_, err := tx.Exec(ctx, `INSERT INTO audit_events(id,tenant_id,actor_id,actor_type,action,resource_type,resource_id,result,request_id,source_ip,user_agent,trace_id,operation_id,change_summary) VALUES($1,$2,$3,'user',$4,$5,$6,'success',$7,$8,$9,$10,$11,$12)`, uuid.NewString(), p.TenantID, p.UserID, action, resourceType, resourceID, cmd.RequestID, cmd.SourceIP, cmd.UserAgent, cmd.TraceID, cmd.OperationID, payload)
	if err != nil {
		return err
	}
	event, _ := json.Marshal(map[string]any{"tenant_id": p.TenantID, "resource_id": resourceID, "data": summary})
	_, err = tx.Exec(ctx, `INSERT INTO outbox_events(event_id,aggregate_type,aggregate_id,event_type,payload) VALUES($1,$2,$3,$4,$5)`, uuid.NewString(), resourceType, resourceID, action+".v1", event)
	return err
}

func claimIdempotency(ctx context.Context, tx pgx.Tx, p identity.Principal, operation string, cmd Command) ([]byte, error) {
	if len(cmd.IdempotencyKey) < 8 || len(cmd.IdempotencyKey) > 200 || cmd.RequestHash == "" {
		return nil, fmt.Errorf("%w: Idempotency-Key is required and must contain 8-200 characters", ErrInvalidInput)
	}
	lockKey := p.TenantID + ":" + operation + ":" + cmd.IdempotencyKey
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, lockKey); err != nil {
		return nil, err
	}
	var requestHash string
	var response []byte
	err := tx.QueryRow(ctx, `SELECT request_hash,response_body FROM idempotency_records WHERE tenant_id=$1 AND operation=$2 AND idempotency_key=$3`, p.TenantID, operation, cmd.IdempotencyKey).Scan(&requestHash, &response)
	if err == nil {
		if requestHash != cmd.RequestHash {
			return nil, ErrIdempotency
		}
		if len(response) == 0 {
			return nil, fmt.Errorf("%w: prior request is incomplete", ErrConflict)
		}
		return response, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO idempotency_records(tenant_id,operation,idempotency_key,request_hash) VALUES($1,$2,$3,$4)`, p.TenantID, operation, cmd.IdempotencyKey, cmd.RequestHash)
	return nil, err
}

func completeIdempotency(ctx context.Context, tx pgx.Tx, p identity.Principal, operation string, cmd Command, status int, resourceID string, response any) error {
	payload, err := json.Marshal(response)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE idempotency_records SET response_status=$1,response_body=$2,resource_id=$3,completed_at=now() WHERE tenant_id=$4 AND operation=$5 AND idempotency_key=$6`, status, payload, resourceID, p.TenantID, operation, cmd.IdempotencyKey)
	return err
}
