package network

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeBuilds replaces BuildInventory. Each build waits for a value on release (when gated) and returns an
// inventory whose Warnings hold the build number.
type fakeBuilds struct {
	count   atomic.Int32
	release chan error
}

func useFakeBuilds(t *testing.T, gated bool) *fakeBuilds {
	t.Helper()
	f := &fakeBuilds{}
	if gated {
		f.release = make(chan error)
	}
	prev, prevFresh, prevMax := BuildInventory, InventoryFresh, InventoryMaxAge
	BuildInventory = func(ctx context.Context, env *Env) (*Inventory, error) {
		n := f.count.Add(1)
		if f.release != nil {
			if err := <-f.release; err != nil {
				return nil, err
			}
		}
		return &Inventory{Warnings: []Warning{{Message: string(rune('0' + n))}}}, nil
	}
	resetInventoryCache()
	t.Cleanup(func() {
		waitForBuild(t)
		BuildInventory, InventoryFresh, InventoryMaxAge = prev, prevFresh, prevMax
		resetInventoryCache()
	})
	return f
}

func buildNo(s InventorySnapshot) string {
	if s.Inventory == nil || len(s.Warnings) == 0 {
		return ""
	}
	return s.Warnings[0].Message
}

// waitForBuild waits until no build runs.
func waitForBuild(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		invCache.mu.Lock()
		b := invCache.building
		invCache.mu.Unlock()
		if b == nil {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("build still running")
}

// age makes the cached build look older.
func age(d time.Duration) {
	invCache.mu.Lock()
	invCache.at = invCache.at.Add(-d)
	invCache.mu.Unlock()
}

func TestCachedInventorySharesOneBuild(t *testing.T) {
	f := useFakeBuilds(t, true)
	var wg sync.WaitGroup
	results := make([]InventorySnapshot, 5)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s, err := CachedInventory(context.Background(), &Env{})
			if err != nil {
				t.Error(err)
			}
			results[i] = s
		}(i)
	}
	// let every caller reach the wait, then finish the one build
	for f.count.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	f.release <- nil
	wg.Wait()
	if n := f.count.Load(); n != 1 {
		t.Fatalf("%d builds, want 1", n)
	}
	for _, s := range results {
		if buildNo(s) != "1" || s.Refreshing || s.BuiltAt.IsZero() {
			t.Fatalf("got build %q refreshing=%v at %v", buildNo(s), s.Refreshing, s.BuiltAt)
		}
	}
}

func TestCachedInventoryServesStaleWhileRefreshing(t *testing.T) {
	f := useFakeBuilds(t, false)
	ctx := context.Background()
	if s, _ := CachedInventory(ctx, &Env{}); buildNo(s) != "1" {
		t.Fatalf("first build %q", buildNo(s))
	}
	// fresh: no new build
	if s, _ := CachedInventory(ctx, &Env{}); buildNo(s) != "1" || f.count.Load() != 1 {
		t.Fatalf("fresh call built again (%d builds)", f.count.Load())
	}

	f.release = make(chan error)
	age(InventoryFresh + time.Second)
	s, err := CachedInventory(ctx, &Env{})
	if err != nil || buildNo(s) != "1" || !s.Refreshing {
		t.Fatalf("stale call: build %q refreshing=%v err %v", buildNo(s), s.Refreshing, err)
	}
	// a second stale call joins the running build
	if s, _ := CachedInventory(ctx, &Env{}); buildNo(s) != "1" || !s.Refreshing {
		t.Fatalf("second stale call: build %q refreshing=%v", buildNo(s), s.Refreshing)
	}
	f.release <- nil
	waitForBuild(t)
	if s, _ := CachedInventory(ctx, &Env{}); buildNo(s) != "2" || s.Refreshing || f.count.Load() != 2 {
		t.Fatalf("after refresh: build %q refreshing=%v, %d builds", buildNo(s), s.Refreshing, f.count.Load())
	}
}

func TestCachedInventoryWaitsWhenTooOld(t *testing.T) {
	f := useFakeBuilds(t, false)
	ctx := context.Background()
	_, _ = CachedInventory(ctx, &Env{})
	age(InventoryMaxAge + time.Second)
	s, err := CachedInventory(ctx, &Env{})
	if err != nil || buildNo(s) != "2" || f.count.Load() != 2 {
		t.Fatalf("too old: build %q, %d builds, err %v", buildNo(s), f.count.Load(), err)
	}
}

func TestInvalidateInventoryWaitsForANewerBuild(t *testing.T) {
	f := useFakeBuilds(t, false)
	ctx := context.Background()
	_, _ = CachedInventory(ctx, &Env{})

	InvalidateInventory()
	if s, _ := CachedInventory(ctx, &Env{}); buildNo(s) != "2" {
		t.Fatalf("after invalidation got build %q", buildNo(s))
	}

	// a build that started before the change does not count as current
	f.release = make(chan error)
	age(InventoryFresh + time.Second)
	if s, _ := CachedInventory(ctx, &Env{}); !s.Refreshing { // starts build 3
		t.Fatal("no background build started")
	}
	InvalidateInventory()
	got := make(chan InventorySnapshot)
	go func() {
		s, _ := CachedInventory(ctx, &Env{})
		got <- s
	}()
	f.release <- nil // build 3 ends, but it began before the invalidation
	f.release <- nil // build 4
	if s := <-got; buildNo(s) != "4" {
		t.Fatalf("got build %q, want 4", buildNo(s))
	}

	// InvalidateDetection invalidates the inventory too
	f.release = nil
	InvalidateDetection("abc")
	if s, _ := CachedInventory(ctx, &Env{}); buildNo(s) != "5" {
		t.Fatalf("after InvalidateDetection got build %q", buildNo(s))
	}
}

func TestCachedInventoryErrors(t *testing.T) {
	f := useFakeBuilds(t, true)
	ctx := context.Background()
	boom := errors.New("boom")
	go func() { f.release <- boom }()
	if _, err := CachedInventory(ctx, &Env{}); !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
	// errors are not cached
	go func() { f.release <- nil }()
	if s, err := CachedInventory(ctx, &Env{}); err != nil || buildNo(s) != "2" {
		t.Fatalf("after an error: build %q err %v", buildNo(s), err)
	}

	// a panicking build is an error, not a stuck cache
	resetInventoryCache()
	BuildInventory = func(context.Context, *Env) (*Inventory, error) { panic("bad detector") }
	if _, err := CachedInventory(ctx, &Env{}); err == nil {
		t.Fatal("no error for a panicking build")
	}

	// a caller that gives up gets its context error; the build goes on for the others
	resetInventoryCache()
	block := make(chan struct{})
	BuildInventory = func(context.Context, *Env) (*Inventory, error) { <-block; return &Inventory{}, nil }
	cctx, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if _, err := CachedInventory(cctx, &Env{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v", err)
	}
	close(block)
	waitForBuild(t)
}

func TestWarmInventory(t *testing.T) {
	f := useFakeBuilds(t, false)
	WarmInventory(&Env{})
	waitForBuild(t)
	WarmInventory(&Env{}) // fresh: nothing to do
	waitForBuild(t)
	if n := f.count.Load(); n != 1 {
		t.Fatalf("%d builds, want 1", n)
	}
	if s, _ := CachedInventory(context.Background(), &Env{}); buildNo(s) != "1" || f.count.Load() != 1 {
		t.Fatalf("warm build not used: %q, %d builds", buildNo(s), f.count.Load())
	}
}

func TestCachedInventoryServesOldBuildAfterBoundedWait(t *testing.T) {
	f := useFakeBuilds(t, false)
	prevStale, prevChanged := InventoryStaleWait, InventoryChangedWait
	InventoryStaleWait, InventoryChangedWait = 20*time.Millisecond, 40*time.Millisecond
	t.Cleanup(func() { InventoryStaleWait, InventoryChangedWait = prevStale, prevChanged })
	ctx := context.Background()
	_, _ = CachedInventory(ctx, &Env{})

	// too old and the new build hangs: the old one comes back after InventoryStaleWait
	f.release = make(chan error)
	age(InventoryMaxAge + time.Second)
	start := time.Now()
	s, err := CachedInventory(ctx, &Env{})
	if err != nil || buildNo(s) != "1" || !s.Refreshing {
		t.Fatalf("too old: build %q refreshing=%v err %v", buildNo(s), s.Refreshing, err)
	}
	if waited := time.Since(start); waited > time.Second {
		t.Fatalf("waited %s", waited)
	}
	f.release <- nil
	waitForBuild(t)
	if s, _ := CachedInventory(ctx, &Env{}); buildNo(s) != "2" {
		t.Fatalf("after the slow build: %q", buildNo(s))
	}

	// invalidated: waits longer, then serves the previous build
	InvalidateInventory()
	start = time.Now()
	s, _ = CachedInventory(ctx, &Env{})
	if buildNo(s) != "2" || !s.Refreshing || time.Since(start) < InventoryChangedWait {
		t.Fatalf("invalidated: build %q refreshing=%v after %s", buildNo(s), s.Refreshing, time.Since(start))
	}

	// a failed build serves the previous one instead of an error
	f.release <- errors.New("node down")
	waitForBuild(t)
	go func() { f.release <- errors.New("node down") }()
	s, err = CachedInventory(ctx, &Env{})
	if err != nil || buildNo(s) != "2" {
		t.Fatalf("failed build: %q err %v", buildNo(s), err)
	}
	f.release = nil
}

// TestCachedInventoryRetriesUndetectedServers: a build in which a server could not be detected (its daemon was
// starting) is fresh only for InventoryRetry, doubling for every such build in a row up to InventoryFresh; a
// build without failures is fresh for InventoryFresh again.
func TestCachedInventoryRetriesUndetectedServers(t *testing.T) {
	var failing atomic.Bool
	failing.Store(true)
	var count atomic.Int32
	prev := BuildInventory
	BuildInventory = func(ctx context.Context, env *Env) (*Inventory, error) {
		n := count.Add(1)
		d := &Detection{Software: SoftwarePaper}
		if failing.Load() {
			d = &Detection{Software: SoftwareUnknown, Error: "reading the server definition: file not found"}
		}
		return &Inventory{Warnings: []Warning{{Message: string(rune('0' + n))}}, Detections: map[string]*Detection{"lobby": d}}, nil
	}
	resetInventoryCache()
	t.Cleanup(func() {
		waitForBuild(t)
		BuildInventory = prev
		resetInventoryCache()
	})
	ctx := context.Background()
	fresh := func() time.Duration {
		invCache.mu.Lock()
		defer invCache.mu.Unlock()
		return invCache.freshFor()
	}

	if s, _ := CachedInventory(ctx, &Env{}); buildNo(s) != "1" {
		t.Fatalf("first build %q", buildNo(s))
	}
	if got := fresh(); got != InventoryRetry {
		t.Fatalf("fresh for %v after a failed detection, want %v", got, InventoryRetry)
	}
	// younger than the retry interval: served as is
	if s, _ := CachedInventory(ctx, &Env{}); buildNo(s) != "1" || count.Load() != 1 {
		t.Fatalf("built again within the retry interval (%d builds)", count.Load())
	}
	// older than the retry interval but well within InventoryFresh: a new build starts
	age(InventoryRetry + time.Millisecond)
	_, _ = CachedInventory(ctx, &Env{})
	waitForBuild(t)
	if count.Load() != 2 {
		t.Fatalf("%d builds, want a retry", count.Load())
	}
	if got := fresh(); got != 2*InventoryRetry {
		t.Fatalf("second failing build fresh for %v, want %v", got, 2*InventoryRetry)
	}

	// the daemon is up: the next build is fresh for InventoryFresh again
	failing.Store(false)
	age(2*InventoryRetry + time.Millisecond)
	_, _ = CachedInventory(ctx, &Env{})
	waitForBuild(t)
	if got := fresh(); got != InventoryFresh {
		t.Fatalf("fresh for %v after a good build, want %v", got, InventoryFresh)
	}
}

func TestRetryAfterIsCapped(t *testing.T) {
	inv := &Inventory{}
	for failing, want := range map[int]time.Duration{0: InventoryFresh, 1: InventoryRetry, 2: 2 * InventoryRetry, 3: 4 * InventoryRetry, 4: InventoryFresh, 50: InventoryFresh} {
		if got := retryAfter(inv, failing); got != min(want, InventoryFresh) {
			t.Errorf("retryAfter(%d) = %v, want %v", failing, got, want)
		}
	}
}
