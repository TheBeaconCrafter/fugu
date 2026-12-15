package tests

import (
	"encoding/json"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/stretchr/testify/assert"
)

// installTimeout is how long an install (which downloads java and a server jar) may take.
const installTimeout = 3 * time.Minute

// waitFor calls cond every interval until it returns true or timeout has passed, and reports if cond returned
// true. The tests use it instead of fixed sleeps: they continue as soon as the expected state is reached, and slow
// machines still get the whole timeout.
func waitFor(timeout, interval time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(interval)
	}
}

// waitForListener waits until something accepts TCP connections on addr.
func waitForListener(addr string, timeout time.Duration) bool {
	return waitFor(timeout, 20*time.Millisecond, func() bool {
		conn, err := net.DialTimeout("tcp", addr, time.Second)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	})
}

// getServerStatus asks the API for the status of a server. It fails the test and returns false if that does not work.
func getServerStatus(t *testing.T, serverId, session string) (pufferpanel.ServerRunning, bool) {
	t.Helper()
	var msg pufferpanel.ServerRunning
	response := CallAPI("GET", "/api/servers/"+serverId+"/status", nil, session)
	if !assert.Equal(t, http.StatusOK, response.Code) {
		t.Logf("%v", response.Body)
		return msg, false
	}
	if !assert.NoError(t, json.NewDecoder(response.Body).Decode(&msg)) {
		return msg, false
	}
	return msg, true
}

// waitForServerStatus polls the status of a server until done returns true. It returns false (and fails the test
// with failMsg) if that does not happen within timeout, or if the status cannot be read.
func waitForServerStatus(t *testing.T, serverId, session string, timeout time.Duration, failMsg string, done func(pufferpanel.ServerRunning) bool) bool {
	t.Helper()
	ok := true
	reached := waitFor(timeout, 100*time.Millisecond, func() bool {
		msg, read := getServerStatus(t, serverId, session)
		if !read {
			ok = false
			return true
		}
		return done(msg)
	})
	if !ok {
		return false
	}
	if !reached {
		assert.Fail(t, failMsg)
	}
	return reached
}

// waitForInstall waits until an install that was requested without ?wait has run. The install runs in a goroutine
// that may not have marked the server as installing yet when the request returns, so it first waits (up to 5s)
// until the install was seen, and then until it finished, for at most timeout.
func waitForInstall(t *testing.T, serverId, session string, timeout time.Duration) bool {
	t.Helper()
	waitFor(5*time.Second, 20*time.Millisecond, func() bool {
		msg, read := getServerStatus(t, serverId, session)
		return !read || msg.Installing
	})
	return waitForServerStatus(t, serverId, session, timeout, "Server took too long to install, assuming test failed", func(msg pufferpanel.ServerRunning) bool {
		return !msg.Installing
	})
}

func TestWaitFor(t *testing.T) {
	t.Run("returns as soon as the condition holds", func(t *testing.T) {
		var calls atomic.Int32
		start := time.Now()
		assert.True(t, waitFor(time.Minute, time.Millisecond, func() bool {
			return calls.Add(1) == 3
		}))
		assert.Equal(t, int32(3), calls.Load())
		assert.Less(t, time.Since(start), 10*time.Second)
	})

	t.Run("gives up after the timeout", func(t *testing.T) {
		start := time.Now()
		assert.False(t, waitFor(50*time.Millisecond, 5*time.Millisecond, func() bool { return false }))
		assert.GreaterOrEqual(t, time.Since(start), 50*time.Millisecond)
	})

	t.Run("checks the condition at least once", func(t *testing.T) {
		assert.True(t, waitFor(0, time.Hour, func() bool { return true }))
	})
}

func TestWaitForListener(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if !assert.NoError(t, err) {
		return
	}
	addr := l.Addr().String()
	assert.True(t, waitForListener(addr, time.Second))
	_ = l.Close()
	assert.False(t, waitForListener(addr, 50*time.Millisecond))
}
