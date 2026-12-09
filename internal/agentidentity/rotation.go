package agentidentity

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	agentv1 "github.com/kubepilot/kubepilot/gen/go/kupilot/agent/v1"
	"github.com/kubepilot/kubepilot/internal/pki"
)

type Paths struct {
	Certificate string `json:"certificate"`
	Key         string `json:"key"`
	CA          string `json:"ca"`
}

type pendingRotation struct {
	RequestID     string `json:"request_id"`
	PrivateKeyPEM []byte `json:"private_key_pem"`
	CSRPEM        []byte `json:"csr_pem"`
}

func Resolve(base Paths) (Paths, error) {
	data, err := os.ReadFile(manifestPath(base))
	if os.IsNotExist(err) {
		return base, nil
	}
	if err != nil {
		return Paths{}, err
	}
	var current Paths
	if err = json.Unmarshal(data, &current); err != nil || current.Certificate == "" || current.Key == "" || current.CA == "" {
		return Paths{}, fmt.Errorf("invalid Agent identity manifest")
	}
	return current, nil
}

func RotateIfNeeded(ctx context.Context, client agentv1.AgentHubServiceClient, base Paths, rotateBefore time.Duration) (Paths, bool, error) {
	current, err := Resolve(base)
	if err != nil {
		return Paths{}, false, err
	}
	needed, err := needsRotation(current.Certificate, rotateBefore)
	if err != nil {
		return Paths{}, false, err
	}
	if !needed {
		_ = os.Remove(pendingPath(base))
		return current, false, nil
	}
	pending, err := loadOrCreatePending(base)
	if err != nil {
		return Paths{}, false, err
	}
	response, err := client.RotateCertificate(ctx, &agentv1.RotateCertificateRequest{RequestId: pending.RequestID, CsrPem: pending.CSRPEM})
	if err != nil {
		return Paths{}, false, err
	}
	if err = verifyResponse(response, pending.PrivateKeyPEM); err != nil {
		return Paths{}, false, err
	}
	generationDir, err := filepath.Abs(filepath.Join(filepath.Dir(base.Key), ".kupilot-identities", pending.RequestID))
	if err != nil {
		return Paths{}, false, err
	}
	if err = os.MkdirAll(generationDir, 0o700); err != nil {
		return Paths{}, false, err
	}
	next := Paths{Certificate: filepath.Join(generationDir, "agent.crt"), Key: filepath.Join(generationDir, "agent.key"), CA: filepath.Join(generationDir, "ca.crt")}
	if err = writeGenerationFile(next.Key, pending.PrivateKeyPEM, 0o600); err != nil {
		return Paths{}, false, err
	}
	clientCertificateChain := append(append([]byte(nil), response.GetCertificatePem()...), response.GetClientCaCertificatePem()...)
	if err = writeGenerationFile(next.Certificate, clientCertificateChain, 0o644); err != nil {
		return Paths{}, false, err
	}
	serverCAPEM, err := os.ReadFile(current.CA)
	if err != nil {
		return Paths{}, false, err
	}
	if err = writeGenerationFile(next.CA, serverCAPEM, 0o644); err != nil {
		return Paths{}, false, err
	}
	manifest, _ := json.Marshal(next)
	if err = writeAtomic(manifestPath(base), manifest, 0o600); err != nil {
		return Paths{}, false, err
	}
	_ = os.Remove(pendingPath(base))
	return next, true, nil
}

func needsRotation(certificatePath string, rotateBefore time.Duration) (bool, error) {
	if rotateBefore <= 0 {
		return false, nil
	}
	data, err := os.ReadFile(certificatePath)
	if err != nil {
		return false, err
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		return false, fmt.Errorf("invalid Agent certificate")
	}
	certificate, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return false, err
	}
	return time.Until(certificate.NotAfter) <= rotateBefore, nil
}

func loadOrCreatePending(base Paths) (pendingRotation, error) {
	data, err := os.ReadFile(pendingPath(base))
	if err == nil {
		var pending pendingRotation
		if json.Unmarshal(data, &pending) != nil || pending.RequestID == "" || len(pending.PrivateKeyPEM) == 0 || len(pending.CSRPEM) == 0 {
			return pendingRotation{}, fmt.Errorf("invalid pending Agent certificate rotation")
		}
		return pending, nil
	}
	if !os.IsNotExist(err) {
		return pendingRotation{}, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return pendingRotation{}, err
	}
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "kubepilot-agent-rotation"}}, key)
	if err != nil {
		return pendingRotation{}, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return pendingRotation{}, err
	}
	pending := pendingRotation{RequestID: uuid.NewString(), PrivateKeyPEM: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), CSRPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})}
	data, _ = json.Marshal(pending)
	if err = writeAtomic(pendingPath(base), data, 0o600); err != nil {
		return pendingRotation{}, err
	}
	return pending, nil
}

func verifyResponse(response *agentv1.RotateCertificateResponse, privateKeyPEM []byte) error {
	if response == nil || len(response.GetCertificatePem()) == 0 || len(response.GetClientCaCertificatePem()) == 0 {
		return fmt.Errorf("certificate rotation response is incomplete")
	}
	keyBlock, _ := pem.Decode(privateKeyPEM)
	if keyBlock == nil {
		return fmt.Errorf("decode rotated private key")
	}
	keyValue, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	if err != nil {
		return err
	}
	key, ok := keyValue.(*ecdsa.PrivateKey)
	if !ok {
		return fmt.Errorf("rotated private key is not ECDSA")
	}
	certificateBlock, _ := pem.Decode(response.GetCertificatePem())
	if certificateBlock == nil {
		return fmt.Errorf("decode rotated certificate")
	}
	certificate, err := x509.ParseCertificate(certificateBlock.Bytes)
	if err != nil {
		return err
	}
	expectedFingerprint, err := pki.PublicKeyFingerprint(&key.PublicKey)
	if err != nil {
		return err
	}
	certificateFingerprint, err := pki.PublicKeyFingerprint(certificate.PublicKey)
	if err != nil || expectedFingerprint != certificateFingerprint || expectedFingerprint != response.GetPublicKeyFingerprint() {
		return fmt.Errorf("rotated certificate public key does not match local key")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(response.GetClientCaCertificatePem()) {
		return fmt.Errorf("invalid rotated certificate CA")
	}
	if _, err = certificate.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return fmt.Errorf("verify rotated certificate: %w", err)
	}
	return nil
}

func manifestPath(base Paths) string { return base.Key + ".identity.json" }
func pendingPath(base Paths) string  { return base.Key + ".rotation-pending.json" }

func writeAtomic(path string, data []byte, permission os.FileMode) (err error) {
	temporary := path + ".tmp-" + uuid.NewString()
	file, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, permission)
	if err != nil {
		return err
	}
	defer func() {
		_ = file.Close()
		if err != nil {
			_ = os.Remove(temporary)
		}
	}()
	if _, err = file.Write(data); err != nil {
		return err
	}
	if err = file.Sync(); err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

func writeGenerationFile(path string, data []byte, permission os.FileMode) error {
	if existing, err := os.ReadFile(path); err == nil {
		if string(existing) == string(data) {
			return nil
		}
		return fmt.Errorf("Agent identity generation file already exists with different content: %s", path)
	} else if !os.IsNotExist(err) {
		return err
	}
	return writeAtomic(path, data, permission)
}
