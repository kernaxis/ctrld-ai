package tools

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/kernaxis/ctrld-ai/internal/controld/management"
)

// ProfileSummary is an item of list_profiles.
type ProfileSummary struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Updated     *time.Time    `json:"updated,omitempty"`
	Counts      ProfileCounts `json:"counts"`
	DefaultRule Action        `json:"default_rule"`
}

// ProfileCounts are the per-category counts Control D reports.
type ProfileCounts struct {
	Filters         int `json:"filters" jsonschema:"enabled native filters"`
	ExternalFilters int `json:"external_filters" jsonschema:"enabled third-party filters"`
	IPFilters       int `json:"ip_filters"`
	CustomRules     int `json:"custom_rules"`
	Services        int `json:"services" jsonschema:"services with a rule"`
	RuleFolders     int `json:"rule_folders"`
	Options         int `json:"options" jsonschema:"options set away from their default"`
}

// ListProfilesRequest filters list_profiles.
type ListProfilesRequest struct {
	Search string `json:"search,omitempty" jsonschema:"case-insensitive substring of the profile name"`
	PageRequest
}

// ListProfiles lists profiles with their summaries.
func (s *Service) ListProfiles(ctx context.Context, r ListProfilesRequest) (Page[ProfileSummary], error) {
	profiles, err := s.m.Profiles(ctx)
	if err != nil {
		return Page[ProfileSummary]{}, err
	}
	out := []ProfileSummary{}
	for _, p := range profiles {
		if contains(p.Name, r.Search) {
			out = append(out, profileSummary(p))
		}
	}
	return paginate(out, r.PageRequest)
}

func profileSummary(p management.Profile) ProfileSummary {
	sum := p.Summary
	return ProfileSummary{
		ID:      p.PK,
		Name:    p.Name,
		Updated: unixTime(int64(p.Updated)),
		Counts: ProfileCounts{
			Filters:         int(sum.Filters.Count),
			ExternalFilters: int(sum.ExternalFilters.Count),
			IPFilters:       int(sum.IPFilters.Count),
			CustomRules:     int(sum.Rules.Count),
			Services:        int(sum.Services.Count),
			RuleFolders:     int(sum.Groups.Count),
			Options:         int(sum.Options.Count),
		},
		DefaultRule: actionOf(sum.Default),
	}
}

// ProfileRequest names one profile.
type ProfileRequest struct {
	Profile string `json:"profile" jsonschema:"profile ID or exact name (case-insensitive)"`
}

// ProfileSettings are the profile-wide settings.
type ProfileSettings struct {
	Profile      Ref             `json:"profile"`
	DefaultRule  *Action         `json:"default_rule" jsonschema:"fallback for queries no rule, service or filter decides; null when unset"`
	Options      []OptionSetting `json:"options" jsonschema:"every option of the catalog with this profile's value"`
	Restrictions []Restriction   `json:"restrictions" jsonschema:"restrictions enabled on this profile"`
}

// Ref names a profile or endpoint.
type Ref struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// OptionSetting is one profile option and its effective value.
type OptionSetting struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Type        string `json:"type" jsonschema:"toggle, dropdown or field"`
	Value       string `json:"value" jsonschema:"effective value, as Control D encodes it"`
	ValueLabel  string `json:"value_label,omitempty" jsonschema:"meaning of the value, when known"`
	IsDefault   bool   `json:"is_default" jsonschema:"true when the profile does not set this option"`
	Description string `json:"description,omitempty"`
}

// Restriction is a restriction enabled on a profile.
type Restriction struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

// defaultRule returns a profile's default rule, or nil when none is set.
// GET /profiles/{id}/default answers an empty default for a redirect
// (observed), while the profile summary of GET /profiles carries it: the
// summary fills that gap. p must be freshly read.
func (s *Service) defaultRule(ctx context.Context, p management.Profile) (*management.Action, error) {
	def, err := s.m.DefaultRule(ctx, p.PK)
	if err != nil || def != nil {
		return def, err
	}
	if p.Summary.Default.Status == 1 {
		a := p.Summary.Default
		return &a, nil
	}
	return nil, nil
}

// ProfileSettings returns the default rule, options and restrictions.
func (s *Service) ProfileSettings(ctx context.Context, r ProfileRequest) (ProfileSettings, error) {
	p, err := s.resolveProfile(ctx, r.Profile)
	if err != nil {
		return ProfileSettings{}, err
	}
	def, err := s.defaultRule(ctx, p)
	if err != nil {
		return ProfileSettings{}, err
	}
	restrictions, err := s.m.ProfileRestrictions(ctx, p.PK)
	if err != nil {
		return ProfileSettings{}, err
	}
	catalog, err := s.options.get(ctx)
	if err != nil {
		return ProfileSettings{}, err
	}
	out := ProfileSettings{
		Profile:      Ref{ID: p.PK, Name: p.Name},
		Options:      optionSettings(catalog, p.Summary.Options.Data),
		Restrictions: []Restriction{},
	}
	if def != nil {
		a := actionOf(*def)
		out.DefaultRule = &a
	}
	for _, x := range restrictions {
		out.Restrictions = append(out.Restrictions, Restriction{ID: x.PK, Name: x.Name, Description: x.Description})
	}
	return out, nil
}

// optionSettings merges the catalog with the values a profile sets. Values
// set on the profile but unknown to the catalog are kept.
func optionSettings(catalog []management.Option, set []management.OptionValue) []OptionSetting {
	values := make(map[string]string, len(set))
	for _, v := range set {
		values[v.PK] = v.Value.String()
	}
	out := make([]OptionSetting, 0, len(catalog)+len(set))
	for _, o := range catalog {
		os := OptionSetting{ID: o.PK, Title: o.Title, Type: o.Type, Description: o.Description}
		if v, ok := values[o.PK]; ok {
			os.Value = v
			delete(values, o.PK)
		} else {
			os.Value, os.IsDefault = defaultValue(o), true
		}
		os.ValueLabel = valueLabel(o, os.Value)
		out = append(out, os)
	}
	for _, v := range set {
		if val, ok := values[v.PK]; ok {
			out = append(out, OptionSetting{ID: v.PK, Value: val})
		}
	}
	return out
}

// defaultValue renders a catalog default. Toggles and fields carry a scalar;
// dropdowns carry their choices, whose first entry is the default.
func defaultValue(o management.Option) string {
	raw := strings.TrimSpace(string(o.DefaultValue))
	if raw == "" || raw == "null" {
		return ""
	}
	switch raw[0] {
	case '{', '[':
		if o.Type == "dropdown" {
			return "" // choices, not a value; Control D does not mark the default
		}
		return raw
	case '"':
		var s string
		if json.Unmarshal([]byte(raw), &s) == nil {
			return s
		}
	}
	return raw
}

// valueLabel explains a value: on/off for toggles, the choice name for
// dropdowns whose choices are keyed by value. List-style choices are left
// unlabeled: how a value maps to them was not observed.
func valueLabel(o management.Option, value string) string {
	if value == "" {
		return ""
	}
	switch o.Type {
	case "toggle":
		if f, err := strconv.ParseFloat(value, 64); err == nil {
			if f == 0 {
				return "off"
			}
			return "on"
		}
	case "dropdown":
		var byKey map[string]string
		if json.Unmarshal(o.DefaultValue, &byKey) == nil {
			if l, ok := byKey[value]; ok {
				return l
			}
			// "0.70" and "0.7" are the same choice.
			if f, err := strconv.ParseFloat(value, 64); err == nil {
				for k, l := range byKey {
					if g, err := strconv.ParseFloat(k, 64); err == nil && g == f {
						return l
					}
				}
			}
		}
	}
	return ""
}
