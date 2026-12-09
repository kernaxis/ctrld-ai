package tools

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/kernaxis/ctrld-ai/internal/controld/management"
)

// Limits on custom-rule batches.
const (
	maxCreateRules = 100
	maxDeleteRules = 50
)

// RuleState is a custom rule as written and read back.
type RuleState struct {
	Pattern string `json:"pattern"`
	Action  Action `json:"action"`
	Folder  int    `json:"folder" jsonschema:"folder ID; 0 is the root"`
	Comment string `json:"comment,omitempty" jsonschema:"the rule's note; the write tools do not set it"`
}

func ruleState(r management.Rule) RuleState {
	return RuleState{Pattern: r.PK, Action: actionOf(r.Action), Folder: int(r.Group), Comment: r.Comment}
}

// sameRules compares what the write tools set: the comment is not one of
// them.
func sameRules(a, b []RuleState) bool {
	return slices.EqualFunc(a, b, func(x, y RuleState) bool {
		return x.Pattern == y.Pattern && x.Folder == y.Folder && sameAction(x.Action, y.Action)
	})
}

// rulesByPattern indexes a profile's rules.
func rulesByPattern(rules []management.Rule) map[string]management.Rule {
	m := make(map[string]management.Rule, len(rules))
	for _, r := range rules {
		m[strings.ToLower(r.PK)] = r
	}
	return m
}

// readRules reads back the listed patterns, in order. Missing patterns are
// left out.
func (s *Service) readRules(ctx context.Context, profileID string, patterns []string) ([]RuleState, error) {
	rules, err := s.m.AllRules(ctx, profileID)
	if err != nil {
		return nil, err
	}
	idx := rulesByPattern(rules)
	out := []RuleState{}
	for _, p := range patterns {
		if r, ok := idx[p]; ok {
			out = append(out, ruleState(r))
		}
	}
	return out, nil
}

// checkFolder verifies that a folder exists; 0, the root, always does.
func (s *Service) checkFolder(ctx context.Context, profileID string, folder int) (management.Group, error) {
	if folder < 0 {
		return management.Group{}, fmt.Errorf("%w: folder must not be negative", ErrInvalidArgument)
	}
	if folder == 0 {
		return management.Group{}, nil
	}
	groups, err := s.m.Groups(ctx, profileID)
	if err != nil {
		return management.Group{}, err
	}
	for _, g := range groups {
		if int(g.PK) == folder {
			return g, nil
		}
	}
	return management.Group{}, fmt.Errorf("%w: no folder %d in this profile; call list_rule_folders", ErrNotFound, folder)
}

// CreateRulesRequest is the input of create_custom_rules.
type CreateRulesRequest struct {
	ProfileRequest
	Patterns []string `json:"patterns" jsonschema:"hostnames or wildcard patterns (*.example.com, server-*.example.com), at most 100; a plain hostname also covers its subdomains"`
	ActionInput
	Folder  int   `json:"folder,omitempty" jsonschema:"folder ID from list_rule_folders (default 0, the root)"`
	Enabled *bool `json:"enabled,omitempty" jsonschema:"create the rules enabled (default true)"`
	DryRunRequest
}

// CreateCustomRules creates custom rules with one action.
func (s *Service) CreateCustomRules(ctx context.Context, r CreateRulesRequest) (WriteResult[[]RuleState], error) {
	var res WriteResult[[]RuleState]
	patterns, err := normalizePatterns(r.Patterns, maxCreateRules)
	if err != nil {
		return res, err
	}
	act, err := s.writeAction(ctx, r.ActionInput, r.Enabled == nil || *r.Enabled, "block", "bypass", "spoof", "redirect")
	if err != nil {
		return res, err
	}
	p, err := s.resolveProfile(ctx, r.Profile)
	if err != nil {
		return res, err
	}
	if _, err := s.checkFolder(ctx, p.PK, r.Folder); err != nil {
		return res, err
	}
	rules, err := s.m.AllRules(ctx, p.PK)
	if err != nil {
		return res, err
	}
	idx := rulesByPattern(rules)
	var existing []string
	for _, pt := range patterns {
		if _, ok := idx[pt]; ok {
			existing = append(existing, pt)
		}
	}
	if len(existing) > 0 {
		return res, fmt.Errorf("%w: rules already exist for %s; change them with update_custom_rule", ErrInvalidArgument, strings.Join(existing, ", "))
	}

	expected := make([]RuleState, 0, len(patterns))
	for _, pt := range patterns {
		expected = append(expected, RuleState{Pattern: pt, Action: actionOfWrite(act), Folder: r.Folder})
	}
	if r.DryRun {
		res.DryRun, res.After = true, &expected
		return res, nil
	}
	err = s.w.CreateRules(ctx, p.PK, management.RuleWrite{Hostnames: patterns, Action: act, Folder: int64(r.Folder)})
	s.audit(ctx, "create_custom_rules", err,
		[]slog.Attr{slog.String("profile", p.PK), slog.Int("rules", len(patterns)), slog.String("action", actionLabel(act.Do))},
		slog.Any("patterns", patterns))
	if err != nil {
		return res, err
	}
	after, rerr := s.readRules(ctx, p.PK, patterns)
	settle(&res, expected, &after, rerr, sameRules)
	return res, nil
}

// UpdateRuleRequest is the input of update_custom_rule.
type UpdateRuleRequest struct {
	ProfileRequest
	Pattern string `json:"pattern" jsonschema:"the rule's pattern, as list_custom_rules shows it"`
	ActionInput
	Folder  *int  `json:"folder,omitempty" jsonschema:"move the rule to this folder ID (0 is the root)"`
	Enabled *bool `json:"enabled,omitempty" jsonschema:"enable or disable the rule"`
	DryRunRequest
}

// UpdateCustomRule changes one rule's action, folder or state. Omitted
// fields keep their current value.
func (s *Service) UpdateCustomRule(ctx context.Context, r UpdateRuleRequest) (WriteResult[RuleState], error) {
	var res WriteResult[RuleState]
	pattern, err := normalizeHostname(r.Pattern, true)
	if err != nil {
		return res, err
	}
	if r.Action == "" && r.Via != "" {
		return res, fmt.Errorf("%w: via needs an action", ErrInvalidArgument)
	}
	if r.Action == "" && r.Folder == nil && r.Enabled == nil {
		return res, fmt.Errorf("%w: give an action, a folder or enabled", ErrInvalidArgument)
	}
	p, err := s.resolveProfile(ctx, r.Profile)
	if err != nil {
		return res, err
	}
	rules, err := s.m.AllRules(ctx, p.PK)
	if err != nil {
		return res, err
	}
	cur, ok := rulesByPattern(rules)[pattern]
	if !ok {
		return res, fmt.Errorf("%w: no custom rule %q in this profile; call list_custom_rules", ErrNotFound, pattern)
	}
	before := ruleState(cur)
	res.Before = &before

	want := management.ActionWrite{Do: int(cur.Action.Do), Enabled: cur.Action.Status == 1, Via: cur.Action.Via}
	if r.Enabled != nil {
		want.Enabled = *r.Enabled
	}
	if r.Action != "" {
		if want, err = s.writeAction(ctx, r.ActionInput, want.Enabled, "block", "bypass", "spoof", "redirect"); err != nil {
			return res, err
		}
	}
	folder := before.Folder
	if r.Folder != nil {
		if _, err := s.checkFolder(ctx, p.PK, *r.Folder); err != nil {
			return res, err
		}
		folder = *r.Folder
	}
	expected := RuleState{Pattern: cur.PK, Action: actionOfWrite(want), Folder: folder}
	if sameRules([]RuleState{before}, []RuleState{expected}) {
		res.Notes = append(res.Notes, noteUnchanged)
		return res, nil
	}
	if r.DryRun {
		res.DryRun, res.After = true, &expected
		return res, nil
	}
	// A state-only change goes through the status call: restating a
	// redirect rule's action is rejected by Control D.
	onlyState := expected.Folder == before.Folder && expected.Action.Do == before.Action.Do && strings.EqualFold(expected.Action.Via, before.Action.Via)
	if onlyState {
		err = s.w.SetRuleEnabled(ctx, p.PK, cur.PK, want.Enabled)
	} else {
		err = s.w.UpdateRules(ctx, p.PK, management.RuleWrite{Hostnames: []string{cur.PK}, Action: want, Folder: int64(folder)})
	}
	s.audit(ctx, "update_custom_rule", err, []slog.Attr{slog.String("profile", p.PK), slog.Int("rules", 1)}, slog.String("pattern", cur.PK))
	if err != nil {
		return res, err
	}
	var after *RuleState
	got, rerr := s.readRules(ctx, p.PK, []string{pattern})
	if len(got) == 1 {
		after = &got[0]
	}
	settle(&res, expected, after, rerr, func(a, b RuleState) bool { return sameRules([]RuleState{a}, []RuleState{b}) })
	// Whether restating a rule keeps its comment is not documented.
	if after != nil && before.Comment != "" && after.Comment == "" {
		res.Notes = append(res.Notes, "the rule's comment was cleared by the change; it was: "+before.Comment)
	}
	return res, nil
}

// CreateFolderRequest is the input of create_rule_folder.
type CreateFolderRequest struct {
	ProfileRequest
	Name    string `json:"name" jsonschema:"folder name, unique in the profile"`
	Enabled *bool  `json:"enabled,omitempty" jsonschema:"create the folder enabled (default true)"`
	DryRunRequest
}

func folderState(g management.Group) Folder {
	return Folder{ID: int(g.PK), Name: g.Name, Enabled: g.Action.Status == 1, Rules: int(g.Count)}
}

func sameFolder(a, b Folder) bool {
	return a.ID == b.ID && a.Name == b.Name && a.Enabled == b.Enabled
}

// readFolder reads back one folder, or nil when it is missing.
func (s *Service) readFolder(ctx context.Context, profileID string, id int) (*Folder, error) {
	groups, err := s.m.Groups(ctx, profileID)
	if err != nil {
		return nil, err
	}
	for _, g := range groups {
		if int(g.PK) == id {
			f := folderState(g)
			return &f, nil
		}
	}
	return nil, nil
}

// findFolder looks a folder up by name, or returns nil.
func (s *Service) findFolder(ctx context.Context, profileID, name string) (*Folder, error) {
	groups, err := s.m.Groups(ctx, profileID)
	if err != nil {
		return nil, err
	}
	for _, g := range groups {
		if strings.EqualFold(g.Name, name) {
			f := folderState(g)
			return &f, nil
		}
	}
	return nil, nil
}

// CreateRuleFolder creates an empty custom-rule folder.
func (s *Service) CreateRuleFolder(ctx context.Context, r CreateFolderRequest) (WriteResult[Folder], error) {
	var res WriteResult[Folder]
	name, err := requireName("folder", r.Name)
	if err != nil {
		return res, err
	}
	enabled := r.Enabled == nil || *r.Enabled
	p, err := s.resolveProfile(ctx, r.Profile)
	if err != nil {
		return res, err
	}
	groups, err := s.m.Groups(ctx, p.PK)
	if err != nil {
		return res, err
	}
	for _, g := range groups {
		if strings.EqualFold(g.Name, name) {
			return res, fmt.Errorf("%w: folder %q already exists (ID %d)", ErrInvalidArgument, g.Name, int(g.PK))
		}
	}
	expected := Folder{Name: name, Enabled: enabled}
	if r.DryRun {
		res.DryRun, res.After = true, &expected
		res.Notes = append(res.Notes, "the folder ID is assigned by Control D on creation")
		return res, nil
	}
	id, err := s.w.CreateFolder(ctx, p.PK, name, enabled)
	s.audit(ctx, "create_rule_folder", err, []slog.Attr{slog.String("profile", p.PK), slog.Int64("folder", id)}, slog.String("name", name))
	if errors.Is(err, management.ErrUnidentifiedResult) {
		found, rerr := s.findFolder(ctx, p.PK, name)
		if found != nil {
			expected.ID = found.ID
		}
		unidentified(&res, expected, found, rerr, sameFolder)
		return res, nil
	}
	if err != nil {
		return res, err
	}
	expected.ID = int(id)
	after, rerr := s.readFolder(ctx, p.PK, int(id))
	settle(&res, expected, after, rerr, sameFolder)
	return res, nil
}

// UpdateFolderRequest is the input of update_rule_folder.
type UpdateFolderRequest struct {
	ProfileRequest
	Folder  int    `json:"folder" jsonschema:"folder ID from list_rule_folders (not 0: the root cannot be changed)"`
	Name    string `json:"name,omitempty" jsonschema:"new name"`
	Enabled *bool  `json:"enabled,omitempty" jsonschema:"enable or disable the folder"`
	DryRunRequest
}

// UpdateRuleFolder renames a folder or changes its state.
func (s *Service) UpdateRuleFolder(ctx context.Context, r UpdateFolderRequest) (WriteResult[Folder], error) {
	var res WriteResult[Folder]
	if r.Folder <= 0 {
		return res, fmt.Errorf("%w: folder must be a folder ID from list_rule_folders; the root (0) cannot be changed", ErrInvalidArgument)
	}
	if strings.TrimSpace(r.Name) == "" && r.Enabled == nil {
		return res, fmt.Errorf("%w: give a name or enabled", ErrInvalidArgument)
	}
	p, err := s.resolveProfile(ctx, r.Profile)
	if err != nil {
		return res, err
	}
	g, err := s.checkFolder(ctx, p.PK, r.Folder)
	if err != nil {
		return res, err
	}
	before := folderState(g)
	res.Before = &before
	expected := before
	if strings.TrimSpace(r.Name) != "" {
		if expected.Name, err = requireName("folder", r.Name); err != nil {
			return res, err
		}
	}
	if r.Enabled != nil {
		expected.Enabled = *r.Enabled
	}
	if sameFolder(before, expected) {
		res.Notes = append(res.Notes, noteUnchanged)
		return res, nil
	}
	if r.DryRun {
		res.DryRun, res.After = true, &expected
		return res, nil
	}
	err = s.w.UpdateFolder(ctx, p.PK, int64(r.Folder), expected.Name, expected.Enabled)
	s.audit(ctx, "update_rule_folder", err, []slog.Attr{slog.String("profile", p.PK), slog.Int("folder", r.Folder)}, slog.String("name", expected.Name))
	if err != nil {
		return res, err
	}
	after, rerr := s.readFolder(ctx, p.PK, r.Folder)
	settle(&res, expected, after, rerr, sameFolder)
	return res, nil
}
