//go:build integration

package integration

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
	"github.com/redis/go-redis/v9"
)

func TestPostgresConnection(t *testing.T) {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		url = "postgres://kupilot_dev:kupilot_dev_only@127.0.0.1:15432/kupilot_dev?sslmode=disable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestTenantFoundationIsolationAndDomainEvents(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool := openPool(t, ctx)
	defer pool.Close()
	store := &platform.Store{DB: pool}
	principalA := identity.Principal{UserID: identity.DevUserID, TenantID: identity.DevTenantID}

	projectCommand := testCommand("project")
	project, err := store.CreateProject(ctx, principalA, "集成测试项目", "integration-"+uuid.NewString()[:8], projectCommand)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupResource(t, pool, project.ID)
	replayed, err := store.CreateProject(ctx, principalA, "集成测试项目", project.Slug, projectCommand)
	if err != nil || replayed.ID != project.ID {
		t.Fatalf("idempotent replay returned a different result: %+v, %v", replayed, err)
	}
	conflicting := projectCommand
	conflicting.RequestHash = "different-request"
	if _, err := store.CreateProject(ctx, principalA, "其他项目", "other-project", conflicting); !errors.Is(err, platform.ErrIdempotency) {
		t.Fatalf("expected idempotency conflict, got %v", err)
	}

	updated, err := store.UpdateProject(ctx, principalA, project.ID, "集成测试项目已更新", "active", project.ResourceVersion, testCommand("project-update"))
	if err != nil || updated.ResourceVersion != project.ResourceVersion+1 {
		t.Fatalf("optimistic update failed: %+v, %v", updated, err)
	}
	if _, err := store.UpdateProject(ctx, principalA, project.ID, "过期更新", "active", project.ResourceVersion, testCommand("project-stale")); !errors.Is(err, platform.ErrConflict) {
		t.Fatalf("expected resource version conflict, got %v", err)
	}

	environment, err := store.CreateEnvironment(ctx, principalA, project.ID, "测试环境", "test", testCommand("environment"))
	if err != nil {
		t.Fatal(err)
	}
	application, err := store.CreateApplication(ctx, principalA, project.ID, "订单服务", "orders-"+uuid.NewString()[:8], "Deployment", testCommand("application"))
	if err != nil {
		t.Fatal(err)
	}
	if environment.ProjectID != project.ID || application.ProjectID != project.ID {
		t.Fatal("created resources were not scoped to the project")
	}
	updatedEnvironment, err := store.UpdateEnvironment(ctx, principalA, environment.ID, "测试环境（更新）", "active", environment.ResourceVersion, testCommand("environment-update"))
	if err != nil || updatedEnvironment.ResourceVersion != 2 {
		t.Fatalf("environment update failed: %+v %v", updatedEnvironment, err)
	}
	updatedApplication, err := store.UpdateApplication(ctx, principalA, application.ID, "订单服务（更新）", "active", "Deployment", application.ResourceVersion, testCommand("application-update"))
	if err != nil || updatedApplication.ResourceVersion != 2 {
		t.Fatalf("application update failed: %+v %v", updatedApplication, err)
	}

	var auditCount, outboxCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE resource_id=$1 AND request_id='req-integration' AND action='project.create'`, project.ID).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM outbox_events WHERE aggregate_id=$1 AND event_type='project.create.v1'`, project.ID).Scan(&outboxCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 1 || outboxCount != 1 {
		t.Fatalf("expected project creation audit and outbox event, got audit=%d outbox=%d", auditCount, outboxCount)
	}

	operation, err := store.CreateOperation(ctx, principalA, "project", "integration.verify", &project.ID, testCommand("operation"))
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupOperation(t, pool, operation.ID)
	cancelled, err := store.CancelOperation(ctx, principalA, operation.ID, testCommand("operation-cancel"))
	if err != nil || cancelled.Status != "cancelled" {
		t.Fatalf("operation cancel failed: %+v, %v", cancelled, err)
	}
	events, err := store.ListOperationEvents(ctx, principalA, operation.ID, 0)
	if err != nil || len(events) != 2 || events[1].Status != "cancelled" {
		t.Fatalf("unexpected operation events: %+v, %v", events, err)
	}

	tenantB, userB, roleB := uuid.NewString(), uuid.NewString(), uuid.NewString()
	projectB := uuid.NewString()
	defer cleanupTenant(t, pool, tenantB, userB, roleB, projectB)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	statements := []struct {
		query string
		args  []any
	}{
		{`INSERT INTO users(id,idp_subject,email,display_name,status) VALUES($1,$2,$3,'租户 B 用户','active')`, []any{userB, "subject-" + userB, userB + "@test.local"}},
		{`INSERT INTO tenants(id,slug,name,status) VALUES($1,$2,'租户 B','active')`, []any{tenantB, "tenant-" + tenantB[:8]}},
		{`INSERT INTO tenant_members(tenant_id,user_id,status) VALUES($1,$2,'active')`, []any{tenantB, userB}},
		{`INSERT INTO roles(id,tenant_id,code,name) VALUES($1,$2,'test_reader','测试只读')`, []any{roleB, tenantB}},
		{`INSERT INTO role_permissions(role_id,resource_type,action) VALUES($1,'project','read')`, []any{roleB}},
		{`INSERT INTO role_bindings(id,tenant_id,user_id,role_id) VALUES($1,$2,$3,$4)`, []any{uuid.NewString(), tenantB, userB, roleB}},
		{`INSERT INTO projects(id,tenant_id,name,slug) VALUES($1,$2,'租户 B 项目','tenant-b-project')`, []any{projectB, tenantB}},
	}
	for _, statement := range statements {
		if _, err := tx.Exec(ctx, statement.query, statement.args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	projectsA, err := store.ListProjects(ctx, principalA)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range projectsA {
		if item.ID == projectB {
			t.Fatal("tenant A could read tenant B project")
		}
	}
	projectsB, err := store.ListProjects(ctx, identity.Principal{UserID: userB, TenantID: tenantB})
	if err != nil {
		t.Fatal(err)
	}
	if len(projectsB) != 1 || projectsB[0].ID != projectB {
		t.Fatalf("tenant B received unexpected projects: %+v", projectsB)
	}
	redisPassword := os.Getenv("TEST_REDIS_PASSWORD")
	if redisPassword == "" && os.Getenv("CI") == "" {
		redisPassword = "kupilot_dev_only"
	}
	rdb := redis.NewClient(&redis.Options{Addr: "127.0.0.1:16379", Password: redisPassword})
	defer rdb.Close()
	cachedStore := &platform.Store{DB: pool, Cache: rdb}
	principalB := identity.Principal{UserID: userB, TenantID: tenantB}
	if allowed, err := cachedStore.AllowedFor(ctx, principalB, "project", "read", &projectB, nil); err != nil || !allowed {
		t.Fatalf("expected cached permission allow, got %v %v", allowed, err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM role_permissions WHERE role_id=$1 AND resource_type='project' AND action='read'`, roleB); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE tenants SET authz_version=authz_version+1 WHERE id=$1`, tenantB); err != nil {
		t.Fatal(err)
	}
	if allowed, err := cachedStore.AllowedFor(ctx, principalB, "project", "read", &projectB, nil); err != nil || allowed {
		t.Fatalf("authorization version did not invalidate cache: %v %v", allowed, err)
	}

	scopedUser := uuid.NewString()
	defer cleanupScopedUser(t, pool, scopedUser)
	if _, err := pool.Exec(ctx, `INSERT INTO users(id,idp_subject,email,display_name,status) VALUES($1,$2,$3,'项目只读用户','active')`, scopedUser, "subject-"+scopedUser, scopedUser+"@test.local"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO tenant_members(tenant_id,user_id,status) VALUES($1,$2,'active')`, identity.DevTenantID, scopedUser); err != nil {
		t.Fatal(err)
	}
	role, err := store.CreateRole(ctx, principalA, "scoped-"+uuid.NewString()[:8], "项目只读", []platform.Permission{{Resource: "project", Action: "read"}}, testCommand("role"))
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupRole(t, pool, role.ID)
	updatedRole, err := store.UpdateRole(ctx, principalA, role.ID, "项目只读（更新）", role.Permissions, role.ResourceVersion, testCommand("role-update"))
	if err != nil || updatedRole.ResourceVersion != 2 {
		t.Fatalf("role update failed: %+v %v", updatedRole, err)
	}
	binding, err := store.CreateRoleBinding(ctx, principalA, scopedUser, role.ID, &project.ID, nil, testCommand("binding"))
	if err != nil {
		t.Fatal(err)
	}
	scopedPrincipal := identity.Principal{UserID: scopedUser, TenantID: identity.DevTenantID}
	if allowed, err := cachedStore.AllowedFor(ctx, scopedPrincipal, "project", "read", &project.ID, nil); err != nil || !allowed {
		t.Fatalf("project-scoped role was not allowed: %v %v", allowed, err)
	}
	if allowed, err := cachedStore.AllowedFor(ctx, scopedPrincipal, "project", "read", &projectB, nil); err != nil || allowed {
		t.Fatalf("project-scoped role escaped its scope: %v %v", allowed, err)
	}
	if err := store.DeleteRoleBinding(ctx, principalA, binding.ID, testCommand("binding-delete")); err != nil {
		t.Fatal(err)
	}
	if allowed, err := cachedStore.AllowedFor(ctx, scopedPrincipal, "project", "read", &project.ID, nil); err != nil || allowed {
		t.Fatalf("deleted binding remained cached: %v %v", allowed, err)
	}
}

func testCommand(name string) platform.Command {
	key := "integration-" + name + "-" + uuid.NewString()
	return platform.Command{RequestID: "req-integration", IdempotencyKey: key, RequestHash: key}
}

func openPool(t *testing.T, ctx context.Context) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		url = "postgres://kupilot_dev:kupilot_dev_only@127.0.0.1:15432/kupilot_dev?sslmode=disable"
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatal(err)
	}
	return pool
}

func cleanupResource(t *testing.T, pool *pgxpool.Pool, projectID string) {
	t.Helper()
	ctx := context.Background()
	queries := []string{
		`DELETE FROM audit_events WHERE resource_id IN (SELECT id FROM applications WHERE project_id=$1) OR resource_id IN (SELECT id FROM environments WHERE project_id=$1) OR resource_id=$1`,
		`DELETE FROM outbox_events WHERE aggregate_id IN (SELECT id FROM applications WHERE project_id=$1) OR aggregate_id IN (SELECT id FROM environments WHERE project_id=$1) OR aggregate_id=$1`,
		`DELETE FROM applications WHERE project_id=$1`, `DELETE FROM environments WHERE project_id=$1`, `DELETE FROM projects WHERE id=$1`,
		`DELETE FROM idempotency_records WHERE resource_id=$1`,
	}
	for _, query := range queries {
		if _, err := pool.Exec(ctx, query, projectID); err != nil {
			t.Errorf("cleanup project: %v", err)
		}
	}
}

func cleanupOperation(t *testing.T, pool *pgxpool.Pool, operationID string) {
	t.Helper()
	ctx := context.Background()
	queries := []string{`DELETE FROM audit_events WHERE resource_id=$1`, `DELETE FROM outbox_events WHERE aggregate_id=$1`, `DELETE FROM operations WHERE id=$1`, `DELETE FROM idempotency_records WHERE resource_id=$1`}
	for _, query := range queries {
		if _, err := pool.Exec(ctx, query, operationID); err != nil {
			t.Errorf("cleanup operation: %v", err)
		}
	}
}

func cleanupTenant(t *testing.T, pool *pgxpool.Pool, tenantID, userID, roleID, projectID string) {
	t.Helper()
	ctx := context.Background()
	queries := []struct {
		query string
		arg   string
	}{
		{`DELETE FROM projects WHERE id=$1`, projectID}, {`DELETE FROM role_bindings WHERE tenant_id=$1`, tenantID},
		{`DELETE FROM role_permissions WHERE role_id=$1`, roleID}, {`DELETE FROM roles WHERE id=$1`, roleID},
		{`DELETE FROM tenant_members WHERE tenant_id=$1`, tenantID}, {`DELETE FROM tenants WHERE id=$1`, tenantID}, {`DELETE FROM users WHERE id=$1`, userID},
	}
	for _, item := range queries {
		if _, err := pool.Exec(ctx, item.query, item.arg); err != nil {
			t.Errorf("cleanup tenant: %v", err)
		}
	}
}

func cleanupScopedUser(t *testing.T, pool *pgxpool.Pool, userID string) {
	t.Helper()
	ctx := context.Background()
	_, _ = pool.Exec(ctx, `DELETE FROM role_bindings WHERE user_id=$1`, userID)
	_, _ = pool.Exec(ctx, `DELETE FROM tenant_members WHERE user_id=$1`, userID)
	_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id=$1`, userID)
}

func cleanupRole(t *testing.T, pool *pgxpool.Pool, roleID string) {
	t.Helper()
	ctx := context.Background()
	_, _ = pool.Exec(ctx, `DELETE FROM role_bindings WHERE role_id=$1`, roleID)
	_, _ = pool.Exec(ctx, `DELETE FROM role_permissions WHERE role_id=$1`, roleID)
	_, _ = pool.Exec(ctx, `DELETE FROM audit_events WHERE resource_id=$1`, roleID)
	_, _ = pool.Exec(ctx, `DELETE FROM outbox_events WHERE aggregate_id=$1`, roleID)
	_, _ = pool.Exec(ctx, `DELETE FROM idempotency_records WHERE resource_id=$1`, roleID)
	_, _ = pool.Exec(ctx, `DELETE FROM roles WHERE id=$1`, roleID)
}
