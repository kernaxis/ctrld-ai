package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kernaxis/ctrld-ai/internal/controld/management"
	"github.com/kernaxis/ctrld-ai/internal/controld/upstream"
)

// fakeAccount is an in-memory Control D account: reads see the effect of
// writes, so the tests check read-backs as well as calls.
type fakeAccount struct {
	mu       sync.Mutex
	profiles []management.Profile
	rules    map[string][]management.Rule
	groups   map[string][]management.Group
	filters  map[string][]management.Filter
	services map[string][]management.Service
	defaults map[string]*management.Action
	devices  []management.Device
	catalog  []management.Service
	options  []management.Option
	proxies  []management.Proxy

	writes   []string // every write, in order
	writeErr error    // returned by the next write
	ignore   bool     // accept writes without applying them
	// unidentified applies creations but answers as if the response did not
	// say what was created.
	unidentified bool
	readErr      error // returned by reads once set
	nextGroup    int64
}

func newFakeAccount() *fakeAccount {
	return &fakeAccount{
		profiles: []management.Profile{
			{PK: "p1", Name: "Home", Summary: management.ProfileSummary{Options: management.ProfileOptions{Data: []management.OptionValue{{PK: "ai_malware", Value: "0.7"}}}}},
			{PK: "p2", Name: "Kids"},
		},
		rules: map[string][]management.Rule{"p1": {
			{PK: "ads.example", Action: management.Action{Do: 0, Status: 1}},
			{PK: "*.cdn.example", Group: 7, Action: management.Action{Do: 1, Status: 1}, Comment: "work CDN"},
			{PK: "geo.example", Action: management.Action{Do: 3, Status: 1, Via: "AMS"}},
		}},
		groups: map[string][]management.Group{"p1": {{PK: 7, Name: "Work", Action: management.Action{Status: 1}, Count: 1}}},
		filters: map[string][]management.Filter{"p1": {
			{PK: "ads", Name: "Ads", Status: 1, Action: &management.Action{Level: "ads_medium"}, Levels: []management.FilterLevel{{Name: "ads_small"}, {Name: "ads_medium"}}},
			{PK: "malware", Name: "Malware", Status: 0},
		}},
		services: map[string][]management.Service{"p1": {{PK: "netflix", Name: "Netflix", Action: &management.Action{Do: 0, Status: 1}}}},
		defaults: map[string]*management.Action{"p1": {Do: 1, Status: 1}},
		devices: []management.Device{
			{PK: "dev1", Name: "Router", Stats: 1, Profile: &management.DeviceRef{PK: "p1", Name: "Home"}},
		},
		catalog: []management.Service{{PK: "netflix", Name: "Netflix"}, {PK: "tiktok", Name: "TikTok"}},
		options: []management.Option{
			{PK: "ai_malware", Type: "dropdown", DefaultValue: []byte(`{"0.9":"Minimal","0.7":"Standard","0.5":"Aggressive"}`)},
			{PK: "block_attacks", Type: "toggle", DefaultValue: []byte(`0`)},
			{PK: "ttl_blck", Type: "field", DefaultValue: []byte(`10`)},
		},
		proxies:   []management.Proxy{{PK: "AMS", City: "Amsterdam"}, {PK: "YYZ", City: "Toronto"}},
		nextGroup: 100,
	}
}

var errNotSupported = errors.New("not used by the write tests")

// Management reads.

func (f *fakeAccount) read() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.readErr
}

func (f *fakeAccount) User(context.Context) (*management.User, error) { return nil, errNotSupported }
func (f *fakeAccount) Profiles(context.Context) ([]management.Profile, error) {
	return slices.Clone(f.profiles), f.read()
}
func (f *fakeAccount) Filters(_ context.Context, p string) ([]management.Filter, error) {
	return slices.Clone(f.filters[p]), f.read()
}
func (f *fakeAccount) ExternalFilters(context.Context, string) ([]management.Filter, error) {
	return nil, f.read()
}
func (f *fakeAccount) ProfileServices(_ context.Context, p string) ([]management.Service, error) {
	return slices.Clone(f.services[p]), f.read()
}
func (f *fakeAccount) Groups(_ context.Context, p string) ([]management.Group, error) {
	return slices.Clone(f.groups[p]), f.read()
}
func (f *fakeAccount) AllRules(_ context.Context, p string) ([]management.Rule, error) {
	return slices.Clone(f.rules[p]), f.read()
}
func (f *fakeAccount) DefaultRule(_ context.Context, p string) (*management.Action, error) {
	return f.defaults[p], f.read()
}
func (f *fakeAccount) ProfileRestrictions(context.Context, string) ([]management.Restriction, error) {
	return nil, nil
}
func (f *fakeAccount) Options(context.Context) ([]management.Option, error) { return f.options, nil }
func (f *fakeAccount) Devices(context.Context) ([]management.Device, error) {
	return slices.Clone(f.devices), f.read()
}
func (f *fakeAccount) KnownIPs(context.Context, string) ([]management.KnownIP, error) {
	return nil, errNotSupported
}
func (f *fakeAccount) ServiceCategories(context.Context) ([]management.ServiceCategory, error) {
	return nil, errNotSupported
}
func (f *fakeAccount) AllServices(context.Context) ([]management.Service, error) {
	return f.catalog, nil
}
func (f *fakeAccount) Proxies(context.Context) ([]management.Proxy, error) { return f.proxies, nil }

// Writes.

// write records a call and reports whether to apply it.
func (f *fakeAccount) write(format string, args ...any) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writes = append(f.writes, fmt.Sprintf(format, args...))
	if err := f.writeErr; err != nil {
		f.writeErr = nil
		return false, err
	}
	return !f.ignore, nil
}

func (f *fakeAccount) recorded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.writes)
}

func stored(a management.ActionWrite) management.Action {
	st := management.Action{Do: upstream.FlexInt(a.Do), Via: a.Via}
	if a.Enabled {
		st.Status = 1
	}
	return st
}

func (f *fakeAccount) CreateRules(_ context.Context, p string, r management.RuleWrite) error {
	ok, err := f.write("CreateRules %s %v", p, r.Hostnames)
	if ok {
		for _, h := range r.Hostnames {
			f.rules[p] = append(f.rules[p], management.Rule{PK: h, Group: upstream.FlexInt(r.Folder), Action: stored(r.Action)})
		}
	}
	return err
}

func (f *fakeAccount) UpdateRules(_ context.Context, p string, r management.RuleWrite) error {
	ok, err := f.write("UpdateRules %s %v", p, r.Hostnames)
	if ok {
		for i, rl := range f.rules[p] {
			if slices.Contains(r.Hostnames, rl.PK) {
				f.rules[p][i] = management.Rule{PK: rl.PK, Group: upstream.FlexInt(r.Folder), Action: stored(r.Action)}
			}
		}
	}
	return err
}

func (f *fakeAccount) SetRuleEnabled(_ context.Context, p, h string, enabled bool) error {
	ok, err := f.write("SetRuleEnabled %s %s %v", p, h, enabled)
	if ok {
		for i, rl := range f.rules[p] {
			if rl.PK == h {
				f.rules[p][i].Action.Status = 0
				if enabled {
					f.rules[p][i].Action.Status = 1
				}
			}
		}
	}
	return err
}

func (f *fakeAccount) CreateFolder(_ context.Context, p, name string, enabled bool) (int64, error) {
	ok, err := f.write("CreateFolder %s %s", p, name)
	if err != nil {
		return 0, err
	}
	f.nextGroup++
	if ok {
		g := management.Group{PK: upstream.FlexInt(f.nextGroup), Name: name}
		if enabled {
			g.Action.Status = 1
		}
		f.groups[p] = append(f.groups[p], g)
	}
	if f.unidentified {
		return 0, management.ErrUnidentifiedResult
	}
	return f.nextGroup, nil
}

func (f *fakeAccount) UpdateFolder(_ context.Context, p string, id int64, name string, enabled bool) error {
	ok, err := f.write("UpdateFolder %s %d", p, id)
	if ok {
		for i, g := range f.groups[p] {
			if int64(g.PK) == id {
				f.groups[p][i].Name = name
				f.groups[p][i].Action.Status = 0
				if enabled {
					f.groups[p][i].Action.Status = 1
				}
			}
		}
	}
	return err
}

func (f *fakeAccount) SetFilter(_ context.Context, p, id string, enabled bool, level string) error {
	ok, err := f.write("SetFilter %s %s %v %s", p, id, enabled, level)
	if ok {
		for i, fl := range f.filters[p] {
			if fl.PK == id {
				f.filters[p][i].Status = 0
				if enabled {
					f.filters[p][i].Status = 1
				}
				if level != "" {
					f.filters[p][i].Action = &management.Action{Level: level}
				}
			}
		}
	}
	return err
}

func (f *fakeAccount) SetService(_ context.Context, p, id string, a management.ActionWrite) error {
	ok, err := f.write("SetService %s %s %d %v", p, id, a.Do, a.Enabled)
	if ok {
		st := stored(a)
		for i, sv := range f.services[p] {
			if string(sv.PK) == id {
				f.services[p][i].Action = &st
				return err
			}
		}
		f.services[p] = append(f.services[p], management.Service{PK: upstream.FlexString(id), Action: &st})
	}
	return err
}

func (f *fakeAccount) SetDefaultRule(_ context.Context, p string, a management.ActionWrite) error {
	ok, err := f.write("SetDefaultRule %s %d", p, a.Do)
	if ok {
		a.Enabled = true
		st := stored(a)
		f.defaults[p] = &st
		// As observed: GET /profiles/{id}/default answers an empty default
		// for a redirect, which only the profile summary carries.
		if a.Do == 3 {
			f.defaults[p] = nil
		}
		for i := range f.profiles {
			if f.profiles[i].PK == p {
				f.profiles[i].Summary.Default = st
			}
		}
	}
	return err
}

func (f *fakeAccount) SetOption(_ context.Context, p, id string, enabled bool, value string) error {
	ok, err := f.write("SetOption %s %s %v %s", p, id, enabled, value)
	if ok {
		for i := range f.profiles {
			if f.profiles[i].PK != p {
				continue
			}
			data := slices.DeleteFunc(f.profiles[i].Summary.Options.Data, func(v management.OptionValue) bool { return v.PK == id })
			if enabled {
				if value == "" {
					value = "1"
				}
				data = append(data, management.OptionValue{PK: id, Value: json.Number(value)})
			}
			f.profiles[i].Summary.Options.Data = data
		}
	}
	return err
}

func (f *fakeAccount) CreateProfile(_ context.Context, name, clone string) (*management.Profile, error) {
	ok, err := f.write("CreateProfile %s %s", name, clone)
	if err != nil {
		return nil, err
	}
	p := management.Profile{PK: "p9", Name: name}
	if ok {
		f.profiles = append(f.profiles, p)
	}
	if f.unidentified {
		return nil, management.ErrUnidentifiedResult
	}
	return &p, nil
}

func (f *fakeAccount) RenameProfile(_ context.Context, id, name string) error {
	ok, err := f.write("RenameProfile %s", id)
	if ok {
		for i := range f.profiles {
			if f.profiles[i].PK == id {
				f.profiles[i].Name = name
			}
		}
	}
	return err
}

func (f *fakeAccount) profileRef(id string) *management.DeviceRef {
	for _, p := range f.profiles {
		if p.PK == id {
			return &management.DeviceRef{PK: p.PK, Name: p.Name}
		}
	}
	return nil
}

func (f *fakeAccount) CreateDevice(_ context.Context, d management.DeviceWrite) (*management.Device, error) {
	ok, err := f.write("CreateDevice %s %s", d.Name, d.ProfileID)
	if err != nil {
		return nil, err
	}
	dev := management.Device{PK: "dev9", Name: d.Name, Profile: f.profileRef(d.ProfileID), Resolvers: management.Resolvers{DoH: "https://dns.example.invalid/dev9"}}
	if d.Profile2 != "" {
		dev.Profile2 = f.profileRef(d.Profile2)
	}
	if d.Stats != nil {
		dev.Stats = upstream.FlexInt(*d.Stats)
	}
	if ok {
		f.devices = append(f.devices, dev)
	}
	if f.unidentified {
		return nil, management.ErrUnidentifiedResult
	}
	return &dev, nil
}

func (f *fakeAccount) UpdateDevice(_ context.Context, id string, d management.DeviceUpdate) error {
	ok, err := f.write("UpdateDevice %s", id)
	if ok {
		for i := range f.devices {
			dev := &f.devices[i]
			if dev.PK != id {
				continue
			}
			if d.Name != nil {
				dev.Name = *d.Name
			}
			if d.ProfileID != nil {
				dev.Profile = f.profileRef(*d.ProfileID)
			}
			if d.Profile2 != nil {
				dev.Profile2 = f.profileRef(*d.Profile2)
			}
			if d.Stats != nil {
				dev.Stats = upstream.FlexInt(*d.Stats)
			}
		}
	}
	return err
}

// Deletions.

func (f *fakeAccount) DeleteRule(_ context.Context, p, h string) error {
	ok, err := f.write("DeleteRule %s %s", p, h)
	if ok {
		f.rules[p] = slices.DeleteFunc(f.rules[p], func(r management.Rule) bool { return r.PK == h })
	}
	return err
}

func (f *fakeAccount) DeleteFolder(_ context.Context, p string, id int64) error {
	ok, err := f.write("DeleteFolder %s %d", p, id)
	if ok {
		f.groups[p] = slices.DeleteFunc(f.groups[p], func(g management.Group) bool { return int64(g.PK) == id })
		f.rules[p] = slices.DeleteFunc(f.rules[p], func(r management.Rule) bool { return int64(r.Group) == id })
	}
	return err
}

func (f *fakeAccount) DeleteProfile(_ context.Context, id string) error {
	ok, err := f.write("DeleteProfile %s", id)
	if ok {
		f.profiles = slices.DeleteFunc(f.profiles, func(p management.Profile) bool { return p.PK == id })
	}
	return err
}

func (f *fakeAccount) DeleteDevice(_ context.Context, id string) error {
	ok, err := f.write("DeleteDevice %s", id)
	if ok {
		f.devices = slices.DeleteFunc(f.devices, func(d management.Device) bool { return d.PK == id })
	}
	return err
}

func newWriteService(f *fakeAccount, destructive bool) *Service {
	src := Sources{Writer: f}
	if destructive {
		src.Destructive = f
	}
	return New(f, src)
}

var ctx = context.Background()

func TestWriteCapabilities(t *testing.T) {
	f := newFakeAccount()
	if s := New(f, Sources{}); s.HasWrites() || s.HasDestructive() {
		t.Error("read-only service offers writes")
	}
	// Destructive operations need the write path too.
	if s := New(f, Sources{Destructive: f}); s.HasWrites() || s.HasDestructive() {
		t.Error("destructive without writer")
	}
	if s := newWriteService(f, false); !s.HasWrites() || s.HasDestructive() {
		t.Error("writer only")
	}
	if s := newWriteService(f, true); !s.HasWrites() || !s.HasDestructive() {
		t.Error("writer and destructive")
	}
}

func TestNormalizeHostname(t *testing.T) {
	for in, want := range map[string]string{
		"Example.COM.":          "example.com",
		" *.Example.com ":       "*.example.com",
		"server-*.example.net":  "server-*.example.net",
		"_dmarc.example.org":    "_dmarc.example.org",
		"xn--bcher-kva.example": "xn--bcher-kva.example",
	} {
		got, err := normalizeHostname(in, true)
		if err != nil || got != want {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "*", "*.*", "a..b", "bücher.example", "a/b.example", "http://a.example", strings.Repeat("a", 64) + ".example", strings.Repeat("a.", 127) + "aa"} {
		if _, err := normalizeHostname(in, true); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("%q accepted", in)
		}
	}
	if _, err := normalizeHostname("*.example.com", false); err == nil {
		t.Error("wildcard accepted where none is allowed")
	}
}

func TestCreateCustomRules(t *testing.T) {
	f := newFakeAccount()
	s := newWriteService(f, false)

	dry, err := s.CreateCustomRules(ctx, CreateRulesRequest{ProfileRequest: ProfileRequest{"Home"}, Patterns: []string{"A.example", "a.example", "*.b.example"}, ActionInput: ActionInput{Action: "block"}, DryRunRequest: DryRunRequest{true}})
	if err != nil {
		t.Fatal(err)
	}
	if dry.Applied || !dry.DryRun || len(*dry.After) != 2 || len(f.recorded()) != 0 {
		t.Fatalf("dry run = %+v, writes %v", dry, f.recorded())
	}

	res, err := s.CreateCustomRules(ctx, CreateRulesRequest{ProfileRequest: ProfileRequest{"p1"}, Patterns: []string{"a.example"}, ActionInput: ActionInput{Action: "redirect", Via: "yyz"}, Folder: 7})
	if err != nil {
		t.Fatal(err)
	}
	after := *res.After
	if !res.Applied || res.MatchesRequest == nil || !*res.MatchesRequest || after[0].Action.Via != "YYZ" || after[0].Folder != 7 {
		t.Fatalf("result = %+v", res)
	}

	for name, r := range map[string]CreateRulesRequest{
		"existing rule":   {ProfileRequest: ProfileRequest{"p1"}, Patterns: []string{"ADS.example"}, ActionInput: ActionInput{Action: "block"}},
		"unknown folder":  {ProfileRequest: ProfileRequest{"p1"}, Patterns: []string{"x.example"}, ActionInput: ActionInput{Action: "block"}, Folder: 99},
		"unknown proxy":   {ProfileRequest: ProfileRequest{"p1"}, Patterns: []string{"x.example"}, ActionInput: ActionInput{Action: "redirect", Via: "XXX"}},
		"via on block":    {ProfileRequest: ProfileRequest{"p1"}, Patterns: []string{"x.example"}, ActionInput: ActionInput{Action: "block", Via: "AMS"}},
		"spoof no target": {ProfileRequest: ProfileRequest{"p1"}, Patterns: []string{"x.example"}, ActionInput: ActionInput{Action: "spoof"}},
		"bad action":      {ProfileRequest: ProfileRequest{"p1"}, Patterns: []string{"x.example"}, ActionInput: ActionInput{Action: "allow"}},
		"too many":        {ProfileRequest: ProfileRequest{"p1"}, Patterns: make([]string, maxCreateRules+1), ActionInput: ActionInput{Action: "block"}},
	} {
		if _, err := s.CreateCustomRules(ctx, r); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if got := f.recorded(); len(got) != 1 {
		t.Errorf("writes = %v", got)
	}
}

func TestUpdateCustomRule(t *testing.T) {
	f := newFakeAccount()
	s := newWriteService(f, false)
	off, on := false, true

	// A state change of a redirect rule must not restate its action.
	res, err := s.UpdateCustomRule(ctx, UpdateRuleRequest{ProfileRequest: ProfileRequest{"p1"}, Pattern: "geo.example", Enabled: &off})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.recorded(); len(got) != 1 || !strings.HasPrefix(got[0], "SetRuleEnabled") {
		t.Fatalf("writes = %v", got)
	}
	if res.Before.Action.Enabled != true || res.After.Action.Enabled || res.After.Action.Via != "AMS" || !*res.MatchesRequest {
		t.Fatalf("result = %+v", res)
	}

	// An action or folder change restates the whole rule.
	zero := 0
	res, err = s.UpdateCustomRule(ctx, UpdateRuleRequest{ProfileRequest: ProfileRequest{"p1"}, Pattern: "*.CDN.example", ActionInput: ActionInput{Action: "block"}, Folder: &zero})
	// The fake, like a restatement may, drops the comment: it is reported.
	if err != nil || res.Before.Comment != "work CDN" || !slices.ContainsFunc(res.Notes, func(n string) bool { return strings.Contains(n, "comment was cleared") }) {
		t.Fatalf("comment: %+v, %v", res, err)
	}
	if err != nil {
		t.Fatal(err)
	}
	if got := f.recorded(); len(got) != 2 || !strings.HasPrefix(got[1], "UpdateRules") {
		t.Fatalf("writes = %v", got)
	}
	if res.After.Action.Label != "block" || res.After.Folder != 0 || !res.After.Action.Enabled {
		t.Fatalf("result = %+v", res)
	}

	// Nothing to change: no write.
	res, err = s.UpdateCustomRule(ctx, UpdateRuleRequest{ProfileRequest: ProfileRequest{"p1"}, Pattern: "ads.example", Enabled: &on})
	if err != nil || res.Applied || len(f.recorded()) != 2 {
		t.Fatalf("no-op: %+v, %v, writes %v", res, err, f.recorded())
	}
	if _, err := s.UpdateCustomRule(ctx, UpdateRuleRequest{ProfileRequest: ProfileRequest{"p1"}, Pattern: "missing.example", Enabled: &on}); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing rule: %v", err)
	}
	if _, err := s.UpdateCustomRule(ctx, UpdateRuleRequest{ProfileRequest: ProfileRequest{"p1"}, Pattern: "ads.example"}); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("nothing requested: %v", err)
	}
}

func TestWriteReadBack(t *testing.T) {
	on := true
	req := SetFilterRequest{ProfileRequest: ProfileRequest{"p1"}, Filter: "malware", Enabled: &on}

	// Control D accepts the call but the state does not change.
	f := newFakeAccount()
	f.ignore = true
	res, err := newWriteService(f, false).SetProfileFilter(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Applied || res.MatchesRequest == nil || *res.MatchesRequest || !slices.Contains(res.Notes, noteMismatch) {
		t.Fatalf("ignored write = %+v", res)
	}

	// The write succeeds and the read-back fails: not an error, or the
	// model would repeat a change that went through.
	f = newFakeAccount()
	s := newWriteService(f, false)
	f.writeErr = nil
	sw := &readFailAfterWrite{fakeAccount: f}
	s.w = sw
	res, err = s.SetProfileFilter(ctx, req)
	if err != nil {
		t.Fatalf("read-back failure reported as error: %v", err)
	}
	if !res.Applied || res.After != nil || res.MatchesRequest != nil || len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "do not repeat") {
		t.Fatalf("result = %+v", res)
	}

	// A refused write is an error, and nothing is read back.
	f = newFakeAccount()
	f.writeErr = upstream.ErrBadRequest
	if _, err := newWriteService(f, false).SetProfileFilter(ctx, req); !errors.Is(err, upstream.ErrBadRequest) {
		t.Fatalf("refused write: %v", err)
	}
}

// readFailAfterWrite makes every read fail once a write went through.
type readFailAfterWrite struct{ *fakeAccount }

func (r *readFailAfterWrite) SetFilter(ctx context.Context, p, id string, enabled bool, level string) error {
	err := r.fakeAccount.SetFilter(ctx, p, id, enabled, level)
	r.mu.Lock()
	r.readErr = upstream.ErrUnavailable
	r.mu.Unlock()
	return err
}

func TestRuleFolders(t *testing.T) {
	f := newFakeAccount()
	s := newWriteService(f, false)
	res, err := s.CreateRuleFolder(ctx, CreateFolderRequest{ProfileRequest: ProfileRequest{"p1"}, Name: "Ads"})
	if err != nil {
		t.Fatal(err)
	}
	if res.After.ID != 101 || !res.After.Enabled || !*res.MatchesRequest {
		t.Fatalf("create = %+v", res)
	}
	if _, err := s.CreateRuleFolder(ctx, CreateFolderRequest{ProfileRequest: ProfileRequest{"p1"}, Name: "work"}); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("duplicate folder: %v", err)
	}
	off := false
	upd, err := s.UpdateRuleFolder(ctx, UpdateFolderRequest{ProfileRequest: ProfileRequest{"p1"}, Folder: 7, Name: "Office", Enabled: &off})
	if err != nil {
		t.Fatal(err)
	}
	if upd.Before.Name != "Work" || upd.After.Name != "Office" || upd.After.Enabled {
		t.Fatalf("update = %+v", upd)
	}
	if _, err := s.UpdateRuleFolder(ctx, UpdateFolderRequest{ProfileRequest: ProfileRequest{"p1"}, Folder: 0, Name: "Root"}); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("root folder: %v", err)
	}
}

func TestProfileSettingsWrites(t *testing.T) {
	f := newFakeAccount()
	s := newWriteService(f, false)
	on, off := true, false

	if _, err := s.SetProfileFilter(ctx, SetFilterRequest{ProfileRequest: ProfileRequest{"p1"}, Filter: "ads", Enabled: &on, Level: "huge"}); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("unknown level: %v", err)
	}
	fr, err := s.SetProfileFilter(ctx, SetFilterRequest{ProfileRequest: ProfileRequest{"p1"}, Filter: "ADS", Enabled: &on, Level: "ADS_SMALL"})
	if err != nil || fr.After.Level != "ads_small" || !*fr.MatchesRequest {
		t.Fatalf("filter level: %+v, %v", fr, err)
	}

	// Toggling a service keeps its action; a new one needs an action.
	sr, err := s.SetProfileService(ctx, SetServiceRequest{ProfileRequest: ProfileRequest{"p1"}, Service: "netflix", Enabled: &off})
	if err != nil || sr.After.Action.Label != "block" || sr.After.Action.Enabled {
		t.Fatalf("service toggle: %+v, %v", sr, err)
	}
	if _, err := s.SetProfileService(ctx, SetServiceRequest{ProfileRequest: ProfileRequest{"p1"}, Service: "tiktok", Enabled: &on}); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("toggle without rule: %v", err)
	}
	sr, err = s.SetProfileService(ctx, SetServiceRequest{ProfileRequest: ProfileRequest{"p1"}, Service: "tiktok", ActionInput: ActionInput{Action: "block"}})
	if err != nil || sr.Before.Action != nil || sr.After.Action.Label != "block" {
		t.Fatalf("service rule: %+v, %v", sr, err)
	}
	if _, err := s.SetProfileService(ctx, SetServiceRequest{ProfileRequest: ProfileRequest{"p1"}, Service: "nope", ActionInput: ActionInput{Action: "block"}}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown service: %v", err)
	}

	dr, err := s.SetDefaultRule(ctx, SetDefaultRuleRequest{ProfileRequest: ProfileRequest{"p1"}, ActionInput: ActionInput{Action: "block"}})
	if err != nil || dr.After.Action.Label != "block" || len(dr.Notes) == 0 {
		t.Fatalf("default rule: %+v, %v", dr, err)
	}
	// A redirect default is read back from the profile summary.
	rd, err := s.SetDefaultRule(ctx, SetDefaultRuleRequest{ProfileRequest: ProfileRequest{"p1"}, ActionInput: ActionInput{Action: "redirect", Via: "yyz"}})
	if err != nil || !rd.Applied || rd.After.Action == nil || rd.After.Action.Via == "" || !*rd.MatchesRequest {
		t.Fatalf("redirect default: %+v, %v", rd, err)
	}
	ps, err := s.ProfileSettings(ctx, ProfileRequest{"p1"})
	if err != nil || ps.DefaultRule == nil || ps.DefaultRule.Via == "" {
		t.Fatalf("settings after a redirect default: %+v, %v", ps.DefaultRule, err)
	}
	if _, err := s.SetDefaultRule(ctx, SetDefaultRuleRequest{ProfileRequest: ProfileRequest{"p1"}, ActionInput: ActionInput{Action: "spoof", Via: "192.0.2.1"}}); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("spoof default: %v", err)
	}

	// Options: dropdown values are checked and normalized; toggles take no value.
	or, err := s.SetProfileOption(ctx, SetOptionRequest{ProfileRequest: ProfileRequest{"p1"}, Option: "ai_malware", Enabled: &on, Value: "aggressive"})
	if err != nil || or.Before.Value != "0.7" || or.After.Value != "0.5" || !*or.MatchesRequest {
		t.Fatalf("dropdown: %+v, %v", or, err)
	}
	if _, err := s.SetProfileOption(ctx, SetOptionRequest{ProfileRequest: ProfileRequest{"p1"}, Option: "ai_malware", Enabled: &on, Value: "0.3"}); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("unknown choice: %v", err)
	}
	if _, err := s.SetProfileOption(ctx, SetOptionRequest{ProfileRequest: ProfileRequest{"p1"}, Option: "block_attacks", Enabled: &on, Value: "1"}); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("toggle with value: %v", err)
	}
	or, err = s.SetProfileOption(ctx, SetOptionRequest{ProfileRequest: ProfileRequest{"p1"}, Option: "block_attacks", Enabled: &on})
	if err != nil || or.After.IsDefault || or.After.Value != "1" {
		t.Fatalf("toggle: %+v, %v", or, err)
	}
	or, err = s.SetProfileOption(ctx, SetOptionRequest{ProfileRequest: ProfileRequest{"p1"}, Option: "ai_malware", Enabled: &off})
	if err != nil || !or.After.IsDefault || !*or.MatchesRequest {
		t.Fatalf("reset: %+v, %v", or, err)
	}
}

func TestProfileAndEndpointWrites(t *testing.T) {
	f := newFakeAccount()
	s := newWriteService(f, false)

	if _, err := s.CreateProfile(ctx, CreateProfileRequest{Name: "kids"}); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("duplicate profile: %v", err)
	}
	pr, err := s.CreateProfile(ctx, CreateProfileRequest{Name: "Guests", CloneFrom: "Home"})
	if err != nil || pr.After.ID != "p9" || !*pr.MatchesRequest || len(pr.Notes) == 0 {
		t.Fatalf("create profile: %+v, %v", pr, err)
	}
	if got := f.recorded(); got[0] != "CreateProfile Guests p1" {
		t.Errorf("writes = %v", got)
	}
	if _, err := s.UpdateProfile(ctx, UpdateProfileRequest{ProfileRequest: ProfileRequest{"p9"}, Name: "Home"}); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("rename to a taken name: %v", err)
	}

	full := 2
	er, err := s.CreateEndpoint(ctx, CreateEndpointRequest{Name: "Lab", Profile: "Home", SecondProfile: "Kids", AnalyticsLevel: &full})
	if err != nil || er.After.ID != "dev9" || er.After.SecondProfile.ID != "p2" || er.After.DoH == "" || !*er.MatchesRequest {
		t.Fatalf("create endpoint: %+v, %v", er, err)
	}
	if _, err := s.CreateEndpoint(ctx, CreateEndpointRequest{Name: "router", Profile: "Home"}); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("duplicate endpoint: %v", err)
	}
	if _, err := s.CreateEndpoint(ctx, CreateEndpointRequest{Name: "X", Profile: "Home", AnalyticsLevel: new(3)}); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("analytics level 3: %v", err)
	}
	ur, err := s.UpdateEndpoint(ctx, UpdateEndpointRequest{EndpointRequest: EndpointRequest{"Lab"}, SecondProfile: "none", Profile: "Kids"})
	if err != nil || ur.After.SecondProfile != nil || ur.After.Profile.ID != "p2" || !*ur.MatchesRequest || len(ur.Notes) == 0 {
		t.Fatalf("update endpoint: %+v, %v", ur, err)
	}
}

// A creation Control D accepted without saying what it created is applied,
// never an error: the model would otherwise create it a second time.
func TestUnidentifiedCreation(t *testing.T) {
	f := newFakeAccount()
	f.unidentified = true
	s := newWriteService(f, false)

	fr, err := s.CreateRuleFolder(ctx, CreateFolderRequest{ProfileRequest: ProfileRequest{"Home"}, Name: "Ads"})
	if err != nil || !fr.Applied || fr.After == nil || fr.After.ID == 0 || !*fr.MatchesRequest || len(fr.Notes) == 0 {
		t.Fatalf("folder: %+v, %v", fr, err)
	}
	pr, err := s.CreateProfile(ctx, CreateProfileRequest{Name: "Guests"})
	if err != nil || !pr.Applied || pr.After == nil || pr.After.ID != "p9" || !*pr.MatchesRequest {
		t.Fatalf("profile: %+v, %v", pr, err)
	}
	er, err := s.CreateEndpoint(ctx, CreateEndpointRequest{Name: "Lab", Profile: "Home"})
	if err != nil || !er.Applied || er.After == nil || er.After.ID != "dev9" || !*er.MatchesRequest {
		t.Fatalf("endpoint: %+v, %v", er, err)
	}

	// Accepted but not found by name: still applied, with a warning.
	f.ignore = true
	lost, err := s.CreateProfile(ctx, CreateProfileRequest{Name: "Ghost"})
	if err != nil || !lost.Applied || lost.After != nil || lost.MatchesRequest != nil || len(lost.Notes) != 2 {
		t.Fatalf("lost profile: %+v, %v", lost, err)
	}
}

func TestDestructiveTwoStep(t *testing.T) {
	f := newFakeAccount()
	s := newWriteService(f, true)
	req := DeleteRulesRequest{ProfileRequest: ProfileRequest{"Home"}, Patterns: []string{"ads.example", "geo.example"}}

	preview, err := s.DeleteCustomRules(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Deleted || preview.ConfirmationToken == "" || preview.ExpiresAt == nil || len(preview.Preview.Rules) != 2 || len(f.recorded()) != 0 {
		t.Fatalf("preview = %+v, writes %v", preview, f.recorded())
	}

	// The token is bound to the arguments.
	other := req
	other.Patterns = []string{"ads.example"}
	other.ConfirmationToken = preview.ConfirmationToken
	if _, err := s.DeleteCustomRules(ctx, other); !errors.Is(err, ErrConfirmation) {
		t.Errorf("other arguments: %v", err)
	}
	// Order and spelling of the same arguments do not matter.
	same := req
	same.Profile, same.Patterns = "p1", []string{"GEO.example", "ads.example"}
	same.ConfirmationToken = preview.ConfirmationToken
	done, err := s.DeleteCustomRules(ctx, same)
	if err != nil || !done.Deleted || len(done.Notes) != 0 {
		t.Fatalf("confirm = %+v, %v", done, err)
	}
	if got := f.recorded(); len(got) != 2 || len(f.rules["p1"]) != 1 {
		t.Fatalf("writes %v, rules %v", got, f.rules["p1"])
	}
	// Replaying the token finds nothing to delete.
	if _, err := s.DeleteCustomRules(ctx, same); !errors.Is(err, ErrNotFound) {
		t.Errorf("replay: %v", err)
	}
}

func TestConfirmationRefusals(t *testing.T) {
	f := newFakeAccount()
	s := newWriteService(f, true)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }

	preview, err := s.DeleteRuleFolder(ctx, DeleteFolderRequest{ProfileRequest: ProfileRequest{"p1"}, Folder: 7})
	if err != nil || preview.Preview.Total != 1 || len(preview.Notes) == 0 {
		t.Fatalf("preview = %+v, %v", preview, err)
	}
	confirm := DeleteFolderRequest{ProfileRequest: ProfileRequest{"p1"}, Folder: 7, ConfirmRequest: ConfirmRequest{preview.ConfirmationToken}}

	// The folder changed after the preview.
	f.rules["p1"] = append(f.rules["p1"], management.Rule{PK: "late.example", Group: 7})
	if _, err := s.DeleteRuleFolder(ctx, confirm); !errors.Is(err, ErrConfirmation) {
		t.Errorf("changed state: %v", err)
	}
	f.rules["p1"] = f.rules["p1"][:len(f.rules["p1"])-1]

	// Tampered and malformed tokens.
	for _, tok := range []string{"x", "v1.AAAA.BBBB", preview.ConfirmationToken + "A", strings.Replace(preview.ConfirmationToken, "v1.", "v2.", 1)} {
		if _, err := s.DeleteRuleFolder(ctx, DeleteFolderRequest{ProfileRequest: ProfileRequest{"p1"}, Folder: 7, ConfirmRequest: ConfirmRequest{tok}}); !errors.Is(err, ErrConfirmation) {
			t.Errorf("token %q: %v", tok, err)
		}
	}

	// Another process (or a restart) does not accept the token.
	other := newWriteService(f, true)
	other.now = s.now
	if _, err := other.DeleteRuleFolder(ctx, confirm); !errors.Is(err, ErrConfirmation) {
		t.Errorf("other key: %v", err)
	}

	// Expired.
	now = now.Add(confirmationTTL)
	if _, err := s.DeleteRuleFolder(ctx, confirm); !errors.Is(err, ErrConfirmation) || !strings.Contains(err.Error(), "expired") {
		t.Errorf("expired: %v", err)
	}
	now = now.Add(-time.Second)
	if res, err := s.DeleteRuleFolder(ctx, confirm); err != nil || !res.Deleted {
		t.Fatalf("valid confirm: %+v, %v", res, err)
	}
	if len(f.rules["p1"]) != 2 || len(f.groups["p1"]) != 0 || len(f.recorded()) != 1 {
		t.Errorf("rules %v, groups %v, writes %v", f.rules["p1"], f.groups["p1"], f.recorded())
	}
}

func TestDeleteProfileAndEndpoint(t *testing.T) {
	f := newFakeAccount()
	s := newWriteService(f, true)

	// An enforced profile is refused before any token is issued.
	if _, err := s.DeleteProfile(ctx, DeleteProfileRequest{ProfileRequest: ProfileRequest{"Home"}}); !errors.Is(err, ErrInvalidArgument) || !strings.Contains(err.Error(), "Router") {
		t.Fatalf("enforced profile: %v", err)
	}
	pv, err := s.DeleteProfile(ctx, DeleteProfileRequest{ProfileRequest: ProfileRequest{"Kids"}})
	if err != nil || pv.ConfirmationToken == "" {
		t.Fatal(pv, err)
	}
	// A configuration change that keeps every count moves the update time,
	// which invalidates the token.
	f.profiles[1].Updated = 1700000000
	if _, err := s.DeleteProfile(ctx, DeleteProfileRequest{ProfileRequest: ProfileRequest{"p2"}, ConfirmRequest: ConfirmRequest{pv.ConfirmationToken}}); !errors.Is(err, ErrConfirmation) {
		t.Fatalf("token survived a profile change: %v", err)
	}
	pv, err = s.DeleteProfile(ctx, DeleteProfileRequest{ProfileRequest: ProfileRequest{"Kids"}})
	if err != nil || pv.ConfirmationToken == "" {
		t.Fatal(pv, err)
	}
	done, err := s.DeleteProfile(ctx, DeleteProfileRequest{ProfileRequest: ProfileRequest{"p2"}, ConfirmRequest: ConfirmRequest{pv.ConfirmationToken}})
	if err != nil || !done.Deleted || len(f.profiles) != 1 {
		t.Fatalf("delete profile: %+v, %v", done, err)
	}

	ev, err := s.DeleteEndpoint(ctx, DeleteEndpointRequest{EndpointRequest: EndpointRequest{"Router"}})
	if err != nil || ev.Preview.Warning == "" {
		t.Fatal(ev, err)
	}
	// A token for one tool does not confirm another.
	if _, err := s.DeleteProfile(ctx, DeleteProfileRequest{ProfileRequest: ProfileRequest{"Home"}, ConfirmRequest: ConfirmRequest{ev.ConfirmationToken}}); err == nil {
		t.Error("endpoint token accepted for a profile")
	}
	// The client count moving does not invalidate the token.
	f.devices[0].ClientCount = 5
	f.writeErr = upstream.ErrForbidden
	if _, err := s.DeleteEndpoint(ctx, DeleteEndpointRequest{EndpointRequest: EndpointRequest{"dev1"}, ConfirmRequest: ConfirmRequest{ev.ConfirmationToken}}); !errors.Is(err, upstream.ErrForbidden) {
		t.Fatalf("refused deletion: %v", err)
	}
	done2, err := s.DeleteEndpoint(ctx, DeleteEndpointRequest{EndpointRequest: EndpointRequest{"dev1"}, ConfirmRequest: ConfirmRequest{ev.ConfirmationToken}})
	if err != nil || !done2.Deleted || len(f.devices) != 0 {
		t.Fatalf("delete endpoint: %+v, %v", done2, err)
	}
}

func TestPartialRuleDeletion(t *testing.T) {
	f := newFakeAccount()
	s := newWriteService(f, true)
	req := DeleteRulesRequest{ProfileRequest: ProfileRequest{"p1"}, Patterns: []string{"ads.example", "geo.example"}}
	pv, err := s.DeleteCustomRules(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	req.ConfirmationToken = pv.ConfirmationToken
	s.d = &failSecondDelete{fakeAccount: f}
	_, err = s.DeleteCustomRules(ctx, req)
	if err == nil || !strings.Contains(err.Error(), "deleted ads.example, then failed on geo.example") {
		t.Fatalf("partial deletion: %v", err)
	}
}

type failSecondDelete struct {
	*fakeAccount
	n int
}

func (f *failSecondDelete) DeleteRule(ctx context.Context, p, h string) error {
	f.n++
	if f.n == 2 {
		return upstream.ErrUnavailable
	}
	return f.fakeAccount.DeleteRule(ctx, p, h)
}

// With a client that asks its user, only the person's answer deletes: the
// model's confirmation_token is ignored, a refusal deletes nothing and a
// change between the question and the answer refuses the deletion.
func TestHumanConfirmation(t *testing.T) {
	f := newFakeAccount()
	s := newWriteService(f, true)
	req := DeleteRulesRequest{ProfileRequest: ProfileRequest{"Home"}, Patterns: []string{"ads.example"}}
	ask := WithHumanConfirmation(ctx, HumanConfirmation{})

	first, err := s.DeleteCustomRules(ask, req)
	if err != nil || first.Prompt == nil || first.Prompt.State == "" || first.ConfirmationToken != "" || first.Deleted {
		t.Fatalf("first round = %+v, %v", first, err)
	}
	if !strings.Contains(first.Prompt.Message, "ads.example (block)") || !strings.Contains(first.Prompt.Message, "Home") {
		t.Errorf("message = %q", first.Prompt.Message)
	}
	state := first.Prompt.State

	// A token from the model does not skip the question.
	tokenOnly := req
	tokenOnly.ConfirmationToken = state
	again, err := s.DeleteCustomRules(ask, tokenOnly)
	if err != nil || again.Prompt == nil || again.Deleted || len(again.Notes) != 1 {
		t.Fatalf("token in human mode = %+v, %v", again, err)
	}

	declined, err := s.DeleteCustomRules(WithHumanConfirmation(ctx, HumanConfirmation{State: state}), req)
	if err != nil || declined.Deleted || declined.Prompt != nil || len(declined.Notes) != 1 {
		t.Fatalf("declined = %+v, %v", declined, err)
	}
	if _, err := s.DeleteCustomRules(WithHumanConfirmation(ctx, HumanConfirmation{State: "v1.forged.state", Accepted: true}), req); !errors.Is(err, ErrConfirmation) {
		t.Errorf("forged state: %v", err)
	}
	// The rule changes while the person reads the question.
	f.rules["p1"][0].Action.Status = 0
	if _, err := s.DeleteCustomRules(WithHumanConfirmation(ctx, HumanConfirmation{State: state, Accepted: true}), req); !errors.Is(err, ErrConfirmation) {
		t.Errorf("changed state: %v", err)
	}
	if len(f.recorded()) != 0 {
		t.Fatalf("writes before an accepted answer: %v", f.recorded())
	}

	first, err = s.DeleteCustomRules(ask, req)
	if err != nil || first.Prompt == nil {
		t.Fatal(first, err)
	}
	done, err := s.DeleteCustomRules(WithHumanConfirmation(ctx, HumanConfirmation{State: first.Prompt.State, Accepted: true}), req)
	if err != nil || !done.Deleted || len(f.recorded()) != 1 {
		t.Fatalf("accepted = %+v, %v, writes %v", done, err, f.recorded())
	}
}
