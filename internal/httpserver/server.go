package httpserver

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kubepilot/kubepilot/internal/buildinfo"
	"github.com/kubepilot/kubepilot/internal/config"
	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
	"github.com/nats-io/nats.go"
	"github.com/redis/go-redis/v9"
)

type PlatformStore interface {
	Me(context.Context, identity.Principal) (platform.User, platform.Tenant, []string, error)
	ListTenants(context.Context, identity.Principal) ([]platform.TenantOption, error)
	ListProjects(context.Context, identity.Principal) ([]platform.Project, error)
	CreateProject(context.Context, identity.Principal, string, string, platform.Command) (platform.Project, error)
	UpdateProject(context.Context, identity.Principal, string, string, string, int64, platform.Command) (platform.Project, error)
	ListEnvironments(context.Context, identity.Principal, string) ([]platform.Environment, error)
	CreateEnvironment(context.Context, identity.Principal, string, string, string, platform.Command) (platform.Environment, error)
	UpdateEnvironment(context.Context, identity.Principal, string, string, string, int64, platform.Command) (platform.Environment, error)
	ListApplications(context.Context, identity.Principal, string) ([]platform.Application, error)
	CreateApplication(context.Context, identity.Principal, string, string, string, string, platform.Command) (platform.Application, error)
	UpdateApplication(context.Context, identity.Principal, string, string, string, string, int64, platform.Command) (platform.Application, error)
	ListAuditEvents(context.Context, identity.Principal, int) ([]platform.AuditEvent, error)
	GetOperation(context.Context, identity.Principal, string) (platform.Operation, error)
	ListOperationEvents(context.Context, identity.Principal, string, int64) ([]platform.OperationEvent, error)
	CancelOperation(context.Context, identity.Principal, string, platform.Command) (platform.Operation, error)
	ListMembers(context.Context, identity.Principal) ([]platform.Member, error)
	ListRoles(context.Context, identity.Principal) ([]platform.Role, error)
	CreateRole(context.Context, identity.Principal, string, string, []platform.Permission, platform.Command) (platform.Role, error)
	UpdateRole(context.Context, identity.Principal, string, string, []platform.Permission, int64, platform.Command) (platform.Role, error)
	CreateRoleBinding(context.Context, identity.Principal, string, string, *string, *string, platform.Command) (platform.RoleBinding, error)
	DeleteRoleBinding(context.Context, identity.Principal, string, platform.Command) error
	RecordRequestFailure(context.Context, identity.Principal, string, string, string, string, string, string)
}

type Server struct {
	cfg   config.API
	log   *slog.Logger
	db    *pgxpool.Pool
	store PlatformStore
	auth  func(http.Handler) http.Handler
}

func New(cfg config.API, log *slog.Logger, db *pgxpool.Pool, store PlatformStore, auth ...func(http.Handler) http.Handler) *Server {
	authMiddleware := identity.Middleware
	if len(auth) > 0 && auth[0] != nil {
		authMiddleware = auth[0]
	}
	return &Server{cfg: cfg, log: log, db: db, store: store, auth: authMiddleware}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /readyz", s.ready)
	mux.HandleFunc("GET /api/v1/health", s.health)
	mux.HandleFunc("GET /api/v1/version", s.version)
	mux.HandleFunc("GET /metrics", s.metrics)
	mux.HandleFunc("POST /api/v1/agent/registrations:exchange", s.exchangeRegistrationToken)
	mux.HandleFunc("POST /api/v1/agent/bootstrap-sessions/{sessionID}/certificate", s.issueAgentCertificate)

	api := http.NewServeMux()
	api.HandleFunc("GET /api/v1/me", s.me)
	api.HandleFunc("GET /api/v1/tenants/current", s.currentTenant)
	api.HandleFunc("GET /api/v1/projects", s.listProjects)
	api.HandleFunc("POST /api/v1/projects", s.createProject)
	api.HandleFunc("PATCH /api/v1/projects/{projectID}", s.updateProject)
	api.HandleFunc("GET /api/v1/projects/{projectID}/environments", s.listEnvironments)
	api.HandleFunc("POST /api/v1/projects/{projectID}/environments", s.createEnvironment)
	api.HandleFunc("PATCH /api/v1/environments/{environmentID}", s.updateEnvironment)
	api.HandleFunc("GET /api/v1/applications", s.listApplications)
	api.HandleFunc("POST /api/v1/applications", s.createApplication)
	api.HandleFunc("PATCH /api/v1/applications/{applicationID}", s.updateApplication)
	api.HandleFunc("GET /api/v1/audit-events", s.listAuditEvents)
	api.HandleFunc("GET /api/v1/operations/{operationID}", s.getOperation)
	api.HandleFunc("POST /api/v1/operations/{operationAction}", s.cancelOperation)
	api.HandleFunc("GET /api/v1/operations/{operationID}/events", s.operationEvents)
	api.HandleFunc("GET /api/v1/members", s.listMembers)
	api.HandleFunc("GET /api/v1/roles", s.listRoles)
	api.HandleFunc("POST /api/v1/roles", s.createRole)
	api.HandleFunc("PATCH /api/v1/roles/{roleID}", s.updateRole)
	api.HandleFunc("POST /api/v1/role-bindings", s.createRoleBinding)
	api.HandleFunc("DELETE /api/v1/role-bindings/{bindingID}", s.deleteRoleBinding)
	api.HandleFunc("GET /api/v1/ops/credential-profiles", s.credentialProfiles)
	api.HandleFunc("POST /api/v1/ops/credential-profiles", s.credentialProfiles)
	api.HandleFunc("GET /api/v1/ops/hosts", s.hosts)
	api.HandleFunc("POST /api/v1/ops/hosts", s.hosts)
	api.HandleFunc("GET /api/v1/ops/clusters", s.clusters)
	api.HandleFunc("POST /api/v1/ops/clusters", s.clusters)
	api.HandleFunc("GET /api/v1/ops/provisioning-tasks/{taskID}", s.provisioningTask)
	api.HandleFunc("GET /api/v1/ops/placement-targets", s.operatorPlacementTargets)
	api.HandleFunc("POST /api/v1/ops/placement-targets", s.operatorPlacementTargets)
	api.HandleFunc("POST /api/v1/ops/storage-profiles", s.operatorStorageProfiles)
	api.HandleFunc("GET /api/v1/ops/quotas/{environmentID}", s.operatorQuota)
	api.HandleFunc("PUT /api/v1/ops/quotas/{environmentID}", s.operatorQuota)
	api.HandleFunc("GET /api/v1/ops/clusters/{clusterID}/registration-tokens", s.registrationTokens)
	api.HandleFunc("POST /api/v1/ops/clusters/{clusterID}/registration-tokens", s.registrationTokens)
	api.HandleFunc("DELETE /api/v1/ops/clusters/{clusterID}/registration-tokens/{tokenID}", s.revokeRegistrationToken)
	api.HandleFunc("GET /api/v1/ops/clusters/{clusterID}/agent-certificates", s.agentCertificates)
	api.HandleFunc("GET /api/v1/ops/clusters/{clusterID}/agents", s.agentConnections)
	api.HandleFunc("GET /api/v1/ops/clusters/{clusterID}/resources", s.clusterResources)
	api.HandleFunc("GET /api/v1/ops/clusters/{clusterID}/agent-commands", s.agentCommands)
	api.HandleFunc("POST /api/v1/ops/clusters/{clusterID}/agent-commands", s.agentCommands)
	api.HandleFunc("POST /api/v1/ops/clusters/{clusterID}/agent-certificates/{serialHex}/revoke", s.revokeAgentCertificate)
	api.HandleFunc("GET /api/v1/artifacts", s.artifacts)
	api.HandleFunc("POST /api/v1/artifacts", s.artifacts)
	api.HandleFunc("GET /api/v1/releases", s.releases)
	api.HandleFunc("POST /api/v1/releases", s.releases)
	api.HandleFunc("GET /api/v1/releases/{releaseID}/observations", s.releaseObservation)
	api.HandleFunc("POST /api/v1/releases/{releaseID}/logs", s.releaseLogs)
	api.HandleFunc("GET /api/v1/releases/{releaseID}/logs/{requestID}", s.releaseLogs)
	api.HandleFunc("PUT /api/v1/releases/{releaseID}/window", s.releaseWindow)
	api.HandleFunc("GET /api/v1/releases/{releaseID}/test-verifications", s.testVerifications)
	api.HandleFunc("POST /api/v1/releases/{releaseID}/test-verifications", s.testVerifications)
	api.HandleFunc("GET /api/v1/releases/{releaseID}/report", s.releaseReport)
	api.HandleFunc("POST /api/v1/releases/{releaseID}/{action}", s.releaseAction)
	api.HandleFunc("GET /api/v1/placement-targets", s.placementTargets)
	api.HandleFunc("GET /api/v1/quotas/{environmentID}", s.quota)
	api.HandleFunc("GET /api/v1/approvals", s.approvals)
	api.HandleFunc("POST /api/v1/approvals/{approvalID}/decision", s.approvalDecision)
	api.HandleFunc("GET /api/v1/exposures", s.exposures)
	api.HandleFunc("POST /api/v1/exposures", s.exposures)
	api.HandleFunc("GET /api/v1/exposures/{exposureID}", s.exposureStatus)
	api.HandleFunc("POST /api/v1/exposures/{exposureID}/publish", s.publishExposure)
	api.HandleFunc("POST /api/v1/exposures/{exposureID}/domain:verify", s.verifyDomainOwnership)
	api.HandleFunc("GET /api/v1/storage-profiles", s.storageProfiles)
	api.HandleFunc("GET /api/v1/volumes", s.volumes)
	api.HandleFunc("POST /api/v1/volumes", s.volumes)
	api.HandleFunc("POST /api/v1/volumes/{volumeID}/provision", s.provisionVolume)
	api.HandleFunc("POST /api/v1/volumes/{volumeID}/expand", s.expandVolume)
	api.HandleFunc("POST /api/v1/volumes/{volumeID}/detach", s.detachVolume)
	api.HandleFunc("POST /api/v1/volumes/{volumeID}/delete", s.deleteVolume)
	mux.Handle("/api/v1/me", s.auth(api))
	mux.Handle("/api/v1/tenants/", s.auth(api))
	mux.Handle("/api/v1/projects", s.auth(api))
	mux.Handle("/api/v1/projects/", s.auth(api))
	mux.Handle("/api/v1/environments/", s.auth(api))
	mux.Handle("/api/v1/applications", s.auth(api))
	mux.Handle("/api/v1/audit-events", s.auth(api))
	mux.Handle("/api/v1/operations/", s.auth(api))
	mux.Handle("/api/v1/members", s.auth(api))
	mux.Handle("/api/v1/roles", s.auth(api))
	mux.Handle("/api/v1/roles/", s.auth(api))
	mux.Handle("/api/v1/role-bindings", s.auth(api))
	mux.Handle("/api/v1/role-bindings/", s.auth(api))
	mux.Handle("/api/v1/ops/", s.auth(api))
	mux.Handle("/api/v1/artifacts", s.auth(api))
	mux.Handle("/api/v1/releases", s.auth(api))
	mux.Handle("/api/v1/releases/", s.auth(api))
	mux.Handle("/api/v1/placement-targets", s.auth(api))
	mux.Handle("/api/v1/quotas/", s.auth(api))
	mux.Handle("/api/v1/approvals", s.auth(api))
	mux.Handle("/api/v1/approvals/", s.auth(api))
	mux.Handle("/api/v1/exposures", s.auth(api))
	mux.Handle("/api/v1/exposures/", s.auth(api))
	mux.Handle("/api/v1/storage-profiles", s.auth(api))
	mux.Handle("/api/v1/volumes", s.auth(api))
	mux.Handle("/api/v1/volumes/", s.auth(api))

	return requestID(mux, s.cfg.CORSAllowedOrigin)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeData(w, r, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) version(w http.ResponseWriter, r *http.Request) {
	writeData(w, r, http.StatusOK, map[string]string{
		"version": buildinfo.Version,
		"commit":  buildinfo.Commit,
		"date":    buildinfo.Date,
	})
}

func (s *Server) metrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	_, _ = io.WriteString(w, "# HELP kupilot_api_info KubePilot API process information.\n# TYPE kupilot_api_info gauge\nkupilot_api_info 1\n")
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	user, tenant, roles, err := s.store.Me(r.Context(), p)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	tenants, err := s.store.ListTenants(r.Context(), p)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusOK, map[string]any{"user": user, "tenant": tenant, "tenants": tenants, "roles": roles})
}

func (s *Server) currentTenant(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	_, tenant, _, err := s.store.Me(r.Context(), p)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusOK, tenant)
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	items, err := s.store.ListProjects(r.Context(), p)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createProject(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var input struct {
		Name string `json:"name"`
		Slug string `json:"slug"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := s.store.CreateProject(r.Context(), p, input.Name, input.Slug, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusCreated, item)
}

func (s *Server) updateProject(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var input struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	version, err := parseIfMatch(r.Header.Get("If-Match"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := s.store.UpdateProject(r.Context(), p, r.PathValue("projectID"), input.Name, input.Status, version, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, item.ResourceVersion))
	writeData(w, r, http.StatusOK, item)
}

func (s *Server) listEnvironments(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	items, err := s.store.ListEnvironments(r.Context(), p, r.PathValue("projectID"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createEnvironment(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var input struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := s.store.CreateEnvironment(r.Context(), p, r.PathValue("projectID"), input.Name, input.Type, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusCreated, item)
}

func (s *Server) updateEnvironment(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var input struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	version, err := parseIfMatch(r.Header.Get("If-Match"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := s.store.UpdateEnvironment(r.Context(), p, r.PathValue("environmentID"), input.Name, input.Status, version, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, item.ResourceVersion))
	writeData(w, r, http.StatusOK, item)
}

func (s *Server) listApplications(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	items, err := s.store.ListApplications(r.Context(), p, r.URL.Query().Get("project_id"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createApplication(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var input struct {
		ProjectID    string `json:"project_id"`
		Name         string `json:"name"`
		Slug         string `json:"slug"`
		WorkloadKind string `json:"workload_kind"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := s.store.CreateApplication(r.Context(), p, input.ProjectID, input.Name, input.Slug, input.WorkloadKind, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusCreated, item)
}

func (s *Server) updateApplication(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var input struct {
		Name         string `json:"name"`
		Status       string `json:"status"`
		WorkloadKind string `json:"workload_kind"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	version, err := parseIfMatch(r.Header.Get("If-Match"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := s.store.UpdateApplication(r.Context(), p, r.PathValue("applicationID"), input.Name, input.Status, input.WorkloadKind, version, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, item.ResourceVersion))
	writeData(w, r, http.StatusOK, item)
}

func (s *Server) getOperation(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	item, err := s.store.GetOperation(r.Context(), p, r.PathValue("operationID"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusOK, item)
}

func (s *Server) cancelOperation(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	action := r.PathValue("operationAction")
	if !strings.HasSuffix(action, ":cancel") {
		writeAPIError(w, r, http.StatusNotFound, "NOT_FOUND", "resource not found")
		return
	}
	operationID := strings.TrimSuffix(action, ":cancel")
	cmd, err := commandFrom(r, map[string]string{"operation_id": operationID})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := s.store.CancelOperation(r.Context(), p, operationID, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusOK, item)
}

func (s *Server) operationEvents(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		s.writeError(w, r, errors.New("streaming is unavailable"))
		return
	}
	after, _ := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	lastWrite := time.Now()
	for {
		events, err := s.store.ListOperationEvents(r.Context(), p, r.PathValue("operationID"), after)
		if err != nil {
			return
		}
		for _, event := range events {
			payload, _ := json.Marshal(event)
			_, _ = fmt.Fprintf(w, "id: %d\nevent: operation\ndata: %s\n\n", event.Sequence, payload)
			after = event.Sequence
			flusher.Flush()
			lastWrite = time.Now()
		}
		operation, err := s.store.GetOperation(r.Context(), p, r.PathValue("operationID"))
		if err != nil {
			return
		}
		if isTerminal(operation.Status) {
			return
		}
		if time.Since(lastWrite) >= 15*time.Second {
			_, _ = io.WriteString(w, ": keepalive\n\n")
			flusher.Flush()
			lastWrite = time.Now()
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Server) listAuditEvents(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 100 {
			s.writeError(w, r, fmt.Errorf("%w: limit must be between 1 and 100", platform.ErrInvalidInput))
			return
		}
		limit = value
	}
	items, err := s.store.ListAuditEvents(r.Context(), p, limit)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) listMembers(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	items, err := s.store.ListMembers(r.Context(), p)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) listRoles(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	items, err := s.store.ListRoles(r.Context(), p)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createRole(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var input struct {
		Code        string                `json:"code"`
		Name        string                `json:"name"`
		Permissions []platform.Permission `json:"permissions"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := s.store.CreateRole(r.Context(), p, input.Code, input.Name, input.Permissions, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusCreated, item)
}

func (s *Server) updateRole(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var input struct {
		Name        string                `json:"name"`
		Permissions []platform.Permission `json:"permissions"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	version, err := parseIfMatch(r.Header.Get("If-Match"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := s.store.UpdateRole(r.Context(), p, r.PathValue("roleID"), input.Name, input.Permissions, version, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, item.ResourceVersion))
	writeData(w, r, http.StatusOK, item)
}

func (s *Server) createRoleBinding(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var input struct {
		UserID        string  `json:"user_id"`
		RoleID        string  `json:"role_id"`
		ProjectID     *string `json:"project_id"`
		EnvironmentID *string `json:"environment_id"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := s.store.CreateRoleBinding(r.Context(), p, input.UserID, input.RoleID, input.ProjectID, input.EnvironmentID, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusCreated, item)
}

func (s *Server) deleteRoleBinding(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	cmd, err := commandFrom(r, map[string]string{"binding_id": r.PathValue("bindingID")})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if err = s.store.DeleteRoleBinding(r.Context(), p, r.PathValue("bindingID"), cmd); err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.ReadyTimeout)
	defer cancel()
	checks := map[string]string{}
	status := http.StatusOK

	var err error
	if s.db == nil {
		err = errors.New("database pool is not configured")
	} else {
		err = s.db.Ping(ctx)
	}
	status = record(checks, "postgres", err, status)
	var migrationVersion int64
	if s.db != nil {
		err = s.db.QueryRow(ctx, `SELECT COALESCE(max(version),0) FROM kupilot_schema_migrations`).Scan(&migrationVersion)
	} else {
		err = errors.New("database pool is not configured")
	}
	if err == nil && migrationVersion < s.cfg.ExpectedMigrationVersion {
		err = fmt.Errorf("schema version %d is behind expected %d", migrationVersion, s.cfg.ExpectedMigrationVersion)
	}
	status = record(checks, "migrations", err, status)

	rdb := redis.NewClient(&redis.Options{Addr: s.cfg.RedisAddress, Password: s.cfg.RedisPassword})
	err = rdb.Ping(ctx).Err()
	_ = rdb.Close()
	status = record(checks, "redis", err, status)

	nc, err := nats.Connect(s.cfg.NATSURL, nats.Timeout(s.cfg.ReadyTimeout))
	if err == nil {
		nc.Close()
	}
	status = record(checks, "nats", err, status)

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.S3Endpoint, nil)
	resp, err := http.DefaultClient.Do(req)
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			err = fmt.Errorf("http status %d", resp.StatusCode)
		}
	}
	status = record(checks, "object_storage", err, status)

	writeData(w, r, status, map[string]any{
		"status": map[bool]string{true: "ready", false: "not_ready"}[status == http.StatusOK],
		"checks": checks,
	})
}

func record(checks map[string]string, name string, err error, status int) int {
	if err == nil {
		checks[name] = "ok"
		return status
	}
	checks[name] = err.Error()
	return http.StatusServiceUnavailable
}

func principal(w http.ResponseWriter, r *http.Request) (identity.Principal, bool) {
	p, ok := identity.FromContext(r.Context())
	if !ok {
		writeAPIError(w, r, http.StatusUnauthorized, "AUTH_REQUIRED", "authentication is required")
	}
	return p, ok
}

func decodeJSON(w http.ResponseWriter, r *http.Request, value any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return fmt.Errorf("%w: malformed JSON body: %v", platform.ErrInvalidInput, err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: request body must contain one JSON object", platform.ErrInvalidInput)
	}
	return nil
}

func (s *Server) writeError(w http.ResponseWriter, r *http.Request, err error) {
	status, code, message := http.StatusInternalServerError, "INTERNAL_ERROR", "an internal error occurred"
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, platform.ErrInvalidInput):
		status, code, message = http.StatusBadRequest, "INVALID_ARGUMENT", err.Error()
	case errors.Is(err, platform.ErrForbidden):
		status, code, message = http.StatusForbidden, "PERMISSION_DENIED", "permission denied"
	case errors.Is(err, platform.ErrNotFound), errors.Is(err, pgx.ErrNoRows):
		status, code, message = http.StatusNotFound, "NOT_FOUND", "resource not found"
	case errors.Is(err, platform.ErrIdempotency):
		status, code, message = http.StatusConflict, "IDEMPOTENCY_KEY_REUSED", "idempotency key was already used for a different request"
	case errors.Is(err, platform.ErrConflict):
		status, code, message = http.StatusPreconditionFailed, "RESOURCE_VERSION_CONFLICT", err.Error()
	case errors.Is(err, platform.ErrStateConflict):
		status, code, message = http.StatusConflict, "STATE_CONFLICT", err.Error()
	case errors.As(err, &pgErr) && pgErr.Code == "23505":
		status, code, message = http.StatusConflict, "ALREADY_EXISTS", "a resource with the same unique value already exists"
	default:
		s.log.Error("request failed", "request_id", requestIDFrom(r), "method", r.Method, "path", r.URL.Path, "error", err)
	}
	if p, ok := identity.FromContext(r.Context()); ok && s.store != nil {
		s.store.RecordRequestFailure(r.Context(), p, r.Method+" "+r.URL.Path, requestIDFrom(r), requestSourceIP(r), r.UserAgent(), r.Header.Get("traceparent"), code)
	}
	writeAPIError(w, r, status, code, strings.TrimPrefix(message, platform.ErrInvalidInput.Error()+": "))
}

func requestID(next http.Handler, allowedOrigin string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if allowedOrigin != "" && r.Header.Get("Origin") == allowedOrigin {
			w.Header().Set("Access-Control-Allow-Origin", allowedOrigin)
			w.Header().Set("Vary", "Origin")
		}
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Request-ID, X-Tenant-ID, Idempotency-Key, If-Match, Last-Event-ID")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		id := r.Header.Get("X-Request-ID")
		if id == "" {
			id = "req-" + uuid.NewString()
			r.Header.Set("X-Request-ID", id)
		}
		w.Header().Set("X-Request-ID", id)
		next.ServeHTTP(w, r)
	})
}

func requestIDFrom(r *http.Request) string { return r.Header.Get("X-Request-ID") }

func commandFrom(r *http.Request, input any) (platform.Command, error) {
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if len(key) < 8 || len(key) > 200 {
		return platform.Command{}, fmt.Errorf("%w: Idempotency-Key is required and must contain 8-200 characters", platform.ErrInvalidInput)
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return platform.Command{}, err
	}
	hash := sha256.Sum256(append([]byte(r.Method+" "+r.URL.Path+"\n"), payload...))
	return platform.Command{RequestID: requestIDFrom(r), IdempotencyKey: key, RequestHash: fmt.Sprintf("%x", hash), SourceIP: requestSourceIP(r), UserAgent: r.UserAgent(), TraceID: r.Header.Get("traceparent")}, nil
}

func requestSourceIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}

func parseIfMatch(value string) (int64, error) {
	value = strings.Trim(strings.TrimSpace(value), `"`)
	version, err := strconv.ParseInt(value, 10, 64)
	if err != nil || version < 1 {
		return 0, fmt.Errorf("%w: If-Match must contain the quoted resource version", platform.ErrInvalidInput)
	}
	return version, nil
}

func isTerminal(status string) bool {
	return status == "succeeded" || status == "failed" || status == "cancelled"
}

func writeData(w http.ResponseWriter, r *http.Request, status int, data any) {
	writeJSON(w, status, map[string]any{"data": data, "request_id": requestIDFrom(r)})
}

func writeAPIError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error":      map[string]any{"code": code, "message": message, "retryable": status == http.StatusServiceUnavailable},
		"request_id": requestIDFrom(r),
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
