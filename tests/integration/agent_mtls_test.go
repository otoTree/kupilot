//go:build integration

package integration

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"log/slog"
	"math/big"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	agentv1 "github.com/kubepilot/kubepilot/gen/go/kupilot/agent/v1"
	"github.com/kubepilot/kubepilot/internal/agenthub"
	"github.com/kubepilot/kubepilot/internal/pki"
	"github.com/kubepilot/kubepilot/internal/platform"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestAgentHubMTLSRotationAndRevocation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool := openPool(t, ctx)
	defer pool.Close()
	authority := testAgentAuthority(t)
	store := &platform.Store{DB: pool, AgentCA: authority}
	clusterID := uuid.NewString()
	agentID := "agent-mtls"
	if _, err := pool.Exec(ctx, `INSERT INTO clusters(id,name,distribution,kubernetes_version,region,status) VALUES($1,$2,'external','v1.32.0','integration','ready')`, clusterID, "agent-mtls-"+clusterID[:8]); err != nil {
		t.Fatal(err)
	}
	defer cleanupAgentRegistrationTest(t, pool, clusterID)

	initialKey, initialCertificate := issueAgentIdentity(t, authority, clusterID, agentID)
	certificateID := uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO agent_certificates(id,cluster_id,agent_id,serial_hex,fingerprint_sha256,certificate_pem,public_key_fingerprint,status,not_before,not_after) VALUES($1,$2,$3,$4,$5,$6,$7,'active',$8,$9)`, certificateID, clusterID, agentID, initialCertificate.SerialHex, initialCertificate.FingerprintSHA256, string(initialCertificate.PEM), initialCertificate.PublicKeyFingerprint, initialCertificate.NotBefore, initialCertificate.NotAfter); err != nil {
		t.Fatal(err)
	}

	serverCertificate := issueServerCertificate(t, authority)
	clientCAPool := x509.NewCertPool()
	if !clientCAPool.AppendCertsFromPEM(authority.CertificatePEM) {
		t.Fatal("append Agent CA")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	grpcServer := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{serverCertificate}, ClientCAs: clientCAPool, ClientAuth: tls.RequireAndVerifyClientCert})))
	agentv1.RegisterAgentHubServiceServer(grpcServer, agenthub.New(slog.Default(), store))
	go func() { _ = grpcServer.Serve(listener) }()
	defer grpcServer.Stop()
	defer listener.Close()

	oldConnection := dialAgentHub(t, listener.Addr().String(), authority.CertificatePEM, initialCertificate.PEM, initialKey)
	defer oldConnection.Close()
	oldClient := agentv1.NewAgentHubServiceClient(oldConnection)
	rotationKey, rotationCSR := newCSR(t, "agent-mtls-rotated")
	requestID := uuid.NewString()
	rotation, err := oldClient.RotateCertificate(ctx, &agentv1.RotateCertificateRequest{RequestId: requestID, CsrPem: rotationCSR})
	if err != nil {
		t.Fatal(err)
	}
	if rotation.GetSerialHex() == "" || rotation.GetSerialHex() == initialCertificate.SerialHex || len(rotation.GetCertificatePem()) == 0 {
		t.Fatalf("invalid rotation response: %+v", rotation)
	}
	replay, err := oldClient.RotateCertificate(ctx, &agentv1.RotateCertificateRequest{RequestId: requestID, CsrPem: rotationCSR})
	if err != nil || replay.GetSerialHex() != rotation.GetSerialHex() {
		t.Fatalf("lost-response replay did not return the same certificate: %+v %v", replay, err)
	}
	assertAgentConnectCode(t, ctx, oldClient, clusterID, agentID, codes.Unauthenticated)

	newConnection := dialAgentHub(t, listener.Addr().String(), authority.CertificatePEM, rotation.GetCertificatePem(), rotationKey)
	defer newConnection.Close()
	newClient := agentv1.NewAgentHubServiceClient(newConnection)
	assertAgentConnectCode(t, ctx, newClient, clusterID, agentID, codes.OK)
	assertAgentConnectCode(t, ctx, newClient, uuid.NewString(), agentID, codes.PermissionDenied)

	if _, err = pool.Exec(ctx, `UPDATE agent_certificates SET status='revoked',revoked_at=now(),revocation_reason='integration' WHERE serial_hex=$1`, rotation.GetSerialHex()); err != nil {
		t.Fatal(err)
	}
	assertAgentConnectCode(t, ctx, newClient, clusterID, agentID, codes.Unauthenticated)
	var rotationEvents, outboxEvents int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM agent_registration_events WHERE cluster_id=$1 AND event_type='certificate.rotate' AND result='success'`, clusterID).Scan(&rotationEvents); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM outbox_events WHERE aggregate_id=(SELECT id FROM agent_certificates WHERE serial_hex=$1) AND event_type='agent_certificate.rotated.v1'`, rotation.GetSerialHex()).Scan(&outboxEvents); err != nil {
		t.Fatal(err)
	}
	if rotationEvents != 1 || outboxEvents != 1 {
		t.Fatalf("rotation evidence was not persisted: registration_events=%d outbox=%d", rotationEvents, outboxEvents)
	}
}

func issueAgentIdentity(t *testing.T, authority *pki.Authority, clusterID, agentID string) (*ecdsa.PrivateKey, pki.SignedCertificate) {
	t.Helper()
	key, csr := newCSR(t, agentID)
	fingerprint, err := pki.PublicKeyFingerprint(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := authority.SignAgentCSR(csr, fingerprint, clusterID, agentID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return key, certificate
}

func newCSR(t *testing.T, commonName string) (*ecdsa.PrivateKey, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: commonName}}, key)
	if err != nil {
		t.Fatal(err)
	}
	return key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
}

func issueServerCertificate(t *testing.T, authority *pki.Authority) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	template := &x509.Certificate{SerialNumber: big.NewInt(9001), Subject: pkix.Name{CommonName: "localhost"}, DNSNames: []string{"localhost"}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, authority.Certificate, &key.PublicKey, authority.Signer)
	if err != nil {
		t.Fatal(err)
	}
	return tlsKeyPair(t, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), key)
}

func dialAgentHub(t *testing.T, address string, caPEM, certificatePEM []byte, key *ecdsa.PrivateKey) *grpc.ClientConn {
	t.Helper()
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		t.Fatal("append Hub CA")
	}
	certificate := tlsKeyPair(t, certificatePEM, key)
	connection, err := grpc.NewClient(address, grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, Certificates: []tls.Certificate{certificate}, ServerName: "localhost"})))
	if err != nil {
		t.Fatal(err)
	}
	return connection
}

func tlsKeyPair(t *testing.T, certificatePEM []byte, key *ecdsa.PrivateKey) tls.Certificate {
	t.Helper()
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	pair, err := tls.X509KeyPair(certificatePEM, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
	if err != nil {
		t.Fatal(err)
	}
	return pair
}

func assertAgentConnectCode(t *testing.T, ctx context.Context, client agentv1.AgentHubServiceClient, clusterID, agentID string, expected codes.Code) {
	t.Helper()
	stream, err := client.Connect(ctx)
	if err == nil {
		err = stream.Send(&agentv1.ConnectRequest{MessageId: uuid.NewString(), ClusterId: clusterID, AgentId: agentID, Sequence: 1, SentAt: timestamppb.Now(), Payload: &agentv1.ConnectRequest_Hello{Hello: &agentv1.Hello{ProtocolVersion: "v1", AgentVersion: "integration"}}})
	}
	if err == nil {
		_, err = stream.Recv()
	}
	if expected == codes.OK {
		if err != nil {
			t.Fatalf("active Agent connection failed: %v", err)
		}
		return
	}
	if status.Code(err) != expected {
		t.Fatalf("expected gRPC %s, got %s: %v", expected, status.Code(err), err)
	}
}
