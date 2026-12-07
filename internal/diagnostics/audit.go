package diagnostics

import (
	"fmt"
	"sort"
	"strings"
)

// Folder is a custom-rule folder.
type Folder struct {
	ID      int
	Name    string
	Enabled bool
	Rules   int
}

// OptionState is a profile option and its effective value.
type OptionState struct {
	ID        string
	Title     string
	Value     string
	IsDefault bool
}

// AuditInput is everything audit rules look at for one profile.
type AuditInput struct {
	Rules              []Rule
	Folders            []Folder
	Default            *Rule
	EnabledFilters     int
	EnforcingEndpoints int
	Options            []OptionState
}

// Finding is one audit observation.
type Finding struct {
	ID       string   `json:"id"`
	Severity string   `json:"severity" jsonschema:"info or warning"`
	Title    string   `json:"title"`
	Detail   string   `json:"detail"`
	Items    []string `json:"items,omitempty" jsonschema:"affected rules, folders or options (at most 50)"`
	Total    int      `json:"total" jsonschema:"number of affected items"`
}

const maxFindingItems = 50

func finding(id, severity, title, detail string, items []string) Finding {
	f := Finding{ID: id, Severity: severity, Title: title, Detail: detail, Total: len(items)}
	if len(items) > maxFindingItems {
		items = items[:maxFindingItems]
	}
	f.Items = items
	return f
}

// Audit applies deterministic checks. It reports facts and their known
// consequences; it does not score the profile.
func Audit(in AuditInput) []Finding {
	out := []Finding{}
	add := func(f Finding) {
		if f.Total > 0 {
			out = append(out, f)
		}
	}
	add(disabledRules(in.Rules))
	add(duplicateRules(in.Rules))
	add(redundantRules(in.Rules))
	add(oppositePairs(in.Rules))
	add(folderFindings(in.Folders, false))
	add(folderFindings(in.Folders, true))
	if in.EnforcingEndpoints == 0 {
		out = append(out, finding("unenforced_profile", "info", "No endpoint enforces this profile",
			"Changes to this profile affect no DNS traffic until an endpoint enforces it.", []string{"profile"}))
	}
	if in.EnabledFilters == 0 && (in.Default == nil || !in.Default.Enabled || in.Default.Action == 1) {
		out = append(out, finding("no_filters_default_bypass", "info", "No filter and a bypass default rule",
			"Only custom rules and service rules block anything on this profile.", []string{"profile"}))
	}
	add(securityOptions(in.Options))
	return out
}

func disabledRules(rules []Rule) Finding {
	var items []string
	for _, r := range rules {
		if !r.Enabled {
			items = append(items, r.Pattern)
		}
	}
	return finding("disabled_rules", "info", "Disabled custom rules",
		"These rules never match. Delete them or enable them if they are still needed.", items)
}

func duplicateRules(rules []Rule) Finding {
	seen := map[string][]Rule{}
	for _, r := range rules {
		k := strings.ToLower(strings.TrimSuffix(r.Pattern, "."))
		seen[k] = append(seen[k], r)
	}
	var items []string
	for k, rs := range seen {
		if len(rs) < 2 {
			continue
		}
		var desc []string
		for _, r := range rs {
			desc = append(desc, fmt.Sprintf("%s in folder %d", ActionLabel(r.Action), r.Folder))
		}
		items = append(items, fmt.Sprintf("%s (%s)", k, strings.Join(desc, ", ")))
	}
	sort.Strings(items)
	return finding("duplicate_rules", "warning", "Same pattern defined more than once",
		"Which copy Control D applies was not observed; keep one.", items)
}

// redundantRules flags enabled rules whose removal would not change the
// decision for their own pattern, because the next closest enabled rule has
// the same action. It checks one representative name per rule, so it is a
// hint, not a proof.
func redundantRules(rules []Rule) Finding {
	var items []string
	for i, r := range rules {
		if !r.Enabled {
			continue
		}
		p := strings.ToLower(strings.TrimSuffix(r.Pattern, "."))
		var name string
		switch {
		case strings.HasPrefix(p, "*.") && !strings.Contains(p[2:], "*"):
			name = "probe." + p[2:]
		case !strings.Contains(p, "*"):
			name = p
		default:
			continue
		}
		others := make([]Rule, 0, len(rules)-1)
		others = append(others, rules[:i]...)
		others = append(others, rules[i+1:]...)
		m := MatchCustomRules(others, name, nil)
		if m.Winner != nil && m.Winner.Rule.Action == r.Action && m.Winner.Rule.Via == r.Via &&
			!strings.EqualFold(strings.TrimSuffix(m.Winner.Rule.Pattern, "."), p) {
			items = append(items, fmt.Sprintf("%s (covered by %s, also %s)", r.Pattern, m.Winner.Rule.Pattern, ActionLabel(r.Action)))
		}
	}
	sort.Strings(items)
	return finding("redundant_rules", "info", "Rules covered by a broader rule with the same action",
		"Removing these rules would likely not change the decision for their own pattern. Checked on one representative name per rule: verify before deleting.", items)
}

func oppositePairs(rules []Rule) Finding {
	plain := map[string]Rule{}
	for _, r := range rules {
		p := strings.ToLower(strings.TrimSuffix(r.Pattern, "."))
		if r.Enabled && !strings.Contains(p, "*") {
			plain[p] = r
		}
	}
	var items []string
	for _, r := range rules {
		p := strings.ToLower(strings.TrimSuffix(r.Pattern, "."))
		base, ok := strings.CutPrefix(p, "*.")
		if !ok || !r.Enabled {
			continue
		}
		if q, ok := plain[base]; ok && q.Action != r.Action {
			items = append(items, fmt.Sprintf("%s %s / %s %s", base, ActionLabel(q.Action), r.Pattern, ActionLabel(r.Action)))
		}
	}
	sort.Strings(items)
	return finding("opposite_wildcard_pairs", "info", "Plain and wildcard rules with opposite actions",
		"Observed behavior: the wildcard rule decides every subdomain and the plain rule only the apex, contrary to the Control D documentation. Check that this split is intended.", items)
}

func folderFindings(folders []Folder, disabled bool) Finding {
	var items []string
	for _, f := range folders {
		switch {
		case !disabled && f.Rules == 0:
			items = append(items, fmt.Sprintf("%s (ID %d)", f.Name, f.ID))
		case disabled && !f.Enabled && f.Rules > 0:
			items = append(items, fmt.Sprintf("%s (ID %d, %d rules)", f.Name, f.ID, f.Rules))
		}
	}
	if disabled {
		return finding("disabled_folders_with_rules", "warning", "Disabled folders that contain rules",
			"Whether a disabled folder turns its rules off was not observed: check these rules with the live verdict.", items)
	}
	return finding("empty_folders", "info", "Empty folders", "These folders hold no rule.", items)
}

// securityOptions lists protective options that are off or not set.
func securityOptions(opts []OptionState) Finding {
	var items []string
	for _, o := range opts {
		switch o.ID {
		case "block_attacks", "ai_malware":
			if o.Value == "" || o.Value == "0" {
				state := "off"
				if o.IsDefault {
					state = "not set"
				}
				items = append(items, fmt.Sprintf("%s (%s)", firstNonEmpty(o.Title, o.ID), state))
			}
		}
	}
	return finding("protection_options_off", "info", "Protection options not enabled",
		"These options add protection independent of rules and filters.", items)
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
