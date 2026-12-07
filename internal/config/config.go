// Package config loads and validates the runtime configuration from
// environment variables. Validation is exhaustive: every problem is reported
// at once so an operator can fix a deployment in a single pass.
package config

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// AuthMode selects how inbound MCP clients are authenticated.
type AuthMode string

const (
	// AuthModeToken requires a static bearer token on every MCP request.
	AuthModeToken AuthMode = "token"
	// AuthModeNone disables inbound authentication, for deployments where an
	// external gateway authenticates clients.
	AuthModeNone AuthMode = "none"
)

// LogFormat selects the log output encoding.
type LogFormat string

const (
	LogFormatJSON LogFormat = "json"
	LogFormatText LogFormat = "text"
)

// MinAuthTokenLength is the minimum length of MCP_AUTH_TOKEN.
const MinAuthTokenLength = 32

// analyticsHostSuffix bounds CONTROLD_ANALYTICS_HOST so that a configuration
// mistake cannot send the Control D token to an arbitrary host.
const analyticsHostSuffix = ".analytics.controld.com"

// Reserved paths served by the health endpoints.
const (
	HealthzPath = "/healthz"
	ReadyzPath  = "/readyz"
)

// Config is the validated runtime configuration.
type Config struct {
	Host    string
	Port    int
	MCPPath string

	AuthMode  AuthMode
	AuthToken Secret

	// TrustedProxies lists the peers whose X-Forwarded-For header is believed
	// when resolving client addresses for logs. Empty trusts nobody.
	TrustedProxies []netip.Prefix

	ReadToken  Secret
	WriteToken Secret

	// WriteEnabled is true when a write token is configured and
	// CONTROLD_DISABLE_WRITE is not set.
	WriteEnabled bool
	// DestructiveEnabled additionally exposes irreversible operations.
	DestructiveEnabled bool

	AnalyticsEnabled bool
	// AnalyticsHost overrides Analytics host discovery when non-empty.
	AnalyticsHost string

	// DoHVerdictEnabled enables the unofficial DoH verdict source.
	DoHVerdictEnabled bool

	LogLevel  slog.Level
	LogFormat LogFormat
}

// ListenAddr returns the host:port the HTTP server binds to.
func (c *Config) ListenAddr() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// LogValue summarizes the effective configuration without any secret value.
func (c *Config) LogValue() slog.Value {
	analyticsHost := "auto"
	if c.AnalyticsHost != "" {
		analyticsHost = c.AnalyticsHost
	}
	return slog.GroupValue(
		slog.String("listen", c.ListenAddr()),
		slog.String("mcp_path", c.MCPPath),
		slog.String("auth_mode", string(c.AuthMode)),
		slog.Any("trusted_proxies", prefixStrings(c.TrustedProxies)),
		slog.Bool("write_enabled", c.WriteEnabled),
		slog.Bool("destructive_enabled", c.DestructiveEnabled),
		slog.Bool("analytics_enabled", c.AnalyticsEnabled),
		slog.String("analytics_host", analyticsHost),
		slog.Bool("doh_verdict_enabled", c.DoHVerdictEnabled),
		slog.String("log_level", c.LogLevel.String()),
		slog.String("log_format", string(c.LogFormat)),
	)
}

// Environment variable names.
const (
	envHost               = "MCP_HOST"
	envPort               = "MCP_PORT"
	envPath               = "MCP_PATH"
	envAuthMode           = "MCP_AUTH_MODE"
	envTrustedProxies     = "MCP_TRUSTED_PROXIES"
	envAuthToken          = "MCP_AUTH_TOKEN" //nolint:gosec // G101: a variable name, not a credential.
	envReadToken          = "CONTROLD_API_TOKEN_READ"
	envWriteToken         = "CONTROLD_API_TOKEN_WRITE"
	envDisableWrite       = "CONTROLD_DISABLE_WRITE"
	envEnableDestructive  = "CONTROLD_ENABLE_DESTRUCTIVE"
	envDisableAnalytics   = "CONTROLD_DISABLE_ANALYTICS"
	envAnalyticsHost      = "CONTROLD_ANALYTICS_HOST"
	envDisableDoHVerdict  = "CONTROLD_DISABLE_DOH_VERDICT"
	envLogLevel           = "LOG_LEVEL"
	envLogFormat          = "LOG_FORMAT"
	envLegacyEnableWrite  = "CONTROLD_ENABLE_WRITE"
	fileSuffix            = "_FILE"
	maxSecretFileSize     = 4096
	controldEnvPrefix     = "CONTROLD_"
	defaultHost           = "0.0.0.0"
	defaultPort           = 8080
	defaultMCPPath        = "/mcp"
	maxHostnameLength     = 253
	maxAnalyticsHostLabel = 63
)

var knownControlDVars = []string{
	envReadToken, envWriteToken, envDisableWrite, envEnableDestructive,
	envDisableAnalytics, envAnalyticsHost, envDisableDoHVerdict,
	envReadToken + fileSuffix, envWriteToken + fileSuffix,
}

var (
	hostnamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)
	labelPattern    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
)

// Load reads the configuration from environ (os.Environ format). It returns
// the configuration, warnings to log once logging is set up, and an error
// joining every validation failure.
func Load(environ []string) (*Config, []string, error) {
	env := parseEnviron(environ)
	l := loader{env: env}

	cfg := &Config{
		Host:    l.str(envHost, defaultHost),
		MCPPath: l.str(envPath, defaultMCPPath),
	}
	cfg.Port = l.port(envPort, defaultPort)
	l.validateHost(cfg.Host)
	l.validateMCPPath(cfg.MCPPath)

	cfg.TrustedProxies = l.trustedProxies(envTrustedProxies)

	cfg.AuthMode = AuthMode(strings.ToLower(l.str(envAuthMode, string(AuthModeToken))))
	cfg.AuthToken = l.secret(envAuthToken)
	switch cfg.AuthMode {
	case AuthModeToken:
		switch {
		case l.missing(envAuthToken, cfg.AuthToken):
			l.fail("%s is required when %s=%s (or set %s%s)", envAuthToken, envAuthMode, AuthModeToken, envAuthToken, fileSuffix)
		case cfg.AuthToken.IsSet() && len(cfg.AuthToken.Reveal()) < MinAuthTokenLength:
			l.fail("%s must be at least %d characters long", envAuthToken, MinAuthTokenLength)
		}
	case AuthModeNone:
		l.warn("%s=%s: inbound MCP requests are not authenticated; an external gateway must authenticate clients", envAuthMode, AuthModeNone)
		if cfg.AuthToken.IsSet() {
			l.warn("%s is ignored because %s=%s", envAuthToken, envAuthMode, AuthModeNone)
			cfg.AuthToken = Secret{}
		}
	default:
		l.fail("%s must be %q or %q, got %q", envAuthMode, AuthModeToken, AuthModeNone, cfg.AuthMode)
	}

	cfg.ReadToken = l.secret(envReadToken)
	if l.missing(envReadToken, cfg.ReadToken) {
		l.fail("%s is required (or set %s%s)", envReadToken, envReadToken, fileSuffix)
	}
	cfg.WriteToken = l.secret(envWriteToken)
	disableWrite := l.boolean(envDisableWrite)
	switch {
	case cfg.WriteToken.IsSet() && disableWrite:
		l.warn("%s is ignored because %s=true", envWriteToken, envDisableWrite)
		cfg.WriteToken = Secret{}
	case cfg.WriteToken.IsSet():
		cfg.WriteEnabled = true
	}
	if _, ok := env[envLegacyEnableWrite]; ok {
		l.warn("%s is not used: writes are enabled by setting %s, and %s turns them off", envLegacyEnableWrite, envWriteToken, envDisableWrite)
	}

	cfg.DestructiveEnabled = l.boolean(envEnableDestructive)
	if cfg.DestructiveEnabled && !cfg.WriteEnabled {
		l.fail("%s=true requires writes to be enabled (set %s and leave %s unset)", envEnableDestructive, envWriteToken, envDisableWrite)
	}

	l.requireDistinct(cfg)

	cfg.AnalyticsEnabled = !l.boolean(envDisableAnalytics)
	cfg.AnalyticsHost = strings.TrimSpace(env[envAnalyticsHost])
	if cfg.AnalyticsHost != "" {
		if !cfg.AnalyticsEnabled {
			l.warn("%s is ignored because %s=true", envAnalyticsHost, envDisableAnalytics)
			cfg.AnalyticsHost = ""
		} else {
			l.validateAnalyticsHost(cfg.AnalyticsHost)
		}
	}

	cfg.DoHVerdictEnabled = !l.boolean(envDisableDoHVerdict)

	cfg.LogLevel = l.logLevel(envLogLevel)
	cfg.LogFormat = LogFormat(strings.ToLower(l.str(envLogFormat, string(LogFormatJSON))))
	if cfg.LogFormat != LogFormatJSON && cfg.LogFormat != LogFormatText {
		l.fail("%s must be %q or %q, got %q", envLogFormat, LogFormatJSON, LogFormatText, cfg.LogFormat)
	}

	l.warnUnknownControlDVars()

	if err := errors.Join(l.errs...); err != nil {
		return nil, l.warnings, err
	}
	return cfg, l.warnings, nil
}

func parseEnviron(environ []string) map[string]string {
	env := make(map[string]string, len(environ))
	for _, kv := range environ {
		key, value, ok := strings.Cut(kv, "=")
		if ok {
			env[key] = value
		}
	}
	return env
}

type loader struct {
	env      map[string]string
	errs     []error
	warnings []string
	// badSecrets records secrets whose source was set but unusable, so a
	// missing-secret error does not repeat the problem.
	badSecrets map[string]bool
}

// missing reports whether a secret is unset, as opposed to set but invalid.
func (l *loader) missing(name string, s Secret) bool {
	return !s.IsSet() && !l.badSecrets[name]
}

func (l *loader) fail(format string, args ...any) {
	l.errs = append(l.errs, fmt.Errorf(format, args...))
}

func (l *loader) warn(format string, args ...any) {
	l.warnings = append(l.warnings, fmt.Sprintf(format, args...))
}

func (l *loader) str(name, def string) string {
	if v := strings.TrimSpace(l.env[name]); v != "" {
		return v
	}
	return def
}

// secret reads a credential from name, or from the file named by name_FILE
// (Docker and Kubernetes secrets), never both. A value is taken verbatim and
// whitespace is rejected rather than trimmed: a token with embedded spaces or
// a trailing newline is almost always a copy-paste mistake, and silently
// fixing it hides the mistake. The one exception is the single line ending
// that editors and `echo` append to a file.
func (l *loader) secret(name string) Secret {
	fileVar := name + fileSuffix
	file := strings.TrimSpace(l.env[fileVar])
	v, direct := l.env[name]
	if file != "" {
		if direct && v != "" {
			l.fail("%s and %s are mutually exclusive", name, fileVar)
			l.markBad(name)
			return Secret{}
		}
		var ok bool
		if v, ok = l.readSecretFile(fileVar, file); !ok {
			l.markBad(name)
			return Secret{}
		}
		name = fileVar
	}
	if strings.ContainsFunc(v, isSpace) {
		l.fail("%s must not contain whitespace", name)
	}
	return NewSecret(v)
}

func (l *loader) markBad(name string) {
	if l.badSecrets == nil {
		l.badSecrets = map[string]bool{}
	}
	l.badSecrets[name] = true
}

// fileError drops the path that *fs.PathError repeats.
func fileError(err error) error {
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		return pe.Err
	}
	return err
}

// readSecretFile reads a secret file. Errors name the variable and the path,
// never the content.
func (l *loader) readSecretFile(name, path string) (string, bool) {
	f, err := os.Open(path) //nolint:gosec // G304: the operator chooses the path.
	if err != nil {
		l.fail("%s: cannot read %q: %v", name, path, fileError(err))
		return "", false
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxSecretFileSize+1))
	switch {
	case err != nil:
		l.fail("%s: cannot read %q: %v", name, path, fileError(err))
		return "", false
	case len(data) > maxSecretFileSize:
		l.fail("%s: %q is larger than %d bytes", name, path, maxSecretFileSize)
		return "", false
	}
	v := strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
	if v == "" {
		l.fail("%s: %q is empty", name, path)
		return "", false
	}
	return v, true
}

func isSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\v' || r == '\f'
}

func (l *loader) boolean(name string) bool {
	raw := strings.TrimSpace(l.env[name])
	if raw == "" {
		return false
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		l.fail("%s must be a boolean (true or false), got %q", name, raw)
		return false
	}
	return v
}

func (l *loader) port(name string, def int) int {
	raw := strings.TrimSpace(l.env[name])
	if raw == "" {
		return def
	}
	p, err := strconv.Atoi(raw)
	if err != nil || p < 1 || p > 65535 {
		l.fail("%s must be an integer between 1 and 65535, got %q", name, raw)
		return def
	}
	return p
}

func (l *loader) logLevel(name string) slog.Level {
	raw := strings.ToLower(strings.TrimSpace(l.env[name]))
	switch raw {
	case "", "info":
		return slog.LevelInfo
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		l.fail("%s must be one of debug, info, warn, error, got %q", name, raw)
		return slog.LevelInfo
	}
}

// trustedProxies parses a comma-separated list of IP addresses and CIDR
// prefixes. A bare address is a single-host prefix.
func (l *loader) trustedProxies(name string) []netip.Prefix {
	raw := strings.TrimSpace(l.env[name])
	if raw == "" {
		return nil
	}
	var out []netip.Prefix
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		var prefix netip.Prefix
		if strings.Contains(item, "/") {
			p, err := netip.ParsePrefix(item)
			if err != nil {
				l.fail("%s: %q is not a valid IP address or CIDR prefix", name, item)
				continue
			}
			prefix = p.Masked()
		} else {
			a, err := netip.ParseAddr(item)
			if err != nil || a.Zone() != "" {
				l.fail("%s: %q is not a valid IP address or CIDR prefix", name, item)
				continue
			}
			a = a.Unmap()
			prefix = netip.PrefixFrom(a, a.BitLen())
		}
		if prefix.Addr().Is4In6() {
			// Peers are compared in unmapped form; a mapped prefix would never match.
			l.fail("%s: %q is an IPv4-mapped IPv6 prefix; write the IPv4 form", name, item)
			continue
		}
		if prefix.Bits() == 0 {
			l.warn("%s contains %s: every peer is trusted, so any client can choose the address that appears in logs", name, prefix)
		}
		if !slices.Contains(out, prefix) {
			out = append(out, prefix)
		}
	}
	return out
}

func prefixStrings(prefixes []netip.Prefix) []string {
	out := make([]string, len(prefixes))
	for i, p := range prefixes {
		out[i] = p.String()
	}
	return out
}

func (l *loader) validateHost(host string) {
	if net.ParseIP(host) != nil {
		return
	}
	if len(host) > maxHostnameLength || !hostnamePattern.MatchString(strings.ToLower(host)) {
		l.fail("%s must be an IP address or a hostname, got %q", envHost, host)
	}
}

func (l *loader) validateMCPPath(p string) {
	switch {
	case !strings.HasPrefix(p, "/"):
		l.fail("%s must start with '/', got %q", envPath, p)
	case p == "/":
		l.fail("%s must not be the root path", envPath)
	case strings.ContainsAny(p, "?#") || path.Clean(p) != p:
		l.fail("%s must be a clean path without query, fragment or trailing slash, got %q", envPath, p)
	case p == HealthzPath || p == ReadyzPath:
		l.fail("%s must not be %s or %s, which are reserved for health checks", envPath, HealthzPath, ReadyzPath)
	}
}

func (l *loader) validateAnalyticsHost(host string) {
	label, ok := strings.CutSuffix(host, analyticsHostSuffix)
	if !ok || len(label) > maxAnalyticsHostLabel || !labelPattern.MatchString(label) {
		l.fail("%s must be a hostname of the form <region>%s (no scheme, port or path), got %q", envAnalyticsHost, analyticsHostSuffix, host)
	}
}

// requireDistinct rejects reused credentials: the read token must not be the
// write token (reads would then run with write privileges), and the inbound
// MCP token must not be a Control D token.
func (l *loader) requireDistinct(cfg *Config) {
	if cfg.ReadToken.IsSet() && cfg.WriteToken.IsSet() && cfg.ReadToken.Equal(cfg.WriteToken) {
		l.fail("%s and %s must be different tokens", envReadToken, envWriteToken)
	}
	if !cfg.AuthToken.IsSet() {
		return
	}
	if cfg.AuthToken.Equal(cfg.ReadToken) || cfg.AuthToken.Equal(cfg.WriteToken) {
		l.fail("%s must not reuse a Control D API token", envAuthToken)
	}
}

func (l *loader) warnUnknownControlDVars() {
	var unknown []string
	for name := range l.env {
		if strings.HasPrefix(name, controldEnvPrefix) && name != envLegacyEnableWrite && !slices.Contains(knownControlDVars, name) {
			unknown = append(unknown, name)
		}
	}
	slices.Sort(unknown)
	for _, name := range unknown {
		l.warn("unknown variable %s is ignored", name)
	}
}
