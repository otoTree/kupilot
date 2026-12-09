package providers

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

type testCredentialResolver map[string]Credential

func (r testCredentialResolver) Credential(_ context.Context, typ, reference string) (Credential, error) {
	credential, ok := r[reference]
	if !ok || credential.Type != typ {
		return Credential{}, fmt.Errorf("credential not found")
	}
	credential.Bytes = append([]byte(nil), credential.Bytes...)
	return credential, nil
}

type sshTestServer struct {
	listener net.Listener
	signer   ssh.Signer
	config   *ssh.ServerConfig
	forward  bool
	wg       sync.WaitGroup
}

func startSSHTestServer(t *testing.T, password string, publicKey ssh.PublicKey, forward bool) *sshTestServer {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{
		PasswordCallback: func(metadata ssh.ConnMetadata, value []byte) (*ssh.Permissions, error) {
			if metadata.User() == "tester" && string(value) == password {
				return nil, nil
			}
			return nil, fmt.Errorf("authentication rejected")
		},
		PublicKeyCallback: func(metadata ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if metadata.User() == "tester" && publicKey != nil && string(key.Marshal()) == string(publicKey.Marshal()) {
				return nil, nil
			}
			return nil, fmt.Errorf("authentication rejected")
		},
	}
	config.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &sshTestServer{listener: listener, signer: signer, config: config, forward: forward}
	server.wg.Add(1)
	go server.serve()
	t.Cleanup(func() {
		_ = listener.Close()
	})
	return server
}

func (s *sshTestServer) serve() {
	defer s.wg.Done()
	for {
		connection, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer connection.Close()
			_, channels, requests, err := ssh.NewServerConn(connection, s.config)
			if err != nil {
				return
			}
			go ssh.DiscardRequests(requests)
			for channel := range channels {
				switch channel.ChannelType() {
				case "session":
					s.handleSession(channel)
				case "direct-tcpip":
					s.handleForward(channel)
				default:
					_ = channel.Reject(ssh.UnknownChannelType, "unsupported")
				}
			}
		}()
	}
}

func (s *sshTestServer) handleSession(channel ssh.NewChannel) {
	accepted, requests, err := channel.Accept()
	if err != nil {
		return
	}
	go func() {
		defer accepted.Close()
		for request := range requests {
			switch request.Type {
			case "env":
				_ = request.Reply(true, nil)
			case "exec":
				var payload struct{ Command string }
				_ = ssh.Unmarshal(request.Payload, &payload)
				_ = request.Reply(true, nil)
				_, _ = accepted.Write([]byte("executed:" + payload.Command + "\n"))
				_, _ = accepted.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
				return
			default:
				_ = request.Reply(false, nil)
			}
		}
	}()
}

func (s *sshTestServer) handleForward(channel ssh.NewChannel) {
	if !s.forward {
		_ = channel.Reject(ssh.Prohibited, "forwarding disabled")
		return
	}
	var payload struct {
		Host       string
		Port       uint32
		OriginHost string
		OriginPort uint32
	}
	if err := ssh.Unmarshal(channel.ExtraData(), &payload); err != nil {
		_ = channel.Reject(ssh.ConnectionFailed, "invalid forwarding request")
		return
	}
	upstream, err := net.Dial("tcp", net.JoinHostPort(payload.Host, strconv.Itoa(int(payload.Port))))
	if err != nil {
		_ = channel.Reject(ssh.ConnectionFailed, "upstream unavailable")
		return
	}
	accepted, requests, err := channel.Accept()
	if err != nil {
		upstream.Close()
		return
	}
	go ssh.DiscardRequests(requests)
	go func() {
		defer accepted.Close()
		defer upstream.Close()
		go func() { _, _ = io.Copy(upstream, accepted) }()
		_, _ = io.Copy(accepted, upstream)
	}()
}

func (s *sshTestServer) target(credentialType, credentialRef string) HostTarget {
	host, portText, _ := net.SplitHostPort(s.listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	return HostTarget{Address: host, Port: port, Username: "tester", CredentialType: credentialType, CredentialRef: credentialRef}
}

func newClientPrivateKey(t *testing.T) ([]byte, ssh.PublicKey) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	_ = public
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), signer.PublicKey()
}

func TestRealSSHRunnerPasswordPrivateKeyHostPinningAndProxyJump(t *testing.T) {
	privateKey, publicKey := newClientPrivateKey(t)
	targetServer := startSSHTestServer(t, "node-password", publicKey, false)
	bastionServer := startSSHTestServer(t, "jump-password", nil, true)
	resolver := testCredentialResolver{
		"k8s://platform/node#password":    {Type: "password", Bytes: []byte("node-password")},
		"k8s://platform/node#private":     {Type: "private_key", Bytes: privateKey},
		"k8s://platform/node#platform":    {Type: "platform_key", Bytes: privateKey},
		"k8s://platform/bastion#password": {Type: "password", Bytes: []byte("jump-password")},
	}
	hostKeys := NewMemoryHostKeyStore()
	runner := &RealSSHRunner{Resolver: resolver, HostKeys: hostKeys, Timeout: 3 * time.Second, MaxOutputBytes: 4096}

	passwordTarget := targetServer.target("password", "k8s://platform/node#password")
	checks, err := runner.Test(context.Background(), passwordTarget)
	if err != nil || len(checks) < 2 || checks[0].Status != "passed" {
		t.Fatalf("password SSH preflight failed: %+v %v", checks, err)
	}
	output, err := runner.Run(context.Background(), passwordTarget, "hostname", map[string]string{"KUPILOT_TEST": "1"})
	if err != nil || !strings.Contains(output, "KUPILOT_TEST=1") || !strings.Contains(output, "hostname") {
		t.Fatalf("password SSH command failed: %q %v", output, err)
	}
	inputSecret := []byte("kpr_" + strings.Repeat("s", 43))
	output, err = runner.RunInput(context.Background(), passwordTarget, "install-agent-token", nil, inputSecret)
	if err != nil || !strings.Contains(output, "executed:install-agent-token") || strings.Contains(output, string(inputSecret)) {
		t.Fatalf("SSH stdin command failed or exposed input: %q %v", output, err)
	}
	if _, err := runner.RunInput(context.Background(), passwordTarget, "install-agent-token", nil, nil); err == nil {
		t.Fatal("empty SSH input was accepted")
	}
	pinned, _ := hostKeys.Get(context.Background(), addressKey(passwordTarget.Address, passwordTarget.Port))
	if pinned != ssh.FingerprintSHA256(targetServer.signer.PublicKey()) {
		t.Fatalf("first-seen host key was not pinned: %s", pinned)
	}

	privateTarget := targetServer.target("private_key", "k8s://platform/node#private")
	if _, err := runner.Run(context.Background(), privateTarget, "id", nil); err != nil {
		t.Fatalf("private-key SSH command failed: %v", err)
	}
	platformTarget := targetServer.target("platform_key", "k8s://platform/node#platform")
	if _, err := runner.Run(context.Background(), platformTarget, "id", nil); err != nil {
		t.Fatalf("platform-key SSH command failed: %v", err)
	}

	proxyTarget := targetServer.target("private_key", "k8s://platform/node#private")
	bastion := bastionServer.target("password", "k8s://platform/bastion#password")
	proxyTarget.Bastion = &BastionTarget{Address: bastion.Address, Port: bastion.Port, Username: bastion.Username, CredentialType: bastion.CredentialType, CredentialRef: bastion.CredentialRef}
	if _, err := runner.Run(context.Background(), proxyTarget, "through-bastion", nil); err != nil {
		t.Fatalf("ProxyJump SSH command failed: %v", err)
	}

	wrongFingerprint := passwordTarget
	wrongFingerprint.HostKeyFingerprint = "SHA256:wrong"
	checks, err = runner.Test(context.Background(), wrongFingerprint)
	if err != nil || len(checks) != 1 || checks[0].Status != "failed" || !strings.Contains(checks[0].Message, "fingerprint changed") {
		t.Fatalf("changed host key was not blocked: %+v %v", checks, err)
	}
}

func TestCommandWithEnvironmentIsDeterministicAndShellQuoted(t *testing.T) {
	command, err := commandWithEnvironment("printf '%s' ready", map[string]string{
		"KUPILOT_Z": "last",
		"KUPILOT_A": "/srv/artifact's/file",
	})
	if err != nil {
		t.Fatal(err)
	}
	expected := "env 'KUPILOT_A=/srv/artifact'\"'\"'s/file' 'KUPILOT_Z=last' /bin/sh -c 'printf '\"'\"'%s'\"'\"' ready'"
	if command != expected {
		t.Fatalf("unexpected wrapped command: %q", command)
	}
	if _, err := commandWithEnvironment("true", map[string]string{"BAD-NAME": "value"}); err == nil {
		t.Fatal("invalid environment name was accepted")
	}
	if _, err := commandWithEnvironment("true", map[string]string{"KUPILOT_A": "bad\x00value"}); err == nil {
		t.Fatal("NUL environment value was accepted")
	}
}
