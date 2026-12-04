package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

const secretValue = "s3cr3t-value"

func TestSecretNeverRendersItsValue(t *testing.T) {
	s := NewSecret(secretValue)
	holder := struct {
		Token Secret
		Ptr   *Secret
	}{Token: s, Ptr: &s}

	var outputs []string
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%T"} {
		outputs = append(outputs, fmt.Sprintf(verb, s), fmt.Sprintf(verb, holder))
	}
	outputs = append(outputs, fmt.Sprint(s), fmt.Sprintln(holder), s.String(), s.GoString())

	j, err := json.Marshal(holder)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	m, err := json.Marshal(map[Secret]Secret{s: s})
	if err != nil {
		t.Fatalf("json.Marshal map: %v", err)
	}
	outputs = append(outputs, string(j), string(m))

	for _, handler := range []func(*bytes.Buffer) slog.Handler{
		func(b *bytes.Buffer) slog.Handler { return slog.NewJSONHandler(b, nil) },
		func(b *bytes.Buffer) slog.Handler { return slog.NewTextHandler(b, nil) },
	} {
		var b bytes.Buffer
		slog.New(handler(&b)).Info("msg", "token", s, "holder", holder, slog.Group("g", "token", s))
		outputs = append(outputs, b.String())
	}

	for _, out := range outputs {
		if strings.Contains(out, secretValue) {
			t.Errorf("secret leaked: %s", out)
		}
	}
	if !strings.Contains(string(j), redacted) {
		t.Errorf("JSON = %s, want the placeholder", j)
	}
}

func TestSecretAccessors(t *testing.T) {
	s := NewSecret(secretValue)
	if !s.IsSet() || s.Reveal() != secretValue {
		t.Error("Reveal must return the raw value")
	}
	if !s.Equal(NewSecret(secretValue)) || s.Equal(NewSecret("other")) {
		t.Error("Equal mismatch")
	}
	var empty Secret
	if empty.IsSet() || empty.String() != "" {
		t.Errorf("empty secret: IsSet=%v String=%q", empty.IsSet(), empty.String())
	}
}
