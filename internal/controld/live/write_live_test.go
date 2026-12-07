//go:build live_write

// Write tests against the real Control D API. They only touch resources
// they create, named ctrld-ai-live-<random>, and delete them at the end.
//
// Run with both tokens and an explicit opt-in:
//
//	CTRLD_AI_LIVE_WRITE=1 CONTROLD_API_TOKEN_READ=... CONTROLD_API_TOKEN_WRITE=... \
//	  go test -tags live_write -count=1 -v ./internal/controld/live/
//
// Every write goes through the tools layer, so each step checks that the
// state read back matches the request: Control D answers 200 to fields it
// ignores, and these tests are what proves the field names. They log steps
// and outcomes, never account identifiers.
package live

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kernaxis/ctrld-ai/internal/config"
	"github.com/kernaxis/ctrld-ai/internal/controld/dohverdict"
	"github.com/kernaxis/ctrld-ai/internal/controld/management"
	"github.com/kernaxis/ctrld-ai/internal/tools"
)

type liveWrite struct {
	s        *tools.Service
	m        *management.Reader
	d        *management.Destructive
	doh      *dohverdict.Client
	prefix   string
	profiles []string // created profile IDs, deleted at cleanup
	endpoint string
}

func newLiveWrite(t *testing.T) *liveWrite {
	t.Helper()
	read, write := os.Getenv("CONTROLD_API_TOKEN_READ"), os.Getenv("CONTROLD_API_TOKEN_WRITE")
	if os.Getenv("CTRLD_AI_LIVE_WRITE") != "1" || read == "" || write == "" {
		t.Skip("set CTRLD_AI_LIVE_WRITE=1, CONTROLD_API_TOKEN_READ and CONTROLD_API_TOKEN_WRITE to run write tests")
	}
	opts := management.Options{UserAgent: "ctrld-ai/live-write-test"}
	m, err := management.NewReader(config.NewSecret(read), opts)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{WriteEnabled: true, DestructiveEnabled: true, WriteToken: config.NewSecret(write)}
	w, err := management.NewWriter(cfg, opts)
	if err != nil {
		t.Fatal(err)
	}
	d, err := management.NewDestructive(cfg, w)
	if err != nil {
		t.Fatal(err)
	}
	doh, err := dohverdict.New(dohverdict.Options{UserAgent: "ctrld-ai/live-write-test"})
	if err != nil {
		t.Fatal(err)
	}
	var b [4]byte
	_, _ = rand.Read(b[:])
	lw := &liveWrite{
		s:      tools.New(m, tools.Sources{Writer: w, Destructive: d, Verdicts: doh}),
		m:      m,
		d:      d,
		doh:    doh,
		prefix: "ctrld-ai-live-" + hex.EncodeToString(b[:]),
	}
	t.Cleanup(func() { lw.cleanup(t) })
	return lw
}

// cleanup deletes what the test created, even after a failure.
func (lw *liveWrite) cleanup(t *testing.T) {
	c, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if lw.endpoint != "" {
		if err := lw.d.DeleteDevice(c, lw.endpoint); err != nil && !strings.Contains(err.Error(), "404") {
			t.Errorf("cleanup: delete endpoint: %v", err)
		}
	}
	for _, id := range lw.profiles {
		_ = lw.d.DeleteProfile(c, id) // already deleted by the test when it passed
	}
	profiles, err := lw.m.Profiles(c)
	if err != nil {
		t.Errorf("cleanup: list profiles: %v", err)
		return
	}
	for _, p := range profiles {
		if strings.HasPrefix(p.Name, lw.prefix) {
			t.Errorf("cleanup: a test profile is left behind; delete profiles named %s* from the dashboard", lw.prefix)
		}
	}
}

func wctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	return c
}

// applied checks a write result: applied, and read back as requested. It
// returns a function so that a call's two results can be passed directly.
func applied[T any](res tools.WriteResult[T], err error) func(t *testing.T, step string) tools.WriteResult[T] {
	return func(t *testing.T, step string) tools.WriteResult[T] {
		t.Helper()
		check(t, step, res.Applied, res.MatchesRequest, res.Notes, err)
		return res
	}
}

func check(t *testing.T, step string, done bool, matches *bool, notes []string, err error) {
	t.Helper()
	switch {
	case err != nil:
		t.Fatalf("%s: %v", step, err)
	case !done:
		t.Fatalf("%s: not applied: %v", step, notes)
	case matches == nil || !*matches:
		t.Errorf("%s: the state read back differs from the request: %v", step, notes)
	default:
		t.Logf("%s: ok", step)
	}
}

func TestLiveWrites(t *testing.T) {
	lw := newLiveWrite(t)
	c := wctx(t)
	s := lw.s
	on, off := true, false
	profile := lw.prefix

	// Profile.
	pr := applied(s.CreateProfile(c, tools.CreateProfileRequest{Name: profile}))(t, "create_profile")
	if pr.After == nil {
		t.Fatal("create_profile: the new profile was not read back")
	}
	lw.profiles = append(lw.profiles, pr.After.ID)
	ref := tools.ProfileRequest{Profile: profile}
	applied(s.UpdateProfile(c, tools.UpdateProfileRequest{ProfileRequest: ref, Name: profile + "-a"}))(t, "update_profile")
	profile += "-a"
	ref = tools.ProfileRequest{Profile: profile}

	// Folders and custom rules. Test domains are under example.com
	// (reserved, RFC 2606).
	fr := applied(s.CreateRuleFolder(c, tools.CreateFolderRequest{ProfileRequest: ref, Name: "live"}))(t, "create_rule_folder")
	folder := 0
	if fr.After != nil {
		folder = fr.After.ID
	}
	base := strings.TrimPrefix(lw.prefix, "ctrld-ai-") + ".example.com"
	applied(s.CreateCustomRules(c, tools.CreateRulesRequest{
		ProfileRequest: ref, Patterns: []string{"block." + base, "*.wild." + base}, ActionInput: tools.ActionInput{Action: "block"}, Folder: folder,
	}))(t, "create_custom_rules block")
	applied(s.CreateCustomRules(c, tools.CreateRulesRequest{
		ProfileRequest: ref, Patterns: []string{"spoof." + base}, ActionInput: tools.ActionInput{Action: "spoof", Via: "192.0.2.1"},
	}))(t, "create_custom_rules spoof")
	proxies, err := lw.m.Proxies(c)
	if err != nil || len(proxies) == 0 {
		t.Fatalf("proxies: %v", err)
	}
	applied(s.CreateCustomRules(c, tools.CreateRulesRequest{
		ProfileRequest: ref, Patterns: []string{"redirect." + base}, ActionInput: tools.ActionInput{Action: "redirect", Via: proxies[0].PK},
	}))(t, "create_custom_rules redirect")
	applied(s.UpdateCustomRule(c, tools.UpdateRuleRequest{ProfileRequest: ref, Pattern: "redirect." + base, Enabled: &off}))(t, "update_custom_rule state of a redirect rule")
	applied(s.UpdateCustomRule(c, tools.UpdateRuleRequest{ProfileRequest: ref, Pattern: "spoof." + base, ActionInput: tools.ActionInput{Action: "bypass"}}))(t, "update_custom_rule action")
	applied(s.UpdateCustomRule(c, tools.UpdateRuleRequest{ProfileRequest: ref, Pattern: "spoof." + base, Folder: &folder}))(t, "update_custom_rule folder")
	applied(s.UpdateRuleFolder(c, tools.UpdateFolderRequest{ProfileRequest: ref, Folder: folder, Name: "live-2", Enabled: &off}))(t, "update_rule_folder")

	// Filters, services, default rule, options.
	filters, err := lw.m.Filters(c, pr.After.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range filters {
		if len(f.Levels) > 1 {
			lvl := f.Levels[len(f.Levels)-1].Name
			applied(s.SetProfileFilter(c, tools.SetFilterRequest{ProfileRequest: ref, Filter: f.PK, Enabled: &on, Level: lvl}))(t, "set_profile_filter on with level")
			applied(s.SetProfileFilter(c, tools.SetFilterRequest{ProfileRequest: ref, Filter: f.PK, Enabled: &off}))(t, "set_profile_filter off")
			break
		}
	}
	services, err := lw.m.AllServices(c)
	if err != nil || len(services) == 0 {
		t.Fatalf("services: %v", err)
	}
	svc := string(services[0].PK)
	applied(s.SetProfileService(c, tools.SetServiceRequest{ProfileRequest: ref, Service: svc, ActionInput: tools.ActionInput{Action: "block"}}))(t, "set_profile_service block")
	applied(s.SetProfileService(c, tools.SetServiceRequest{ProfileRequest: ref, Service: svc, Enabled: &off}))(t, "set_profile_service off")
	applied(s.SetDefaultRule(c, tools.SetDefaultRuleRequest{ProfileRequest: ref, ActionInput: tools.ActionInput{Action: "block"}}))(t, "set_default_rule block")
	applied(s.SetDefaultRule(c, tools.SetDefaultRuleRequest{ProfileRequest: ref, ActionInput: tools.ActionInput{Action: "bypass"}}))(t, "set_default_rule bypass")
	options, err := lw.m.Options(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range options {
		if o.Type == "toggle" {
			applied(s.SetProfileOption(c, tools.SetOptionRequest{ProfileRequest: ref, Option: o.PK, Enabled: &on}))(t, "set_profile_option toggle on")
			applied(s.SetProfileOption(c, tools.SetOptionRequest{ProfileRequest: ref, Option: o.PK, Enabled: &off}))(t, "set_profile_option toggle off")
			break
		}
	}

	// Clone, then an endpoint enforcing both profiles.
	cl := applied(s.CreateProfile(c, tools.CreateProfileRequest{Name: lw.prefix + "-clone", CloneFrom: profile}))(t, "create_profile clone")
	if cl.After != nil {
		lw.profiles = append(lw.profiles, cl.After.ID)
		rules, err := lw.m.AllRules(c, cl.After.ID)
		t.Logf("clone copied custom rules: %v (err %v)", len(rules) > 0, err)
	}
	none := 0
	er := applied(s.CreateEndpoint(c, tools.CreateEndpointRequest{Name: lw.prefix, Profile: profile, AnalyticsLevel: &none}))(t, "create_endpoint")
	if er.After != nil {
		lw.endpoint = er.After.ID
	}
	eref := tools.EndpointRequest{Endpoint: lw.prefix}
	applied(s.UpdateEndpoint(c, tools.UpdateEndpointRequest{EndpointRequest: eref, SecondProfile: lw.prefix + "-clone"}))(t, "update_endpoint second profile")
	applied(s.UpdateEndpoint(c, tools.UpdateEndpointRequest{EndpointRequest: eref, SecondProfile: "none"}))(t, "update_endpoint remove second profile")

	// Observation, not an assertion: does a disabled folder disable its
	// rules? The block rule is in the folder disabled above.
	if lw.endpoint != "" {
		time.Sleep(2 * time.Second)
		v, err := lw.doh.Lookup(c, lw.endpoint, "block."+base, "A")
		if err == nil {
			t.Logf("observation: rule in a disabled folder: matched %v, verdict %+v", v.Matched, v.Label)
		}
	}

	// Destructive tools, in two steps.
	twoStep(t, "delete_custom_rules", func(tok string) (bool, string, error) {
		r, err := s.DeleteCustomRules(c, tools.DeleteRulesRequest{ProfileRequest: ref, Patterns: []string{"redirect." + base}, ConfirmRequest: tools.ConfirmRequest{ConfirmationToken: tok}})
		return r.Deleted, r.ConfirmationToken, err
	})
	twoStep(t, "delete_rule_folder", func(tok string) (bool, string, error) {
		r, err := s.DeleteRuleFolder(c, tools.DeleteFolderRequest{ProfileRequest: ref, Folder: folder, ConfirmRequest: tools.ConfirmRequest{ConfirmationToken: tok}})
		return r.Deleted, r.ConfirmationToken, err
	})
	twoStep(t, "delete_endpoint", func(tok string) (bool, string, error) {
		r, err := s.DeleteEndpoint(c, tools.DeleteEndpointRequest{EndpointRequest: eref, ConfirmRequest: tools.ConfirmRequest{ConfirmationToken: tok}})
		return r.Deleted, r.ConfirmationToken, err
	})
	lw.endpoint = ""
	for _, name := range []string{profile, lw.prefix + "-clone"} {
		twoStep(t, "delete_profile", func(tok string) (bool, string, error) {
			r, err := s.DeleteProfile(c, tools.DeleteProfileRequest{ProfileRequest: tools.ProfileRequest{Profile: name}, ConfirmRequest: tools.ConfirmRequest{ConfirmationToken: tok}})
			return r.Deleted, r.ConfirmationToken, err
		})
	}
}

func twoStep(t *testing.T, step string, call func(confirmation string) (deleted bool, token string, err error)) {
	t.Helper()
	deleted, tok, err := call("")
	if err != nil || deleted || tok == "" {
		t.Fatalf("%s preview: deleted=%v err=%v", step, deleted, err)
	}
	if deleted, _, err = call(tok); err != nil || !deleted {
		t.Fatalf("%s confirm: deleted=%v err=%v", step, deleted, err)
	}
	t.Logf("%s: ok", step)
}
