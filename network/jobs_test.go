package network_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testAction plans one step per server in the request and runs fn for each.
type testAction struct {
	name       string
	sequential bool
	run        func(ctx context.Context, run *network.StepRun) (json.RawMessage, error)
	undo       func(run *network.StepRun, undo json.RawMessage) error
}

type testRequest struct {
	Servers []string `json:"servers"`
	Skip    []string `json:"skip"`
}

func (a *testAction) Name() string { return a.name }

func (a *testAction) Plan(_ context.Context, _ *network.Env, raw json.RawMessage) (*network.Plan, error) {
	var req testRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	p := &network.Plan{Sequential: a.sequential}
	for _, s := range req.Servers {
		skip := false
		for _, k := range req.Skip {
			skip = skip || k == s
		}
		p.Steps = append(p.Steps, network.PlanStep{ServerID: s, Name: "step " + s, Skip: skip})
	}
	return p, nil
}

func (a *testAction) RunStep(ctx context.Context, _ *network.Env, run *network.StepRun) (json.RawMessage, error) {
	return a.run(ctx, run)
}

func (a *testAction) UndoStep(_ context.Context, _ *network.Env, run *network.StepRun, undo json.RawMessage) error {
	if a.undo == nil {
		return nil
	}
	return a.undo(run, undo)
}

func req(servers ...string) json.RawMessage {
	b, _ := json.Marshal(testRequest{Servers: servers})
	return b
}

func newRunner(t *testing.T, concurrency int) *network.Runner {
	env := networktest.NewEnv(t)
	return network.NewRunner(env.Env, func() int { return concurrency })
}

func startAndWait(t *testing.T, r *network.Runner, action string, body json.RawMessage) *network.JobView {
	t.Helper()
	job, err := r.Start(context.Background(), action, body, "", 1, "")
	require.NoError(t, err)
	r.Wait()
	v, err := r.View(job.ID, true)
	require.NoError(t, err)
	return v
}

func stepStatuses(v *network.JobView) map[string]string {
	out := map[string]string{}
	for _, s := range v.Steps {
		out[s.ServerID] = s.Status
	}
	return out
}

func TestRunnerSuccessPartialAndFailed(t *testing.T) {
	network.RegisterAction(&testAction{name: "t-mixed", run: func(_ context.Context, run *network.StepRun) (json.RawMessage, error) {
		run.Logf("working on %s", run.Step.ServerID)
		if run.Step.ServerID == "bad" {
			return nil, errors.New("boom")
		}
		return nil, nil
	}})
	r := newRunner(t, 4)

	v := startAndWait(t, r, "t-mixed", req("a", "b"))
	assert.Equal(t, network.StatusSuccess, v.Status)
	assert.Equal(t, 2, v.Total)
	assert.Equal(t, 2, v.Done)
	assert.Contains(t, v.Steps[0].Log, "working on a")
	assert.Equal(t, "t-mixed on 2 server(s)", v.Summary)

	v = startAndWait(t, r, "t-mixed", req("a", "bad"))
	assert.Equal(t, network.StatusPartial, v.Status)
	assert.Equal(t, 1, v.Failed)
	assert.Equal(t, "boom", v.Steps[1].Message)

	v = startAndWait(t, r, "t-mixed", req("bad"))
	assert.Equal(t, network.StatusFailed, v.Status)

	list, err := r.List(10, false)
	require.NoError(t, err)
	require.Len(t, list, 3)
	assert.Empty(t, list[0].Steps[0].Log, "lists carry no logs")
	active, err := r.List(10, true)
	require.NoError(t, err)
	assert.Empty(t, active)
}

func TestRunnerSkippedSteps(t *testing.T) {
	var calls atomic.Int32
	network.RegisterAction(&testAction{name: "t-skip", run: func(context.Context, *network.StepRun) (json.RawMessage, error) {
		calls.Add(1)
		return nil, nil
	}})
	r := newRunner(t, 2)
	body, _ := json.Marshal(testRequest{Servers: []string{"a", "b"}, Skip: []string{"b"}})
	v := startAndWait(t, r, "t-skip", body)
	assert.Equal(t, int32(1), calls.Load())
	assert.Equal(t, network.StatusSuccess, v.Status)
	assert.Equal(t, 1, v.Total)
	assert.Equal(t, map[string]string{"a": network.StatusSuccess, "b": network.StatusSkipped}, stepStatuses(v))
}

func TestRunnerSequentialStopsAtFailure(t *testing.T) {
	var order []string
	var mu sync.Mutex
	network.RegisterAction(&testAction{name: "t-seq", sequential: true, run: func(_ context.Context, run *network.StepRun) (json.RawMessage, error) {
		mu.Lock()
		order = append(order, run.Step.ServerID)
		mu.Unlock()
		if run.Step.ServerID == "b" {
			return nil, errors.New("stop here")
		}
		return nil, nil
	}})
	r := newRunner(t, 8)
	v := startAndWait(t, r, "t-seq", req("a", "b", "c"))
	assert.Equal(t, []string{"a", "b"}, order)
	assert.Equal(t, network.StatusPartial, v.Status)
	assert.Equal(t, map[string]string{"a": network.StatusSuccess, "b": network.StatusFailed, "c": network.StatusSkipped}, stepStatuses(v))
}

func TestRunnerConcurrencyLimitAndServerLock(t *testing.T) {
	var cur, peak atomic.Int32
	perServer := map[string]*atomic.Int32{"x": {}, "y": {}}
	var bad atomic.Bool
	network.RegisterAction(&testAction{name: "t-conc", run: func(_ context.Context, run *network.StepRun) (json.RawMessage, error) {
		n := cur.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		if c := perServer[run.Step.ServerID]; c != nil {
			if c.Add(1) > 1 {
				bad.Store(true)
			}
			defer c.Add(-1)
		}
		time.Sleep(20 * time.Millisecond)
		cur.Add(-1)
		return nil, nil
	}})
	r := newRunner(t, 2)
	v := startAndWait(t, r, "t-conc", req("a", "b", "c", "d", "e"))
	assert.Equal(t, network.StatusSuccess, v.Status)
	assert.LessOrEqual(t, peak.Load(), int32(2))
	assert.Equal(t, int32(2), peak.Load())

	// the same server never runs two steps at once, even across jobs
	r2 := newRunner(t, 4)
	_, err := r2.Start(context.Background(), "t-conc", req("x", "y", "x"), "", 1, "")
	require.NoError(t, err)
	_, err = r2.Start(context.Background(), "t-conc", req("x", "y"), "", 1, "")
	require.NoError(t, err)
	r2.Wait()
	assert.False(t, bad.Load(), "two steps ran on one server at once")
}

func TestRunnerPanicBecomesFailure(t *testing.T) {
	network.RegisterAction(&testAction{name: "t-panic", run: func(context.Context, *network.StepRun) (json.RawMessage, error) {
		var m map[string]int
		m["x"] = 1
		return nil, nil
	}})
	r := newRunner(t, 1)
	v := startAndWait(t, r, "t-panic", req("a"))
	assert.Equal(t, network.StatusFailed, v.Status)
	assert.Contains(t, v.Steps[0].Message, "internal error")
}

func TestRunnerCancel(t *testing.T) {
	started := make(chan struct{}, 10)
	network.RegisterAction(&testAction{name: "t-cancel", run: func(ctx context.Context, run *network.StepRun) (json.RawMessage, error) {
		started <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	r := newRunner(t, 1)
	job, err := r.Start(context.Background(), "t-cancel", req("a", "b", "c"), "", 1, "")
	require.NoError(t, err)
	<-started
	assert.True(t, r.Running(job.ID))
	require.NoError(t, r.Cancel(job.ID))
	r.Wait()
	assert.False(t, r.Running(job.ID))
	assert.ErrorIs(t, r.Cancel(job.ID), network.ErrJobNotRunning)

	v, err := r.View(job.ID, false)
	require.NoError(t, err)
	assert.Equal(t, network.StatusCancelled, v.Status)
	for _, s := range v.Steps {
		assert.Equal(t, network.StatusCancelled, s.Status, s.ServerID)
	}
	assert.Equal(t, 0, v.Failed)
}

func TestRunnerPlanHash(t *testing.T) {
	network.RegisterAction(&testAction{name: "t-hash", run: func(context.Context, *network.StepRun) (json.RawMessage, error) { return nil, nil }})
	r := newRunner(t, 1)
	plan, err := network.PlanFor(context.Background(), r.Env, "t-hash", req("a"))
	require.NoError(t, err)
	assert.Len(t, plan.Hash, 32)

	_, err = r.Start(context.Background(), "t-hash", req("a", "b"), plan.Hash, 1, "")
	assert.ErrorIs(t, err, network.ErrPlanChanged)

	job, err := r.Start(context.Background(), "t-hash", req("a"), plan.Hash, 7, "my summary")
	require.NoError(t, err)
	r.Wait()
	assert.Equal(t, uint(7), job.CreatedBy)
	v, _ := r.View(job.ID, false)
	assert.Equal(t, "my summary", v.Summary)

	_, err = r.Start(context.Background(), "no-such-action", req("a"), "", 1, "")
	assert.ErrorIs(t, err, network.ErrUnknownAction)
}

func TestRunnerRollback(t *testing.T) {
	var undone []string
	var mu sync.Mutex
	network.RegisterAction(&testAction{name: "t-undo", sequential: true,
		run: func(_ context.Context, run *network.StepRun) (json.RawMessage, error) {
			if run.Step.ServerID == "noundo" {
				return nil, nil
			}
			return json.RawMessage(`{"was":"` + run.Step.ServerID + `"}`), nil
		},
		undo: func(run *network.StepRun, undo json.RawMessage) error {
			var u struct{ Was string }
			if err := json.Unmarshal(undo, &u); err != nil {
				return err
			}
			if u.Was == "stuck" {
				return errors.New("cannot undo")
			}
			mu.Lock()
			undone = append(undone, run.Step.ServerID+"="+u.Was)
			mu.Unlock()
			return nil
		}})
	r := newRunner(t, 1)
	v := startAndWait(t, r, "t-undo", req("a", "noundo", "stuck", "b"))
	assert.Equal(t, network.StatusSuccess, v.Status)
	canUndo := map[string]bool{}
	for _, s := range v.Steps {
		canUndo[s.ServerID] = s.CanUndo
	}
	assert.Equal(t, map[string]bool{"a": true, "noundo": false, "stuck": true, "b": true}, canUndo)

	v, err := r.Rollback(context.Background(), v.ID, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"b=b", "a=a"}, undone, "newest first")
	st := stepStatuses(v)
	assert.Equal(t, network.StatusRolledBack, st["a"])
	assert.Equal(t, network.StatusRolledBack, st["b"])
	assert.Equal(t, network.StatusSuccess, st["stuck"])
	for _, s := range v.Steps {
		if s.ServerID == "stuck" {
			assert.Contains(t, s.Message, "rollback failed")
			assert.True(t, s.CanUndo)
			assert.Contains(t, s.Log, "--- rollback")
		}
	}

	// only the stuck step is left, and it still fails
	_, err = r.Rollback(context.Background(), v.ID, nil)
	require.NoError(t, err)
	assert.Len(t, undone, 2)

	_, err = r.Rollback(context.Background(), 9999, nil)
	assert.ErrorIs(t, err, network.ErrJobNotFound)
}

func TestRunnerRollbackSelectedStepsAndNothingToUndo(t *testing.T) {
	network.RegisterAction(&testAction{name: "t-undo2",
		run: func(context.Context, *network.StepRun) (json.RawMessage, error) { return json.RawMessage(`{}`), nil }})
	r := newRunner(t, 2)
	v := startAndWait(t, r, "t-undo2", req("a", "b"))
	v2, err := r.Rollback(context.Background(), v.ID, []uint{v.Steps[1].ID})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"a": network.StatusSuccess, "b": network.StatusRolledBack}, stepStatuses(v2))

	network.RegisterAction(&testAction{name: "t-noundo",
		run: func(context.Context, *network.StepRun) (json.RawMessage, error) { return nil, nil }})
	v = startAndWait(t, r, "t-noundo", req("a"))
	_, err = r.Rollback(context.Background(), v.ID, nil)
	assert.ErrorIs(t, err, network.ErrNothingToUndo)
}

func TestRunnerMarkInterrupted(t *testing.T) {
	env := networktest.NewEnv(t)
	job := &models.NetworkJob{Action: "x", Status: network.StatusRunning, RawRequest: "{}"}
	require.NoError(t, env.DB.Create(job).Error)
	require.NoError(t, env.DB.Create(&models.NetworkJobStep{JobID: job.ID, ServerID: "a", Status: network.StatusRunning}).Error)
	require.NoError(t, env.DB.Create(&models.NetworkJobStep{JobID: job.ID, ServerID: "b", Status: network.StatusSuccess}).Error)

	r := network.NewRunner(env.Env, nil)
	require.NoError(t, r.MarkInterrupted())
	v, err := r.View(job.ID, false)
	require.NoError(t, err)
	assert.Equal(t, network.StatusInterrupted, v.Status)
	assert.NotNil(t, v.FinishedAt)
	assert.Equal(t, map[string]string{"a": network.StatusInterrupted, "b": network.StatusSuccess}, stepStatuses(v))
	assert.Equal(t, 1, v.Failed)
}

func TestRunnerStepLogIsCapped(t *testing.T) {
	network.RegisterAction(&testAction{name: "t-log", run: func(_ context.Context, run *network.StepRun) (json.RawMessage, error) {
		for i := 0; i < 5000; i++ {
			run.Logf("line %d with some padding to make it longer than usual", i)
		}
		return nil, nil
	}})
	r := newRunner(t, 1)
	v := startAndWait(t, r, "t-log", req("a"))
	assert.LessOrEqual(t, len(v.Steps[0].Log), 60*1024)
	assert.Contains(t, v.Steps[0].Log, "line 0 ")
}
