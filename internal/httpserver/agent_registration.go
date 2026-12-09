package httpserver

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/pki"
	"github.com/kubepilot/kubepilot/internal/platform"
)

type agentRegistrationStore interface {
	IssueAgentRegistrationToken(context.Context, identity.Principal, string, string, time.Duration, platform.Command) (platform.AgentRegistrationToken, error)
	ListAgentRegistrationTokens(context.Context, identity.Principal, string) ([]platform.AgentRegistrationToken, error)
	RevokeAgentRegistrationToken(context.Context, identity.Principal, string, string, platform.Command) error
	ExchangeAgentRegistrationToken(context.Context, platform.AgentRegistrationExchange) (platform.AgentBootstrapSession, error)
	IssueAgentCertificate(context.Context, string, []byte) (platform.AgentCertificate, error)
	ListAgentCertificates(context.Context, identity.Principal, string) ([]platform.AgentCertificate, error)
	RevokeAgentCertificate(context.Context, identity.Principal, string, string, string, platform.Command) error
	ListAgentConnections(context.Context, identity.Principal, string) ([]platform.AgentConnection, error)
}

type agentResourceStore interface {
	ListClusterResourceSummaries(context.Context, identity.Principal, string, string, string, bool) ([]platform.ClusterResourceSummary, error)
}

func (s *Server) clusterResources(w http.ResponseWriter, r *http.Request) {
	store, ok := s.store.(agentResourceStore)
	if !ok {
		s.writeError(w, r, errors.New("cluster resource store is not configured"))
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	items, err := store.ListClusterResourceSummaries(r.Context(), p, r.PathValue("clusterID"), r.URL.Query().Get("kind"), r.URL.Query().Get("namespace"), r.URL.Query().Get("include_deleted") == "true")
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) agentConnections(w http.ResponseWriter, r *http.Request) {
	store, ok := s.agentRegistrations(w, r)
	if !ok {
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	items, err := store.ListAgentConnections(r.Context(), p, r.PathValue("clusterID"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) agentRegistrations(w http.ResponseWriter, r *http.Request) (agentRegistrationStore, bool) {
	store, ok := s.store.(agentRegistrationStore)
	if !ok {
		s.writeError(w, r, errors.New("agent registration store is not configured"))
		return nil, false
	}
	return store, true
}

func (s *Server) registrationTokens(w http.ResponseWriter, r *http.Request) {
	store, ok := s.agentRegistrations(w, r)
	if !ok {
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	clusterID := r.PathValue("clusterID")
	if r.Method == http.MethodGet {
		items, err := store.ListAgentRegistrationTokens(r.Context(), p, clusterID)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeData(w, r, http.StatusOK, map[string]any{"items": items})
		return
	}
	var input struct {
		Label      string `json:"label"`
		TTLSeconds int64  `json:"ttl_seconds"`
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
	item, err := store.IssueAgentRegistrationToken(r.Context(), p, clusterID, input.Label, time.Duration(input.TTLSeconds)*time.Second, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeData(w, r, http.StatusCreated, item)
}

func (s *Server) revokeRegistrationToken(w http.ResponseWriter, r *http.Request) {
	store, ok := s.agentRegistrations(w, r)
	if !ok {
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	cmd, err := commandFrom(r, map[string]string{"cluster_id": r.PathValue("clusterID"), "token_id": r.PathValue("tokenID")})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if err = store.RevokeAgentRegistrationToken(r.Context(), p, r.PathValue("clusterID"), r.PathValue("tokenID"), cmd); err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) exchangeRegistrationToken(w http.ResponseWriter, r *http.Request) {
	store, ok := s.agentRegistrations(w, r)
	if !ok {
		return
	}
	var input struct {
		Token                string `json:"token"`
		ClusterID            string `json:"cluster_id"`
		ExchangeID           string `json:"exchange_id"`
		AgentID              string `json:"agent_id"`
		ProtocolVersion      string `json:"protocol_version"`
		PublicKeyFingerprint string `json:"public_key_fingerprint"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := store.ExchangeAgentRegistrationToken(r.Context(), platform.AgentRegistrationExchange{Token: input.Token, ClusterID: input.ClusterID, ExchangeID: input.ExchangeID, AgentID: input.AgentID, ProtocolVersion: input.ProtocolVersion, PublicKeyFingerprint: input.PublicKeyFingerprint, RemoteAddress: requestSourceIP(r), UserAgent: r.UserAgent()})
	if err != nil {
		if errors.Is(err, platform.ErrAgentRegistrationToken) {
			writeAPIError(w, r, http.StatusUnauthorized, "AGENT_REGISTRATION_TOKEN_INVALID", "agent registration token is invalid, expired, revoked, or already used")
			return
		}
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeData(w, r, http.StatusCreated, item)
}

func (s *Server) issueAgentCertificate(w http.ResponseWriter, r *http.Request) {
	store, ok := s.agentRegistrations(w, r)
	if !ok {
		return
	}
	var input struct {
		CSRPEM string `json:"csr_pem"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := store.IssueAgentCertificate(r.Context(), r.PathValue("sessionID"), []byte(input.CSRPEM))
	if err != nil {
		if errors.Is(err, platform.ErrAgentBootstrapSession) || errors.Is(err, pki.ErrPublicKeyFingerprint) {
			writeAPIError(w, r, http.StatusUnauthorized, "AGENT_BOOTSTRAP_PROOF_INVALID", "agent bootstrap proof is invalid or expired")
			return
		}
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeData(w, r, http.StatusCreated, item)
}

func (s *Server) agentCertificates(w http.ResponseWriter, r *http.Request) {
	store, ok := s.agentRegistrations(w, r)
	if !ok {
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	items, err := store.ListAgentCertificates(r.Context(), p, r.PathValue("clusterID"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) revokeAgentCertificate(w http.ResponseWriter, r *http.Request) {
	store, ok := s.agentRegistrations(w, r)
	if !ok {
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var input struct {
		Reason string `json:"reason"`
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
	if err = store.RevokeAgentCertificate(r.Context(), p, r.PathValue("clusterID"), r.PathValue("serialHex"), input.Reason, cmd); err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
