package network

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// The network pages read the inventory through CachedInventory. A full build asks every node for every
// server's files, status and player count, which takes seconds on a real network; the pages get the last
// build at once and a stale one is rebuilt in the background. Jobs keep calling BuildInventory, so they
// never act on an old snapshot.
var (
	// InventoryFresh is how long a build is served without starting a new one.
	InventoryFresh = 15 * time.Second
	// InventoryRetry is how long a build in which a server could not be detected (its daemon was starting or
	// unreachable) is served without starting a new one, so the network does not show servers as unknown for
	// InventoryFresh after a restart. It doubles with every such build in a row, up to InventoryFresh, so an
	// offline node does not make the network rebuild every few seconds.
	InventoryRetry = 2 * time.Second
	// InventoryMaxAge is the oldest build served while a new one runs; an older one is waited for.
	InventoryMaxAge = 10 * time.Minute
	// InventoryBuildTimeout bounds a shared build, which no single request owns.
	InventoryBuildTimeout = 2 * time.Minute
	// InventoryStaleWait is how long a request waits for a new build when the cached one is older than
	// InventoryMaxAge; after it the old build is served (Refreshing set) while the new one goes on.
	InventoryStaleWait = 3 * time.Second
	// InventoryChangedWait is how long a request waits for a new build after InvalidateInventory before the
	// previous build is served (Refreshing set). Changes through the panel normally show up well within it.
	InventoryChangedWait = 15 * time.Second
)

// InventorySnapshot is an inventory with the time it was built.
type InventorySnapshot struct {
	*Inventory
	// BuiltAt is when the inventory was built.
	BuiltAt time.Time
	// Refreshing is true while a newer build runs.
	Refreshing bool
}

type inventoryCache struct {
	mu       sync.Mutex
	inv      *Inventory
	at       time.Time
	invGen   uint64
	gen      uint64
	building chan struct{}
	err      error
	errGen   uint64
	// fresh is how long the cached build is served without starting a new one (InventoryFresh, or a retry
	// interval when a server could not be detected); failing counts such builds in a row.
	fresh   time.Duration
	failing int
}

// freshFor is how long the cached build is fresh. c.mu is held.
func (c *inventoryCache) freshFor() time.Duration {
	if c.fresh <= 0 || c.fresh > InventoryFresh {
		return InventoryFresh
	}
	return c.fresh
}

// retryAfter is how long a build is fresh: InventoryFresh, or after the n-th build in a row in which a server
// could not be detected, InventoryRetry doubled n-1 times (at most InventoryFresh).
func retryAfter(inv *Inventory, failing int) time.Duration {
	if inv == nil || failing == 0 {
		return InventoryFresh
	}
	d := InventoryRetry
	for i := 1; i < failing && d < InventoryFresh; i++ {
		d *= 2
	}
	return min(d, InventoryFresh)
}

// undetected reports whether a server of the inventory could not be detected.
func undetected(inv *Inventory) bool {
	if inv == nil {
		return false
	}
	for _, d := range inv.Detections {
		if d != nil && d.Error != "" {
			return true
		}
	}
	return false
}

var invCache = &inventoryCache{}

// InvalidateInventory makes the next CachedInventory wait for a new build. Changes made through the panel
// (jobs, groups, member settings) call it, so they show up at once.
func InvalidateInventory() {
	invCache.mu.Lock()
	invCache.gen++
	invCache.mu.Unlock()
}

// WarmInventory starts a build in the background unless a fresh one exists.
func WarmInventory(env *Env) {
	invCache.mu.Lock()
	defer invCache.mu.Unlock()
	if invCache.inv != nil && invCache.invGen == invCache.gen && time.Since(invCache.at) < invCache.freshFor() {
		return
	}
	invCache.startLocked(env)
}

// CachedInventory returns a recent inventory: a build younger than InventoryFresh as is, one younger than
// InventoryMaxAge while a new build runs, otherwise it waits for a new build. A request never waits long when an
// older build exists: after InventoryStaleWait (too old) or InventoryChangedWait (invalidated) it gets the older
// build with Refreshing set, and a failed build serves the older one too. Concurrent callers share one build.
// The inventory must not be changed by the caller.
func CachedInventory(ctx context.Context, env *Env) (InventorySnapshot, error) {
	c := invCache
	for {
		c.mu.Lock()
		current := c.inv != nil && c.invGen == c.gen
		age := time.Since(c.at)
		if current && age < c.freshFor() {
			s := InventorySnapshot{Inventory: c.inv, BuiltAt: c.at, Refreshing: c.building != nil}
			c.mu.Unlock()
			return s, nil
		}
		if current && age < InventoryMaxAge {
			c.startLocked(env)
			s := InventorySnapshot{Inventory: c.inv, BuiltAt: c.at, Refreshing: true}
			c.mu.Unlock()
			return s, nil
		}
		gen := c.gen
		done := c.startLocked(env)
		stale := InventorySnapshot{Inventory: c.inv, BuiltAt: c.at, Refreshing: true}
		wait := InventoryStaleWait
		if !current {
			wait = InventoryChangedWait
		}
		c.mu.Unlock()

		var timeout <-chan time.Time
		if stale.Inventory != nil {
			t := time.NewTimer(wait)
			timeout = t.C
			defer t.Stop()
		}
		select {
		case <-done:
		case <-timeout:
			return stale, nil
		case <-ctx.Done():
			return InventorySnapshot{}, ctx.Err()
		}

		c.mu.Lock()
		if c.err != nil && c.errGen == gen && gen == c.gen {
			err := c.err
			c.mu.Unlock()
			if stale.Inventory != nil {
				stale.Refreshing = false
				return stale, nil
			}
			return InventorySnapshot{}, err
		}
		c.mu.Unlock()
		// the build is stored (or was invalidated meanwhile): look again
	}
}

// startLocked starts a build unless one runs and returns the channel closed when it ends. c.mu is held.
func (c *inventoryCache) startLocked(env *Env) chan struct{} {
	if c.building != nil {
		return c.building
	}
	done := make(chan struct{})
	c.building = done
	gen := c.gen
	go func() {
		var inv *Inventory
		var err error
		func() {
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("building the inventory: %v", r)
				}
			}()
			ctx, cancel := context.WithTimeout(context.Background(), InventoryBuildTimeout)
			defer cancel()
			inv, err = BuildInventory(ctx, env)
		}()
		c.mu.Lock()
		if err == nil {
			// a build started before an invalidation is still newer than what is cached, but only
			// counts as current when nothing changed meanwhile
			c.inv, c.at, c.invGen = inv, time.Now(), gen
			c.err = nil
			if undetected(inv) {
				c.failing++
			} else {
				c.failing = 0
			}
			c.fresh = retryAfter(inv, c.failing)
		} else {
			c.err, c.errGen = err, gen
		}
		c.building = nil
		close(done)
		c.mu.Unlock()
	}()
	return done
}

// resetInventoryCache drops everything (tests).
func resetInventoryCache() {
	invCache.mu.Lock()
	defer invCache.mu.Unlock()
	invCache.inv, invCache.err, invCache.at = nil, nil, time.Time{}
	invCache.fresh, invCache.failing = 0, 0
	invCache.gen++
}

// lastDetection is the detection of a server in the last inventory build, or nil. It never starts a build.
func lastDetection(serverID string) *Detection {
	invCache.mu.Lock()
	defer invCache.mu.Unlock()
	if invCache.inv == nil {
		return nil
	}
	return invCache.inv.Detections[serverID]
}
