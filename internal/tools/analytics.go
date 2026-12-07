package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/kernaxis/ctrld-ai/internal/controld/analytics"
)

// ErrAnalyticsDisabled is returned when the deployment disables Analytics.
var ErrAnalyticsDisabled = fmt.Errorf("analytics is disabled on this server")

// Analytics action codes differ from Management ones at 2 and 3, but carry
// the same meaning: redirected by IP (spoof) and by location (redirect).
var analyticsActions = map[string]int{"failed": -1, "block": 0, "bypass": 1, "spoof": 2, "redirect": 3}

func analyticsActionLabel(code int) string {
	for l, c := range analyticsActions {
		if c == code {
			return l
		}
	}
	return fmt.Sprintf("unknown(%d)", code)
}

// groupDimensions maps exposed group_by names to Analytics dimensions. The
// list was checked live: other dimensions are rejected with 400.
var groupDimensions = map[string]string{
	"action":        "action",
	"trigger":       "trigger",
	"trigger_value": "triggerValue",
	"domain":        "question",
	"protocol":      "protocol",
	"status_code":   "statusCode",
	"rr_type":       "rrType",
	"endpoint":      "endpointId",
	"client":        "clientId",
	"profile":       "profileId",
	"spoof_target":  "spoofTarget",
	"src_asn":       "srcAsn",
	"dst_asn":       "dstAsn",
}

func groupNames() string {
	names := make([]string, 0, len(groupDimensions))
	for n := range groupDimensions {
		names = append(names, n)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

func dimension(groupBy string, required bool) (string, error) {
	if groupBy == "" {
		if required {
			return "", fmt.Errorf("%w: group_by is required (%s)", ErrInvalidArgument, groupNames())
		}
		return "", nil
	}
	d, ok := groupDimensions[groupBy]
	if !ok {
		return "", fmt.Errorf("%w: group_by must be one of %s", ErrInvalidArgument, groupNames())
	}
	return d, nil
}

var (
	triggers    = []string{"default", "grule", "filter", "service", "custom", "rebind"}
	protocols   = []string{"legacy", "doh", "dot", "doh3", "doq"}
	domainModes = []string{"exact", "includes", "startsWith", "endsWith", "excludes", "apex"}
)

// QueryFilters narrow analytics. Empty fields do not filter.
type QueryFilters struct {
	Endpoint     string `json:"endpoint,omitempty" jsonschema:"endpoint ID or name"`
	Profile      string `json:"profile,omitempty" jsonschema:"profile ID or name"`
	Client       string `json:"client,omitempty" jsonschema:"client ID, as returned by list_query_clients"`
	Action       string `json:"action,omitempty" jsonschema:"failed, block, bypass, spoof or redirect"`
	Trigger      string `json:"trigger,omitempty" jsonschema:"policy layer that decided: default, grule (global Control D rule), filter, service, custom or rebind"`
	TriggerValue string `json:"trigger_value,omitempty" jsonschema:"filter, service or rule pattern that decided"`
	Domain       string `json:"domain,omitempty" jsonschema:"queried domain"`
	DomainMatch  string `json:"domain_match,omitempty" jsonschema:"how domain matches: exact (default), includes, startsWith, endsWith, excludes or apex"`
	Protocol     string `json:"protocol,omitempty" jsonschema:"legacy, doh, dot, doh3 or doq"`
	RRType       string `json:"rr_type,omitempty" jsonschema:"query type, such as A, AAAA or HTTPS"`
}

func oneOf(field, v string, allowed []string) error {
	for _, a := range allowed {
		if v == a {
			return nil
		}
	}
	return fmt.Errorf("%w: %s must be one of %s", ErrInvalidArgument, field, strings.Join(allowed, ", "))
}

// filters resolves references and validates values.
func (s *Service) filters(ctx context.Context, q QueryFilters) (analytics.Filters, error) {
	var f analytics.Filters
	if q.Endpoint != "" {
		d, err := s.resolveEndpoint(ctx, q.Endpoint)
		if err != nil {
			return f, err
		}
		f.EndpointIDs = []string{d.PK}
	}
	if q.Profile != "" {
		p, err := s.resolveProfile(ctx, q.Profile)
		if err != nil {
			return f, err
		}
		f.ProfileIDs = []string{p.PK}
	}
	if q.Client != "" {
		f.ClientIDs = []string{q.Client}
	}
	if q.Action != "" {
		code, ok := analyticsActions[strings.ToLower(q.Action)]
		if !ok {
			return f, fmt.Errorf("%w: action must be failed, block, bypass, spoof or redirect", ErrInvalidArgument)
		}
		f.Actions = []int{code}
	}
	if q.Trigger != "" {
		if err := oneOf("trigger", q.Trigger, triggers); err != nil {
			return f, err
		}
		f.Triggers = []string{q.Trigger}
	}
	if q.TriggerValue != "" {
		f.TriggerValues = []string{q.TriggerValue}
	}
	if q.Protocol != "" {
		if err := oneOf("protocol", strings.ToLower(q.Protocol), protocols); err != nil {
			return f, err
		}
		f.Protocols = []string{strings.ToLower(q.Protocol)}
	}
	if q.RRType != "" {
		f.RRTypes = []string{strings.ToUpper(q.RRType)}
	}
	mode := q.DomainMatch
	if mode == "" {
		mode = "exact"
	}
	if err := oneOf("domain_match", mode, domainModes); err != nil {
		return f, err
	}
	if q.Domain != "" {
		d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(q.Domain), "."))
		if mode == "exact" {
			f.Questions = []string{d}
		} else {
			f.SearchQuestion, f.SearchQuestionMode = d, mode
		}
	} else if q.DomainMatch != "" {
		return f, fmt.Errorf("%w: domain_match needs domain", ErrInvalidArgument)
	}
	return f, nil
}

func (s *Service) requireAnalytics() error {
	if s.an == nil {
		return ErrAnalyticsDisabled
	}
	return nil
}

// --- availability ---

// Availability is the result of get_analytics_availability.
type Availability struct {
	QueryCutoff string              `json:"query_cutoff,omitempty" jsonschema:"oldest queryable time, as reported by Control D"`
	Retention   []RetentionView     `json:"retention"`
	Endpoints   []EndpointAnalytics `json:"endpoints" jsonschema:"what each endpoint records"`
	Notes       []string            `json:"notes"`
}

// RetentionView is the retention of one data scope.
type RetentionView struct {
	Scope string `json:"scope" jsonschema:"raw_queries (query log) or agg_queries (statistics)"`
	Days  int    `json:"days"`
}

// EndpointAnalytics is the analytics level of one endpoint.
type EndpointAnalytics struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Level int    `json:"level"`
	Label string `json:"label" jsonschema:"none, some (statistics only) or full (statistics and query log)"`
}

// AnalyticsAvailability reports retention and per-endpoint levels.
func (s *Service) AnalyticsAvailability(ctx context.Context) (Availability, error) {
	if err := s.requireAnalytics(); err != nil {
		return Availability{}, err
	}
	da, err := s.an.DataAvailability(ctx)
	if err != nil {
		return Availability{}, err
	}
	devices, err := s.m.Devices(ctx)
	if err != nil {
		return Availability{}, err
	}
	out := Availability{QueryCutoff: da.QueryCutoffDate, Retention: []RetentionView{}, Endpoints: []EndpointAnalytics{},
		Notes: []string{"The query log only holds queries of endpoints at the full level; statistics need at least some."}}
	for _, r := range da.Retentions {
		out.Retention = append(out.Retention, RetentionView{Scope: r.DataScope, Days: int(r.RetentionDays)})
	}
	labels := map[int]string{0: "none", 1: "some", 2: "full"}
	for _, d := range devices {
		l, ok := labels[int(d.Stats)]
		if !ok {
			l = fmt.Sprintf("unknown(%d)", d.Stats)
		}
		out.Endpoints = append(out.Endpoints, EndpointAnalytics{ID: d.PK, Name: d.Name, Level: int(d.Stats), Label: l})
	}
	return out, nil
}

// --- query log ---

// maxLogPageSize keeps one page under about 100 KB: a record with client
// details is about 430 bytes (measured), and Control D would allow 500.
// defaultLogPageSize keeps an unparameterized call near 30 KB (about 600
// bytes per record were measured over MCP), which a model's context absorbs.
const (
	maxLogPageSize     = 200
	defaultLogPageSize = 50
)

// QueryLogRequest is the input of search_query_log.
type QueryLogRequest struct {
	WindowRequest
	QueryFilters
	Page                 int    `json:"page,omitempty" jsonschema:"page number, from 0"`
	PageSize             int    `json:"page_size,omitempty" jsonschema:"records per page (default 50, at most 200)"`
	Order                string `json:"order,omitempty" jsonschema:"desc (newest first, default) or asc"`
	IncludeClientDetails bool   `json:"include_client_details,omitempty" jsonschema:"also return source IP, its location and network, and resolved addresses (personal data)"`
}

// QueryRecord is one logged DNS query.
type QueryRecord struct {
	Time         string        `json:"time"`
	Domain       string        `json:"domain"`
	Type         string        `json:"type"`
	Action       string        `json:"action"`
	Trigger      string        `json:"trigger,omitempty"`
	TriggerValue string        `json:"trigger_value,omitempty"`
	EndpointID   string        `json:"endpoint_id"`
	EndpointName string        `json:"endpoint_name,omitempty"`
	Client       string        `json:"client,omitempty"`
	ProfileID    string        `json:"profile_id,omitempty"`
	Protocol     string        `json:"protocol"`
	StatusCode   int           `json:"status_code" jsonschema:"DNS response code (0 NOERROR, 3 NXDOMAIN)"`
	Categories   []string      `json:"categories,omitempty"`
	Services     []string      `json:"services,omitempty"`
	Details      *QueryDetails `json:"details,omitempty"`
}

// QueryDetails are the personal fields of a record, returned on request.
type QueryDetails struct {
	SourceIP string   `json:"source_ip,omitempty"`
	Country  string   `json:"country,omitempty"`
	ISP      string   `json:"isp,omitempty"`
	ASN      int      `json:"asn,omitempty"`
	Answers  []string `json:"answers,omitempty"`
}

// QueryLogResult is the result of search_query_log.
type QueryLogResult struct {
	Window      WindowView    `json:"window"`
	Records     []QueryRecord `json:"records"`
	Page        int           `json:"page"`
	PageSize    int           `json:"page_size"`
	MayHaveMore bool          `json:"may_have_more" jsonschema:"true when the page is full: Control D reports no total"`
	NextPage    *int          `json:"next_page,omitempty"`
}

// SearchQueryLog returns one page of the query log.
func (s *Service) SearchQueryLog(ctx context.Context, r QueryLogRequest) (QueryLogResult, error) {
	if err := s.requireAnalytics(); err != nil {
		return QueryLogResult{}, err
	}
	w, err := r.resolve(s.now(), rawRetention)
	if err != nil {
		return QueryLogResult{}, err
	}
	size := r.PageSize
	switch {
	case size == 0:
		size = defaultLogPageSize
	case size < 0 || size > maxLogPageSize:
		return QueryLogResult{}, fmt.Errorf("%w: page_size must be between 1 and %d", ErrInvalidArgument, maxLogPageSize)
	}
	if r.Page < 0 {
		return QueryLogResult{}, fmt.Errorf("%w: page must not be negative", ErrInvalidArgument)
	}
	order := r.Order
	if order == "" {
		order = "desc"
	}
	if err := oneOf("order", order, []string{"asc", "desc"}); err != nil {
		return QueryLogResult{}, err
	}
	f, err := s.filters(ctx, r.QueryFilters)
	if err != nil {
		return QueryLogResult{}, err
	}
	page, err := s.an.ActivityLog(ctx, analytics.ActivityPageRequest{Window: w, Filters: f, Page: r.Page, PageSize: size, SortOrder: order})
	if err != nil {
		return QueryLogResult{}, err
	}
	out := QueryLogResult{Window: windowView(w), Records: []QueryRecord{}, Page: r.Page, PageSize: size, MayHaveMore: page.MayHaveMore}
	if page.MayHaveMore {
		next := r.Page + 1
		out.NextPage = &next
	}
	for _, q := range page.Queries {
		out.Records = append(out.Records, queryRecord(q, r.IncludeClientDetails))
	}
	return out, nil
}

func queryRecord(q analytics.Query, details bool) QueryRecord {
	rec := QueryRecord{
		Time: q.Timestamp, Domain: q.Question, Type: q.RRType, Action: analyticsActionLabel(int(q.Action)),
		Trigger: q.Trigger, TriggerValue: q.TriggerValue, EndpointID: q.EndpointID, EndpointName: q.EndpointName,
		Client: q.ClientID, ProfileID: q.ProfileID, Protocol: q.Protocol, StatusCode: int(q.StatusCode), Services: q.Services,
	}
	for _, c := range q.Categories {
		rec.Categories = append(rec.Categories, c.Name)
	}
	if details {
		d := &QueryDetails{SourceIP: q.SourceIP, Country: q.SourceGeoIP.CountryCode, ISP: q.SourceGeoIP.ISP, ASN: int(q.SourceGeoIP.ASN)}
		for _, a := range q.Answers {
			d.Answers = append(d.Answers, a.IPs...)
		}
		rec.Details = d
	}
	return rec
}

// --- statistics ---

// StatsRequest is the input of get_query_stats.
type StatsRequest struct {
	WindowRequest
	QueryFilters
	GroupBy string `json:"group_by,omitempty" jsonschema:"dimension to group by; omit for a single total"`
	Limit   int    `json:"limit,omitempty" jsonschema:"number of top groups (default 10, at most 100)"`
}

// GroupValue is one group of a statistic.
type GroupValue struct {
	Value string `json:"value"`
	Label string `json:"label,omitempty" jsonschema:"meaning of the value, for actions"`
	Count int64  `json:"count"`
}

// StatsResult is the result of get_query_stats.
type StatsResult struct {
	Window  WindowView   `json:"window"`
	GroupBy string       `json:"group_by,omitempty"`
	Total   *int64       `json:"total,omitempty" jsonschema:"number of queries, when not grouped"`
	Groups  []GroupValue `json:"groups,omitempty" jsonschema:"top groups, largest first"`
}

func statsLimit(limit, def, maxLimit int) (int, error) {
	switch {
	case limit == 0:
		return def, nil
	case limit < 0 || limit > maxLimit:
		return 0, fmt.Errorf("%w: limit must be between 1 and %d", ErrInvalidArgument, maxLimit)
	}
	return limit, nil
}

// QueryStats counts queries, optionally grouped.
func (s *Service) QueryStats(ctx context.Context, r StatsRequest) (StatsResult, error) {
	if err := s.requireAnalytics(); err != nil {
		return StatsResult{}, err
	}
	w, err := r.resolve(s.now(), aggRetention)
	if err != nil {
		return StatsResult{}, err
	}
	dim, err := dimension(r.GroupBy, false)
	if err != nil {
		return StatsResult{}, err
	}
	limit, err := statsLimit(r.Limit, 10, 100)
	if err != nil {
		return StatsResult{}, err
	}
	f, err := s.filters(ctx, r.QueryFilters)
	if err != nil {
		return StatsResult{}, err
	}
	out := StatsResult{Window: windowView(w), GroupBy: r.GroupBy}
	if dim == "" {
		c, err := s.an.Count(ctx, w, f)
		if err != nil {
			return StatsResult{}, err
		}
		n := int64(c.Count)
		out.Total = &n
		return out, nil
	}
	g, err := s.an.CountBy(ctx, dim, w, f, limit)
	if err != nil {
		return StatsResult{}, err
	}
	out.Groups = []GroupValue{}
	for _, c := range g.Counts {
		out.Groups = append(out.Groups, GroupValue{Value: c.Value, Label: groupLabel(r.GroupBy, c.Value), Count: int64(c.Count)})
	}
	return out, nil
}

func groupLabel(groupBy, value string) string {
	if groupBy != "action" {
		return ""
	}
	var code int
	if _, err := fmt.Sscan(value, &code); err != nil {
		return ""
	}
	return analyticsActionLabel(code)
}

// TimeseriesRequest is the input of get_query_timeseries.
type TimeseriesRequest struct {
	WindowRequest
	QueryFilters
	GroupBy string `json:"group_by,omitempty" jsonschema:"dimension to split each point by; omit for one count per point"`
	Points  int    `json:"points,omitempty" jsonschema:"maximum number of points (default 24, at most 200); Control D picks the step and may return fewer"`
}

// TimePoint is one step of a series.
type TimePoint struct {
	Time   string           `json:"time"`
	Count  *int64           `json:"count,omitempty"`
	Counts map[string]int64 `json:"counts,omitempty" jsonschema:"count per group value, for grouped series"`
}

// TimeseriesResult is the result of get_query_timeseries.
type TimeseriesResult struct {
	Window  WindowView  `json:"window"`
	GroupBy string      `json:"group_by,omitempty"`
	Points  []TimePoint `json:"points"`
}

// QueryTimeseries returns counts over time.
func (s *Service) QueryTimeseries(ctx context.Context, r TimeseriesRequest) (TimeseriesResult, error) {
	if err := s.requireAnalytics(); err != nil {
		return TimeseriesResult{}, err
	}
	w, err := r.resolve(s.now(), aggRetention)
	if err != nil {
		return TimeseriesResult{}, err
	}
	dim, err := dimension(r.GroupBy, false)
	if err != nil {
		return TimeseriesResult{}, err
	}
	points, err := statsLimit(r.Points, 24, 200)
	if err != nil {
		return TimeseriesResult{}, err
	}
	f, err := s.filters(ctx, r.QueryFilters)
	if err != nil {
		return TimeseriesResult{}, err
	}
	out := TimeseriesResult{Window: windowView(w), GroupBy: r.GroupBy, Points: []TimePoint{}}
	if dim == "" {
		ts, err := s.an.Timeseries(ctx, w, f, points)
		if err != nil {
			return TimeseriesResult{}, err
		}
		for _, p := range ts.Points {
			n := int64(p.Count)
			out.Points = append(out.Points, TimePoint{Time: p.Time, Count: &n})
		}
		return out, nil
	}
	ts, err := s.an.TimeseriesBy(ctx, dim, w, f, points)
	if err != nil {
		return TimeseriesResult{}, err
	}
	for _, p := range ts.Points {
		tp := TimePoint{Time: p.Time, Counts: map[string]int64{}}
		for k, v := range p.Counts {
			tp.Counts[k] = int64(v)
		}
		out.Points = append(out.Points, tp)
	}
	return out, nil
}

// TrendRequest is the input of get_query_trends.
type TrendRequest struct {
	WindowRequest
	QueryFilters
	GroupBy string `json:"group_by" jsonschema:"dimension to compare"`
	Limit   int    `json:"limit,omitempty" jsonschema:"number of groups (default 10, at most 100)"`
}

// TrendValue is one group of a trend.
type TrendValue struct {
	Value         string   `json:"value"`
	Label         string   `json:"label,omitempty"`
	Current       int64    `json:"current"`
	Baseline      int64    `json:"baseline"`
	ChangePercent *float64 `json:"change_percent,omitempty" jsonschema:"relative change; absent when the baseline is 0"`
}

// TrendResult is the result of get_query_trends.
type TrendResult struct {
	Window   WindowView   `json:"window"`
	Baseline WindowView   `json:"baseline" jsonschema:"comparison window chosen by Control D"`
	GroupBy  string       `json:"group_by"`
	Groups   []TrendValue `json:"groups"`
}

// QueryTrends compares the window with Control D's baseline window.
func (s *Service) QueryTrends(ctx context.Context, r TrendRequest) (TrendResult, error) {
	if err := s.requireAnalytics(); err != nil {
		return TrendResult{}, err
	}
	w, err := r.resolve(s.now(), aggRetention)
	if err != nil {
		return TrendResult{}, err
	}
	dim, err := dimension(r.GroupBy, true)
	if err != nil {
		return TrendResult{}, err
	}
	limit, err := statsLimit(r.Limit, 10, 100)
	if err != nil {
		return TrendResult{}, err
	}
	f, err := s.filters(ctx, r.QueryFilters)
	if err != nil {
		return TrendResult{}, err
	}
	tr, err := s.an.Trend(ctx, dim, w, f, limit)
	if err != nil {
		return TrendResult{}, err
	}
	out := TrendResult{Window: windowView(w), Baseline: WindowView{Start: parseTime(tr.BaselineStartTime), End: parseTime(tr.BaselineEndTime)},
		GroupBy: r.GroupBy, Groups: []TrendValue{}}
	for _, g := range tr.Groups {
		tv := TrendValue{Value: g.Group, Label: groupLabel(r.GroupBy, g.Group), Current: int64(g.Current), Baseline: int64(g.Baseline)}
		if g.Baseline != 0 {
			pct := float64(g.Current-g.Baseline) * 100 / float64(g.Baseline)
			tv.ChangePercent = &pct
		}
		out.Groups = append(out.Groups, tv)
	}
	return out, nil
}

// --- clients ---

// ClientsRequest is the input of list_query_clients.
type ClientsRequest struct {
	Endpoint       string `json:"endpoint,omitempty" jsonschema:"only clients of this endpoint (ID or name)"`
	IncludeDetails bool   `json:"include_details,omitempty" jsonschema:"also return host name, IP and MAC addresses and vendor (personal data)"`
	PageRequest
}

// ClientItem is a client seen behind an endpoint.
type ClientItem struct {
	EndpointID string         `json:"endpoint_id"`
	ID         string         `json:"id" jsonschema:"client ID; often a device name"`
	OS         string         `json:"os,omitempty"`
	Details    map[string]any `json:"details,omitempty"`
}

// clientSafeFields are returned without include_details.
var clientSafeFields = map[string]bool{"os": true}

// ListQueryClients lists clients seen by Analytics.
func (s *Service) ListQueryClients(ctx context.Context, r ClientsRequest) (Page[ClientItem], error) {
	if err := s.requireAnalytics(); err != nil {
		return Page[ClientItem]{}, err
	}
	var endpointID string
	if r.Endpoint != "" {
		d, err := s.resolveEndpoint(ctx, r.Endpoint)
		if err != nil {
			return Page[ClientItem]{}, err
		}
		endpointID = d.PK
	}
	items, err := s.an.Clients(ctx)
	if err != nil {
		return Page[ClientItem]{}, err
	}
	eps := make([]string, 0, len(items))
	for id := range items {
		if endpointID == "" || id == endpointID {
			eps = append(eps, id)
		}
	}
	sort.Strings(eps)
	out := []ClientItem{}
	for _, ep := range eps {
		ids := make([]string, 0, len(items[ep].Clients))
		for id := range items[ep].Clients {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			var meta map[string]any
			_ = json.Unmarshal(items[ep].Clients[id], &meta)
			it := ClientItem{EndpointID: ep, ID: id}
			if os, ok := meta["os"].(string); ok {
				it.OS = os
			}
			if r.IncludeDetails {
				it.Details = map[string]any{}
				for k, v := range meta {
					if !clientSafeFields[k] {
						it.Details[k] = v
					}
				}
			}
			out = append(out, it)
		}
	}
	return paginate(out, r.PageRequest)
}
