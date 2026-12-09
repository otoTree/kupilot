package pki

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"testing"
	"time"
)

func TestAuthoritySignsOnlyRegisteredCSRKey(t *testing.T) {
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	now := time.Now()
	caTemplate := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test-agent-ca"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCertPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	caKeyDER, err := x509.MarshalPKCS8PrivateKey(caKey)
	if err != nil {
		t.Fatal(err)
	}
	authority, err := Load(caCertPEM, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: caKeyDER}))
	if err != nil {
		t.Fatal(err)
	}
	agentKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "agent"}}, agentKey)
	if err != nil {
		t.Fatal(err)
	}
	csrPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})
	fingerprint, err := PublicKeyFingerprint(&agentKey.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := authority.SignAgentCSR(csrPEM, fingerprint, "cluster-id", "agent-id", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if signed.SerialHex == "" || signed.PublicKeyFingerprint != fingerprint || len(signed.PEM) == 0 {
		t.Fatalf("unexpected certificate: %+v", signed)
	}
	if _, err = authority.SignAgentCSR(csrPEM, "sha256:wrong", "cluster-id", "agent-id", time.Hour); !errors.Is(err, ErrPublicKeyFingerprint) {
		t.Fatalf("expected key mismatch, got %v", err)
	}
}
