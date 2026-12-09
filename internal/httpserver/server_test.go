package httpserver

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kubepilot/kubepilot/internal/config"
)

func TestHealth(t *testing.T) {
	srv := New(config.LoadAPI(), slog.Default(), nil, nil)
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	res := httptest.NewRecorder()
	srv.Handler().ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", res.Code)
	}
	if res.Header().Get("X-Request-ID") == "" {
		t.Fatal("expected request id header")
	}
}

func TestExposureItemRoutesReachAuthenticatedAPIMux(t *testing.T) {
	srv := New(config.LoadAPI(), slog.Default(), nil, nil)
	for _, path := range []string{
		"/api/v1/exposures/10000000-0000-0000-0000-000000000001",
		"/api/v1/exposures/10000000-0000-0000-0000-000000000001/publish",
		"/api/v1/exposures/10000000-0000-0000-0000-000000000001/domain:verify",
	} {
		method := http.MethodGet
		if strings.HasSuffix(path, "/publish") || strings.HasSuffix(path, "/domain:verify") {
			method = http.MethodPost
		}
		res := httptest.NewRecorder()
		srv.Handler().ServeHTTP(res, httptest.NewRequest(method, path, nil))
		if res.Code == http.StatusNotFound {
			t.Fatalf("route %s was not mounted on the authenticated API mux", path)
		}
	}
}
