package servers

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/overview"
)

// overviewEnv is an environment with a fixed running state and optionally slow stats.
type overviewEnv struct {
	statsCountingEnv
	running   bool
	statDelay time.Duration
}

func (o *overviewEnv) IsRunningImpl(*pufferpanel.Environment) (bool, error) { return o.running, nil }
func (o *overviewEnv) GetStatsImpl(e *pufferpanel.Environment) (*pufferpanel.ServerStats, error) {
	time.Sleep(o.statDelay)
	return o.statsCountingEnv.GetStatsImpl(e)
}

func newOverviewServer(id string, env *overviewEnv) *Server {
	s := &Server{RunningEnvironment: &pufferpanel.Environment{
		StatsTracker:   pufferpanel.CreateTracker(),
		Implementation: env,
	}}
	s.Identifier = id
	return s
}

func TestCollectOverview_States(t *testing.T) {
	running := &overviewEnv{running: true}
	stopped := &overviewEnv{}
	crashed := &overviewEnv{}
	installing := &overviewEnv{}

	list := []*Server{
		newOverviewServer("ov-run", running),
		newOverviewServer("ov-stop", stopped),
		newOverviewServer("ov-crash", crashed),
		newOverviewServer("ov-inst", installing),
	}
	list[3].RunningEnvironment.Installing = true
	t.Cleanup(func() {
		for _, s := range list {
			forgetLifecycle(s.Id())
		}
	})

	markStarted("ov-run")
	markStarted("ov-crash")
	markExited("ov-crash", false)
	// a requested stop with an unexpected exit code is not a crash
	markStarted("ov-stop")
	markStopRequested("ov-stop")
	markExited("ov-stop", false)

	var queried atomic.Int32
	reports := CollectOverview(context.Background(), list, OverviewOptions{
		Query: func(s *Server, _ time.Duration) (int, int, bool) {
			queried.Add(1)
			return 4, 10, true
		},
	})

	want := map[string]string{
		"ov-run":   overview.StateRunning,
		"ov-stop":  overview.StateStopped,
		"ov-crash": overview.StateCrashed,
		"ov-inst":  overview.StateInstalling,
	}
	for _, r := range reports {
		if r.State != want[r.ID] {
			t.Errorf("%s: state %q, want %q", r.ID, r.State, want[r.ID])
		}
		if r.ID == "ov-run" {
			if r.CPU == nil || *r.CPU != 1 || r.Memory == nil || *r.Memory != 2 {
				t.Errorf("running server stats missing: %+v", r)
			}
			if r.Players == nil || *r.Players != 4 || r.MaxPlayers == nil || *r.MaxPlayers != 10 {
				t.Errorf("running server players missing: %+v", r)
			}
			if r.StartedAt == nil {
				t.Error("running server has no start time")
			}
		} else if r.CPU != nil || r.Players != nil {
			t.Errorf("%s is not running but has stats or players: %+v", r.ID, r)
		}
	}

	// stats and queries only for the running server
	if got := running.statCalls.Load(); got != 1 {
		t.Errorf("stats of the running server collected %d times, want 1", got)
	}
	for _, env := range []*overviewEnv{stopped, crashed, installing} {
		if got := env.statCalls.Load(); got != 0 {
			t.Errorf("stats collected for a server that is not running (%d calls)", got)
		}
	}
	if got := queried.Load(); got != 1 {
		t.Errorf("game query ran %d times, want 1", got)
	}
}

func TestCollectOverview_DeadlineDropsSlowStats(t *testing.T) {
	fast := &overviewEnv{running: true}
	slow := &overviewEnv{running: true, statDelay: 2 * time.Second}
	list := []*Server{newOverviewServer("ov-fast", fast), newOverviewServer("ov-slow", slow)}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	reports := CollectOverview(ctx, list, OverviewOptions{
		Query: func(*Server, time.Duration) (int, int, bool) { return 0, 0, false },
	})
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("CollectOverview waited %s for slow stats, the deadline was 200ms", elapsed)
	}
	for _, r := range reports {
		if r.State != overview.StateRunning {
			t.Errorf("%s: state %q, want running", r.ID, r.State)
		}
		switch r.ID {
		case "ov-fast":
			if r.CPU == nil {
				t.Error("fast server stats missing")
			}
		case "ov-slow":
			if r.CPU != nil {
				t.Error("slow server stats should be left out after the deadline")
			}
		}
	}
}

func TestQueryPlayers_UnsupportedTypeSkipsNetwork(t *testing.T) {
	s := newOverviewServer("ov-q", &overviewEnv{running: true})
	s.Query.Type = ""
	if _, _, ok := queryPlayers(s, 10*time.Millisecond); ok {
		t.Fatal("a server without a query type must not report players")
	}
}
