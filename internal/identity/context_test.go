package identity

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

type testAuthenticator struct{ err error }

func (a testAuthenticator) Authenticate(context.Context, string) (string, error) {
	return "subject-1", a.err
}

type testResolver struct{ tenant string }

func (r *testResolver) ResolvePrincipal(_ context.Context, subject, tenant string) (Principal, error) {
	r.tenant = tenant
	if tenant == "forbidden" {
		return Principal{}, errors.New("forbidden")
	}
	return Principal{UserID: "user-1", TenantID: "tenant-1", Subject: subject}, nil
}

func TestMiddlewareRequiresBearerAndValidMembership(t *testing.T) {
	resolver := &testResolver{}
	handler := NewMiddleware(testAuthenticator{}, resolver)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if principal, ok := FromContext(r.Context()); !ok || principal.Subject != "subject-1" {
			t.Fatal("principal missing")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	missing := httptest.NewRecorder()
	handler.ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/", nil))
	if missing.Code != http.StatusUnauthorized {
		t.Fatalf("missing token returned %d", missing.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer token")
	req.Header.Set("X-Tenant-ID", "tenant-1")
	valid := httptest.NewRecorder()
	handler.ServeHTTP(valid, req)
	if valid.Code != http.StatusNoContent || resolver.tenant != "tenant-1" {
		t.Fatalf("valid request failed: %d", valid.Code)
	}
}

func TestOIDCAuthenticatorValidatesAudienceExpiryAndSignature(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	public := jose.JSONWebKey{Key: &key.PublicKey, KeyID: "test-key", Algorithm: string(jose.RS256), Use: "sig"}
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{"issuer": server.URL, "jwks_uri": server.URL + "/keys", "authorization_endpoint": server.URL + "/auth", "token_endpoint": server.URL + "/token", "response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"}, "id_token_signing_alg_values_supported": []string{"RS256"}})
		case "/keys":
			_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{public}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	authenticator, err := NewOIDCAuthenticator(context.Background(), server.URL, "kupilot-web")
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "test-key"))
	if err != nil {
		t.Fatal(err)
	}
	sign := func(audience string, expiry time.Time) string {
		token, signErr := jwt.Signed(signer).Claims(jwt.Claims{Issuer: server.URL, Subject: "user-subject", Audience: jwt.Audience{audience}, Expiry: jwt.NewNumericDate(expiry), IssuedAt: jwt.NewNumericDate(time.Now())}).Serialize()
		if signErr != nil {
			t.Fatal(signErr)
		}
		return token
	}
	if subject, err := authenticator.Authenticate(context.Background(), sign("kupilot-web", time.Now().Add(time.Minute))); err != nil || subject != "user-subject" {
		t.Fatalf("valid token failed: %s %v", subject, err)
	}
	if _, err := authenticator.Authenticate(context.Background(), sign("wrong-audience", time.Now().Add(time.Minute))); err == nil {
		t.Fatal("wrong audience accepted")
	}
	if _, err := authenticator.Authenticate(context.Background(), sign("kupilot-web", time.Now().Add(-time.Minute))); err == nil {
		t.Fatal("expired token accepted")
	}
}
