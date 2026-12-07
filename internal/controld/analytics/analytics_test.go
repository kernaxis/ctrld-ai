package analytics

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kernaxis/ctrld-ai/internal/config"
	"github.com/kernaxis/ctrld-ai/internal/controld/management"
	"github.com/kernaxis/ctrld-ai/internal/controld/upstream"
)

// Response bodies are hand-written from observed shapes with fictitious data.

type fakeAccounts struct {
	user      *management.User
	userErr   error
	endpoints []management.AnalyticsEndpoint
	calls     int
}

func (f *fakeAccounts) User(context.Context) (*management.User, error) {
	f.calls++
	return f.user, f.userErr
}

func (f *fakeAccounts) AnalyticsEndpoints(context.Context) ([]management.AnalyticsEndpoint, error) {
	return f.endpoints, nil
}

func TestDiscovery(t *testing.T) {
	europe := []management.AnalyticsEndpoint{{PK: "europe"}, {PK: "america"}}
	tests := []struct {
		name     string
		user     *management.User
		wantHost string
		wantErr  bool
		wantWarn bool
	}{
		{"personal account", &management.User{StatsEndpoint: "europe"}, "europe.analytics.controld.com", false, false},
		{"organization endpoint wins", &management.User{StatsEndpoint: "europe", Org: &management.UserOrg{StatsEndpoint: "america"}}, "america.analytics.controld.com", false, false},
		{"organization without endpoint", &management.User{StatsEndpoint: "europe", Org: &management.UserOrg{}}, "europe.analytics.controld.com", false, false},
		{"unknown region warns", &management.User{StatsEndpoint: "asia"}, "asia.analytics.controld.com", false, true},
		{"empty", &management.User{}, "", true, false},
		{"host injection", &management.User{StatsEndpoint: "evil.example.com/x"}, "", true, false},
		{"uppercase", &management.User{StatsEndpoint: "Europe"}, "", true, false},
		{"leading hyphen", &management.User{StatsEndpoint: "-eu"}, "", true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			c, err := New(config.NewSecret("r"), &fakeAccounts{user: tt.user, endpoints: europe},
				Options{Logger: slog.New(slog.NewJSONHandler(&logs, nil))})
			if err != nil {
				t.Fatal(err)
			}
			host, err := c.Discover(context.Background())
			if tt.wantErr != (err != nil) || host != tt.wantHost {
				t.Fatalf("Discover = %q, %v", host, err)
			}
			if err != nil && !errors.Is(err, ErrDiscovery) {
				t.Errorf("err %v is not ErrDiscovery", err)
			}
			if got := strings.Contains(logs.String(), "not among the account's analytics regions"); got != tt.wantWarn {
				t.Errorf("cross-check warning = %v, want %v", got, tt.wantWarn)
			}
		})
	}
}

func TestDiscoveryRetryIsSpaced(t *testing.T) {
	accounts := &fakeAccounts{userErr: &upstream.APIError{Kind: upstream.ErrUnavailable}}
	c, err := New(config.NewSecret("r"), accounts, Options{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	c.resolver.now = func() time.Time { return now }
	ctx := context.Background()

	for range 3 {
		if _, err := c.Discover(ctx); !errors.Is(err, ErrDiscovery) || !errors.Is(err, upstream.ErrUnavailable) {
			t.Fatalf("err = %v", err)
		}
	}
	if accounts.calls != 1 {
		t.Errorf("Management called %d times within the retry interval", accounts.calls)
	}
	if h := c.Health(); h.State != upstream.StateDegraded {
		t.Errorf("health = %+v", h)
	}

	now = now.Add(retryInterval)
	accounts.userErr, accounts.user = nil, &management.User{StatsEndpoint: "europe"}
	if host, err := c.Discover(ctx); err != nil || host != "europe.analytics.controld.com" || accounts.calls != 2 {
		t.Fatalf("after interval: %q, %v, calls %d", host, err, accounts.calls)
	}
	// Cached from now on.
	_, _ = c.Discover(ctx)
	if accounts.calls != 2 {
		t.Errorf("discovery not cached")
	}
}

func TestNewRequiresDiscoveryOrOverride(t *testing.T) {
	if _, err := New(config.NewSecret("r"), nil, Options{}); err == nil {
		t.Error("accepted no account source and no override")
	}
}

// redirectTransport sends every request to the test server and records the
// host it was meant for.
type redirectTransport struct {
	target *url.URL
	mu     sync.Mutex
	reqs   []*http.Request
}

func (rt *redirectTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	rt.mu.Lock()
	rt.reqs = append(rt.reqs, r.Clone(r.Context()))
	rt.mu.Unlock()
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host = rt.target.Scheme, rt.target.Host
	return http.DefaultTransport.RoundTrip(r)
}

func newTestClient(t *testing.T, routes map[string]string) (*Client, *redirectTransport) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := routes[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			body = `{"success":false,"error":{"message":"max pageSize is 500","code":400}}`
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	target, _ := url.Parse(srv.URL)
	rt := &redirectTransport{target: target}
	c, err := New(config.NewSecret("read-token"), nil, Options{HostOverride: "europe.analytics.controld.com", Transport: rt})
	if err != nil {
		t.Fatal(err)
	}
	return c, rt
}

func TestClientCalls(t *testing.T) {
	c, rt := newTestClient(t, map[string]string{
		"/v2/data-availability":           `{"success":true,"body":{"queryCutoffDate":"2026-11-01T00:00:00Z","retentions":[{"dataScope":"raw_queries","retentionDays":33},{"dataScope":"agg_queries","retentionDays":368}]}}`,
		"/v2/activity-log":                `{"success":true,"body":{"meta":{"page":0,"pageSize":2},"queries":[{"timestamp":"2026-12-04T10:00:00.000Z","question":"ads.example","rrType":"A","action":0,"trigger":"filter","triggerValue":"ads","protocol":"doh","statusCode":0,"endpointId":"abc123def4","sourceIp":"192.0.2.1","sourceGeoip":{"countryCode":"FR","asn":64500},"categories":[{"categoryId":3,"categoryName":"Ads","confidence":0.9}]},{"timestamp":"2026-12-04T10:00:01.000Z","question":"ok.example","rrType":"A","action":1,"protocol":"doh","statusCode":0,"endpointId":"abc123def4","sourceIp":"192.0.2.1","sourceGeoip":{},"answers":[{"ips":["198.51.100.1"],"geoip":{"countryCode":"US"}}]}]}}`,
		"/v2/statistic/count":             `{"success":true,"body":{"count":42,"startTime":"s","endTime":"e"}}`,
		"/v2/statistic/count/action":      `{"success":true,"body":{"counts":[{"value":"0","count":30},{"value":"1","count":12}],"startTime":"s","endTime":"e"}}`,
		"/v2/statistic/timeseries":        `{"success":true,"body":{"queries":[{"time":"t1","count":5}],"startTime":"s","endTime":"e"}}`,
		"/v2/statistic/timeseries/action": `{"success":true,"body":{"queries":[{"time":"t1","count":{"0":3,"1":"2"}}],"startTime":"s","endTime":"e"}}`,
		"/v2/statistic/trend/action":      `{"success":true,"body":{"groups":[{"group":"0","current":10,"baseline":8}],"startTime":"s","endTime":"e","baselineStartTime":"bs","baselineEndTime":"be"}}`,
		"/v2/client":                      `{"success":true,"body":{"items":{"abc123def4":{"lastActivityTime":"t","clients":{"laptop":{"os":"linux","lastActivityTime":"t"}}}}}}`,
	})
	ctx := context.Background()
	start := time.Date(2026, 12, 3, 0, 0, 0, 0, time.FixedZone("CET", 3600))
	w := Window{Start: start, End: start.Add(24 * time.Hour)}
	f := Filters{EndpointIDs: []string{"abc123def4"}, Actions: []int{0, 1}, SearchQuestion: "example", SearchQuestionMode: "endsWith"}

	if da, err := c.DataAvailability(ctx); err != nil || da.Retentions[0].RetentionDays != 33 {
		t.Fatalf("DataAvailability = %+v, %v", da, err)
	}
	page, err := c.ActivityLog(ctx, ActivityPageRequest{Window: w, Filters: f, PageSize: 2, SortOrder: "desc"})
	if err != nil || len(page.Queries) != 2 || !page.MayHaveMore || page.Queries[0].TriggerValue != "ads" || page.Queries[1].Answers[0].IPs[0] != "198.51.100.1" {
		t.Fatalf("ActivityLog = %+v, %v", page, err)
	}
	if n, err := c.Count(ctx, w, f); err != nil || n.Count != 42 {
		t.Fatalf("Count = %+v, %v", n, err)
	}
	if g, err := c.CountBy(ctx, "action", w, f, 5); err != nil || g.Counts[1].Count != 12 {
		t.Fatalf("CountBy = %+v, %v", g, err)
	}
	if ts, err := c.Timeseries(ctx, w, f, 24); err != nil || ts.Points[0].Count != 5 {
		t.Fatalf("Timeseries = %+v, %v", ts, err)
	}
	if ts, err := c.TimeseriesBy(ctx, "action", w, f, 24); err != nil || ts.Points[0].Counts["1"] != 2 {
		t.Fatalf("TimeseriesBy = %+v, %v", ts, err)
	}
	if tr, err := c.Trend(ctx, "action", Window{}, Filters{}, 0); err != nil || tr.Groups[0].Baseline != 8 {
		t.Fatalf("Trend = %+v, %v", tr, err)
	}
	if cl, err := c.Clients(ctx); err != nil || len(cl["abc123def4"].Clients) != 1 {
		t.Fatalf("Clients = %+v, %v", cl, err)
	}

	act := rt.reqs[1]
	q := act.URL.Query()
	if act.URL.Host != "europe.analytics.controld.com" || act.Header.Get("Authorization") != "Bearer read-token" {
		t.Errorf("request host/auth = %s %q", act.URL.Host, act.Header.Get("Authorization"))
	}
	if q.Get("startTime") != "2026-12-02T23:00:00Z" || q.Get("endTime") != "2026-12-03T23:00:00Z" {
		t.Errorf("times not RFC 3339 UTC: %v", q)
	}
	if strings.Join(q["action[]"], ",") != "0,1" || q.Get("endpointId[]") != "abc123def4" || q.Get("searchQuestionMode") != "endsWith" || q.Get("pageSize") != "2" || q.Get("page") != "0" || q.Get("sortOrder") != "desc" {
		t.Errorf("activity query = %v", q)
	}
	if got := rt.reqs[3].URL.Query().Get("limit"); got != "5" {
		t.Errorf("limit = %q", got)
	}
	if got := rt.reqs[6].URL.RawQuery; got != "" {
		t.Errorf("empty trend request sent %q", got)
	}
}

func TestActivityLogValidation(t *testing.T) {
	c, rt := newTestClient(t, nil)
	ctx := context.Background()
	w := Window{Start: time.Now().Add(-time.Hour)}
	for _, r := range []ActivityPageRequest{
		{PageSize: 10},
		{Window: w, PageSize: 0},
		{Window: w, PageSize: MaxPageSize + 1},
		{Window: w, PageSize: 10, Page: -1},
	} {
		if _, err := c.ActivityLog(ctx, r); err == nil {
			t.Errorf("%+v accepted", r)
		}
	}
	if len(rt.reqs) != 0 {
		t.Errorf("invalid requests reached the API")
	}
}

func TestAnalyticsErrors(t *testing.T) {
	c, _ := newTestClient(t, nil)
	_, err := c.DataAvailability(context.Background())
	var apiErr *upstream.APIError
	if !errors.As(err, &apiErr) || apiErr.Source != Source || apiErr.Code != 400 || !errors.Is(err, upstream.ErrBadRequest) {
		t.Fatalf("err = %#v", err)
	}
}
