package pki

import (
	"crypto"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"time"
)

var ErrPublicKeyFingerprint = errors.New("CSR public key fingerprint does not match registration")

type Authority struct {
	Certificate    *x509.Certificate
	Signer         crypto.Signer
	CertificatePEM []byte
}
type SignedCertificate struct {
	PEM                                                []byte
	SerialHex, FingerprintSHA256, PublicKeyFingerprint string
	NotBefore, NotAfter                                time.Time
}

func Load(certificatePEM, keyPEM []byte) (*Authority, error) {
	certBlock, _ := pem.Decode(certificatePEM)
	if certBlock == nil || certBlock.Type != "CERTIFICATE" {
		return nil, fmt.Errorf("decode CA certificate")
	}
	certificate, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		return nil, err
	}
	if !certificate.IsCA {
		return nil, fmt.Errorf("certificate is not a CA")
	}
	keyBlock, _ := pem.Decode(keyPEM)
	if keyBlock == nil {
		return nil, fmt.Errorf("decode CA private key")
	}
	var key any
	if key, err = x509.ParsePKCS8PrivateKey(keyBlock.Bytes); err != nil {
		if key, err = x509.ParseECPrivateKey(keyBlock.Bytes); err != nil {
			if key, err = x509.ParsePKCS1PrivateKey(keyBlock.Bytes); err != nil {
				return nil, fmt.Errorf("parse CA private key: %w", err)
			}
		}
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil, fmt.Errorf("CA key does not implement crypto.Signer")
	}
	return &Authority{Certificate: certificate, Signer: signer, CertificatePEM: append([]byte(nil), certificatePEM...)}, nil
}

func PublicKeyFingerprint(publicKey any) (string, error) {
	encoded, err := x509.MarshalPKIXPublicKey(publicKey)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded)
	return "sha256:" + hex.EncodeToString(digest[:]), nil
}

func CSRPublicKeyFingerprint(csrPEM []byte) (string, error) {
	block, _ := pem.Decode(csrPEM)
	if block == nil || block.Type != "CERTIFICATE REQUEST" {
		return "", fmt.Errorf("decode CSR")
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		return "", err
	}
	if err = csr.CheckSignature(); err != nil {
		return "", fmt.Errorf("verify CSR signature: %w", err)
	}
	return PublicKeyFingerprint(csr.PublicKey)
}

func (a *Authority) SignAgentCSR(csrPEM []byte, expectedFingerprint, clusterID, agentID string, validity time.Duration) (SignedCertificate, error) {
	block, _ := pem.Decode(csrPEM)
	if block == nil || block.Type != "CERTIFICATE REQUEST" {
		return SignedCertificate{}, fmt.Errorf("decode CSR")
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		return SignedCertificate{}, err
	}
	if err = csr.CheckSignature(); err != nil {
		return SignedCertificate{}, fmt.Errorf("verify CSR signature: %w", err)
	}
	fingerprint, err := PublicKeyFingerprint(csr.PublicKey)
	if err != nil {
		return SignedCertificate{}, err
	}
	if !constantStringEqual(fingerprint, expectedFingerprint) {
		return SignedCertificate{}, ErrPublicKeyFingerprint
	}
	if validity <= 0 || validity > 7*24*time.Hour {
		validity = 24 * time.Hour
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return SignedCertificate{}, err
	}
	now := time.Now().UTC()
	uri, _ := url.Parse("spiffe://kubepilot/cluster/" + clusterID + "/agent/" + agentID)
	template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: agentID, Organization: []string{"KubePilot Agents"}}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(validity), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, URIs: []*url.URL{uri}, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, template, a.Certificate, csr.PublicKey, a.Signer)
	if err != nil {
		return SignedCertificate{}, err
	}
	certificate, err := x509.ParseCertificate(der)
	if err != nil {
		return SignedCertificate{}, err
	}
	certificateDigest := sha256.Sum256(der)
	return SignedCertificate{PEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), SerialHex: certificate.SerialNumber.Text(16), FingerprintSHA256: "sha256:" + hex.EncodeToString(certificateDigest[:]), PublicKeyFingerprint: fingerprint, NotBefore: certificate.NotBefore, NotAfter: certificate.NotAfter}, nil
}

func constantStringEqual(left, right string) bool {
	if len(left) != len(right) {
		return false
	}
	var different byte
	for index := range len(left) {
		different |= left[index] ^ right[index]
	}
	return different == 0
}
