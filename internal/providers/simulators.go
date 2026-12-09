package providers

import (
	"context"
	"fmt"
	"sync"
)

type FakeSSHRunner struct {
	Simulator
	Resolver     CredentialResolver
	mu           sync.Mutex
	fingerprints map[string]string
	Commands     []string
	InputRuns    int
}

func NewFakeSSHRunner() *FakeSSHRunner { return &FakeSSHRunner{fingerprints: map[string]string{}} }
func (r *FakeSSHRunner) Test(ctx context.Context, target HostTarget) ([]HostCheck, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	if target.Address == "" || target.Username == "" || target.Port < 1 {
		return nil, fmt.Errorf("invalid SSH target")
	}
	if r.Resolver != nil {
		if _, err := r.Resolver.Credential(ctx, target.CredentialType, target.CredentialRef); err != nil {
			return []HostCheck{{Name: "credential", Status: "failed", Message: "credential resolution failed"}}, nil
		}
		if target.Bastion != nil {
			if _, err := r.Resolver.Credential(ctx, target.Bastion.CredentialType, target.Bastion.CredentialRef); err != nil {
				return []HostCheck{{Name: "bastion_credential", Status: "failed", Message: "bastion credential resolution failed"}}, nil
			}
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := target.Address
	if target.Bastion != nil {
		key = target.Bastion.Address + "->" + key
	}
	fingerprint := target.HostKeyFingerprint
	known := r.fingerprints[key]
	if known != "" && fingerprint != "" && known != fingerprint {
		return []HostCheck{{Name: "host_key", Status: "failed", Message: "host key fingerprint changed"}}, nil
	}
	if known == "" && fingerprint != "" {
		r.fingerprints[key] = fingerprint
	}
	return []HostCheck{{Name: "connectivity", Status: "passed", Message: "SSH connection accepted"}, {Name: "host_key", Status: "passed", Message: "fingerprint pinned"}}, nil
}
func (r *FakeSSHRunner) Run(ctx context.Context, target HostTarget, command string, env map[string]string) (string, error) {
	if _, err := r.Test(ctx, target); err != nil {
		return "", err
	}
	r.mu.Lock()
	r.Commands = append(r.Commands, command)
	r.mu.Unlock()
	return fmt.Sprintf("fake ssh executed %q with %d env vars", command, len(env)), nil
}

func (r *FakeSSHRunner) RunInput(ctx context.Context, target HostTarget, command string, env map[string]string, input []byte) (string, error) {
	if len(input) == 0 {
		return "", fmt.Errorf("SSH input is required")
	}
	output, err := r.Run(ctx, target, command, env)
	if err == nil {
		r.mu.Lock()
		r.InputRuns++
		r.mu.Unlock()
	}
	return output, err
}

type FakeDNSProvider struct {
	Simulator
	mu      sync.Mutex
	Records map[string]DNSRecord
}

func NewFakeDNSProvider() *FakeDNSProvider { return &FakeDNSProvider{Records: map[string]DNSRecord{}} }
func (d *FakeDNSProvider) Upsert(_ context.Context, record DNSRecord) error {
	if err := d.Validate(); err != nil {
		return err
	}
	if record.Name == "" || record.Type == "" || record.Value == "" {
		return fmt.Errorf("invalid DNS record")
	}
	d.mu.Lock()
	d.Records[record.Name+"/"+record.Type] = record
	d.mu.Unlock()
	return nil
}
func (d *FakeDNSProvider) Lookup(_ context.Context, name, typ string) ([]DNSRecord, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	record, ok := d.Records[name+"/"+typ]
	if !ok {
		return []DNSRecord{}, nil
	}
	return []DNSRecord{record}, nil
}
func (d *FakeDNSProvider) Delete(_ context.Context, record DNSRecord) error {
	if err := d.Validate(); err != nil {
		return err
	}
	d.mu.Lock()
	delete(d.Records, record.Name+"/"+record.Type)
	d.mu.Unlock()
	return nil
}

type FakeStorageDriver struct {
	Simulator
	mu      sync.Mutex
	Volumes map[string]VolumeSpec
}

func NewFakeStorageDriver() *FakeStorageDriver {
	return &FakeStorageDriver{Volumes: map[string]VolumeSpec{}}
}
func (d *FakeStorageDriver) Provision(_ context.Context, namespace string, spec VolumeSpec) (string, error) {
	if err := d.Validate(); err != nil {
		return "", err
	}
	if spec.Name == "" || spec.CapacityBytes < 1 {
		return "", fmt.Errorf("invalid volume")
	}
	id := namespace + "/" + spec.Name
	d.mu.Lock()
	d.Volumes[id] = spec
	d.mu.Unlock()
	return "pvc-" + spec.Name, nil
}
func (d *FakeStorageDriver) Expand(_ context.Context, namespace string, capacity int64) error {
	if err := d.Validate(); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for id, spec := range d.Volumes {
		if len(id) >= len(namespace)+1 && id[:len(namespace)+1] == namespace+"/" {
			if capacity < spec.CapacityBytes {
				return fmt.Errorf("volume cannot shrink")
			}
			spec.CapacityBytes = capacity
			d.Volumes[id] = spec
			return nil
		}
	}
	return fmt.Errorf("volume not found")
}
func (d *FakeStorageDriver) Delete(_ context.Context, namespace string, retain bool) error {
	if err := d.Validate(); err != nil {
		return err
	}
	if retain {
		return nil
	}
	d.mu.Lock()
	for id := range d.Volumes {
		if len(id) >= len(namespace)+1 && id[:len(namespace)+1] == namespace+"/" {
			delete(d.Volumes, id)
		}
	}
	d.mu.Unlock()
	return nil
}

type FakeClusterProvider struct {
	Simulator
	mu        sync.Mutex
	Manifests map[string][]byte
}

func NewFakeClusterProvider() *FakeClusterProvider {
	return &FakeClusterProvider{Manifests: map[string][]byte{}}
}
func (p *FakeClusterProvider) Apply(_ context.Context, namespace string, manifest []byte) (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	p.mu.Lock()
	p.Manifests[namespace] = append([]byte(nil), manifest...)
	p.mu.Unlock()
	return "applied", nil
}
func (p *FakeClusterProvider) Delete(_ context.Context, namespace, _, _ string) error {
	if err := p.Validate(); err != nil {
		return err
	}
	p.mu.Lock()
	delete(p.Manifests, namespace)
	p.mu.Unlock()
	return nil
}
func (p *FakeClusterProvider) Logs(_ context.Context, namespace, _, _ string, _ int64) ([]byte, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.Manifests[namespace]; !ok {
		return nil, fmt.Errorf("workload not found")
	}
	return []byte("fake workload log\n"), nil
}

type FakeAgentTransport struct {
	Simulator
	mu       sync.Mutex
	Commands []string
}

func (a *FakeAgentTransport) Command(_ context.Context, agentID, command string, _ []byte) (string, error) {
	if err := a.Validate(); err != nil {
		return "", err
	}
	a.mu.Lock()
	a.Commands = append(a.Commands, agentID+":"+command)
	a.mu.Unlock()
	return "accepted", nil
}
