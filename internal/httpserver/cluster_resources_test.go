package httpserver

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kubepilot/kubepilot/internal/config"
	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
)

type clusterResourceFakeStore struct{ *fakeStore }

func (f *clusterResourceFakeStore) ListClusterResourceSummaries(_ context.Context, _ identity.Principal, clusterID, kind, namespace string, includeDeleted bool) ([]platform.ClusterResourceSummary, error) {
	return []platform.ClusterResourceSummary{{ClusterID: clusterID, APIVersion: "apps/v1", Kind: kind, Namespace: namespace, Name: "web", UID: "deployment-1", ResourceVersion: "12", Summary: []byte(`{"ready_replicas":1}`), SnapshotID: "sha256:test", Deleted: includeDeleted, LastSeenAt: time.Now().UTC()}}, nil
}

func TestClusterResourcesExposeOnlySummaryProjection(t *testing.T) {
	store := &clusterResourceFakeStore{fakeStore: &fakeStore{}}
	handler := New(config.LoadAPI(), slog.Default(), nil, store).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/ops/clusters/30000000-0000-0000-0000-000000000002/resources?kind=Deployment&namespace=demo&include_deleted=true", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("expected resource summary 200, got %d: %s", response.Code, response.Body.String())
	}
	for _, expected := range [][]byte{[]byte(`"kind":"Deployment"`), []byte(`"namespace":"demo"`), []byte(`"ready_replicas":1`), []byte(`"deleted":true`)} {
		if !bytes.Contains(response.Body.Bytes(), expected) {
			t.Fatalf("resource response missing %s: %s", expected, response.Body.String())
		}
	}
	for _, forbidden := range [][]byte{[]byte(`"summary":{"data"`), []byte(`"stringData"`), []byte(`"token"`), []byte(`kubeconfig`), []byte(`PRIVATE KEY`)} {
		if bytes.Contains(response.Body.Bytes(), forbidden) {
			t.Fatalf("resource response leaked forbidden field %s: %s", forbidden, response.Body.String())
		}
	}
}
