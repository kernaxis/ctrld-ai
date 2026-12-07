package dohverdict

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"

	"github.com/kernaxis/ctrld-ai/internal/controld/upstream"
)

// Bodies are hand-written from the observed wire-format JSON.
const (
	matched = `{"QR":true,"RCODE":0,"QNAME":"ads.example.","QTYPEname":"A","answerRRs":[{"NAME":"ads.example.","TYPE":1,"TYPEname":"A","TTL":10,"CLASS":1,"rdataA":"0.0.0.0"}],"controld":{"verdict":{"profileID":"prof0001","verdictAction":"0","verdictMatch":"ads","verdictSource":"bl"}},"dateSeconds":1}`
	noMatch = `{"QR":true,"RCODE":0,"QNAME":"ok.example.","QTYPEname":"A","answerRRs":[{"NAME":"ok.example.","TYPEname":"CNAME","TTL":300,"rdataCNAME":"cdn.example."}],"controld":{"verdict":{}}}`
	noExt   = `{"QR":true,"RCODE":0}`
)

func newTestClient(t *testing.T, body string) (*Client, func() []*http.Request) {
	t.Helper()
	var mu sync.Mutex
	var reqs []*http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		reqs = append(reqs, r.Clone(r.Context()))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/dns+json")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	c, err := New(Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	return c, func() []*http.Request {
		mu.Lock()
		defer mu.Unlock()
		return reqs
	}
}

func TestLookupMatched(t *testing.T) {
	c, reqs := newTestClient(t, matched)
	v, err := c.Lookup(context.Background(), "abc123def4", "Ads.Example.", "a")
	if err != nil {
		t.Fatal(err)
	}
	if !v.Matched || v.Action == nil || *v.Action != 0 || v.Layer != "bl" || v.Match != "ads" || v.ProfileID != "prof0001" || v.Label != Label {
		t.Errorf("verdict = %+v", v)
	}
	if len(v.Answers) != 1 || v.Answers[0].Data != "0.0.0.0" || v.Answers[0].TTL != 10 {
		t.Errorf("answers = %+v", v.Answers)
	}
	r := reqs()[0]
	want := url.Values{"name": {"Ads.Example"}, "type": {"A"}, "controld": {"1"}, "no_log": {"1"}}
	if r.URL.Path != "/abc123def4" || r.URL.Query().Encode() != want.Encode() {
		t.Errorf("request = %s?%s", r.URL.Path, r.URL.RawQuery)
	}
	if r.Header.Get("Accept") != "application/dns+json" || r.Header.Get("Authorization") != "" {
		t.Errorf("headers = %v", r.Header)
	}
}

func TestLookupNoMatch(t *testing.T) {
	c, _ := newTestClient(t, noMatch)
	v, err := c.Lookup(context.Background(), "abc123def4", "ok.example", "")
	if err != nil {
		t.Fatal(err)
	}
	if v.Matched || v.Action != nil || v.Type != "A" || v.Answers[0].Data != "cdn.example." {
		t.Errorf("verdict = %+v", v)
	}
}

func TestLookupWithoutExtensionIsInvalid(t *testing.T) {
	c, _ := newTestClient(t, noExt)
	if _, err := c.Lookup(context.Background(), "abc123def4", "ok.example", "A"); !errors.Is(err, upstream.ErrInvalidResponse) {
		t.Fatalf("err = %v", err)
	}
}

func TestLookupValidation(t *testing.T) {
	c, reqs := newTestClient(t, matched)
	for _, in := range [][3]string{
		{"", "a.example", "A"},
		{"../x", "a.example", "A"},
		{"abc", "", "A"},
		{"abc", "a..example", "A"},
		{"abc", "-a.example", "A"},
		{"abc", "exämple.com", "A"},
		{"abc", "a.example/x", "A"},
		{"abc", "a.example", "ANY"},
		{"abc", string(make([]byte, 254)), "A"},
	} {
		if _, err := c.Lookup(context.Background(), in[0], in[1], in[2]); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%q: err = %v", in, err)
		}
	}
	if _, err := c.Lookup(context.Background(), "abc", "_dmarc.xn--exmple-cua.com", "TXT"); err != nil {
		t.Errorf("valid punycode/underscore name rejected: %v", err)
	}
	if n := len(reqs()); n != 1 {
		t.Errorf("%d requests sent, want only the valid one", n)
	}
}
