package network

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"time"
)

// ActionConfigApply writes a config set (or an inline spec) to its servers.
const ActionConfigApply = "config-apply"

// Restart policies of config-apply.
const (
	RestartNone    = "none"
	RestartRestart = "restart"
)

// ConfigApplyRequest is the request of the config-apply action.
type ConfigApplyRequest struct {
	// ConfigSet is a config set id or name.
	ConfigSet string `json:"configSet,omitempty"`
	// Spec is an inline config set, used when ConfigSet is empty.
	Spec *ConfigSetSpec `json:"spec,omitempty"`
	// Selector overrides the config set's selector.
	Selector *Selector `json:"selector,omitempty"`
	// Restart is none (default) or restart (restart running servers after writing).
	Restart string `json:"restart,omitempty"`
}

// PreviousDir is where steps keep the files they replace.
const PreviousDir = ".fugu/previous"

type configApplyAction struct{}

func init() {
	RegisterAction(configApplyAction{})
}

func (configApplyAction) Name() string { return ActionConfigApply }

func (configApplyAction) spec(env *Env, req *ConfigApplyRequest) (ConfigSetSpec, error) {
	var spec ConfigSetSpec
	switch {
	case req.ConfigSet != "":
		v, err := GetConfigSet(env.DB, req.ConfigSet)
		if err != nil {
			return spec, err
		}
		spec = v.ConfigSetSpec
	case req.Spec != nil:
		spec = *req.Spec
		if err := ValidateConfigFiles(spec.Files); err != nil {
			return spec, err
		}
		if len(spec.Files) == 0 {
			return spec, Invalid("the config set has no files")
		}
	default:
		return spec, Invalid("give configSet or spec")
	}
	if req.Selector != nil {
		spec.Selector = *req.Selector
	}
	return spec, nil
}

func parseConfigApply(raw json.RawMessage) (*ConfigApplyRequest, error) {
	req := &ConfigApplyRequest{}
	if err := json.Unmarshal(raw, req); err != nil {
		return nil, Invalid("invalid request: %s", err)
	}
	switch req.Restart {
	case "", RestartNone, RestartRestart:
	default:
		return nil, Invalid("restart must be none or restart")
	}
	return req, nil
}

// configStepFile is what a plan step remembers about a file.
type configStepFile struct {
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
	Hash   string `json:"hash"`
}

func (a configApplyAction) Plan(ctx context.Context, env *Env, raw json.RawMessage) (*Plan, error) {
	req, err := parseConfigApply(raw)
	if err != nil {
		return nil, err
	}
	spec, err := a.spec(env, req)
	if err != nil {
		return nil, err
	}
	inv, err := BuildInventory(ctx, env)
	if err != nil {
		return nil, err
	}
	return planConfigApply(ctx, env, inv, spec, req.Restart)
}

func planConfigApply(ctx context.Context, env *Env, inv *Inventory, spec ConfigSetSpec, restart string) (*Plan, error) {
	targets, warnings := resolveConfigTargets(inv, spec.Selector)
	if len(targets) == 0 {
		warnings = append(warnings, "the selector matches no server")
	}
	plan := &Plan{Steps: []PlanStep{}, Warnings: warnings}
	for _, m := range targets {
		data := NewTemplateData(m, inv.Groups, spec.Vars, serverVarsFor(spec.ServerVars, m))
		r := NewRenderer(data, DBSecrets(env.DB))
		step := PlanStep{ServerID: m.ServerID, Name: "configure " + m.Name, Changes: []Change{}}
		var files []configStepFile
		failed := false
		for _, f := range spec.Files {
			res := RenderConfigFile(ctx, env, m.ServerID, f, r)
			if res.Error != "" {
				step.Notes = append(step.Notes, fmt.Sprintf("%s: %s", f.Path, res.Error))
				plan.Warnings = append(plan.Warnings, fmt.Sprintf("%s %s: %s", m.Name, f.Path, res.Error))
				failed = true
				continue
			}
			if !res.Changed {
				continue
			}
			summary := "update " + f.Path
			if !res.Exists {
				summary = "create " + f.Path
			}
			step.Changes = append(step.Changes, Change{Kind: "file", Path: f.Path, Summary: summary, Before: res.Before, After: res.After, Truncated: res.Truncated})
			files = append(files, configStepFile{Path: f.Path, Exists: res.Exists, Hash: hashBytes(res.beforeRaw)})
		}
		if failed {
			step.Skip = true
			step.Notes = append(step.Notes, "not applied: fix the errors above")
		} else if len(files) == 0 {
			step.Skip = true
			step.Notes = append(step.Notes, "already up to date")
		} else {
			if restart == RestartRestart {
				step.Notes = append(step.Notes, "restarts the server if it is running")
			}
			step.Data = map[string]any{"files": files, "template": data, "restart": restart == RestartRestart}
		}
		plan.Steps = append(plan.Steps, step)
	}
	return plan, nil
}

type configStepData struct {
	Files    []configStepFile `json:"files"`
	Template TemplateData     `json:"template"`
	Restart  bool             `json:"restart"`
}

// configUndo records what a step replaced.
type configUndo struct {
	Files []configUndoFile `json:"files"`
	// Restarted is set when the step restarted the server.
	Restarted bool `json:"restarted,omitempty"`
}

type configUndoFile struct {
	Path string `json:"path"`
	// Backup is the copy of the replaced file; empty when the step created the file.
	Backup    string `json:"backup,omitempty"`
	Created   bool   `json:"created,omitempty"`
	AfterHash string `json:"afterHash"`
}

func stepData(step PlanStep, out any) error {
	raw, err := json.Marshal(step.Data)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

// previousPath is where a replaced file is kept.
func previousPath(jobID uint, ts time.Time, file string) string {
	return path.Join(PreviousDir, fmt.Sprintf("%s-job%d", ts.UTC().Format("20060102-150405"), jobID), file)
}

func (a configApplyAction) RunStep(ctx context.Context, env *Env, run *StepRun) (json.RawMessage, error) {
	req, err := parseConfigApply(run.Request)
	if err != nil {
		return nil, err
	}
	spec, err := a.spec(env, req)
	if err != nil {
		return nil, err
	}
	var data configStepData
	if err := stepData(run.Step, &data); err != nil {
		return nil, err
	}
	specs := map[string]ConfigFileSpec{}
	for _, f := range spec.Files {
		specs[f.Path] = f
	}
	r := NewRenderer(data.Template, DBSecrets(env.DB))
	serverID := run.Step.ServerID
	ts := env.now()
	undo := configUndo{}
	encodeUndo := func() json.RawMessage {
		if len(undo.Files) == 0 {
			return nil
		}
		raw, _ := json.Marshal(undo)
		return raw
	}
	for _, pf := range data.Files {
		f, ok := specs[pf.Path]
		if !ok {
			return encodeUndo(), fmt.Errorf("%s is no longer in the config set", pf.Path)
		}
		before, err := env.Files.ReadFile(ctx, serverID, f.Path, MaxTextFile)
		exists := err == nil
		if err != nil && !IsNotFound(err) {
			return encodeUndo(), fmt.Errorf("read %s: %w", f.Path, err)
		}
		if exists != pf.Exists || hashBytes(before) != pf.Hash {
			return encodeUndo(), fmt.Errorf("%s changed since the plan was made, plan again", f.Path)
		}
		after, err := renderFileContent(f, before, r)
		if err != nil {
			return encodeUndo(), fmt.Errorf("%s: %w", f.Path, err)
		}
		if exists && bytes.Equal(before, after) {
			run.Logf("%s already up to date", f.Path)
			continue
		}
		uf := configUndoFile{Path: f.Path, Created: !exists, AfterHash: hashBytes(after)}
		if exists {
			uf.Backup = previousPath(run.JobID, ts, f.Path)
			if err := env.Files.WriteFile(ctx, serverID, uf.Backup, bytes.NewReader(before), int64(len(before))); err != nil {
				return encodeUndo(), fmt.Errorf("back up %s: %w", f.Path, err)
			}
			run.Logf("kept the old %s in %s", f.Path, uf.Backup)
		}
		if err := env.Files.WriteFile(ctx, serverID, f.Path, bytes.NewReader(after), int64(len(after))); err != nil {
			return encodeUndo(), fmt.Errorf("write %s: %w", f.Path, err)
		}
		undo.Files = append(undo.Files, uf)
		run.Logf("wrote %s (%d bytes)", f.Path, len(after))
	}
	if data.Restart && len(undo.Files) > 0 {
		running, err := env.Servers.Running(ctx, serverID)
		if err != nil {
			return encodeUndo(), fmt.Errorf("status: %w", err)
		}
		if running {
			run.Logf("restarting the server")
			if err := env.Servers.Power(ctx, serverID, "restart"); err != nil {
				return encodeUndo(), fmt.Errorf("restart: %w", err)
			}
			undo.Restarted = true
		} else {
			run.Logf("the server is not running, no restart needed")
		}
	}
	return encodeUndo(), nil
}

func (configApplyAction) UndoStep(ctx context.Context, env *Env, run *StepRun, raw json.RawMessage) error {
	var undo configUndo
	if err := json.Unmarshal(raw, &undo); err != nil {
		return err
	}
	serverID := run.Step.ServerID
	var errs []string
	for i := len(undo.Files) - 1; i >= 0; i-- {
		uf := undo.Files[i]
		cur, err := env.Files.ReadFile(ctx, serverID, uf.Path, MaxTextFile)
		if err == nil && hashBytes(cur) != uf.AfterHash {
			run.Logf("%s was changed after the job; restoring the old version anyway (the newer one is kept in %s)", uf.Path, uf.Path+".fugu-undo")
			_ = env.Files.WriteFile(ctx, serverID, uf.Path+".fugu-undo", bytes.NewReader(cur), int64(len(cur)))
		}
		if uf.Created {
			if err := env.Files.Delete(ctx, serverID, uf.Path); err != nil && !IsNotFound(err) {
				errs = append(errs, fmt.Sprintf("delete %s: %s", uf.Path, err))
				continue
			}
			run.Logf("removed %s", uf.Path)
			continue
		}
		old, err := env.Files.ReadFile(ctx, serverID, uf.Backup, MaxTextFile)
		if err != nil {
			errs = append(errs, fmt.Sprintf("read %s: %s", uf.Backup, err))
			continue
		}
		if err := env.Files.WriteFile(ctx, serverID, uf.Path, bytes.NewReader(old), int64(len(old))); err != nil {
			errs = append(errs, fmt.Sprintf("restore %s: %s", uf.Path, err))
			continue
		}
		run.Logf("restored %s from %s", uf.Path, uf.Backup)
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	if undo.Restarted {
		if running, err := env.Servers.Running(ctx, serverID); err == nil && running {
			run.Logf("restarting the server")
			return env.Servers.Power(ctx, serverID, "restart")
		}
	}
	return nil
}
