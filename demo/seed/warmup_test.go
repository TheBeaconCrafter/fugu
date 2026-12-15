package seed

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakePanel mimics the panel endpoints the warm-up uses and records calls.
type fakePanel struct {
	mu            sync.Mutex
	calls         []string
	running       map[string]bool
	configFails   int // answer /api/config with 503 this many times
	statusPending int // report autostarted servers as stopped this many times
	failStart     string
}

func newFakePanel() *fakePanel {
	return &fakePanel{running: map[string]bool{"demo-lobby": true, "demo-survival": true}}
}

func (f *fakePanel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if r.URL.Path == "/api/config" {
		if f.configFails > 0 {
			f.configFails--
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, `{}`)
		return
	}
	if r.URL.Path == "/oauth2/token" {
		_ = r.ParseForm()
		if r.PostForm.Get("grant_type") != "client_credentials" || r.PostForm.Get("client_id") != DemoClientID || r.PostForm.Get("client_secret") != DemoClientSecret {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"access_token":"tok123","token_type":"Bearer"}`)
		return
	}
	if r.Header.Get("Authorization") != "Bearer tok123" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	rest, ok := strings.CutPrefix(r.URL.Path, "/api/servers/")
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	id, action, _ := strings.Cut(rest, "/")

	switch {
	case r.Method == http.MethodGet && action == "status":
		running := f.running[id]
		if f.statusPending > 0 {
			f.statusPending--
			running = false
		}
		if running {
			_, _ = io.WriteString(w, `{"running":true,"installing":false}`)
		} else {
			_, _ = io.WriteString(w, `{"running":false,"installing":false}`)
		}
		return
	case r.Method == http.MethodPost && action == "start":
		if id == f.failStart {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		f.running[id] = true
		f.calls = append(f.calls, id+" start wait="+r.URL.Query().Get("wait"))
	case r.Method == http.MethodPost && action == "stop":
		f.running[id] = false
		f.calls = append(f.calls, id+" stop wait="+r.URL.Query().Get("wait"))
	case r.Method == http.MethodPost && action == "console":
		body, _ := io.ReadAll(r.Body)
		if !f.running[id] {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.calls = append(f.calls, id+" console "+string(body))
	default:
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func testWarmupOptions(url string) WarmupOptions {
	return WarmupOptions{
		BaseURL:      url + "/",
		ClientID:     DemoClientID,
		ClientSecret: DemoClientSecret,
		ReadyTimeout: 2 * time.Second,
		Pause:        time.Millisecond,
	}
}

func TestWarmupDefaultPlan(t *testing.T) {
	panel := newFakePanel()
	panel.configFails = 3
	panel.statusPending = 2
	srv := httptest.NewServer(panel)
	defer srv.Close()

	var logs []string
	opts := testWarmupOptions(srv.URL)
	opts.Logf = func(format string, args ...interface{}) { logs = append(logs, format) }

	require.NoError(t, Warmup(context.Background(), opts))

	assert.Equal(t, []string{
		"demo-lobby console say Welcome back to the reef!",
		"demo-lobby console op Takifugu",
		"demo-survival console say Nightly backup finished",
		"demo-survival console tps",
		"demo-survival console save",
		"demo-creative start wait=true",
		"demo-creative console help",
		"demo-creative console say Building contest this weekend!",
		"demo-creative console save",
		"demo-creative stop wait=true",
		"demo-crashy start wait=true",
	}, panel.calls)
	assert.False(t, panel.running["demo-creative"], "creative is stopped again")
	assert.True(t, panel.running["demo-crashy"], "crashy is left to crash on its own")
	assert.NotEmpty(t, logs)
}

func TestWarmupPlanUsesDemoServers(t *testing.T) {
	known := map[string]DemoServer{}
	for _, ds := range Servers() {
		known[ds.ID] = ds
	}
	for _, a := range WarmupPlan() {
		ds, ok := known[a.Server]
		require.True(t, ok, a.Server)
		if !a.Start && len(a.Commands) > 0 {
			assert.True(t, ds.AutoStart, "%s gets commands without being started, so it must autostart", a.Server)
		}
		if a.Start {
			assert.False(t, ds.AutoStart, a.Server)
		}
	}
}

func TestWarmupContinuesAfterFailedAction(t *testing.T) {
	panel := newFakePanel()
	panel.failStart = "demo-creative"
	srv := httptest.NewServer(panel)
	defer srv.Close()

	err := Warmup(context.Background(), testWarmupOptions(srv.URL))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "demo-creative: start: status 500")
	assert.Contains(t, panel.calls, "demo-crashy start wait=true", "later actions still run")
	for _, c := range panel.calls {
		assert.False(t, strings.HasPrefix(c, "demo-creative"), c)
	}
}

func TestWarmupBadCredentials(t *testing.T) {
	panel := newFakePanel()
	srv := httptest.NewServer(panel)
	defer srv.Close()

	opts := testWarmupOptions(srv.URL)
	opts.ClientSecret = "wrong"
	err := Warmup(context.Background(), opts)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "token")
	assert.Empty(t, panel.calls)
}

func TestWarmupPanelNeverReady(t *testing.T) {
	panel := newFakePanel()
	panel.configFails = 1 << 30
	srv := httptest.NewServer(panel)
	defer srv.Close()

	opts := testWarmupOptions(srv.URL)
	opts.ReadyTimeout = 50 * time.Millisecond
	err := Warmup(context.Background(), opts)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not ready")
}

func TestWarmupServerNeverRunning(t *testing.T) {
	panel := newFakePanel()
	panel.running["demo-lobby"] = false
	srv := httptest.NewServer(panel)
	defer srv.Close()

	opts := testWarmupOptions(srv.URL)
	opts.ReadyTimeout = 50 * time.Millisecond
	err := Warmup(context.Background(), opts)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "demo-lobby: not running")
	assert.Contains(t, panel.calls, "demo-survival console tps")
}

func TestWarmupNeedsBaseURL(t *testing.T) {
	assert.Error(t, Warmup(context.Background(), WarmupOptions{}))
}
