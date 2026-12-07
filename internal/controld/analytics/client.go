// Package analytics is the Control D Analytics API client
// ({stats_endpoint}.analytics.controld.com). It is separate from the
// Management client: its own host, limiter, errors and health, so an
// Analytics failure never degrades Management features.
package analytics

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/kernaxis/ctrld-ai/internal/config"
	"github.com/kernaxis/ctrld-ai/internal/controld/upstream"
)

// Source labels this client in errors and logs.
const Source = "analytics"

const (
	timeout      = 30 * time.Second
	maxBodyBytes = 8 << 20
	requestRate  = rate.Limit(2)
	requestBurst = 5
	// MaxPageSize is the observed activity-log page cap (400 above).
	MaxPageSize = 500
)

// Options configures the client.
type Options struct {
	// HostOverride skips discovery (CONTROLD_ANALYTICS_HOST, validated by
	// config).
	HostOverride string
	UserAgent    string
	Logger       *slog.Logger
	// Scheme and Transport override the network for tests only.
	Scheme    string
	Transport http.RoundTripper
}

// Client reads Analytics with the READ token. The upstream client is built
// once the host is known.
type Client struct {
	token    config.Secret
	opts     Options
	resolver *resolver

	mu sync.Mutex
	c  *upstream.Client
}

// New returns a client. accounts provides discovery; it may be nil only
// with a HostOverride.
func New(readToken config.Secret, accounts AccountSource, o Options) (*Client, error) {
	if accounts == nil && o.HostOverride == "" {
		return nil, errors.New("analytics: an account source or a host override is required")
	}
	logger := o.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	o.Logger = logger
	return &Client{
		token: readToken,
		opts:  o,
		resolver: &resolver{
			source: accounts, override: o.HostOverride, logger: logger, now: time.Now,
		},
	}, nil
}

// Discover resolves the host now, so that problems surface at startup. A
// failure is retried lazily by later calls.
func (c *Client) Discover(ctx context.Context) (string, error) {
	return c.resolver.Host(ctx)
}

// Health reports the last known Analytics state, including discovery.
func (c *Client) Health() upstream.HealthSnapshot {
	c.mu.Lock()
	uc := c.c
	c.mu.Unlock()
	if uc != nil {
		return uc.Health().Snapshot()
	}
	c.resolver.mu.Lock()
	defer c.resolver.mu.Unlock()
	if c.resolver.lastErr != nil {
		return upstream.HealthSnapshot{State: upstream.StateDegraded, LastError: ErrDiscovery.Error(), Since: c.resolver.lastAttempt}
	}
	return upstream.HealthSnapshot{State: upstream.StateUnknown}
}

func (c *Client) client(ctx context.Context) (*upstream.Client, error) {
	host, err := c.resolver.Host(ctx)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.c != nil {
		return c.c, nil
	}
	scheme := c.opts.Scheme
	if scheme == "" {
		scheme = "https"
	}
	uc, err := upstream.NewClient(upstream.Options{
		Source:       Source,
		BaseURL:      scheme + "://" + host,
		Token:        upstream.TokenBinding{Token: c.token, Policy: upstream.SafeMethodsOnly},
		Timeout:      timeout,
		MaxBodyBytes: maxBodyBytes,
		Rate:         requestRate,
		Burst:        requestBurst,
		UserAgent:    c.opts.UserAgent,
		Logger:       c.opts.Logger,
		Base:         c.opts.Transport,
	})
	if err != nil {
		return nil, err
	}
	c.c = uc
	return uc, nil
}

func (c *Client) get(ctx context.Context, op, path string, q url.Values, out any) error {
	uc, err := c.client(ctx)
	if err != nil {
		return err
	}
	return uc.GetJSON(ctx, op, path, q, out)
}

// Window is a time range. Start is required by most operations; a zero End
// means now.
type Window struct {
	Start, End time.Time
}

func (w Window) encode(q url.Values) {
	if !w.Start.IsZero() {
		q.Set("startTime", w.Start.UTC().Format(time.RFC3339))
	}
	if !w.End.IsZero() {
		q.Set("endTime", w.End.UTC().Format(time.RFC3339))
	}
}

// Filters narrow activity and statistics. Empty fields are not sent.
type Filters struct {
	EndpointIDs   []string
	ClientIDs     []string
	ProfileIDs    []string
	Actions       []int
	Triggers      []string
	TriggerValues []string
	Questions     []string
	Protocols     []string
	StatusCodes   []int
	RRTypes       []string
	// SearchQuestion matches partially, per SearchQuestionMode (includes,
	// startsWith, endsWith, excludes, apex).
	SearchQuestion     string
	SearchQuestionMode string
}

func (f Filters) encode(q url.Values) {
	add := func(name string, vs []string) {
		for _, v := range vs {
			q.Add(name+"[]", v)
		}
	}
	ints := func(vs []int) []string {
		out := make([]string, len(vs))
		for i, v := range vs {
			out[i] = strconv.Itoa(v)
		}
		return out
	}
	add("endpointId", f.EndpointIDs)
	add("clientId", f.ClientIDs)
	add("profileId", f.ProfileIDs)
	add("action", ints(f.Actions))
	add("trigger", f.Triggers)
	add("triggerValue", f.TriggerValues)
	add("question", f.Questions)
	add("protocol", f.Protocols)
	add("statusCode", ints(f.StatusCodes))
	add("rrType", f.RRTypes)
	if f.SearchQuestion != "" {
		q.Set("searchQuestion", f.SearchQuestion)
		if f.SearchQuestionMode != "" {
			q.Set("searchQuestionMode", f.SearchQuestionMode)
		}
	}
}

func query(w Window, f Filters) url.Values {
	q := url.Values{}
	w.encode(q)
	f.encode(q)
	return q
}

// DataAvailability returns retention settings and the query cutoff.
func (c *Client) DataAvailability(ctx context.Context) (*DataAvailability, error) {
	var out DataAvailability
	if err := c.get(ctx, "GET /v2/data-availability", "/v2/data-availability", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ActivityPageRequest selects one activity-log page. Page counts from 0.
type ActivityPageRequest struct {
	Window   Window
	Filters  Filters
	Page     int
	PageSize int // 1..MaxPageSize
	// SortOrder is "asc" or "desc"; empty leaves the API default.
	SortOrder string
}

// ActivityLog returns one page of raw query records (33-day retention). A
// window outside retention yields an empty page, not an error.
func (c *Client) ActivityLog(ctx context.Context, r ActivityPageRequest) (*ActivityPage, error) {
	if r.Window.Start.IsZero() {
		return nil, errors.New("analytics: activity log requires a start time")
	}
	if r.PageSize < 1 || r.PageSize > MaxPageSize || r.Page < 0 {
		return nil, fmt.Errorf("analytics: page must be >= 0 and page size between 1 and %d", MaxPageSize)
	}
	q := query(r.Window, r.Filters)
	q.Set("page", strconv.Itoa(r.Page))
	q.Set("pageSize", strconv.Itoa(r.PageSize))
	if r.SortOrder != "" {
		q.Set("sortOrder", r.SortOrder)
	}
	var body struct {
		Queries []Query `json:"queries"`
		Meta    struct {
			Page     int `json:"page"`
			PageSize int `json:"pageSize"`
		} `json:"meta"`
	}
	if err := c.get(ctx, "GET /v2/activity-log", "/v2/activity-log", q, &body); err != nil {
		return nil, err
	}
	return &ActivityPage{
		Queries:     body.Queries,
		Page:        body.Meta.Page,
		PageSize:    body.Meta.PageSize,
		MayHaveMore: len(body.Queries) >= r.PageSize,
	}, nil
}

func statsQuery(w Window, f Filters, limit int) url.Values {
	q := query(w, f)
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	return q
}

// Count returns the number of queries matching the filters.
func (c *Client) Count(ctx context.Context, w Window, f Filters) (*Count, error) {
	var out Count
	if err := c.get(ctx, "GET /v2/statistic/count", "/v2/statistic/count", query(w, f), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CountBy groups counts by a dimension (for example action, question,
// protocol), keeping the top limit groups.
func (c *Client) CountBy(ctx context.Context, group string, w Window, f Filters, limit int) (*GroupCounts, error) {
	var out GroupCounts
	if err := c.get(ctx, "GET /v2/statistic/count/{group}", upstream.PathOf("v2", "statistic", "count", group), statsQuery(w, f, limit), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Timeseries returns query counts over time; the API picks the step from the
// window and limit, and may return fewer points than limit.
func (c *Client) Timeseries(ctx context.Context, w Window, f Filters, limit int) (*Timeseries, error) {
	var out Timeseries
	if err := c.get(ctx, "GET /v2/statistic/timeseries", "/v2/statistic/timeseries", statsQuery(w, f, limit), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// TimeseriesBy returns one count per group value at each step.
func (c *Client) TimeseriesBy(ctx context.Context, group string, w Window, f Filters, limit int) (*GroupedTimeseries, error) {
	var out GroupedTimeseries
	if err := c.get(ctx, "GET /v2/statistic/timeseries/{group}", upstream.PathOf("v2", "statistic", "timeseries", group), statsQuery(w, f, limit), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Trend compares the window with its baseline per group. Start is optional.
func (c *Client) Trend(ctx context.Context, group string, w Window, f Filters, limit int) (*Trend, error) {
	var out Trend
	if err := c.get(ctx, "GET /v2/statistic/trend/{group}", upstream.PathOf("v2", "statistic", "trend", group), statsQuery(w, f, limit), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Clients returns client metadata keyed by endpoint ID.
func (c *Client) Clients(ctx context.Context) (map[string]EndpointClients, error) {
	var body struct {
		Items map[string]EndpointClients `json:"items"`
	}
	if err := c.get(ctx, "GET /v2/client", "/v2/client", nil, &body); err != nil {
		return nil, err
	}
	return body.Items, nil
}
