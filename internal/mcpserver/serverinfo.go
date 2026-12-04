package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kernaxis/ctrld-ai/internal/config"
	"github.com/kernaxis/ctrld-ai/internal/controld/upstream"
)

// ServerInfo is the output of get_server_info.
type ServerInfo struct {
	Name      string                             `json:"name" jsonschema:"server name"`
	Version   string                             `json:"version" jsonschema:"server version"`
	BuildDate string                             `json:"build_date" jsonschema:"build timestamp"`
	Features  Features                           `json:"features" jsonschema:"capabilities enabled by this deployment"`
	Upstreams map[string]upstream.HealthSnapshot `json:"upstreams" jsonschema:"state of each Control D client, from real calls only (no probing): unknown before the first call, then ok or degraded with the last error kind"`
}

// Features reports what the operator enabled. It says nothing about the
// Control D account itself.
type Features struct {
	Write       bool `json:"write" jsonschema:"write tools may be exposed"`
	Destructive bool `json:"destructive" jsonschema:"destructive tools may be exposed"`
	Analytics   bool `json:"analytics" jsonschema:"the Analytics API client is enabled"`
	DoHVerdict  bool `json:"doh_verdict" jsonschema:"live DNS verdicts from the unofficial DoH source are enabled"`
}

func registerServerInfo(s *mcp.Server, cfg *config.Config, build BuildInfo, health map[string]func() upstream.HealthSnapshot) {
	info := ServerInfo{
		Name:      Name,
		Version:   build.Version,
		BuildDate: build.BuildDate,
		Features: Features{
			Write:       cfg.WriteEnabled,
			Destructive: cfg.DestructiveEnabled,
			Analytics:   cfg.AnalyticsEnabled,
			DoHVerdict:  cfg.DoHVerdictEnabled,
		},
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_server_info",
		Title:       "Server information",
		Description: "Return the ctrld-ai version, which capabilities this deployment enables (writes, destructive operations, analytics, DNS verdicts) and the last known state of each Control D client. Makes no call to Control D.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: new(false)},
	}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, ServerInfo, error) {
		out := info
		out.Upstreams = make(map[string]upstream.HealthSnapshot, len(health))
		for name, snap := range health {
			out.Upstreams[name] = snap()
		}
		return nil, out, nil
	})
}
