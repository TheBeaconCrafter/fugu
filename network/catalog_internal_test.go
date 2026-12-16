package network

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCatalogHTTPRevalidatesAndBacksOff(t *testing.T) {
	var hits, notModified atomic.Int32
	limited := atomic.Bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if limited.Load() {
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if r.Header.Get("If-None-Match") == `"v1"` {
			notModified.Add(1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write([]byte(`{"a":1}`))
	}))
	defer srv.Close()
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	h := newCatalogHTTP()
	h.now = func() time.Time { return now }
	ctx := context.Background()
	var out map[string]int

	require.NoError(t, h.get(ctx, srv.URL+"/x", &out))
	require.NoError(t, h.get(ctx, srv.URL+"/x", &out))
	assert.Equal(t, int32(1), hits.Load(), "fresh answers come from the cache")

	now = now.Add(11 * time.Minute)
	require.NoError(t, h.get(ctx, srv.URL+"/x", &out))
	assert.Equal(t, 1, out["a"])
	assert.Equal(t, int32(1), notModified.Load(), "expired answers are revalidated with their ETag")

	now = now.Add(11 * time.Minute)
	limited.Store(true)
	require.NoError(t, h.get(ctx, srv.URL+"/x", &out), "a rate limit serves the stale answer")
	assert.Equal(t, 1, out["a"])
	err := h.get(ctx, srv.URL+"/y", &out)
	require.ErrorIs(t, err, ErrCatalogRateLimited)
	assert.Equal(t, int32(3), hits.Load(), "no request while the host is limited")

	now = now.Add(3 * time.Minute)
	limited.Store(false)
	require.NoError(t, h.get(ctx, srv.URL+"/y", &out), "asked again after Retry-After")

	// a plain 403 is not a rate limit
	forbidden := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	defer forbidden.Close()
	err = h.get(ctx, forbidden.URL+"/z", &out)
	require.ErrorIs(t, err, ErrCatalogUpstream)
}
