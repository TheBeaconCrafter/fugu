package servers

import (
	"context"
	"sync"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/overview"
	"github.com/pufferpanel/pufferpanel/v3/query"
	"github.com/spf13/cast"
)

// Fugu status page (docs/features/status.md): the state of every server on this node, collected on demand.

// lifecycle remembers when a server was started and whether its last exit was a crash. It lives outside of
// Server so the server definition is untouched; the state is in memory only and resets with the daemon.
type lifecycle struct {
	mu            sync.Mutex
	startedAt     time.Time
	crashed       bool
	stopRequested bool
}

var lifecycles sync.Map // server id -> *lifecycle

func lifecycleOf(id string) *lifecycle {
	if v, ok := lifecycles.Load(id); ok {
		return v.(*lifecycle)
	}
	v, _ := lifecycles.LoadOrStore(id, &lifecycle{})
	return v.(*lifecycle)
}

func markStarted(id string) {
	l := lifecycleOf(id)
	l.mu.Lock()
	l.startedAt, l.crashed, l.stopRequested = time.Now(), false, false
	l.mu.Unlock()
}

// markStopRequested records that the next exit was asked for (stop, kill, restart), so it is not a crash even
// if the exit code differs from the expected one.
func markStopRequested(id string) {
	l := lifecycleOf(id)
	l.mu.Lock()
	l.stopRequested = true
	l.mu.Unlock()
}

func markExited(id string, graceful bool) {
	l := lifecycleOf(id)
	l.mu.Lock()
	l.crashed = !graceful && !l.stopRequested
	l.startedAt, l.stopRequested = time.Time{}, false
	l.mu.Unlock()
}

func forgetLifecycle(id string) {
	lifecycles.Delete(id)
}

func (l *lifecycle) snapshot() (time.Time, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.startedAt, l.crashed
}

// OverviewOptions bound the work of CollectOverview.
type OverviewOptions struct {
	// Concurrency caps how many servers have their stats collected at the same time (default 32).
	Concurrency int
	// QueryTimeout bounds one game query, e.g. a Minecraft server list ping (default 1s).
	QueryTimeout time.Duration
	// Query replaces the game query in tests; nil uses the query package.
	Query func(s *Server, timeout time.Duration) (players, max int, ok bool)
}

// CollectOverview reports the state of the given servers. Stats and game queries run only for running servers,
// concurrently, and only once per call; whatever has not arrived when ctx ends is left out. The periodic stats
// loop (processStats) is not touched: it still only collects for servers with websocket listeners.
func CollectOverview(ctx context.Context, list []*Server, opts OverviewOptions) []overview.ServerReport {
	if opts.Concurrency <= 0 {
		opts.Concurrency = 32
	}
	if opts.QueryTimeout <= 0 {
		opts.QueryTimeout = time.Second
	}
	if opts.Query == nil {
		opts.Query = queryPlayers
	}

	reports := make([]overview.ServerReport, len(list))
	var mu sync.Mutex // guards the optional fields written by late goroutines
	var wg sync.WaitGroup
	sem := make(chan struct{}, opts.Concurrency)

	for i, s := range list {
		r := &reports[i]
		r.ID = s.Id()
		env := s.GetEnvironment()
		startedAt, crashed := lifecycleOf(s.Id()).snapshot()
		r.BackingUp = s.IsBackingUp() || s.IsRestoring()

		if env.IsInstalling() {
			r.State = overview.StateInstalling
			continue
		}
		if running, err := s.IsRunning(); err != nil || !running {
			if crashed {
				r.State = overview.StateCrashed
			} else {
				r.State = overview.StateStopped
			}
			continue
		}
		r.State = overview.StateRunning
		if !startedAt.IsZero() {
			t := startedAt.UTC()
			r.StartedAt = &t
		}

		wg.Add(1)
		go func(s *Server, r *overview.ServerReport) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			collectOne(ctx, s, r, &mu, opts)
		}(s, r)
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}

	// copy under the lock: goroutines that are still running may write later, into the original only
	mu.Lock()
	out := make([]overview.ServerReport, len(reports))
	copy(out, reports)
	mu.Unlock()
	return out
}

// collectOne fills stats and players of one running server. Stats and the query run in parallel; neither
// blocks the caller beyond ctx.
func collectOne(ctx context.Context, s *Server, r *overview.ServerReport, mu *sync.Mutex, opts OverviewOptions) {
	var inner sync.WaitGroup
	inner.Add(2)
	go func() {
		defer inner.Done()
		stats, err := s.GetEnvironment().GetStats()
		if err != nil || stats == nil || ctx.Err() != nil {
			return
		}
		cpu, memory := stats.Cpu, stats.Memory
		mu.Lock()
		r.CPU, r.Memory = &cpu, &memory
		mu.Unlock()
	}()
	go func() {
		defer inner.Done()
		players, maxPlayers, ok := opts.Query(s, opts.QueryTimeout)
		if !ok || ctx.Err() != nil {
			return
		}
		mu.Lock()
		r.Players, r.MaxPlayers = &players, &maxPlayers
		mu.Unlock()
	}()
	inner.Wait()
}

// queryPlayers asks a running server for its player count, using the same protocol and address as
// GET /daemon/server/:id/query. Servers without a supported query type are skipped without any network call.
func queryPlayers(s *Server, timeout time.Duration) (int, int, bool) {
	switch s.Query.Type {
	case "minecraft":
		data := s.DataToMap()
		ip := cast.ToString(data["ip"])
		port := cast.ToInt(data["port"])
		if ip == "" || port <= 0 {
			return 0, 0, false
		}
		res, err := query.MinecraftWithTimeout(ip, port, timeout)
		if err != nil {
			return 0, 0, false
		}
		return res.NumPlayers, res.MaxPlayers, true
	default:
		return 0, 0, false
	}
}
