//go:build live

package live

import (
	"encoding/json"
	"io"
	"log/slog"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kernaxis/ctrld-ai/internal/config"
	"github.com/kernaxis/ctrld-ai/internal/mcpserver"
	"github.com/kernaxis/ctrld-ai/internal/tools"
)

// maxToolOutput bounds what one tool call may hand to a model.
const maxToolOutput = 100 << 10

// TestToolsLive calls every read-only tool through an in-memory MCP session.
// It checks for errors and output size only.
func TestToolsLive(t *testing.T) {
	r := reader(t)
	c := ctx(t)
	srv := mcpserver.NewServer(&config.Config{}, mcpserver.BuildInfo{Version: "live"},
		mcpserver.Upstreams{Tools: tools.New(r)}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	st, ct := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(c, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ss.Close() }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "live"}, nil).Connect(c, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()

	callTool := func(name string, args map[string]any, out any) {
		t.Helper()
		res, err := cs.CallTool(c, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if res.IsError {
			t.Errorf("%s returned a tool error: %v", name, res.Content[0].(*mcp.TextContent).Text)
			return
		}
		raw, _ := json.Marshal(res.StructuredContent)
		if len(raw) > maxToolOutput {
			t.Errorf("%s returned %d bytes", name, len(raw))
		}
		if out != nil {
			if err := json.Unmarshal(raw, out); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
	}

	var profiles tools.Page[tools.ProfileSummary]
	callTool("get_account", nil, nil)
	callTool("list_profiles", nil, &profiles)
	callTool("list_service_categories", nil, nil)
	callTool("list_proxies", map[string]any{"limit": 500}, nil)
	callTool("search_services", map[string]any{"query": "e", "limit": 500}, nil)
	for _, p := range profiles.Items {
		args := map[string]any{"profile": p.ID}
		callTool("get_profile_settings", args, nil)
		callTool("list_profile_filters", map[string]any{"profile": p.ID, "include_disabled": true}, nil)
		callTool("list_profile_services", args, nil)
		callTool("list_rule_folders", args, nil)
		callTool("list_custom_rules", map[string]any{"profile": p.ID, "limit": 500}, nil)
		callTool("list_endpoints", args, nil)
	}
	var endpoints tools.Page[tools.EndpointItem]
	callTool("list_endpoints", nil, &endpoints)
	if len(endpoints.Items) > 0 {
		callTool("get_endpoint", map[string]any{"endpoint": endpoints.Items[0].ID}, nil)
	}
	t.Logf("%d profiles, %d endpoints exercised", len(profiles.Items), endpoints.Total)
}
