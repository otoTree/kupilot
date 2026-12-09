package provisioning

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
)

type handoffTokenStore struct {
	issued  int
	revoked int
}

func (s *handoffTokenStore) IssueAgentRegistrationToken(_ context.Context, _ identity.Principal, clusterID, _ string, _ time.Duration, _ platform.Command) (platform.AgentRegistrationToken, error) {
	s.issued++
	return platform.AgentRegistrationToken{ID: "token-1", ClusterID: clusterID, Token: "kpr_test-token", ExpiresAt: time.Now().Add(time.Minute)}, nil
}

func (s *handoffTokenStore) RevokeAgentRegistrationToken(context.Context, identity.Principal, string, string, platform.Command) error {
	s.revoked++
	return nil
}

type handoffInstaller struct {
	installed bool
	fail      bool
	material  AgentBootstrapMaterial
}

func (i *handoffInstaller) Installed(context.Context, identity.Principal, string, string) (bool, error) {
	return i.installed, nil
}

func (i *handoffInstaller) Install(_ context.Context, _ identity.Principal, material AgentBootstrapMaterial) error {
	if i.fail {
		return errors.New("install failed")
	}
	i.installed = true
	i.material = material
	return nil
}

func TestRegistrationTokenHandoffIsIdempotentAndNeverReturnsTokenAfterInstall(t *testing.T) {
	store := &handoffTokenStore{}
	installer := &handoffInstaller{}
	handoff := RegistrationTokenHandoff{Store: store, Installer: installer}
	if err := handoff.Prepare(context.Background(), identity.Principal{}, "task-1", "cluster-1"); err != nil {
		t.Fatal(err)
	}
	if store.issued != 1 || installer.material.Token != "kpr_test-token" {
		t.Fatalf("handoff did not stage token: issued=%d material=%+v", store.issued, installer.material)
	}
	if err := handoff.Prepare(context.Background(), identity.Principal{}, "task-1", "cluster-1"); err != nil {
		t.Fatal(err)
	}
	if store.issued != 1 {
		t.Fatalf("idempotent handoff issued another token: %d", store.issued)
	}
}

func TestRegistrationTokenHandoffRevokesWhenInstallerFails(t *testing.T) {
	store := &handoffTokenStore{}
	installer := &handoffInstaller{fail: true}
	err := (RegistrationTokenHandoff{Store: store, Installer: installer}).Prepare(context.Background(), identity.Principal{}, "task-1", "cluster-1")
	if err == nil || store.issued != 1 || store.revoked != 1 {
		t.Fatalf("failed handoff did not revoke token: err=%v issued=%d revoked=%d", err, store.issued, store.revoked)
	}
}
