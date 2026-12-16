package network

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/models"
)

// Ticker tears temporary servers down: every minute (while the network screen is enabled) it starts a teardown
// job for members the network created that are past TemporaryUntil, or that had no players for
// TeardownWhenEmptyMinutes while running. Empty-since times are kept in memory, so a panel restart starts
// counting again.
//
// It also runs the plugin auto-update (autoupdate.go) every AutoUpdateEvery, in the background so a slow catalog
// does not hold up teardowns.
type Ticker struct {
	Runner   *Runner
	Enabled  func() bool
	Interval time.Duration
	// AutoUpdateEvery is the time between automatic plugin updates (0: off); default panel.network.pluginAutoUpdateHours.
	AutoUpdateEvery func() time.Duration
	// AutoUpdateTimeout bounds one automatic plugin update check (catalog calls and downloads).
	AutoUpdateTimeout time.Duration

	mu         sync.Mutex
	emptySince map[string]time.Time
	// pending maps a server to the teardown job started for it.
	pending map[string]uint
	stop    chan struct{}
	done    chan struct{}

	autoUpdating bool
	autoWG       sync.WaitGroup
}

// NewTicker creates a ticker over a runner.
func NewTicker(r *Runner, enabled func() bool) *Ticker {
	return &Ticker{Runner: r, Enabled: enabled, Interval: time.Minute, emptySince: map[string]time.Time{}, pending: map[string]uint{},
		AutoUpdateEvery: AutoUpdateInterval, AutoUpdateTimeout: 30 * time.Minute}
}

// Start runs Tick every Interval until Stop.
func (t *Ticker) Start() {
	t.mu.Lock()
	if t.stop != nil {
		t.mu.Unlock()
		return
	}
	t.stop, t.done = make(chan struct{}), make(chan struct{})
	stop, done := t.stop, t.done
	t.mu.Unlock()
	base, cancelBase := context.WithCancel(context.Background())
	go func() {
		defer close(done)
		defer t.autoWG.Wait()
		defer cancelBase()
		tk := time.NewTicker(t.Interval)
		defer tk.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tk.C:
				ctx, cancel := context.WithTimeout(base, t.Interval)
				if _, err := t.Tick(ctx); err != nil {
					t.Runner.Env.logf("network ticker: %s", err)
				}
				cancel()
				t.startAutoUpdate(base)
			}
		}
	}()
}

// Stop stops the ticker and waits for a running tick.
func (t *Ticker) Stop() {
	t.mu.Lock()
	stop, done := t.stop, t.done
	t.stop = nil
	t.mu.Unlock()
	if stop != nil {
		close(stop)
		<-done
	}
}

// Tick checks the temporary members once and starts a teardown job for the due ones. It returns that job's id
// (0 when none was started).
func (t *Ticker) Tick(ctx context.Context) (uint, error) {
	if t.Enabled != nil && !t.Enabled() {
		return 0, nil
	}
	env := t.Runner.Env
	var rows []models.NetworkMember
	if err := env.DB.Where("created_by_network = ? AND excluded = ? AND (temporary_until IS NOT NULL OR teardown_when_empty_minutes > 0)", true, false).Find(&rows).Error; err != nil {
		return 0, err
	}
	now := env.now()
	var due []string
	var reasons []string
	t.mu.Lock()
	for id, job := range t.pending {
		if !t.Runner.Running(job) {
			delete(t.pending, id)
		}
	}
	busy := map[string]bool{}
	for id := range t.pending {
		busy[id] = true
	}
	t.mu.Unlock()
	seen := map[string]bool{}
	for _, m := range rows {
		seen[m.ServerID] = true
		if busy[m.ServerID] {
			continue
		}
		if m.TemporaryUntil != nil && !now.Before(*m.TemporaryUntil) {
			due = append(due, m.ServerID)
			reasons = append(reasons, m.ProxyName+" expired")
			continue
		}
		if m.TeardownWhenEmptyMinutes <= 0 {
			continue
		}
		running, err := env.Servers.Running(ctx, m.ServerID)
		empty := false
		if err == nil && running {
			q, qerr := env.Servers.Query(ctx, m.ServerID)
			empty = qerr == nil && q.Online && q.Players == 0
		}
		t.mu.Lock()
		if !empty {
			delete(t.emptySince, m.ServerID)
			t.mu.Unlock()
			continue
		}
		since, ok := t.emptySince[m.ServerID]
		if !ok {
			t.emptySince[m.ServerID] = now
			t.mu.Unlock()
			continue
		}
		t.mu.Unlock()
		if now.Sub(since) >= time.Duration(m.TeardownWhenEmptyMinutes)*time.Minute {
			due = append(due, m.ServerID)
			reasons = append(reasons, fmt.Sprintf("%s empty for %d min", m.ProxyName, int(now.Sub(since).Minutes())))
		}
	}
	t.mu.Lock()
	for id := range t.emptySince {
		if !seen[id] {
			delete(t.emptySince, id)
		}
	}
	t.mu.Unlock()
	if len(due) == 0 {
		return 0, nil
	}
	sort.Strings(due)
	job, err := t.startTeardown(ctx, due, reasons)
	if err != nil && len(due) > 1 {
		// one bad server must not block the others: try them one by one
		var first uint
		for i, id := range due {
			j, err1 := t.startTeardown(ctx, []string{id}, []string{reasons[i]})
			if err1 != nil {
				env.logf("network: automatic teardown of %s failed: %s", id, err1)
			} else if first == 0 {
				first = j
			}
		}
		return first, nil
	}
	return job, err
}

// AutoUpdateDue reports whether the automatic plugin update should run now.
func (t *Ticker) AutoUpdateDue() bool {
	if t.Enabled != nil && !t.Enabled() {
		return false
	}
	every := time.Duration(0)
	if t.AutoUpdateEvery != nil {
		every = t.AutoUpdateEvery()
	}
	if every <= 0 {
		return false
	}
	last := t.Runner.LastAutoUpdateCheck()
	return last.IsZero() || t.Runner.Env.now().Sub(last) >= every
}

// AutoUpdateTick runs the automatic plugin update when it is due and returns the job it started (0: none).
func (t *Ticker) AutoUpdateTick(ctx context.Context) (uint, error) {
	if !t.AutoUpdateDue() {
		return 0, nil
	}
	return RunAutoUpdate(ctx, t.Runner)
}

// startAutoUpdate runs AutoUpdateTick in the background unless one is running.
func (t *Ticker) startAutoUpdate(base context.Context) {
	t.mu.Lock()
	if t.autoUpdating || !t.AutoUpdateDue() {
		t.mu.Unlock()
		return
	}
	t.autoUpdating = true
	t.autoWG.Add(1)
	t.mu.Unlock()
	go func() {
		defer t.autoWG.Done()
		defer func() {
			t.mu.Lock()
			t.autoUpdating = false
			t.mu.Unlock()
		}()
		timeout := t.AutoUpdateTimeout
		if timeout <= 0 {
			timeout = 30 * time.Minute
		}
		ctx, cancel := context.WithTimeout(base, timeout)
		defer cancel()
		if _, err := RunAutoUpdate(ctx, t.Runner); err != nil {
			t.Runner.Env.logf("network: automatic plugin update: %s", err)
		}
	}()
}

func (t *Ticker) startTeardown(ctx context.Context, due, reasons []string) (uint, error) {
	env := t.Runner.Env
	req, _ := json.Marshal(TeardownRequest{Selector: Selector{Servers: due}})
	job, err := t.Runner.Start(ctx, "teardown", req, "", 0, "automatic teardown: "+strings.Join(reasons, ", "))
	if err != nil {
		return 0, err
	}
	t.mu.Lock()
	for _, id := range due {
		t.pending[id] = job.ID
		delete(t.emptySince, id)
	}
	t.mu.Unlock()
	env.logf("network: started automatic teardown job %d (%s)", job.ID, strings.Join(reasons, ", "))
	return job.ID, nil
}

var (
	tickerMu      sync.Mutex
	defaultTicker *Ticker
)

// StartDefaultTicker starts the ticker over the default runner (panel startup).
func StartDefaultTicker(r *Runner, enabled func() bool) *Ticker {
	tickerMu.Lock()
	defer tickerMu.Unlock()
	if defaultTicker == nil {
		defaultTicker = NewTicker(r, enabled)
		defaultTicker.Start()
	}
	return defaultTicker
}

// StopDefaultTicker stops the default ticker (shutdown).
func StopDefaultTicker() {
	tickerMu.Lock()
	t := defaultTicker
	defaultTicker = nil
	tickerMu.Unlock()
	if t != nil {
		t.Stop()
	}
}
