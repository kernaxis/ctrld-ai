package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kernaxis/ctrld-ai/internal/controld/management"
)

func TestPaginate(t *testing.T) {
	items := []int{1, 2, 3, 4, 5}
	for _, tc := range []struct {
		r        PageRequest
		want     []int
		next     int // -1: none
		truncate bool
	}{
		{PageRequest{}, []int{1, 2, 3, 4, 5}, -1, false},
		{PageRequest{Limit: 2}, []int{1, 2}, 2, true},
		{PageRequest{Offset: 4, Limit: 2}, []int{5}, -1, false},
		{PageRequest{Offset: 5}, []int{}, -1, false},
		{PageRequest{Offset: 99}, []int{}, -1, false},
		{PageRequest{Limit: MaxLimit}, []int{1, 2, 3, 4, 5}, -1, false},
	} {
		p, err := paginate(items, tc.r)
		if err != nil {
			t.Fatalf("%+v: %v", tc.r, err)
		}
		if len(p.Items) != len(tc.want) || p.Returned != len(tc.want) || p.Total != 5 || p.Truncated != tc.truncate {
			t.Errorf("%+v: %+v", tc.r, p)
		}
		for i := range tc.want {
			if p.Items[i] != tc.want[i] {
				t.Errorf("%+v: items %v", tc.r, p.Items)
			}
		}
		if (tc.next < 0) != (p.NextOffset == nil) || p.NextOffset != nil && *p.NextOffset != tc.next {
			t.Errorf("%+v: next %v", tc.r, p.NextOffset)
		}
	}
	for _, r := range []PageRequest{{Offset: -1}, {Limit: -1}, {Limit: MaxLimit + 1}} {
		if _, err := paginate(items, r); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("%+v: err = %v", r, err)
		}
	}
	// Empty lists encode as [] rather than null.
	p, _ := paginate([]int(nil), PageRequest{})
	if raw, _ := json.Marshal(p); !strings.Contains(string(raw), `"items":[]`) {
		t.Errorf("empty page = %s", raw)
	}
}

func TestResolve(t *testing.T) {
	profiles := []management.Profile{{PK: "p1", Name: "Kids"}, {PK: "p2", Name: "kids"}, {PK: "p3", Name: "Home"}, {PK: "Home", Name: "Odd"}}
	ids := func(p management.Profile) []string { return []string{p.PK} }
	name := func(p management.Profile) string { return p.Name }
	for ref, want := range map[string]string{"p1": "p1", "HOME": "p3", "Home": "Home"} {
		got, err := resolve(profiles, ref, "profile", "list_profiles", ids, name)
		if err != nil || got.PK != want {
			t.Errorf("%q: got %s, %v; want %s", ref, got.PK, err, want)
		}
	}
	_, err := resolve(profiles, "KIDS", "profile", "list_profiles", ids, name)
	if !errors.Is(err, ErrAmbiguous) || !strings.Contains(err.Error(), "ID p1") || !strings.Contains(err.Error(), "ID p2") {
		t.Errorf("ambiguous: %v", err)
	}
	if _, err := resolve(profiles, "none", "profile", "list_profiles", ids, name); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
}

func TestOptionSettings(t *testing.T) {
	catalog := []management.Option{
		{PK: "ai", Type: "dropdown", DefaultValue: json.RawMessage(`{"0.9":"Minimal","0.7":"Standard"}`)},
		{PK: "t", Type: "toggle", DefaultValue: json.RawMessage(`0`)},
		{PK: "f", Type: "field", DefaultValue: json.RawMessage(`"20"`)},
	}
	set := []management.OptionValue{{PK: "ai", Value: "0.70"}, {PK: "gone", Value: "3"}}
	got := optionSettings(catalog, set)
	want := []OptionSetting{
		{ID: "ai", Type: "dropdown", Value: "0.70", ValueLabel: "Standard"},
		{ID: "t", Type: "toggle", Value: "0", ValueLabel: "off", IsDefault: true},
		{ID: "f", Type: "field", Value: "20", IsDefault: true},
		{ID: "gone", Value: "3"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("option %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestActionLabels(t *testing.T) {
	for do, label := range map[int]string{0: "block", 1: "bypass", 2: "spoof", 3: "redirect", 7: "unknown(7)"} {
		if got := actionLabel(do); got != label {
			t.Errorf("%d = %s", do, got)
		}
	}
	if _, err := actionCode("unknown(7)"); err == nil {
		t.Error("unknown label accepted")
	}
}

func TestCache(t *testing.T) {
	calls, fail := 0, false
	c := newCached(time.Hour, func(context.Context) (int, error) {
		calls++
		if fail {
			return 0, errors.New("boom")
		}
		return calls, nil
	})
	now := time.Unix(0, 0)
	c.now = func() time.Time { return now }
	ctx := context.Background()
	if v, _ := c.get(ctx); v != 1 {
		t.Fatalf("first = %d", v)
	}
	if v, _ := c.get(ctx); v != 1 || calls != 1 {
		t.Fatalf("cached = %d after %d calls", v, calls)
	}
	now = now.Add(time.Hour)
	fail = true
	if _, err := c.get(ctx); err == nil {
		t.Fatal("error not returned")
	}
	fail = false
	if v, _ := c.get(ctx); v != 3 {
		t.Fatalf("after error = %d (errors must not be cached)", v)
	}
}

func TestWindow(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	w, err := WindowRequest{}.resolve(now, rawRetention)
	if err != nil || w.End != now || w.Start != now.Add(-24*time.Hour) {
		t.Errorf("default = %+v, %v", w, err)
	}
	w, err = WindowRequest{Last: "7d"}.resolve(now, rawRetention)
	if err != nil || w.Start != now.AddDate(0, 0, -7) {
		t.Errorf("7d = %+v, %v", w, err)
	}
	w, err = WindowRequest{Start: "2026-12-01T00:00:00+01:00"}.resolve(now, rawRetention)
	if err != nil || w.Start != time.Date(2026, 11, 30, 23, 0, 0, 0, time.UTC) || w.End != now {
		t.Errorf("start only = %+v, %v", w, err)
	}
	for _, r := range []WindowRequest{
		{Last: "0h"}, {Last: "-1h"}, {Last: "1w"}, {Last: "34d"}, {End: "2026-12-01T00:00:00Z"},
		{Start: "yesterday"}, {Start: "2026-10-01T00:00:00Z"}, {Start: "2026-12-08T00:00:00Z"},
		{Start: "2026-12-01T00:00:00Z", End: "2026-12-09T00:00:00Z"}, {Last: "1h", Start: "2026-12-01T00:00:00Z"},
	} {
		if _, err := r.resolve(now, rawRetention); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("%+v accepted: %v", r, err)
		}
	}
	if _, err := (WindowRequest{Last: "300d"}).resolve(now, aggRetention); err != nil {
		t.Errorf("300d statistics rejected: %v", err)
	}
}
