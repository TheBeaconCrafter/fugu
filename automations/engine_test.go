package automations

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fromTemplate(t *testing.T, key string) *models.Automation {
	t.Helper()
	tpl := GetTemplate(key)
	require.NotNil(t, tpl)
	a := &models.Automation{}
	tpl.Automation.ApplyTo(a)
	return a
}

func TestRestartWithWarningTemplate(t *testing.T) {
	env := newTestEnv(t)
	env.ctrl.stopDelay = 20 * time.Second
	env.addServer("srv1", "survival", "minecraft-java", 0)
	env.ctrl.set("srv1", func(s *fakeServer) { s.running = true })

	a := fromTemplate(t, "restart-with-warning")
	a.Targets = models.AutomationTargets{Servers: []string{"srv1"}}
	env.create(a)

	d := env.run(a, RunRequest{Trigger: "manual"})
	require.Equal(t, models.AutomationStatusSucceeded, d.Status, d.Error)
	require.Len(t, d.Targets, 1)
	assert.Equal(t, models.AutomationStatusSucceeded, d.Targets[0].Status)
	for _, s := range d.Targets[0].Steps {
		assert.Equal(t, models.AutomationStatusSucceeded, s.Status, "step %d (%s): %s", s.Index, s.Type, s.Error)
	}

	calls := env.ctrl.Calls()
	var got []call
	for _, c := range calls {
		if c.Kind != "status" {
			got = append(got, c)
		}
	}
	assert.Equal(t, []call{
		{At: 0, Server: "srv1", Kind: "command", Arg: "say Server restarting in 5 minutes"},
		{At: 4 * time.Minute, Server: "srv1", Kind: "command", Arg: "say Server restarting in 1 minute"},
		{At: 5 * time.Minute, Server: "srv1", Kind: "power", Arg: "stop"},
		{At: 5*time.Minute + 20*time.Second, Server: "srv1", Kind: "power", Arg: "start"},
	}, got)

	env.ctrl.set("srv1", func(s *fakeServer) { assert.True(t, s.running) })
	require.NotNil(t, d.StartedAt)
	require.NotNil(t, d.FinishedAt)
	assert.Equal(t, 5*time.Minute+20*time.Second, d.FinishedAt.Sub(*d.StartedAt))
	assert.NotEmpty(t, d.Targets[0].Steps[1].Logs)
}

func TestRestartWithWarningSkipsOfflineServers(t *testing.T) {
	env := newTestEnv(t)
	env.addServer("srv1", "survival", "minecraft-java", 0)

	a := fromTemplate(t, "restart-with-warning")
	a.Targets = models.AutomationTargets{Servers: []string{"srv1"}}
	env.create(a)

	d := env.run(a, RunRequest{})
	require.Equal(t, models.AutomationStatusSucceeded, d.Status)
	statuses := stepStatuses(d.Targets[0])
	assert.Equal(t, models.AutomationStatusSucceeded, statuses[0])
	for _, s := range statuses[1:] {
		assert.Equal(t, models.AutomationStatusSkipped, s)
	}
	assert.Empty(t, env.ctrl.callsOf("command"))
	assert.Empty(t, env.ctrl.callsOf("power"))
}

func TestOnErrorPolicies(t *testing.T) {
	tests := []struct {
		policy      string
		runStatus   string
		srv1        []string
		srv2        []string
		srv1Target  string
		continued   bool
		srv2Command bool
	}{
		{
			policy:      OnErrorAbort,
			runStatus:   models.AutomationStatusFailed,
			srv1:        []string{"failed", "skipped"},
			srv2:        []string{"succeeded", "succeeded"},
			srv1Target:  models.AutomationStatusFailed,
			srv2Command: true,
		},
		{
			policy:      OnErrorContinue,
			runStatus:   models.AutomationStatusSucceeded,
			srv1:        []string{"failed", "succeeded"},
			srv2:        []string{"succeeded", "succeeded"},
			srv1Target:  models.AutomationStatusSucceeded,
			continued:   true,
			srv2Command: true,
		},
		{
			policy:     OnErrorAbortRun,
			runStatus:  models.AutomationStatusFailed,
			srv1:       []string{"failed", "skipped"},
			srv2:       []string{"skipped", "skipped"},
			srv1Target: models.AutomationStatusFailed,
		},
	}
	for _, tt := range tests {
		t.Run(tt.policy, func(t *testing.T) {
			env := newTestEnv(t)
			env.addServer("srv1", "a-first", "minecraft-java", 0)
			env.addServer("srv2", "b-second", "minecraft-java", 0)
			env.ctrl.fail["srv1|first"] = errFake

			a := env.create(&models.Automation{
				Name:    "policies",
				Targets: models.AutomationTargets{Servers: []string{"srv1", "srv2"}},
				Steps: []models.AutomationStep{
					step(StepCommand, map[string]interface{}{"commands": []string{"first"}}, onError(tt.policy)),
					step(StepCommand, map[string]interface{}{"commands": []string{"second"}}),
				},
			})
			d := env.run(a, RunRequest{})
			assert.Equal(t, tt.runStatus, d.Status)
			require.Len(t, d.Targets, 2)
			assert.Equal(t, "srv1", d.Targets[0].ServerID)
			assert.Equal(t, tt.srv1, stepStatuses(d.Targets[0]))
			assert.Equal(t, tt.srv2, stepStatuses(d.Targets[1]))
			assert.Equal(t, tt.srv1Target, d.Targets[0].Status)
			assert.Equal(t, tt.continued, d.Targets[0].Steps[0].ContinuedOnError)
			assert.Contains(t, d.Targets[0].Steps[0].Error, errFake.Error())

			sent := false
			for _, c := range env.ctrl.callsOf("command") {
				if c.Server == "srv2" {
					sent = true
				}
			}
			assert.Equal(t, tt.srv2Command, sent)
		})
	}
}

func TestConditionPlayers(t *testing.T) {
	tests := []struct {
		name        string
		queryable   bool
		players     int
		operator    string
		value       int
		whenUnknown string
		restarted   bool
	}{
		{name: "empty server restarts", queryable: true, players: 0, operator: "eq", value: 0, restarted: true},
		{name: "players online skip", queryable: true, players: 3, operator: "eq", value: 0, restarted: false},
		{name: "at most 5", queryable: true, players: 3, operator: "lte", value: 5, restarted: true},
		{name: "unknown is false by default", queryable: false, operator: "eq", value: 0, restarted: false},
		{name: "unknown treated as true", queryable: false, operator: "eq", value: 0, whenUnknown: "true", restarted: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newTestEnv(t)
			env.addServer("srv1", "survival", "minecraft-java", 0)
			env.ctrl.set("srv1", func(s *fakeServer) {
				s.running = true
				s.queryable = tt.queryable
				s.players = tt.players
			})
			p := map[string]interface{}{"check": "players", "operator": tt.operator, "value": tt.value}
			if tt.whenUnknown != "" {
				p["whenUnknown"] = tt.whenUnknown
			}
			a := env.create(&models.Automation{
				Name:    "cond",
				Targets: models.AutomationTargets{Servers: []string{"srv1"}},
				Steps: []models.AutomationStep{
					step(StepCondition, p),
					step(StepPower, map[string]interface{}{"action": "restart"}),
				},
			})
			d := env.run(a, RunRequest{})
			assert.Equal(t, models.AutomationStatusSucceeded, d.Status)
			assert.Equal(t, tt.restarted, len(env.ctrl.callsOf("power")) == 1)
		})
	}
}

func TestConditionSkipNextAndFail(t *testing.T) {
	env := newTestEnv(t)
	env.addServer("srv1", "survival", "minecraft-java", 0)
	a := env.create(&models.Automation{
		Name:    "cond",
		Targets: models.AutomationTargets{Servers: []string{"srv1"}},
		Steps: []models.AutomationStep{
			step(StepCondition, map[string]interface{}{"check": "online", "onFalse": "skipNext", "skipCount": 2}),
			step(StepCommand, map[string]interface{}{"commands": []string{"one"}}),
			step(StepCommand, map[string]interface{}{"commands": []string{"two"}}),
			step(StepPower, map[string]interface{}{"action": "start"}),
			step(StepCondition, map[string]interface{}{"check": "offline", "onFalse": "fail"}),
			step(StepCommand, map[string]interface{}{"commands": []string{"never"}}),
		},
	})
	d := env.run(a, RunRequest{})
	assert.Equal(t, models.AutomationStatusFailed, d.Status)
	assert.Equal(t, []string{"succeeded", "skipped", "skipped", "succeeded", "failed", "skipped"}, stepStatuses(d.Targets[0]))
	assert.Equal(t, "condition is false", d.Targets[0].Steps[4].Error)
	assert.Empty(t, env.ctrl.callsOf("command"))
}

func TestTargetModes(t *testing.T) {
	t.Run("sequential", func(t *testing.T) {
		env := newTestEnv(t)
		for _, id := range []string{"srv3", "srv1", "srv2"} {
			env.addServer(id, "name-"+id, "minecraft-java", 0)
		}
		env.ctrl.realDelay = 5 * time.Millisecond
		a := env.create(&models.Automation{
			Name:    "seq",
			Targets: models.AutomationTargets{All: true},
			Steps: []models.AutomationStep{
				step(StepCommand, map[string]interface{}{"commands": []string{"a {{server.name}}", "b"}}),
			},
		})
		d := env.run(a, RunRequest{})
		assert.Equal(t, models.AutomationStatusSucceeded, d.Status)
		var order []string
		for _, c := range env.ctrl.callsOf("command") {
			order = append(order, c.Server+":"+c.Arg)
		}
		assert.Equal(t, []string{"srv1:a name-srv1", "srv1:b", "srv2:a name-srv2", "srv2:b", "srv3:a name-srv3", "srv3:b"}, order)
		assert.Equal(t, 1, env.ctrl.maxConcurrent)
	})

	t.Run("parallel with limit", func(t *testing.T) {
		env := newTestEnv(t)
		for _, id := range []string{"srv1", "srv2", "srv3", "srv4", "srv5"} {
			env.addServer(id, "name-"+id, "minecraft-java", 0)
		}
		env.ctrl.realDelay = 30 * time.Millisecond
		a := env.create(&models.Automation{
			Name:    "par",
			Targets: models.AutomationTargets{All: true},
			Options: models.AutomationOptions{TargetMode: "parallel", MaxParallel: 2},
			Steps: []models.AutomationStep{
				step(StepCommand, map[string]interface{}{"commands": []string{"x"}}),
			},
		})
		d := env.run(a, RunRequest{})
		assert.Equal(t, models.AutomationStatusSucceeded, d.Status)
		assert.Len(t, env.ctrl.callsOf("command"), 5)
		assert.LessOrEqual(t, env.ctrl.maxConcurrent, 2)
		assert.GreaterOrEqual(t, env.ctrl.maxConcurrent, 1)
	})
}

func TestCancelRun(t *testing.T) {
	env := newTestEnv(t)
	env.addServer("srv1", "survival", "minecraft-java", 0)
	env.ctrl.block = make(chan struct{})

	a := env.create(&models.Automation{
		Name:    "cancel",
		Targets: models.AutomationTargets{Servers: []string{"srv1"}},
		Steps: []models.AutomationStep{
			step(StepCommand, map[string]interface{}{"commands": []string{"blocking"}}),
			step(StepCommand, map[string]interface{}{"commands": []string{"after"}}),
		},
	})
	run, err := env.engine.Trigger(a, RunRequest{})
	require.NoError(t, err)
	waitEntered(t, env.ctrl.entered)
	assert.True(t, env.engine.IsRunning(a.ID))

	running := env.detail(run.ID)
	assert.Equal(t, models.AutomationStatusRunning, running.Status)
	assert.Equal(t, []string{"running", "pending"}, stepStatuses(running.Targets[0]))

	require.NoError(t, env.engine.Cancel(run.ID))
	d := env.wait(run.ID)
	assert.Equal(t, models.AutomationStatusCancelled, d.Status)
	assert.Equal(t, []string{"cancelled", "cancelled"}, stepStatuses(d.Targets[0]))
	assert.Equal(t, models.AutomationStatusCancelled, d.Targets[0].Status)
	assert.False(t, env.engine.IsRunning(a.ID))
	assert.Len(t, env.ctrl.callsOf("command"), 1)

	assert.ErrorIs(t, env.engine.Cancel(run.ID), ErrRunNotActive)
}

func TestConcurrencyLimitQueuesRuns(t *testing.T) {
	env := newTestEnv(t, func(o *Options) { o.MaxConcurrentRuns = 1 })
	env.addServer("srv1", "survival", "minecraft-java", 0)
	env.addServer("srv2", "creative", "minecraft-java", 0)
	env.ctrl.block = make(chan struct{})

	blocking := env.create(&models.Automation{
		Name:    "blocking",
		Targets: models.AutomationTargets{Servers: []string{"srv1"}},
		Steps:   []models.AutomationStep{step(StepCommand, map[string]interface{}{"commands": []string{"block"}})},
	})
	quick := env.create(&models.Automation{
		Name:    "quick",
		Targets: models.AutomationTargets{Servers: []string{"srv2"}},
		Steps:   []models.AutomationStep{step(StepWait, map[string]interface{}{"duration": "1s"})},
	})

	first, err := env.engine.Trigger(blocking, RunRequest{})
	require.NoError(t, err)
	waitEntered(t, env.ctrl.entered)

	second, err := env.engine.Trigger(quick, RunRequest{})
	require.NoError(t, err)
	time.Sleep(50 * time.Millisecond)
	assert.Equal(t, models.AutomationStatusQueued, env.detail(second.ID).Status)
	assert.True(t, env.engine.IsRunning(quick.ID))

	close(env.ctrl.block)
	assert.Equal(t, models.AutomationStatusSucceeded, env.wait(first.ID).Status)
	assert.Equal(t, models.AutomationStatusSucceeded, env.wait(second.ID).Status)
}

func TestCancelQueuedRun(t *testing.T) {
	env := newTestEnv(t, func(o *Options) { o.MaxConcurrentRuns = 1 })
	env.addServer("srv1", "survival", "minecraft-java", 0)
	env.ctrl.block = make(chan struct{})
	defer close(env.ctrl.block)

	blocking := env.create(&models.Automation{
		Name:    "blocking",
		Targets: models.AutomationTargets{Servers: []string{"srv1"}},
		Steps:   []models.AutomationStep{step(StepCommand, map[string]interface{}{"commands": []string{"block"}})},
	})
	other := env.create(&models.Automation{
		Name:    "other",
		Targets: models.AutomationTargets{Servers: []string{"srv1"}},
		Steps:   []models.AutomationStep{step(StepWait, map[string]interface{}{"duration": "1s"})},
	})
	_, err := env.engine.Trigger(blocking, RunRequest{})
	require.NoError(t, err)
	waitEntered(t, env.ctrl.entered)
	queued, err := env.engine.Trigger(other, RunRequest{})
	require.NoError(t, err)
	require.NoError(t, env.engine.Cancel(queued.ID))
	d := env.wait(queued.ID)
	assert.Equal(t, models.AutomationStatusCancelled, d.Status)
	assert.Nil(t, d.StartedAt)
	assert.Equal(t, []string{"cancelled"}, stepStatuses(d.Targets[0]))
}

func TestOverlap(t *testing.T) {
	env := newTestEnv(t)
	env.addServer("srv1", "survival", "minecraft-java", 0)
	env.ctrl.block = make(chan struct{})

	a := env.create(&models.Automation{
		Name:    "overlap",
		Targets: models.AutomationTargets{Servers: []string{"srv1"}},
		Steps:   []models.AutomationStep{step(StepCommand, map[string]interface{}{"commands": []string{"block"}})},
	})
	first, err := env.engine.Trigger(a, RunRequest{})
	require.NoError(t, err)
	waitEntered(t, env.ctrl.entered)

	_, err = env.engine.Trigger(a, RunRequest{})
	assert.ErrorIs(t, err, ErrAutomationRunning)

	a.Options.AllowOverlap = true
	second, err := env.engine.Trigger(a, RunRequest{})
	require.NoError(t, err)
	waitEntered(t, env.ctrl.entered)

	close(env.ctrl.block)
	env.wait(first.ID)
	env.wait(second.ID)
}

func TestStartMarksInterruptedRuns(t *testing.T) {
	env := newTestEnv(t)
	started := testEpoch
	runs := []*models.AutomationRun{
		{ID: "run-running", AutomationID: 1, Status: models.AutomationStatusRunning, StartedAt: &started},
		{ID: "run-queued", AutomationID: 1, Status: models.AutomationStatusQueued},
		{ID: "run-done", AutomationID: 1, Status: models.AutomationStatusSucceeded, StartedAt: &started, FinishedAt: &started},
	}
	for _, r := range runs {
		require.NoError(t, env.db.Create(r).Error)
	}
	steps := []*models.AutomationRunStep{
		{RunID: "run-running", ServerID: "srv1", StepIndex: 0, Status: models.AutomationStatusSucceeded},
		{RunID: "run-running", ServerID: "srv1", StepIndex: 1, Status: models.AutomationStatusRunning},
		{RunID: "run-running", ServerID: "srv1", StepIndex: 2, Status: models.AutomationStatusPending},
	}
	for _, s := range steps {
		require.NoError(t, env.db.Create(s).Error)
	}

	require.NoError(t, env.engine.Start())

	running := env.detail("run-running")
	assert.Equal(t, models.AutomationStatusInterrupted, running.Status)
	assert.NotNil(t, running.FinishedAt)
	assert.Equal(t, []string{"succeeded", "interrupted", "interrupted"}, stepStatuses(running.Targets[0]))
	assert.Equal(t, models.AutomationStatusInterrupted, running.Targets[0].Status)
	assert.Equal(t, models.AutomationStatusInterrupted, env.detail("run-queued").Status)
	assert.Equal(t, models.AutomationStatusSucceeded, env.detail("run-done").Status)
}

func TestStopInterruptsActiveRuns(t *testing.T) {
	env := newTestEnv(t)
	env.addServer("srv1", "survival", "minecraft-java", 0)
	env.ctrl.block = make(chan struct{})
	a := env.create(&models.Automation{
		Name:    "long",
		Targets: models.AutomationTargets{Servers: []string{"srv1"}},
		Steps:   []models.AutomationStep{step(StepCommand, map[string]interface{}{"commands": []string{"block"}})},
	})
	run, err := env.engine.Trigger(a, RunRequest{})
	require.NoError(t, err)
	waitEntered(t, env.ctrl.entered)

	env.engine.Stop()
	d := env.detail(run.ID)
	assert.Equal(t, models.AutomationStatusInterrupted, d.Status)
	assert.Equal(t, []string{"interrupted"}, stepStatuses(d.Targets[0]))

	_, err = env.engine.Trigger(a, RunRequest{})
	assert.ErrorIs(t, err, ErrEngineUnavailable)
}

func TestNestedAutomations(t *testing.T) {
	env := newTestEnv(t)
	env.addServer("srv1", "survival", "minecraft-java", 0)
	env.addServer("srv2", "creative", "minecraft-java", 0)

	child := env.create(&models.Automation{
		Name:    "child",
		Targets: models.AutomationTargets{Servers: []string{"srv2"}},
		Steps:   []models.AutomationStep{step(StepCommand, map[string]interface{}{"commands": []string{"child {{server.name}}"}})},
	})

	t.Run("current target", func(t *testing.T) {
		parent := env.create(&models.Automation{
			Name:    "parent",
			Targets: models.AutomationTargets{Servers: []string{"srv1"}},
			Steps: []models.AutomationStep{
				step(StepRunAutomation, map[string]interface{}{"automationId": child.ID}),
				step(StepCommand, map[string]interface{}{"commands": []string{"after"}}),
			},
		})
		before := len(env.ctrl.callsOf("command"))
		d := env.run(parent, RunRequest{})
		require.Equal(t, models.AutomationStatusSucceeded, d.Status, d.Error)
		cmds := env.ctrl.callsOf("command")[before:]
		require.Len(t, cmds, 2)
		assert.Equal(t, call{Server: "srv1", Kind: "command", Arg: "child survival"}, cmds[0])
		assert.Equal(t, "after", cmds[1].Arg)

		var childRuns []*models.AutomationRun
		require.NoError(t, env.db.Where("parent_run_id = ?", d.ID).Find(&childRuns).Error)
		require.Len(t, childRuns, 1)
		assert.Equal(t, child.ID, childRuns[0].AutomationID)
		assert.Equal(t, "automation", childRuns[0].Trigger)
		assert.Equal(t, models.AutomationStatusSucceeded, childRuns[0].Status)
	})

	t.Run("own targets", func(t *testing.T) {
		parent := env.create(&models.Automation{
			Name:    "parent-own",
			Targets: models.AutomationTargets{Servers: []string{"srv1"}},
			Steps: []models.AutomationStep{
				step(StepRunAutomation, map[string]interface{}{"automationId": child.ID, "target": "own"}),
			},
		})
		before := len(env.ctrl.callsOf("command"))
		d := env.run(parent, RunRequest{})
		require.Equal(t, models.AutomationStatusSucceeded, d.Status, d.Error)
		cmds := env.ctrl.callsOf("command")[before:]
		require.Len(t, cmds, 1)
		assert.Equal(t, "srv2", cmds[0].Server)
		assert.Equal(t, "child creative", cmds[0].Arg)
	})

	t.Run("cycle", func(t *testing.T) {
		a := env.create(&models.Automation{
			Name:    "a",
			Targets: models.AutomationTargets{Servers: []string{"srv1"}},
			Steps:   []models.AutomationStep{step(StepWait, map[string]interface{}{"duration": "1s"})},
		})
		b := env.create(&models.Automation{
			Name:    "b",
			Targets: models.AutomationTargets{Servers: []string{"srv1"}},
			Steps:   []models.AutomationStep{step(StepRunAutomation, map[string]interface{}{"automationId": a.ID})},
		})
		a.Steps = []models.AutomationStep{step(StepRunAutomation, map[string]interface{}{"automationId": b.ID})}
		require.NoError(t, Validate(a))
		require.NoError(t, env.db.Save(a).Error)

		d := env.run(a, RunRequest{})
		assert.Equal(t, models.AutomationStatusFailed, d.Status)
		assert.Contains(t, d.Targets[0].Steps[0].Error, "cycle")
	})

	t.Run("missing", func(t *testing.T) {
		a := env.create(&models.Automation{
			Name:    "missing",
			Targets: models.AutomationTargets{Servers: []string{"srv1"}},
			Steps:   []models.AutomationStep{step(StepRunAutomation, map[string]interface{}{"automationId": 9999})},
		})
		d := env.run(a, RunRequest{})
		assert.Equal(t, models.AutomationStatusFailed, d.Status)
		assert.Contains(t, d.Targets[0].Steps[0].Error, "does not exist")
	})
}

func TestStepTimeouts(t *testing.T) {
	env := newTestEnv(t)
	env.addServer("srv1", "survival", "minecraft-java", 0)
	env.ctrl.set("srv1", func(s *fakeServer) {
		s.running = true
		s.stuck = true
	})

	t.Run("wait until offline times out", func(t *testing.T) {
		a := env.create(&models.Automation{
			Name:    "stuck",
			Targets: models.AutomationTargets{Servers: []string{"srv1"}},
			Steps: []models.AutomationStep{
				step(StepPower, map[string]interface{}{"action": "stop"}),
				step(StepWaitUntil, map[string]interface{}{"state": "offline", "timeout": "30s", "pollInterval": "2s"}),
				step(StepPower, map[string]interface{}{"action": "kill"}),
			},
		})
		start := env.clock.Now()
		d := env.run(a, RunRequest{})
		assert.Equal(t, models.AutomationStatusFailed, d.Status)
		assert.Equal(t, []string{"succeeded", "failed", "skipped"}, stepStatuses(d.Targets[0]))
		assert.Contains(t, d.Targets[0].Steps[1].Error, "did not become offline within 30s")
		assert.Contains(t, d.Targets[0].Steps[2].Error, "aborted: step 2 (waitUntil) failed")
		assert.Equal(t, 30*time.Second, env.clock.Now().Sub(start))
	})

	t.Run("step timeout shorter than wait", func(t *testing.T) {
		a := env.create(&models.Automation{
			Name:    "short",
			Targets: models.AutomationTargets{Servers: []string{"srv1"}},
			Steps: []models.AutomationStep{
				step(StepWait, map[string]interface{}{"duration": "10m"}, withTimeout("1m")),
			},
		})
		d := env.run(a, RunRequest{})
		assert.Equal(t, models.AutomationStatusFailed, d.Status)
		assert.Contains(t, d.Targets[0].Steps[0].Error, "timed out")
	})
}

func TestPermissions(t *testing.T) {
	env := newTestEnv(t)
	env.addServer("srv1", "allowed", "minecraft-java", 0)
	env.addServer("srv2", "no-stop", "minecraft-java", 0)
	env.addServer("srv3", "invisible", "minecraft-java", 0)
	env.perms.Deny(1, "srv2", scopes.ScopeServerStop)
	env.perms.Deny(1, "srv3", scopes.ScopeServerView)
	env.perms.Deny(2, "srv1", scopes.ScopeServerStop)

	a := env.create(&models.Automation{
		Name:    "perm",
		OwnerID: 1,
		Targets: models.AutomationTargets{All: true},
		Steps:   []models.AutomationStep{step(StepPower, map[string]interface{}{"action": "stop"})},
	})

	d := env.run(a, RunRequest{Trigger: "cron"})
	require.Len(t, d.Targets, 2, "the invisible server must not show up at all")
	assert.Equal(t, models.AutomationStatusSucceeded, d.Status)
	assert.Equal(t, "srv1", d.Targets[0].ServerID)
	assert.Equal(t, models.AutomationStatusSucceeded, d.Targets[0].Status)
	assert.Equal(t, models.AutomationStatusSkipped, d.Targets[1].Status)
	assert.Equal(t, "permission denied: missing server.stop", d.Targets[1].Steps[0].Error)
	powered := env.ctrl.callsOf("power")
	require.Len(t, powered, 1)
	assert.Equal(t, "srv1", powered[0].Server)

	user := uint(2)
	d = env.run(a, RunRequest{TriggeredBy: &user})
	assert.Equal(t, models.AutomationStatusFailed, d.Status)
	assert.Equal(t, "permission denied on every target server", d.Error)
	assert.Len(t, env.ctrl.callsOf("power"), 1)
}

func TestServersFilterAndVariables(t *testing.T) {
	env := newTestEnv(t)
	env.addServer("srv1", "one", "minecraft-java", 0)
	env.addServer("srv2", "two", "minecraft-java", 0)
	a := env.create(&models.Automation{
		Name:      "vars",
		Targets:   models.AutomationTargets{Servers: []string{"srv1", "srv2"}},
		Variables: map[string]string{"minutes": "5", "greeting": "hello"},
		Steps: []models.AutomationStep{
			step(StepBroadcast, map[string]interface{}{"message": "{{greeting}} {{server.name}}, restart in {{minutes}} minutes ({{automation.name}})"}),
			step(StepCommand, map[string]interface{}{"commands": []string{"echo {{extra}} {{unknown}}"}, "vars": map[string]string{"extra": "{{minutes}}m"}}),
		},
	})
	d := env.run(a, RunRequest{Servers: []string{"srv2", "srv-not-a-target"}, Variables: map[string]string{"minutes": "10"}})
	require.Equal(t, models.AutomationStatusSucceeded, d.Status)
	require.Len(t, d.Targets, 1)
	cmds := env.ctrl.callsOf("command")
	require.Len(t, cmds, 2)
	assert.Equal(t, "say hello two, restart in 10 minutes (vars)", cmds[0].Arg)
	assert.Equal(t, "echo 10m {{unknown}}", cmds[1].Arg)
}

func TestBackupStep(t *testing.T) {
	env := newTestEnv(t)
	env.addServer("srv1", "survival", "minecraft-java", 0)
	a := env.create(&models.Automation{
		Name:    "backup",
		Targets: models.AutomationTargets{Servers: []string{"srv1"}},
		Steps: []models.AutomationStep{
			step(StepBackup, map[string]interface{}{"name": "{{server.name}} {{date}} ü"}),
			step(StepBackup, map[string]interface{}{}),
		},
	})
	d := env.run(a, RunRequest{})
	require.Equal(t, models.AutomationStatusSucceeded, d.Status, d.Error)
	assert.Equal(t, []string{"srv1:survival 2026-01-02 _", "srv1:backup 2026-01-02 03:00:00"}, env.backups.names)

	env.backups.err = errors.New("server is running")
	d = env.run(a, RunRequest{})
	assert.Equal(t, models.AutomationStatusFailed, d.Status)
	assert.Equal(t, "server is running", d.Targets[0].Steps[0].Error)
}

func TestNoTargets(t *testing.T) {
	env := newTestEnv(t)
	a := env.create(&models.Automation{
		Name:  "none",
		Steps: []models.AutomationStep{step(StepWait, map[string]interface{}{"duration": "1s"})},
	})
	d := env.run(a, RunRequest{})
	assert.Equal(t, models.AutomationStatusSucceeded, d.Status)
	assert.Empty(t, d.Targets)
}

func TestServerEvents(t *testing.T) {
	env := newTestEnv(t)
	env.addServer("srv1", "survival", "minecraft-java", 0)
	env.addServer("srv2", "other", "minecraft-java", 0)
	env.ctrl.set("srv1", func(s *fakeServer) { s.running = true })

	a := env.create(&models.Automation{
		Name:     "on stop",
		Enabled:  true,
		Triggers: []models.AutomationTrigger{{Type: TriggerEvent, Event: EventServerStopped}},
		Targets:  models.AutomationTargets{All: true},
		Steps:    []models.AutomationStep{step(StepCommand, map[string]interface{}{"commands": []string{"stopped {{server.id}}"}})},
	})

	env.engine.PollOnce(context.Background())
	assert.False(t, env.engine.IsRunning(a.ID))

	env.ctrl.set("srv1", func(s *fakeServer) { s.running = false })
	env.engine.PollOnce(context.Background())

	var runs []*models.AutomationRun
	require.NoError(t, env.db.Where("automation_id = ?", a.ID).Find(&runs).Error)
	require.Len(t, runs, 1)
	assert.Equal(t, "event:server.stopped", runs[0].Trigger)
	d := env.wait(runs[0].ID)
	require.Len(t, d.Targets, 1)
	assert.Equal(t, "srv1", d.Targets[0].ServerID)
	assert.Equal(t, "stopped srv1", env.ctrl.callsOf("command")[0].Arg)

	// started events are not subscribed and nothing changed for srv2
	env.ctrl.set("srv1", func(s *fakeServer) { s.running = true })
	env.engine.PollOnce(context.Background())
	require.NoError(t, env.db.Where("automation_id = ?", a.ID).Find(&runs).Error)
	assert.Len(t, runs, 1)
}

func TestCronAndStartupTriggers(t *testing.T) {
	env := newTestEnv(t)
	env.addServer("srv1", "survival", "minecraft-java", 0)

	cronA := env.create(&models.Automation{
		Name:     "cron",
		Enabled:  true,
		Triggers: []models.AutomationTrigger{{Type: TriggerCron, Cron: "*/5 * * * *", Timezone: "UTC"}, {Type: TriggerCron, Cron: "@daily"}},
		Targets:  models.AutomationTargets{Servers: []string{"srv1"}},
		Steps:    []models.AutomationStep{step(StepCommand, map[string]interface{}{"commands": []string{"cron"}})},
	})
	startup := env.create(&models.Automation{
		Name:     "startup",
		Enabled:  true,
		Triggers: []models.AutomationTrigger{{Type: TriggerEvent, Event: EventPanelStartup}},
		Targets:  models.AutomationTargets{Servers: []string{"srv1"}},
		Steps:    []models.AutomationStep{step(StepCommand, map[string]interface{}{"commands": []string{"hello"}})},
	})
	disabled := env.create(&models.Automation{
		Name:     "disabled",
		Triggers: []models.AutomationTrigger{{Type: TriggerEvent, Event: EventPanelStartup}, {Type: TriggerCron, Cron: "* * * * *"}},
		Targets:  models.AutomationTargets{Servers: []string{"srv1"}},
		Steps:    []models.AutomationStep{step(StepCommand, map[string]interface{}{"commands": []string{"never"}})},
	})

	require.NoError(t, env.engine.Start())
	assert.Equal(t, 2, env.engine.ScheduledJobs(cronA.ID))
	assert.Equal(t, 0, env.engine.ScheduledJobs(disabled.ID))

	var runs []*models.AutomationRun
	require.NoError(t, env.db.Where("automation_id = ?", startup.ID).Find(&runs).Error)
	require.Len(t, runs, 1)
	assert.Equal(t, "event:panel.startup", runs[0].Trigger)
	env.wait(runs[0].ID)
	require.NoError(t, env.db.Where("automation_id = ?", disabled.ID).Find(&runs).Error)
	assert.Empty(t, runs)

	next := env.engine.NextRun(cronA)
	require.NotNil(t, next)
	assert.Equal(t, testEpoch.Add(5*time.Minute), next.UTC())
	assert.Nil(t, env.engine.NextRun(disabled))

	env.engine.fireCron(cronA.ID)
	require.NoError(t, env.db.Where("automation_id = ?", cronA.ID).Find(&runs).Error)
	require.Len(t, runs, 1)
	assert.Equal(t, "cron", runs[0].Trigger)
	env.wait(runs[0].ID)

	cronA.Enabled = false
	require.NoError(t, env.db.Save(cronA).Error)
	require.NoError(t, env.engine.Reload(cronA.ID))
	assert.Equal(t, 0, env.engine.ScheduledJobs(cronA.ID))
	env.engine.fireCron(cronA.ID)
	require.NoError(t, env.db.Where("automation_id = ?", cronA.ID).Find(&runs).Error)
	assert.Len(t, runs, 1, "disabled automations do not run from cron")

	require.NoError(t, env.db.Delete(&models.Automation{}, disabled.ID).Error)
	require.NoError(t, env.engine.Reload(disabled.ID))
}

func TestRetention(t *testing.T) {
	env := newTestEnv(t, func(o *Options) { o.RunRetention = 2 })
	env.addServer("srv1", "survival", "minecraft-java", 0)
	a := env.create(&models.Automation{
		Name:    "retention",
		Targets: models.AutomationTargets{Servers: []string{"srv1"}},
		Steps:   []models.AutomationStep{step(StepWait, map[string]interface{}{"duration": "1s"})},
	})
	var last string
	for i := 0; i < 4; i++ {
		env.clock.Advance(time.Minute)
		last = env.run(a, RunRequest{}).ID
	}
	var runs []*models.AutomationRun
	require.NoError(t, env.db.Where("automation_id = ?", a.ID).Order("created_at").Find(&runs).Error)
	require.Len(t, runs, 2)
	assert.Equal(t, last, runs[1].ID)
	var stepCount int64
	require.NoError(t, env.db.Model(&models.AutomationRunStep{}).Count(&stepCount).Error)
	assert.Equal(t, int64(2), stepCount)

	require.NoError(t, DeleteAutomationRuns(env.db, a.ID))
	require.NoError(t, env.db.Model(&models.AutomationRunStep{}).Count(&stepCount).Error)
	assert.Equal(t, int64(0), stepCount)
}

func TestRemoveCancelsRuns(t *testing.T) {
	env := newTestEnv(t)
	env.addServer("srv1", "survival", "minecraft-java", 0)
	env.ctrl.block = make(chan struct{})
	a := env.create(&models.Automation{
		Name:    "remove",
		Targets: models.AutomationTargets{Servers: []string{"srv1"}},
		Steps:   []models.AutomationStep{step(StepCommand, map[string]interface{}{"commands": []string{"block"}})},
	})
	run, err := env.engine.Trigger(a, RunRequest{})
	require.NoError(t, err)
	waitEntered(t, env.ctrl.entered)
	env.engine.Remove(a.ID)
	assert.False(t, env.engine.IsRunning(a.ID))
	assert.Equal(t, models.AutomationStatusCancelled, env.detail(run.ID).Status)
}

func TestLogsAreBounded(t *testing.T) {
	env := newTestEnv(t)
	rec := &models.AutomationRunStep{RunID: "r", Status: models.AutomationStatusRunning}
	require.NoError(t, env.db.Create(rec).Error)
	for i := 0; i < 2000; i++ {
		env.engine.appendLog(rec, strings.Repeat("x", 100)+"\nnext")
	}
	assert.LessOrEqual(t, len(rec.Logs), maxStepLogBytes+20)
	assert.True(t, strings.HasSuffix(rec.Logs, "[log truncated]\n"))
	assert.NotContains(t, strings.TrimSuffix(rec.Logs, "\n"), "x\nnext")
}

func TestStartupTriggerDelay(t *testing.T) {
	env := newTestEnv(t, func(o *Options) { o.StartupEventDelay = 15 * time.Second })
	env.addServer("srv1", "survival", "minecraft-java", 0)
	a := env.create(&models.Automation{
		Name:     "startup",
		Enabled:  true,
		Triggers: []models.AutomationTrigger{{Type: TriggerEvent, Event: EventPanelStartup}},
		Targets:  models.AutomationTargets{Servers: []string{"srv1"}},
		Steps:    []models.AutomationStep{step(StepCommand, map[string]interface{}{"commands": []string{"hello"}})},
	})
	require.NoError(t, env.engine.Start())

	var runs []*models.AutomationRun
	require.Eventually(t, func() bool {
		runs = nil
		return env.db.Where("automation_id = ?", a.ID).Find(&runs).Error == nil && len(runs) == 1
	}, 10*time.Second, 10*time.Millisecond)
	detail := env.wait(runs[0].ID)
	assert.Equal(t, models.AutomationStatusSucceeded, detail.Status)
	require.NotNil(t, detail.StartedAt)
	assert.False(t, detail.StartedAt.Before(testEpoch.Add(15*time.Second)), "startup triggers wait for the delay")
}

func TestSchemaAndRunRequestValidation(t *testing.T) {
	s := GetSchema()
	assert.Len(t, s.StepTypes, 8)
	keys := map[string]bool{}
	for _, st := range s.StepTypes {
		keys[st.Key] = true
		assert.Equal(t, "object", st.Schema["type"], st.Key)
		assert.NotEmpty(t, st.Name, st.Key)
	}
	for _, k := range []string{StepCommand, StepBroadcast, StepWait, StepWaitUntil, StepPower, StepBackup, StepCondition, StepRunAutomation} {
		assert.True(t, keys[k], k)
	}
	assert.Equal(t, maxSteps, s.Limits.MaxSteps)
	data, err := json.Marshal(s)
	require.NoError(t, err)
	assert.Contains(t, string(data), `"commonStepSchema"`)

	for _, tc := range []struct {
		name    string
		servers []string
		vars    map[string]string
		ok      bool
	}{
		{"empty", nil, nil, true},
		{"valid", []string{"abc123"}, map[string]string{"minutes": "5"}, true},
		{"bad server id", []string{"../etc"}, nil, false},
		{"reserved variable", nil, map[string]string{"date": "x"}, false},
		{"dotted variable", nil, map[string]string{"server.name": "x"}, false},
		{"line break in value", nil, map[string]string{"msg": "a\nstop"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateRunRequest(tc.servers, tc.vars)
			if tc.ok {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}

	assert.True(t, IsRunID("0b7c1f5e-1a2b-4c3d-8e9f-0123456789ab"))
	assert.False(t, IsRunID("../../x"))
}

func TestNestedAutomationEnforcesParentOwner(t *testing.T) {
	env := newTestEnv(t)
	env.addServer("srv1", "allowed", "minecraft-java", 0)
	env.addServer("srv2", "restricted", "minecraft-java", 0)

	// User 2 (parent owner) cannot stop srv1 or view srv2, while User 1 (child owner/admin) has full access.
	env.perms.Deny(2, "srv1", scopes.ScopeServerStop)
	env.perms.Deny(2, "srv2", scopes.ScopeServerView)

	child := env.create(&models.Automation{
		Name:    "admin-child",
		OwnerID: 1,
		Targets: models.AutomationTargets{Servers: []string{"srv1", "srv2"}},
		Steps:   []models.AutomationStep{step(StepPower, map[string]interface{}{"action": "stop"})},
	})
	parent := env.create(&models.Automation{
		Name:    "user-parent",
		OwnerID: 2,
		Targets: models.AutomationTargets{Servers: []string{"srv1"}},
		Steps:   []models.AutomationStep{step(StepRunAutomation, map[string]interface{}{"automationId": child.ID, "target": "own"})},
	})

	// Scheduled run (TriggeredBy == nil) must still enforce user 2's permissions on the child run.
	d := env.run(parent, RunRequest{Trigger: "cron"})
	assert.Equal(t, models.AutomationStatusFailed, d.Status)
	assert.Empty(t, env.ctrl.callsOf("power"), "child automation must not execute with only child owner's permissions")
}

func TestDBPermissionsBlocksSuspendedOrNonLoginUser(t *testing.T) {
	env := newTestEnv(t)
	require.NoError(t, env.db.AutoMigrate(&models.User{}, &models.Permissions{}, &models.UserSecurity{}))

	u := &models.User{Username: "alice", Email: "alice@example.com", HashedPassword: "x"}
	require.NoError(t, env.db.Create(u).Error)
	require.NoError(t, env.db.Create(&models.Permissions{UserId: &u.ID, Scopes: []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeAdmin}}).Error)

	p := &DBPermissions{DB: env.db}
	ok, err := p.HasServerScope(u.ID, "srv1", scopes.ScopeServerStop)
	require.NoError(t, err)
	assert.True(t, ok)

	// Suspended user is blocked
	require.NoError(t, env.db.Create(&models.UserSecurity{UserId: u.ID, Status: models.UserStatusSuspended}).Error)
	ok, err = p.HasServerScope(u.ID, "srv1", scopes.ScopeServerStop)
	require.NoError(t, err)
	assert.False(t, ok)

	// Active again, but login scope removed -> blocked
	require.NoError(t, env.db.Model(&models.UserSecurity{}).Where("user_id = ?", u.ID).Update("status", models.UserStatusActive).Error)
	require.NoError(t, env.db.Where("user_id = ?", u.ID).Delete(&models.Permissions{}).Error)
	srvId := "srv1"
	require.NoError(t, env.db.Create(&models.Permissions{UserId: &u.ID, ServerIdentifier: &srvId, Scopes: []*scopes.Scope{scopes.ScopeServerStop}}).Error)
	ok, err = p.HasServerScope(u.ID, "srv1", scopes.ScopeServerStop)
	require.NoError(t, err)
	assert.False(t, ok)
}
