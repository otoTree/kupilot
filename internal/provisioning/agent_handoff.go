package provisioning

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
)

type AgentBootstrapMaterial struct {
	TaskID    string
	ClusterID string
	TokenID   string
	Token     string
	ExpiresAt time.Time
}

type AgentBootstrapInstaller interface {
	Installed(context.Context, identity.Principal, string, string) (bool, error)
	Install(context.Context, identity.Principal, AgentBootstrapMaterial) error
}

type AgentRegistrationTokenStore interface {
	IssueAgentRegistrationToken(context.Context, identity.Principal, string, string, time.Duration, platform.Command) (platform.AgentRegistrationToken, error)
	RevokeAgentRegistrationToken(context.Context, identity.Principal, string, string, platform.Command) error
}

type RegistrationTokenHandoff struct {
	Store     AgentRegistrationTokenStore
	Installer AgentBootstrapInstaller
	TTL       time.Duration
}

func (h RegistrationTokenHandoff) Prepare(ctx context.Context, principal identity.Principal, taskID, clusterID string) error {
	if h.Store == nil || h.Installer == nil || taskID == "" || clusterID == "" {
		return fmt.Errorf("Agent registration handoff is not configured")
	}
	installed, err := h.Installer.Installed(ctx, principal, taskID, clusterID)
	if err != nil {
		return err
	}
	if installed {
		return nil
	}
	ttl := h.TTL
	if ttl == 0 {
		ttl = 15 * time.Minute
	}
	requestID := uuid.NewString()
	digest := sha256.Sum256([]byte(taskID + ":" + clusterID + ":" + requestID))
	command := platform.Command{RequestID: requestID, IdempotencyKey: "provisioner-handoff-" + requestID, RequestHash: fmt.Sprintf("%x", digest)}
	token, err := h.Store.IssueAgentRegistrationToken(ctx, principal, clusterID, "provisioner:"+taskID, ttl, command)
	if err != nil {
		return err
	}
	if token.Token == "" {
		return fmt.Errorf("Agent registration token plaintext is unavailable")
	}
	material := AgentBootstrapMaterial{TaskID: taskID, ClusterID: clusterID, TokenID: token.ID, Token: token.Token, ExpiresAt: token.ExpiresAt}
	if err = h.Installer.Install(ctx, principal, material); err == nil {
		material.Token = ""
		return nil
	}
	material.Token = ""
	revokeID := uuid.NewString()
	revokeDigest := sha256.Sum256([]byte(token.ID + ":" + revokeID))
	revokeCommand := platform.Command{RequestID: revokeID, IdempotencyKey: "provisioner-revoke-" + revokeID, RequestHash: fmt.Sprintf("%x", revokeDigest)}
	revokeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	revokeErr := h.Store.RevokeAgentRegistrationToken(revokeCtx, principal, clusterID, token.ID, revokeCommand)
	return errors.Join(err, revokeErr)
}
