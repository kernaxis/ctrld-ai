// Package upstream is the HTTP foundation shared by the Control D clients:
// token-bound transports, rate limiting, bounded retries, response size
// limits, envelope decoding, structured errors and health tracking.
//
// It is a library: every client builds its own Client, so limiters, health
// and failures are never shared between the Management, Analytics and DoH
// sources.
package upstream

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode"
)

// Error kinds. Test with errors.Is.
var (
	ErrUnauthorized     = errors.New("upstream rejected the credentials")
	ErrForbidden        = errors.New("upstream denied the operation")
	ErrNotFound         = errors.New("upstream resource not found")
	ErrBadRequest       = errors.New("upstream rejected the request")
	ErrRateLimited      = errors.New("upstream rate limit reached")
	ErrUnavailable      = errors.New("upstream unavailable")
	ErrInvalidResponse  = errors.New("upstream returned an invalid response")
	ErrTooLarge         = errors.New("upstream response exceeds the size limit")
	ErrMethodNotAllowed = errors.New("HTTP method not allowed for this client's token")
)

const maxMessageLength = 300

// APIError describes a failed upstream call. It never contains credentials.
type APIError struct {
	Source     string        // "management", "analytics" or "doh"
	Op         string        // method and path template, e.g. "GET /profiles/{id}/rules"
	HTTPStatus int           // 0 when no response was received
	Code       int           // upstream error code, when provided
	Message    string        // upstream message, sanitized and truncated
	RetryAfter time.Duration // suggested wait for rate limits, when provided
	Kind       error         // one of the Err* kinds
	Err        error         // underlying transport or decoding error, if any
}

func (e *APIError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s: %v", e.Source, e.Op, e.Kind)
	if e.HTTPStatus != 0 {
		fmt.Fprintf(&b, " (HTTP %d", e.HTTPStatus)
		if e.Code != 0 {
			fmt.Fprintf(&b, ", code %d", e.Code)
		}
		b.WriteString(")")
	}
	if e.Message != "" {
		fmt.Fprintf(&b, ": %s", e.Message)
	}
	if e.RetryAfter > 0 {
		fmt.Fprintf(&b, "; retry after %s", e.RetryAfter.Round(time.Second))
	}
	if e.Err != nil {
		fmt.Fprintf(&b, ": %v", e.Err)
	}
	return b.String()
}

// Is matches the error kind.
func (e *APIError) Is(target error) bool { return e.Kind == target }

// Unwrap exposes the underlying cause.
func (e *APIError) Unwrap() error { return e.Err }

// kindForStatus classifies on the HTTP status only: Control D codes refine
// the status but one code can cover unrelated causes.
func kindForStatus(status int) error {
	switch {
	case status == http.StatusUnauthorized:
		return ErrUnauthorized
	case status == http.StatusForbidden:
		return ErrForbidden
	case status == http.StatusNotFound:
		return ErrNotFound
	case status == http.StatusTooManyRequests:
		return ErrRateLimited
	case status >= 500:
		return ErrUnavailable
	case status >= 300 && status < 400:
		return ErrInvalidResponse
	default:
		return ErrBadRequest
	}
}

// sanitizeMessage keeps upstream text printable and short; it reaches tool
// output and logs.
func sanitizeMessage(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > maxMessageLength {
		s = string(r[:maxMessageLength]) + "…"
	}
	return s
}

// degradesHealth reports whether an error says something about the upstream
// rather than about the caller's input.
func degradesHealth(kind error) bool {
	switch kind {
	case ErrUnauthorized, ErrRateLimited, ErrUnavailable, ErrInvalidResponse, ErrTooLarge:
		return true
	}
	return false
}
