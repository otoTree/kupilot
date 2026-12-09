package secrets

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestParseReferenceRejectsAmbiguousAndUnsafePaths(t *testing.T) {
	valid, err := ParseReference("k8s://platform/ssh-key#private_key")
	if err != nil || valid.Provider != "kubernetes" || valid.Namespace != "platform" || valid.Name != "ssh-key" || valid.Key != "private_key" {
		t.Fatalf("unexpected Kubernetes reference: %+v %v", valid, err)
	}
	vault, err := ParseReference("vault://secret/team/app#password")
	if err != nil || vault.Provider != "vault" || vault.Mount != "secret" || vault.Path != "team/app" {
		t.Fatalf("unexpected Vault reference: %+v %v", vault, err)
	}
	for _, raw := range []string{"", "k8s://only-name#key", "k8s://ns/name", "vault://secret/../app#key", "file:///tmp/key#value", "k8s://ns/name#bad/key"} {
		if _, err := ParseReference(raw); err == nil {
			t.Fatalf("unsafe reference was accepted: %q", raw)
		}
	}
}

func TestKubernetesBackendReadsOnlyReferencedSecretKey(t *testing.T) {
	client := fake.NewSimpleClientset(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "platform", Name: "ssh-key"}, Data: map[string][]byte{"private_key": []byte("PRIVATE-MATERIAL"), "password": []byte("other")}})
	backend := KubernetesBackend{Client: client}
	value, err := backend.Get(context.Background(), "k8s://platform/ssh-key#private_key")
	if err != nil || string(value) != "PRIVATE-MATERIAL" {
		t.Fatalf("Kubernetes backend returned wrong value: %q %v", value, err)
	}
	if _, err := backend.Get(context.Background(), "k8s://platform/ssh-key#missing"); err != ErrSecretNotFound {
		t.Fatalf("missing Secret key was not rejected: %v", err)
	}
}

func TestVaultKV2BackendUsesTokenAndDoesNotExposeItInErrors(t *testing.T) {
	const token = "vault-test-token"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/secret/data/team/app" || r.Header.Get("X-Vault-Token") != token {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"data": map[string]string{"password": "SECRET-VALUE"}}})
	}))
	defer server.Close()
	backend := VaultKV2Backend{BaseURL: server.URL, Token: token, HTTPClient: server.Client()}
	value, err := backend.Get(context.Background(), "vault://secret/team/app#password")
	if err != nil || string(value) != "SECRET-VALUE" {
		t.Fatalf("Vault backend returned wrong value: %q %v", value, err)
	}
	if strings.Contains(errString(backend, "vault://secret/team/app#missing"), token) {
		t.Fatal("Vault token appeared in an error")
	}
}

type staticBackend struct{ value []byte }

func (b staticBackend) Get(context.Context, string) ([]byte, error) {
	return append([]byte(nil), b.value...), nil
}

func TestResolverSelectsBackendAndReturnsCredentialBytesOnlyToCaller(t *testing.T) {
	resolver := Resolver{Kubernetes: staticBackend{value: []byte("password")}}
	credential, err := resolver.Credential(context.Background(), "password", "k8s://platform/ssh#value")
	if err != nil || credential.Type != "password" || string(credential.Bytes) != "password" {
		t.Fatalf("credential resolution failed: %+v %v", credential, err)
	}
	if _, err := resolver.Credential(context.Background(), "shell", "k8s://platform/ssh#value"); err == nil {
		t.Fatal("unsupported credential type was accepted")
	}
}

func errString(backend VaultKV2Backend, reference string) string {
	value, err := backend.Get(context.Background(), reference)
	if err == nil {
		return string(value)
	}
	return err.Error()
}
