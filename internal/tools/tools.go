// Package tools implements the business logic behind the MCP tools: it
// projects Control D API responses into model-friendly shapes, resolves
// references, filters and paginates. It does not depend on the MCP SDK.
package tools

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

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

// Service holds the read-only tool logic.
type Service struct {
	m          Management
	services   *cached[[]management.Service]
	categories *cached[[]management.ServiceCategory]
	options    *cached[[]management.Option]
	proxies    *cached[[]management.Proxy]
}

// New returns the tool logic backed by m.
func New(m Management) *Service {
	return &Service{
		m:          m,
		services:   newCached(catalogTTL, m.AllServices),
		categories: newCached(catalogTTL, m.ServiceCategories),
		options:    newCached(catalogTTL, m.Options),
		proxies:    newCached(catalogTTL, m.Proxies),
	}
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
