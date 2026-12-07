package mcpserver_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kernaxis/ctrld-ai/internal/controld/analytics"
	"github.com/kernaxis/ctrld-ai/internal/controld/dohverdict"
	"github.com/kernaxis/ctrld-ai/internal/controld/upstream"
	"github.com/kernaxis/ctrld-ai/internal/tools"
)

// fakeAnalytics records requests and returns canned data.
type fakeAnalytics struct {
	mu      sync.Mutex
	queries []analytics.Query
	lastReq analytics.ActivityPageRequest
	group   string
	window  analytics.Window
	filters analytics.Filters
	err     error
}

func (f *fakeAnalytics) record(group string, w analytics.Window, fl analytics.Filters) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.group, f.window, f.filters = group, w, fl
}

func (f *fakeAnalytics) DataAvailability(context.Context) (*analytics.DataAvailability, error) {
	return &analytics.DataAvailability{QueryCutoffDate: "2026-11-01T00:00:00Z", Retentions: []analytics.Retention{{DataScope: "raw_queries", RetentionDays: 33}}}, nil
}

func (f *fakeAnalytics) ActivityLog(_ context.Context, r analytics.ActivityPageRequest) (*analytics.ActivityPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastReq = r
	if f.err != nil {
		return nil, f.err
	}
	return &analytics.ActivityPage{Queries: f.queries, MayHaveMore: len(f.queries) >= r.PageSize}, nil
}

func (f *fakeAnalytics) Count(_ context.Context, w analytics.Window, fl analytics.Filters) (*analytics.Count, error) {
	f.record("", w, fl)
	return &analytics.Count{Count: 42}, nil
}

func (f *fakeAnalytics) CountBy(_ context.Context, g string, w analytics.Window, fl analytics.Filters, _ int) (*analytics.GroupCounts, error) {
	f.record(g, w, fl)
	return &analytics.GroupCounts{Counts: []analytics.GroupCount{{Value: "0", Count: 7}, {Value: "1", Count: 3}}}, nil
}

func (f *fakeAnalytics) Timeseries(_ context.Context, w analytics.Window, fl analytics.Filters, _ int) (*analytics.Timeseries, error) {
	f.record("", w, fl)
	return &analytics.Timeseries{Points: []analytics.Point{{Time: "2026-12-01T00:00:00Z", Count: 5}}}, nil
}

func (f *fakeAnalytics) TimeseriesBy(_ context.Context, g string, w analytics.Window, fl analytics.Filters, _ int) (*analytics.GroupedTimeseries, error) {
	f.record(g, w, fl)
	return &analytics.GroupedTimeseries{Points: []analytics.GroupedPoint{{Time: "2026-12-01T00:00:00Z", Counts: map[string]upstream.FlexInt{"0": 2, "1": 3}}}}, nil
}

func (f *fakeAnalytics) Trend(_ context.Context, g string, w analytics.Window, fl analytics.Filters, _ int) (*analytics.Trend, error) {
	f.record(g, w, fl)
	return &analytics.Trend{Groups: []analytics.TrendGroup{{Group: "a.example", Current: 15, Baseline: 10}, {Group: "new.example", Current: 4}},
		BaselineStartTime: "2026-11-29T00:00:00Z", BaselineEndTime: "2026-11-30T00:00:00Z"}, nil
}

func (f *fakeAnalytics) Clients(context.Context) (map[string]analytics.EndpointClients, error) {
	return map[string]analytics.EndpointClients{"abc123def4": {Clients: map[string]json.RawMessage{
		"phone": []byte(`{"os":"Android","ip":"192.0.2.10","mac":"00:00:5e:00:53:01"}`),
	}}}, nil
}

// fakeDoH returns a fixed verdict.
type fakeDoH struct {
	v   *dohverdict.Verdict
	err error
}

func (f fakeDoH) Lookup(_ context.Context, endpointID, name, qtype string) (*dohverdict.Verdict, error) {
	if f.err != nil {
		return nil, f.err
	}
	v := *f.v
	v.EndpointID, v.Name, v.Type = endpointID, name, "A"
	return &v, nil
}

func blockVerdict(layer, match string) *dohverdict.Verdict {
	zero := 0
	return &dohverdict.Verdict{Label: dohverdict.Label, Matched: true, Action: &zero, Layer: layer, Match: match, ProfileID: "prof0001"}
}

func loggedBlock(trigger, value string) []analytics.Query {
	return []analytics.Query{{Timestamp: "2026-12-06T10:00:00.000Z", Question: "a.example.com", RRType: "A", Action: 0,
		Trigger: trigger, TriggerValue: value, EndpointID: "abc123def4", ProfileID: "prof0001", SourceIP: "192.0.2.10"}}
}

func TestConditionalRegistration(t *testing.T) {
	cs, _ := startToolsWith(t, tools.Sources{Analytics: &fakeAnalytics{}, Verdicts: fakeDoH{v: blockVerdict("rules", "example.com")}})
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tl := range list.Tools {
		names[tl.Name] = true
	}
	for _, n := range []string{"check_domain_verdict", "get_analytics_availability", "search_query_log", "get_query_stats",
		"get_query_timeseries", "get_query_trends", "list_query_clients"} {
		if !names[n] {
			t.Errorf("missing %s", n)
		}
	}
	if len(names) != 23 {
		t.Errorf("%d tools, want 23", len(names))
	}
}

func TestExplainDomainPolicy(t *testing.T) {
	type tc struct {
		name        string
		src         func() tools.Sources
		args        map[string]any
		by          string
		action      string
		layer       string
		discrepancy string
		unused      string
	}
	for _, c := range []tc{
		{"all agree", func() tools.Sources {
			return tools.Sources{Analytics: &fakeAnalytics{queries: loggedBlock("custom", "example.com")}, Verdicts: fakeDoH{v: blockVerdict("rules", "example.com")}}
		}, map[string]any{"endpoint": "Laptop", "domain": "A.Example.com."}, "live_verdict", "block", "custom_rule", "", ""},
		{"verdict contradicts the model", func() tools.Sources {
			return tools.Sources{Verdicts: fakeDoH{v: blockVerdict("bl", "ads")}}
		}, map[string]any{"endpoint": "abc123def4", "domain": "a.example.com"}, "live_verdict", "block", "filter", "configuration_model says block by custom_rule", "query_log"},
		{"verdict fails, log decides", func() tools.Sources {
			return tools.Sources{Analytics: &fakeAnalytics{queries: loggedBlock("custom", "example.com")}, Verdicts: fakeDoH{err: errors.New("doh down")}}
		}, map[string]any{"endpoint": "Laptop", "domain": "a.example.com"}, "query_log", "block", "custom_rule", "", "live_verdict"},
		{"configuration only", func() tools.Sources { return tools.Sources{} },
			map[string]any{"profile": "home", "domain": "a.example.com"}, "configuration_model", "block", "custom_rule", "", "live_verdict"},
		{"undetermined", func() tools.Sources { return tools.Sources{} },
			map[string]any{"profile": "home", "domain": "x.example.org"}, "none", "", "", "", "query_log"},
	} {
		t.Run(c.name, func(t *testing.T) {
			cs, _ := startToolsWith(t, c.src())
			var e tools.Explanation
			res := call(t, cs, "explain_domain_policy", c.args, &e)
			if res.IsError {
				t.Fatalf("error: %s", errorText(res))
			}
			if e.ConcludedBy != c.by || (c.action != "" && (e.Conclusion == nil || e.Conclusion.Action != c.action || e.Conclusion.Layer != c.layer)) {
				t.Errorf("concluded by %s: %+v", e.ConcludedBy, e.Conclusion)
			}
			if c.discrepancy == "" && len(e.Discrepancies) > 0 || c.discrepancy != "" && (len(e.Discrepancies) != 1 || !strings.Contains(e.Discrepancies[0], c.discrepancy)) {
				t.Errorf("discrepancies = %q", e.Discrepancies)
			}
			if c.unused != "" && (e.Sources[c.unused].Used || e.Sources[c.unused].Reason == "") {
				t.Errorf("source %s = %+v", c.unused, e.Sources[c.unused])
			}
			if !e.Sources["configuration"].Used || len(e.Configuration.Notes) == 0 {
				t.Errorf("configuration = %+v", e.Configuration)
			}
			if c.name == "undetermined" && (e.Configuration.Determined || e.Configuration.Fallback == nil || e.Configuration.Fallback.Action != "bypass") {
				t.Errorf("undetermined configuration = %+v", e.Configuration)
			}
		})
	}
}

func TestExplainByProfileUsesSoleEnforcer(t *testing.T) {
	cs, _ := startToolsWith(t, tools.Sources{Verdicts: fakeDoH{v: blockVerdict("rules", "example.com")}})
	var e tools.Explanation
	call(t, cs, "explain_domain_policy", map[string]any{"profile": "prof0001", "domain": "a.example.com"}, &e)
	if e.LiveVerdict == nil || e.LiveVerdict.Endpoint.ID != "abc123def4" || e.ConcludedBy != "live_verdict" {
		t.Errorf("explanation = %+v", e)
	}
	for _, args := range []map[string]any{
		{"domain": "a.example.com"},
		{"profile": "prof0001", "endpoint": "Laptop", "domain": "a.example.com"},
		{"profile": "prof0001", "domain": "exämple.com"},
		{"profile": "prof0001", "domain": "a.example.com", "evidence_window": "40d"},
	} {
		if res := call(t, cs, "explain_domain_policy", args, nil); !res.IsError {
			t.Errorf("%v accepted", args)
		}
	}
}

func TestAuditAndCompare(t *testing.T) {
	cs, _ := startTools(t)
	var a tools.AuditResult
	call(t, cs, "audit_profile", map[string]any{"profile": "Home"}, &a)
	ids := map[string]bool{}
	for _, f := range a.Findings {
		ids[f.ID] = true
	}
	if !ids["disabled_rules"] || ids["unenforced_profile"] || ids["protection_options_off"] {
		t.Errorf("findings = %+v", a.Findings)
	}
	var c tools.Comparison
	call(t, cs, "compare_profiles", map[string]any{"profile_a": "Home", "profile_b": "prof0001"}, &c)
	if c.CustomRules.Total != 0 || c.CustomRules.Same != 2 || c.Filters.Same != 1 || c.Options.Same != 2 {
		t.Errorf("self comparison = %+v", c)
	}
}

func TestAnalyticsTools(t *testing.T) {
	an := &fakeAnalytics{queries: loggedBlock("custom", "example.com")}
	cs, _ := startToolsWith(t, tools.Sources{Analytics: an})

	var log tools.QueryLogResult
	call(t, cs, "search_query_log", map[string]any{"endpoint": "Laptop", "action": "block", "domain": "A.example.com", "page_size": 1}, &log)
	an.mu.Lock()
	req := an.lastReq
	an.mu.Unlock()
	if len(req.Filters.EndpointIDs) != 1 || req.Filters.EndpointIDs[0] != "abc123def4" || req.Filters.Actions[0] != 0 ||
		req.Filters.Questions[0] != "a.example.com" || req.SortOrder != "desc" || req.Window.End.Sub(req.Window.Start) != 24*time.Hour {
		t.Errorf("request = %+v", req)
	}
	if len(log.Records) != 1 || log.Records[0].Details != nil || !log.MayHaveMore || log.NextPage == nil || *log.NextPage != 1 {
		t.Errorf("log = %+v", log)
	}
	call(t, cs, "search_query_log", map[string]any{"include_client_details": true, "domain": "example", "domain_match": "endsWith"}, &log)
	an.mu.Lock()
	req = an.lastReq
	an.mu.Unlock()
	if log.Records[0].Details == nil || log.Records[0].Details.SourceIP != "192.0.2.10" || req.Filters.SearchQuestionMode != "endsWith" ||
		req.PageSize != 50 || log.PageSize != 50 {
		t.Errorf("details = %+v, filters = %+v", log.Records[0].Details, req.Filters)
	}

	var stats tools.StatsResult
	call(t, cs, "get_query_stats", map[string]any{"group_by": "action", "last": "7d"}, &stats)
	if an.group != "action" || len(stats.Groups) != 2 || stats.Groups[0].Label != "block" {
		t.Errorf("stats = %+v", stats)
	}
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -2)
	call(t, cs, "get_query_stats", map[string]any{"group_by": "domain", "start": day.Format(time.RFC3339), "end": day.Add(24 * time.Hour).Format(time.RFC3339)}, &stats)
	if an.group != "question" || !an.window.Start.Equal(day) {
		t.Errorf("group %s window %+v", an.group, an.window)
	}
	var total tools.StatsResult
	call(t, cs, "get_query_stats", map[string]any{"last": "300d"}, &total)
	if total.Total == nil || *total.Total != 42 {
		t.Errorf("total = %+v", total)
	}

	var trend tools.TrendResult
	call(t, cs, "get_query_trends", map[string]any{"group_by": "domain"}, &trend)
	if len(trend.Groups) != 2 || trend.Groups[0].ChangePercent == nil || *trend.Groups[0].ChangePercent != 50 || trend.Groups[1].ChangePercent != nil {
		t.Errorf("trend = %+v", trend)
	}

	var ts tools.TimeseriesResult
	call(t, cs, "get_query_timeseries", nil, &ts)
	if len(ts.Points) != 1 || ts.Points[0].Count == nil {
		t.Errorf("timeseries = %+v", ts)
	}

	var clients tools.Page[tools.ClientItem]
	call(t, cs, "list_query_clients", map[string]any{"endpoint": "Laptop"}, &clients)
	if clients.Total != 1 || clients.Items[0].OS != "Android" || clients.Items[0].Details != nil {
		t.Errorf("clients = %+v", clients)
	}
	call(t, cs, "list_query_clients", map[string]any{"include_details": true}, &clients)
	if clients.Items[0].Details["mac"] == nil {
		t.Errorf("client details = %+v", clients.Items[0])
	}

	var av tools.Availability
	call(t, cs, "get_analytics_availability", nil, &av)
	if len(av.Endpoints) != 1 || av.Endpoints[0].Label != "full" || av.Retention[0].Days != 33 {
		t.Errorf("availability = %+v", av)
	}

	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"search_query_log", map[string]any{"last": "40d"}, "33-day"},
		{"search_query_log", map[string]any{"last": "1h", "start": "2026-12-01T00:00:00Z"}, "either last"},
		{"search_query_log", map[string]any{"page_size": 201}, "page_size"},
		{"search_query_log", map[string]any{"trigger": "magic"}, "trigger must be one of"},
		{"search_query_log", map[string]any{"domain_match": "apex"}, "domain_match needs domain"},
		{"get_query_stats", map[string]any{"group_by": "country"}, "group_by must be one of"},
		{"get_query_stats", map[string]any{"start": time.Now().Add(-time.Hour).Format(time.RFC3339), "end": time.Now().Add(-2 * time.Hour).Format(time.RFC3339)}, "before end"},
		{"get_query_trends", map[string]any{}, "group_by"},
	} {
		res := call(t, cs, tc.name, tc.args, nil)
		if !res.IsError || !strings.Contains(errorText(res), tc.want) {
			t.Errorf("%s %v: %q", tc.name, tc.args, errorText(res))
		}
	}
}
