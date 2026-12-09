package agentidentity

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	agentv1 "github.com/kubepilot/kubepilot/gen/go/kupilot/agent/v1"
	"github.com/kubepilot/kubepilot/internal/pki"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type rotationClient struct {
	authority  *pki.Authority
	clusterID  string
	agentID    string
	failOnce   bool
	requestIDs []string
	csrPEM     []byte
	response   *agentv1.RotateCertificateResponse
}

func (c *rotationClient) Connect(context.Context, ...grpc.CallOption) (grpc.BidiStreamingClient[agentv1.ConnectRequest, agentv1.ConnectResponse], error) {
	return nil, errors.New("not implemented")
}

func (c *rotationClient) RotateCertificate(_ context.Context, request *agentv1.RotateCertificateRequest, _ ...grpc.CallOption) (*agentv1.RotateCertificateResponse, error) {
	c.requestIDs = append(c.requestIDs, request.GetRequestId())
	if c.response == nil {
		fingerprint, err := pki.CSRPublicKeyFingerprint(request.GetCsrPem())
		if err != nil {
			return nil, err
		}
		signed, err := c.authority.SignAgentCSR(request.GetCsrPem(), fingerprint, c.clusterID, c.agentID, 24*time.Hour)
		if err != nil {
			return nil, err
		}
		c.csrPEM = append([]byte(nil), request.GetCsrPem()...)
		c.response = &agentv1.RotateCertificateResponse{CertificatePem: signed.PEM, ClientCaCertificatePem: c.authority.CertificatePEM, SerialHex: signed.SerialHex, FingerprintSha256: signed.FingerprintSHA256, PublicKeyFingerprint: signed.PublicKeyFingerprint, NotBefore: timestamppb.New(signed.NotBefore), NotAfter: timestamppb.New(signed.NotAfter)}
	}
	if request.GetRequestId() != c.requestIDs[0] || string(request.GetCsrPem()) != string(c.csrPEM) {
		return nil, status.Error(codes.FailedPrecondition, "rotation replay changed")
	}
	if c.failOnce {
		c.failOnce = false
		return nil, status.Error(codes.Unavailable, "response lost")
	}
	return c.response, nil
}

func TestRotateIfNeededPersistsReplayAndSwitchesIdentityGeneration(t *testing.T) {
	authority := testAuthority(t)
	clusterID := uuid.NewString()
	agentID := "agent-rotation-test"
	initialKey, initialCSR := testCSR(t)
	initialFingerprint, _ := pki.PublicKeyFingerprint(&initialKey.PublicKey)
	initialCertificate, err := authority.SignAgentCSR(initialCSR, initialFingerprint, clusterID, agentID, 2*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	base := Paths{Certificate: filepath.Join(directory, "agent.crt"), Key: filepath.Join(directory, "agent.key"), CA: filepath.Join(directory, "ca.crt")}
	serverCAPEM := []byte("separate-hub-server-ca")
	writeTestIdentity(t, base, serverCAPEM, initialCertificate.PEM, initialKey)
	client := &rotationClient{authority: authority, clusterID: clusterID, agentID: agentID, failOnce: true}

	if _, rotated, err := RotateIfNeeded(context.Background(), client, base, time.Hour); status.Code(err) != codes.Unavailable || rotated {
		t.Fatalf("expected simulated lost response with pending state, rotated=%v err=%v", rotated, err)
	}
	if _, err := os.Stat(pendingPath(base)); err != nil {
		t.Fatalf("pending rotation was not persisted: %v", err)
	}
	next, rotated, err := RotateIfNeeded(context.Background(), client, base, time.Hour)
	if err != nil || !rotated {
		t.Fatalf("rotation replay failed: rotated=%v err=%v", rotated, err)
	}
	if len(client.requestIDs) != 2 || client.requestIDs[0] != client.requestIDs[1] {
		t.Fatalf("rotation replay did not reuse request ID: %v", client.requestIDs)
	}
	if _, err = tls.LoadX509KeyPair(next.Certificate, next.Key); err != nil {
		t.Fatalf("persisted rotated identity is invalid: %v", err)
	}
	if persistedServerCA, readErr := os.ReadFile(next.CA); readErr != nil || string(persistedServerCA) != string(serverCAPEM) {
		t.Fatalf("Hub server CA was replaced by the Agent client CA: %q %v", persistedServerCA, readErr)
	}
	resolved, err := Resolve(base)
	if err != nil || resolved != next {
		t.Fatalf("identity manifest did not atomically switch generations: %+v %+v %v", resolved, next, err)
	}
	if _, err = os.Stat(pendingPath(base)); !os.IsNotExist(err) {
		t.Fatalf("pending rotation was not cleared: %v", err)
	}
	resolvedAgain, rotated, err := RotateIfNeeded(context.Background(), client, base, time.Hour)
	if err != nil || rotated || resolvedAgain != next || len(client.requestIDs) != 2 {
		t.Fatalf("fresh certificate rotated again: paths=%+v rotated=%v calls=%d err=%v", resolvedAgain, rotated, len(client.requestIDs), err)
	}
}

func testAuthority(t *testing.T) *pki.Authority {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Agent CA"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(48 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalPKCS8PrivateKey(key)
	authority, err := pki.Load(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
	if err != nil {
		t.Fatal(err)
	}
	return authority
}

func testCSR(t *testing.T) (*ecdsa.PrivateKey, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "agent"}}, key)
	if err != nil {
		t.Fatal(err)
	}
	return key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
}

func writeTestIdentity(t *testing.T, paths Paths, caPEM, certificatePEM []byte, key *ecdsa.PrivateKey) {
	t.Helper()
	keyDER, _ := x509.MarshalPKCS8PrivateKey(key)
	if err := os.WriteFile(paths.Certificate, certificatePEM, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.Key, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.CA, caPEM, 0o644); err != nil {
		t.Fatal(err)
	}
}
