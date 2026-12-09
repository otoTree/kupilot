package identity

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
)

const (
	DevUserID   = "00000000-0000-0000-0000-000000000001"
	DevTenantID = "10000000-0000-0000-0000-000000000001"
)

var ErrUnauthenticated = errors.New("authentication required")

type Principal struct {
	UserID, TenantID, Subject string
}
type contextKey struct{}

type Authenticator interface {
	Authenticate(context.Context, string) (string, error)
}

type PrincipalResolver interface {
	ResolvePrincipal(context.Context, string, string) (Principal, error)
}

type OIDCAuthenticator struct{ verifier *oidc.IDTokenVerifier }

func NewOIDCAuthenticator(ctx context.Context, issuer, clientID string) (*OIDCAuthenticator, error) {
	provider, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return nil, err
	}
	return &OIDCAuthenticator{verifier: provider.Verifier(&oidc.Config{ClientID: clientID})}, nil
}

func (a *OIDCAuthenticator) Authenticate(ctx context.Context, raw string) (string, error) {
	token, err := a.verifier.Verify(ctx, raw)
	if err != nil {
		return "", err
	}
	return token.Subject, nil
}

func NewMiddleware(auth Authenticator, resolver PrincipalResolver) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			header := r.Header.Get("Authorization")
			if !strings.HasPrefix(header, "Bearer ") {
				writeAuthError(w, r, "AUTH_REQUIRED", "Bearer token is required")
				return
			}
			subject, err := auth.Authenticate(r.Context(), strings.TrimSpace(strings.TrimPrefix(header, "Bearer ")))
			if err != nil {
				writeAuthError(w, r, "AUTH_TOKEN_INVALID", "token is invalid or expired")
				return
			}
			principal, err := resolver.ResolvePrincipal(r.Context(), subject, r.Header.Get("X-Tenant-ID"))
			if err != nil {
				writeAuthError(w, r, "TENANT_CONTEXT_INVALID", "user is not an active member of the requested tenant")
				return
			}
			ctx := context.WithValue(r.Context(), contextKey{}, principal)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal := Principal{UserID: DevUserID, TenantID: DevTenantID, Subject: "dev-user"}
		ctx := context.WithValue(r.Context(), contextKey{}, principal)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(contextKey{}).(Principal)
	return p, ok
}

func writeAuthError(w http.ResponseWriter, r *http.Request, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": code, "message": message, "retryable": false}, "request_id": r.Header.Get("X-Request-ID")})
}
