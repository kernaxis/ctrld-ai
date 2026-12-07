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

const windowNote = " Time windows take last (such as 24h or 7d) or start and end in RFC 3339; the default is the last 24 hours."

// registerDiagnosticTools adds the configuration diagnostics, and the live
// verdict and analytics tools when their sources are enabled.
func registerDiagnosticTools(s *mcp.Server, t *tools.Service) {
	addReadTool(s, "explain_domain_policy", "Explain a domain's policy",
		"Explain why a domain is blocked, bypassed or redirected for an endpoint (preferred) or a profile. Combines three sources and says which one decided: the live verdict from the Control D resolver (unofficial; performs a real DNS lookup that is not logged), the latest logged queries of the domain, and a walk of the configuration (custom rules matched with an observed model, then services, filters and the default rule). Disagreements between sources are listed.",
		t.ExplainDomain)
	addReadTool(s, "audit_profile", "Audit a profile",
		"Check a profile for disabled, duplicate or redundant custom rules, plain and wildcard rules with opposite actions, empty or disabled folders, missing protection options, and whether any endpoint enforces it. Returns findings with severity and the affected items; no score.",
		t.AuditProfile)
	addReadTool(s, "compare_profiles", "Compare two profiles",
		"Compare two profiles: default rule, enabled filters and levels, service rules, custom rules and options set. Each section lists what only one side has and what differs, at most 100 entries per list.",
		t.CompareProfiles)

	if t.HasVerdicts() {
		addReadTool(s, "check_domain_verdict", "Live DNS verdict",
			"Resolve a domain through an endpoint's Control D resolver and return the verdict: action, deciding layer (custom_rule, service, filter or default), the matching rule, service or filter, and the answers. Unofficial source: an undocumented resolver extension. The lookup is real but asks Control D not to log it.",
			t.CheckVerdict)
	}

	if !t.HasAnalytics() {
		return
	}
	addReadTool(s, "get_analytics_availability", "Analytics availability",
		"Return analytics retention (query log and statistics), the oldest queryable time, and the analytics level of each endpoint: the query log needs the full level.",
		func(ctx context.Context, _ struct{}) (tools.Availability, error) { return t.AnalyticsAvailability(ctx) })
	addReadTool(s, "search_query_log", "Search the DNS query log",
		"Search logged DNS queries (33-day retention) by endpoint, profile, client, action, deciding layer (trigger), domain, protocol or type. Returns one page, newest first by default; Control D reports no total, so follow next_page while may_have_more is true. Source addresses and resolved IPs are only returned with include_client_details."+windowNote,
		t.SearchQueryLog)
	addReadTool(s, "get_query_stats", "DNS query statistics",
		"Count DNS queries matching filters, in total or as the top groups of a dimension (group_by), for example the most blocked domains (group_by domain, action block) or the busiest clients. Statistics reach back 368 days."+windowNote,
		t.QueryStats)
	addReadTool(s, "get_query_timeseries", "DNS query time series",
		"Return DNS query counts over time, optionally split by a dimension (group_by). Control D chooses the step from the window and the number of points."+windowNote,
		t.QueryTimeseries)
	addReadTool(s, "get_query_trends", "DNS query trends",
		"Compare query counts per group (group_by) in the window with a baseline window chosen by Control D, with the relative change, to spot what grew or dropped."+windowNote,
		t.QueryTrends)
	addReadTool(s, "list_query_clients", "Clients seen by analytics",
		"List the clients (devices behind endpoints) seen by Control D analytics, optionally for one endpoint, with their OS. Host names, IP and MAC addresses are only returned with include_details."+pagingNote,
		t.ListQueryClients)
}
