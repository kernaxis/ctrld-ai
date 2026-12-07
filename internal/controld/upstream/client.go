package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/time/rate"

	"github.com/kernaxis/ctrld-ai/internal/config"
	"github.com/kernaxis/ctrld-ai/internal/httpserver"
)

const (
	maxAttempts      = 3
	backoffBase      = 200 * time.Millisecond
	backoffMax       = 2 * time.Second
	maxRetryAfter    = 10 * time.Second
	dialTimeout      = 5 * time.Second
	tlsTimeout       = 5 * time.Second
	idleConnTimeout  = 90 * time.Second
	maxIdleConnsHost = 4
)

// Options configures a Client.
type Options struct {
	Source       string        // label used in errors and logs
	BaseURL      string        // scheme and host, e.g. https://api.controld.com
	Token        TokenBinding  // credential and method policy
	Timeout      time.Duration // per attempt
	MaxBodyBytes int64
	Rate         rate.Limit // requests per second
	Burst        int
	UserAgent    string
	Logger       *slog.Logger
	// Base overrides the network transport; tests only.
	Base http.RoundTripper
}

// TokenBinding pairs a token with the methods it may be used for. A zero
// Secret sends no Authorization header. Policy defaults to SafeMethodsOnly.
type TokenBinding struct {
	Policy MethodPolicy
	Token  config.Secret
}

// Client performs calls against one upstream.
type Client struct {
	source    string
	base      *url.URL
	http      *http.Client
	limiter   *rate.Limiter
	timeout   time.Duration
	maxBytes  int64
	userAgent string
	logger    *slog.Logger
	health    *Health
	now       func() time.Time
	sleep     func(context.Context, time.Duration) error
}

// NewClient builds a client. Redirects are never followed: a redirect could
// replay a request body or credential to another host.
func NewClient(o Options) (*Client, error) {
	base, err := url.Parse(o.BaseURL)
	if err != nil || base.Scheme == "" || base.Host == "" || base.Path != "" || base.RawQuery != "" {
		return nil, errors.New("upstream: base URL must be scheme://host")
	}
	rt := o.Base
	if rt == nil {
		rt = &http.Transport{
			Proxy:               http.ProxyFromEnvironment,
			DialContext:         (&net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout: tlsTimeout,
			IdleConnTimeout:     idleConnTimeout,
			MaxIdleConnsPerHost: maxIdleConnsHost,
			ForceAttemptHTTP2:   true,
		}
	}
	policy := o.Token.Policy
	if policy == nil {
		policy = SafeMethodsOnly
	}
	var transport http.RoundTripper = &TokenTransport{token: o.Token.Token, policy: policy, base: rt}
	logger := o.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &Client{
		source: o.Source,
		base:   base,
		http: &http.Client{
			Transport:     transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		limiter:   rate.NewLimiter(o.Rate, o.Burst),
		timeout:   o.Timeout,
		maxBytes:  o.MaxBodyBytes,
		userAgent: o.UserAgent,
		logger:    logger,
		health:    newHealth(),
		now:       time.Now,
		sleep:     sleepContext,
	}, nil
}

// Health returns the client's health tracker.
func (c *Client) Health() *Health { return c.health }

// Request describes one call. Op is the method and path template used in
// logs and errors; Path is the escaped concrete path.
type Request struct {
	Method string
	Op     string
	Path   string
	Query  url.Values
	Header http.Header
	Body   []byte // replayable; sent with ContentType
	// ContentType of Body, e.g. application/x-www-form-urlencoded.
	ContentType string
}

// Response is a successful (2xx) upstream response, fully read.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

// Do sends r. Only GET and HEAD are retried, on network errors and on 429,
// 502, 503 and 504, at most maxAttempts times overall.
func (c *Client) Do(ctx context.Context, r Request) (*Response, error) {
	start := c.now()
	retryable := r.Method == http.MethodGet || r.Method == http.MethodHead
	var (
		resp    *Response
		apiErr  *APIError
		attempt int
	)
	for attempt = 1; ; attempt++ {
		resp, apiErr = c.attempt(ctx, r)
		if apiErr == nil || !retryable || attempt >= maxAttempts || !shouldRetry(apiErr) {
			break
		}
		wait := backoff(attempt)
		if apiErr.RetryAfter > 0 {
			wait = apiErr.RetryAfter
		}
		if wait > maxRetryAfter || !fitsDeadline(ctx, c.now(), wait) {
			break
		}
		c.logger.LogAttrs(ctx, slog.LevelInfo, "upstream retry",
			c.attrs(ctx, r, apiErr.HTTPStatus, attempt, start, 0,
				slog.String("error_kind", apiErr.Kind.Error()),
				slog.Float64("wait_ms", float64(wait.Microseconds())/1000))...)
		if err := c.sleep(ctx, wait); err != nil {
			apiErr = c.newError(r, 0, ErrUnavailable, err)
			break
		}
	}

	if apiErr != nil {
		if degradesHealth(apiErr.Kind) && ctx.Err() == nil {
			c.health.record(apiErr.Kind, c.now())
		}
		c.logger.LogAttrs(ctx, slog.LevelWarn, "upstream call failed",
			c.attrs(ctx, r, apiErr.HTTPStatus, attempt, start, 0, slog.String("error", apiErr.Error()))...)
		return nil, apiErr
	}
	c.health.record(nil, c.now())
	c.logger.LogAttrs(ctx, slog.LevelDebug, "upstream call",
		c.attrs(ctx, r, resp.Status, attempt, start, len(resp.Body))...)
	return resp, nil
}

func (c *Client) attrs(ctx context.Context, r Request, status, attempt int, start time.Time, size int, extra ...slog.Attr) []slog.Attr {
	return append([]slog.Attr{
		slog.String("source", c.source),
		slog.String("op", r.Op),
		slog.Int("status", status),
		slog.Int("attempts", attempt),
		slog.Float64("duration_ms", float64(c.now().Sub(start).Microseconds())/1000),
		slog.Int("bytes", size),
		slog.String("request_id", httpserver.RequestIDFromContext(ctx)),
	}, extra...)
}

func (c *Client) attempt(ctx context.Context, r Request) (*Response, *APIError) {
	if err := c.limiter.Wait(ctx); err != nil {
		return nil, c.newError(r, 0, ErrUnavailable, err)
	}
	actx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	u := *c.base
	u.Path = r.Path
	u.RawPath = ""
	if parsed, err := url.Parse(r.Path); err == nil {
		u.Path, u.RawPath = parsed.Path, parsed.RawPath
	}
	u.RawQuery = r.Query.Encode()
	var body io.Reader
	if r.Body != nil {
		body = bytes.NewReader(r.Body)
	}
	req, err := http.NewRequestWithContext(actx, r.Method, u.String(), body)
	if err != nil {
		return nil, c.newError(r, 0, ErrBadRequest, err)
	}
	for k, vs := range r.Header {
		req.Header[k] = vs
	}
	if r.ContentType != "" {
		req.Header.Set("Content-Type", r.ContentType)
	}
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "application/json")
	}
	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
	}

	res, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, ErrMethodNotAllowed) {
			return nil, c.newError(r, 0, ErrMethodNotAllowed, nil)
		}
		return nil, c.newError(r, 0, ErrUnavailable, err)
	}
	defer func() { _ = res.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(res.Body, c.maxBytes+1))
	if err != nil {
		return nil, c.newError(r, res.StatusCode, ErrUnavailable, err)
	}
	if int64(len(data)) > c.maxBytes {
		return nil, c.newError(r, res.StatusCode, ErrTooLarge, nil)
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return &Response{Status: res.StatusCode, Header: res.Header, Body: data}, nil
	}

	e := c.newError(r, res.StatusCode, kindForStatus(res.StatusCode), nil)
	var env envelope
	if json.Unmarshal(data, &env) == nil && env.Error != nil {
		e.Code = int(env.Error.Code)
		e.Message = sanitizeMessage(env.Error.Message)
	}
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		e.Message = "unexpected redirect"
	}
	e.RetryAfter = parseRetryAfter(res.Header.Get("Retry-After"), c.now())
	return nil, e
}

func (c *Client) newError(r Request, status int, kind, err error) *APIError {
	return &APIError{Source: c.source, Op: r.Op, HTTPStatus: status, Kind: kind, Err: err}
}

func shouldRetry(e *APIError) bool {
	switch e.HTTPStatus {
	case 0:
		// Network failure. A per-attempt timeout is not retried: a slow
		// upstream does not get faster, and the caller's budget is finite.
		return e.Kind == ErrUnavailable && !errors.Is(e.Err, context.DeadlineExceeded) && !errors.Is(e.Err, context.Canceled)
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

func backoff(attempt int) time.Duration {
	d := backoffBase << (attempt - 1)
	if d > backoffMax {
		d = backoffMax
	}
	// Full jitter in [d/2, d).
	return d/2 + rand.N(d/2) //nolint:gosec // G404: retry jitter needs no cryptographic randomness
}

func fitsDeadline(ctx context.Context, now time.Time, wait time.Duration) bool {
	deadline, ok := ctx.Deadline()
	return !ok || now.Add(wait).Before(deadline)
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// parseRetryAfter accepts delay-seconds and HTTP-date forms.
func parseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if s, err := strconv.Atoi(v); err == nil && s >= 0 {
		return time.Duration(s) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil && t.After(now) {
		return t.Sub(now)
	}
	return 0
}
