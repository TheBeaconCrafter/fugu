package services

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func nodeFor(t *testing.T, rawURL string) *models.Node {
	t.Helper()
	host, port, err := net.SplitHostPort(rawURL[len("http://"):])
	require.NoError(t, err)
	p, err := strconv.Atoi(port)
	require.NoError(t, err)
	return &models.Node{Name: "test", PrivateHost: host, PrivatePort: uint16(p)}
}

func TestCallNodeBounded_CachesScheme(t *testing.T) {
	var options, gets atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			options.Add(1)
			return
		}
		gets.Add(1)
		assert.Equal(t, "/daemon/overview", r.URL.Path)
		assert.Contains(t, r.Header.Get("Authorization"), "Bearer ")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	node := nodeFor(t, srv.URL)
	defer forgetNodeScheme(node)

	ns := &Node{}
	for i := 0; i < 3; i++ {
		res, err := ns.CallNodeBounded(context.Background(), node, http.MethodGet, "/daemon/overview")
		require.NoError(t, err)
		_ = res.Body.Close()
		assert.Equal(t, http.StatusOK, res.StatusCode)
	}
	assert.Equal(t, int32(3), gets.Load())
	// the https probe fails (plain http server) without reaching the handler, the http probe runs once
	assert.Equal(t, int32(1), options.Load(), "the scheme probe must be cached")
}

func TestCallNodeBounded_HonoursContext(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			return
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	node := nodeFor(t, srv.URL)
	defer forgetNodeScheme(node)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := (&Node{}).CallNodeBounded(ctx, node, http.MethodGet, "/daemon/overview")
	assert.Error(t, err)
	assert.Less(t, time.Since(start), 2*time.Second, "the call must end with its context")
}

func TestCallNodeBounded_UnreachableNodeHonoursContext(t *testing.T) {
	// a listener that accepts nothing: connections hang in the backlog or are refused
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	node := nodeFor(t, "http://"+l.Addr().String())
	_ = l.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = (&Node{}).CallNodeBounded(ctx, node, http.MethodGet, "/daemon/overview")
	assert.Error(t, err)
	assert.Less(t, time.Since(start), 2*time.Second)
}
