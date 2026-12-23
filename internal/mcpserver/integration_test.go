package mcpserver_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kernaxis/ctrld-ai/internal/auth"
	"github.com/kernaxis/ctrld-ai/internal/config"
	"github.com/kernaxis/ctrld-ai/internal/controld/upstream"
	"github.com/kernaxis/ctrld-ai/internal/httpserver"
	"github.com/kernaxis/ctrld-ai/internal/mcpserver"
)

const token = "inbound-token-0123456789abcdefghijkl"

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// startStack runs the real HTTP server with the MCP endpoint mounted, the way
// main assembles it, and returns the endpoint URL and the captured logs.
func startStack(t *testing.T, cfg *config.Config) (string, *syncBuffer) {
	t.Helper()
	return startStackWith(t, cfg, mcpserver.Upstreams{})
}

func startStackWith(t *testing.T, cfg *config.Config, up mcpserver.Upstreams) (string, *syncBuffer) {
	t.Helper()
	logs := &syncBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	authn, err := auth.Middleware(cfg, logger)
	if err != nil {
		t.Fatal(err)
	}
	srv := httpserver.New("127.0.0.1:0", logger, httpserver.NewProxyResolver(cfg.TrustedProxies))
	srv.Handle(cfg.MCPPath, mcpserver.NewHandler(
		mcpserver.NewServer(cfg, mcpserver.BuildInfo{Version: "test", BuildDate: "today"}, up, logger), authn, logger))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = srv.Serve(ctx, ln)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return "http://" + ln.Addr().String() + cfg.MCPPath, logs
}

func tokenConfig() *config.Config {
	return &config.Config{
		MCPPath:           "/mcp",
		AuthMode:          config.AuthModeToken,
		AuthToken:         config.NewSecret(token),
		WriteEnabled:      true,
		AnalyticsEnabled:  true,
		DoHVerdictEnabled: true,
		TrustedProxies:    []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")},
	}
}

type headerTransport struct {
	header http.Header
	base   http.RoundTripper
}

func (h headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for k, vs := range h.header {
		r.Header[k] = vs
	}
	return h.base.RoundTrip(r)
}

func connect(t *testing.T, endpoint string, header http.Header) *mcp.ClientSession {
	t.Helper()
	return connectWith(t, endpoint, header, nil)
}

func connectWith(t *testing.T, endpoint string, header http.Header, opts *mcp.ClientOptions) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, opts)
	transport := &mcp.StreamableClientTransport{
		Endpoint:             endpoint,
		HTTPClient:           &http.Client{Transport: headerTransport{header, http.DefaultTransport}},
		MaxRetries:           -1,
		DisableStandaloneSSE: true,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cs, err := client.Connect(ctx, transport, nil)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func TestMCPEndToEnd(t *testing.T) {
	endpoint, logs := startStack(t, tokenConfig())
	cs := connect(t, endpoint, http.Header{
		"Authorization":   {"Bearer " + token},
		"X-Forwarded-For": {"198.51.100.7"},
		"X-Request-Id":    {"e2e-1"},
	})
	ctx := context.Background()

	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(tools.Tools) != 1 || tools.Tools[0].Name != "get_server_info" || !tools.Tools[0].Annotations.ReadOnlyHint {
		t.Fatalf("tools = %+v", tools.Tools)
	}

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "get_server_info"})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if res.IsError {
		t.Fatalf("tool error: %+v", res.Content)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var info mcpserver.ServerInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		t.Fatal(err)
	}
	want := mcpserver.ServerInfo{Name: "ctrld-ai", Version: "test", BuildDate: "today",
		Features:  mcpserver.Features{Write: true, Analytics: true, DoHVerdict: true},
		Upstreams: map[string]upstream.HealthSnapshot{}}
	if !reflect.DeepEqual(info, want) {
		t.Errorf("server info = %+v, want %+v", info, want)
	}

	// The MCP call log carries the HTTP correlation ID and the client
	// resolved through the trusted proxy.
	var callLine string
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, `"msg":"mcp request"`) && strings.Contains(line, `"tool":"get_server_info"`) {
			callLine = line
		}
	}
	if callLine == "" {
		t.Fatalf("no tool call log line:\n%s", logs.String())
	}
	for _, want := range []string{`"request_id":"e2e-1"`, `"client_ip":"198.51.100.7"`, `"outcome":"ok"`, `"level":"INFO"`} {
		if !strings.Contains(callLine, want) {
			t.Errorf("call log %s misses %s", callLine, want)
		}
	}
	if strings.Contains(logs.String(), token) {
		t.Error("the inbound token reached the logs")
	}
}

func TestMCPAuthNoneMode(t *testing.T) {
	cfg := tokenConfig()
	cfg.AuthMode, cfg.AuthToken = config.AuthModeNone, config.Secret{}
	endpoint, _ := startStack(t, cfg)
	cs := connect(t, endpoint, nil)
	if _, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_server_info"}); err != nil {
		t.Fatalf("CallTool without credentials in none mode: %v", err)
	}
}

const initializeBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"raw","version":"1"}}}`

type response struct {
	StatusCode int
	Header     http.Header
	Body       string
}

// post sends a raw JSON-RPC request and returns the fully read response.
func post(t *testing.T, endpoint string, body io.Reader, header http.Header) response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, endpoint, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response{resp.StatusCode, resp.Header, string(b)}
}

func TestMCPHTTPContract(t *testing.T) {
	endpoint, logs := startStack(t, tokenConfig())
	bearer := http.Header{"Authorization": {"Bearer " + token}}

	t.Run("anonymous request is challenged", func(t *testing.T) {
		resp := post(t, endpoint, strings.NewReader(initializeBody), nil)
		if resp.StatusCode != http.StatusUnauthorized || !strings.HasPrefix(resp.Header.Get("WWW-Authenticate"), "Bearer") {
			t.Errorf("status %d, challenge %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
		}
	})
	t.Run("wrong token is rejected and logged with the client", func(t *testing.T) {
		resp := post(t, endpoint, strings.NewReader(initializeBody), http.Header{
			"Authorization": {"Bearer not-the-token"}, "X-Forwarded-For": {"198.51.100.9"},
		})
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("status %d", resp.StatusCode)
		}
		if !strings.Contains(logs.String(), `"msg":"authentication rejected"`) || !strings.Contains(logs.String(), `"client_ip":"198.51.100.9"`) {
			t.Errorf("rejection not logged with the resolved client:\n%s", logs.String())
		}
	})
	t.Run("valid token initializes", func(t *testing.T) {
		resp := post(t, endpoint, strings.NewReader(initializeBody), bearer)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status %d: %s", resp.StatusCode, resp.Body)
		}
		if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Errorf("Content-Type = %q, want JSON responses", ct)
		}
		if resp.Header.Get("Mcp-Session-Id") != "" {
			t.Error("stateless server returned a session ID")
		}
	})
	t.Run("public Host through a loopback listener is accepted", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(initializeBody))
		req.Host = "mcp.example.com"
		req.Header = http.Header{
			"Authorization": {"Bearer " + token}, "Content-Type": {"application/json"},
			"Accept": {"application/json, text/event-stream"},
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("status %d, want 200 (localhost Host check must be off)", resp.StatusCode)
		}
	})
	t.Run("cross-site browser request is refused", func(t *testing.T) {
		h := bearer.Clone()
		h.Set("Sec-Fetch-Site", "cross-site")
		if resp := post(t, endpoint, strings.NewReader(initializeBody), h); resp.StatusCode != http.StatusForbidden {
			t.Errorf("status %d, want 403", resp.StatusCode)
		}
	})
	t.Run("oversized body is refused", func(t *testing.T) {
		big := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"pad":"` + strings.Repeat("a", mcp.DefaultMaxRequestBodyBytes) + `"}}`
		if resp := post(t, endpoint, strings.NewReader(big), bearer); resp.StatusCode != http.StatusRequestEntityTooLarge {
			t.Errorf("status %d, want 413", resp.StatusCode)
		}
	})
	t.Run("GET is not served in stateless mode", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodGet, endpoint, nil)
		req.Header = http.Header{"Authorization": {"Bearer " + token}, "Accept": {"text/event-stream"}}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("status %d, want 405", resp.StatusCode)
		}
	})
}
