package network

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestForEachParallel(t *testing.T) {
	for _, tc := range []struct{ n, limit int }{{0, 4}, {1, 4}, {10, 1}, {10, 0}, {50, 8}, {3, 8}} {
		var running, peak atomic.Int32
		seen := make([]int32, tc.n)
		forEachParallel(tc.n, tc.limit, func(i int) {
			r := running.Add(1)
			for {
				p := peak.Load()
				if r <= p || peak.CompareAndSwap(p, r) {
					break
				}
			}
			time.Sleep(time.Millisecond)
			atomic.AddInt32(&seen[i], 1)
			running.Add(-1)
		})
		for i, n := range seen {
			assert.EqualValues(t, 1, n, "n=%d limit=%d: index %d", tc.n, tc.limit, i)
		}
		assert.LessOrEqual(t, peak.Load(), int32(max(tc.limit, 1)), "n=%d limit=%d", tc.n, tc.limit)
	}
}

// Concurrent requests for one URL share one upstream request.
func TestCatalogHTTPSharesConcurrentRequests(t *testing.T) {
	var hits atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		<-release
		_, _ = w.Write([]byte(`{"a":1}`))
	}))
	defer srv.Close()
	h := newCatalogHTTP()
	var wg sync.WaitGroup
	results := make([]map[string]int, 10)
	errs := make([]error, 10)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = h.get(context.Background(), srv.URL+"/x", &results[i])
		}(i)
	}
	// every caller is waiting on the one request before it is answered
	require.Eventually(t, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(h.flights) == 1
	}, time.Second, time.Millisecond)
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	assert.EqualValues(t, 1, hits.Load())
	for i := range results {
		require.NoError(t, errs[i])
		assert.Equal(t, map[string]int{"a": 1}, results[i])
	}
	h.mu.Lock()
	assert.Empty(t, h.flights)
	h.mu.Unlock()
}

// A shared request canceled by its first caller does not fail the others: they ask again.
func TestCatalogHTTPSharedRequestCanceled(t *testing.T) {
	var hits atomic.Int32
	first := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			close(first)
			<-r.Context().Done()
			return
		}
		_, _ = w.Write([]byte(`{"a":2}`))
	}))
	defer srv.Close()
	h := newCatalogHTTP()
	ctx, cancel := context.WithCancel(context.Background())
	leaderErr := make(chan error, 1)
	go func() {
		var out map[string]int
		leaderErr <- h.get(ctx, srv.URL+"/x", &out)
	}()
	<-first
	followerErr := make(chan error, 1)
	var out map[string]int
	go func() { followerErr <- h.get(context.Background(), srv.URL+"/x", &out) }()
	// the follower waits on the leader's request
	time.Sleep(20 * time.Millisecond)
	cancel()
	require.Error(t, <-leaderErr)
	require.NoError(t, <-followerErr)
	assert.Equal(t, map[string]int{"a": 2}, out)
	assert.EqualValues(t, 2, hits.Load())
}
