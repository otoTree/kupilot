package provisioning

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
)

type SSHInputExecutor interface {
	Run(context.Context, identity.Principal, string, string, map[string]string) (string, error)
	RunInput(context.Context, identity.Principal, string, string, map[string]string, []byte) (string, error)
}

type SSHAgentBootstrapInstaller struct {
	Store    ExecutionContextStore
	Executor SSHInputExecutor
}

func (i SSHAgentBootstrapInstaller) Installed(ctx context.Context, principal identity.Principal, taskID, clusterID string) (bool, error) {
	hostID, path, err := i.target(ctx, principal, taskID, clusterID)
	if err != nil {
		return false, err
	}
	command := "if [ -s '" + path + "' ]; then printf 'installed'; fi"
	output, err := i.Executor.Run(ctx, principal, hostID, command, nil)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(output) == "installed", nil
}

func (i SSHAgentBootstrapInstaller) Install(ctx context.Context, principal identity.Principal, material AgentBootstrapMaterial) error {
	hostID, path, err := i.target(ctx, principal, material.TaskID, material.ClusterID)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(material.Token, "kpr_") || len(material.Token) < 40 || len(material.Token) > 512 {
		return fmt.Errorf("Agent bootstrap token rejected")
	}
	temporary := path + ".tmp"
	command := "install -d -m 0700 '/var/lib/kupilot/agent-bootstrap' && umask 077 && cat > '" + temporary + "' && chmod 0600 '" + temporary + "' && mv '" + temporary + "' '" + path + "'"
	payload := []byte(material.Token + "\n")
	defer clear(payload)
	_, err = i.Executor.RunInput(ctx, principal, hostID, command, nil, payload)
	return err
}

func (i SSHAgentBootstrapInstaller) target(ctx context.Context, principal identity.Principal, taskID, clusterID string) (string, string, error) {
	if i.Store == nil || i.Executor == nil {
		return "", "", fmt.Errorf("SSH Agent bootstrap installer is not configured")
	}
	if _, err := uuid.Parse(taskID); err != nil {
		return "", "", platform.ErrInvalidInput
	}
	if _, err := uuid.Parse(clusterID); err != nil {
		return "", "", platform.ErrInvalidInput
	}
	execution, err := i.Store.GetProvisioningExecutionContext(ctx, principal, taskID)
	if err != nil {
		return "", "", err
	}
	if execution.Cluster.ID != clusterID {
		return "", "", platform.ErrConflict
	}
	for _, item := range execution.Hosts {
		if item.Role == "server" {
			return item.Host.ID, "/var/lib/kupilot/agent-bootstrap/" + taskID + ".token", nil
		}
	}
	return "", "", fmt.Errorf("cluster has no server host")
}
