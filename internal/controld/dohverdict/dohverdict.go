// Package dohverdict asks the Control D DoH resolver which policy layer
// decides a query, through the resolver's undocumented verdict extension.
//
// It is NOT part of the official API: results are labeled unofficial, it
// sends no API token, and it performs a real DNS resolution on the user's
// endpoint. The no_log option keeps the test query out of the account's
// activity log; that was verified but is not contractually guaranteed.
package dohverdict

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/time/rate"

	"github.com/kernaxis/ctrld-ai/internal/config"
	"github.com/kernaxis/ctrld-ai/internal/controld/upstream"
)

// Source labels this client in errors and logs.
const Source = "doh"

// Label marks every result of this package.
const Label = "unofficial (Control D DoH resolver extension)"

// BaseURL is the public resolver.
const BaseURL = "https://dns.controld.com"

const (
	timeout      = 5 * time.Second
	maxBodyBytes = 64 << 10
	requestRate  = rate.Limit(5)
	requestBurst = 10
	maxNameLen   = 253
)

// ErrInvalidInput reports a rejected endpoint ID, name or type.
var ErrInvalidInput = errors.New("doh verdict: invalid input")

var (
	endpointPattern = regexp.MustCompile(`^[A-Za-z0-9]{1,64}$`)
	labelPattern    = regexp.MustCompile(`^[A-Za-z0-9_]([A-Za-z0-9_-]{0,61}[A-Za-z0-9_])?$`)
)

// Types lists the supported query types.
var Types = []string{"A", "AAAA", "CNAME", "HTTPS", "SVCB", "MX", "TXT", "NS", "SOA", "PTR", "SRV", "CAA"}

// Options configures the client.
type Options struct {
	UserAgent string
	Logger    *slog.Logger
	// BaseURL and Transport override the network for tests only.
	BaseURL   string
	Transport http.RoundTripper
}

// Client queries verdicts.
type Client struct {
	c *upstream.Client
}

// New returns a client. It holds no credential.
func New(o Options) (*Client, error) {
	base := o.BaseURL
	if base == "" {
		base = BaseURL
	}
	c, err := upstream.NewClient(upstream.Options{
		Source:       Source,
		BaseURL:      base,
		Token:        upstream.TokenBinding{Token: config.Secret{}, Policy: upstream.SafeMethodsOnly},
		Timeout:      timeout,
		MaxBodyBytes: maxBodyBytes,
		Rate:         requestRate,
		Burst:        requestBurst,
		UserAgent:    o.UserAgent,
		Logger:       o.Logger,
		Base:         o.Transport,
	})
	if err != nil {
		return nil, err
	}
	return &Client{c: c}, nil
}

// Health reports the last known resolver state.
func (c *Client) Health() upstream.HealthSnapshot { return c.c.Health().Snapshot() }

// Verdict is the resolver's decision for one query.
type Verdict struct {
	Label      string   `json:"label"`
	EndpointID string   `json:"endpoint_id"`
	Name       string   `json:"name"`
	Type       string   `json:"type"`
	RCode      int      `json:"rcode"`
	Answers    []Answer `json:"answers,omitempty"`
	// Matched is false when the resolver reported no verdict: no rule,
	// filter, service or default rule decided the query.
	Matched bool `json:"matched"`
	// Action is the decision (0 block, 1 bypass, 2 redirect), when matched.
	Action *int `json:"action,omitempty"`
	// Layer is the deciding layer: bl (filter), svc (service), rules (custom
	// rule), default (default rule).
	Layer string `json:"layer,omitempty"`
	// Match is the matching rule, filter or service identifier.
	Match     string `json:"match,omitempty"`
	ProfileID string `json:"profile_id,omitempty"`
}

// Answer is one resolved record.
type Answer struct {
	Name string `json:"name"`
	Type string `json:"type"`
	TTL  int64  `json:"ttl"`
	Data string `json:"data"`
}

type dnsJSON struct {
	RCode    upstream.FlexInt `json:"RCODE"`
	Answers  []map[string]any `json:"answerRRs"`
	ControlD *struct {
		Verdict struct {
			Action    *upstream.FlexInt `json:"verdictAction"`
			Source    string            `json:"verdictSource"`
			Match     string            `json:"verdictMatch"`
			ProfileID string            `json:"profileID"`
		} `json:"verdict"`
	} `json:"controld"`
}

// Lookup resolves name/type on the endpoint and returns the verdict.
func (c *Client) Lookup(ctx context.Context, endpointID, name, qtype string) (*Verdict, error) {
	name, qtype, err := validate(endpointID, name, qtype)
	if err != nil {
		return nil, err
	}
	r := upstream.Request{
		Method: http.MethodGet,
		Op:     "GET /{endpoint}?controld=1",
		Path:   upstream.PathOf(endpointID),
		Query:  url.Values{"name": {name}, "type": {qtype}, "controld": {"1"}, "no_log": {"1"}},
		Header: http.Header{"Accept": {"application/dns+json"}},
	}
	resp, err := c.c.Do(ctx, r)
	if err != nil {
		return nil, err
	}
	var msg dnsJSON
	if err := c.c.DecodeJSON(r, resp.Body, &msg); err != nil {
		return nil, err
	}
	if msg.ControlD == nil {
		// Without the extension object the verdict is unknown, not "no match".
		return nil, &upstream.APIError{Source: Source, Op: r.Op, HTTPStatus: resp.Status, Kind: upstream.ErrInvalidResponse, Message: "response has no controld verdict object"}
	}
	v := &Verdict{Label: Label, EndpointID: endpointID, Name: name, Type: qtype, RCode: int(msg.RCode)}
	for _, a := range msg.Answers {
		v.Answers = append(v.Answers, answerOf(a))
	}
	vd := msg.ControlD.Verdict
	if vd.Action != nil || vd.Source != "" || vd.Match != "" {
		v.Matched = true
		v.Layer, v.Match, v.ProfileID = vd.Source, vd.Match, vd.ProfileID
		if vd.Action != nil {
			a := int(*vd.Action)
			v.Action = &a
		}
	}
	return v, nil
}

// answerOf maps a wire-format record; the data field is named after its type
// (rdataA, rdataCNAME, ...).
func answerOf(m map[string]any) Answer {
	a := Answer{}
	a.Name, _ = m["NAME"].(string)
	a.Type, _ = m["TYPEname"].(string)
	if ttl, ok := m["TTL"].(float64); ok {
		a.TTL = int64(ttl)
	}
	for k, val := range m {
		if strings.HasPrefix(k, "rdata") {
			a.Data = fmt.Sprint(val)
			break
		}
	}
	return a
}

// NormalizeName trims spaces and the trailing dot of a DNS name and checks
// that it is an ASCII name (letters, digits, hyphens, underscores). Case is
// kept. Internationalized names must be given in punycode.
func NormalizeName(name string) (string, error) {
	name = strings.TrimSuffix(strings.TrimSpace(name), ".")
	if name == "" || len(name) > maxNameLen {
		return "", fmt.Errorf("%w: name must be 1 to %d characters", ErrInvalidInput, maxNameLen)
	}
	for _, label := range strings.Split(name, ".") {
		if !labelPattern.MatchString(label) {
			return "", fmt.Errorf("%w: %q is not an ASCII DNS name (internationalized names must be given in punycode form)", ErrInvalidInput, name)
		}
	}
	return name, nil
}

func validate(endpointID, name, qtype string) (string, string, error) {
	if !endpointPattern.MatchString(endpointID) {
		return "", "", fmt.Errorf("%w: endpoint ID must be alphanumeric", ErrInvalidInput)
	}
	name, err := NormalizeName(name)
	if err != nil {
		return "", "", err
	}
	qtype = strings.ToUpper(strings.TrimSpace(qtype))
	if qtype == "" {
		qtype = "A"
	}
	if !slices.Contains(Types, qtype) {
		return "", "", fmt.Errorf("%w: type must be one of %s", ErrInvalidInput, strings.Join(Types, ", "))
	}
	return name, qtype, nil
}
