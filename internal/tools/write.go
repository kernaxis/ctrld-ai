package tools

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strings"

	"github.com/kernaxis/ctrld-ai/internal/controld/management"
	"github.com/kernaxis/ctrld-ai/internal/httpserver"
)

// Writer is the subset of the Management API the write tools use.
// *management.Writer implements it. It only writes: every read, including
// previews and read-backs, goes through Management with the READ token.
type Writer interface {
	CreateRules(ctx context.Context, profileID string, r management.RuleWrite) error
	UpdateRules(ctx context.Context, profileID string, r management.RuleWrite) error
	SetRuleEnabled(ctx context.Context, profileID, hostname string, enabled bool) error
	CreateFolder(ctx context.Context, profileID, name string, enabled bool) (int64, error)
	UpdateFolder(ctx context.Context, profileID string, folder int64, name string, enabled bool) error
	SetFilter(ctx context.Context, profileID, filterID string, enabled bool, level string) error
	SetService(ctx context.Context, profileID, serviceID string, a management.ActionWrite) error
	SetDefaultRule(ctx context.Context, profileID string, a management.ActionWrite) error
	SetOption(ctx context.Context, profileID, optionID string, enabled bool, value string) error
	CreateProfile(ctx context.Context, name, cloneFrom string) (*management.Profile, error)
	RenameProfile(ctx context.Context, profileID, name string) error
	CreateDevice(ctx context.Context, d management.DeviceWrite) (*management.Device, error)
	UpdateDevice(ctx context.Context, deviceID string, d management.DeviceUpdate) error
}

// Destructive is the subset of the Management API the destructive tools
// use. *management.Destructive implements it.
type Destructive interface {
	DeleteRule(ctx context.Context, profileID, hostname string) error
	DeleteFolder(ctx context.Context, profileID string, folder int64) error
	DeleteProfile(ctx context.Context, profileID string) error
	DeleteDevice(ctx context.Context, deviceID string) error
}

// HasWrites reports whether the write tools can be offered.
func (s *Service) HasWrites() bool { return s.w != nil }

// HasDestructive reports whether the destructive tools can be offered.
func (s *Service) HasDestructive() bool { return s.d != nil }

// WriteResult reports a write. A write that reached Control D is never
// reported as an error afterwards, even when the read-back fails: the model
// must not retry a change that may have been applied.
type WriteResult[T any] struct {
	Applied        bool     `json:"applied" jsonschema:"true when Control D was changed; false for a dry run or when nothing needed to change"`
	DryRun         bool     `json:"dry_run,omitempty"`
	Before         *T       `json:"before,omitempty" jsonschema:"state before the change, read from Control D; absent for a creation"`
	After          *T       `json:"after,omitempty" jsonschema:"after a change, the state read back from Control D; for a dry run, the expected state"`
	MatchesRequest *bool    `json:"matches_request,omitempty" jsonschema:"after a change, whether the state read back is the one requested"`
	Notes          []string `json:"notes,omitempty"`
}

// DryRunRequest is embedded by every write request.
type DryRunRequest struct {
	DryRun bool `json:"dry_run,omitempty" jsonschema:"return the expected result without changing anything"`
}

// Notes shared by the write results.
const (
	noteUnchanged = "nothing to change: Control D already has the requested state"
	noteMismatch  = "Control D reports a state that differs from the request; check after"
)

func noteReadBack(err error) string {
	return "the change was sent and accepted, but reading it back failed (" + err.Error() + "); do not repeat the call, read the state with a list tool"
}

// unidentified reports a creation that Control D accepted without saying
// what it created (management.ErrUnidentifiedResult). It is applied, never
// an error the model could retry; found is the item located by name in the
// read-back, nil when none was.
func unidentified[T any](res *WriteResult[T], expected T, found *T, readErr error, same func(a, b T) bool) {
	res.Notes = append(res.Notes, "Control D accepted the creation but its response did not identify the new item, so it was looked up by name; do not repeat the creation")
	if readErr == nil && found == nil {
		res.Applied = true
		res.Notes = append(res.Notes, "no item of that name was found when reading back; check with a list tool before creating it again")
		return
	}
	settle(res, expected, found, readErr, same)
}

// settle fills the result of an applied write from its read-back.
func settle[T any](res *WriteResult[T], expected T, after *T, readErr error, same func(a, b T) bool) {
	res.Applied = true
	if readErr != nil {
		res.Notes = append(res.Notes, noteReadBack(readErr))
		return
	}
	res.After = after
	ok := after != nil && same(expected, *after)
	res.MatchesRequest = &ok
	if !ok {
		res.Notes = append(res.Notes, noteMismatch)
	}
}

// audit logs one line per write that reached Control D, or failed doing so.
// Resource IDs are logged; patterns and names only at debug level, like
// every other tool argument.
func (s *Service) audit(ctx context.Context, tool string, err error, attrs []slog.Attr, detail ...slog.Attr) {
	base := []slog.Attr{
		slog.String("tool", tool),
		slog.String("request_id", httpserver.RequestIDFromContext(ctx)),
	}
	base = append(base, attrs...)
	level, outcome := slog.LevelInfo, "ok"
	if err != nil {
		level, outcome = slog.LevelWarn, "error"
		base = append(base, slog.String("error", err.Error()))
	}
	base = append(base, slog.String("outcome", outcome))
	s.log.LogAttrs(ctx, level, "control d write", base...)
	if len(detail) > 0 {
		s.log.LogAttrs(ctx, slog.LevelDebug, "control d write detail", append([]slog.Attr{slog.String("tool", tool)}, detail...)...)
	}
}

// ActionInput is a rule decision given by the model.
type ActionInput struct {
	Action string `json:"action,omitempty" jsonschema:"block, bypass, spoof or redirect"`
	Via    string `json:"via,omitempty" jsonschema:"for spoof: the IP address or hostname to answer with; for redirect: a proxy location ID from list_proxies; empty otherwise"`
}

// writeAction validates an action and its target. allowed lists the
// accepted labels.
func (s *Service) writeAction(ctx context.Context, in ActionInput, enabled bool, allowed ...string) (management.ActionWrite, error) {
	label := strings.ToLower(strings.TrimSpace(in.Action))
	if !slices.Contains(allowed, label) {
		return management.ActionWrite{}, fmt.Errorf("%w: action must be one of %s", ErrInvalidArgument, strings.Join(allowed, ", "))
	}
	do, err := actionCode(label)
	if err != nil {
		return management.ActionWrite{}, err
	}
	via := strings.TrimSpace(in.Via)
	switch do {
	case 0, 1:
		if via != "" {
			return management.ActionWrite{}, fmt.Errorf("%w: via is only used with spoof and redirect", ErrInvalidArgument)
		}
	case 2:
		if via == "" {
			return management.ActionWrite{}, fmt.Errorf("%w: spoof needs via, the IP address or hostname to answer with", ErrInvalidArgument)
		}
		if net.ParseIP(via) == nil {
			if via, err = normalizeHostname(via, false); err != nil {
				return management.ActionWrite{}, fmt.Errorf("%w: via must be an IP address or a hostname", ErrInvalidArgument)
			}
		}
	case 3:
		if via == "" {
			return management.ActionWrite{}, fmt.Errorf("%w: redirect needs via, a proxy location ID from list_proxies", ErrInvalidArgument)
		}
		if via, err = s.proxyID(ctx, via); err != nil {
			return management.ActionWrite{}, err
		}
	}
	return management.ActionWrite{Do: do, Enabled: enabled, Via: via}, nil
}

// proxyID returns the catalog spelling of a proxy location ID.
func (s *Service) proxyID(ctx context.Context, ref string) (string, error) {
	proxies, err := s.proxies.get(ctx)
	if err != nil {
		return "", err
	}
	for _, p := range proxies {
		if strings.EqualFold(p.PK, ref) {
			return p.PK, nil
		}
	}
	return "", fmt.Errorf("%w: no proxy location %q; call list_proxies to see the available ones", ErrNotFound, ref)
}

func actionOfWrite(a management.ActionWrite) Action {
	return Action{Do: a.Do, Label: actionLabel(a.Do), Enabled: a.Enabled, Via: a.Via}
}

// sameAction compares decisions as Control D stores them.
func sameAction(a, b Action) bool {
	return a.Do == b.Do && a.Enabled == b.Enabled && strings.EqualFold(a.Via, b.Via)
}

const maxHostnameLength = 253

// normalizeHostname lowercases a hostname and checks its syntax. With
// wildcards, "*" may appear in any label (Control D accepts infix wildcards
// such as server-*.example.com). Internationalized names must be given in
// their punycode (xn--) form: converting them would need a new dependency.
func normalizeHostname(h string, wildcards bool) (string, error) {
	h = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".")
	if h == "" {
		return "", fmt.Errorf("%w: empty hostname", ErrInvalidArgument)
	}
	if len(h) > maxHostnameLength {
		return "", fmt.Errorf("%w: %q is longer than %d characters", ErrInvalidArgument, h, maxHostnameLength)
	}
	hasName := false
	for label := range strings.SplitSeq(h, ".") {
		if label == "" || len(label) > 63 {
			return "", fmt.Errorf("%w: %q has an empty or too long label", ErrInvalidArgument, h)
		}
		for _, c := range label {
			switch {
			case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
				hasName = true
			case c == '-', c == '_':
			case c == '*' && wildcards:
			case c > 127:
				return "", fmt.Errorf("%w: %q is not ASCII; give internationalized names in their punycode (xn--) form", ErrInvalidArgument, h)
			default:
				return "", fmt.Errorf("%w: %q contains %q, which is not valid in a hostname", ErrInvalidArgument, h, c)
			}
		}
	}
	if !hasName {
		return "", fmt.Errorf("%w: %q matches no hostname", ErrInvalidArgument, h)
	}
	return h, nil
}

// normalizePatterns validates custom-rule patterns, dropping duplicates.
func normalizePatterns(in []string, maxCount int) ([]string, error) {
	if len(in) == 0 {
		return nil, fmt.Errorf("%w: give at least one pattern", ErrInvalidArgument)
	}
	if len(in) > maxCount {
		return nil, fmt.Errorf("%w: at most %d patterns per call", ErrInvalidArgument, maxCount)
	}
	out := make([]string, 0, len(in))
	for _, p := range in {
		n, err := normalizeHostname(p, true)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out, nil
}

// requireName trims a display name and checks it is usable.
func requireName(kind, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("%w: %s name is required", ErrInvalidArgument, kind)
	}
	if len(name) > 100 {
		return "", fmt.Errorf("%w: %s name is longer than 100 characters", ErrInvalidArgument, kind)
	}
	return name, nil
}
