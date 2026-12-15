package automations

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"

	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/models"
)

const maxStepLogBytes = 32 * 1024

// execute runs every target of a run, sequentially or in parallel.
func (e *Engine) execute(st *runState) {
	if st.ctx.Err() != nil {
		return
	}
	now := e.clock.Now()
	st.run.Status = models.AutomationStatusRunning
	st.run.StartedAt = &now
	e.saveRun(st.run)

	if st.automation.Options.TargetMode != "parallel" {
		for _, ts := range st.targets {
			if st.ctx.Err() != nil {
				return
			}
			e.runTarget(st, ts)
		}
		return
	}

	limit := st.automation.Options.MaxParallel
	if limit <= 0 || limit > len(st.targets) {
		limit = len(st.targets)
	}
	if limit == 0 {
		return
	}
	slots := make(chan struct{}, limit)
	wg := sync.WaitGroup{}
	for _, ts := range st.targets {
		select {
		case slots <- struct{}{}:
		case <-st.ctx.Done():
			wg.Wait()
			return
		}
		wg.Add(1)
		go func(ts *targetState) {
			defer wg.Done()
			defer func() { <-slots }()
			e.runTarget(st, ts)
		}(ts)
	}
	wg.Wait()
}

// runTarget runs the steps of a run against one server.
func (e *Engine) runTarget(st *runState, ts *targetState) {
	if ts.denied != "" {
		return
	}
	steps := st.automation.Steps
	vars := mergeVariables(st.vars, targetVariables(ts.target))

	skipNext := 0
	skipRemaining := false
	for i := range steps {
		step := &steps[i]
		rec := ts.steps[i]
		if st.ctx.Err() != nil {
			return
		}
		if skipRemaining || skipNext > 0 {
			if skipNext > 0 {
				skipNext--
			}
			e.finishStep(rec, models.AutomationStatusSkipped, "skipped by condition")
			continue
		}

		outcome, err := e.runStep(st, ts, step, rec, vars)
		if err == nil {
			e.finishStep(rec, models.AutomationStatusSucceeded, "")
			skipRemaining = outcome.SkipRemaining
			skipNext = outcome.SkipNext
			continue
		}

		if st.ctx.Err() != nil {
			//the run was cancelled or stopped while this step ran, end() records the final state
			return
		}

		e.finishStep(rec, models.AutomationStatusFailed, errorText(err))
		switch step.OnError {
		case OnErrorContinue:
			rec.Continued = true
			e.saveStep(rec)
			continue
		case OnErrorAbortRun:
			ts.failed = true
			e.skipRest(ts, i+1, "aborted: step "+stepLabel(i, step)+" failed")
			st.cancel(errAbortRun)
			return
		default:
			ts.failed = true
			e.skipRest(ts, i+1, "aborted: step "+stepLabel(i, step)+" failed")
			return
		}
	}
}

func stepLabel(i int, s *models.AutomationStep) string {
	if s.Name != "" {
		return fmt.Sprintf("%d (%s)", i+1, s.Name)
	}
	return fmt.Sprintf("%d (%s)", i+1, s.Type)
}

func (e *Engine) skipRest(ts *targetState, from int, reason string) {
	for _, rec := range ts.steps[from:] {
		if rec.Status == models.AutomationStatusPending {
			e.finishStep(rec, models.AutomationStatusSkipped, reason)
		}
	}
}

func errorText(err error) string {
	msg := err.Error()
	if errors.Is(err, ErrStepTimeout) && !strings.Contains(msg, ErrStepTimeout.Error()) {
		msg += ": " + ErrStepTimeout.Error()
	}
	if len(msg) > 1000 {
		msg = msg[:1000]
	}
	return msg
}

// runStep executes one step with its timeout and records its start.
func (e *Engine) runStep(st *runState, ts *targetState, step *models.AutomationStep, rec *models.AutomationRunStep, vars map[string]string) (outcome StepOutcome, err error) {
	start := e.clock.Now()
	rec.Status = models.AutomationStatusRunning
	rec.StartedAt = &start
	e.saveStep(rec)

	t := GetStepType(step.Type)
	if t == nil {
		return StepOutcome{}, fmt.Errorf("unknown step type %q", step.Type)
	}

	ctx := st.ctx
	sc := &StepContext{Engine: e, Target: ts.target, Step: step, run: st, Vars: mergeVariables(vars, timeVariables(start))}
	if timeout := stepTimeout(step); timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeoutCause(ctx, timeout, ErrStepTimeout)
		defer cancel()
		sc.deadline = start.Add(timeout)
	}
	sc.Ctx = ctx
	sc.logf = func(format string, args ...interface{}) {
		e.appendLog(rec, fmt.Sprintf(format, args...))
	}

	defer func() {
		if r := recover(); r != nil {
			logging.Error.Printf("automation step panicked: %v\n%s", r, debug.Stack())
			err = fmt.Errorf("internal error: %v", r)
		}
	}()

	outcome, err = t.execute(sc, step.Params)
	if err == nil && ctx.Err() != nil && st.ctx.Err() == nil {
		//the step ignored its context but ran out of time
		err = context.Cause(ctx)
	}
	if err != nil && errors.Is(err, context.DeadlineExceeded) {
		err = ErrStepTimeout
	}
	return outcome, err
}

func (e *Engine) finishStep(rec *models.AutomationRunStep, status, msg string) {
	now := e.clock.Now()
	rec.Status = status
	if msg != "" {
		rec.Error = msg
	}
	if rec.StartedAt != nil {
		rec.FinishedAt = &now
	}
	e.saveStep(rec)
}

func (e *Engine) appendLog(rec *models.AutomationRunStep, line string) {
	line = strings.ReplaceAll(sanitizeValue(line), "\n", " ")
	entry := e.clock.Now().Format("15:04:05") + " " + line + "\n"
	e.writeMu.Lock()
	if len(rec.Logs)+len(entry) > maxStepLogBytes {
		if !strings.HasSuffix(rec.Logs, "[log truncated]\n") {
			rec.Logs += "[log truncated]\n"
		}
	} else {
		rec.Logs += entry
	}
	e.writeMu.Unlock()
	e.saveStep(rec)
}
