package config

import "testing"

func TestProbeURL(t *testing.T) {
	tests := []struct {
		env  []string
		want string
	}{
		{nil, "http://127.0.0.1:8080/readyz"},
		{[]string{"MCP_HOST=::", "MCP_PORT=9000"}, "http://[::1]:9000/readyz"},
		{[]string{"MCP_HOST=10.0.0.5"}, "http://10.0.0.5:8080/readyz"},
		{[]string{"MCP_HOST=localhost", "MCP_PATH=/custom"}, "http://localhost:8080/readyz"},
	}
	for _, tt := range tests {
		got, err := ProbeURL(tt.env)
		if err != nil || got != tt.want {
			t.Errorf("ProbeURL(%v) = %q, %v; want %q", tt.env, got, err, tt.want)
		}
	}
	if _, err := ProbeURL([]string{"MCP_HOST=bad host"}); err == nil {
		t.Error("an invalid host must be rejected")
	}
}
