package mcpserver_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kernaxis/ctrld-ai/internal/config"
	"github.com/kernaxis/ctrld-ai/internal/controld/management"
	"github.com/kernaxis/ctrld-ai/internal/controld/upstream"
	"github.com/kernaxis/ctrld-ai/internal/mcpserver"
	"github.com/kernaxis/ctrld-ai/internal/tools"
)

// fakeManagement serves the Management API from the hand-written fixtures.
type fakeManagement struct {
	mu      sync.Mutex
	methods []string
	writes  []string       // "METHOD path authorization" of every mutation
	status  map[string]int // forced status per path
}

var managementRoutes = map[string]string{
	"/users":                              "users.json",
	"/profiles":                           "profiles.json",
	"/profiles/prof0001/filters":          "filters.json",
	"/profiles/prof0001/filters/external": "filters_external.json",
	"/profiles/prof0001/services":         "services_profile.json",
	"/profiles/prof0001/groups":           "groups.json",
	"/profiles/prof0001/rules/all":        "rules_all.json",
	"/profiles/prof0001/default":          "default_set.json",
	"/profiles/prof0001/restrictions":     "restrictions_profile.json",
	"/profiles/options":                   "options.json",
	"/devices":                            "devices.json",
	"/access":                             "access_empty.json",
	"/services/categories":                "categories.json",
	"/services/categories/all":            "services_all.json",
	"/proxies":                            "proxies.json",
}

func (f *fakeManagement) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.methods = append(f.methods, r.Method)
	forced := f.status[r.URL.Path]
	if r.Method != http.MethodGet {
		forced = f.status[r.Method+" "+r.URL.Path]
		f.writes = append(f.writes, r.Method+" "+r.URL.EscapedPath()+" "+r.Header.Get("Authorization"))
	}
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodGet && forced == 0 {
		// Writes are accepted and change nothing: read-backs then show
		// the fixtures unchanged.
		_, _ = w.Write([]byte(`{"success":true,"body":[]}`))
		return
	}
	name, ok := managementRoutes[r.URL.Path]
	switch {
	case forced != 0:
		w.WriteHeader(forced)
		_, _ = w.Write([]byte(`{"success":false,"error":{"message":"forced failure","code":1}}`))
		return
	case !ok:
		name = "error_404.json"
		w.WriteHeader(http.StatusNotFound)
	}
	data, err := os.ReadFile(filepath.Join("..", "controld", "management", "testdata", name)) //nolint:gosec // G304: fixture names come from the route table
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_, _ = w.Write(data)
}

func (f *fakeManagement) recordedWrites() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.writes...)
}

// fail forces an error status on a path, or on "METHOD path" for writes.
func (f *fakeManagement) fail(path string, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status[path] = status
}

func startTools(t *testing.T) (*mcp.ClientSession, *fakeManagement) {
	t.Helper()
	return startToolsWith(t, tools.Sources{})
}

func startToolsWith(t *testing.T, src tools.Sources) (*mcp.ClientSession, *fakeManagement) {
	t.Helper()
	fake := &fakeManagement{status: map[string]int{}}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	reader, err := management.NewReader(config.NewSecret("api.read-token-value"), management.Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	endpoint, _ := startStackWith(t, tokenConfig(), mcpserver.Upstreams{
		Tools:  tools.New(reader, src),
		Health: map[string]func() upstream.HealthSnapshot{"management": reader.Health},
	})
	return connect(t, endpoint, http.Header{"Authorization": {"Bearer " + token}}), fake
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, out any) *mcp.CallToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if res.IsError || out == nil {
		return res
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		t.Fatalf("%s: decoding %s: %v", name, raw, err)
	}
	return res
}

func errorText(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestToolsAreListedReadOnly(t *testing.T) {
	cs, _ := startTools(t)
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"get_server_info", "get_account", "list_profiles", "get_profile_settings", "list_profile_filters",
		"list_profile_services", "list_rule_folders", "list_custom_rules", "list_endpoints", "get_endpoint",
		"search_services", "list_service_categories", "list_proxies",
		"explain_domain_policy", "audit_profile", "compare_profiles"}
	got := map[string]*mcp.Tool{}
	for _, tl := range list.Tools {
		got[tl.Name] = tl
	}
	if len(got) != len(want) {
		t.Errorf("%d tools, want %d", len(got), len(want))
	}
	for _, name := range want {
		tl, ok := got[name]
		switch {
		case !ok:
			t.Errorf("missing tool %s", name)
		case tl.Annotations == nil || !tl.Annotations.ReadOnlyHint || !tl.Annotations.IdempotentHint:
			t.Errorf("%s is not annotated read-only", name)
		case tl.OutputSchema == nil || tl.Description == "":
			t.Errorf("%s lacks an output schema or description", name)
		case name != "get_server_info" && (tl.Annotations.OpenWorldHint == nil || !*tl.Annotations.OpenWorldHint):
			t.Errorf("%s should be open-world", name)
		}
	}
}

func TestReadTools(t *testing.T) {
	cs, fake := startTools(t)

	var acct tools.Account
	call(t, cs, "get_account", nil, &acct)
	if acct.Type != "personal" || acct.AnalyticsRegion != "europe" {
		t.Errorf("account = %+v", acct)
	}
	if raw, _ := json.Marshal(acct); strings.Contains(string(raw), "example.org") {
		t.Error("get_account leaks the email address")
	}

	var profiles tools.Page[tools.ProfileSummary]
	call(t, cs, "list_profiles", nil, &profiles)
	if profiles.Total != 1 || profiles.Items[0].ID != "prof0001" || profiles.Items[0].DefaultRule.Label != "bypass" || profiles.Items[0].Counts.CustomRules != 12 {
		t.Errorf("profiles = %+v", profiles)
	}

	// Profiles resolve by case-insensitive name.
	var settings tools.ProfileSettings
	call(t, cs, "get_profile_settings", map[string]any{"profile": "home"}, &settings)
	opts := map[string]tools.OptionSetting{}
	for _, o := range settings.Options {
		opts[o.ID] = o
	}
	if settings.DefaultRule == nil || settings.DefaultRule.Label != "bypass" || len(settings.Restrictions) != 1 {
		t.Errorf("settings = %+v", settings)
	}
	if o := opts["ai_malware"]; o.Value != "0.7" || o.ValueLabel != "Standard" || o.IsDefault {
		t.Errorf("ai_malware = %+v", o)
	}
	if o := opts["block_attacks"]; o.Value != "1" || o.ValueLabel != "on" || o.IsDefault {
		t.Errorf("block_attacks = %+v", o)
	}
	if o := opts["ttl_blck"]; o.Value != "10" || !o.IsDefault {
		t.Errorf("ttl_blck = %+v", o)
	}
	if o := opts["ecs_subnet"]; o.Value != "" || o.ValueLabel != "" || !o.IsDefault {
		t.Errorf("ecs_subnet = %+v", o)
	}

	var filters tools.Page[tools.FilterItem]
	call(t, cs, "list_profile_filters", map[string]any{"profile": "prof0001"}, &filters)
	if filters.Total != 1 || filters.Items[0].Level != "ads_medium" || filters.Items[0].Source != "native" {
		t.Errorf("enabled filters = %+v", filters)
	}
	call(t, cs, "list_profile_filters", map[string]any{"profile": "prof0001", "include_disabled": true}, &filters)
	if filters.Total != 2 {
		t.Errorf("all filters = %+v", filters)
	}

	var svcs tools.Page[tools.ServiceItem]
	call(t, cs, "list_profile_services", map[string]any{"profile": "prof0001"}, &svcs)
	if svcs.Total != 1 || svcs.Items[0].Action == nil || svcs.Items[0].Action.Label != "bypass" {
		t.Errorf("profile services = %+v", svcs)
	}
	call(t, cs, "search_services", map[string]any{"query": "12"}, &svcs)
	if svcs.Total != 1 || svcs.Items[0].Name != "1234" {
		t.Errorf("numeric service = %+v", svcs)
	}
	call(t, cs, "search_services", map[string]any{"category": "audio", "profile": "prof0001"}, &svcs)
	if svcs.Total != 2 || svcs.Items[0].Action == nil || svcs.Items[1].Action != nil {
		t.Errorf("catalog search = %+v", svcs)
	}

	var folders tools.ListFoldersResult
	call(t, cs, "list_rule_folders", map[string]any{"profile": "prof0001"}, &folders)
	if len(folders.Folders) != 1 || folders.Folders[0].ID != 42 || !folders.Folders[0].Enabled {
		t.Errorf("folders = %+v", folders)
	}

	var rules tools.Page[tools.RuleItem]
	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{}, ""},
		{map[string]any{"action": "block"}, "example.com"},
		{map[string]any{"enabled": false}, "*.example.net"},
		{map[string]any{"folder": 42}, "*.example.net"},
		{map[string]any{"folder": 0}, "example.com"},
		{map[string]any{"search": "NET"}, "*.example.net"},
		{map[string]any{"search": "tv app"}, "*.example.net"},
	} {
		tc.args["profile"] = "prof0001"
		call(t, cs, "list_custom_rules", tc.args, &rules)
		if tc.want == "" && rules.Total != 2 || tc.want != "" && (rules.Total != 1 || rules.Items[0].Pattern != tc.want) {
			t.Errorf("rules %v = %+v", tc.args, rules)
		}
	}

	var endpoints tools.Page[tools.EndpointItem]
	call(t, cs, "list_endpoints", map[string]any{"profile": "Home"}, &endpoints)
	if endpoints.Total != 1 || endpoints.Items[0].Profile == nil || endpoints.Items[0].ParentEndpoint != "par0000001" {
		t.Errorf("endpoints = %+v", endpoints)
	}
	var ep tools.EndpointDetail
	call(t, cs, "get_endpoint", map[string]any{"endpoint": "LAPTOP"}, &ep)
	if ep.ID != "abc123def4" || ep.Resolvers.DoH == "" || ep.KnownIPs == nil {
		t.Errorf("endpoint = %+v", ep)
	}

	var cats tools.ListCategoriesResult
	call(t, cs, "list_service_categories", nil, &cats)
	if len(cats.Categories) != 1 || cats.Categories[0].Services != 25 {
		t.Errorf("categories = %+v", cats)
	}

	var proxies tools.Page[tools.ProxyItem]
	call(t, cs, "list_proxies", map[string]any{"limit": 1}, &proxies)
	if proxies.Total != 2 || proxies.Returned != 1 || !proxies.Truncated || proxies.NextOffset == nil || *proxies.NextOffset != 1 {
		t.Errorf("proxies page 1 = %+v", proxies)
	}
	var last tools.Page[tools.ProxyItem]
	call(t, cs, "list_proxies", map[string]any{"limit": 1, "offset": 1}, &last)
	if last.Returned != 1 || last.Truncated || last.NextOffset != nil {
		t.Errorf("proxies page 2 = %+v", last)
	}

	fake.mu.Lock()
	defer fake.mu.Unlock()
	for _, m := range fake.methods {
		if m != http.MethodGet {
			t.Errorf("upstream saw %s", m)
		}
	}
}

func TestToolErrors(t *testing.T) {
	cs, fake := startTools(t)
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"get_profile_settings", map[string]any{"profile": "nope"}, "list_profiles"},
		{"list_custom_rules", map[string]any{"profile": "prof0001", "action": "allow"}, "invalid argument"},
		{"list_proxies", map[string]any{"limit": 501}, "limit must be between"},
		{"list_proxies", map[string]any{"offset": -1}, "offset must not be negative"},
		{"search_services", map[string]any{}, "give a query or a category"},
		{"get_endpoint", map[string]any{"endpoint": ""}, "endpoint is required"},
	} {
		res := call(t, cs, tc.name, tc.args, nil)
		if !res.IsError || !strings.Contains(errorText(res), tc.want) {
			t.Errorf("%s %v: error=%v text=%q", tc.name, tc.args, res.IsError, errorText(res))
		}
	}

	// An upstream refusal is a tool error and shows in the health report.
	fake.fail("/devices", http.StatusUnauthorized)
	res := call(t, cs, "list_endpoints", nil, nil)
	if !res.IsError || !strings.Contains(errorText(res), "HTTP 401") || strings.Contains(errorText(res), "read-token") {
		t.Errorf("upstream error = %q", errorText(res))
	}
	var info mcpserver.ServerInfo
	call(t, cs, "get_server_info", nil, &info)
	if h := info.Upstreams["management"]; h.State != upstream.StateDegraded || h.LastError == "" || strings.Contains(h.LastError, "forced failure") {
		t.Errorf("health = %+v", h)
	}
}
