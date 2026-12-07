package diagnostics

import "testing"

func rule(p string, action int) Rule { return Rule{Pattern: p, Action: action, Enabled: true} }

// TestObservedMatching replays docs/controld-api/management.md, "Observed
// custom-rule matching". Each row was verified against the DoH verdict.
func TestObservedMatching(t *testing.T) {
	const block, bypass = 0, 1
	disabled := rule("*.example.com", bypass)
	disabled.Enabled = false
	for _, tc := range []struct {
		rules []Rule
		name  string
		want  string // winning pattern, "" for none
	}{
		{[]Rule{rule("example.com", block), rule("*.example.com", bypass)}, "shop.example.com", "*.example.com"},
		{[]Rule{rule("example.com", block), rule("*.example.com", bypass)}, "example.com", "example.com"},
		{[]Rule{rule("*.example.org", block), rule("*.a.example.org", bypass)}, "x.a.example.org", "*.a.example.org"},
		{[]Rule{rule("*.example.org", block), rule("*.a.example.org", bypass)}, "deep.x.a.example.org", "*.a.example.org"},
		{[]Rule{rule("*.example.org", block), rule("*.a.example.org", bypass)}, "a.example.org", "*.example.org"},
		{[]Rule{rule("*.example.org", block), rule("*.a.example.org", bypass)}, "x.example.org", "*.example.org"},
		{[]Rule{rule("*.c.example.org", bypass), rule("c.example.org", block)}, "y.c.example.org", "*.c.example.org"},
		{[]Rule{rule("server-*.example.net", block)}, "server-01.example.net", "server-*.example.net"},
		{[]Rule{rule("server-*.example.net", block)}, "www.example.net", ""},
		{[]Rule{rule("server-*.example.net", block)}, "example.net", ""},
		{[]Rule{disabled, rule("example.com", block)}, "shop.example.com", "example.com"},
		// Normalization.
		{[]Rule{rule("Example.COM.", block)}, "WWW.example.com.", "Example.COM."},
		{[]Rule{rule("example.com", block)}, "notexample.com", ""},
	} {
		m := MatchCustomRules(tc.rules, tc.name, nil)
		got := ""
		if m.Winner != nil {
			got = m.Winner.Rule.Pattern
		}
		if got != tc.want {
			t.Errorf("%v / %s: winner %q, want %q", tc.rules, tc.name, got, tc.want)
		}
	}
}

func TestMatchDetails(t *testing.T) {
	off := rule("a.example.com", 0)
	off.Enabled = false
	r1, r2 := rule("example.com", 0), rule("example.com", 1)
	r2.Folder = 7
	m := MatchCustomRules([]Rule{off, r1, r2}, "a.example.com", map[int]bool{7: true})
	if m.Winner == nil || m.Winner.Rule.Folder != 0 || len(m.Tied) != 1 || m.Tied[0].Rule.Folder != 7 {
		t.Fatalf("match = %+v", m)
	}
	if len(m.Candidates) != 3 || m.Candidates[0].Ignored != "rule disabled" || m.Candidates[0].MatchKind != "exact" {
		t.Errorf("candidates = %+v", m.Candidates)
	}
	m = MatchCustomRules([]Rule{r2}, "example.com", map[int]bool{7: true})
	if !m.InDisabledFolder {
		t.Error("disabled folder not flagged")
	}
	// A leading wildcard with an infix wildcard in its base.
	m = MatchCustomRules([]Rule{rule("*.srv-*.example.net", 0)}, "a.b.srv-1.example.net", nil)
	if m.Winner == nil {
		t.Error("wildcard with glob base did not match")
	}
}
