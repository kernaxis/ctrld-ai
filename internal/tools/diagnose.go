package tools

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kernaxis/ctrld-ai/internal/controld/analytics"
	"github.com/kernaxis/ctrld-ai/internal/controld/dohverdict"
	"github.com/kernaxis/ctrld-ai/internal/controld/management"
	"github.com/kernaxis/ctrld-ai/internal/diagnostics"
)

// ErrVerdictsDisabled is returned when the deployment disables DoH verdicts.
var ErrVerdictsDisabled = errors.New("live DNS verdicts are disabled on this server")

// explainTimeout bounds the whole explanation across its sources.
const explainTimeout = 20 * time.Second

// verdictLayers name the DoH verdict sources like the other layers.
var verdictLayers = map[string]string{"bl": "filter", "svc": "service", "rules": "custom_rule", "default": "default"}

// --- live verdict ---

// VerdictRequest is the input of check_domain_verdict.
type VerdictRequest struct {
	EndpointRequest
	Domain string `json:"domain" jsonschema:"domain to resolve (ASCII; punycode for internationalized names)"`
	Type   string `json:"type,omitempty" jsonschema:"query type (default A)"`
}

// VerdictView is a live verdict.
type VerdictView struct {
	Source   string                `json:"source" jsonschema:"always unofficial: an undocumented extension of the Control D resolver"`
	Endpoint Ref                   `json:"endpoint"`
	Domain   string                `json:"domain"`
	Type     string                `json:"type"`
	Matched  bool                  `json:"matched" jsonschema:"false when no rule, service or filter matched: the query was bypassed by default"`
	Decision *diagnostics.Decision `json:"decision,omitempty"`
	RCode    int                   `json:"rcode"`
	Answers  []string              `json:"answers"`
}

// CheckVerdict resolves a domain on an endpoint and returns the verdict.
func (s *Service) CheckVerdict(ctx context.Context, r VerdictRequest) (VerdictView, error) {
	if s.doh == nil {
		return VerdictView{}, ErrVerdictsDisabled
	}
	d, err := s.resolveEndpoint(ctx, r.Endpoint)
	if err != nil {
		return VerdictView{}, err
	}
	return s.verdict(ctx, d, r.Domain, r.Type)
}

func (s *Service) verdict(ctx context.Context, d management.Device, domain, qtype string) (VerdictView, error) {
	v, err := s.doh.Lookup(ctx, d.PK, domain, qtype)
	if err != nil {
		if errors.Is(err, dohverdict.ErrInvalidInput) {
			return VerdictView{}, fmt.Errorf("%w: %v", ErrInvalidArgument, err)
		}
		return VerdictView{}, err
	}
	out := VerdictView{Source: v.Label, Endpoint: Ref{ID: d.PK, Name: d.Name}, Domain: v.Name, Type: v.Type,
		Matched: v.Matched, RCode: v.RCode, Answers: []string{}}
	for _, a := range v.Answers {
		out.Answers = append(out.Answers, a.Type+" "+a.Data)
	}
	if v.Matched {
		dec := diagnostics.Decision{Layer: layerName(v.Layer), Match: v.Match, ProfileID: v.ProfileID}
		if v.Action != nil {
			dec.Action = actionLabel(*v.Action)
		}
		out.Decision = &dec
	} else {
		out.Decision = &diagnostics.Decision{Layer: "default", Action: "bypass"}
	}
	return out, nil
}

func layerName(src string) string {
	if l, ok := verdictLayers[src]; ok {
		return l
	}
	return src
}

// --- explanation ---

// ExplainRequest is the input of explain_domain_policy.
type ExplainRequest struct {
	Endpoint string `json:"endpoint,omitempty" jsonschema:"endpoint ID or name (preferred: covers every profile it enforces)"`
	Profile  string `json:"profile,omitempty" jsonschema:"profile ID or name, when no endpoint is given"`
	Domain   string `json:"domain" jsonschema:"domain to explain (ASCII; punycode for internationalized names)"`
	Type     string `json:"type,omitempty" jsonschema:"query type for the live verdict (default A)"`
	Evidence string `json:"evidence_window,omitempty" jsonschema:"how far back to look for logged queries, such as 24h or 7d (default 24h, at most 33d)"`
}

// LoggedQuery is a past query of the domain.
type LoggedQuery struct {
	Time         string `json:"time"`
	Action       string `json:"action"`
	Trigger      string `json:"trigger,omitempty"`
	TriggerValue string `json:"trigger_value,omitempty"`
	EndpointID   string `json:"endpoint_id"`
	ProfileID    string `json:"profile_id,omitempty"`
	Type         string `json:"type"`
}

// SourceStatus says whether a source contributed and why not.
type SourceStatus struct {
	Used   bool   `json:"used"`
	Reason string `json:"reason,omitempty"`
}

// Explanation is the result of explain_domain_policy.
type Explanation struct {
	Domain        string                        `json:"domain"`
	Endpoint      *Ref                          `json:"endpoint,omitempty"`
	Profiles      []Ref                         `json:"profiles" jsonschema:"enforced profiles, in order"`
	Conclusion    *diagnostics.Decision         `json:"conclusion,omitempty" jsonschema:"best available answer; absent when no source could decide"`
	ConcludedBy   string                        `json:"concluded_by" jsonschema:"live_verdict, query_log, configuration_model or none"`
	Discrepancies []string                      `json:"discrepancies" jsonschema:"disagreements between sources; each needs attention"`
	Configuration diagnostics.ConfigExplanation `json:"configuration"`
	LiveVerdict   *VerdictView                  `json:"live_verdict,omitempty"`
	QueryLog      []LoggedQuery                 `json:"query_log,omitempty" jsonschema:"latest logged queries of this domain, newest first"`
	Sources       map[string]SourceStatus       `json:"sources" jsonschema:"which sources contributed: configuration, live_verdict, query_log"`
}

// ExplainDomain combines configuration, live verdict and query log.
func (s *Service) ExplainDomain(ctx context.Context, r ExplainRequest) (Explanation, error) {
	if (r.Endpoint == "") == (r.Profile == "") {
		return Explanation{}, fmt.Errorf("%w: give exactly one of endpoint or profile", ErrInvalidArgument)
	}
	domain, err := dohverdict.NormalizeName(r.Domain)
	if err != nil {
		return Explanation{}, fmt.Errorf("%w: %v", ErrInvalidArgument, err)
	}
	domain = strings.ToLower(domain)
	evidence := WindowRequest{Last: r.Evidence}
	w, err := evidence.resolve(s.now(), rawRetention)
	if err != nil {
		return Explanation{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, explainTimeout)
	defer cancel()

	profiles, err := s.m.Profiles(ctx)
	if err != nil {
		return Explanation{}, err
	}
	out := Explanation{Domain: domain, Profiles: []Ref{}, Discrepancies: []string{}, Sources: map[string]SourceStatus{}}
	var enforced []management.Profile
	var verdictEndpoint *management.Device
	if r.Endpoint != "" {
		d, err := s.resolveEndpoint(ctx, r.Endpoint)
		if err != nil {
			return Explanation{}, err
		}
		out.Endpoint = &Ref{ID: d.PK, Name: d.Name}
		for _, ref := range []*management.DeviceRef{d.Profile, d.Profile2} {
			if ref == nil || ref.PK == "" {
				continue
			}
			p, ok := findProfile(profiles, ref.PK)
			if !ok {
				p = management.Profile{PK: ref.PK, Name: ref.Name}
			}
			enforced = append(enforced, p)
		}
		verdictEndpoint = &d
	} else {
		p, err := resolve(profiles, strings.TrimSpace(r.Profile), "profile", "list_profiles",
			func(p management.Profile) []string { return []string{p.PK} }, func(p management.Profile) string { return p.Name })
		if err != nil {
			return Explanation{}, err
		}
		enforced = []management.Profile{p}
		verdictEndpoint, err = s.soleEnforcer(ctx, p.PK)
		if err != nil {
			return Explanation{}, err
		}
	}
	for _, p := range enforced {
		out.Profiles = append(out.Profiles, Ref{ID: p.PK, Name: p.Name})
	}

	// The three sources are independent: run them together, and let a
	// failing source degrade the result instead of failing it.
	var (
		wg                  sync.WaitGroup
		policies            []diagnostics.Policy
		cfgErr, vErr, lgErr error
		verdict             VerdictView
		logged              []LoggedQuery
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		policies, cfgErr = s.policies(ctx, enforced)
	}()
	switch {
	case s.doh == nil:
		out.Sources["live_verdict"] = SourceStatus{Reason: "live DNS verdicts are disabled on this server"}
	case verdictEndpoint == nil:
		out.Sources["live_verdict"] = SourceStatus{Reason: "no endpoint enforces only this profile; pass an endpoint to get a live verdict"}
	default:
		wg.Add(1)
		go func() {
			defer wg.Done()
			verdict, vErr = s.verdict(ctx, *verdictEndpoint, domain, r.Type)
		}()
	}
	if s.an == nil {
		out.Sources["query_log"] = SourceStatus{Reason: "analytics is disabled on this server"}
	} else {
		wg.Add(1)
		go func() {
			defer wg.Done()
			logged, lgErr = s.loggedQueries(ctx, domain, w, out.Endpoint, enforced)
		}()
	}
	wg.Wait()

	if cfgErr != nil {
		out.Sources["configuration"] = SourceStatus{Reason: cfgErr.Error()}
	} else {
		out.Configuration = diagnostics.ExplainConfig(domain, policies)
		out.Sources["configuration"] = SourceStatus{Used: true}
	}
	if _, set := out.Sources["live_verdict"]; !set {
		if vErr != nil {
			out.Sources["live_verdict"] = SourceStatus{Reason: vErr.Error()}
		} else {
			out.LiveVerdict = &verdict
			out.Sources["live_verdict"] = SourceStatus{Used: true}
			if verdictEndpoint != nil && out.Endpoint == nil {
				out.Configuration.Notes = append(out.Configuration.Notes,
					fmt.Sprintf("The live verdict was taken on endpoint %s (ID %s), which enforces only this profile.", verdictEndpoint.Name, verdictEndpoint.PK))
			}
		}
	}
	if _, set := out.Sources["query_log"]; !set {
		switch {
		case lgErr != nil:
			out.Sources["query_log"] = SourceStatus{Reason: lgErr.Error()}
		case len(logged) == 0:
			out.Sources["query_log"] = SourceStatus{Reason: fmt.Sprintf("no logged query of this domain since %s (the query log needs the full analytics level)", w.Start.Format(time.RFC3339))}
		default:
			out.QueryLog = logged
			out.Sources["query_log"] = SourceStatus{Used: true}
		}
	}
	if cfgErr != nil && out.LiveVerdict == nil && len(out.QueryLog) == 0 {
		return Explanation{}, cfgErr
	}
	conclude(&out)
	return out, nil
}

func findProfile(ps []management.Profile, id string) (management.Profile, bool) {
	for _, p := range ps {
		if p.PK == id {
			return p, true
		}
	}
	return management.Profile{}, false
}

// soleEnforcer picks an endpoint enforcing only this profile, so that its
// verdict is attributable to the profile.
func (s *Service) soleEnforcer(ctx context.Context, profileID string) (*management.Device, error) {
	devices, err := s.m.Devices(ctx)
	if err != nil {
		return nil, err
	}
	sort.Slice(devices, func(i, j int) bool { return devices[i].PK < devices[j].PK })
	for i, d := range devices {
		if d.Profile != nil && d.Profile.PK == profileID && (d.Profile2 == nil || d.Profile2.PK == "") {
			return &devices[i], nil
		}
	}
	return nil, nil
}

// policies loads what the configuration walk needs, one profile at a time.
func (s *Service) policies(ctx context.Context, profiles []management.Profile) ([]diagnostics.Policy, error) {
	out := make([]diagnostics.Policy, 0, len(profiles))
	for _, p := range profiles {
		pol, err := s.policy(ctx, p)
		if err != nil {
			return nil, err
		}
		out = append(out, pol)
	}
	return out, nil
}

func (s *Service) policy(ctx context.Context, p management.Profile) (diagnostics.Policy, error) {
	pol := diagnostics.Policy{ProfileID: p.PK, ProfileName: p.Name, DisabledFolders: map[int]bool{},
		EnabledFilters: int(p.Summary.Filters.Count + p.Summary.ExternalFilters.Count), ServiceRules: int(p.Summary.Services.Count)}
	rules, err := s.m.AllRules(ctx, p.PK)
	if err != nil {
		return pol, err
	}
	for _, r := range rules {
		pol.Rules = append(pol.Rules, diagnostics.Rule{Pattern: r.PK, Action: int(r.Action.Do), Via: r.Action.Via,
			Enabled: r.Action.Status == 1, Folder: int(r.Group), Order: int(r.Order)})
	}
	if p.Summary.Groups.Count > 0 {
		groups, err := s.m.Groups(ctx, p.PK)
		if err != nil {
			return pol, err
		}
		for _, g := range groups {
			if g.Action.Status != 1 {
				pol.DisabledFolders[int(g.PK)] = true
			}
		}
	}
	def, err := s.m.DefaultRule(ctx, p.PK)
	if err != nil {
		return pol, err
	}
	if def != nil {
		pol.Default = &diagnostics.Rule{Action: int(def.Do), Via: def.Via, Enabled: def.Status == 1}
	}
	return pol, nil
}

// loggedQueries returns the latest queries of the domain on the endpoint or
// profiles under study.
func (s *Service) loggedQueries(ctx context.Context, domain string, w analytics.Window, endpoint *Ref, profiles []management.Profile) ([]LoggedQuery, error) {
	f := analytics.Filters{Questions: []string{domain}}
	if endpoint != nil {
		f.EndpointIDs = []string{endpoint.ID}
	} else {
		for _, p := range profiles {
			f.ProfileIDs = append(f.ProfileIDs, p.PK)
		}
	}
	page, err := s.an.ActivityLog(ctx, analytics.ActivityPageRequest{Window: w, Filters: f, PageSize: 5, SortOrder: "desc"})
	if err != nil {
		return nil, err
	}
	out := []LoggedQuery{}
	for _, q := range page.Queries {
		out = append(out, LoggedQuery{Time: q.Timestamp, Action: analyticsActionLabel(int(q.Action)), Trigger: q.Trigger,
			TriggerValue: q.TriggerValue, EndpointID: q.EndpointID, ProfileID: q.ProfileID, Type: q.RRType})
	}
	return out, nil
}

// logTriggerLayers map query-log triggers to layer names.
var logTriggerLayers = map[string]string{"custom": "custom_rule", "service": "service", "filter": "filter", "default": "default"}

// conclude picks the best source (live verdict, then the latest logged
// query, then the configuration model) and records disagreements.
func conclude(e *Explanation) {
	var fromLog *diagnostics.Decision
	if len(e.QueryLog) > 0 {
		q := e.QueryLog[0]
		layer := q.Trigger
		if l, ok := logTriggerLayers[q.Trigger]; ok {
			layer = l
		}
		fromLog = &diagnostics.Decision{Layer: layer, Action: q.Action, Match: q.TriggerValue, ProfileID: q.ProfileID}
	}
	cfg := e.Configuration.Decision
	switch {
	case e.LiveVerdict != nil:
		e.Conclusion, e.ConcludedBy = e.LiveVerdict.Decision, "live_verdict"
	case fromLog != nil:
		e.Conclusion, e.ConcludedBy = fromLog, "query_log"
	case cfg != nil:
		e.Conclusion, e.ConcludedBy = cfg, "configuration_model"
	default:
		e.ConcludedBy = "none"
		return
	}
	compare := func(name string, d *diagnostics.Decision) {
		if d == nil || d == e.Conclusion {
			return
		}
		if d.Layer != e.Conclusion.Layer || d.Action != e.Conclusion.Action ||
			(d.Match != "" && e.Conclusion.Match != "" && !strings.EqualFold(d.Match, e.Conclusion.Match)) {
			e.Discrepancies = append(e.Discrepancies, fmt.Sprintf("%s says %s by %s%s, but %s says %s by %s%s.",
				name, d.Action, d.Layer, matchSuffix(d), e.ConcludedBy, e.Conclusion.Action, e.Conclusion.Layer, matchSuffix(e.Conclusion)))
		}
	}
	if e.Configuration.Determined {
		compare("configuration_model", cfg)
	}
	if e.ConcludedBy == "live_verdict" && fromLog != nil {
		compare("the query log (latest query, "+e.QueryLog[0].Time+", possibly before a configuration change)", fromLog)
	}
}

func matchSuffix(d *diagnostics.Decision) string {
	if d.Match == "" {
		return ""
	}
	return " (" + d.Match + ")"
}

// --- audit and comparison ---

// AuditResult is the result of audit_profile.
type AuditResult struct {
	Profile  Ref                   `json:"profile"`
	Findings []diagnostics.Finding `json:"findings"`
}

// AuditProfile runs the deterministic profile checks.
func (s *Service) AuditProfile(ctx context.Context, r ProfileRequest) (AuditResult, error) {
	p, err := s.resolveProfile(ctx, r.Profile)
	if err != nil {
		return AuditResult{}, err
	}
	pol, err := s.policy(ctx, p)
	if err != nil {
		return AuditResult{}, err
	}
	groups, err := s.m.Groups(ctx, p.PK)
	if err != nil {
		return AuditResult{}, err
	}
	devices, err := s.m.Devices(ctx)
	if err != nil {
		return AuditResult{}, err
	}
	catalog, err := s.options.get(ctx)
	if err != nil {
		return AuditResult{}, err
	}
	in := diagnostics.AuditInput{Rules: pol.Rules, Default: pol.Default, EnabledFilters: pol.EnabledFilters}
	for _, g := range groups {
		in.Folders = append(in.Folders, diagnostics.Folder{ID: int(g.PK), Name: g.Name, Enabled: g.Action.Status == 1, Rules: int(g.Count)})
	}
	for _, d := range devices {
		if enforces(d, p.PK) {
			in.EnforcingEndpoints++
		}
	}
	for _, o := range optionSettings(catalog, p.Summary.Options.Data) {
		in.Options = append(in.Options, diagnostics.OptionState{ID: o.ID, Title: o.Title, Value: o.Value, IsDefault: o.IsDefault})
	}
	return AuditResult{Profile: Ref{ID: p.PK, Name: p.Name}, Findings: diagnostics.Audit(in)}, nil
}

// CompareRequest is the input of compare_profiles.
type CompareRequest struct {
	ProfileA string `json:"profile_a" jsonschema:"first profile (ID or name)"`
	ProfileB string `json:"profile_b" jsonschema:"second profile (ID or name)"`
}

// Comparison is the result of compare_profiles.
type Comparison struct {
	A           Ref                     `json:"a"`
	B           Ref                     `json:"b"`
	DefaultRule diagnostics.SectionDiff `json:"default_rule"`
	Filters     diagnostics.SectionDiff `json:"filters" jsonschema:"enabled filters, with their level"`
	Services    diagnostics.SectionDiff `json:"services" jsonschema:"service rules"`
	CustomRules diagnostics.SectionDiff `json:"custom_rules" jsonschema:"custom rules by pattern"`
	Options     diagnostics.SectionDiff `json:"options" jsonschema:"options set away from their default"`
}

const compareLimit = 100

// CompareProfiles diffs two profiles section by section.
func (s *Service) CompareProfiles(ctx context.Context, r CompareRequest) (Comparison, error) {
	a, err := s.resolveProfile(ctx, r.ProfileA)
	if err != nil {
		return Comparison{}, err
	}
	b, err := s.resolveProfile(ctx, r.ProfileB)
	if err != nil {
		return Comparison{}, err
	}
	sa, err := s.snapshot(ctx, a)
	if err != nil {
		return Comparison{}, err
	}
	sb, err := s.snapshot(ctx, b)
	if err != nil {
		return Comparison{}, err
	}
	return Comparison{
		A: Ref{ID: a.PK, Name: a.Name}, B: Ref{ID: b.PK, Name: b.Name},
		DefaultRule: diagnostics.CompareMaps(sa.def, sb.def, compareLimit),
		Filters:     diagnostics.CompareMaps(sa.filters, sb.filters, compareLimit),
		Services:    diagnostics.CompareMaps(sa.services, sb.services, compareLimit),
		CustomRules: diagnostics.CompareMaps(sa.rules, sb.rules, compareLimit),
		Options:     diagnostics.CompareMaps(sa.options, sb.options, compareLimit),
	}, nil
}

type snapshot struct{ def, filters, services, rules, options map[string]string }

func describe(a management.Action) string {
	v := actionOf(a)
	s := v.Label
	if v.Via != "" {
		s += " via " + v.Via
	}
	if !v.Enabled {
		s += " (disabled)"
	}
	return s
}

func (s *Service) snapshot(ctx context.Context, p management.Profile) (snapshot, error) {
	snap := snapshot{def: map[string]string{}, filters: map[string]string{}, services: map[string]string{}, rules: map[string]string{}, options: map[string]string{}}
	def, err := s.m.DefaultRule(ctx, p.PK)
	if err != nil {
		return snap, err
	}
	snap.def["default"] = "bypass (unset)"
	if def != nil {
		snap.def["default"] = describe(*def)
	}
	for _, get := range []func(context.Context, string) ([]management.Filter, error){s.m.Filters, s.m.ExternalFilters} {
		fs, err := get(ctx, p.PK)
		if err != nil {
			return snap, err
		}
		for _, f := range fs {
			if f.Status == 1 {
				lvl := "enabled"
				if f.Action != nil && f.Action.Level != "" {
					lvl = f.Action.Level
				}
				snap.filters[f.PK] = lvl
			}
		}
	}
	svcs, err := s.m.ProfileServices(ctx, p.PK)
	if err != nil {
		return snap, err
	}
	for _, sv := range svcs {
		if sv.Action != nil {
			snap.services[string(sv.PK)] = describe(*sv.Action)
		}
	}
	rules, err := s.m.AllRules(ctx, p.PK)
	if err != nil {
		return snap, err
	}
	for _, r := range rules {
		snap.rules[strings.ToLower(r.PK)] = describe(r.Action)
	}
	for _, o := range p.Summary.Options.Data {
		snap.options[o.PK] = o.Value.String()
	}
	return snap, nil
}
