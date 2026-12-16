package network

import (
	"context"
	"encoding/json"
	"fmt"
)

// Step kinds: plan steps of access-apply, spin-up, teardown and power carry Data {"kind": k, "spec": {...}}.
// RunStep and UndoStep dispatch on the kind, so the same step (a servers.yml patch, a proxy registration) works
// in every action. Step data is decoded through JSON because a job's plan comes back from the database as maps.

const (
	kindGuard      = "guard"
	kindLuckPerms  = "luckperms"
	kindCreate     = "create"
	kindInstall    = "install"
	kindFiles      = "files"
	kindForwarding = "forwarding"
	kindStart      = "start"
	kindRegister   = "register"
	kindGroups     = "groups"
	kindTeardown   = "teardown"
	kindPower      = "power"
)

type stepKind struct {
	run  func(ctx context.Context, env *Env, run *StepRun, spec json.RawMessage) (any, error)
	undo func(ctx context.Context, env *Env, run *StepRun, undo json.RawMessage) error
}

func typedKind[S any, U any](run func(context.Context, *Env, *StepRun, S) (any, error), undo func(context.Context, *Env, *StepRun, U) error) stepKind {
	k := stepKind{run: func(ctx context.Context, env *Env, r *StepRun, raw json.RawMessage) (any, error) {
		var s S
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &s); err != nil {
				return nil, fmt.Errorf("invalid step data: %w", err)
			}
		}
		return run(ctx, env, r, s)
	}}
	if undo != nil {
		k.undo = func(ctx context.Context, env *Env, r *StepRun, raw json.RawMessage) error {
			var u U
			if err := json.Unmarshal(raw, &u); err != nil {
				return fmt.Errorf("invalid undo data: %w", err)
			}
			return undo(ctx, env, r, u)
		}
	}
	return k
}

var stepKinds map[string]stepKind

func init() {
	stepKinds = map[string]stepKind{
		kindGuard: typedKind(runGuardStep, undoFile),
		kindLuckPerms: typedKind(runLuckPermsStep, func(ctx context.Context, env *Env, run *StepRun, u luckPermsStep) error {
			for _, c := range u.Commands {
				if err := runLogged(ctx, env, run, run.Step.ServerID, c, "", ""); err != nil {
					return err
				}
			}
			return nil
		}),
		kindCreate:     typedKind(runCreateStep, undoCreateStep),
		kindInstall:    typedKind[installStep, struct{}](runInstallStep, nil),
		kindFiles:      typedKind[filesStep, struct{}](runFilesStep, nil),
		kindForwarding: typedKind[forwardingStep, struct{}](runForwardingStep, nil),
		kindStart:      typedKind[startStep, struct{}](runStartStep, nil),
		kindRegister:   typedKind(runRegisterStep, undoRegisterStep),
		kindGroups:     typedKind(runGroupsStep, undoGroupsStep),
		kindTeardown:   typedKind[teardownStep, struct{}](runTeardownStep, nil),
		kindPower:      typedKind[powerStep, struct{}](runPowerStep, nil),
	}
}

type kindUndo struct {
	Kind string          `json:"kind"`
	Data json.RawMessage `json:"data"`
}

func stepData(step PlanStep) (string, json.RawMessage, error) {
	kind, _ := step.Data["kind"].(string)
	if kind == "" {
		return "", nil, fmt.Errorf("step %q has no kind", step.Name)
	}
	raw, err := json.Marshal(step.Data["spec"])
	if err != nil {
		return "", nil, err
	}
	return kind, raw, nil
}

func runKindStep(ctx context.Context, env *Env, run *StepRun) (json.RawMessage, error) {
	kind, raw, err := stepData(run.Step)
	if err != nil {
		return nil, err
	}
	k, ok := stepKinds[kind]
	if !ok {
		return nil, fmt.Errorf("unknown step kind %q", kind)
	}
	defer timed(run)()
	undo, runErr := k.run(ctx, env, run, raw)
	if undo == nil || k.undo == nil {
		return nil, runErr
	}
	data, err := json.Marshal(undo)
	if err != nil {
		return nil, err
	}
	out, err := json.Marshal(kindUndo{Kind: kind, Data: data})
	if err != nil {
		return nil, err
	}
	// a failed step keeps its undo data in the log only; the runner stores undo of successful steps
	return out, runErr
}

func undoKindStep(ctx context.Context, env *Env, run *StepRun, raw json.RawMessage) error {
	var u kindUndo
	if err := json.Unmarshal(raw, &u); err != nil {
		return err
	}
	k, ok := stepKinds[u.Kind]
	if !ok || k.undo == nil {
		return fmt.Errorf("step kind %q cannot be undone", u.Kind)
	}
	return k.undo(ctx, env, run, u.Data)
}
