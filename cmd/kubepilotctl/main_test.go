package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedactRemovesDiagnosticSecrets(t *testing.T) {
	raw := strings.Join([]string{
		"Authorization: Bearer header-token-value",
		"token=query-token password=database-password client_secret=oidc-secret",
		"postgres://user:database-password@postgres:5432/kupilot",
		"-----BEGIN PRIVATE KEY-----\nprivate-key-material\n-----END PRIVATE KEY-----",
		"safe diagnostic remains",
	}, "\n")
	redacted := redact(raw)
	for _, forbidden := range []string{"header-token-value", "query-token", "database-password", "oidc-secret", "private-key-material"} {
		if strings.Contains(redacted, forbidden) {
			t.Fatalf("diagnostic redaction leaked %q: %s", forbidden, redacted)
		}
	}
	if !strings.Contains(redacted, "safe diagnostic remains") || strings.Count(redacted, "[REDACTED") < 5 {
		t.Fatalf("diagnostic redaction removed safe context or missed markers: %s", redacted)
	}
}

func TestDiagnoseCollectsBoundedRedactedControlPlaneAndKubernetesState(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"checks":{"postgres":"ok"}},"token":"api-secret"}`))
	}))
	defer server.Close()

	previous := runDiagnosticCommand
	defer func() { runDiagnosticCommand = previous }()
	runDiagnosticCommand = func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name != "kubectl" || !strings.Contains(strings.Join(args, " "), "--context kind-kupilot-dev") {
			t.Fatalf("diagnostic command was not explicitly context-scoped: %s %v", name, args)
		}
		return []byte("kupilot-api Running password=cluster-secret\n"), nil
	}

	archive := filepath.Join(t.TempDir(), "diagnostic.tar.gz")
	if err := diagnose([]string{"--api", server.URL, "--kube-context", "kind-kupilot-dev", "--namespace", "kupilot-system", "--output", archive}); err != nil {
		t.Fatal(err)
	}
	entries, err := readDiagnosticArchive(archive)
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"manifest.json", "healthz.json", "readyz.json", "api-v1-version.json", "kubernetes-version.json", "kubernetes-deployments.txt", "kubernetes-pods.txt", "kubernetes-jobs.txt"} {
		if _, ok := entries[required]; !ok {
			t.Fatalf("diagnostic archive is missing %s: %v", required, entries)
		}
	}
	joined := string(entries["healthz.json"]) + string(entries["kubernetes-pods.txt"])
	if strings.Contains(joined, "api-secret") || strings.Contains(joined, "cluster-secret") || strings.Count(joined, "[REDACTED]") < 2 {
		t.Fatalf("diagnostic archive did not redact collected secrets: %s", joined)
	}
	if mode := fileMode(t, archive); mode&0o077 != 0 {
		t.Fatalf("diagnostic archive is accessible by group or other: %o", mode)
	}
}

func TestDiagnoseRequiresSafeNamespace(t *testing.T) {
	if err := diagnose([]string{"--namespace", "../other"}); err == nil {
		t.Fatal("unsafe diagnostic namespace was accepted")
	}
}

func fileMode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}
