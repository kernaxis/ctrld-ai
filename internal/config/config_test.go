package config

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	testAuthToken  = "inbound-token-0123456789abcdefghijkl"
	testReadToken  = "api.read-token-value"
	testWriteToken = "api.write-token-value"
)

// baseEnv is the smallest valid configuration.
func baseEnv() map[string]string {
	return map[string]string{
		"MCP_AUTH_TOKEN":          testAuthToken,
		"CONTROLD_API_TOKEN_READ": testReadToken,
	}
}

func environ(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	return out
}

func load(t *testing.T, overrides map[string]string) (*Config, []string, error) {
	t.Helper()
	env := baseEnv()
	for k, v := range overrides {
		if v == "<unset>" {
			delete(env, k)
			continue
		}
		env[k] = v
	}
	return Load(environ(env))
}

func TestLoadDefaults(t *testing.T) {
	cfg, warnings, err := load(t, nil)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if len(warnings) != 0 {
		t.Errorf("warnings = %v, want none", warnings)
	}
	if got, want := cfg.ListenAddr(), "0.0.0.0:8080"; got != want {
		t.Errorf("ListenAddr() = %q, want %q", got, want)
	}
	if cfg.MCPPath != "/mcp" || cfg.AuthMode != AuthModeToken {
		t.Errorf("MCPPath/AuthMode = %q/%q", cfg.MCPPath, cfg.AuthMode)
	}
	if cfg.WriteEnabled || cfg.DestructiveEnabled {
		t.Error("writes must be disabled without a write token")
	}
	if !cfg.AnalyticsEnabled || cfg.AnalyticsHost != "" || !cfg.DoHVerdictEnabled {
		t.Errorf("analytics=%v host=%q doh=%v, want enabled/auto/enabled", cfg.AnalyticsEnabled, cfg.AnalyticsHost, cfg.DoHVerdictEnabled)
	}
	if cfg.LogLevel != slog.LevelInfo || cfg.LogFormat != LogFormatJSON {
		t.Errorf("log = %v/%v", cfg.LogLevel, cfg.LogFormat)
	}
}

func TestLoadWriteModes(t *testing.T) {
	tests := []struct {
		name            string
		env             map[string]string
		wantWrite       bool
		wantDestructive bool
		wantWarning     string
	}{
		{name: "read only", env: nil},
		{name: "write token enables writes", env: map[string]string{"CONTROLD_API_TOKEN_WRITE": testWriteToken}, wantWrite: true},
		{
			name:        "disable write ignores the token",
			env:         map[string]string{"CONTROLD_API_TOKEN_WRITE": testWriteToken, "CONTROLD_DISABLE_WRITE": "true"},
			wantWarning: "CONTROLD_API_TOKEN_WRITE is ignored",
		},
		{
			name:            "destructive with writes",
			env:             map[string]string{"CONTROLD_API_TOKEN_WRITE": testWriteToken, "CONTROLD_ENABLE_DESTRUCTIVE": "true"},
			wantWrite:       true,
			wantDestructive: true,
		},
		{
			name:        "legacy enable flag is reported",
			env:         map[string]string{"CONTROLD_ENABLE_WRITE": "true"},
			wantWarning: "CONTROLD_ENABLE_WRITE is not used",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, warnings, err := load(t, tt.env)
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.WriteEnabled != tt.wantWrite || cfg.DestructiveEnabled != tt.wantDestructive {
				t.Errorf("write=%v destructive=%v, want %v/%v", cfg.WriteEnabled, cfg.DestructiveEnabled, tt.wantWrite, tt.wantDestructive)
			}
			if !tt.wantWrite && cfg.WriteToken.IsSet() {
				t.Error("an ignored write token must not be kept in the configuration")
			}
			assertWarning(t, warnings, tt.wantWarning)
		})
	}
}

func TestLoadRejectsInvalidConfiguration(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr string
	}{
		{"missing read token", map[string]string{"CONTROLD_API_TOKEN_READ": "<unset>"}, "CONTROLD_API_TOKEN_READ is required"},
		{"missing auth token", map[string]string{"MCP_AUTH_TOKEN": "<unset>"}, "MCP_AUTH_TOKEN is required"},
		{"short auth token", map[string]string{"MCP_AUTH_TOKEN": "short"}, "at least 32 characters"},
		{"unknown auth mode", map[string]string{"MCP_AUTH_MODE": "oauth"}, `MCP_AUTH_MODE must be "token" or "none"`},
		{"token with whitespace", map[string]string{"CONTROLD_API_TOKEN_READ": testReadToken + "\n"}, "must not contain whitespace"},
		{"destructive without writes", map[string]string{"CONTROLD_ENABLE_DESTRUCTIVE": "true"}, "requires writes to be enabled"},
		{
			"destructive with disabled writes",
			map[string]string{"CONTROLD_API_TOKEN_WRITE": testWriteToken, "CONTROLD_DISABLE_WRITE": "true", "CONTROLD_ENABLE_DESTRUCTIVE": "true"},
			"requires writes to be enabled",
		},
		{"same read and write token", map[string]string{"CONTROLD_API_TOKEN_WRITE": testReadToken}, "must be different tokens"},
		{"auth token reuses read token", map[string]string{"MCP_AUTH_TOKEN": strings.Repeat("r", 40), "CONTROLD_API_TOKEN_READ": strings.Repeat("r", 40)}, "must not reuse a Control D API token"},
		{"bad boolean", map[string]string{"CONTROLD_DISABLE_ANALYTICS": "yes"}, "CONTROLD_DISABLE_ANALYTICS must be a boolean"},
		{"port out of range", map[string]string{"MCP_PORT": "70000"}, "MCP_PORT must be an integer between 1 and 65535"},
		{"port not a number", map[string]string{"MCP_PORT": "http"}, "MCP_PORT must be an integer"},
		{"host with scheme", map[string]string{"MCP_HOST": "http://0.0.0.0"}, "MCP_HOST must be an IP address or a hostname"},
		{"relative path", map[string]string{"MCP_PATH": "mcp"}, "must start with '/'"},
		{"root path", map[string]string{"MCP_PATH": "/"}, "must not be the root path"},
		{"trailing slash", map[string]string{"MCP_PATH": "/mcp/"}, "clean path"},
		{"path with query", map[string]string{"MCP_PATH": "/mcp?x=1"}, "clean path"},
		{"reserved path", map[string]string{"MCP_PATH": "/healthz"}, "reserved for health checks"},
		{"analytics host outside controld", map[string]string{"CONTROLD_ANALYTICS_HOST": "evil.example.com"}, "CONTROLD_ANALYTICS_HOST must be a hostname"},
		{"analytics host lookalike", map[string]string{"CONTROLD_ANALYTICS_HOST": "europe.analytics.controld.com.evil.example"}, "CONTROLD_ANALYTICS_HOST must be a hostname"},
		{"analytics host with scheme", map[string]string{"CONTROLD_ANALYTICS_HOST": "https://europe.analytics.controld.com"}, "CONTROLD_ANALYTICS_HOST must be a hostname"},
		{"analytics host nested label", map[string]string{"CONTROLD_ANALYTICS_HOST": "a.b.analytics.controld.com"}, "CONTROLD_ANALYTICS_HOST must be a hostname"},
		{"bad log level", map[string]string{"LOG_LEVEL": "trace"}, "LOG_LEVEL must be one of"},
		{"bad log format", map[string]string{"LOG_FORMAT": "xml"}, `LOG_FORMAT must be "json" or "text"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, _, err := load(t, tt.env)
			if err == nil {
				t.Fatalf("Load() succeeded, want error containing %q", tt.wantErr)
			}
			if cfg != nil {
				t.Error("Load() must not return a configuration with an error")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %q, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestLoadReportsAllErrorsAtOnce(t *testing.T) {
	_, _, err := Load(environ(map[string]string{
		"MCP_PORT":   "0",
		"LOG_FORMAT": "xml",
	}))
	if err == nil {
		t.Fatal("Load() succeeded")
	}
	for _, want := range []string{"MCP_PORT", "MCP_AUTH_TOKEN is required", "CONTROLD_API_TOKEN_READ is required", "LOG_FORMAT"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %q:\n%v", want, err)
		}
	}
}

func TestLoadAuthModeNone(t *testing.T) {
	cfg, warnings, err := load(t, map[string]string{"MCP_AUTH_MODE": "none"})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.AuthMode != AuthModeNone || cfg.AuthToken.IsSet() {
		t.Errorf("mode=%q token set=%v, want none and no token", cfg.AuthMode, cfg.AuthToken.IsSet())
	}
	assertWarning(t, warnings, "not authenticated")
	assertWarning(t, warnings, "MCP_AUTH_TOKEN is ignored")
}

func TestLoadAnalyticsOptions(t *testing.T) {
	cfg, _, err := load(t, map[string]string{"CONTROLD_ANALYTICS_HOST": "europe.analytics.controld.com"})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.AnalyticsHost != "europe.analytics.controld.com" {
		t.Errorf("AnalyticsHost = %q", cfg.AnalyticsHost)
	}

	cfg, warnings, err := load(t, map[string]string{"CONTROLD_DISABLE_ANALYTICS": "true", "CONTROLD_ANALYTICS_HOST": "europe.analytics.controld.com"})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.AnalyticsEnabled || cfg.AnalyticsHost != "" {
		t.Errorf("analytics=%v host=%q, want disabled and no host", cfg.AnalyticsEnabled, cfg.AnalyticsHost)
	}
	assertWarning(t, warnings, "CONTROLD_ANALYTICS_HOST is ignored")

	cfg, _, err = load(t, map[string]string{"CONTROLD_DISABLE_DOH_VERDICT": "1"})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.DoHVerdictEnabled {
		t.Error("DoH verdict must be disabled")
	}
}

func TestLoadWarnsOnUnknownControlDVariables(t *testing.T) {
	_, warnings, err := load(t, map[string]string{"CONTROLD_API_TOKEN_WRTIE": "typo"})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	assertWarning(t, warnings, "unknown variable CONTROLD_API_TOKEN_WRTIE is ignored")
}

func TestLoadIPv6Host(t *testing.T) {
	cfg, _, err := load(t, map[string]string{"MCP_HOST": "::"})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got, want := cfg.ListenAddr(), "[::]:8080"; got != want {
		t.Errorf("ListenAddr() = %q, want %q", got, want)
	}
}

func TestErrorsAndWarningsNeverContainSecrets(t *testing.T) {
	secrets := map[string]string{
		"MCP_AUTH_TOKEN":           "short-but-secret",
		"CONTROLD_API_TOKEN_READ":  "read secret value",
		"CONTROLD_API_TOKEN_WRITE": "read secret value",
		"CONTROLD_DISABLE_WRITE":   "true",
		"MCP_AUTH_MODE":            "none",
	}
	_, warnings, err := Load(environ(secrets))
	out := strings.Join(warnings, "\n")
	if err != nil {
		out += err.Error()
	}
	for _, s := range []string{"short-but-secret", "read secret value"} {
		if strings.Contains(out, s) {
			t.Errorf("output leaks a secret:\n%s", out)
		}
	}
}

func TestConfigLogValueHasNoSecrets(t *testing.T) {
	cfg, _, err := load(t, map[string]string{"CONTROLD_API_TOKEN_WRITE": testWriteToken})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	var b strings.Builder
	slog.New(slog.NewJSONHandler(&b, nil)).Info("config", "config", cfg)
	for _, s := range []string{testAuthToken, testReadToken, testWriteToken} {
		if strings.Contains(b.String(), s) {
			t.Errorf("config log leaks a secret: %s", b.String())
		}
	}
	if !strings.Contains(b.String(), `"write_enabled":true`) {
		t.Errorf("config log misses write_enabled: %s", b.String())
	}
}

func assertWarning(t *testing.T, warnings []string, want string) {
	t.Helper()
	if want == "" {
		return
	}
	for _, w := range warnings {
		if strings.Contains(w, want) {
			return
		}
	}
	t.Errorf("warnings %q do not contain %q", warnings, want)
}

func TestLoadTrustedProxies(t *testing.T) {
	cfg, warnings, err := load(t, map[string]string{"MCP_TRUSTED_PROXIES": " 10.0.0.1/8, 192.0.2.7 ,fd00::/8,, ::ffff:198.51.100.1, 10.0.0.0/8"})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	got := prefixStrings(cfg.TrustedProxies)
	want := []string{"10.0.0.0/8", "192.0.2.7/32", "fd00::/8", "198.51.100.1/32"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("TrustedProxies = %v, want %v", got, want)
	}
	if len(warnings) != 0 {
		t.Errorf("warnings = %v", warnings)
	}

	_, warnings, err = load(t, map[string]string{"MCP_TRUSTED_PROXIES": "0.0.0.0/0"})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	assertWarning(t, warnings, "every peer is trusted")

	for _, bad := range []string{"10.0.0.0/33", "proxy.local", "10.0.0.1:80", "fe80::1%eth0", "::ffff:10.0.0.0/104"} {
		if _, _, err := load(t, map[string]string{"MCP_TRUSTED_PROXIES": bad}); err == nil {
			t.Errorf("MCP_TRUSTED_PROXIES=%q accepted", bad)
		}
	}
}

func writeSecretFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadSecretsFromFiles(t *testing.T) {
	cfg, _, err := load(t, map[string]string{
		"MCP_AUTH_TOKEN":                "<unset>",
		"MCP_AUTH_TOKEN_FILE":           writeSecretFile(t, testAuthToken+"\n"),
		"CONTROLD_API_TOKEN_READ":       "<unset>",
		"CONTROLD_API_TOKEN_READ_FILE":  writeSecretFile(t, testReadToken+"\r\n"),
		"CONTROLD_API_TOKEN_WRITE_FILE": writeSecretFile(t, testWriteToken),
	})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.AuthToken.Reveal() != testAuthToken || cfg.ReadToken.Reveal() != testReadToken || cfg.WriteToken.Reveal() != testWriteToken {
		t.Error("secrets read from files differ from the file contents")
	}
	if !cfg.WriteEnabled {
		t.Error("a write token read from a file must enable writes")
	}
}

func TestLoadSecretFileErrors(t *testing.T) {
	const secret = "file-secret-value-0123456789abcdefgh"
	tests := []struct {
		name      string
		overrides map[string]string
		want      string
	}{
		{"both forms", map[string]string{"CONTROLD_API_TOKEN_READ_FILE": writeSecretFile(t, secret)},
			"CONTROLD_API_TOKEN_READ and CONTROLD_API_TOKEN_READ_FILE are mutually exclusive"},
		{"missing file", map[string]string{"CONTROLD_API_TOKEN_READ": "<unset>", "CONTROLD_API_TOKEN_READ_FILE": filepath.Join(t.TempDir(), "absent")},
			"CONTROLD_API_TOKEN_READ_FILE: cannot read"},
		{"empty file", map[string]string{"CONTROLD_API_TOKEN_READ": "<unset>", "CONTROLD_API_TOKEN_READ_FILE": writeSecretFile(t, "\n")},
			"is empty"},
		{"oversized file", map[string]string{"CONTROLD_API_TOKEN_READ": "<unset>", "CONTROLD_API_TOKEN_READ_FILE": writeSecretFile(t, strings.Repeat("a", maxSecretFileSize+1))},
			"is larger than"},
		{"inner whitespace", map[string]string{"MCP_AUTH_TOKEN": "<unset>", "MCP_AUTH_TOKEN_FILE": writeSecretFile(t, secret+"\n\n")},
			"MCP_AUTH_TOKEN_FILE must not contain whitespace"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := load(t, tt.overrides)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.want)
			}
			if strings.Contains(err.Error(), "is required") {
				t.Errorf("an unusable secret source is reported twice: %v", err)
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("error leaks the file content: %v", err)
			}
		})
	}
}

func TestLoadSecretFileVariablesAreKnown(t *testing.T) {
	_, warnings, err := load(t, map[string]string{
		"CONTROLD_API_TOKEN_READ":      "<unset>",
		"CONTROLD_API_TOKEN_READ_FILE": writeSecretFile(t, testReadToken),
	})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	for _, w := range warnings {
		if strings.Contains(w, "unknown variable") {
			t.Errorf("unexpected warning: %s", w)
		}
	}
}
