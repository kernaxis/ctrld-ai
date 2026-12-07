package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"github.com/kernaxis/ctrld-ai/internal/config"
)

const testToken = "test-token-value-123"

type fixture struct {
	srv    *httptest.Server
	hits   atomic.Int32
	client *Client
	logs   *bytes.Buffer
	sleeps []time.Duration
	mu     sync.Mutex
}

func newFixture(t *testing.T, policy MethodPolicy, h http.HandlerFunc) *fixture {
	t.Helper()
	f := &fixture{logs: &bytes.Buffer{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		h(w, r)
	}))
	t.Cleanup(f.srv.Close)
	c, err := NewClient(Options{
		Source:       "management",
		BaseURL:      f.srv.URL,
		Token:        TokenBinding{Token: config.NewSecret(testToken), Policy: policy},
		Timeout:      2 * time.Second,
		MaxBodyBytes: 1024,
		Rate:         rate.Inf,
		Burst:        1,
		UserAgent:    "ctrld-ai/test",
		Logger:       slog.New(slog.NewJSONHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	if err != nil {
		t.Fatal(err)
	}
	c.sleep = func(_ context.Context, d time.Duration) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.sleeps = append(f.sleeps, d)
		return nil
	}
	f.client = c
	return f
}

func get(f *fixture) (*Response, error) {
	return f.client.Do(context.Background(), Request{Method: "GET", Op: "GET /x", Path: "/x"})
}

func TestTokenAndHeaders(t *testing.T) {
	f := newFixture(t, nil, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testToken || r.Header.Get("User-Agent") != "ctrld-ai/test" || r.Header.Get("Accept") != "application/json" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"success":true,"body":{"v":1}}`)
	})
	resp, err := get(f)
	if err != nil || resp.Status != 200 {
		t.Fatalf("resp=%v err=%v", resp, err)
	}
	if f.client.Health().Snapshot().State != StateOK {
		t.Error("health not ok after success")
	}
	if strings.Contains(f.logs.String(), testToken) {
		t.Error("token in logs")
	}
}

func TestMethodPolicyBlocksBeforeNetwork(t *testing.T) {
	ok := func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{}`) }
	for _, tt := range []struct {
		name    string
		policy  MethodPolicy
		methods []string
	}{
		{"read token refuses mutations", SafeMethodsOnly, []string{"POST", "PUT", "PATCH", "DELETE"}},
		{"write token refuses reads", UnsafeMethodsOnly, []string{"GET", "HEAD"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, tt.policy, ok)
			for _, m := range tt.methods {
				_, err := f.client.Do(context.Background(), Request{Method: m, Op: m + " /x", Path: "/x", Body: []byte("a=1"), ContentType: "application/x-www-form-urlencoded"})
				if !errors.Is(err, ErrMethodNotAllowed) {
					t.Errorf("%s: err = %v, want ErrMethodNotAllowed", m, err)
				}
			}
			if n := f.hits.Load(); n != 0 {
				t.Errorf("%d requests reached the server", n)
			}
		})
	}
}

func TestRetries(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		statuses   []int
		header     map[string]string
		wantErr    error
		wantHits   int32
		wantSleeps []time.Duration // exact when non-nil
	}{
		{name: "transient then success", method: "GET", statuses: []int{503, 502, 200}, wantHits: 3},
		{name: "bounded attempts", method: "GET", statuses: []int{503, 503, 503, 503}, wantErr: ErrUnavailable, wantHits: 3},
		{name: "mutations are never retried", method: "POST", statuses: []int{503, 200}, wantErr: ErrUnavailable, wantHits: 1},
		{name: "client errors are not retried", method: "GET", statuses: []int{400, 200}, wantErr: ErrBadRequest, wantHits: 1},
		{name: "retry-after seconds honored", method: "GET", statuses: []int{429, 200}, header: map[string]string{"Retry-After": "3"}, wantHits: 2, wantSleeps: []time.Duration{3 * time.Second}},
		{name: "retry-after too long fails fast", method: "GET", statuses: []int{429, 200}, header: map[string]string{"Retry-After": "60"}, wantErr: ErrRateLimited, wantHits: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var i atomic.Int32
			f := newFixture(t, func(string) bool { return true }, func(w http.ResponseWriter, _ *http.Request) {
				n := int(i.Add(1)) - 1
				st := tt.statuses[min(n, len(tt.statuses)-1)]
				if st != 200 {
					for k, v := range tt.header {
						w.Header().Set(k, v)
					}
				}
				w.WriteHeader(st)
				_, _ = io.WriteString(w, `{"success":true,"body":{}}`)
			})
			_, err := f.client.Do(context.Background(), Request{Method: tt.method, Op: tt.method + " /x", Path: "/x"})
			if !errors.Is(err, tt.wantErr) && (tt.wantErr != nil || err != nil) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if got := f.hits.Load(); got != tt.wantHits {
				t.Errorf("hits = %d, want %d", got, tt.wantHits)
			}
			if tt.wantSleeps != nil && (len(f.sleeps) != len(tt.wantSleeps) || f.sleeps[0] != tt.wantSleeps[0]) {
				t.Errorf("sleeps = %v, want %v", f.sleeps, tt.wantSleeps)
			}
			for _, s := range f.sleeps {
				if s > maxRetryAfter {
					t.Errorf("slept %s, above the cap", s)
				}
			}
		})
	}
}

func TestRetryRespectsDeadline(t *testing.T) {
	f := newFixture(t, nil, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := f.client.Do(ctx, Request{Method: "GET", Op: "GET /x", Path: "/x"})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != ErrRateLimited || apiErr.RetryAfter != 5*time.Second {
		t.Fatalf("err = %v", err)
	}
	if f.hits.Load() != 1 {
		t.Errorf("retried past the deadline")
	}
	if !strings.Contains(err.Error(), "retry after 5s") {
		t.Errorf("error does not surface the suggested wait: %v", err)
	}
}

func TestNetworkErrorIsRetried(t *testing.T) {
	f := newFixture(t, nil, func(http.ResponseWriter, *http.Request) {})
	f.srv.Close()
	_, err := get(f)
	if !errors.Is(err, ErrUnavailable) || len(f.sleeps) != maxAttempts-1 {
		t.Fatalf("err=%v sleeps=%v", err, f.sleeps)
	}
	if f.client.Health().Snapshot().State != StateDegraded {
		t.Error("health not degraded")
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	var followed atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed.Store(true) }))
	defer target.Close()
	f := newFixture(t, nil, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/steal", http.StatusFound)
	})
	_, err := get(f)
	if !errors.Is(err, ErrInvalidResponse) || followed.Load() {
		t.Fatalf("err=%v followed=%v", err, followed.Load())
	}
}

func TestResponseTooLarge(t *testing.T) {
	f := newFixture(t, nil, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, strings.Repeat("a", 1025))
	})
	if _, err := get(f); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v", err)
	}
}

func TestErrorEnvelope(t *testing.T) {
	f := newFixture(t, nil, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"body":[],"success":false,"error":{"message":"No such group exists.\n","code":40401,"date":"x"}}`)
	})
	_, err := get(f)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || !errors.Is(err, ErrNotFound) || apiErr.Code != 40401 || apiErr.Message != "No such group exists." {
		t.Fatalf("err = %#v", err)
	}
	if f.client.Health().Snapshot().State == StateDegraded {
		t.Error("a 404 says nothing about upstream health")
	}
}

func TestDecodeEnvelope(t *testing.T) {
	f := newFixture(t, nil, func(http.ResponseWriter, *http.Request) {})
	r := Request{Op: "GET /x"}
	var out struct{ V FlexInt }
	if err := f.client.DecodeEnvelope(r, []byte(`{"success":true,"body":{"V":"7","extra":1}}`), &out); err != nil || out.V != 7 {
		t.Fatalf("out=%v err=%v", out, err)
	}
	for body, want := range map[string]error{
		`{"success":false,"body":[],"error":{"message":"nope","code":40003}}`: ErrBadRequest,
		`{"success":1,"body":null}`:         ErrInvalidResponse,
		`{"body":{}}`:                       ErrInvalidResponse,
		`not json`:                          ErrInvalidResponse,
		`{"success":true,"body":{"V":"x"}}`: ErrInvalidResponse,
	} {
		if err := f.client.DecodeEnvelope(r, []byte(body), &out); !errors.Is(err, want) {
			t.Errorf("%s: err = %v, want %v", body, err, want)
		}
	}
}

func TestFlexTypes(t *testing.T) {
	for in, want := range map[string]int64{`1`: 1, `"0"`: 0, `" 12 "`: 12, `true`: 1, `false`: 0, `null`: 0, `""`: 0, `3.0`: 3} {
		var f FlexInt
		if err := f.UnmarshalJSON([]byte(in)); err != nil || int64(f) != want {
			t.Errorf("FlexInt(%s) = %d, %v", in, f, err)
		}
	}
	for _, in := range []string{`"x"`, `1.5`, `{}`} {
		var f FlexInt
		if err := f.UnmarshalJSON([]byte(in)); err == nil {
			t.Errorf("FlexInt(%s) accepted", in)
		}
	}
	var b FlexBool
	if err := b.UnmarshalJSON([]byte(`"1"`)); err != nil || !bool(b) {
		t.Errorf("FlexBool(\"1\") = %v, %v", b, err)
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	if d := parseRetryAfter("Fri, 04 Dec 2026 12:00:07 GMT", now); d != 7*time.Second {
		t.Errorf("date form = %s", d)
	}
	for _, v := range []string{"", "-1", "soon", "Fri, 04 Dec 2026 11:00:00 GMT"} {
		if d := parseRetryAfter(v, now); d != 0 {
			t.Errorf("%q = %s, want 0", v, d)
		}
	}
}

func TestPathOf(t *testing.T) {
	if got := PathOf("profiles", "a/b c", "rules"); got != "/profiles/a%2Fb%20c/rules" {
		t.Errorf("PathOf = %q", got)
	}
}

func TestNewClientRejectsBadBaseURL(t *testing.T) {
	for _, u := range []string{"", "api.controld.com", "https://api.controld.com/v1", "https://h?x=1"} {
		if _, err := NewClient(Options{BaseURL: u}); err == nil {
			t.Errorf("%q accepted", u)
		}
	}
}

func TestFlexString(t *testing.T) {
	for in, want := range map[string]string{`"abc"`: "abc", `1234`: "1234", `-1.5`: "-1.5", `null`: "", `"é"`: "é"} {
		var f FlexString
		if err := json.Unmarshal([]byte(in), &f); err != nil || string(f) != want {
			t.Errorf("%s: %q, %v", in, f, err)
		}
	}
	for _, in := range []string{`true`, `{}`, `[]`} {
		var f FlexString
		if err := json.Unmarshal([]byte(in), &f); err == nil {
			t.Errorf("%s accepted", in)
		}
	}
}
