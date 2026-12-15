package automations

import (
	"context"
	"sync"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/models"
)

const statusCheckTimeout = 10 * time.Second
const statusCheckParallel = 8

func (e *Engine) pollLoop() {
	defer e.wg.Done()
	ticker := time.NewTicker(e.poll)
	defer ticker.Stop()
	for {
		select {
		case <-e.rootCtx.Done():
			return
		case <-ticker.C:
			e.PollOnce(e.rootCtx)
		}
	}
}

// PollOnce checks the status of every server targeted by an automation with a server event trigger and fires
// server.started / server.stopped on changes. The first observation of a server only records its state.
func (e *Engine) PollOnce(ctx context.Context) {
	var list []*models.Automation
	if err := e.db.Where("enabled = ?", true).Find(&list).Error; err != nil {
		logging.Error.Printf("automations: cannot load automations for events: %s", err)
		return
	}

	type watcher struct {
		automation *models.Automation
		started    bool
		stopped    bool
	}
	watchers := map[string][]*watcher{}
	targets := map[string]*Target{}
	for _, a := range list {
		w := &watcher{automation: a, started: hasEvent(a, EventServerStarted), stopped: hasEvent(a, EventServerStopped)}
		if !w.started && !w.stopped {
			continue
		}
		resolved, err := e.resolver.Resolve(a.Targets)
		if err != nil {
			logging.Error.Printf("automation %d: cannot resolve targets: %s", a.ID, err)
			continue
		}
		for _, t := range resolved {
			targets[t.ID] = t
			watchers[t.ID] = append(watchers[t.ID], w)
		}
	}

	type result struct {
		id      string
		running bool
		ok      bool
	}
	results := make(chan result, len(targets))
	slots := make(chan struct{}, statusCheckParallel)
	wg := sync.WaitGroup{}
	for _, t := range targets {
		wg.Add(1)
		go func(t *Target) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			cctx, cancel := context.WithTimeout(ctx, statusCheckTimeout)
			defer cancel()
			s, err := e.ctrl.Status(cctx, t)
			if err != nil || s.Installing {
				results <- result{id: t.ID}
				return
			}
			results <- result{id: t.ID, running: s.Running, ok: true}
		}(t)
	}
	wg.Wait()
	close(results)

	type fire struct {
		automation *models.Automation
		target     *Target
		event      string
	}
	var fires []fire

	e.stateMu.Lock()
	for id := range e.serverState {
		if _, watched := targets[id]; !watched {
			delete(e.serverState, id)
		}
	}
	for r := range results {
		if !r.ok {
			continue
		}
		prev, known := e.serverState[r.id]
		e.serverState[r.id] = r.running
		if !known || prev == r.running {
			continue
		}
		event := EventServerStopped
		if r.running {
			event = EventServerStarted
		}
		for _, w := range watchers[r.id] {
			if (r.running && w.started) || (!r.running && w.stopped) {
				fires = append(fires, fire{automation: w.automation, target: targets[r.id], event: event})
			}
		}
	}
	e.stateMu.Unlock()

	for _, f := range fires {
		_, err := e.Trigger(f.automation, RunRequest{Trigger: "event:" + f.event, targets: []*Target{f.target}})
		if err != nil {
			logging.Info.Printf("automation %d: %s trigger for %s skipped: %s", f.automation.ID, f.event, f.target.ID, err)
		}
	}
}
