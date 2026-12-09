package providers

import (
	"context"
	"testing"
)

func TestFakeProvidersCoverHostKeyDNSAndVolumeSemantics(t *testing.T) {
	ctx := context.Background()
	ssh := NewFakeSSHRunner()
	if _, err := ssh.Test(ctx, HostTarget{Address: "node", Username: "root", Port: 22, HostKeyFingerprint: "sha256:a"}); err != nil {
		t.Fatal(err)
	}
	checks, err := ssh.Test(ctx, HostTarget{Address: "node", Username: "root", Port: 22, HostKeyFingerprint: "sha256:b"})
	if err != nil || len(checks) != 1 || checks[0].Status != "failed" {
		t.Fatalf("expected host key block: %+v %v", checks, err)
	}
	dns := NewFakeDNSProvider()
	if err := dns.Upsert(ctx, DNSRecord{Name: "app.example.test", Type: "TXT", Value: "token"}); err != nil {
		t.Fatal(err)
	}
	records, err := dns.Lookup(ctx, "app.example.test", "TXT")
	if err != nil || len(records) != 1 {
		t.Fatalf("unexpected DNS lookup: %+v %v", records, err)
	}
	storage := NewFakeStorageDriver()
	if _, err := storage.Provision(ctx, "ns", VolumeSpec{Name: "data", CapacityBytes: 10}); err != nil {
		t.Fatal(err)
	}
	if err := storage.Expand(ctx, "ns", 20); err != nil {
		t.Fatal(err)
	}
	if err := storage.Expand(ctx, "ns", 5); err == nil {
		t.Fatal("expected shrink rejection")
	}
}

type resolverStub struct{}

func (resolverStub) Credential(context.Context, string, string) (Credential, error) {
	return Credential{Type: "password", Bytes: []byte("secret")}, nil
}

func TestFakeSSHRunnerCoversCredentialTypesAndProxyJumpWithoutLoggingSecretBytes(t *testing.T) {
	runner := NewFakeSSHRunner()
	runner.Resolver = resolverStub{}
	checks, err := runner.Test(context.Background(), HostTarget{Address: "10.0.0.3", Username: "root", Port: 22, CredentialRef: "k8s://platform/node#password", CredentialType: "password", HostKeyFingerprint: "sha256:node", Bastion: &BastionTarget{Address: "10.0.0.2", Username: "jump", Port: 22, CredentialRef: "vault://secret/jump#private_key", CredentialType: "private_key", HostKeyFingerprint: "sha256:jump"}})
	if err != nil || len(checks) != 2 || checks[1].Status != "passed" {
		t.Fatalf("ProxyJump credential preflight failed: %+v %v", checks, err)
	}
	if len(runner.Commands) != 0 {
		t.Fatal("credential material was recorded before command execution")
	}
}
