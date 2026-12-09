package providers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kubepilot/kubepilot/internal/secrets"
	"golang.org/x/crypto/ssh"
)

type SecretCredentialResolver struct {
	Resolver secrets.Resolver
}

func (r SecretCredentialResolver) Credential(ctx context.Context, typ, reference string) (Credential, error) {
	credential, err := r.Resolver.Credential(ctx, typ, reference)
	if err != nil {
		return Credential{}, err
	}
	return Credential{Type: credential.Type, Bytes: append([]byte(nil), credential.Bytes...)}, nil
}

type HostKeyStore interface {
	Get(context.Context, string) (string, error)
	Pin(context.Context, string, string) error
}

type MemoryHostKeyStore struct {
	mu           sync.Mutex
	fingerprints map[string]string
}

func NewMemoryHostKeyStore() *MemoryHostKeyStore {
	return &MemoryHostKeyStore{fingerprints: map[string]string{}}
}

func (s *MemoryHostKeyStore) Get(_ context.Context, address string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fingerprints[address], nil
}

func (s *MemoryHostKeyStore) Pin(_ context.Context, address, fingerprint string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if current := s.fingerprints[address]; current != "" && current != fingerprint {
		return fmt.Errorf("SSH host key fingerprint changed")
	}
	s.fingerprints[address] = fingerprint
	return nil
}

type RealSSHRunner struct {
	Resolver       CredentialResolver
	HostKeys       HostKeyStore
	Timeout        time.Duration
	MaxOutputBytes int
}

type sshClients struct {
	target  *ssh.Client
	bastion *ssh.Client
}

func (c *sshClients) Close() {
	if c.target != nil {
		_ = c.target.Close()
	}
	if c.bastion != nil {
		_ = c.bastion.Close()
	}
}

func (r *RealSSHRunner) Test(ctx context.Context, target HostTarget) ([]HostCheck, error) {
	clients, targetFingerprint, bastionFingerprint, err := r.connect(ctx, target)
	if err != nil {
		return []HostCheck{{Name: "connectivity", Status: "failed", Message: sanitizeSSHError(err)}}, nil
	}
	clients.Close()
	checks := []HostCheck{{Name: "connectivity", Status: "passed", Message: "SSH connection accepted"}, {Name: "host_key", Status: "passed", Message: targetFingerprint}}
	if target.Bastion != nil {
		checks = append(checks, HostCheck{Name: "proxy_jump", Status: "passed", Message: "ProxyJump connection accepted"}, HostCheck{Name: "bastion_host_key", Status: "passed", Message: bastionFingerprint})
	}
	return checks, nil
}

func (r *RealSSHRunner) Run(ctx context.Context, target HostTarget, command string, env map[string]string) (string, error) {
	return r.run(ctx, target, command, env, nil)
}

func (r *RealSSHRunner) RunInput(ctx context.Context, target HostTarget, command string, env map[string]string, input []byte) (string, error) {
	if len(input) == 0 || len(input) > 64*1024 {
		return "", fmt.Errorf("SSH input is required and must not exceed 64 KiB")
	}
	payload := append([]byte(nil), input...)
	defer clear(payload)
	return r.run(ctx, target, command, env, payload)
}

func (r *RealSSHRunner) run(ctx context.Context, target HostTarget, command string, env map[string]string, input []byte) (string, error) {
	if strings.TrimSpace(command) == "" {
		return "", fmt.Errorf("SSH command is required")
	}
	clients, _, _, err := r.connect(ctx, target)
	if err != nil {
		return "", fmt.Errorf("SSH connection failed: %s", sanitizeSSHError(err))
	}
	defer clients.Close()
	session, err := clients.target.NewSession()
	if err != nil {
		return "", fmt.Errorf("create SSH session: %s", sanitizeSSHError(err))
	}
	defer session.Close()
	remoteCommand, err := commandWithEnvironment(command, env)
	if err != nil {
		return "", err
	}
	limit := r.MaxOutputBytes
	if limit <= 0 {
		limit = 1024 * 1024
	}
	output := &boundedBuffer{remaining: limit}
	session.Stdout = output
	session.Stderr = output
	if input != nil {
		session.Stdin = bytes.NewReader(input)
	}
	if err := session.Start(remoteCommand); err != nil {
		return "", fmt.Errorf("start SSH command: %s", sanitizeSSHError(err))
	}
	done := make(chan error, 1)
	go func() { done <- session.Wait() }()
	select {
	case <-ctx.Done():
		clients.Close()
		return "", ctx.Err()
	case err := <-done:
		if errors.Is(output.err, errSSHOutputLimit) {
			return output.String(), errSSHOutputLimit
		}
		if err != nil {
			return output.String(), fmt.Errorf("SSH command failed: %s", sanitizeSSHError(err))
		}
		return output.String(), nil
	}
}

func commandWithEnvironment(command string, environment map[string]string) (string, error) {
	if len(environment) == 0 {
		return command, nil
	}
	keys := make([]string, 0, len(environment))
	for key, value := range environment {
		if !validEnvironmentName(key) || strings.ContainsRune(value, '\x00') {
			return "", fmt.Errorf("invalid SSH environment")
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var wrapped strings.Builder
	wrapped.WriteString("env")
	for _, key := range keys {
		wrapped.WriteByte(' ')
		wrapped.WriteString(shellQuote(key + "=" + environment[key]))
	}
	wrapped.WriteString(" /bin/sh -c ")
	wrapped.WriteString(shellQuote(command))
	return wrapped.String(), nil
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

func (r *RealSSHRunner) connect(ctx context.Context, target HostTarget) (*sshClients, string, string, error) {
	if r.Resolver == nil || strings.TrimSpace(target.Address) == "" || strings.TrimSpace(target.Username) == "" || target.Port < 1 || target.Port > 65535 {
		return nil, "", "", fmt.Errorf("invalid SSH target")
	}
	targetConfig, targetFingerprint, err := r.clientConfig(ctx, target.Username, target.CredentialType, target.CredentialRef, target.HostKeyFingerprint, addressKey(target.Address, target.Port))
	if err != nil {
		return nil, "", "", err
	}
	if target.Bastion == nil {
		client, err := r.dialDirect(ctx, addressKey(target.Address, target.Port), targetConfig)
		if err != nil {
			return nil, "", "", err
		}
		if err := r.pinObserved(ctx, addressKey(target.Address, target.Port), target.HostKeyFingerprint, *targetFingerprint); err != nil {
			client.Close()
			return nil, "", "", err
		}
		return &sshClients{target: client}, *targetFingerprint, "", nil
	}
	bastion := target.Bastion
	if bastion.Port < 1 || bastion.Port > 65535 || strings.TrimSpace(bastion.Address) == "" || strings.TrimSpace(bastion.Username) == "" {
		return nil, "", "", fmt.Errorf("invalid SSH bastion")
	}
	bastionConfig, bastionFingerprint, err := r.clientConfig(ctx, bastion.Username, bastion.CredentialType, bastion.CredentialRef, bastion.HostKeyFingerprint, addressKey(bastion.Address, bastion.Port))
	if err != nil {
		return nil, "", "", err
	}
	bastionClient, err := r.dialDirect(ctx, addressKey(bastion.Address, bastion.Port), bastionConfig)
	if err != nil {
		return nil, "", "", err
	}
	if err := r.pinObserved(ctx, addressKey(bastion.Address, bastion.Port), bastion.HostKeyFingerprint, *bastionFingerprint); err != nil {
		bastionClient.Close()
		return nil, "", "", err
	}
	forwarded, err := bastionClient.Dial("tcp", addressKey(target.Address, target.Port))
	if err != nil {
		bastionClient.Close()
		return nil, "", "", fmt.Errorf("ProxyJump forwarding failed: %w", err)
	}
	connection, channels, requests, err := ssh.NewClientConn(forwarded, addressKey(target.Address, target.Port), targetConfig)
	if err != nil {
		forwarded.Close()
		bastionClient.Close()
		return nil, "", "", err
	}
	targetClient := ssh.NewClient(connection, channels, requests)
	if err := r.pinObserved(ctx, addressKey(target.Address, target.Port), target.HostKeyFingerprint, *targetFingerprint); err != nil {
		targetClient.Close()
		bastionClient.Close()
		return nil, "", "", err
	}
	return &sshClients{target: targetClient, bastion: bastionClient}, *targetFingerprint, *bastionFingerprint, nil
}

func (r *RealSSHRunner) clientConfig(ctx context.Context, username, credentialType, credentialRef, explicitFingerprint, address string) (*ssh.ClientConfig, *string, error) {
	credential, err := r.Resolver.Credential(ctx, credentialType, credentialRef)
	if err != nil {
		return nil, nil, fmt.Errorf("resolve SSH credential: %w", err)
	}
	defer clear(credential.Bytes)
	var auth ssh.AuthMethod
	switch credential.Type {
	case "password":
		auth = ssh.Password(string(credential.Bytes))
	case "private_key", "platform_key":
		signer, err := ssh.ParsePrivateKey(credential.Bytes)
		if err != nil {
			return nil, nil, fmt.Errorf("parse SSH private key")
		}
		auth = ssh.PublicKeys(signer)
	default:
		return nil, nil, fmt.Errorf("unsupported SSH credential type")
	}
	pinned := strings.TrimSpace(explicitFingerprint)
	if pinned == "" && r.HostKeys != nil {
		pinned, err = r.HostKeys.Get(ctx, address)
		if err != nil {
			return nil, nil, fmt.Errorf("load SSH host key fingerprint")
		}
	}
	observed := ""
	callback := func(_ string, _ net.Addr, key ssh.PublicKey) error {
		observed = ssh.FingerprintSHA256(key)
		if pinned != "" && pinned != observed {
			return fmt.Errorf("SSH host key fingerprint changed")
		}
		return nil
	}
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &ssh.ClientConfig{User: username, Auth: []ssh.AuthMethod{auth}, HostKeyCallback: callback, Timeout: timeout}, &observed, nil
}

func (r *RealSSHRunner) dialDirect(ctx context.Context, address string, config *ssh.ClientConfig) (*ssh.Client, error) {
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	dialer := net.Dialer{Timeout: timeout}
	connection, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	if contextDeadline, ok := ctx.Deadline(); ok && contextDeadline.Before(deadline) {
		deadline = contextDeadline
	}
	_ = connection.SetDeadline(deadline)
	clientConnection, channels, requests, err := ssh.NewClientConn(connection, address, config)
	_ = connection.SetDeadline(time.Time{})
	if err != nil {
		connection.Close()
		return nil, err
	}
	return ssh.NewClient(clientConnection, channels, requests), nil
}

func (r *RealSSHRunner) pinObserved(ctx context.Context, address, explicit, observed string) error {
	if observed == "" {
		return fmt.Errorf("SSH host key fingerprint was not observed")
	}
	if strings.TrimSpace(explicit) == "" && r.HostKeys != nil {
		return r.HostKeys.Pin(ctx, address, observed)
	}
	return nil
}

func addressKey(address string, port int) string {
	return net.JoinHostPort(strings.TrimSpace(address), strconv.Itoa(port))
}

func validEnvironmentName(value string) bool {
	if value == "" {
		return false
	}
	for index, r := range value {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r == '_' || (index > 0 && r >= '0' && r <= '9') {
			continue
		}
		return false
	}
	return true
}

func sanitizeSSHError(err error) string {
	if err == nil {
		return ""
	}
	text := err.Error()
	for _, marker := range []string{"PRIVATE KEY", "password=", "token="} {
		if strings.Contains(strings.ToLower(text), strings.ToLower(marker)) {
			return "SSH operation failed"
		}
	}
	if len(text) > 300 {
		text = text[:300]
	}
	return text
}

var errSSHOutputLimit = errors.New("SSH output exceeded the configured limit")

type boundedBuffer struct {
	buffer    bytes.Buffer
	remaining int
	err       error
}

func (b *boundedBuffer) Write(value []byte) (int, error) {
	if b.remaining <= 0 {
		b.err = errSSHOutputLimit
		return len(value), nil
	}
	write := len(value)
	if write > b.remaining {
		write = b.remaining
		b.err = errSSHOutputLimit
	}
	_, _ = b.buffer.Write(value[:write])
	b.remaining -= write
	return len(value), nil
}

func (b *boundedBuffer) String() string { return b.buffer.String() }
