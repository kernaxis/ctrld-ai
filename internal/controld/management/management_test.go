package management

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kernaxis/ctrld-ai/internal/config"
	"github.com/kernaxis/ctrld-ai/internal/controld/upstream"
)

// Fixtures in testdata are hand-written from the documented and observed
// shapes, with fictitious identifiers; no captured account data.

const (
	readToken  = "read-token-for-tests"
	writeToken = "write-token-for-tests"
)

type call struct {
	method, path, query, auth, contentType, body string
}

type fakeAPI struct {
	srv    *httptest.Server
	mu     sync.Mutex
	calls  []call
	routes map[string]string // "GET /path" -> fixture file, or "status:NNN:file"
}

func newFakeAPI(t *testing.T, routes map[string]string) *fakeAPI {
	t.Helper()
	f := &fakeAPI{routes: routes}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.calls = append(f.calls, call{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("Authorization"), r.Header.Get("Content-Type"), string(b)})
		f.mu.Unlock()
		route, ok := f.routes[r.Method+" "+r.URL.EscapedPath()]
		if !ok {
			route = "404:error_404.json"
		}
		status := 200
		if s, file, found := strings.Cut(route, ":"); found {
			switch s {
			case "401":
				status = 401
			case "404":
				status = 404
			case "503":
				status = 503
			}
			route = file
		}
		data, err := os.ReadFile(filepath.Join("testdata", route)) //nolint:gosec // G304: fixture names come from the test table
		if err != nil {
			t.Errorf("fixture %s: %v", route, err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(data)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAPI) options() Options { return Options{BaseURL: f.srv.URL, UserAgent: "test"} }

func (f *fakeAPI) recorded() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]call(nil), f.calls...)
}

func newReader(t *testing.T, f *fakeAPI) *Reader {
	t.Helper()
	r, err := NewReader(config.NewSecret(readToken), f.options())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestReaderDecodesObservedShapes(t *testing.T) {
	f := newFakeAPI(t, map[string]string{
		"GET /users":                          "users.json",
		"GET /profiles":                       "profiles.json",
		"GET /profiles/prof0001/filters":      "filters.json",
		"GET /profiles/prof0001/groups":       "groups.json",
		"GET /profiles/prof0001/rules/all":    "rules_all.json",
		"GET /profiles/prof0001/default":      "default_set.json",
		"GET /profiles/prof0002/default":      "default_none.json",
		"GET /profiles/prof0003/default":      "default_unwrapped.json",
		"GET /devices":                        "devices.json",
		"GET /devices/types":                  "device_types.json",
		"GET /access":                         "access_empty.json",
		"GET /services/categories":            "categories.json",
		"GET /services/categories/all":        "services_all.json",
		"GET /analytics/levels":               "levels.json",
		"GET /analytics/endpoints":            "analytics_endpoints.json",
		"GET /ip":                             "ip.json",
		"GET /profiles/prof0001/restrictions": "default_none.json", // no "restrictions" key
	})
	r := newReader(t, f)
	ctx := context.Background()

	u, err := r.User(ctx)
	if err != nil || u.StatsEndpoint != "europe" || u.Org != nil {
		t.Fatalf("User = %+v, %v", u, err)
	}
	profiles, err := r.Profiles(ctx)
	if err != nil || len(profiles) != 1 || profiles[0].Summary.Rules.Count != 12 || profiles[0].Summary.Default.Do != 1 {
		t.Fatalf("Profiles = %+v, %v", profiles, err)
	}
	filters, err := r.Filters(ctx, "prof0001")
	if err != nil || filters[0].Action.Level != "ads_medium" || len(filters[0].Levels) != 2 {
		t.Fatalf("Filters = %+v, %v", filters, err)
	}
	groups, err := r.Groups(ctx, "prof0001")
	if err != nil || groups[0].PK != 42 || groups[0].Name != "Work" {
		t.Fatalf("Groups = %+v, %v", groups, err)
	}
	rules, err := r.AllRules(ctx, "prof0001")
	if err != nil || len(rules) != 2 || rules[1].Action.Do != 1 || rules[1].Action.Status != 0 || rules[1].Group != 42 ||
		rules[0].Comment != "" || rules[1].Comment != "kept for the TV app" {
		t.Fatalf("AllRules = %+v, %v", rules, err)
	}
	if d, err := r.DefaultRule(ctx, "prof0001"); err != nil || d == nil || d.Do != 1 {
		t.Fatalf("DefaultRule(set) = %+v, %v", d, err)
	}
	if d, err := r.DefaultRule(ctx, "prof0002"); err != nil || d != nil {
		t.Fatalf("DefaultRule(none) = %+v, %v", d, err)
	}
	// A new profile answers with the action directly in body.
	if d, err := r.DefaultRule(ctx, "prof0003"); err != nil || d == nil || d.Do != 0 {
		t.Fatalf("DefaultRule(unwrapped) = %+v, %v", d, err)
	}
	devices, err := r.Devices(ctx)
	if err != nil || devices[0].Resolvers.UID != devices[0].PK || devices[0].Stats != 2 || devices[0].ParentDevice.ClientID != "laptop" {
		t.Fatalf("Devices = %+v, %v", devices, err)
	}
	types, err := r.DeviceTypes(ctx)
	if err != nil || types["router"].SetupURL == "" || len(types) != 2 {
		t.Fatalf("DeviceTypes = %+v, %v", types, err)
	}
	if ips, err := r.KnownIPs(ctx, "abc123def4"); err != nil || len(ips) != 0 {
		t.Fatalf("KnownIPs = %+v, %v", ips, err)
	}
	if cats, err := r.ServiceCategories(ctx); err != nil || cats[0].Count != 25 {
		t.Fatalf("ServiceCategories = %+v, %v", cats, err)
	}
	if svcs, err := r.AllServices(ctx); err != nil || svcs[0].PK != "spotify" {
		t.Fatalf("AllServices = %+v, %v", svcs, err)
	}
	if lv, err := r.AnalyticsLevels(ctx); err != nil || lv[1].PK != 2 {
		t.Fatalf("AnalyticsLevels = %+v, %v", lv, err)
	}
	if ep, err := r.AnalyticsEndpoints(ctx); err != nil || ep[0].PK != "europe" {
		t.Fatalf("AnalyticsEndpoints = %+v, %v", ep, err)
	}
	if ip, err := r.IP(ctx); err != nil || ip.ASN != 64500 {
		t.Fatalf("IP = %+v, %v", ip, err)
	}
	if rs, err := r.ProfileRestrictions(ctx, "prof0001"); err != nil || len(rs) != 0 {
		t.Fatalf("ProfileRestrictions(missing key) = %+v, %v", rs, err)
	}

	for _, c := range f.recorded() {
		if c.method != http.MethodGet || c.auth != "Bearer "+readToken {
			t.Errorf("unexpected call %+v", c)
		}
		if c.path == "/access" && c.query != "device_id=abc123def4" {
			t.Errorf("access query = %q", c.query)
		}
	}
	if r.Health().State != upstream.StateOK {
		t.Errorf("health = %+v", r.Health())
	}
}

func TestReaderEscapesPathParameters(t *testing.T) {
	f := newFakeAPI(t, nil)
	_, err := newReader(t, f).Groups(context.Background(), "../users")
	if !errors.Is(err, upstream.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	if got := f.recorded()[0].path; got != "/profiles/..%2Fusers/groups" {
		t.Errorf("path = %q", got)
	}
	var apiErr *upstream.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != 40401 || apiErr.Op != "GET /profiles/{id}/groups" {
		t.Errorf("err = %#v", err)
	}
}

func TestReaderCannotWrite(t *testing.T) {
	f := newFakeAPI(t, nil)
	r := newReader(t, f)
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		_, err := r.c.Do(context.Background(), upstream.Request{Method: m, Op: m + " /profiles", Path: "/profiles"})
		if !errors.Is(err, upstream.ErrMethodNotAllowed) {
			t.Errorf("%s: err = %v", m, err)
		}
	}
	if n := len(f.recorded()); n != 0 {
		t.Errorf("%d mutations reached the API", n)
	}
}

func TestWriterConstruction(t *testing.T) {
	f := newFakeAPI(t, nil)
	if _, err := NewWriter(&config.Config{}, f.options()); !errors.Is(err, ErrWritesDisabled) {
		t.Errorf("no write token: err = %v", err)
	}
	// CONTROLD_DISABLE_WRITE leaves WriteEnabled false and clears the token.
	if _, err := NewWriter(&config.Config{WriteToken: config.NewSecret(writeToken)}, f.options()); !errors.Is(err, ErrWritesDisabled) {
		t.Errorf("writes disabled: err = %v", err)
	}
	if _, err := NewDestructive(&config.Config{DestructiveEnabled: true}, nil); !errors.Is(err, ErrWritesDisabled) {
		t.Errorf("destructive without writer: err = %v", err)
	}
	w, err := NewWriter(&config.Config{WriteEnabled: true, WriteToken: config.NewSecret(writeToken)}, f.options())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewDestructive(&config.Config{WriteEnabled: true}, w); !errors.Is(err, ErrDestructiveDisabled) {
		t.Errorf("destructive disabled: err = %v", err)
	}
}

func TestWriterSendsMutationsWithWriteTokenOnly(t *testing.T) {
	f := newFakeAPI(t, map[string]string{
		"POST /profiles/prof0001/rules":          "write_ok.json",
		"DELETE /profiles/prof0001/groups/42":    "write_ok.json",
		"PUT /profiles/prof0001/rules/a.example": "503:error_404.json",
	})
	cfg := &config.Config{WriteEnabled: true, DestructiveEnabled: true, WriteToken: config.NewSecret(writeToken)}
	w, err := NewWriter(cfg, f.options())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	if err := w.CreateRules(ctx, "prof0001", RuleWrite{Hostnames: []string{"a.example"}, Action: ActionWrite{Do: 0, Enabled: true}}); err != nil {
		t.Fatalf("CreateRules: %v", err)
	}
	d, err := NewDestructive(cfg, w)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteFolder(ctx, "prof0001", 42); err != nil {
		t.Fatalf("DeleteFolder: %v", err)
	}
	// A failed mutation is not replayed.
	if err := w.SetRuleEnabled(ctx, "prof0001", "a.example", false); !errors.Is(err, upstream.ErrUnavailable) {
		t.Fatalf("SetRuleEnabled: %v", err)
	}
	// Reads are refused before the network.
	if _, err := w.c.Do(ctx, upstream.Request{Method: http.MethodGet, Op: "GET /profiles", Path: "/profiles"}); !errors.Is(err, upstream.ErrMethodNotAllowed) {
		t.Fatalf("writer GET: %v", err)
	}

	calls := f.recorded()
	if len(calls) != 3 {
		t.Fatalf("calls = %+v", calls)
	}
	for _, c := range calls {
		if c.auth != "Bearer "+writeToken {
			t.Errorf("%s %s used %q", c.method, c.path, c.auth)
		}
	}
	if calls[0].contentType != "application/x-www-form-urlencoded" || !strings.Contains(calls[0].body, "hostnames%5B%5D=a.example") {
		t.Errorf("form call = %+v", calls[0])
	}
	if calls[1].body != "" || calls[1].contentType != "" {
		t.Errorf("delete sent a body: %+v", calls[1])
	}
	if calls[2].contentType != "application/json" || calls[2].body != `{"status":0}` {
		t.Errorf("json call = %+v", calls[2])
	}
}

// TestWriterContracts pins the method, path and body of every write: the
// API answers 200 to fields it ignores, so a wrong field name fails silently.
func TestWriterContracts(t *testing.T) {
	f := newFakeAPI(t, map[string]string{
		"POST /profiles/prof0001/rules":               "write_ok.json",
		"PUT /profiles/prof0001/rules":                "write_ok.json",
		"PUT /profiles/prof0001/rules/%2A.example":    "write_ok.json",
		"POST /profiles/prof0001/groups":              "group_created.json",
		"PUT /profiles/prof0001/groups/77":            "write_ok.json",
		"PUT /profiles/prof0001/filters/filter/ads":   "write_ok.json",
		"PUT /profiles/prof0001/services/netflix":     "write_ok.json",
		"PUT /profiles/prof0001/default":              "write_ok.json",
		"PUT /profiles/prof0001/options/ai_malware":   "write_ok.json",
		"POST /profiles":                              "profile_created.json",
		"PUT /profiles/prof0001":                      "write_ok.json",
		"POST /devices":                               "device_created.json",
		"PUT /devices/abc123def4":                     "write_ok.json",
		"DELETE /profiles/prof0001/rules/%2A.example": "write_ok.json",
		"DELETE /profiles/prof0009":                   "write_ok.json",
		"DELETE /devices/abc123def4":                  "write_ok.json",
	})
	cfg := &config.Config{WriteEnabled: true, DestructiveEnabled: true, WriteToken: config.NewSecret(writeToken)}
	w, err := NewWriter(cfg, f.options())
	if err != nil {
		t.Fatal(err)
	}
	d, err := NewDestructive(cfg, w)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	full := 2
	name, prof, none := "Lab 2", "prof0002", ""

	type want struct{ method, path, body string }
	for _, tc := range []struct {
		name string
		call func() error
		want want
	}{
		{"create rules", func() error {
			return w.CreateRules(ctx, "prof0001", RuleWrite{Hostnames: []string{"a.example", "*.b.example"}, Action: ActionWrite{Do: 3, Enabled: true, Via: "LAX"}, Folder: 42})
		}, want{"POST", "/profiles/prof0001/rules", "do=3&group=42&hostnames%5B%5D=a.example&hostnames%5B%5D=%2A.b.example&status=1&via=LAX"}},
		{"update rules", func() error {
			return w.UpdateRules(ctx, "prof0001", RuleWrite{Hostnames: []string{"a.example"}, Action: ActionWrite{Do: 1}})
		}, want{"PUT", "/profiles/prof0001/rules", "do=1&group=0&hostnames%5B%5D=a.example&status=0"}},
		{"rule state", func() error { return w.SetRuleEnabled(ctx, "prof0001", "*.example", true) },
			want{"PUT", "/profiles/prof0001/rules/%2A.example", `{"status":1}`}},
		{"create folder", func() error {
			id, err := w.CreateFolder(ctx, "prof0001", "Ads", true)
			if err == nil && id != 77 {
				t.Errorf("folder ID = %d", id)
			}
			return err
		}, want{"POST", "/profiles/prof0001/groups", "name=Ads&status=1"}},
		{"update folder", func() error { return w.UpdateFolder(ctx, "prof0001", 77, "Ads", false) },
			want{"PUT", "/profiles/prof0001/groups/77", "name=Ads&status=0"}},
		{"filter", func() error { return w.SetFilter(ctx, "prof0001", "ads", true, "ads_medium") },
			want{"PUT", "/profiles/prof0001/filters/filter/ads", "do=0&lvl=ads_medium&status=1"}},
		{"service", func() error { return w.SetService(ctx, "prof0001", "netflix", ActionWrite{Do: 0, Enabled: true}) },
			want{"PUT", "/profiles/prof0001/services/netflix", "do=0&status=1"}},
		{"default rule", func() error { return w.SetDefaultRule(ctx, "prof0001", ActionWrite{Do: 0}) },
			want{"PUT", "/profiles/prof0001/default", "do=0&status=1"}},
		{"option", func() error { return w.SetOption(ctx, "prof0001", "ai_malware", true, "0.9") },
			want{"PUT", "/profiles/prof0001/options/ai_malware", "status=1&value=0.9"}},
		{"create profile", func() error {
			p, err := w.CreateProfile(ctx, "Guests", "prof0001")
			if err == nil && p.PK != "prof0009" {
				t.Errorf("profile = %+v", p)
			}
			return err
		}, want{"POST", "/profiles", "clone_profile_id=prof0001&name=Guests"}},
		{"rename profile", func() error { return w.RenameProfile(ctx, "prof0001", "Home 2") },
			want{"PUT", "/profiles/prof0001", "name=Home+2"}},
		{"create device", func() error {
			dev, err := w.CreateDevice(ctx, DeviceWrite{Name: "Lab", ProfileID: "prof0001", Stats: &full})
			if err == nil && dev.PK != "new000dev1" {
				t.Errorf("device = %+v", dev)
			}
			return err
		}, want{"POST", "/devices", "name=Lab&profile_id=prof0001&stats=2"}},
		{"update device", func() error {
			return w.UpdateDevice(ctx, "abc123def4", DeviceUpdate{Name: &name, ProfileID: &prof, Profile2: &none})
		}, want{"PUT", "/devices/abc123def4", "name=Lab+2&profile_id=prof0002&profile_id2=-1"}},
		{"delete rule", func() error { return d.DeleteRule(ctx, "prof0001", "*.example") },
			want{"DELETE", "/profiles/prof0001/rules/%2A.example", ""}},
		{"delete profile", func() error { return d.DeleteProfile(ctx, "prof0009") },
			want{"DELETE", "/profiles/prof0009", ""}},
		{"delete device", func() error { return d.DeleteDevice(ctx, "abc123def4") },
			want{"DELETE", "/devices/abc123def4", ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(f.recorded())
			if err := tc.call(); err != nil {
				t.Fatal(err)
			}
			calls := f.recorded()[before:]
			if len(calls) != 1 {
				t.Fatalf("calls = %+v", calls)
			}
			c := calls[0]
			if c.method != tc.want.method || c.path != tc.want.path || c.body != tc.want.body {
				t.Errorf("got %s %s %q, want %s %s %q", c.method, c.path, c.body, tc.want.method, tc.want.path, tc.want.body)
			}
		})
	}
	if err := w.UpdateDevice(ctx, "abc123def4", DeviceUpdate{}); err == nil {
		t.Error("empty device update accepted")
	}
}

func TestVerifyToken(t *testing.T) {
	f := newFakeAPI(t, map[string]string{"GET /users": "users.json"})
	if err := VerifyToken(context.Background(), config.NewSecret(writeToken), f.options()); err != nil {
		t.Fatalf("valid token: %v", err)
	}
	f.routes["GET /users"] = "401:error_404.json"
	if err := VerifyToken(context.Background(), config.NewSecret("revoked"), f.options()); !errors.Is(err, upstream.ErrUnauthorized) {
		t.Fatalf("revoked token: %v", err)
	}
}

// An accepted creation whose response does not say what was created is told
// apart from a refused one: the first happened and must not be repeated.
func TestWriterUnidentifiedCreation(t *testing.T) {
	f := newFakeAPI(t, map[string]string{
		"POST /profiles":                 "write_ok.json",
		"POST /profiles/prof0001/groups": "write_ok.json",
		"POST /devices":                  "write_ok.json",
		"POST /profiles/prof0002/groups": "200:error_404.json",
	})
	cfg := &config.Config{WriteEnabled: true, WriteToken: config.NewSecret(writeToken)}
	w, err := NewWriter(cfg, f.options())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	if _, err := w.CreateProfile(ctx, "Guests", ""); !errors.Is(err, ErrUnidentifiedResult) {
		t.Errorf("CreateProfile: %v", err)
	}
	if _, err := w.CreateFolder(ctx, "prof0001", "Ads", true); !errors.Is(err, ErrUnidentifiedResult) {
		t.Errorf("CreateFolder: %v", err)
	}
	if _, err := w.CreateDevice(ctx, DeviceWrite{Name: "Lab", ProfileID: "prof0001"}); !errors.Is(err, ErrUnidentifiedResult) {
		t.Errorf("CreateDevice: %v", err)
	}
	// A refusal stays a refusal.
	if _, err := w.CreateFolder(ctx, "prof0002", "Ads", true); err == nil || errors.Is(err, ErrUnidentifiedResult) {
		t.Errorf("refused CreateFolder: %v", err)
	}
}
