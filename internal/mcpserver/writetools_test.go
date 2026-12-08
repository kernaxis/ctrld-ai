package mcpserver_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kernaxis/ctrld-ai/internal/config"
	"github.com/kernaxis/ctrld-ai/internal/controld/management"
	"github.com/kernaxis/ctrld-ai/internal/controld/upstream"
	"github.com/kernaxis/ctrld-ai/internal/mcpserver"
	"github.com/kernaxis/ctrld-ai/internal/tools"
)

const writeTokenValue = "api.write-token-value"

var (
	writeToolNames       = []string{"create_custom_rules", "update_custom_rule", "create_rule_folder", "update_rule_folder", "set_profile_filter", "set_profile_service", "set_default_rule", "set_profile_option", "create_profile", "update_profile", "create_endpoint", "update_endpoint"}
	destructiveToolNames = []string{"delete_custom_rules", "delete_rule_folder", "delete_profile", "delete_endpoint"}
)

// startWriteTools serves the tools with the real Management clients against
// the fake API, writes enabled and destructive operations as asked.
func startWriteTools(t *testing.T, destructive bool) (*mcp.ClientSession, *fakeManagement) {
	t.Helper()
	fake := &fakeManagement{status: map[string]int{}}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	opts := management.Options{BaseURL: srv.URL}
	reader, err := management.NewReader(config.NewSecret("api.read-token-value"), opts)
	if err != nil {
		t.Fatal(err)
	}
	cfg := tokenConfig()
	cfg.WriteToken = config.NewSecret(writeTokenValue)
	cfg.DestructiveEnabled = destructive
	writer, err := management.NewWriter(cfg, opts)
	if err != nil {
		t.Fatal(err)
	}
	src := tools.Sources{Writer: writer}
	if destructive {
		d, err := management.NewDestructive(cfg, writer)
		if err != nil {
			t.Fatal(err)
		}
		src.Destructive = d
	}
	endpoint, _ := startStackWith(t, cfg, mcpserver.Upstreams{
		Tools:  tools.New(reader, src),
		Health: map[string]func() upstream.HealthSnapshot{"management": reader.Health, "management_write": writer.Health},
	})
	return connect(t, endpoint, http.Header{"Authorization": {"Bearer " + token}}), fake
}

func listTools(t *testing.T, cs *mcp.ClientSession) map[string]*mcp.Tool {
	t.Helper()
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*mcp.Tool{}
	for _, tl := range list.Tools {
		got[tl.Name] = tl
	}
	return got
}

func TestWriteToolRegistration(t *testing.T) {
	ro, _ := startTools(t)
	for name := range listTools(t, ro) {
		if slices.Contains(writeToolNames, name) || slices.Contains(destructiveToolNames, name) {
			t.Errorf("read-only deployment lists %s", name)
		}
	}

	w, _ := startWriteTools(t, false)
	got := listTools(t, w)
	for _, name := range writeToolNames {
		tl, ok := got[name]
		switch {
		case !ok:
			t.Errorf("missing %s", name)
		case tl.Annotations == nil || tl.Annotations.ReadOnlyHint || tl.Annotations.DestructiveHint == nil || *tl.Annotations.DestructiveHint:
			t.Errorf("%s annotations = %+v", name, tl.Annotations)
		case !strings.Contains(tl.Description, "dry_run") || tl.InputSchema == nil:
			t.Errorf("%s lacks its write note or schema", name)
		}
	}
	for _, name := range destructiveToolNames {
		if _, ok := got[name]; ok {
			t.Errorf("%s listed without CONTROLD_ENABLE_DESTRUCTIVE", name)
		}
	}

	d, _ := startWriteTools(t, true)
	got = listTools(t, d)
	for _, name := range destructiveToolNames {
		tl, ok := got[name]
		if !ok || tl.Annotations == nil || tl.Annotations.DestructiveHint == nil || !*tl.Annotations.DestructiveHint || !strings.Contains(tl.Description, "confirmation_token") {
			t.Errorf("%s: %+v", name, tl)
		}
	}
}

func TestWriteToolsOverMCP(t *testing.T) {
	cs, fake := startWriteTools(t, true)

	// A dry run sends nothing.
	var dry tools.WriteResult[[]tools.RuleState]
	res := call(t, cs, "create_custom_rules", map[string]any{"profile": "prof0001", "patterns": []string{"new.example"}, "action": "block", "dry_run": true}, &dry)
	if res.IsError || dry.Applied || !dry.DryRun || len(fake.recordedWrites()) != 0 {
		t.Fatalf("dry run: %s %+v, writes %v", errorText(res), dry, fake.recordedWrites())
	}

	// An applied write uses the WRITE token, and a read-back that does
	// not show the change is reported, not hidden.
	var applied tools.WriteResult[[]tools.RuleState]
	res = call(t, cs, "create_custom_rules", map[string]any{"profile": "prof0001", "patterns": []string{"new.example"}, "action": "block"}, &applied)
	if res.IsError || !applied.Applied || applied.MatchesRequest == nil || *applied.MatchesRequest {
		t.Fatalf("applied: %s %+v", errorText(res), applied)
	}
	if len(fake.recordedWrites()) != 1 || fake.recordedWrites()[0] != "POST /profiles/prof0001/rules Bearer "+writeTokenValue {
		t.Fatalf("writes = %v", fake.recordedWrites())
	}

	// A deletion takes two calls.
	args := map[string]any{"profile": "prof0001", "patterns": []string{"example.com"}}
	var preview tools.DeleteResult[tools.RulesPreview]
	res = call(t, cs, "delete_custom_rules", args, &preview)
	if res.IsError || preview.Deleted || preview.ConfirmationToken == "" || len(fake.recordedWrites()) != 1 {
		t.Fatalf("preview: %s %+v", errorText(res), preview)
	}
	args["confirmation_token"] = "v1.forged.token"
	if res = call(t, cs, "delete_custom_rules", args, nil); !res.IsError || !strings.Contains(errorText(res), "confirmation") {
		t.Fatalf("forged token: %s", errorText(res))
	}
	args["confirmation_token"] = preview.ConfirmationToken
	var done tools.DeleteResult[tools.RulesPreview]
	res = call(t, cs, "delete_custom_rules", args, &done)
	if res.IsError || !done.Deleted {
		t.Fatalf("confirm: %s %+v", errorText(res), done)
	}
	if len(fake.recordedWrites()) != 2 || fake.recordedWrites()[1] != "DELETE /profiles/prof0001/rules/example.com Bearer "+writeTokenValue {
		t.Fatalf("writes = %v", fake.recordedWrites())
	}

	// A refused write is a tool error.
	fake.fail("PUT /profiles/prof0001/default", http.StatusForbidden)
	if res = call(t, cs, "set_default_rule", map[string]any{"profile": "prof0001", "action": "block"}, nil); !res.IsError {
		t.Fatalf("refused write succeeded")
	}
	if w := fake.recordedWrites(); len(w) != 3 || !strings.HasPrefix(w[2], "PUT /profiles/prof0001/default") {
		t.Fatalf("writes = %v", w)
	}
}
