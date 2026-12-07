package analytics

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"sync"
	"time"

	"github.com/kernaxis/ctrld-ai/internal/controld/management"
)

// HostSuffix completes a stats_endpoint into the Analytics host.
const HostSuffix = ".analytics.controld.com"

// retryInterval spaces discovery attempts after a failure, so that a broken
// Management API is not hammered by every Analytics call.
const retryInterval = 30 * time.Second

// ErrDiscovery reports that the Analytics host is not known yet.
var ErrDiscovery = errors.New("analytics: host discovery failed")

// stats_endpoint is concatenated into a hostname: accept one DNS label only.
var regionPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// AccountSource is the part of the Management reader discovery needs.
type AccountSource interface {
	User(ctx context.Context) (*management.User, error)
	AnalyticsEndpoints(ctx context.Context) ([]management.AnalyticsEndpoint, error)
}

// resolver finds the Analytics host from the account's stats_endpoint, or
// uses an explicit override.
type resolver struct {
	source   AccountSource
	override string
	logger   *slog.Logger
	now      func() time.Time

	mu          sync.Mutex
	host        string
	lastErr     error
	lastAttempt time.Time
}

func (r *resolver) Host(ctx context.Context) (string, error) {
	if r.override != "" {
		return r.override, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.host != "" {
		return r.host, nil
	}
	if r.lastErr != nil && r.now().Sub(r.lastAttempt) < retryInterval {
		return "", fmt.Errorf("%w: %w", ErrDiscovery, r.lastErr)
	}
	r.lastAttempt = r.now()
	host, err := r.discover(ctx)
	if err != nil {
		r.lastErr = err
		return "", fmt.Errorf("%w: %w", ErrDiscovery, err)
	}
	r.host, r.lastErr = host, nil
	return host, nil
}

func (r *resolver) discover(ctx context.Context) (string, error) {
	u, err := r.source.User(ctx)
	if err != nil {
		return "", err
	}
	// Organization accounts carry their own endpoint (documented, untested:
	// no Organization account was available, open question Q10).
	region := u.StatsEndpoint
	if u.Org != nil && u.Org.StatsEndpoint != "" {
		region = u.Org.StatsEndpoint
	}
	if !regionPattern.MatchString(region) {
		return "", fmt.Errorf("stats_endpoint %q is not a valid region label", region)
	}
	r.crossCheck(ctx, region)
	host := region + HostSuffix
	r.logger.InfoContext(ctx, "analytics host discovered", "host", host)
	return host, nil
}

// crossCheck compares the region with the account's Analytics storage
// regions. A mismatch is suspicious but not fatal: the documented discovery
// rule is stats_endpoint alone.
func (r *resolver) crossCheck(ctx context.Context, region string) {
	endpoints, err := r.source.AnalyticsEndpoints(ctx)
	if err != nil {
		r.logger.DebugContext(ctx, "analytics region cross-check skipped", "error", err)
		return
	}
	for _, e := range endpoints {
		if e.PK == region {
			return
		}
	}
	r.logger.WarnContext(ctx, "stats_endpoint is not among the account's analytics regions", "region", region)
}
