// Package httpserver hosts the HTTP listener: health probes, correlation IDs,
// access logging and graceful shutdown. The MCP transport is mounted on it.
package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/kernaxis/ctrld-ai/internal/config"
)

const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 120 * time.Second
	// DefaultShutdownTimeout bounds how long in-flight requests may drain.
	DefaultShutdownTimeout = 15 * time.Second
)

// Server is the process HTTP server. There is deliberately no global write
// timeout: MCP responses can be long-lived streams, and per-request deadlines
// belong to the handlers.
type Server struct {
	logger          *slog.Logger
	mux             *http.ServeMux
	srv             *http.Server
	ready           atomic.Bool
	shutdownTimeout time.Duration
}

// New builds a server listening on addr once started. proxies may be nil,
// which trusts no forwarding header.
func New(addr string, logger *slog.Logger, proxies *ProxyResolver) *Server {
	if proxies == nil {
		proxies = NewProxyResolver(nil)
	}
	s := &Server{
		logger:          logger,
		mux:             http.NewServeMux(),
		shutdownTimeout: DefaultShutdownTimeout,
	}
	// "GET" patterns also match HEAD; other methods get 405 with Allow.
	s.mux.HandleFunc("GET "+config.HealthzPath, s.healthz)
	s.mux.HandleFunc("GET "+config.ReadyzPath, s.readyz)
	s.srv = &http.Server{
		Addr:              addr,
		Handler:           observe(logger, proxies, s.mux),
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
	return s
}

// Handle mounts a handler. It must be called before the server starts.
func (s *Server) Handle(pattern string, h http.Handler) { s.mux.Handle(pattern, h) }

// ListenAndServe listens on the configured address and serves until ctx is
// cancelled, then shuts down gracefully.
func (s *Server) ListenAndServe(ctx context.Context) error {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", s.srv.Addr)
	if err != nil {
		return err
	}
	return s.Serve(ctx, ln)
}

// Serve serves on ln until ctx is cancelled. Readiness turns 503 as soon as
// shutdown begins; in-flight requests then get up to the shutdown timeout
// before remaining connections are closed. It returns nil on a clean stop.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	s.logger.Info("http server listening", "addr", ln.Addr().String())
	s.ready.Store(true)

	errc := make(chan error, 1)
	go func() { errc <- s.srv.Serve(ln) }()

	select {
	case err := <-errc:
		s.ready.Store(false)
		return err
	case <-ctx.Done():
	}

	s.ready.Store(false)
	s.logger.Info("http server shutting down", "drain_timeout_ms", s.shutdownTimeout.Milliseconds())
	// The parent context is already cancelled; the drain needs its own budget.
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.shutdownTimeout)
	defer cancel()
	err := s.srv.Shutdown(shutdownCtx)
	if err != nil {
		s.logger.Warn("graceful shutdown incomplete, closing connections", "error", err)
		_ = s.srv.Close()
	}
	if serveErr := <-errc; !errors.Is(serveErr, http.ErrServerClosed) {
		return serveErr
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	return err
}

func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) readyz(w http.ResponseWriter, _ *http.Request) {
	if !s.ready.Load() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "shutting_down"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
