package upstream

import (
	"net/http"

	"github.com/kernaxis/ctrld-ai/internal/config"
)

// MethodPolicy decides which HTTP methods a token may be used for.
type MethodPolicy func(method string) bool

// SafeMethodsOnly allows reads only. It binds the READ token.
func SafeMethodsOnly(method string) bool {
	return method == http.MethodGet || method == http.MethodHead
}

// UnsafeMethodsOnly allows mutations only. It binds the WRITE token, so that
// the more sensitive credential is never spent on reads.
func UnsafeMethodsOnly(method string) bool { return !SafeMethodsOnly(method) }

// TokenTransport injects a bearer token and refuses methods outside its
// policy before any network I/O.
type TokenTransport struct {
	token  config.Secret
	policy MethodPolicy
	base   http.RoundTripper
}

// NewTokenTransport wraps base (http.DefaultTransport when nil).
func NewTokenTransport(token config.Secret, policy MethodPolicy, base http.RoundTripper) *TokenTransport {
	if base == nil {
		base = http.DefaultTransport
	}
	return &TokenTransport{token: token, policy: policy, base: base}
}

// RoundTrip implements http.RoundTripper.
func (t *TokenTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if !t.policy(r.Method) {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, ErrMethodNotAllowed
	}
	r = r.Clone(r.Context())
	if t.token.IsSet() {
		r.Header.Set("Authorization", "Bearer "+t.token.Reveal())
	}
	return t.base.RoundTrip(r)
}
