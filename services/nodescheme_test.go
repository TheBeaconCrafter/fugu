package services

import (
	"bufio"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Fugu: proxied calls to a remote node (CallNode, CallNodeStream, OpenSocket) reuse the cached scheme probe.

func TestCallNode_ProbesSchemeOnce(t *testing.T) {
	var options, gets atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			options.Add(1)
			return
		}
		gets.Add(1)
		assert.Equal(t, "/daemon/server/abc/status", r.URL.Path)
		_, _ = w.Write([]byte(`{"running":true}`))
	}))
	defer srv.Close()
	node := nodeFor(t, srv.URL)
	defer forgetNodeScheme(node)

	ns := &Node{}
	for i := 0; i < 5; i++ {
		res, err := ns.CallNode(node, http.MethodGet, "/daemon/server/abc/status", nil, http.Header{})
		require.NoError(t, err)
		_ = res.Body.Close()
		assert.Equal(t, http.StatusOK, res.StatusCode)
	}
	assert.Equal(t, int32(5), gets.Load())
	assert.Equal(t, int32(1), options.Load(), "the scheme must be probed once, not before every call")

	ssl, err := doesDaemonUseSSL(node)
	require.NoError(t, err)
	assert.False(t, ssl)
}

func TestCallNode_ForgetsSchemeWhenNodeGoesAway(t *testing.T) {
	var options atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			options.Add(1)
		}
	})
	srv := httptest.NewServer(handler)
	node := nodeFor(t, srv.URL)
	defer forgetNodeScheme(node)
	addr := srv.Listener.Addr().String()

	ns := &Node{}
	res, err := ns.CallNode(node, http.MethodGet, "/daemon", nil, http.Header{})
	require.NoError(t, err)
	_ = res.Body.Close()
	srv.Close()

	// the node is down: the call fails and the cached scheme is dropped
	_, err = ns.CallNode(node, http.MethodGet, "/daemon", nil, http.Header{})
	require.Error(t, err)

	// it comes back on the same address: the next call probes again
	l, err := net.Listen("tcp", addr)
	require.NoError(t, err)
	srv2 := httptest.NewUnstartedServer(handler)
	_ = srv2.Listener.Close()
	srv2.Listener = l
	srv2.Start()
	defer srv2.Close()
	res, err = ns.CallNode(node, http.MethodGet, "/daemon", nil, http.Header{})
	require.NoError(t, err)
	_ = res.Body.Close()
	assert.Equal(t, int32(2), options.Load())
}

func TestForgetStaleScheme_PlainHttpToTlsServer(t *testing.T) {
	// a Go TLS server answers a plain http request with "HTTP/1.0 400 Bad Request"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	require.NoError(t, err)
	defer conn.Close()
	_, err = conn.Write([]byte("GET /daemon HTTP/1.1\r\nHost: x\r\n\r\n"))
	require.NoError(t, err)
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err)
	_ = res.Body.Close()

	node := nodeFor(t, "http://"+srv.Listener.Addr().String())
	nodeSchemes.Lock()
	nodeSchemes.m[nodeAddress(node)] = nodeSchemeEntry{scheme: "http", at: time.Now()}
	nodeSchemes.Unlock()

	forgetStaleScheme(node, res, nil)
	nodeSchemes.Lock()
	_, cached := nodeSchemes.m[nodeAddress(node)]
	nodeSchemes.Unlock()
	assert.False(t, cached, "a daemon that switched to https must be probed again")

	// an ordinary 400 from the daemon keeps the cache
	nodeSchemes.Lock()
	nodeSchemes.m[nodeAddress(node)] = nodeSchemeEntry{scheme: "http", at: time.Now()}
	nodeSchemes.Unlock()
	forgetStaleScheme(node, &http.Response{StatusCode: http.StatusBadRequest, ProtoMajor: 1, ProtoMinor: 1}, nil)
	nodeSchemes.Lock()
	_, cached = nodeSchemes.m[nodeAddress(node)]
	nodeSchemes.Unlock()
	forgetNodeScheme(node)
	assert.True(t, cached)
}

// latencyListener delays the first read of every request burst, so each network round trip to the node costs about
// delay (a remote node on a LAN or across the internet instead of loopback).
type latencyListener struct {
	net.Listener
	delay time.Duration
}

func (l latencyListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	time.Sleep(l.delay) // TCP handshake
	return &latencyConn{Conn: c, delay: l.delay}, nil
}

type latencyConn struct {
	net.Conn
	delay time.Duration
}

func (c *latencyConn) Read(b []byte) (int, error) {
	time.Sleep(c.delay)
	return c.Conn.Read(b)
}

// BenchmarkCallNodeRemote measures one proxied GET to a remote http daemon with 2 ms of latency per round trip.
// probe_every_call is the behaviour before the scheme cache (https probe, http probe, request).
func BenchmarkCallNodeRemote(b *testing.B) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"running":true}`))
	}))
	srv.Listener = latencyListener{Listener: srv.Listener, delay: 2 * time.Millisecond}
	srv.Start()
	defer srv.Close()
	host, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	node := nodeFor(&testing.T{}, "http://"+host+":"+port)
	ns := &Node{}

	call := func(b *testing.B) {
		res, err := ns.CallNode(node, http.MethodGet, "/daemon/server/abc/status", nil, http.Header{})
		if err != nil {
			b.Fatal(err)
		}
		_ = res.Body.Close()
	}
	b.Run("probe_every_call", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			forgetNodeScheme(node)
			call(b)
		}
	})
	b.Run("cached_scheme", func(b *testing.B) {
		forgetNodeScheme(node)
		for i := 0; i < b.N; i++ {
			call(b)
		}
	})
	forgetNodeScheme(node)
}
