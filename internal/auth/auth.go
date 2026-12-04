// Package auth authenticates inbound MCP requests.
//
// Verification is pluggable through the MCP SDK's auth.TokenVerifier type, so
// that later mechanisms (OAuth, JWT) only add a verifier. The middleware is
// local rather than the SDK's RequireBearerToken because the latter sends no
// WWW-Authenticate challenge without OAuth metadata (RFC 6750 §3 requires
// one) and offers no hook to log rejected requests.
package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"

	"github.com/kernaxis/ctrld-ai/internal/config"
	"github.com/kernaxis/ctrld-ai/internal/httpserver"
)

// Realm names the protected resource in WWW-Authenticate challenges.
const Realm = "ctrld-ai"

// Middleware returns the inbound authentication layer for cfg.AuthMode. In
// "none" mode it returns the handler unchanged.
func Middleware(cfg *config.Config, logger *slog.Logger) (func(http.Handler) http.Handler, error) {
	switch cfg.AuthMode {
	case config.AuthModeNone:
		return func(h http.Handler) http.Handler { return h }, nil
	case config.AuthModeToken:
		return RequireBearer(StaticTokenVerifier(cfg.AuthToken), logger), nil
	default:
		return nil, fmt.Errorf("unsupported auth mode %q", cfg.AuthMode)
	}
}

// StaticTokenVerifier accepts exactly one token. Both sides are hashed before
// a constant-time comparison so that neither the content nor the length of
// the expected token leaks through timing.
func StaticTokenVerifier(expected config.Secret) sdkauth.TokenVerifier {
	want := sha256.Sum256([]byte(expected.Reveal()))
	return func(_ context.Context, token string, _ *http.Request) (*sdkauth.TokenInfo, error) {
		got := sha256.Sum256([]byte(token))
		if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			return nil, sdkauth.ErrInvalidToken
		}
		// A static token carries no identity, scope or expiry.
		return &sdkauth.TokenInfo{}, nil
	}
}

// RequireBearer rejects requests without a bearer token accepted by verify.
// Rejections answer 401 with a challenge and are logged without the token.
func RequireBearer(verify sdkauth.TokenVerifier, logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, reason := bearerToken(r.Header)
			if reason == "" {
				if _, err := verify(r.Context(), token, r); err != nil {
					if !errors.Is(err, sdkauth.ErrInvalidToken) {
						// A verifier failure is not the client's fault.
						logger.ErrorContext(r.Context(), "token verification failed", requestAttrs(r, err.Error())...)
						http.Error(w, "authentication unavailable", http.StatusInternalServerError)
						return
					}
					reason = "invalid token"
				}
			}
			if reason != "" {
				logger.WarnContext(r.Context(), "authentication rejected", requestAttrs(r, reason)...)
				challenge := fmt.Sprintf("Bearer realm=%q", Realm)
				if reason == "invalid token" {
					challenge += `, error="invalid_token"`
				}
				w.Header().Set("WWW-Authenticate", challenge)
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// bearerToken extracts the token, or explains why there is none. Per RFC 6750
// §3.1 a request without credentials gets a challenge without an error code.
func bearerToken(h http.Header) (token, reason string) {
	values := h.Values("Authorization")
	switch {
	case len(values) == 0:
		return "", "missing credentials"
	case len(values) > 1:
		return "", "multiple Authorization headers"
	}
	scheme, token, ok := strings.Cut(values[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", "unsupported authorization scheme"
	}
	token = strings.TrimLeft(token, " ")
	if token == "" || strings.ContainsAny(token, " \t") {
		return "", "malformed bearer token"
	}
	return token, ""
}

func requestAttrs(r *http.Request, reason string) []any {
	return []any{
		slog.String("reason", reason),
		slog.String("request_id", httpserver.RequestIDFromContext(r.Context())),
		httpserver.ClientIPAttr(httpserver.ClientIPFromContext(r.Context())),
		slog.String("path", r.URL.Path),
	}
}
