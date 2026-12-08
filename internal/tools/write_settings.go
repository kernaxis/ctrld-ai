package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/kernaxis/ctrld-ai/internal/controld/management"
)

// SetFilterRequest is the input of set_profile_filter.
type SetFilterRequest struct {
	ProfileRequest
	Filter  string `json:"filter" jsonschema:"filter ID from list_profile_filters (with include_disabled to see filters that are off)"`
	Enabled *bool  `json:"enabled" jsonschema:"turn the filter on (true) or off (false)"`
	Level   string `json:"level,omitempty" jsonschema:"strength level, for filters that have levels (see levels in list_profile_filters)"`
	DryRunRequest
}

// FilterState is a filter as written and read back.
type FilterState struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Source  string `json:"source" jsonschema:"native or external"`
	Enabled bool   `json:"enabled"`
	Level   string `json:"level,omitempty"`
}

func filterState(it FilterItem) FilterState {
	return FilterState{ID: it.ID, Name: it.Name, Source: it.Source, Enabled: it.Enabled, Level: it.Level}
}

// findFilter looks a filter up among the native and external ones.
func (s *Service) findFilter(ctx context.Context, profileID, id string) (FilterItem, bool, error) {
	native, err := s.m.Filters(ctx, profileID)
	if err != nil {
		return FilterItem{}, false, err
	}
	external, err := s.m.ExternalFilters(ctx, profileID)
	if err != nil {
		return FilterItem{}, false, err
	}
	for _, set := range []struct {
		fs     []management.Filter
		source string
	}{{native, "native"}, {external, "external"}} {
		for _, f := range set.fs {
			if strings.EqualFold(f.PK, id) {
				return filterItem(f, set.source), true, nil
			}
		}
	}
	return FilterItem{}, false, nil
}

// SetProfileFilter turns a filter on or off, optionally at a level.
func (s *Service) SetProfileFilter(ctx context.Context, r SetFilterRequest) (WriteResult[FilterState], error) {
	var res WriteResult[FilterState]
	if r.Enabled == nil {
		return res, fmt.Errorf("%w: enabled is required", ErrInvalidArgument)
	}
	level := strings.TrimSpace(r.Level)
	if level != "" && !*r.Enabled {
		return res, fmt.Errorf("%w: a level only applies when enabling the filter", ErrInvalidArgument)
	}
	p, err := s.resolveProfile(ctx, r.Profile)
	if err != nil {
		return res, err
	}
	cur, ok, err := s.findFilter(ctx, p.PK, strings.TrimSpace(r.Filter))
	if err != nil {
		return res, err
	}
	if !ok {
		return res, fmt.Errorf("%w: no filter %q; call list_profile_filters with include_disabled", ErrNotFound, r.Filter)
	}
	if level != "" {
		match := ""
		for _, l := range cur.Levels {
			if strings.EqualFold(l, level) {
				match = l
			}
		}
		if match == "" {
			if len(cur.Levels) == 0 {
				return res, fmt.Errorf("%w: filter %s has no levels", ErrInvalidArgument, cur.ID)
			}
			return res, fmt.Errorf("%w: filter %s has levels %s", ErrInvalidArgument, cur.ID, strings.Join(cur.Levels, ", "))
		}
		level = match
	}
	before := filterState(cur)
	res.Before = &before
	expected := before
	expected.Enabled = *r.Enabled
	if level != "" {
		expected.Level = level
	}
	same := func(a, b FilterState) bool {
		// A disabled filter's level is not meaningful.
		return a.Enabled == b.Enabled && (!a.Enabled || a.Level == "" || strings.EqualFold(a.Level, b.Level))
	}
	if before.Enabled == expected.Enabled && (level == "" || strings.EqualFold(before.Level, level)) {
		res.Notes = append(res.Notes, noteUnchanged)
		return res, nil
	}
	if r.DryRun {
		res.DryRun, res.After = true, &expected
		return res, nil
	}
	err = s.w.SetFilter(ctx, p.PK, cur.ID, *r.Enabled, level)
	s.audit(ctx, "set_profile_filter", err, []slog.Attr{slog.String("profile", p.PK), slog.String("filter", cur.ID), slog.Bool("enabled", *r.Enabled)})
	if err != nil {
		return res, err
	}
	var after *FilterState
	got, found, rerr := s.findFilter(ctx, p.PK, cur.ID)
	if found {
		st := filterState(got)
		after = &st
	}
	settle(&res, expected, after, rerr, same)
	return res, nil
}

// SetServiceRequest is the input of set_profile_service.
type SetServiceRequest struct {
	ProfileRequest
	Service string `json:"service" jsonschema:"service ID from search_services"`
	ActionInput
	Enabled *bool `json:"enabled,omitempty" jsonschema:"enable or disable the rule (default true when an action is given); a disabled rule is not a bypass"`
	DryRunRequest
}

// ServiceState is a profile's rule for a service.
type ServiceState struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Action *Action `json:"action,omitempty" jsonschema:"absent when the profile has no rule for the service"`
}

func sameService(a, b ServiceState) bool {
	if a.Action == nil || b.Action == nil {
		return a.Action == nil && b.Action == nil
	}
	return sameAction(*a.Action, *b.Action)
}

// profileService returns a profile's rule for a service, if any.
func (s *Service) profileService(ctx context.Context, profileID, serviceID string) (*Action, error) {
	svcs, err := s.m.ProfileServices(ctx, profileID)
	if err != nil {
		return nil, err
	}
	for _, sv := range svcs {
		if strings.EqualFold(string(sv.PK), serviceID) && sv.Action != nil {
			a := actionOf(*sv.Action)
			return &a, nil
		}
	}
	return nil, nil
}

// SetProfileService sets or toggles a profile's rule for a service.
func (s *Service) SetProfileService(ctx context.Context, r SetServiceRequest) (WriteResult[ServiceState], error) {
	var res WriteResult[ServiceState]
	if r.Action == "" && r.Via != "" {
		return res, fmt.Errorf("%w: via needs an action", ErrInvalidArgument)
	}
	if r.Action == "" && r.Enabled == nil {
		return res, fmt.Errorf("%w: give an action, or enabled to toggle the existing rule", ErrInvalidArgument)
	}
	catalog, err := s.services.get(ctx)
	if err != nil {
		return res, err
	}
	var svc *management.Service
	for i := range catalog {
		if strings.EqualFold(string(catalog[i].PK), strings.TrimSpace(r.Service)) {
			svc = &catalog[i]
			break
		}
	}
	if svc == nil {
		return res, fmt.Errorf("%w: no service %q in the catalog; call search_services", ErrNotFound, r.Service)
	}
	p, err := s.resolveProfile(ctx, r.Profile)
	if err != nil {
		return res, err
	}
	cur, err := s.profileService(ctx, p.PK, string(svc.PK))
	if err != nil {
		return res, err
	}
	before := ServiceState{ID: string(svc.PK), Name: string(svc.Name), Action: cur}
	res.Before = &before

	var want management.ActionWrite
	switch {
	case r.Action != "":
		if want, err = s.writeAction(ctx, r.ActionInput, r.Enabled == nil || *r.Enabled, "block", "bypass", "redirect"); err != nil {
			return res, err
		}
	case cur == nil:
		return res, fmt.Errorf("%w: the profile has no rule for %s to toggle; give an action", ErrInvalidArgument, svc.PK)
	default:
		want = management.ActionWrite{Do: cur.Do, Enabled: *r.Enabled, Via: cur.Via}
	}
	a := actionOfWrite(want)
	expected := ServiceState{ID: before.ID, Name: before.Name, Action: &a}
	if sameService(before, expected) {
		res.Notes = append(res.Notes, noteUnchanged)
		return res, nil
	}
	if r.DryRun {
		res.DryRun, res.After = true, &expected
		return res, nil
	}
	err = s.w.SetService(ctx, p.PK, string(svc.PK), want)
	s.audit(ctx, "set_profile_service", err, []slog.Attr{
		slog.String("profile", p.PK), slog.String("service", string(svc.PK)),
		slog.String("action", actionLabel(want.Do)), slog.Bool("enabled", want.Enabled),
	})
	if err != nil {
		return res, err
	}
	got, rerr := s.profileService(ctx, p.PK, string(svc.PK))
	settle(&res, expected, &ServiceState{ID: before.ID, Name: before.Name, Action: got}, rerr, sameService)
	return res, nil
}

// SetDefaultRuleRequest is the input of set_default_rule.
type SetDefaultRuleRequest struct {
	ProfileRequest
	ActionInput
	DryRunRequest
}

// DefaultRuleState is a profile's default rule.
type DefaultRuleState struct {
	Profile Ref     `json:"profile"`
	Action  *Action `json:"action" jsonschema:"null when unset (Control D then bypasses)"`
}

func sameDefault(a, b DefaultRuleState) bool {
	if a.Action == nil || b.Action == nil {
		return a.Action == nil && b.Action == nil
	}
	return a.Action.Do == b.Action.Do && strings.EqualFold(a.Action.Via, b.Action.Via)
}

func (s *Service) readDefault(ctx context.Context, p management.Profile) (DefaultRuleState, error) {
	def, err := s.defaultRule(ctx, p)
	if err != nil {
		return DefaultRuleState{}, err
	}
	st := DefaultRuleState{Profile: Ref{ID: p.PK, Name: p.Name}}
	if def != nil {
		a := actionOf(*def)
		st.Action = &a
	}
	return st, nil
}

// SetDefaultRule sets the action for queries nothing else decides.
func (s *Service) SetDefaultRule(ctx context.Context, r SetDefaultRuleRequest) (WriteResult[DefaultRuleState], error) {
	var res WriteResult[DefaultRuleState]
	want, err := s.writeAction(ctx, r.ActionInput, true, "block", "bypass", "redirect")
	if err != nil {
		return res, err
	}
	p, err := s.resolveProfile(ctx, r.Profile)
	if err != nil {
		return res, err
	}
	before, err := s.readDefault(ctx, p)
	if err != nil {
		return res, err
	}
	res.Before = &before
	a := actionOfWrite(want)
	expected := DefaultRuleState{Profile: before.Profile, Action: &a}
	if sameDefault(before, expected) {
		res.Notes = append(res.Notes, noteUnchanged)
		return res, nil
	}
	if want.Do == 0 {
		res.Notes = append(res.Notes, "block as default rule blocks every domain no custom rule, service or filter bypasses, for every endpoint enforcing this profile")
	}
	if r.DryRun {
		res.DryRun, res.After = true, &expected
		return res, nil
	}
	err = s.w.SetDefaultRule(ctx, p.PK, want)
	s.audit(ctx, "set_default_rule", err, []slog.Attr{slog.String("profile", p.PK), slog.String("action", actionLabel(want.Do))})
	if err != nil {
		return res, err
	}
	// The profile is read again: its summary is part of the default rule.
	var after DefaultRuleState
	fresh, rerr := s.resolveProfile(ctx, p.PK)
	if rerr == nil {
		after, rerr = s.readDefault(ctx, fresh)
	}
	settle(&res, expected, &after, rerr, sameDefault)
	return res, nil
}

// SetOptionRequest is the input of set_profile_option.
type SetOptionRequest struct {
	ProfileRequest
	Option  string `json:"option" jsonschema:"option ID from get_profile_settings"`
	Enabled *bool  `json:"enabled" jsonschema:"true sets the option (with value for dropdowns and fields); false turns it off and back to its default"`
	Value   string `json:"value,omitempty" jsonschema:"value for dropdown and field options, as get_profile_settings encodes it; not used for toggles"`
	DryRunRequest
}

// OptionState is a profile option as written and read back.
type OptionState struct {
	ID        string `json:"id"`
	Title     string `json:"title,omitempty"`
	Type      string `json:"type,omitempty"`
	IsDefault bool   `json:"is_default" jsonschema:"true when the profile does not set the option"`
	Value     string `json:"value,omitempty" jsonschema:"value set on the profile"`
}

func sameOption(a, b OptionState) bool {
	if a.IsDefault || b.IsDefault {
		return a.IsDefault == b.IsDefault
	}
	return a.Value == "" || sameNumber(a.Value, b.Value)
}

// sameNumber compares option values, which Control D stores as numbers
// ("0.7" and "0.70" are equal).
func sameNumber(a, b string) bool {
	if a == b {
		return true
	}
	x, err1 := strconv.ParseFloat(a, 64)
	y, err2 := strconv.ParseFloat(b, 64)
	return err1 == nil && err2 == nil && x == y
}

func optionState(o management.Option, set []management.OptionValue) OptionState {
	st := OptionState{ID: o.PK, Title: o.Title, Type: o.Type, IsDefault: true}
	for _, v := range set {
		if v.PK == o.PK {
			st.IsDefault, st.Value = false, v.Value.String()
		}
	}
	return st
}

// readOption reads back one option of a profile.
func (s *Service) readOption(ctx context.Context, profileID string, o management.Option) (*OptionState, error) {
	profiles, err := s.m.Profiles(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range profiles {
		if p.PK == profileID {
			st := optionState(o, p.Summary.Options.Data)
			return &st, nil
		}
	}
	return nil, nil
}

// SetProfileOption sets a profile option or turns it off.
func (s *Service) SetProfileOption(ctx context.Context, r SetOptionRequest) (WriteResult[OptionState], error) {
	var res WriteResult[OptionState]
	if r.Enabled == nil {
		return res, fmt.Errorf("%w: enabled is required", ErrInvalidArgument)
	}
	catalog, err := s.options.get(ctx)
	if err != nil {
		return res, err
	}
	var opt *management.Option
	for i := range catalog {
		if strings.EqualFold(catalog[i].PK, strings.TrimSpace(r.Option)) {
			opt = &catalog[i]
		}
	}
	if opt == nil {
		return res, fmt.Errorf("%w: no option %q; call get_profile_settings", ErrNotFound, r.Option)
	}
	value := strings.TrimSpace(r.Value)
	switch {
	case !*r.Enabled && value != "":
		return res, fmt.Errorf("%w: value is only used when enabling the option", ErrInvalidArgument)
	case *r.Enabled && opt.Type == "toggle" && value != "":
		return res, fmt.Errorf("%w: %s is a toggle: set enabled, without value", ErrInvalidArgument, opt.PK)
	case *r.Enabled && opt.Type != "toggle" && value == "":
		return res, fmt.Errorf("%w: %s is a %s: give a value", ErrInvalidArgument, opt.PK, opt.Type)
	}
	if *r.Enabled && opt.Type == "dropdown" {
		if value, err = dropdownValue(*opt, value); err != nil {
			return res, err
		}
	}
	p, err := s.resolveProfile(ctx, r.Profile)
	if err != nil {
		return res, err
	}
	before := optionState(*opt, p.Summary.Options.Data)
	res.Before = &before
	expected := OptionState{ID: opt.PK, Title: opt.Title, Type: opt.Type, IsDefault: !*r.Enabled, Value: value}
	if *r.Enabled && opt.Type == "toggle" {
		expected.Value = "1"
	}
	if sameOption(expected, before) {
		res.Notes = append(res.Notes, noteUnchanged)
		return res, nil
	}
	if r.DryRun {
		res.DryRun, res.After = true, &expected
		return res, nil
	}
	err = s.w.SetOption(ctx, p.PK, opt.PK, *r.Enabled, value)
	s.audit(ctx, "set_profile_option", err, []slog.Attr{slog.String("profile", p.PK), slog.String("option", opt.PK), slog.Bool("enabled", *r.Enabled)})
	if err != nil {
		return res, err
	}
	after, rerr := s.readOption(ctx, p.PK, *opt)
	settle(&res, expected, after, rerr, sameOption)
	return res, nil
}

// dropdownValue checks a value against dropdown choices keyed by value. A
// list of choices is passed through: how a value maps to it was not
// observed.
func dropdownValue(o management.Option, value string) (string, error) {
	var byKey map[string]string
	if json.Unmarshal(o.DefaultValue, &byKey) != nil || len(byKey) == 0 {
		return value, nil
	}
	choices := make([]string, 0, len(byKey))
	for k, label := range byKey {
		if sameNumber(k, value) || strings.EqualFold(label, value) {
			return k, nil
		}
		choices = append(choices, k+" ("+label+")")
	}
	return "", fmt.Errorf("%w: %s accepts %s", ErrInvalidArgument, o.PK, strings.Join(slices.Sorted(slices.Values(choices)), ", "))
}
