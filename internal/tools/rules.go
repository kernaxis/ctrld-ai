package tools

import (
	"context"
	"fmt"
	"strings"
)

// Folder is a custom-rule folder.
type Folder struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Rules   int    `json:"rules"`
}

// ListFoldersResult lists a profile's folders.
type ListFoldersResult struct {
	Profile Ref      `json:"profile"`
	Folders []Folder `json:"folders" jsonschema:"folders; rules outside any folder are in the root (folder 0)"`
}

// ListRuleFolders lists a profile's custom-rule folders.
func (s *Service) ListRuleFolders(ctx context.Context, r ProfileRequest) (ListFoldersResult, error) {
	p, err := s.resolveProfile(ctx, r.Profile)
	if err != nil {
		return ListFoldersResult{}, err
	}
	groups, err := s.m.Groups(ctx, p.PK)
	if err != nil {
		return ListFoldersResult{}, err
	}
	out := ListFoldersResult{Profile: Ref{ID: p.PK, Name: p.Name}, Folders: []Folder{}}
	for _, g := range groups {
		out.Folders = append(out.Folders, Folder{ID: int(g.PK), Name: g.Name, Enabled: g.Action.Status == 1, Rules: int(g.Count)})
	}
	return out, nil
}

// RuleItem is a custom rule.
type RuleItem struct {
	Pattern string `json:"pattern" jsonschema:"hostname or wildcard pattern"`
	Action  Action `json:"action"`
	Folder  int    `json:"folder" jsonschema:"folder ID; 0 is the root"`
	Order   int    `json:"order"`
	Comment string `json:"comment,omitempty" jsonschema:"the rule's note, written by the account owner"`
}

// ListRulesRequest filters list_custom_rules.
type ListRulesRequest struct {
	ProfileRequest
	Folder  *int   `json:"folder,omitempty" jsonschema:"only rules of this folder ID (0 for the root)"`
	Search  string `json:"search,omitempty" jsonschema:"case-insensitive substring of the pattern or of the comment"`
	Action  string `json:"action,omitempty" jsonschema:"only rules with this action: block, bypass, spoof or redirect"`
	Enabled *bool  `json:"enabled,omitempty" jsonschema:"only enabled (true) or disabled (false) rules"`
	PageRequest
}

// ListCustomRules lists a profile's custom rules across folders.
func (s *Service) ListCustomRules(ctx context.Context, r ListRulesRequest) (Page[RuleItem], error) {
	want := -1
	if a := strings.ToLower(strings.TrimSpace(r.Action)); a != "" {
		do, err := actionCode(a)
		if err != nil {
			return Page[RuleItem]{}, err
		}
		want = do
	}
	if r.Folder != nil && *r.Folder < 0 {
		return Page[RuleItem]{}, fmt.Errorf("%w: folder must not be negative", ErrInvalidArgument)
	}
	p, err := s.resolveProfile(ctx, r.Profile)
	if err != nil {
		return Page[RuleItem]{}, err
	}
	rules, err := s.m.AllRules(ctx, p.PK)
	if err != nil {
		return Page[RuleItem]{}, err
	}
	out := []RuleItem{}
	for _, rl := range rules {
		it := RuleItem{Pattern: rl.PK, Action: actionOf(rl.Action), Folder: int(rl.Group), Order: int(rl.Order), Comment: rl.Comment}
		switch {
		case r.Folder != nil && it.Folder != *r.Folder,
			want >= 0 && it.Action.Do != want,
			r.Enabled != nil && it.Action.Enabled != *r.Enabled,
			!contains(it.Pattern, r.Search) && !contains(it.Comment, r.Search):
			continue
		}
		out = append(out, it)
	}
	return paginate(out, r.PageRequest)
}
