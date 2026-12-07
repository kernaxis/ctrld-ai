// Package diagnostics explains, compares and audits Control D policy from
// configuration alone. It is pure: no I/O, no MCP.
package diagnostics

import (
	"path"
	"strings"
)

// Rule is a custom rule as the diagnostics see it.
type Rule struct {
	Pattern string
	Action  int // Control D action code: 0 block, 1 bypass, 2 spoof, 3 redirect
	Via     string
	Enabled bool
	Folder  int // 0 is the root
	Order   int
}

// Match kinds, from most to least specific at equal depth.
const (
	kindImplicit = iota // "X" matching a subdomain of X
	kindWildcard        // "*.X" matching a subdomain of X
	kindGlob            // infix wildcard matching the whole name
	kindExact           // "X" matching X
)

// matchKindNames name match kinds in results.
var matchKindNames = map[int]string{
	kindImplicit: "subdomain of a plain rule",
	kindWildcard: "leading wildcard",
	kindGlob:     "infix wildcard",
	kindExact:    "exact",
}

// score orders matches: more labels matched literally first, then the kind.
// This reproduces every observation of docs/controld-api/management.md
// ("Observed custom-rule matching"): the closest pattern wins, and for a
// subdomain "*.X" is closer than "X".
type score struct{ labels, kind int }

func (a score) less(b score) bool {
	if a.labels != b.labels {
		return a.labels < b.labels
	}
	return a.kind < b.kind
}

// matchRule reports whether pattern covers name, and how closely. Both must
// be lower-case without a trailing dot.
//
// A leading "*." matches one or more labels (observed: "*.a.example.org"
// matches "deep.x.a.example.org"). Any other "*" is assumed to match within
// one label ("server-*.example.net" matched "server-01.example.net"); a "*"
// spanning dots was not observed.
func matchRule(pattern, name string) (score, bool) {
	nameLabels := strings.Count(name, ".") + 1
	if base, ok := strings.CutPrefix(pattern, "*."); ok {
		baseLabels := strings.Count(base, ".") + 1
		if nameLabels <= baseLabels {
			return score{}, false
		}
		parts := strings.Split(name, ".")
		if globMatch(base, strings.Join(parts[nameLabels-baseLabels:], ".")) {
			return score{baseLabels, kindWildcard}, true
		}
		return score{}, false
	}
	if strings.Contains(pattern, "*") {
		if globMatch(pattern, name) {
			return score{nameLabels, kindGlob}, true
		}
		return score{}, false
	}
	if name == pattern {
		return score{nameLabels, kindExact}, true
	}
	if strings.HasSuffix(name, "."+pattern) {
		return score{strings.Count(pattern, ".") + 1, kindImplicit}, true
	}
	return score{}, false
}

// globMatch matches label-wise: "*" never crosses a dot.
func globMatch(pattern, name string) bool {
	pl, nl := strings.Split(pattern, "."), strings.Split(name, ".")
	if len(pl) != len(nl) {
		return false
	}
	for i := range pl {
		if ok, err := path.Match(pl[i], nl[i]); err != nil || !ok {
			return false
		}
	}
	return true
}

// Candidate is a rule that covers the queried name.
type Candidate struct {
	Rule      Rule
	MatchKind string
	Ignored   string // why the rule cannot win, empty if it can
	score     score
}

// RuleMatch is the outcome of the custom-rule walk for one profile.
type RuleMatch struct {
	// Winner is the deciding rule, nil when no enabled rule covers the name.
	Winner *Candidate
	// Tied lists other enabled rules with the same closeness as Winner:
	// which one Control D applies then was not observed.
	Tied []Candidate
	// Candidates lists every covering rule, closest first.
	Candidates []Candidate
	// InDisabledFolder is true when Winner sits in a disabled folder, whose
	// effect on its rules was not observed.
	InDisabledFolder bool
}

// MatchCustomRules applies the observed model: among enabled rules covering
// name, the closest wins. disabledFolders lists folders whose state is off.
func MatchCustomRules(rules []Rule, name string, disabledFolders map[int]bool) RuleMatch {
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	var cands []Candidate
	for _, r := range rules {
		s, ok := matchRule(strings.ToLower(strings.TrimSuffix(r.Pattern, ".")), name)
		if !ok {
			continue
		}
		c := Candidate{Rule: r, MatchKind: matchKindNames[s.kind], score: s}
		if !r.Enabled {
			c.Ignored = "rule disabled"
		}
		cands = append(cands, c)
	}
	// Closest first; stable on order for readability.
	for i := 1; i < len(cands); i++ {
		for j := i; j > 0 && cands[j-1].score.less(cands[j].score); j-- {
			cands[j-1], cands[j] = cands[j], cands[j-1]
		}
	}
	m := RuleMatch{Candidates: cands}
	for i := range cands {
		c := cands[i]
		if c.Ignored != "" {
			continue
		}
		if m.Winner == nil {
			m.Winner = &cands[i]
			m.InDisabledFolder = disabledFolders[c.Rule.Folder]
			continue
		}
		if c.score == m.Winner.score {
			m.Tied = append(m.Tied, c)
		}
	}
	return m
}
