package provisioning

import (
	"context"
	"testing"

	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/providers"
)

type targetRunner struct{}

func (targetRunner) Test(context.Context, providers.HostTarget) ([]providers.HostCheck, error) {
	return nil, nil
}
func (targetRunner) Run(context.Context, providers.HostTarget, string, map[string]string) (string, error) {
	return "", nil
}
func (targetRunner) RunInput(context.Context, providers.HostTarget, string, map[string]string, []byte) (string, error) {
	return "", nil
}

func TestSSHExecutorRequiresConfiguredStoreAndRunner(t *testing.T) {
	if _, err := (SSHExecutor{}).Target(context.Background(), identity.Principal{}, "host"); err == nil {
		t.Fatal("unconfigured SSH executor was accepted")
	}
	_ = targetRunner{}
}
