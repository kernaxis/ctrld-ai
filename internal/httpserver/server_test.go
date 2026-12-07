package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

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

func newTestServer(t *testing.T, level slog.Level) (*Server, *syncBuffer) {
	t.Helper()
	var logs syncBuffer
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: level}))
	return New("127.0.0.1:0", logger, nil), &logs
}

// start serves on an ephemeral port and returns its base URL, a stop function
// and a wait function returning Serve's result (callable more than once).
func start(t *testing.T, s *Server) (string, context.CancelFunc, func() error) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan struct{})
	var serveErr error
	go func() {
		serveErr = s.Serve(ctx, ln)
		close(finished)
	}()
	wait := func() error {
		<-finished
		return serveErr
	}
	t.Cleanup(func() {
		cancel()
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
			t.Error("Serve did not return within 5s of cancellation")
		}
	})
	return "http://" + ln.Addr().String(), cancel, wait
}

func do(t *testing.T, s *Server, method, target string, header http.Header) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	for k, v := range header {
		for _, vv := range v {
			req.Header.Add(k, vv)
		}
	}
	rec := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(rec, req)
	return rec
}

func TestHealthEndpoints(t *testing.T) {
	s, _ := newTestServer(t, slog.LevelInfo)
	s.ready.Store(true)

	tests := []struct {
		method, path string
		wantStatus   int
		wantBody     string
	}{
		{http.MethodGet, "/healthz", http.StatusOK, `{"status":"ok"}`},
		{http.MethodHead, "/healthz", http.StatusOK, ""},
		{http.MethodGet, "/readyz", http.StatusOK, `{"status":"ready"}`},
		{http.MethodPost, "/healthz", http.StatusMethodNotAllowed, ""},
		{http.MethodGet, "/mcp", http.StatusNotFound, ""},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			rec := do(t, s, tt.method, tt.path, nil)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if tt.wantBody != "" {
				if got := strings.TrimSpace(rec.Body.String()); got != tt.wantBody {
					t.Errorf("body = %s, want %s", got, tt.wantBody)
				}
				if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
					t.Errorf("Content-Type = %q", ct)
				}
			}
		})
	}
}

func TestReadinessFollowsLifecycle(t *testing.T) {
	s, _ := newTestServer(t, slog.LevelInfo)
	if rec := do(t, s, http.MethodGet, "/readyz", nil); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("before start: status = %d, want 503", rec.Code)
	}

	base, stop, wait := start(t, s)
	resp, err := http.Get(base + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("while serving: status = %d, want 200", resp.StatusCode)
	}

	stop()
	if err := wait(); err != nil {
		t.Fatalf("Serve() = %v, want nil", err)
	}
	rec := do(t, s, http.MethodGet, "/readyz", nil)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "shutting_down") {
		t.Errorf("after stop: %d %s", rec.Code, rec.Body.String())
	}
}

func TestShutdownDrainsInFlightRequests(t *testing.T) {
	s, _ := newTestServer(t, slog.LevelInfo)
	entered := make(chan struct{})
	release := make(chan struct{})
	s.Handle("GET /slow", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		_, _ = io.WriteString(w, "done")
	}))
	base, stop, wait := start(t, s)

	type result struct {
		body string
		err  error
	}
	got := make(chan result, 1)
	go func() {
		resp, err := http.Get(base + "/slow")
		if err != nil {
			got <- result{err: err}
			return
		}
		defer func() { _ = resp.Body.Close() }()
		b, err := io.ReadAll(resp.Body)
		got <- result{string(b), err}
	}()

	<-entered
	stop()
	// Shutdown must wait for the in-flight handler rather than cut it.
	returned := make(chan error, 1)
	go func() { returned <- wait() }()
	select {
	case err := <-returned:
		t.Fatalf("Serve returned before the in-flight request finished: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)

	if r := <-got; r.err != nil || r.body != "done" {
		t.Fatalf("in-flight request = %q, %v", r.body, r.err)
	}
	if err := <-returned; err != nil {
		t.Fatalf("Serve() = %v", err)
	}
}

func TestShutdownTimeoutForcesClose(t *testing.T) {
	s, logs := newTestServer(t, slog.LevelInfo)
	s.shutdownTimeout = 50 * time.Millisecond
	entered := make(chan struct{})
	s.Handle("GET /stuck", http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
	}))
	base, stop, wait := start(t, s)
	go func() {
		if resp, err := http.Get(base + "/stuck"); err == nil {
			_ = resp.Body.Close()
		}
	}()
	<-entered
	stop()
	if err := wait(); err != nil {
		t.Fatalf("Serve() = %v, want nil after a forced close", err)
	}
	if !strings.Contains(logs.String(), "graceful shutdown incomplete") {
		t.Errorf("forced close not logged:\n%s", logs.String())
	}
}

func TestServeReturnsListenerErrors(t *testing.T) {
	s, _ := newTestServer(t, slog.LevelInfo)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = ln.Close()
	if err := s.Serve(context.Background(), ln); err == nil {
		t.Fatal("Serve() on a closed listener returned nil")
	}
}

func TestRequestID(t *testing.T) {
	s, logs := newTestServer(t, slog.LevelInfo)
	var seen string
	s.Handle("GET /echo", http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen = RequestIDFromContext(r.Context())
	}))

	tests := []struct {
		name     string
		incoming string
		keep     bool
	}{
		{"generated when absent", "", false},
		{"kept when valid", "abc-123_x.y:z", true},
		{"replaced when too long", strings.Repeat("a", maxRequestIDLength+1), false},
		{"replaced when unsafe", "abc def", false},
		{"replaced on log injection", "a\"}\n{\"msg\":\"forged", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := http.Header{}
			if tt.incoming != "" {
				h.Set(RequestIDHeader, tt.incoming)
			}
			rec := do(t, s, http.MethodGet, "/echo", h)
			got := rec.Header().Get(RequestIDHeader)
			if got == "" || got != seen {
				t.Fatalf("header %q, context %q: want the same non-empty ID", got, seen)
			}
			if tt.keep != (got == tt.incoming) {
				t.Errorf("ID = %q, incoming %q, keep = %v", got, tt.incoming, tt.keep)
			}
			if !tt.keep && (len(got) != 32 || !validRequestID(got)) {
				t.Errorf("generated ID %q is not 32 hex characters", got)
			}
		})
	}
	if strings.Contains(logs.String(), "forged") {
		t.Errorf("a rejected request ID reached the logs:\n%s", logs.String())
	}
}

func TestAccessLog(t *testing.T) {
	s, logs := newTestServer(t, slog.LevelInfo)
	s.Handle("GET /thing", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		_, _ = io.WriteString(w, "body")
	}))
	do(t, s, http.MethodGet, "/thing?token=secret-query", http.Header{RequestIDHeader: {"req-1"}})
	do(t, s, http.MethodGet, "/healthz", nil)

	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("want one info line (health probes are debug), got:\n%s", logs.String())
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
		t.Fatal(err)
	}
	if rec["request_id"] != "req-1" || rec["path"] != "/thing" || rec["status"] != float64(418) || rec["bytes"] != float64(4) {
		t.Errorf("access log = %v", rec)
	}
	if strings.Contains(lines[0], "secret-query") {
		t.Error("query string leaked into the access log")
	}

	s, logs = newTestServer(t, slog.LevelDebug)
	do(t, s, http.MethodGet, "/healthz", nil)
	if !strings.Contains(logs.String(), `"path":"/healthz"`) {
		t.Errorf("health probe missing at debug level:\n%s", logs.String())
	}
}

func TestStatusRecorderKeepsStreamingCapabilities(t *testing.T) {
	rec := httptest.NewRecorder()
	var w http.ResponseWriter = &statusRecorder{ResponseWriter: rec}
	if err := http.NewResponseController(w).Flush(); err != nil {
		t.Fatalf("Flush through ResponseController: %v", err)
	}
	if !rec.Flushed {
		t.Error("Flush was not forwarded")
	}
}
