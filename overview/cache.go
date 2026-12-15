package overview

import (
	"context"
	"sync"
	"time"
)

// Cache holds one value for TTL and makes concurrent callers share a single fetch: while a fetch runs, other
// callers wait for its result instead of starting their own. Errors are not cached.
//
// The fetch runs detached from the caller's cancellation (a caller that gives up does not abort the shared
// work), so fetch must bound itself with its own timeout.
type Cache[T any] struct {
	TTL time.Duration
	// Now replaces time.Now in tests.
	Now func() time.Time

	mu     sync.Mutex
	value  T
	has    bool
	at     time.Time
	flight *flight[T]
}

type flight[T any] struct {
	done chan struct{}
	val  T
	err  error
}

func (c *Cache[T]) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Get returns the cached value while it is fresh, otherwise the result of fetch (shared with concurrent callers).
func (c *Cache[T]) Get(ctx context.Context, fetch func(context.Context) (T, error)) (T, error) {
	c.mu.Lock()
	if c.has && c.now().Sub(c.at) < c.TTL {
		v := c.value
		c.mu.Unlock()
		return v, nil
	}
	f := c.flight
	if f == nil {
		f = &flight[T]{done: make(chan struct{})}
		c.flight = f
		go c.run(context.WithoutCancel(ctx), f, fetch)
	}
	c.mu.Unlock()

	select {
	case <-f.done:
		return f.val, f.err
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	}
}

func (c *Cache[T]) run(ctx context.Context, f *flight[T], fetch func(context.Context) (T, error)) {
	f.val, f.err = fetch(ctx)
	c.mu.Lock()
	if f.err == nil {
		c.value, c.has, c.at = f.val, true, c.now()
	}
	c.flight = nil
	c.mu.Unlock()
	close(f.done)
}
