package provisioning

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/kubepilot/kubepilot/internal/identity"
)

var provisionerEnvironmentName = regexp.MustCompile(`^KUPILOT_[A-Z0-9_]{1,80}$`)

type IsolatedExecutor struct {
	Delegate HostExecutor
}

func (e IsolatedExecutor) Run(ctx context.Context, principal identity.Principal, hostID, command string, env map[string]string) (string, error) {
	if e.Delegate == nil {
		return "", fmt.Errorf("isolated executor is not configured")
	}
	if strings.TrimSpace(hostID) == "" || !allowedProvisioningCommand(command) {
		return "", fmt.Errorf("provisioning command rejected by isolation policy")
	}
	if len(env) > 16 {
		return "", fmt.Errorf("provisioning environment rejected by isolation policy")
	}
	safeEnvironment := make(map[string]string, len(env))
	for key, value := range env {
		lowerKey := strings.ToLower(key)
		if !provisionerEnvironmentName.MatchString(key) || len(value) > 256 || strings.ContainsAny(value, "\r\n\x00") || strings.Contains(lowerKey, "token") || strings.Contains(lowerKey, "secret") || strings.Contains(lowerKey, "password") || strings.Contains(lowerKey, "private_key") {
			return "", fmt.Errorf("provisioning environment rejected by isolation policy")
		}
		safeEnvironment[key] = value
	}
	return e.Delegate.Run(ctx, principal, hostID, command, safeEnvironment)
}

func allowedProvisioningCommand(command string) bool {
	if command == HostPreflightCommand {
		return true
	}
	switch command {
	case "install-rke2-server", "install-rke2-agent", "verify-rke2-cluster",
		"install-k3s-server", "install-k3s-agent", "verify-k3s-cluster":
		return true
	default:
		return false
	}
}
