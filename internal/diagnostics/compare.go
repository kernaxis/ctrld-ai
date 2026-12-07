package diagnostics

import "sort"

// Difference is one key whose values differ between two profiles.
type Difference struct {
	Key string `json:"key"`
	A   string `json:"a"`
	B   string `json:"b"`
}

// SectionDiff compares one category of settings.
type SectionDiff struct {
	OnlyInA   []Difference `json:"only_in_a" jsonschema:"set on A only (B shows the B side as empty)"`
	OnlyInB   []Difference `json:"only_in_b"`
	Different []Difference `json:"different"`
	Same      int          `json:"same" jsonschema:"number of keys with identical values"`
	Total     int          `json:"total_differences"`
	Truncated bool         `json:"truncated" jsonschema:"true when lists were cut to the per-section limit"`
}

// CompareMaps diffs two key→value maps, keeping at most limit entries per
// list.
func CompareMaps(a, b map[string]string, limit int) SectionDiff {
	d := SectionDiff{OnlyInA: []Difference{}, OnlyInB: []Difference{}, Different: []Difference{}}
	keys := make([]string, 0, len(a)+len(b))
	for k := range a {
		keys = append(keys, k)
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	push := func(list *[]Difference, x Difference) {
		d.Total++
		if len(*list) < limit {
			*list = append(*list, x)
		} else {
			d.Truncated = true
		}
	}
	for _, k := range keys {
		va, inA := a[k]
		vb, inB := b[k]
		switch {
		case inA && !inB:
			push(&d.OnlyInA, Difference{Key: k, A: va})
		case inB && !inA:
			push(&d.OnlyInB, Difference{Key: k, B: vb})
		case va != vb:
			push(&d.Different, Difference{Key: k, A: va, B: vb})
		default:
			d.Same++
		}
	}
	return d
}
