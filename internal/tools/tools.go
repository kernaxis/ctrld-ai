// Package tools implements the business logic behind the MCP tools: it
// projects Control D API responses into model-friendly shapes, resolves
// references, filters and paginates. It does not depend on the MCP SDK.
package tools

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/kernaxis/ctrld-ai/internal/controld/analytics"
	"github.com/kernaxis/ctrld-ai/internal/controld/dohverdict"
	"github.com/kernaxis/ctrld-ai/internal/controld/management"
)

// Management is the subset of the Management API the read-only tools use.
// *management.Reader implements it.
type Management interface {
	User(ctx context.Context) (*management.User, error)
	Profiles(ctx context.Context) ([]management.Profile, error)
	Filters(ctx context.Context, profileID string) ([]management.Filter, error)
	ExternalFilters(ctx context.Context, profileID string) ([]management.Filter, error)
	ProfileServices(ctx context.Context, profileID string) ([]management.Service, error)
	Groups(ctx context.Context, profileID string) ([]management.Group, error)
	AllRules(ctx context.Context, profileID string) ([]management.Rule, error)
	DefaultRule(ctx context.Context, profileID string) (*management.Action, error)
	ProfileRestrictions(ctx context.Context, profileID string) ([]management.Restriction, error)
	Options(ctx context.Context) ([]management.Option, error)
	Devices(ctx context.Context) ([]management.Device, error)
	KnownIPs(ctx context.Context, deviceID string) ([]management.KnownIP, error)
	ServiceCategories(ctx context.Context) ([]management.ServiceCategory, error)
	AllServices(ctx context.Context) ([]management.Service, error)
	Proxies(ctx context.Context) ([]management.Proxy, error)
}

// Errors reported to the model. Upstream errors pass through unchanged.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrNotFound        = errors.New("not found")
	ErrAmbiguous       = errors.New("ambiguous reference")
)

// catalogTTL bounds the age of cached catalog data (services, categories,
// options, proxies). Account configuration is never cached: it would go
// stale as soon as anything writes to the account.
const catalogTTL = time.Hour

// Analytics is the subset of the Analytics API the tools use.
// *analytics.Client implements it.
type Analytics interface {
	DataAvailability(ctx context.Context) (*analytics.DataAvailability, error)
	ActivityLog(ctx context.Context, r analytics.ActivityPageRequest) (*analytics.ActivityPage, error)
	Count(ctx context.Context, w analytics.Window, f analytics.Filters) (*analytics.Count, error)
	CountBy(ctx context.Context, group string, w analytics.Window, f analytics.Filters, limit int) (*analytics.GroupCounts, error)
	Timeseries(ctx context.Context, w analytics.Window, f analytics.Filters, limit int) (*analytics.Timeseries, error)
	TimeseriesBy(ctx context.Context, group string, w analytics.Window, f analytics.Filters, limit int) (*analytics.GroupedTimeseries, error)
	Trend(ctx context.Context, group string, w analytics.Window, f analytics.Filters, limit int) (*analytics.Trend, error)
	Clients(ctx context.Context) (map[string]analytics.EndpointClients, error)
}

// Verdicts looks up live DNS verdicts. *dohverdict.Client implements it.
type Verdicts interface {
	Lookup(ctx context.Context, endpointID, name, qtype string) (*dohverdict.Verdict, error)
}

// Sources are the optional data sources and write paths. A nil field
// disables the tools and explanation parts that need it.
type Sources struct {
	Analytics Analytics
	Verdicts  Verdicts
	// Writer enables the write tools; Destructive, the destructive ones.
	Writer      Writer
	Destructive Destructive
	// Logger receives the audit line of each write; nil discards it.
	Logger *slog.Logger
}

// Service holds the tool logic.
type Service struct {
	m          Management
	an         Analytics
	doh        Verdicts
	w          Writer
	d          Destructive
	confirm    *confirmer
	log        *slog.Logger
	now        func() time.Time
	services   *cached[[]management.Service]
	categories *cached[[]management.ServiceCategory]
	options    *cached[[]management.Option]
	proxies    *cached[[]management.Proxy]
}

// New returns the tool logic backed by m and the optional sources.
func New(m Management, src Sources) *Service {
	logger := src.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	s := &Service{
		m:          m,
		an:         src.Analytics,
		doh:        src.Verdicts,
		w:          src.Writer,
		log:        logger,
		now:        time.Now,
		services:   newCached(catalogTTL, m.AllServices),
		categories: newCached(catalogTTL, m.ServiceCategories),
		options:    newCached(catalogTTL, m.Options),
		proxies:    newCached(catalogTTL, m.Proxies),
	}
	// Destructive tools need the write tools' validation and read-back.
	if src.Writer != nil && src.Destructive != nil {
		s.d = src.Destructive
		s.confirm = newConfirmer(func() time.Time { return s.now() })
	}
	return s
}

// resolveProfile finds a profile by ID, or else by case-insensitive name.
func (s *Service) resolveProfile(ctx context.Context, ref string) (management.Profile, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return management.Profile{}, fmt.Errorf("%w: profile is required (an ID or a name from list_profiles)", ErrInvalidArgument)
	}
	profiles, err := s.m.Profiles(ctx)
	if err != nil {
		return management.Profile{}, err
	}
	return resolve(profiles, ref, "profile", "list_profiles",
		func(p management.Profile) []string { return []string{p.PK} },
		func(p management.Profile) string { return p.Name })
}

// resolveEndpoint finds an endpoint by ID, or else by case-insensitive name.
func (s *Service) resolveEndpoint(ctx context.Context, ref string) (management.Device, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return management.Device{}, fmt.Errorf("%w: endpoint is required (an ID or a name from list_endpoints)", ErrInvalidArgument)
	}
	devices, err := s.m.Devices(ctx)
	if err != nil {
		return management.Device{}, err
	}
	return resolve(devices, ref, "endpoint", "list_endpoints",
		func(d management.Device) []string { return []string{d.PK, d.DeviceID, d.Resolvers.UID} },
		func(d management.Device) string { return d.Name })
}

// resolve matches ref against IDs first (exact), then names (case
// insensitive). Several name matches are an error, never a guess.
func resolve[T any](items []T, ref, kind, listTool string, ids func(T) []string, name func(T) string) (T, error) {
	var zero T
	for _, it := range items {
		for _, id := range ids(it) {
			if id != "" && id == ref {
				return it, nil
			}
		}
	}
	var matches []T
	for _, it := range items {
		if strings.EqualFold(name(it), ref) {
			matches = append(matches, it)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return zero, fmt.Errorf("%w: no %s with ID or name %q; call %s to see the available ones", ErrNotFound, kind, ref, listTool)
	}
	cands := make([]string, 0, len(matches))
	for _, m := range matches {
		cands = append(cands, fmt.Sprintf("%s (ID %s)", name(m), ids(m)[0]))
	}
	sort.Strings(cands)
	return zero, fmt.Errorf("%w: %d %ss are named %q: %s; use the ID", ErrAmbiguous, len(matches), kind, ref, strings.Join(cands, ", "))
}

// contains reports whether s contains sub, ignoring case. An empty sub
// matches everything.
func contains(s, sub string) bool {
	return sub == "" || strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

func unixTime(sec int64) *time.Time {
	if sec <= 0 {
		return nil
	}
	t := time.Unix(sec, 0).UTC()
	return &t
}

// HasAnalytics reports whether the Analytics tools can be offered.
func (s *Service) HasAnalytics() bool { return s.an != nil }

// HasVerdicts reports whether live DNS verdicts are available.
func (s *Service) HasVerdicts() bool { return s.doh != nil }
