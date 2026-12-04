package config

import (
	"fmt"
	"log/slog"
)

const redacted = "[REDACTED]"

// Secret holds a credential. Every formatting, logging and serialization path
// renders it as a placeholder, so a secret can only leave the process through
// an explicit call to Reveal.
type Secret struct {
	value string
}

// NewSecret wraps a credential value.
func NewSecret(value string) Secret { return Secret{value: value} }

// Reveal returns the raw value. Call it only where the credential is sent to
// its intended destination.
func (s Secret) Reveal() string { return s.value }

// IsSet reports whether the secret holds a non-empty value.
func (s Secret) IsSet() bool { return s.value != "" }

// Equal reports whether both secrets hold the same value.
func (s Secret) Equal(other Secret) bool { return s.value == other.value }

func (s Secret) placeholder() string {
	if s.value == "" {
		return ""
	}
	return redacted
}

// String implements fmt.Stringer.
func (s Secret) String() string { return s.placeholder() }

// GoString implements fmt.GoStringer (the %#v verb).
func (s Secret) GoString() string { return s.placeholder() }

// Format implements fmt.Formatter so that no verb (%d, %x, %q, ...) can fall
// back to printing the underlying field.
func (s Secret) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(s.placeholder())) }

// LogValue implements slog.LogValuer.
func (s Secret) LogValue() slog.Value { return slog.StringValue(s.placeholder()) }

// MarshalText implements encoding.TextMarshaler, which encoding/json also uses
// for map keys and string values.
func (s Secret) MarshalText() ([]byte, error) { return []byte(s.placeholder()), nil }
