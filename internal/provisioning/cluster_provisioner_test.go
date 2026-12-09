package provisioning

import (
	"context"
	"testing"

	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
)

type executionContextStoreStub struct {
	value platform.ProvisioningExecutionContext
}

func (s executionContextStoreStub) GetProvisioningExecutionContext(context.Context, identity.Principal, string) (platform.ProvisioningExecutionContext, error) {
	return s.value, nil
}

func TestClusterProvisionerBuildsAndRunsPersistedPlan(t *testing.T) {
	store := newMemoryStepStore()
	executor := &scriptedHostExecutor{results: []executorResult{
		{output: "os=linux\narch=amd64\nkernel=6.8.0\ncpu=4\nmemory_bytes=8589934592\nswap_bytes=0\ndisk_bytes=107374182400\nclock_offset_seconds=0\nport_6443_in_use=0\nport_9345_in_use=0\n"},
		{output: "installed"},
		{output: "verified"},
	}}
	host := platform.Host{ID: "host-1", Name: "server", Address: "10.0.0.1", Username: "root"}
	contextStore := executionContextStoreStub{value: platform.ProvisioningExecutionContext{
		Task:    platform.ProvisioningTask{ID: "task-1"},
		Cluster: platform.Cluster{ID: "cluster-1", Name: "demo", Distribution: "rke2", KubernetesVersion: "v1.32.0+rke2r1"},
		Hosts:   []platform.ProvisioningHost{{Host: host, Role: "server"}},
	}}
	isolation := IsolatedExecutor{Delegate: executor}
	validator := PreflightExecutor{Delegate: isolation}
	provisioner := ClusterProvisioner{Store: contextStore, Runner: TaskRunner{Store: store, Executor: validator}}
	if err := provisioner.RunTask(context.Background(), identity.Principal{}, "task-1"); err != nil {
		t.Fatal(err)
	}
	if len(executor.commands) != 3 || executor.commands[0] != HostPreflightCommand || executor.commands[1] != "install-rke2-server" || executor.commands[2] != "verify-rke2-cluster" {
		t.Fatalf("unexpected provisioner execution: %+v", executor.commands)
	}
	if store.statuses[len(store.statuses)-1] != "succeeded" {
		t.Fatalf("provisioning task did not finish: %+v", store.statuses)
	}
}
