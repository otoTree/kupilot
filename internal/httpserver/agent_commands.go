package httpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
)

type agentCommandStore interface {
	CreateAgentCommand(context.Context, identity.Principal, string, string, string, string, json.RawMessage, int64, time.Duration, platform.Command) (platform.AgentCommandSubmission, error)
	ListAgentCommands(context.Context, identity.Principal, string) ([]platform.AgentCommand, error)
}

func (s *Server) agentCommands(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	store, ok := s.store.(agentCommandStore)
	if !ok {
		s.writeError(w, r, fmt.Errorf("Agent command store is not configured"))
		return
	}
	clusterID := r.PathValue("clusterID")
	if r.Method == http.MethodGet {
		items, err := store.ListAgentCommands(r.Context(), p, clusterID)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeData(w, r, http.StatusOK, map[string]any{"items": items})
		return
	}
	var input struct {
		AgentID                 string          `json:"agent_id"`
		Type                    string          `json:"type"`
		Namespace               string          `json:"namespace"`
		Payload                 json.RawMessage `json:"payload"`
		ExpectedResourceVersion int64           `json:"expected_resource_version"`
		TTLSeconds              int64           `json:"ttl_seconds"`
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
	submission, err := store.CreateAgentCommand(r.Context(), p, clusterID, input.AgentID, input.Type, input.Namespace, input.Payload, input.ExpectedResourceVersion, time.Duration(input.TTLSeconds)*time.Second, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusAccepted, submission)
}
