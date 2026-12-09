package provisioning

import (
	"context"
	"strings"
	"testing"

	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
)

func TestParseAndValidateHostFacts(t *testing.T) {
	facts, err := ParseHostFacts("os=Linux\narch=x86_64\nkernel=6.8.0-31-generic\ncpu=4\nmemory_bytes=8589934592\nswap_bytes=0\ndisk_bytes=107374182400\nclock_offset_seconds=-1\nport_6443_in_use=0\nport_9345_in_use=0\n")
	if err != nil {
		t.Fatal(err)
	}
	checks := ValidateHostFacts(facts, DefaultPreflightRequirements())
	for _, check := range checks {
		if check.Status != "passed" {
			t.Fatalf("unexpected failed check: %+v", check)
		}
	}
	facts.MemoryBytes = 1
	checks = ValidateHostFacts(facts, DefaultPreflightRequirements())
	if checks[4].Status != "failed" || checks[4].Message != "insufficient memory" {
		t.Fatalf("memory failure was not deterministic: %+v", checks[4])
	}
	if _, err := ParseHostFacts("os=linux\nos=linux\narch=amd64\n"); err == nil {
		t.Fatal("duplicate or incomplete preflight facts were accepted")
	}
}

type preflightDelegate struct {
	output  string
	command string
}

func (d *preflightDelegate) Run(context.Context, identity.Principal, string, string, map[string]string) (string, error) {
	return d.output, nil
}

func TestPreflightExecutorRejectsBadFactsAndKeepsCommandStatic(t *testing.T) {
	delegate := &preflightDelegate{output: "os=linux\narch=amd64\nkernel=6.8.0\ncpu=4\nmemory_bytes=8589934592\nswap_bytes=0\ndisk_bytes=107374182400\nclock_offset_seconds=0\nport_6443_in_use=0\nport_9345_in_use=0\n"}
	executor := PreflightExecutor{Delegate: delegate}
	output, err := executor.Run(context.Background(), identity.Principal{}, "host-1", HostPreflightCommand, nil)
	if err != nil || !strings.Contains(output, "os=linux") {
		t.Fatalf("valid preflight failed: %q %v", output, err)
	}
	delegate.output = "os=linux\narch=amd64\nkernel=6.8.0\ncpu=1\nmemory_bytes=8589934592\nswap_bytes=0\ndisk_bytes=107374182400\nclock_offset_seconds=0\nport_6443_in_use=0\nport_9345_in_use=0\n"
	if _, err := executor.Run(context.Background(), identity.Principal{}, "host-1", HostPreflightCommand, nil); err == nil {
		t.Fatal("insufficient host was accepted")
	}
	if _, err := executor.Run(context.Background(), identity.Principal{}, "host-1", "user-command", nil); err != nil {
		t.Fatalf("non-preflight command was unexpectedly parsed: %v", err)
	}
}

func TestBuildRKE2PlanIsStableAndSecretFree(t *testing.T) {
	cluster := platform.Cluster{ID: "cluster-1", Name: "demo", Distribution: "rke2", KubernetesVersion: "v1.32.0+rke2r1"}
	worker := platform.Host{ID: "host-2", Name: "worker", Address: "10.0.0.2", Username: "root"}
	server := platform.Host{ID: "host-1", Name: "server", Address: "10.0.0.1", Username: "root"}
	plan, err := BuildRKE2Plan(cluster, []ClusterHost{{Host: worker, Role: "worker"}, {Host: server, Role: "server"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan) != 5 || plan[0].Command != HostPreflightCommand || plan[1].Command != "install-rke2-server" || plan[4].Command != "verify-rke2-cluster" {
		t.Fatalf("unexpected deterministic plan: %+v", plan)
	}
	for _, step := range plan {
		for key, value := range step.Environment {
			if strings.Contains(strings.ToLower(key+"="+value), "token") || strings.Contains(strings.ToLower(key+"="+value), "secret") {
				t.Fatalf("secret-like value entered plan: %s=%s", key, value)
			}
		}
	}
	if _, err := BuildRKE2Plan(cluster, []ClusterHost{{Host: worker, Role: "worker"}}); err == nil {
		t.Fatal("worker-only cluster plan was accepted")
	}
}
