package diagnostics

import (
	"fmt"
	"strings"
)

// ActionLabel names Control D action codes (docs/controld-api).
func ActionLabel(do int) string {
	switch do {
	case 0:
		return "block"
	case 1:
		return "bypass"
	case 2:
		return "spoof"
	case 3:
		return "redirect"
	}
	return fmt.Sprintf("unknown(%d)", do)
}

// Policy is one enforced profile, in enforcement order.
type Policy struct {
	ProfileID       string
	ProfileName     string
	Rules           []Rule
	DisabledFolders map[int]bool
	// Default is the default rule, nil when unset (bypass).
	Default        *Rule
	EnabledFilters int
	ServiceRules   int
}

// Decision is the outcome of a policy layer.
type Decision struct {
	Layer     string `json:"layer" jsonschema:"custom_rule, service, filter or default"`
	Action    string `json:"action" jsonschema:"block, bypass, spoof or redirect"`
	Via       string `json:"via,omitempty"`
	Match     string `json:"match,omitempty" jsonschema:"rule pattern, service or filter that decided"`
	ProfileID string `json:"profile_id,omitempty"`
}

// CandidateView is a covering custom rule, closest first.
type CandidateView struct {
	ProfileID string `json:"profile_id"`
	Pattern   string `json:"pattern"`
	Action    string `json:"action"`
	Folder    int    `json:"folder"`
	MatchKind string `json:"match_kind"`
	Ignored   string `json:"ignored,omitempty"`
}

// ConfigExplanation is what configuration alone says about a name.
type ConfigExplanation struct {
	// Determined is false when a service rule or a filter may decide: the
	// configuration does not say which domains they cover.
	Determined bool `json:"determined"`
	// Decision is set when Determined is true.
	Decision *Decision `json:"decision,omitempty"`
	// Fallback is what applies when no service rule or filter matches.
	Fallback *Decision `json:"fallback,omitempty"`
	// Candidates lists the custom rules covering the name.
	Candidates []CandidateView `json:"candidates"`
	Notes      []string        `json:"notes"`
}

// ExplainConfig walks the documented category order (custom rules,
// services, filters, default rule) across the enforced profiles, using the
// observed custom-rule model. name must be normalized.
func ExplainConfig(name string, policies []Policy) ConfigExplanation {
	out := ConfigExplanation{Candidates: []CandidateView{}, Notes: []string{}}
	note := func(format string, args ...any) { out.Notes = append(out.Notes, fmt.Sprintf(format, args...)) }
	if len(policies) > 1 {
		note("Several profiles are enforced. The order used here (custom rules of every profile before services, the earlier profile winning) is documented by Control D but was not observed.")
	}

	for _, p := range policies {
		m := MatchCustomRules(p.Rules, name, p.DisabledFolders)
		for _, c := range m.Candidates {
			out.Candidates = append(out.Candidates, CandidateView{
				ProfileID: p.ProfileID, Pattern: c.Rule.Pattern, Action: ActionLabel(c.Rule.Action),
				Folder: c.Rule.Folder, MatchKind: c.MatchKind, Ignored: c.Ignored,
			})
		}
		if m.Winner == nil || out.Decision != nil {
			continue
		}
		w := m.Winner.Rule
		out.Determined = true
		out.Decision = &Decision{Layer: "custom_rule", Action: ActionLabel(w.Action), Via: w.Via, Match: w.Pattern, ProfileID: p.ProfileID}
		if len(m.Tied) > 0 {
			pats := make([]string, 0, len(m.Tied))
			for _, c := range m.Tied {
				pats = append(pats, fmt.Sprintf("%s (%s, folder %d)", c.Rule.Pattern, ActionLabel(c.Rule.Action), c.Rule.Folder))
			}
			note("Other rules match as closely: %s. Which one Control D applies then was not observed.", strings.Join(pats, ", "))
		}
		if m.InDisabledFolder {
			note("The deciding rule is in a disabled folder. Whether a disabled folder turns its rules off was not observed.")
		}
	}
	note("Custom-rule matching follows an observed model (the closest pattern wins), not a documented contract. Geo custom rules and profile options are not modeled.")
	if out.Decision != nil {
		return out
	}

	fallback := defaultDecision(policies)
	services, filters := 0, 0
	for _, p := range policies {
		services += p.ServiceRules
		filters += p.EnabledFilters
	}
	if services == 0 && filters == 0 {
		out.Determined = true
		out.Decision = &fallback
		return out
	}
	out.Fallback = &fallback
	var layers []string
	if services > 0 {
		layers = append(layers, fmt.Sprintf("%d service rule(s)", services))
	}
	if filters > 0 {
		layers = append(layers, fmt.Sprintf("%d enabled filter(s)", filters))
	}
	note("No custom rule matches. %s may decide, but the configuration does not list the domains they cover: use the live verdict or the query log.", strings.Join(layers, " and "))
	return out
}

// defaultDecision applies the documented rule: the first default set to
// block or redirect wins; otherwise queries are bypassed.
func defaultDecision(policies []Policy) Decision {
	for _, p := range policies {
		if d := p.Default; d != nil && d.Enabled && d.Action != 1 {
			return Decision{Layer: "default", Action: ActionLabel(d.Action), Via: d.Via, ProfileID: p.ProfileID}
		}
	}
	d := Decision{Layer: "default", Action: "bypass"}
	if len(policies) > 0 {
		d.ProfileID = policies[0].ProfileID
	}
	return d
}
