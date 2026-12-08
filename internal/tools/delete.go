package tools

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
)

// DeleteResult reports a two-step destructive call: the first call returns
// the preview and a confirmation token, the second deletes.
type DeleteResult[T any] struct {
	Deleted           bool       `json:"deleted"`
	Preview           T          `json:"preview" jsonschema:"what is (or was) deleted, read from Control D"`
	ConfirmationToken string     `json:"confirmation_token,omitempty" jsonschema:"pass it back with the same arguments to delete"`
	ExpiresAt         *time.Time `json:"expires_at,omitempty"`
	Next              string     `json:"next,omitempty"`
	Notes             []string   `json:"notes,omitempty"`
}

// ConfirmRequest is embedded by every destructive request.
type ConfirmRequest struct {
	ConfirmationToken string `json:"confirmation_token,omitempty" jsonschema:"omit to get a preview and a token; pass the token from the preview to delete"`
}

const nextStep = "show the preview to the user; to delete, call this tool again with the same arguments and confirmation_token"

// twoStep runs the preview or the confirmed deletion. args are the
// resolved arguments and fingerprint the state the token is bound to.
func twoStep[T any](ctx context.Context, s *Service, tool, token string, args, fingerprint any, preview T, del func() error, attrs []slog.Attr) (DeleteResult[T], error) {
	res := DeleteResult[T]{Preview: preview}
	if strings.TrimSpace(token) == "" {
		tok, exp, err := s.confirm.issue(tool, args, fingerprint)
		if err != nil {
			return res, err
		}
		res.ConfirmationToken, res.ExpiresAt, res.Next = tok, &exp, nextStep
		return res, nil
	}
	if err := s.confirm.check(token, tool, args, fingerprint); err != nil {
		return res, err
	}
	err := del()
	s.audit(ctx, tool, err, attrs)
	if err != nil {
		return res, err
	}
	res.Deleted = true
	return res, nil
}

// DeleteRulesRequest is the input of delete_custom_rules.
type DeleteRulesRequest struct {
	ProfileRequest
	Patterns []string `json:"patterns" jsonschema:"patterns of the rules to delete, as list_custom_rules shows them, at most 50"`
	ConfirmRequest
}

// RulesPreview lists the rules a deletion removes.
type RulesPreview struct {
	Profile Ref         `json:"profile"`
	Rules   []RuleState `json:"rules"`
}

// DeleteCustomRules deletes custom rules, after a preview.
func (s *Service) DeleteCustomRules(ctx context.Context, r DeleteRulesRequest) (DeleteResult[RulesPreview], error) {
	var res DeleteResult[RulesPreview]
	patterns, err := normalizePatterns(r.Patterns, maxDeleteRules)
	if err != nil {
		return res, err
	}
	// Sorted, so that the token does not depend on the order given.
	slices.Sort(patterns)
	p, err := s.resolveProfile(ctx, r.Profile)
	if err != nil {
		return res, err
	}
	rules, err := s.readRules(ctx, p.PK, patterns)
	if err != nil {
		return res, err
	}
	if len(rules) != len(patterns) {
		var missing []string
		for _, pt := range patterns {
			if !slices.ContainsFunc(rules, func(x RuleState) bool { return strings.EqualFold(x.Pattern, pt) }) {
				missing = append(missing, pt)
			}
		}
		return res, fmt.Errorf("%w: no custom rule %s in this profile; call list_custom_rules", ErrNotFound, strings.Join(missing, ", "))
	}
	preview := RulesPreview{Profile: Ref{ID: p.PK, Name: p.Name}, Rules: rules}
	args := struct {
		Profile  string
		Patterns []string
	}{p.PK, patterns}

	// Rules are deleted one by one, the observed call. A failure stops the
	// loop and says what was already deleted.
	var deleted []string
	del := func() error {
		for _, rl := range rules {
			if err := s.d.DeleteRule(ctx, p.PK, rl.Pattern); err != nil {
				if len(deleted) > 0 {
					return fmt.Errorf("deleted %s, then failed on %s: %w", strings.Join(deleted, ", "), rl.Pattern, err)
				}
				return err
			}
			deleted = append(deleted, rl.Pattern)
		}
		return nil
	}
	res, err = twoStep(ctx, s, "delete_custom_rules", r.ConfirmationToken, args, rules, preview, del,
		[]slog.Attr{slog.String("profile", p.PK), slog.Int("rules", len(rules))})
	if err != nil || !res.Deleted {
		return res, err
	}
	if left, rerr := s.readRules(ctx, p.PK, patterns); rerr != nil {
		res.Notes = append(res.Notes, noteReadBack(rerr))
	} else if len(left) > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("Control D still lists %d of the deleted rules", len(left)))
	}
	return res, nil
}

// DeleteFolderRequest is the input of delete_rule_folder.
type DeleteFolderRequest struct {
	ProfileRequest
	Folder int `json:"folder" jsonschema:"folder ID from list_rule_folders (not 0: the root cannot be deleted)"`
	ConfirmRequest
}

// FolderPreview is a folder with the rules deleted along with it.
type FolderPreview struct {
	Profile Ref         `json:"profile"`
	Folder  Folder      `json:"folder"`
	Rules   []RuleState `json:"rules" jsonschema:"rules deleted with the folder, at most 50 listed"`
	Total   int         `json:"total_rules"`
}

const maxPreviewRules = 50

// DeleteRuleFolder deletes a folder and every rule in it, after a preview.
func (s *Service) DeleteRuleFolder(ctx context.Context, r DeleteFolderRequest) (DeleteResult[FolderPreview], error) {
	var res DeleteResult[FolderPreview]
	if r.Folder <= 0 {
		return res, fmt.Errorf("%w: folder must be a folder ID from list_rule_folders; the root (0) cannot be deleted", ErrInvalidArgument)
	}
	p, err := s.resolveProfile(ctx, r.Profile)
	if err != nil {
		return res, err
	}
	g, err := s.checkFolder(ctx, p.PK, r.Folder)
	if err != nil {
		return res, err
	}
	all, err := s.m.AllRules(ctx, p.PK)
	if err != nil {
		return res, err
	}
	var inside []RuleState
	for _, rl := range all {
		if int(rl.Group) == r.Folder {
			inside = append(inside, ruleState(rl))
		}
	}
	preview := FolderPreview{Profile: Ref{ID: p.PK, Name: p.Name}, Folder: folderState(g), Rules: inside, Total: len(inside)}
	if len(inside) > maxPreviewRules {
		preview.Rules = inside[:maxPreviewRules]
	}
	if preview.Rules == nil {
		preview.Rules = []RuleState{}
	}
	args := struct {
		Profile string
		Folder  int
	}{p.PK, r.Folder}
	res, err = twoStep(ctx, s, "delete_rule_folder", r.ConfirmationToken, args, struct {
		Folder Folder
		Rules  []RuleState
	}{preview.Folder, inside}, preview,
		func() error { return s.d.DeleteFolder(ctx, p.PK, int64(r.Folder)) },
		[]slog.Attr{slog.String("profile", p.PK), slog.Int("folder", r.Folder), slog.Int("rules", len(inside))})
	if err == nil && !res.Deleted && len(inside) > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("deleting the folder also deletes its %d rules", len(inside)))
	}
	return res, err
}

// DeleteProfileRequest is the input of delete_profile.
type DeleteProfileRequest struct {
	ProfileRequest
	ConfirmRequest
}

// ProfilePreview is a profile about to be deleted.
type ProfilePreview struct {
	Profile ProfileSummary `json:"profile"`
}

// DeleteProfile deletes a profile no endpoint enforces, after a preview.
func (s *Service) DeleteProfile(ctx context.Context, r DeleteProfileRequest) (DeleteResult[ProfilePreview], error) {
	var res DeleteResult[ProfilePreview]
	p, err := s.resolveProfile(ctx, r.Profile)
	if err != nil {
		return res, err
	}
	devices, err := s.m.Devices(ctx)
	if err != nil {
		return res, err
	}
	var users []string
	for _, d := range devices {
		if enforces(d, p.PK) {
			users = append(users, fmt.Sprintf("%s (%s)", d.Name, d.PK))
		}
	}
	if len(users) > 0 {
		return res, fmt.Errorf("%w: profile %s is enforced by %s; Control D only deletes a profile no endpoint enforces: change those endpoints first", ErrInvalidArgument, p.Name, strings.Join(users, ", "))
	}
	// The summary keeps the profile's update time: the counts alone miss a
	// configuration change that keeps them, and the token must then expire.
	preview := ProfilePreview{Profile: profileSummary(p)}
	return twoStep(ctx, s, "delete_profile", r.ConfirmationToken, p.PK, preview.Profile, preview,
		func() error { return s.d.DeleteProfile(ctx, p.PK) },
		[]slog.Attr{slog.String("profile", p.PK)})
}

// DeleteEndpointRequest is the input of delete_endpoint.
type DeleteEndpointRequest struct {
	EndpointRequest
	ConfirmRequest
}

// EndpointPreview is an endpoint about to be deleted.
type EndpointPreview struct {
	Endpoint EndpointItem `json:"endpoint"`
	Warning  string       `json:"warning"`
}

// DeleteEndpoint deletes an endpoint, after a preview.
func (s *Service) DeleteEndpoint(ctx context.Context, r DeleteEndpointRequest) (DeleteResult[EndpointPreview], error) {
	d, err := s.resolveEndpoint(ctx, r.Endpoint)
	if err != nil {
		return DeleteResult[EndpointPreview]{}, err
	}
	it := endpointItem(d)
	preview := EndpointPreview{
		Endpoint: it,
		Warning:  "every device using this endpoint's resolvers stops resolving DNS through Control D; the resolver addresses cannot be recovered",
	}
	// The client count moves on its own: bind the token to what identifies
	// the endpoint and its policy.
	fp := endpointState(d)
	return twoStep(ctx, s, "delete_endpoint", r.ConfirmationToken, d.PK, fp, preview,
		func() error { return s.d.DeleteDevice(ctx, d.PK) },
		[]slog.Attr{slog.String("endpoint", d.PK)})
}
