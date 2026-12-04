package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kernaxis/ctrld-ai/internal/tools"
)

// readOnly marks tools that only read the Control D account. OpenWorld is
// true: every call reaches Control D.
func readOnly() *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: new(true)}
}

func addReadTool[In, Out any](s *mcp.Server, name, title, description string, h func(context.Context, In) (Out, error)) {
	mcp.AddTool(s, &mcp.Tool{Name: name, Title: title, Description: description, Annotations: readOnly()},
		func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
			out, err := h(ctx, in)
			return nil, out, err
		})
}

const pagingNote = " Lists are paginated: follow next_offset while truncated is true."

// registerReadTools adds the read-only Control D tools.
func registerReadTools(s *mcp.Server, t *tools.Service) {
	addReadTool(s, "get_account", "Account",
		"Return the type of the Control D account (personal or organization), its organization and its analytics region. Personal data such as the email address is not returned.",
		func(ctx context.Context, _ struct{}) (tools.Account, error) { return t.Account(ctx) })

	addReadTool(s, "list_profiles", "Profiles",
		"List Control D profiles (policy sets enforced by endpoints) with their IDs, per-category counts and default rule. Profile IDs and names returned here are accepted by every tool that takes a profile."+pagingNote,
		t.ListProfiles)

	addReadTool(s, "get_profile_settings", "Profile settings",
		"Return a profile's default rule, every profile option with its effective value (and whether it is the default), and the restrictions it enables.",
		t.ProfileSettings)

	addReadTool(s, "list_profile_filters", "Profile filters",
		"List a profile's native and third-party blocklist filters, enabled ones by default, with the selected strength level."+pagingNote,
		t.ListFilters)

	addReadTool(s, "list_profile_services", "Profile services",
		"List the services (apps and sites such as streaming or social networks) a profile has a rule for, with the rule's action. Use search_services to look up services the profile has no rule for."+pagingNote,
		t.ListProfileServices)

	addReadTool(s, "list_rule_folders", "Custom rule folders",
		"List a profile's custom-rule folders with their IDs, state and rule counts. Rules outside any folder belong to the root, folder 0.",
		t.ListRuleFolders)

	addReadTool(s, "list_custom_rules", "Custom rules",
		"List a profile's custom rules (hostname or wildcard patterns with block, bypass, spoof or redirect actions) across all folders, optionally filtered by folder, pattern substring, action or state."+pagingNote,
		t.ListCustomRules)

	addReadTool(s, "list_endpoints", "Endpoints",
		"List Control D endpoints (devices, routers or networks that resolve through Control D) with their enforced profiles and analytics level, optionally filtered by name or profile."+pagingNote,
		t.ListEndpoints)

	addReadTool(s, "get_endpoint", "Endpoint",
		"Return one endpoint with its resolver addresses (DoH, DoT, IPv4, IPv6) and the latest source IP addresses Control D has seen for it.",
		t.GetEndpoint)

	addReadTool(s, "search_services", "Search services",
		"Search the Control D service catalog by name or category. With a profile, each result shows that profile's rule for the service, if any. A query or a category is required."+pagingNote,
		t.SearchServices)

	addReadTool(s, "list_service_categories", "Service categories",
		"List the service catalog categories with their IDs and service counts.",
		func(ctx context.Context, _ struct{}) (tools.ListCategoriesResult, error) {
			return t.ListServiceCategories(ctx)
		})

	addReadTool(s, "list_proxies", "Redirect locations",
		"List the proxy locations Control D can redirect traffic through, optionally filtered by city or country."+pagingNote,
		t.ListProxies)
}
