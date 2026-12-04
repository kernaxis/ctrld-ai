package httpserver

import (
	"log/slog"
	"net/http"
	"net/netip"
	"time"

	"github.com/kernaxis/ctrld-ai/internal/config"
)

// statusRecorder captures the response status and size for the access log.
// It forwards Flush and exposes Unwrap so that streaming handlers (the MCP
// transport) keep working through http.ResponseController.
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(p)
	r.bytes += int64(n)
	return n, err
}

func (r *statusRecorder) Flush() {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// observe assigns the correlation ID, resolves the client address and writes
// one access log line per request. Only the path is logged: query strings may
// carry user data.
func observe(logger *slog.Logger, proxies *ProxyResolver, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := requestID(r)
		clientIP := proxies.ClientIP(r)
		w.Header().Set(RequestIDHeader, id)
		rec := &statusRecorder{ResponseWriter: w}

		ctx := withClientIP(withRequestID(r.Context(), id), clientIP)
		next.ServeHTTP(rec, r.WithContext(ctx))

		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		// Probes run every few seconds; keep them out of the default log level.
		level := slog.LevelInfo
		if r.URL.Path == config.HealthzPath || r.URL.Path == config.ReadyzPath {
			level = slog.LevelDebug
		}
		logger.LogAttrs(r.Context(), level, "http request",
			slog.String("request_id", id),
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.Int("status", status),
			slog.Int64("bytes", rec.bytes),
			slog.Float64("duration_ms", float64(time.Since(start).Microseconds())/1000),
			ClientIPAttr(clientIP),
			slog.String("peer_addr", r.RemoteAddr),
		)
	})
}

// ClientIPAttr renders a resolved client address for logs. Every log line that
// carries a client address must use it, never r.RemoteAddr directly, so that
// trusted proxies are not mistaken for clients.
func ClientIPAttr(a netip.Addr) slog.Attr {
	if !a.IsValid() {
		return slog.String("client_ip", "unknown")
	}
	return slog.String("client_ip", a.String())
}
