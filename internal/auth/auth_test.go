package auth

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"

	"github.com/kernaxis/ctrld-ai/internal/config"
)

const goodToken = "inbound-token-0123456789abcdefghijkl"

func serve(t *testing.T, mw func(http.Handler) http.Handler, header http.Header) (*httptest.ResponseRecorder, bool) {
	t.Helper()
	reached := false
	h := mw(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec, reached
}

func TestRequireBearer(t *testing.T) {
	tests := []struct {
		name          string
		authorization []string
		wantOK        bool
		wantReason    string
		wantErrorCode bool
	}{
		{"valid token", []string{"Bearer " + goodToken}, true, "", false},
		{"scheme is case-insensitive", []string{"bearer " + goodToken}, true, "", false},
		{"missing header", nil, false, "missing credentials", false},
		{"wrong token", []string{"Bearer " + goodToken + "x"}, false, "invalid token", true},
		{"token prefix", []string{"Bearer " + goodToken[:10]}, false, "invalid token", true},
		{"basic scheme", []string{"Basic dXNlcjpwYXNz"}, false, "unsupported authorization scheme", false},
		{"empty bearer", []string{"Bearer "}, false, "malformed bearer token", false},
		{"token with space", []string{"Bearer a b"}, false, "malformed bearer token", false},
		{"duplicate headers", []string{"Bearer " + goodToken, "Bearer " + goodToken}, false, "multiple Authorization headers", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logs, nil))
			mw := RequireBearer(StaticTokenVerifier(config.NewSecret(goodToken)), logger)
			rec, reached := serve(t, mw, http.Header{"Authorization": tt.authorization})

			if reached != tt.wantOK {
				t.Fatalf("handler reached = %v, want %v (status %d)", reached, tt.wantOK, rec.Code)
			}
			if tt.wantOK {
				return
			}
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("status = %d, want 401", rec.Code)
			}
			challenge := rec.Header().Get("WWW-Authenticate")
			if !strings.HasPrefix(challenge, `Bearer realm="ctrld-ai"`) {
				t.Errorf("WWW-Authenticate = %q", challenge)
			}
			if got := strings.Contains(challenge, `error="invalid_token"`); got != tt.wantErrorCode {
				t.Errorf("challenge %q: error code present = %v, want %v", challenge, got, tt.wantErrorCode)
			}
			if !strings.Contains(logs.String(), `"reason":"`+tt.wantReason+`"`) {
				t.Errorf("log misses reason %q: %s", tt.wantReason, logs.String())
			}
			if strings.Contains(logs.String(), goodToken[:10]) || strings.Contains(rec.Body.String(), goodToken[:10]) {
				t.Error("token material leaked into the log or the response")
			}
		})
	}
}

func TestRequireBearerVerifierFailure(t *testing.T) {
	failing := func(context.Context, string, *http.Request) (*sdkauth.TokenInfo, error) {
		return nil, errors.New("backend down")
	}
	rec, reached := serve(t, RequireBearer(failing, slog.New(slog.DiscardHandler)), http.Header{"Authorization": {"Bearer x"}})
	if reached || rec.Code != http.StatusInternalServerError {
		t.Errorf("reached=%v status=%d, want 500 without reaching the handler", reached, rec.Code)
	}
}

func TestMiddlewareModes(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)

	none, err := Middleware(&config.Config{AuthMode: config.AuthModeNone}, logger)
	if err != nil {
		t.Fatal(err)
	}
	if _, reached := serve(t, none, nil); !reached {
		t.Error("none mode must not require credentials")
	}

	token, err := Middleware(&config.Config{AuthMode: config.AuthModeToken, AuthToken: config.NewSecret(goodToken)}, logger)
	if err != nil {
		t.Fatal(err)
	}
	if _, reached := serve(t, token, nil); reached {
		t.Error("token mode let an anonymous request through")
	}

	if _, err := Middleware(&config.Config{AuthMode: "oauth"}, logger); err == nil {
		t.Error("unknown mode accepted")
	}
}
