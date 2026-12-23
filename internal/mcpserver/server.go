// Package mcpserver builds the MCP server, its tools and its Streamable HTTP
// endpoint.
package mcpserver

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kernaxis/ctrld-ai/internal/config"
	"github.com/kernaxis/ctrld-ai/internal/controld/upstream"
	"github.com/kernaxis/ctrld-ai/internal/httpserver"
	"github.com/kernaxis/ctrld-ai/internal/tools"
)

// Name identifies the server in the MCP handshake.
const Name = "ctrld-ai"

// BuildInfo describes the running binary.
type BuildInfo struct {
	Version   string
	BuildDate string
}

// Upstreams are the Control D dependencies of the tools.
type Upstreams struct {
	// Tools backs the Control D tools; nil registers none of them.
	Tools *tools.Service
	// Health reports each upstream client's state, by name.
	Health map[string]func() upstream.HealthSnapshot
}

// NewServer returns the MCP server with every tool enabled by cfg.
func NewServer(cfg *config.Config, build BuildInfo, up Upstreams, logger *slog.Logger) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{
		Name:    Name,
		Title:   "Control D",
		Version: build.Version,
	}, &mcp.ServerOptions{
		Instructions: instructions(cfg),
		Logger:       sdkLogger(logger),
	})
	s.AddReceivingMiddleware(callLogger(logger))
	registerServerInfo(s, cfg, build, up.Health)
	if up.Tools != nil {
		registerReadTools(s, up.Tools)
		registerDiagnosticTools(s, up.Tools)
		registerWriteTools(s, up.Tools, logger)
	}
	return s
}

func instructions(cfg *config.Config) string {
	text := "Tools for inspecting a Control D account. Call get_server_info to see which capabilities this deployment enables."
	if cfg.WriteEnabled {
		text = "Tools for inspecting and changing a Control D account. Call get_server_info to see which capabilities this deployment enables." +
			" Changes apply to live DNS filtering immediately: read the current state first, prefer dry_run when unsure, and confirm significant changes with the user." +
			" Deletions take two calls: a preview with a confirmation token, then the deletion."
	}
	return text
}

// NewHandler returns the MCP endpoint, wrapped by cross-origin protection and
// authn (outermost first: cross-origin, authentication, MCP).
//
// The transport is stateless: every request is self-contained, so the server
// can be scaled or restarted without losing sessions. The cost is that no
// server-to-client request (elicitation, sampling) is possible; tools must
// not depend on them.
//
// The SDK's localhost Host-header check is disabled: it rejects a reverse
// proxy on the same host that forwards to a loopback listener with its public
// Host, which is the expected deployment. See docs/security.md.
func NewHandler(s *mcp.Server, authn func(http.Handler) http.Handler, logger *slog.Logger) http.Handler {
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{
		Stateless: true,
		// Plain JSON responses: nothing is streamed in stateless mode, and it
		// spares reverse proxies any SSE buffering configuration.
		JSONResponse:               true,
		DisableLocalhostProtection: true,
		Logger:                     sdkLogger(logger),
	})
	return http.NewCrossOriginProtection().Handler(authn(h))
}

// callLogger writes one log line per MCP request. Tool arguments are never
// logged: they can carry domains, addresses or other account data.
func callLogger(logger *slog.Logger) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			start := time.Now()
			res, err := next(ctx, method, req)

			attrs := []slog.Attr{
				slog.String("method", method),
				slog.String("request_id", httpserver.RequestIDFromContext(ctx)),
				httpserver.ClientIPAttr(httpserver.ClientIPFromContext(ctx)),
				slog.Float64("duration_ms", float64(time.Since(start).Microseconds())/1000),
			}
			level := slog.LevelDebug
			if p, ok := req.GetParams().(*mcp.CallToolParamsRaw); ok {
				level = slog.LevelInfo
				attrs = append(attrs, slog.String("tool", p.Name))
				if r, ok := req.(*mcp.CallToolRequest); ok {
					attrs = append(attrs, slog.String("protocol", r.ProtocolVersion()))
				}
			}
			switch {
			case err != nil:
				level = slog.LevelWarn
				attrs = append(attrs, slog.String("outcome", "protocol_error"), slog.String("error", err.Error()))
			case isToolError(res):
				level = slog.LevelWarn
				attrs = append(attrs, slog.String("outcome", "tool_error"))
			case needsInput(res):
				attrs = append(attrs, slog.String("outcome", "input_required"))
			default:
				attrs = append(attrs, slog.String("outcome", "ok"))
			}
			logger.LogAttrs(ctx, level, "mcp request", attrs...)
			return res, err
		}
	}
}

func isToolError(res mcp.Result) bool {
	r, ok := res.(*mcp.CallToolResult)
	return ok && r != nil && r.IsError
}

// needsInput reports an input-required tool result. NeedsInput cannot be
// used here: the SDK sets the result type after the middlewares run.
func needsInput(res mcp.Result) bool {
	r, ok := res.(*mcp.CallToolResult)
	return ok && r != nil && (r.InputRequests != nil || r.RequestState != "")
}
