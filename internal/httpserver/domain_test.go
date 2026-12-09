package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kubepilot/kubepilot/internal/config"
	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
)

type fakeStore struct {
	createProjectErr error
	requestID        string
	operation        platform.Operation
	operationEvents  []platform.OperationEvent
	eventsAfter      int64
}

func (f *fakeStore) Me(context.Context, identity.Principal) (platform.User, platform.Tenant, []string, error) {
	return platform.User{ID: identity.DevUserID, DisplayName: "开发管理员"}, platform.Tenant{ID: identity.DevTenantID, Name: "示例企业"}, []string{"enterprise_admin"}, nil
}
func (f *fakeStore) ListTenants(context.Context, identity.Principal) ([]platform.TenantOption, error) {
	return []platform.TenantOption{{ID: identity.DevTenantID, Name: "示例企业"}}, nil
}
func (f *fakeStore) ListProjects(context.Context, identity.Principal) ([]platform.Project, error) {
	return []platform.Project{{ID: "project-1", Name: "支付平台", Slug: "payment"}}, nil
}
func (f *fakeStore) CreateProject(_ context.Context, _ identity.Principal, name, slug string, cmd platform.Command) (platform.Project, error) {
	f.requestID = cmd.RequestID
	return platform.Project{ID: "project-1", Name: name, Slug: slug}, f.createProjectErr
}
func (f *fakeStore) UpdateProject(context.Context, identity.Principal, string, string, string, int64, platform.Command) (platform.Project, error) {
	return platform.Project{}, nil
}
func (f *fakeStore) ListEnvironments(context.Context, identity.Principal, string) ([]platform.Environment, error) {
	return []platform.Environment{}, nil
}
func (f *fakeStore) CreateEnvironment(context.Context, identity.Principal, string, string, string, platform.Command) (platform.Environment, error) {
	return platform.Environment{}, nil
}
func (f *fakeStore) UpdateEnvironment(context.Context, identity.Principal, string, string, string, int64, platform.Command) (platform.Environment, error) {
	return platform.Environment{}, nil
}
func (f *fakeStore) ListApplications(context.Context, identity.Principal, string) ([]platform.Application, error) {
	return []platform.Application{}, nil
}
func (f *fakeStore) CreateApplication(context.Context, identity.Principal, string, string, string, string, platform.Command) (platform.Application, error) {
	return platform.Application{}, nil
}
func (f *fakeStore) UpdateApplication(context.Context, identity.Principal, string, string, string, string, int64, platform.Command) (platform.Application, error) {
	return platform.Application{}, nil
}
func (f *fakeStore) ListAuditEvents(context.Context, identity.Principal, int) ([]platform.AuditEvent, error) {
	return []platform.AuditEvent{}, nil
}
func (f *fakeStore) GetOperation(context.Context, identity.Principal, string) (platform.Operation, error) {
	return f.operation, nil
}
func (f *fakeStore) ListOperationEvents(_ context.Context, _ identity.Principal, _ string, after int64) ([]platform.OperationEvent, error) {
	f.eventsAfter = after
	return f.operationEvents, nil
}
func (f *fakeStore) CancelOperation(context.Context, identity.Principal, string, platform.Command) (platform.Operation, error) {
	return platform.Operation{}, nil
}
func (f *fakeStore) ListMembers(context.Context, identity.Principal) ([]platform.Member, error) {
	return []platform.Member{}, nil
}
func (f *fakeStore) ListRoles(context.Context, identity.Principal) ([]platform.Role, error) {
	return []platform.Role{}, nil
}
func (f *fakeStore) CreateRole(context.Context, identity.Principal, string, string, []platform.Permission, platform.Command) (platform.Role, error) {
	return platform.Role{}, nil
}
func (f *fakeStore) UpdateRole(context.Context, identity.Principal, string, string, []platform.Permission, int64, platform.Command) (platform.Role, error) {
	return platform.Role{}, nil
}
func (f *fakeStore) CreateRoleBinding(context.Context, identity.Principal, string, string, *string, *string, platform.Command) (platform.RoleBinding, error) {
	return platform.RoleBinding{}, nil
}
func (f *fakeStore) DeleteRoleBinding(context.Context, identity.Principal, string, platform.Command) error {
	return nil
}
func (f *fakeStore) RecordRequestFailure(context.Context, identity.Principal, string, string, string, string, string, string) {
}

func TestMeIncludesDevelopmentPrincipal(t *testing.T) {
	handler := New(config.LoadAPI(), slog.Default(), nil, &fakeStore{}).Handler()
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/v1/me", nil))
	if res.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", res.Code, res.Body.String())
	}
	var body struct {
		Data struct {
			Roles []string `json:"roles"`
		} `json:"data"`
		RequestID string `json:"request_id"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data.Roles) != 1 || body.RequestID == "" {
		t.Fatalf("unexpected response: %+v", body)
	}
}

func TestCreateProjectPassesRequestID(t *testing.T) {
	store := &fakeStore{}
	handler := New(config.LoadAPI(), slog.Default(), nil, store).Handler()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/projects", bytes.NewBufferString(`{"name":"支付平台","slug":"payment"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-ID", "req-test")
	req.Header.Set("Idempotency-Key", "idem-test-project")
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", res.Code, res.Body.String())
	}
	if store.requestID != "req-test" {
		t.Fatalf("expected request id to reach audit layer, got %q", store.requestID)
	}
}

func TestCreateProjectRejectsUnknownJSONField(t *testing.T) {
	handler := New(config.LoadAPI(), slog.Default(), nil, &fakeStore{}).Handler()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/projects", bytes.NewBufferString(`{"name":"支付平台","slug":"payment","tenant_id":"other"}`))
	req.Header.Set("Idempotency-Key", "idem-test-unknown")
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", res.Code, res.Body.String())
	}
}

func TestPermissionDeniedUsesStableErrorCode(t *testing.T) {
	store := &fakeStore{createProjectErr: platform.ErrForbidden}
	handler := New(config.LoadAPI(), slog.Default(), nil, store).Handler()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/projects", bytes.NewBufferString(`{"name":"支付平台","slug":"payment"}`))
	req.Header.Set("Idempotency-Key", "idem-test-forbidden")
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden || !bytes.Contains(res.Body.Bytes(), []byte("PERMISSION_DENIED")) {
		t.Fatalf("unexpected response %d: %s", res.Code, res.Body.String())
	}
}

func TestOperationEventStreamResumesFromLastEventID(t *testing.T) {
	store := &fakeStore{operation: platform.Operation{ID: "10000000-0000-0000-0000-000000000099", Status: "succeeded"}, operationEvents: []platform.OperationEvent{{Sequence: 4, Status: "succeeded", Progress: 100, Message: "done"}}}
	handler := New(config.LoadAPI(), slog.Default(), nil, store).Handler()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/operations/10000000-0000-0000-0000-000000000099/events", nil)
	req.Header.Set("Last-Event-ID", "3")
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusOK || !bytes.Contains(res.Body.Bytes(), []byte("id: 4")) {
		t.Fatalf("unexpected SSE response %d: %s", res.Code, res.Body.String())
	}
	if store.eventsAfter != 3 {
		t.Fatalf("expected replay after 3, got %d", store.eventsAfter)
	}
}
