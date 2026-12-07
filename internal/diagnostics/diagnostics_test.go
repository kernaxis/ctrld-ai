package diagnostics

import (
	"strings"
	"testing"
)

func TestExplainConfig(t *testing.T) {
	block := Rule{Pattern: "ads.example", Action: 0, Enabled: true}
	bypass := Rule{Pattern: "ads.example", Action: 1, Enabled: true}
	defBlock := &Rule{Action: 0, Enabled: true}
	defRedirect := &Rule{Action: 3, Via: "YYZ", Enabled: true}

	// The earlier profile's custom rule wins over a later one.
	e := ExplainConfig("x.ads.example", []Policy{{ProfileID: "p1", Rules: []Rule{bypass}}, {ProfileID: "p2", Rules: []Rule{block}}})
	if !e.Determined || e.Decision.Action != "bypass" || e.Decision.ProfileID != "p1" || len(e.Candidates) != 2 {
		t.Errorf("multi-profile = %+v", e)
	}
	if !strings.Contains(strings.Join(e.Notes, " "), "not observed") {
		t.Errorf("multi-profile caveat missing: %v", e.Notes)
	}

	// No rule, no service, no filter: the first blocking default decides.
	e = ExplainConfig("other.example", []Policy{{ProfileID: "p1"}, {ProfileID: "p2", Default: defRedirect}})
	if !e.Determined || e.Decision.Layer != "default" || e.Decision.Action != "redirect" || e.Decision.Via != "YYZ" || e.Decision.ProfileID != "p2" {
		t.Errorf("default = %+v", e.Decision)
	}
	e = ExplainConfig("other.example", []Policy{{ProfileID: "p1", Default: &Rule{Action: 1, Enabled: true}}})
	if e.Decision.Action != "bypass" {
		t.Errorf("bypass default = %+v", e.Decision)
	}

	// Filters or services make the outcome undetermined.
	e = ExplainConfig("other.example", []Policy{{ProfileID: "p1", EnabledFilters: 2, Default: defBlock}})
	if e.Determined || e.Decision != nil || e.Fallback == nil || e.Fallback.Action != "block" ||
		!strings.Contains(strings.Join(e.Notes, " "), "2 enabled filter(s)") {
		t.Errorf("undetermined = %+v", e)
	}

	// A disabled rule never decides; a disabled folder is flagged.
	off := block
	off.Enabled = false
	inFolder := Rule{Pattern: "*.ads.example", Action: 0, Enabled: true, Folder: 9}
	e = ExplainConfig("x.ads.example", []Policy{{ProfileID: "p1", Rules: []Rule{off, inFolder}, DisabledFolders: map[int]bool{9: true}}})
	if e.Decision == nil || e.Decision.Match != "*.ads.example" || !strings.Contains(strings.Join(e.Notes, " "), "disabled folder") {
		t.Errorf("disabled = %+v", e)
	}
}

func TestAudit(t *testing.T) {
	rules := []Rule{
		{Pattern: "example.com", Action: 0, Enabled: true},
		{Pattern: "*.example.com", Action: 1, Enabled: true},
		{Pattern: "a.example.com", Action: 1, Enabled: true},
		{Pattern: "dup.example", Action: 0, Enabled: true},
		{Pattern: "DUP.example", Action: 1, Enabled: true, Folder: 4},
		{Pattern: "old.example", Action: 0, Enabled: false},
	}
	got := map[string]Finding{}
	for _, f := range Audit(AuditInput{
		Rules:   rules,
		Folders: []Folder{{ID: 3, Name: "Empty"}, {ID: 4, Name: "Off", Rules: 1}},
		Options: []OptionState{{ID: "block_attacks", Title: "DNS Rebind Protection", Value: "0", IsDefault: true}, {ID: "ai_malware", Value: "0.7"}},
	}) {
		got[f.ID] = f
	}
	want := map[string]string{
		"disabled_rules":              "old.example",
		"duplicate_rules":             "dup.example",
		"redundant_rules":             "a.example.com (covered by *.example.com, also bypass)",
		"opposite_wildcard_pairs":     "example.com block / *.example.com bypass",
		"empty_folders":               "Empty (ID 3)",
		"disabled_folders_with_rules": "Off (ID 4, 1 rules)",
		"unenforced_profile":          "profile",
		"no_filters_default_bypass":   "profile",
		"protection_options_off":      "DNS Rebind Protection (not set)",
	}
	for id, item := range want {
		f, ok := got[id]
		if !ok || len(f.Items) == 0 || !strings.HasPrefix(f.Items[0], item) {
			t.Errorf("%s = %+v", id, f)
		}
	}
	if len(got) != len(want) {
		t.Errorf("findings = %+v", got)
	}
	if fs := Audit(AuditInput{EnabledFilters: 1, EnforcingEndpoints: 1}); len(fs) != 0 {
		t.Errorf("clean profile findings = %+v", fs)
	}
}

func TestCompareMaps(t *testing.T) {
	d := CompareMaps(map[string]string{"a": "1", "b": "2", "c": "3"}, map[string]string{"b": "2", "c": "x", "d": "4"}, 10)
	if len(d.OnlyInA) != 1 || d.OnlyInA[0].Key != "a" || len(d.OnlyInB) != 1 || len(d.Different) != 1 || d.Different[0].B != "x" || d.Same != 1 || d.Total != 3 || d.Truncated {
		t.Errorf("diff = %+v", d)
	}
	d = CompareMaps(map[string]string{"a": "1", "b": "1"}, nil, 1)
	if len(d.OnlyInA) != 1 || d.Total != 2 || !d.Truncated {
		t.Errorf("truncated diff = %+v", d)
	}
}
