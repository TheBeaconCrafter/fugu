package network

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Power: start, stop, restart or kill many servers, optionally one after another with a delay, and restarts
// that wait until a server is empty.

// PowerRequest is the request of the power action.
type PowerRequest struct {
	Selector
	// Action is start, stop, restart or kill.
	Action string `json:"action"`
	// WhenEmpty waits (restart and stop) until the server has no players, at most WhenEmptyMinutes (default 60).
	WhenEmpty        bool `json:"whenEmpty,omitempty"`
	WhenEmptyMinutes int  `json:"whenEmptyMinutes,omitempty"`
	// Sequential runs one server after another; DelaySeconds waits between them.
	Sequential   bool `json:"sequential,omitempty"`
	DelaySeconds int  `json:"delaySeconds,omitempty"`
	// Wait waits after start/restart until the server answers (default true when sequential).
	Wait *bool `json:"wait,omitempty"`
}

type powerStep struct {
	Action           string `json:"action"`
	WhenEmpty        bool   `json:"whenEmpty,omitempty"`
	WhenEmptyMinutes int    `json:"whenEmptyMinutes,omitempty"`
	Wait             bool   `json:"wait,omitempty"`
	DelaySeconds     int    `json:"delaySeconds,omitempty"`
}

type power struct{}

func (power) Name() string { return "power" }

func (power) Plan(ctx context.Context, env *Env, raw json.RawMessage) (*Plan, error) {
	var req PowerRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, Invalid("invalid request: %s", err.Error())
	}
	switch req.Action {
	case "start", "stop", "restart", "kill":
	default:
		return nil, Invalid("action must be start, stop, restart or kill")
	}
	if req.WhenEmpty && req.Action != "restart" && req.Action != "stop" {
		return nil, Invalid("whenEmpty works with restart and stop")
	}
	if req.DelaySeconds < 0 || req.DelaySeconds > 3600 {
		return nil, Invalid("delaySeconds must be between 0 and 3600")
	}
	if req.WhenEmptyMinutes == 0 {
		req.WhenEmptyMinutes = 60
	}
	if req.WhenEmptyMinutes < 1 || req.WhenEmptyMinutes > 24*60 {
		return nil, Invalid("whenEmptyMinutes must be between 1 and 1440")
	}
	wait := req.Sequential
	if req.Wait != nil {
		wait = *req.Wait
	}
	inv, err := BuildInventory(ctx, env)
	if err != nil {
		return nil, err
	}
	groups, err := groupSpecsOf(env, inv)
	if err != nil {
		return nil, err
	}
	ids, missing := req.Selector.Resolve(inv.Members, groups)
	if len(missing) > 0 {
		return nil, Invalid("unknown servers or groups: %s", strings.Join(missing, ", "))
	}
	if len(ids) == 0 {
		return nil, Invalid("the selector picks no server")
	}
	plan := &Plan{Sequential: req.Sequential}
	for i, id := range ids {
		m := inv.Member(id)
		spec := powerStep{Action: req.Action, WhenEmpty: req.WhenEmpty, WhenEmptyMinutes: req.WhenEmptyMinutes,
			Wait: wait && (req.Action == "start" || req.Action == "restart")}
		if req.Sequential && i < len(ids)-1 {
			spec.DelaySeconds = req.DelaySeconds
		}
		step := PlanStep{ServerID: id, Name: req.Action + " " + m.Name, Changes: []Change{{Kind: "power", Summary: req.Action}}}
		running, err := env.Servers.Running(ctx, id)
		if err == nil {
			switch {
			case req.Action == "start" && running:
				step.Skip, step.Notes = true, []string{"already running"}
			case (req.Action == "stop" || req.Action == "kill") && !running:
				step.Skip, step.Notes = true, []string{"already stopped"}
			}
		}
		if spec.WhenEmpty {
			step.Notes = append(step.Notes, fmt.Sprintf("waits until no player is online (max %d min)", spec.WhenEmptyMinutes))
		}
		if spec.Wait {
			step.Notes = append(step.Notes, "waits until the server answers")
		}
		if spec.DelaySeconds > 0 {
			step.Notes = append(step.Notes, fmt.Sprintf("then waits %d s", spec.DelaySeconds))
		}
		step.Data = kindData(kindPower, spec)
		plan.Steps = append(plan.Steps, step)
	}
	return plan, nil
}

func (power) RunStep(ctx context.Context, env *Env, run *StepRun) (json.RawMessage, error) {
	return runKindStep(ctx, env, run)
}

func (power) UndoStep(context.Context, *Env, *StepRun, json.RawMessage) error {
	return errors.New("power actions cannot be undone")
}

func runPowerStep(ctx context.Context, env *Env, run *StepRun, s powerStep) (any, error) {
	id := run.Step.ServerID
	if s.WhenEmpty {
		if err := waitEmpty(ctx, env, run, id, time.Duration(s.WhenEmptyMinutes)*time.Minute); err != nil {
			return nil, err
		}
	}
	var err error
	switch s.Action {
	case "stop":
		err = stopIfRunning(ctx, env, run, id)
	case "restart":
		err = restartServer(ctx, env, run, id)
	default:
		err = env.Servers.Power(ctx, id, s.Action)
	}
	if err != nil {
		return nil, err
	}
	run.Logf("%s sent", s.Action)
	if s.Wait {
		q, err := waitQuery(ctx, env, id, queryTimeout)
		if err != nil {
			return nil, err
		}
		run.Logf("answering (%d/%d players)", q.Players, q.MaxPlayers)
	}
	if s.DelaySeconds > 0 {
		run.Logf("waiting %d s", s.DelaySeconds)
		if err := sleep(ctx, time.Duration(s.DelaySeconds)*time.Second); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

func init() {
	RegisterAction(power{})
}
