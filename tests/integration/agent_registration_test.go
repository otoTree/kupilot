//go:build integration

package integration

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/pki"
	"github.com/kubepilot/kubepilot/internal/platform"
)

func TestAgentRegistrationTokenPersistenceAndConcurrentConsumption(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool := openPool(t, ctx)
	defer pool.Close()
	store := &platform.Store{DB: pool, AgentCA: testAgentAuthority(t)}
	principal := identity.Principal{UserID: identity.DevUserID, TenantID: identity.DevTenantID}
	clusterID := uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO clusters(id,name,distribution,kubernetes_version,region,status) VALUES($1,$2,'external','v1.32.0','integration','ready')`, clusterID, "agent-registration-"+clusterID[:8]); err != nil {
		t.Fatal(err)
	}
	defer cleanupAgentRegistrationTest(t, pool, clusterID)

	issueCommand := testCommand("agent-token-issue")
	issued, err := store.IssueAgentRegistrationToken(ctx, principal, clusterID, "integration", 5*time.Minute, issueCommand)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(issued.Token, "kpr_") {
		t.Fatalf("plaintext token was not returned on initial issue: %+v", issued)
	}
	replayed, err := store.IssueAgentRegistrationToken(ctx, principal, clusterID, "integration", 5*time.Minute, issueCommand)
	if err != nil {
		t.Fatal(err)
	}
	if replayed.ID != issued.ID || replayed.Token != "" {
		t.Fatalf("idempotent replay must not persist or return plaintext: %+v", replayed)
	}
	var tokenHash, idempotencyBody string
	if err := pool.QueryRow(ctx, `SELECT token_hash FROM agent_registration_tokens WHERE id=$1`, issued.ID).Scan(&tokenHash); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT response_body::text FROM idempotency_records WHERE resource_id=$1`, issued.ID).Scan(&idempotencyBody); err != nil {
		t.Fatal(err)
	}
	if tokenHash == issued.Token || strings.Contains(idempotencyBody, issued.Token) {
		t.Fatal("plaintext registration token was persisted")
	}
	listed, err := store.ListAgentRegistrationTokens(ctx, principal, clusterID)
	if err != nil || len(listed) != 1 || listed[0].Token != "" {
		t.Fatalf("list leaked token or failed: %+v %v", listed, err)
	}

	agentKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "agent-integration"}}, agentKey)
	if err != nil {
		t.Fatal(err)
	}
	csrPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})
	publicKeyFingerprint, err := pki.PublicKeyFingerprint(&agentKey.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	exchange := platform.AgentRegistrationExchange{Token: issued.Token, ClusterID: clusterID, ExchangeID: uuid.NewString(), AgentID: "agent-integration", ProtocolVersion: "v1", PublicKeyFingerprint: publicKeyFingerprint, RemoteAddress: "127.0.0.1", UserAgent: "integration-test"}
	const replayWorkers = 8
	ids := make(chan string, replayWorkers)
	errorsFound := make(chan error, replayWorkers)
	var wg sync.WaitGroup
	for range replayWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			session, exchangeErr := store.ExchangeAgentRegistrationToken(ctx, exchange)
			if exchangeErr != nil {
				errorsFound <- exchangeErr
				return
			}
			ids <- session.ID
		}()
	}
	wg.Wait()
	close(ids)
	close(errorsFound)
	for exchangeErr := range errorsFound {
		t.Fatalf("identical concurrent exchange failed: %v", exchangeErr)
	}
	var sessionID string
	for id := range ids {
		if sessionID == "" {
			sessionID = id
		}
		if id != sessionID {
			t.Fatalf("identical exchange created multiple sessions: %s and %s", sessionID, id)
		}
	}
	if sessionID == "" {
		t.Fatal("no bootstrap session was created")
	}
	certificate, err := store.IssueAgentCertificate(ctx, sessionID, csrPEM)
	if err != nil {
		t.Fatal(err)
	}
	if certificate.CertificatePEM == "" || certificate.CACertificatePEM == "" || certificate.Status != "active" {
		t.Fatalf("certificate issue failed: %+v", certificate)
	}
	replayedCertificate, err := store.IssueAgentCertificate(ctx, sessionID, csrPEM)
	if err != nil || replayedCertificate.SerialHex != certificate.SerialHex {
		t.Fatalf("certificate issue was not idempotent: %+v %v", replayedCertificate, err)
	}
	otherKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	otherCSRDER, _ := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "attacker"}}, otherKey)
	if _, err = store.IssueAgentCertificate(ctx, sessionID, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: otherCSRDER})); !errors.Is(err, pki.ErrPublicKeyFingerprint) {
		t.Fatalf("mismatched CSR was accepted: %v", err)
	}
	certificates, err := store.ListAgentCertificates(ctx, principal, clusterID)
	if err != nil || len(certificates) != 1 || certificates[0].CertificatePEM != "" {
		t.Fatalf("certificate list leaked PEM or failed: %+v %v", certificates, err)
	}
	rotationKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	rotationCSRDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "ignored-by-ca"}}, rotationKey)
	if err != nil {
		t.Fatal(err)
	}
	rotationCSR := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: rotationCSRDER})
	rotationRequestID := uuid.NewString()
	rotated, err := store.RotateAgentCertificate(ctx, certificate.SerialHex, clusterID, "agent-integration", rotationRequestID, rotationCSR)
	if err != nil || rotated.SerialHex == certificate.SerialHex || rotated.Status != "active" {
		t.Fatalf("certificate rotation failed: %+v %v", rotated, err)
	}
	replayedRotation, err := store.RotateAgentCertificate(ctx, certificate.SerialHex, clusterID, "agent-integration", rotationRequestID, rotationCSR)
	if err != nil || replayedRotation.SerialHex != rotated.SerialHex {
		t.Fatalf("certificate rotation replay failed: %+v %v", replayedRotation, err)
	}
	if _, err = store.RotateAgentCertificate(ctx, certificate.SerialHex, clusterID, "agent-integration", uuid.NewString(), rotationCSR); !errors.Is(err, platform.ErrAgentCertificateRotation) {
		t.Fatalf("superseded certificate accepted a different rotation: %v", err)
	}
	if err = store.ValidateAgentCertificate(ctx, certificate.SerialHex, clusterID, "agent-integration"); !errors.Is(err, platform.ErrAgentCertificateIdentity) {
		t.Fatalf("superseded certificate remained active: %v", err)
	}
	if err = store.ValidateAgentCertificate(ctx, rotated.SerialHex, clusterID, "agent-integration"); err != nil {
		t.Fatalf("rotated certificate is not active: %v", err)
	}
	certificates, err = store.ListAgentCertificates(ctx, principal, clusterID)
	if err != nil || len(certificates) != 2 || certificates[0].CertificatePEM != "" || certificates[1].CertificatePEM != "" {
		t.Fatalf("rotated certificate metadata list failed or leaked PEM: %+v %v", certificates, err)
	}
	if err = store.RevokeAgentCertificate(ctx, principal, clusterID, rotated.SerialHex, "integration revoke", testCommand("agent-certificate-revoke")); err != nil {
		t.Fatal(err)
	}
	if err = store.ValidateAgentCertificate(ctx, rotated.SerialHex, clusterID, "agent-integration"); !errors.Is(err, platform.ErrAgentCertificateIdentity) {
		t.Fatalf("revoked certificate remained active: %v", err)
	}
	if _, err = pool.Exec(ctx, `UPDATE agent_bootstrap_sessions SET expires_at=now()-interval '1 second' WHERE id=$1`, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ExchangeAgentRegistrationToken(ctx, exchange); !errors.Is(err, platform.ErrAgentRegistrationToken) {
		t.Fatalf("expired bootstrap session was replayed: %v", err)
	}
	different := exchange
	different.ExchangeID = uuid.NewString()
	different.AgentID = "agent-attacker"
	if _, err = store.ExchangeAgentRegistrationToken(ctx, different); !errors.Is(err, platform.ErrAgentRegistrationToken) {
		t.Fatalf("used token accepted a different exchange: %v", err)
	}

	revoked, err := store.IssueAgentRegistrationToken(ctx, principal, clusterID, "revoked", 5*time.Minute, testCommand("agent-token-revoked"))
	if err != nil {
		t.Fatal(err)
	}
	if err = store.RevokeAgentRegistrationToken(ctx, principal, clusterID, revoked.ID, testCommand("agent-token-revoke")); err != nil {
		t.Fatal(err)
	}
	revokedExchange := exchange
	revokedExchange.Token = revoked.Token
	revokedExchange.ExchangeID = uuid.NewString()
	revokedExchange.AgentID = "agent-revoked"
	if _, err = store.ExchangeAgentRegistrationToken(ctx, revokedExchange); !errors.Is(err, platform.ErrAgentRegistrationToken) {
		t.Fatalf("revoked token was accepted: %v", err)
	}

	expired, err := store.IssueAgentRegistrationToken(ctx, principal, clusterID, "expired", time.Minute, testCommand("agent-token-expired"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE agent_registration_tokens SET expires_at=now()-interval '1 second' WHERE id=$1`, expired.ID); err != nil {
		t.Fatal(err)
	}
	expiredExchange := exchange
	expiredExchange.Token = expired.Token
	expiredExchange.ExchangeID = uuid.NewString()
	expiredExchange.AgentID = "agent-expired"
	if _, err = store.ExchangeAgentRegistrationToken(ctx, expiredExchange); !errors.Is(err, platform.ErrAgentRegistrationToken) {
		t.Fatalf("expired token was accepted: %v", err)
	}

	race, err := store.IssueAgentRegistrationToken(ctx, principal, clusterID, "race", 5*time.Minute, testCommand("agent-token-race"))
	if err != nil {
		t.Fatal(err)
	}
	const racers = 10
	results := make(chan error, racers)
	wg = sync.WaitGroup{}
	for index := 0; index < racers; index++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			candidate := exchange
			candidate.Token = race.Token
			candidate.ExchangeID = uuid.NewString()
			candidate.AgentID = "agent-race-" + uuid.NewString()[:8]
			_, raceErr := store.ExchangeAgentRegistrationToken(ctx, candidate)
			results <- raceErr
		}(index)
	}
	wg.Wait()
	close(results)
	successes, failures := 0, 0
	for raceErr := range results {
		if raceErr == nil {
			successes++
		} else if errors.Is(raceErr, platform.ErrAgentRegistrationToken) {
			failures++
		} else {
			t.Fatalf("unexpected race error: %v", raceErr)
		}
	}
	if successes != 1 || failures != racers-1 {
		t.Fatalf("expected one winner and %d rejections, got success=%d failure=%d", racers-1, successes, failures)
	}
	var successEvents, failureEvents int
	if err = pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE result='success'),count(*) FILTER(WHERE result='failure') FROM agent_registration_events WHERE cluster_id=$1`, clusterID).Scan(&successEvents, &failureEvents); err != nil {
		t.Fatal(err)
	}
	if successEvents < 2 || failureEvents < racers+2 {
		t.Fatalf("registration events missing: success=%d failure=%d", successEvents, failureEvents)
	}
}

func cleanupAgentRegistrationTest(t *testing.T, pool *pgxpool.Pool, clusterID string) {
	t.Helper()
	ctx := context.Background()
	queries := []string{
		`DELETE FROM agent_registration_events WHERE cluster_id=$1`,
		`DELETE FROM cluster_resource_summaries WHERE cluster_id=$1`,
		`DELETE FROM agent_resource_snapshots WHERE cluster_id=$1`,
		`DELETE FROM agent_command_receipts WHERE command_id IN (SELECT id FROM agent_commands WHERE cluster_id=$1)`,
		`DELETE FROM operation_events WHERE operation_id IN (SELECT operation_id FROM agent_commands WHERE cluster_id=$1)`,
		`DELETE FROM audit_events WHERE resource_id IN (SELECT id FROM agent_commands WHERE cluster_id=$1)`,
		`DELETE FROM outbox_events WHERE aggregate_id IN (SELECT id FROM agent_commands WHERE cluster_id=$1)`,
		`DELETE FROM idempotency_records WHERE resource_id IN (SELECT id FROM agent_commands WHERE cluster_id=$1)`,
		`WITH deleted AS (DELETE FROM agent_commands WHERE cluster_id=$1 RETURNING operation_id) DELETE FROM operations WHERE id IN (SELECT operation_id FROM deleted)`,
		`DELETE FROM agent_inbound_messages WHERE cluster_id=$1`,
		`DELETE FROM agent_registrations WHERE cluster_id=$1`,
		`DELETE FROM audit_events WHERE resource_id IN (SELECT id FROM agent_certificates WHERE cluster_id=$1)`,
		`DELETE FROM outbox_events WHERE aggregate_id IN (SELECT id FROM agent_certificates WHERE cluster_id=$1)`,
		`DELETE FROM idempotency_records WHERE resource_id IN (SELECT id FROM agent_certificates WHERE cluster_id=$1)`,
		`DELETE FROM agent_certificates WHERE cluster_id=$1`,
		`DELETE FROM agent_bootstrap_sessions WHERE cluster_id=$1`,
		`DELETE FROM audit_events WHERE resource_id IN (SELECT id FROM agent_registration_tokens WHERE cluster_id=$1)`,
		`DELETE FROM outbox_events WHERE aggregate_id IN (SELECT id FROM agent_registration_tokens WHERE cluster_id=$1)`,
		`DELETE FROM idempotency_records WHERE resource_id IN (SELECT id FROM agent_registration_tokens WHERE cluster_id=$1)`,
		`DELETE FROM agent_registration_tokens WHERE cluster_id=$1`,
		`DELETE FROM clusters WHERE id=$1`,
	}
	for _, query := range queries {
		if _, err := pool.Exec(ctx, query, clusterID); err != nil {
			t.Errorf("agent registration cleanup failed: %v", err)
		}
	}
}

func testAgentAuthority(t *testing.T) *pki.Authority {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{SerialNumber: big.NewInt(42), Subject: pkix.Name{CommonName: "integration-agent-ca"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	authority, err := pki.Load(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
	if err != nil {
		t.Fatal(err)
	}
	return authority
}
