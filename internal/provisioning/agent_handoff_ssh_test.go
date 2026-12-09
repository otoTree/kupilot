package provisioning

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
)

type sshHandoffExecutor struct {
	command string
	input   []byte
	output  string
}

func (e *sshHandoffExecutor) Run(context.Context, identity.Principal, string, string, map[string]string) (string, error) {
	return e.output, nil
}

func (e *sshHandoffExecutor) RunInput(_ context.Context, _ identity.Principal, _ string, command string, _ map[string]string, input []byte) (string, error) {
	e.command = command
	e.input = append([]byte(nil), input...)
	return "", nil
}

func TestSSHAgentBootstrapInstallerUsesStdinAndFixedCredentialPath(t *testing.T) {
	taskID, clusterID, hostID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	store := executionContextStoreStub{value: platform.ProvisioningExecutionContext{Task: platform.ProvisioningTask{ID: taskID}, Cluster: platform.Cluster{ID: clusterID}, Hosts: []platform.ProvisioningHost{{Host: platform.Host{ID: hostID}, Role: "server"}}}}
	executor := &sshHandoffExecutor{}
	installer := SSHAgentBootstrapInstaller{Store: store, Executor: executor}
	token := "kpr_" + strings.Repeat("a", 43)
	if err := installer.Install(context.Background(), identity.Principal{}, AgentBootstrapMaterial{TaskID: taskID, ClusterID: clusterID, Token: token}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(executor.command, token) || string(executor.input) != token+"\n" {
		t.Fatalf("token was not isolated to SSH stdin: command=%s input=%q", executor.command, executor.input)
	}
	if !strings.Contains(executor.command, "/var/lib/kupilot/agent-bootstrap/"+taskID+".token") || strings.Contains(executor.command, clusterID) {
		t.Fatalf("unexpected bootstrap path: %s", executor.command)
	}
	executor.output = "installed"
	if installed, err := installer.Installed(context.Background(), identity.Principal{}, taskID, clusterID); err != nil || !installed {
		t.Fatalf("installed marker was not detected: installed=%v err=%v", installed, err)
	}
}
