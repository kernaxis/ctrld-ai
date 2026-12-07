// Package management is the Control D Management API client
// (https://api.controld.com). Reads and writes are separate types bound to
// separate tokens: a Reader can only send GET and HEAD with the READ token,
// and a Writer can only send mutations with the WRITE token.
package management

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"golang.org/x/time/rate"

	"github.com/kernaxis/ctrld-ai/internal/config"
	"github.com/kernaxis/ctrld-ai/internal/controld/upstream"
)

// Source labels this client in errors and logs.
const Source = "management"

// BaseURL is the Management API. It is not configurable from the
// environment, so a misconfiguration cannot send a token elsewhere.
const BaseURL = "https://api.controld.com"

const (
	timeout      = 15 * time.Second
	maxBodyBytes = 8 << 20
	// No limits are documented and none were observed (open question Q8):
	// conservative values shared by reads and writes.
	requestRate  = rate.Limit(5)
	requestBurst = 10
)

// Options configures the Management clients.
type Options struct {
	UserAgent string
	Logger    *slog.Logger
	// BaseURL and Transport override the network for tests only.
	BaseURL   string
	Transport http.RoundTripper
}

func (o Options) client(token config.Secret, policy upstream.MethodPolicy) (*upstream.Client, error) {
	base := o.BaseURL
	if base == "" {
		base = BaseURL
	}
	return upstream.NewClient(upstream.Options{
		Source:       Source,
		BaseURL:      base,
		Token:        upstream.TokenBinding{Token: token, Policy: policy},
		Timeout:      timeout,
		MaxBodyBytes: maxBodyBytes,
		Rate:         requestRate,
		Burst:        requestBurst,
		UserAgent:    o.UserAgent,
		Logger:       o.Logger,
		Base:         o.Transport,
	})
}

// Reader performs read-only calls with the READ token.
type Reader struct {
	c *upstream.Client
}

// NewReader returns a reader bound to the READ token.
func NewReader(readToken config.Secret, o Options) (*Reader, error) {
	c, err := o.client(readToken, upstream.SafeMethodsOnly)
	if err != nil {
		return nil, err
	}
	return &Reader{c: c}, nil
}

// Health reports the last known state of the Management API.
func (r *Reader) Health() upstream.HealthSnapshot { return r.c.Health().Snapshot() }

// get decodes body.<key> into out, or the whole body when key is empty.
func (r *Reader) get(ctx context.Context, op, path string, query url.Values, key string, out any) error {
	if key == "" {
		return r.c.GetJSON(ctx, op, path, query, out)
	}
	var body map[string]json.RawMessage
	if err := r.c.GetJSON(ctx, op, path, query, &body); err != nil {
		return err
	}
	raw, ok := body[key]
	if !ok {
		// Empty collections are reported as missing keys by some endpoints.
		return nil
	}
	return r.c.DecodeJSON(upstream.Request{Method: "GET", Op: op}, raw, out)
}

// User returns the account behind the token.
func (r *Reader) User(ctx context.Context) (*User, error) {
	var u User
	if err := r.get(ctx, "GET /users", "/users", nil, "", &u); err != nil {
		return nil, err
	}
	return &u, nil
}

// Profiles lists profiles with their summaries.
func (r *Reader) Profiles(ctx context.Context) ([]Profile, error) {
	var out []Profile
	return out, r.get(ctx, "GET /profiles", "/profiles", nil, "profiles", &out)
}

// Filters lists a profile's native filters.
func (r *Reader) Filters(ctx context.Context, profileID string) ([]Filter, error) {
	var out []Filter
	return out, r.get(ctx, "GET /profiles/{id}/filters", upstream.PathOf("profiles", profileID, "filters"), nil, "filters", &out)
}

// ExternalFilters lists a profile's third-party filters.
func (r *Reader) ExternalFilters(ctx context.Context, profileID string) ([]Filter, error) {
	var out []Filter
	return out, r.get(ctx, "GET /profiles/{id}/filters/external", upstream.PathOf("profiles", profileID, "filters", "external"), nil, "filters", &out)
}

// ProfileServices lists the services a profile acts on.
func (r *Reader) ProfileServices(ctx context.Context, profileID string) ([]Service, error) {
	var out []Service
	return out, r.get(ctx, "GET /profiles/{id}/services", upstream.PathOf("profiles", profileID, "services"), nil, "services", &out)
}

// Groups lists a profile's custom-rule folders.
func (r *Reader) Groups(ctx context.Context, profileID string) ([]Group, error) {
	var out []Group
	return out, r.get(ctx, "GET /profiles/{id}/groups", upstream.PathOf("profiles", profileID, "groups"), nil, "groups", &out)
}

// RootRules lists the rules outside any folder.
func (r *Reader) RootRules(ctx context.Context, profileID string) ([]Rule, error) {
	var out []Rule
	return out, r.get(ctx, "GET /profiles/{id}/rules", upstream.PathOf("profiles", profileID, "rules"), nil, "rules", &out)
}

// FolderRules lists the rules of one folder. Folder 0 does not exist as a
// path (observed 404): use RootRules for the root.
func (r *Reader) FolderRules(ctx context.Context, profileID string, folder int64) ([]Rule, error) {
	var out []Rule
	return out, r.get(ctx, "GET /profiles/{id}/rules/{folder}",
		upstream.PathOf("profiles", profileID, "rules", strconv.FormatInt(folder, 10)), nil, "rules", &out)
}

// AllRules lists root and folder rules in one call.
func (r *Reader) AllRules(ctx context.Context, profileID string) ([]Rule, error) {
	var out []Rule
	return out, r.get(ctx, "GET /profiles/{id}/rules/all", upstream.PathOf("profiles", profileID, "rules", "all"), nil, "rules", &out)
}

// DefaultRule returns a profile's default rule, or nil when none is set.
// The action comes either wrapped in body.default or, as observed on a newly
// created profile, directly in body.
func (r *Reader) DefaultRule(ctx context.Context, profileID string) (*Action, error) {
	const op = "GET /profiles/{id}/default"
	var body map[string]json.RawMessage
	if err := r.get(ctx, op, upstream.PathOf("profiles", profileID, "default"), nil, "", &body); err != nil {
		return nil, err
	}
	raw, wrapped := body["default"]
	if !wrapped {
		if _, direct := body["do"]; !direct {
			return nil, nil
		}
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return nil, err
		}
	}
	// "No default" is an empty array, not null.
	if t := bytes.TrimSpace(raw); len(t) == 0 || t[0] == '[' || bytes.Equal(t, []byte("null")) {
		return nil, nil
	}
	var a Action
	if err := r.c.DecodeJSON(upstream.Request{Method: "GET", Op: op}, raw, &a); err != nil {
		return nil, err
	}
	return &a, nil
}

// ProfileRestrictions lists the restrictions enabled on a profile.
func (r *Reader) ProfileRestrictions(ctx context.Context, profileID string) ([]Restriction, error) {
	var out []Restriction
	return out, r.get(ctx, "GET /profiles/{id}/restrictions", upstream.PathOf("profiles", profileID, "restrictions"), nil, "restrictions", &out)
}

// Restrictions lists the restriction catalog.
func (r *Reader) Restrictions(ctx context.Context) ([]Restriction, error) {
	var out []Restriction
	return out, r.get(ctx, "GET /profiles/restrictions", "/profiles/restrictions", nil, "restrictions", &out)
}

// Options lists profile option definitions.
func (r *Reader) Options(ctx context.Context) ([]Option, error) {
	var out []Option
	return out, r.get(ctx, "GET /profiles/options", "/profiles/options", nil, "options", &out)
}

// Devices lists endpoints.
func (r *Reader) Devices(ctx context.Context) ([]Device, error) {
	var out []Device
	return out, r.get(ctx, "GET /devices", "/devices", nil, "devices", &out)
}

// DeviceTypes returns the endpoint type catalog, keyed by family.
func (r *Reader) DeviceTypes(ctx context.Context) (map[string]DeviceType, error) {
	var out map[string]DeviceType
	return out, r.get(ctx, "GET /devices/types", "/devices/types", nil, "types", &out)
}

// KnownIPs lists the latest source addresses (up to 50) of an endpoint.
func (r *Reader) KnownIPs(ctx context.Context, deviceID string) ([]KnownIP, error) {
	var out []KnownIP
	return out, r.get(ctx, "GET /access", "/access", url.Values{"device_id": {deviceID}}, "ips", &out)
}

// ServiceCategories lists service categories.
func (r *Reader) ServiceCategories(ctx context.Context) ([]ServiceCategory, error) {
	var out []ServiceCategory
	return out, r.get(ctx, "GET /services/categories", "/services/categories", nil, "categories", &out)
}

// CategoryServices lists the services of one category.
func (r *Reader) CategoryServices(ctx context.Context, category string) ([]Service, error) {
	var out []Service
	return out, r.get(ctx, "GET /services/categories/{category}", upstream.PathOf("services", "categories", category), nil, "services", &out)
}

// AllServices returns the full service catalog (about 170 KB): callers
// should cache it and never hand it whole to a model.
func (r *Reader) AllServices(ctx context.Context) ([]Service, error) {
	return r.CategoryServices(ctx, "all")
}

// Proxies lists redirect locations.
func (r *Reader) Proxies(ctx context.Context) ([]Proxy, error) {
	var out []Proxy
	return out, r.get(ctx, "GET /proxies", "/proxies", nil, "proxies", &out)
}

// AnalyticsLevels lists endpoint analytics levels.
func (r *Reader) AnalyticsLevels(ctx context.Context) ([]AnalyticsLevel, error) {
	var out []AnalyticsLevel
	return out, r.get(ctx, "GET /analytics/levels", "/analytics/levels", nil, "levels", &out)
}

// AnalyticsEndpoints lists Analytics storage regions.
func (r *Reader) AnalyticsEndpoints(ctx context.Context) ([]AnalyticsEndpoint, error) {
	var out []AnalyticsEndpoint
	return out, r.get(ctx, "GET /analytics/endpoints", "/analytics/endpoints", nil, "endpoints", &out)
}

// IP describes the caller's address as seen by Control D.
func (r *Reader) IP(ctx context.Context) (*IPInfo, error) {
	var out IPInfo
	if err := r.get(ctx, "GET /ip", "/ip", nil, "", &out); err != nil {
		return nil, err
	}
	return &out, nil
}
