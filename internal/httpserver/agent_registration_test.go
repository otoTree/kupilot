package httpserver

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kubepilot/kubepilot/internal/config"
	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
)

type agentRegistrationFakeStore struct {
	*fakeStore
	exchangeErr error
}

func (f *agentRegistrationFakeStore) IssueAgentRegistrationToken(context.Context, identity.Principal, string, string, time.Duration, platform.Command) (platform.AgentRegistrationToken, error) {
	return platform.AgentRegistrationToken{ID: "30000000-0000-0000-0000-000000000001", ClusterID: "30000000-0000-0000-0000-000000000002", Token: "kpr_test-only-plaintext", ExpiresAt: time.Now().Add(time.Minute)}, nil
}
func (f *agentRegistrationFakeStore) ListAgentRegistrationTokens(context.Context, identity.Principal, string) ([]platform.AgentRegistrationToken, error) {
	return []platform.AgentRegistrationToken{}, nil
}
func (f *agentRegistrationFakeStore) RevokeAgentRegistrationToken(context.Context, identity.Principal, string, string, platform.Command) error {
	return nil
}
func (f *agentRegistrationFakeStore) ExchangeAgentRegistrationToken(context.Context, platform.AgentRegistrationExchange) (platform.AgentBootstrapSession, error) {
	if f.exchangeErr != nil {
		return platform.AgentBootstrapSession{}, f.exchangeErr
	}
	return platform.AgentBootstrapSession{ID: "30000000-0000-0000-0000-000000000003", ClusterID: "30000000-0000-0000-0000-000000000002", ExchangeID: "30000000-0000-0000-0000-000000000004", Status: "pending_certificate"}, nil
}
func (f *agentRegistrationFakeStore) IssueAgentCertificate(context.Context, string, []byte) (platform.AgentCertificate, error) {
	return platform.AgentCertificate{ID: "30000000-0000-0000-0000-000000000005", CertificatePEM: "certificate", CACertificatePEM: "ca"}, nil
}
func (f *agentRegistrationFakeStore) ListAgentCertificates(context.Context, identity.Principal, string) ([]platform.AgentCertificate, error) {
	return []platform.AgentCertificate{}, nil
}
func (f *agentRegistrationFakeStore) RevokeAgentCertificate(context.Context, identity.Principal, string, string, string, platform.Command) error {
	return nil
}
func (f *agentRegistrationFakeStore) ListAgentConnections(context.Context, identity.Principal, string) ([]platform.AgentConnection, error) {
	return []platform.AgentConnection{{ID: "30000000-0000-0000-0000-000000000006", AgentID: "agent-test", Status: "connected", LastSequence: 12}}, nil
}

func TestAgentRegistrationExchangeIsPublicAndNotCacheable(t *testing.T) {
	store := &agentRegistrationFakeStore{fakeStore: &fakeStore{}}
	handler := New(config.LoadAPI(), slog.Default(), nil, store).Handler()
	body := `{"token":"kpr_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","cluster_id":"30000000-0000-0000-0000-000000000002","exchange_id":"30000000-0000-0000-0000-000000000004","agent_id":"agent-test","protocol_version":"v1","public_key_fingerprint":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`
	request := httptest.NewRequest(http.MethodPost, "/api/v1/agent/registrations:exchange", bytes.NewBufferString(body))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("expected public exchange 201, got %d: %s", response.Code, response.Body.String())
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("exchange response may be cached: %q", response.Header().Get("Cache-Control"))
	}
}

func TestIssueAgentRegistrationTokenIsAuthenticatedAndNotCacheable(t *testing.T) {
	store := &agentRegistrationFakeStore{fakeStore: &fakeStore{}}
	handler := New(config.LoadAPI(), slog.Default(), nil, store).Handler()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/ops/clusters/30000000-0000-0000-0000-000000000002/registration-tokens", bytes.NewBufferString(`{"label":"node-agent","ttl_seconds":900}`))
	request.Header.Set("Idempotency-Key", "agent-token-test-key")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("expected token issue 201, got %d: %s", response.Code, response.Body.String())
	}
	if response.Header().Get("Cache-Control") != "no-store" || !bytes.Contains(response.Body.Bytes(), []byte("kpr_test-only-plaintext")) {
		t.Fatalf("token response was cacheable or missing plaintext: headers=%v body=%s", response.Header(), response.Body.String())
	}
}

func TestAgentRegistrationExchangeUsesOpaqueUnauthorizedError(t *testing.T) {
	store := &agentRegistrationFakeStore{fakeStore: &fakeStore{}, exchangeErr: platform.ErrAgentRegistrationToken}
	handler := New(config.LoadAPI(), slog.Default(), nil, store).Handler()
	body := `{"token":"kpr_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","cluster_id":"30000000-0000-0000-0000-000000000002","exchange_id":"30000000-0000-0000-0000-000000000004","agent_id":"agent-test","protocol_version":"v1","public_key_fingerprint":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`
	request := httptest.NewRequest(http.MethodPost, "/api/v1/agent/registrations:exchange", bytes.NewBufferString(body))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized || !bytes.Contains(response.Body.Bytes(), []byte("AGENT_REGISTRATION_TOKEN_INVALID")) {
		t.Fatalf("unexpected invalid token response %d: %s", response.Code, response.Body.String())
	}
}

func TestAgentConnectionsExposeDurableStatus(t *testing.T) {
	store := &agentRegistrationFakeStore{fakeStore: &fakeStore{}}
	handler := New(config.LoadAPI(), slog.Default(), nil, store).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/ops/clusters/30000000-0000-0000-0000-000000000002/agents", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !bytes.Contains(response.Body.Bytes(), []byte(`"last_sequence":12`)) {
		t.Fatalf("unexpected Agent connection response %d: %s", response.Code, response.Body.String())
	}
}
