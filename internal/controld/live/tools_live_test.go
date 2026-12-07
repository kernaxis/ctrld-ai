//go:build live

package live

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kernaxis/ctrld-ai/internal/config"
	"github.com/kernaxis/ctrld-ai/internal/controld/analytics"
	"github.com/kernaxis/ctrld-ai/internal/controld/dohverdict"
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
	an, err := analytics.New(config.NewSecret(os.Getenv("CONTROLD_API_TOKEN_READ")), r, analytics.Options{UserAgent: "ctrld-ai/live-test"})
	if err != nil {
		t.Fatal(err)
	}
	doh, err := dohverdict.New(dohverdict.Options{UserAgent: "ctrld-ai/live-test"})
	if err != nil {
		t.Fatal(err)
	}
	srv := mcpserver.NewServer(&config.Config{}, mcpserver.BuildInfo{Version: "live"},
		mcpserver.Upstreams{Tools: tools.New(r, tools.Sources{Analytics: an, Verdicts: doh})}, slog.New(slog.NewTextHandler(io.Discard, nil)))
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
	for _, p := range profiles.Items {
		callTool("audit_profile", map[string]any{"profile": p.ID}, nil)
		callTool("explain_domain_policy", map[string]any{"profile": p.ID, "domain": "example.com"}, nil)
	}
	if len(profiles.Items) > 1 {
		callTool("compare_profiles", map[string]any{"profile_a": profiles.Items[0].ID, "profile_b": profiles.Items[1].ID}, nil)
	}

	callTool("get_analytics_availability", nil, nil)
	callTool("get_query_stats", nil, nil)
	callTool("get_query_stats", map[string]any{"last": "300d", "group_by": "action"}, nil)
	callTool("get_query_timeseries", map[string]any{"last": "7d", "group_by": "action"}, nil)
	callTool("get_query_trends", map[string]any{"group_by": "trigger"}, nil)
	callTool("list_query_clients", map[string]any{"limit": 500}, nil)
	callTool("search_query_log", map[string]any{"page_size": 200, "include_client_details": true}, nil)

	// Explain a domain that was really blocked, taken from the log; it is
	// never printed.
	var blocked tools.QueryLogResult
	callTool("search_query_log", map[string]any{"action": "block", "page_size": 1}, &blocked)
	if len(blocked.Records) == 1 {
		rec := blocked.Records[0]
		var e tools.Explanation
		callTool("explain_domain_policy", map[string]any{"endpoint": rec.EndpointID, "domain": rec.Domain}, &e)
		callTool("check_domain_verdict", map[string]any{"endpoint": rec.EndpointID, "domain": rec.Domain}, nil)
		t.Logf("blocked domain explained by %s; sources used: verdict=%v log=%v; %d discrepancies",
			e.ConcludedBy, e.Sources["live_verdict"].Used, e.Sources["query_log"].Used, len(e.Discrepancies))
		for _, d := range e.Discrepancies {
			// Discrepancies quote layers and actions; patterns stay hidden.
			t.Logf("discrepancy layers: %d chars", len(d))
		}
	}
	t.Logf("%d profiles, %d endpoints exercised", len(profiles.Items), endpoints.Total)
}
