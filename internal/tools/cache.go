package tools

import (
	"context"
	"sync"
	"time"
)

// cached memoizes one upstream list for ttl. The lock is held while
// fetching, so concurrent callers share one upstream request. Errors are not
// cached.
type cached[T any] struct {
	ttl   time.Duration
	fetch func(context.Context) (T, error)
	now   func() time.Time

	mu      sync.Mutex
	value   T
	fetched time.Time
	ok      bool
}

func newCached[T any](ttl time.Duration, fetch func(context.Context) (T, error)) *cached[T] {
	return &cached[T]{ttl: ttl, fetch: fetch, now: time.Now}
}

func (c *cached[T]) get(ctx context.Context) (T, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ok && c.now().Sub(c.fetched) < c.ttl {
		return c.value, nil
	}
	v, err := c.fetch(ctx)
	if err != nil {
		var zero T
		return zero, err
	}
	c.value, c.fetched, c.ok = v, c.now(), true
	return v, nil
}
