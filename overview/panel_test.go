package overview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func ptrF(v float64) *float64 { return &v }
func ptrI(v int) *int         { return &v }

type panelFixture struct {
	db    *gorm.DB
	nodes []*models.Node
	mu    sync.Mutex
	calls map[string]int // "node path" -> count
	// handlers per node name
	handlers map[string]http.HandlerFunc
}

func newPanelFixture(t *testing.T) *panelFixture {
	t.Helper()
	dsn := "file:" + filepath.Join(t.TempDir(), "status.db") + "?_busy_timeout=5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger:                                   logger.Default.LogMode(logger.Silent),
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	require.NoError(t, err)
	sqlDb, err := db.DB()
	require.NoError(t, err)
	sqlDb.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDb.Close() })
	require.NoError(t, db.AutoMigrate(&models.Node{}, &models.Server{}, &models.User{}, &models.BackupJob{}, &models.AutomationRun{}))

	f := &panelFixture{db: db, calls: map[string]int{}, handlers: map[string]http.HandlerFunc{}}
	for _, name := range []string{"fugu", "upstream", "slow", "html"} {
		n := &models.Node{Name: name, PublicHost: name + ".example.com", PrivateHost: name + ".example.com", PublicPort: 8080, PrivatePort: 8080, SFTPPort: 5657, Secret: "s"}
		require.NoError(t, db.Create(n).Error)
		f.nodes = append(f.nodes, n)
	}
	addServer := func(id, name string, node *models.Node) {
		s := &models.Server{Identifier: id, Name: name, Type: "minecraft-java", NodeID: node.ID, Node: *node}
		require.NoError(t, db.Create(s).Error)
	}
	addServer("aaaa0001", "alpha", f.nodes[0])
	addServer("aaaa0002", "bravo", f.nodes[0])
	addServer("aaaa0003", "charlie", f.nodes[0])
	addServer("bbbb0001", "delta", f.nodes[1])
	addServer("cccc0001", "echo", f.nodes[2])
	addServer("dddd0001", "foxtrot", f.nodes[3])

	require.NoError(t, db.Create(&models.User{Username: "alice", Email: "a@example.com", HashedPassword: "x"}).Error)
	require.NoError(t, db.Create(&models.User{Username: "bobby", Email: "b@example.com", HashedPassword: "x"}).Error)
	require.NoError(t, db.Create(&models.BackupJob{Kind: "server", Trigger: "manual", Status: models.BackupJobStatusRunning, StartedAt: time.Now()}).Error)
	require.NoError(t, db.Create(&models.BackupJob{Kind: "server", Trigger: "manual", Status: models.BackupJobStatusSuccess, StartedAt: time.Now()}).Error)
	require.NoError(t, db.Create(&models.AutomationRun{ID: "r1", AutomationID: 1, Status: models.AutomationStatusRunning}).Error)
	require.NoError(t, db.Create(&models.AutomationRun{ID: "r2", AutomationID: 1, Status: models.AutomationStatusQueued}).Error)
	require.NoError(t, db.Create(&models.AutomationRun{ID: "r3", AutomationID: 1, Status: models.AutomationStatusSucceeded}).Error)

	started := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	f.handlers["fugu"] = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/daemon/overview" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(NodeReport{
			Version: "3.1.0", OS: "linux", Arch: "amd64", StartedAt: started,
			Host: &HostStats{CPUPercent: 12.5, CPUCores: 8, MemoryTotal: 16 << 30, MemoryUsed: 4 << 30},
			Servers: []ServerReport{
				{ID: "aaaa0001", State: StateRunning, CPU: ptrF(50), Memory: ptrF(1 << 30), Players: ptrI(3), MaxPlayers: ptrI(20), StartedAt: &started},
				{ID: "aaaa0002", State: StateCrashed},
				{ID: "aaaa0003", State: StateInstalling},
				{ID: "not-in-db", State: StateRunning},
			},
		})
	}
	f.handlers["upstream"] = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/daemon/features" {
			_, _ = w.Write([]byte(`{"features":["docker"],"environments":["host"],"os":"linux","arch":"arm64","version":"3.0.0-rc.9"}`))
			return
		}
		http.NotFound(w, r)
	}
	f.handlers["html"] = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/daemon/features" {
			_, _ = w.Write([]byte(`{"os":"linux","arch":"amd64","version":"3.0.0"}`))
			return
		}
		// an upstream panel+daemon serves its SPA for unknown paths
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!doctype html><html></html>"))
	}
	return f
}

func (f *panelFixture) aggregator(timeout time.Duration) *Aggregator {
	return &Aggregator{
		DB:          f.db,
		Nodes:       func() ([]*models.Node, error) { return f.nodes, nil },
		NodeTimeout: timeout,
		Call: func(ctx context.Context, node *models.Node, method, path string) (*http.Response, error) {
			f.mu.Lock()
			f.calls[node.Name+" "+path]++
			h := f.handlers[node.Name]
			f.mu.Unlock()
			if h == nil {
				// "slow": never answers before the deadline
				<-ctx.Done()
				return nil, fmt.Errorf("call %s: %w", path, ctx.Err())
			}
			req := httptest.NewRequest(method, path, nil).WithContext(ctx)
			rec := httptest.NewRecorder()
			h(rec, req)
			return rec.Result(), nil
		},
		PanelVersion: "test",
	}
}

func TestAggregator_Collect(t *testing.T) {
	f := newPanelFixture(t)
	agg := f.aggregator(300 * time.Millisecond)

	start := time.Now()
	status, err := agg.Collect(context.Background())
	elapsed := time.Since(start)
	require.NoError(t, err)

	// the slow node is bounded by the node timeout, the others are asked in parallel
	assert.Less(t, elapsed, 2*time.Second, "one slow node must not block the page")

	// one overview request per node, never one per server
	for _, n := range f.nodes {
		assert.Equal(t, 1, f.calls[n.Name+" /daemon/overview"], "overview calls to %s", n.Name)
	}
	assert.Equal(t, 0, f.calls["fugu /daemon/features"], "a node with the overview endpoint needs no features call")
	assert.Equal(t, 1, f.calls["upstream /daemon/features"])
	assert.Equal(t, 1, f.calls["html /daemon/features"])

	nodes := map[string]NodeStatus{}
	for _, n := range status.Nodes {
		nodes[n.Name] = n
	}
	require.Len(t, nodes, 4)

	fugu := nodes["fugu"]
	assert.Equal(t, NodeOnline, fugu.State)
	assert.Equal(t, "3.1.0", fugu.Version)
	assert.Equal(t, 3, fugu.Servers)
	assert.Equal(t, 1, fugu.Running)
	assert.Equal(t, 3, fugu.Players)
	require.NotNil(t, fugu.Host)
	assert.Equal(t, 8, fugu.Host.CPUCores)

	up := nodes["upstream"]
	assert.Equal(t, NodeLimited, up.State)
	assert.Equal(t, "3.0.0-rc.9", up.Version)
	assert.Equal(t, "arm64", up.Arch)
	assert.Nil(t, up.Host)
	assert.Equal(t, 1, up.Servers)

	assert.Equal(t, NodeLimited, nodes["html"].State)

	slow := nodes["slow"]
	assert.Equal(t, NodeOffline, slow.State)
	assert.Equal(t, "timed out", slow.Error)

	servers := map[string]ServerStatus{}
	for _, s := range status.Servers {
		servers[s.ID] = s
	}
	require.Len(t, servers, 6, "rows come from the database, unknown ids reported by a node are ignored")
	alpha := servers["aaaa0001"]
	assert.Equal(t, StateRunning, alpha.State)
	assert.Equal(t, "alpha", alpha.Name)
	assert.Equal(t, f.nodes[0].ID, alpha.NodeID)
	require.NotNil(t, alpha.CPU)
	assert.Equal(t, 50.0, *alpha.CPU)
	require.NotNil(t, alpha.MaxPlayers)
	assert.Equal(t, 20, *alpha.MaxPlayers)
	assert.Equal(t, StateCrashed, servers["aaaa0002"].State)
	assert.Equal(t, StateInstalling, servers["aaaa0003"].State)
	assert.Equal(t, StateUnknown, servers["bbbb0001"].State)
	assert.Equal(t, StateUnknown, servers["cccc0001"].State)
	assert.Nil(t, servers["bbbb0001"].CPU)

	assert.Equal(t, Totals{
		Servers: 6, Running: 1, Crashed: 1, Installing: 1, Unknown: 3,
		Nodes: 4, NodesOnline: 3, Users: 2, PlayersOnline: 3, PlayersKnown: true,
		ActiveBackups: 1, ActiveAutomationRuns: 2,
	}, status.Totals)
	assert.Equal(t, "test", status.Panel.Version)
}

func TestAggregator_SkipNode(t *testing.T) {
	f := newPanelFixture(t)
	agg := f.aggregator(300 * time.Millisecond)
	agg.SkipNode = func(n *models.Node) string {
		if n.Name == "fugu" {
			return "daemon disabled"
		}
		return ""
	}
	status, err := agg.Collect(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 0, f.calls["fugu /daemon/overview"])
	for _, n := range status.Nodes {
		if n.Name == "fugu" {
			assert.Equal(t, NodeOffline, n.State)
			assert.Equal(t, "daemon disabled", n.Error)
		}
	}
}

func TestAggregator_LimitedWhenOverviewRejected(t *testing.T) {
	f := newPanelFixture(t)
	// a Fugu node whose JWT check fails (e.g. wrong secret) still answers features
	f.handlers["fugu"] = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/daemon/features" {
			_, _ = w.Write([]byte(`{"os":"linux","arch":"amd64","version":"3.1.0"}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}
	status, err := f.aggregator(300 * time.Millisecond).Collect(context.Background())
	require.NoError(t, err)
	for _, n := range status.Nodes {
		if n.Name == "fugu" {
			assert.Equal(t, NodeLimited, n.State)
			assert.Contains(t, n.Error, "401")
		}
	}
}

func TestDescribeError(t *testing.T) {
	assert.Equal(t, "timed out", describeError(fmt.Errorf("x: %w", context.DeadlineExceeded)))
	assert.Equal(t, "dial tcp: no such host", describeError(&url.Error{Op: "Get", URL: "http://h:1/daemon", Err: errors.New("dial tcp: no such host")}))
	assert.Equal(t, "unexpected response", describeError(nil))
}
