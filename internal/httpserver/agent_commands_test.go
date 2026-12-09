package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kubepilot/kubepilot/internal/config"
	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
)

type agentCommandFakeStore struct{ *fakeStore }

func (f *agentCommandFakeStore) CreateAgentCommand(context.Context, identity.Principal, string, string, string, string, json.RawMessage, int64, time.Duration, platform.Command) (platform.AgentCommandSubmission, error) {
	return platform.AgentCommandSubmission{Command: platform.AgentCommand{ID: "30000000-0000-0000-0000-000000000031", Status: "queued"}, Operation: platform.Operation{ID: "30000000-0000-0000-0000-000000000032", Status: "pending"}}, nil
}
func (f *agentCommandFakeStore) ListAgentCommands(context.Context, identity.Principal, string) ([]platform.AgentCommand, error) {
	return []platform.AgentCommand{{ID: "30000000-0000-0000-0000-000000000031", Status: "succeeded"}}, nil
}

func TestAgentCommandAPIQueuesAsyncOperation(t *testing.T) {
	handler := New(config.LoadAPI(), slog.Default(), nil, &agentCommandFakeStore{fakeStore: &fakeStore{}}).Handler()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/ops/clusters/30000000-0000-0000-0000-000000000002/agent-commands", bytes.NewBufferString(`{"agent_id":"agent-test","type":"ping.v1","payload":{},"ttl_seconds":60}`))
	request.Header.Set("Idempotency-Key", "agent-command-test")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted || !bytes.Contains(response.Body.Bytes(), []byte(`"operation"`)) {
		t.Fatalf("unexpected command response %d: %s", response.Code, response.Body.String())
	}
}
