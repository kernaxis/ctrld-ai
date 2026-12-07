package tools

import (
	"context"

	"github.com/kernaxis/ctrld-ai/internal/controld/management"
)

// FilterItem is a native or third-party filter of a profile.
type FilterItem struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Source      string   `json:"source" jsonschema:"native or external"`
	Enabled     bool     `json:"enabled"`
	Level       string   `json:"level,omitempty" jsonschema:"selected strength level, for filters that have levels"`
	Levels      []string `json:"levels,omitempty" jsonschema:"available levels"`
	Description string   `json:"description,omitempty"`
}

// ListFiltersRequest filters list_profile_filters.
type ListFiltersRequest struct {
	ProfileRequest
	IncludeDisabled bool   `json:"include_disabled,omitempty" jsonschema:"also list filters that are off (default: enabled only)"`
	Search          string `json:"search,omitempty" jsonschema:"case-insensitive substring of the filter ID or name"`
	PageRequest
}

// ListFilters lists a profile's native and third-party filters.
func (s *Service) ListFilters(ctx context.Context, r ListFiltersRequest) (Page[FilterItem], error) {
	p, err := s.resolveProfile(ctx, r.Profile)
	if err != nil {
		return Page[FilterItem]{}, err
	}
	native, err := s.m.Filters(ctx, p.PK)
	if err != nil {
		return Page[FilterItem]{}, err
	}
	external, err := s.m.ExternalFilters(ctx, p.PK)
	if err != nil {
		return Page[FilterItem]{}, err
	}
	out := []FilterItem{}
	add := func(fs []management.Filter, source string) {
		for _, f := range fs {
			it := filterItem(f, source)
			if (it.Enabled || r.IncludeDisabled) && (contains(it.ID, r.Search) || contains(it.Name, r.Search)) {
				out = append(out, it)
			}
		}
	}
	add(native, "native")
	add(external, "external")
	return paginate(out, r.PageRequest)
}

func filterItem(f management.Filter, source string) FilterItem {
	it := FilterItem{ID: f.PK, Name: f.Name, Source: source, Enabled: f.Status == 1, Description: f.Description}
	// status matches the profile's filter count (observed); action only
	// carries the selected level.
	if f.Action != nil {
		it.Level = f.Action.Level
	}
	for _, l := range f.Levels {
		it.Levels = append(it.Levels, l.Name)
	}
	return it
}
