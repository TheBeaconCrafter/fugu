package network

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/spf13/cast"
)

// SoftwareTarget is the software a software-upgrade installs: a catalog build (type, version, build) or an
// artifact from the cache (sha256).
type SoftwareTarget struct {
	Type     string `json:"type,omitempty"`
	Version  string `json:"version,omitempty"`
	Build    string `json:"build,omitempty"`
	Artifact string `json:"artifact,omitempty"`
}

// SoftwareUpgradeRequest is the request of the software-upgrade action.
type SoftwareUpgradeRequest struct {
	Selector Selector       `json:"selector"`
	Target   SoftwareTarget `json:"target"`
	// Backup runs a server backup (the server's backup policy, like "back up now") right before the jar is
	// replaced, after the server was stopped. The step fails without touching the server when the backup fails.
	Backup bool `json:"backup,omitempty"`
	RestartOptions
}

type softwareUpgrade struct{}

func init() { RegisterAction(softwareUpgrade{}) }

func (softwareUpgrade) Name() string { return "software-upgrade" }

func decodeRequest(raw json.RawMessage, v any) error {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return Invalid("invalid request: %v", err)
	}
	return nil
}

// resolvedSoftware is a software target resolved to a downloadable build or a cached artifact.
type resolvedSoftware struct {
	Type, Version, Build string
	Artifact             string
	Download             *CatalogBuild
}

func resolveSoftwareTarget(ctx context.Context, env *Env, t SoftwareTarget) (*resolvedSoftware, error) {
	if t.Artifact != "" {
		a, info, err := ArtifactsFor(env).Info(t.Artifact)
		if err != nil {
			return nil, err
		}
		if a.Kind != ArtifactSoftware {
			return nil, Invalid("artifact %s is a %s, not server software", a.SHA256[:12], a.Kind)
		}
		r := &resolvedSoftware{Type: info.Software, Version: info.Version, Build: info.Build, Artifact: a.SHA256}
		if r.Version == "" {
			r.Version = t.Version
		}
		return r, nil
	}
	if t.Type == "" {
		return nil, Invalid("target.type or target.artifact is required")
	}
	b, err := CatalogFor(env).ResolveBuild(ctx, t.Type, t.Version, t.Build)
	if err != nil {
		return nil, err
	}
	return &resolvedSoftware{Type: t.Type, Version: b.Version, Build: b.Build, Download: b}, nil
}

func describeSoftware(software, version, build string) string {
	s := firstNonEmpty(software, SoftwareUnknown)
	if version != "" {
		s += " " + version
	}
	if build != "" {
		s += " (build " + build + ")"
	}
	return s
}

func (softwareUpgrade) Plan(ctx context.Context, env *Env, raw json.RawMessage) (*Plan, error) {
	var req SoftwareUpgradeRequest
	if err := decodeRequest(raw, &req); err != nil {
		return nil, err
	}
	if err := req.RestartOptions.validate(); err != nil {
		return nil, err
	}
	target, err := resolveSoftwareTarget(ctx, env, req.Target)
	if err != nil {
		return nil, err
	}
	inv, ids, err := planTargets(ctx, env, req.Selector)
	if err != nil {
		return nil, err
	}
	plan := &Plan{Steps: []PlanStep{}}
	if req.Target.Type != "" && req.Target.Artifact != "" && req.Target.Type != target.Type {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("the uploaded jar is %s, not %s", target.Type, req.Target.Type))
	}
	data := map[string]any{"type": target.Type, "version": target.Version, "build": target.Build}
	if target.Artifact != "" {
		data["artifact"] = target.Artifact
	} else {
		data["url"] = target.Download.URL
		data["fileName"] = target.Download.FileName
		sums, _ := json.Marshal(target.Download.Checksums)
		data["checksums"] = string(sums)
	}

	for _, id := range ids {
		m := inv.Member(id)
		d := inv.Detections[id]
		step := PlanStep{ServerID: id, Name: m.Name, Changes: []Change{}}
		jar := m.Jar
		if d != nil && d.Jar != "" {
			jar = d.Jar
		}
		build := buildOf(d)
		if build == "" && d != nil {
			if b := installedBuild(ctx, env, m.Software, m.Version, d.JarSHA256); b != nil {
				build = b.Build
			}
		}
		current := describeSoftware(m.Software, m.Version, build)
		wanted := describeSoftware(target.Type, target.Version, target.Build)
		switch {
		case jar == "":
			step.Skip = true
			step.Notes = append(step.Notes, "Cannot tell which jar the server starts (no -jar in the run command); nothing to replace.")
		case IsProxySoftware(m.Software) != IsProxySoftware(target.Type) && m.Software != SoftwareUnknown:
			step.Skip = true
			step.Notes = append(step.Notes, fmt.Sprintf("Refusing to replace %s with %s: proxy and game server software do not mix.", m.Software, target.Type))
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("%s skipped: %s cannot become %s", m.Name, m.Software, target.Type))
		case strings.HasPrefix(jar, "libraries/") || m.Software == SoftwareForge || m.Software == SoftwareNeoForge:
			step.Skip = true
			step.Notes = append(step.Notes, "Forge and NeoForge servers are upgraded by their installer; not supported here.")
		case m.Software == target.Type && target.Download != nil && target.Download.SHA256 != "" && d != nil &&
			strings.EqualFold(d.JarSHA256, target.Download.SHA256):
			step.Skip = true
			step.Notes = append(step.Notes, "Already on "+wanted+".")
		case m.Software == target.Type && m.Version == target.Version && (target.Build == "" || buildOf(d) == target.Build):
			step.Skip = true
			step.Notes = append(step.Notes, "Already on "+wanted+".")
		}
		if step.Skip {
			plan.Steps = append(plan.Steps, step)
			continue
		}
		if m.Software != target.Type && m.Software != SoftwareUnknown {
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("%s switches from %s to %s", m.Name, m.Software, target.Type))
		}
		if m.Software == target.Type && m.Version != "" && target.Version != "" && compareVersions(target.Version, m.Version) < 0 {
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("%s is downgraded from %s to %s; worlds may not load", m.Name, m.Version, target.Version))
		}
		if m.Confidence == ConfidenceLow {
			step.Notes = append(step.Notes, "The current software was detected with low confidence.")
		}
		step.Changes = append(step.Changes,
			Change{Kind: "jar", Path: jar, Summary: current + " → " + wanted},
			Change{Kind: "file", Path: PreviousFolder + "/<time>/" + jar, Summary: "the current jar is kept here for rollback"})
		def, err := env.Servers.Definition(ctx, id)
		varName := ""
		if err == nil {
			if name, v := templateVersion(def); name != "" && v != target.Version {
				varName = name
				step.Changes = append(step.Changes, Change{Kind: "definition", Summary: fmt.Sprintf("variable %s: %s → %s", name, v, target.Version)})
			} else if v, ok := def.Variables["version"]; ok && cast.ToString(v.Value) != target.Version {
				varName = "version"
				step.Changes = append(step.Changes, Change{Kind: "definition", Summary: fmt.Sprintf("variable version: %s → %s", cast.ToString(v.Value), target.Version)})
			}
		}
		if req.Backup {
			step.Changes = append([]Change{{Kind: "backup", Summary: "back up the server first (" + backupWhere(env, id) + ")"}}, step.Changes...)
		}
		running := m.Running != nil && *m.Running
		if note, change := runningNote(running, req.RestartOptions.policy()); note != "" {
			step.Notes = append(step.Notes, note)
			if change != nil {
				step.Changes = append(step.Changes, *change)
			}
		}
		if m.Software != target.Type && m.Software != SoftwareUnknown && err == nil && installsSoftware(def, m.Software) {
			step.Notes = append(step.Notes, fmt.Sprintf("The server's install steps still download %s: reinstalling the server brings %s back.",
				SoftwareDisplayName(m.Software), SoftwareDisplayName(m.Software)))
		}
		step.Data = map[string]any{"jar": jar, "versionVar": varName, "fromBuild": build}
		for k, v := range data {
			step.Data[k] = v
		}
		plan.Steps = append(plan.Steps, step)
	}
	return plan, nil
}

// installsSoftware reports whether a server definition's install steps download a software (paperdl of
// Paper, a Purpur download URL, ...).
func installsSoftware(def *pufferpanel.Server, software string) bool {
	if def == nil {
		return false
	}
	raw, err := json.Marshal(def.Installation)
	if err != nil {
		return false
	}
	s := strings.ToLower(string(raw))
	switch software {
	case SoftwarePaper:
		return strings.Contains(s, "paperdl") || strings.Contains(s, "papermc.io")
	case SoftwarePurpur:
		return strings.Contains(s, "purpurmc.org")
	case SoftwareASP:
		return strings.Contains(s, "infernalsuite")
	case SoftwareSpigot:
		return strings.Contains(s, "buildtools") || strings.Contains(s, "spigotmc.org")
	}
	return false
}

func buildOf(d *Detection) string {
	if d == nil {
		return ""
	}
	return d.Build
}

// ensureArtifact returns the artifact of a step, downloading it into the cache when the plan named a URL.
func ensureArtifact(ctx context.Context, env *Env, run *StepRun) (string, error) {
	store := ArtifactsFor(env)
	if sha := dataString(run.Step, "artifact"); sha != "" {
		if _, err := store.Get(sha); err != nil {
			return "", fmt.Errorf("artifact %s: %w", sha, err)
		}
		return sha, nil
	}
	u := dataString(run.Step, "url")
	if u == "" {
		return "", fmt.Errorf("the plan names no jar")
	}
	var sums Checksums
	_ = json.Unmarshal([]byte(dataString(run.Step, "checksums")), &sums)
	run.Logf("downloading %s", u)
	a, err := store.Fetch(ctx, u, ArtifactMeta{Name: dataString(run.Step, "type"), Version: dataString(run.Step, "version"),
		Source: dataString(run.Step, "type"), FileName: dataString(run.Step, "fileName")}, sums)
	if err != nil {
		return "", err
	}
	run.Logf("downloaded %s (sha256 %s)", a.FileName, a.SHA256)
	return a.SHA256, nil
}

func (softwareUpgrade) RunStep(ctx context.Context, env *Env, run *StepRun) (json.RawMessage, error) {
	var req SoftwareUpgradeRequest
	if err := json.Unmarshal(run.Request, &req); err != nil {
		return nil, err
	}
	id := run.Step.ServerID
	jar := dataString(run.Step, "jar")
	sha, err := ensureArtifact(ctx, env, run)
	if err != nil {
		return nil, err
	}
	wasRunning, err := stopForReplace(ctx, env, run, id, req.RestartOptions)
	if err != nil {
		return nil, err
	}
	if req.Backup {
		if err := runServerBackup(ctx, env, run, id); err != nil {
			_ = startAfterReplace(ctx, env, run, id, wasRunning, req.RestartOptions.policy())
			return nil, fmt.Errorf("backup before the upgrade: %w; the server was not changed", err)
		}
	}
	undo := fileUndo{ServerID: id, Policy: req.RestartOptions.policy()}
	backup := backupPath(runStamp(env), jar)
	if _, err := env.Files.Stat(ctx, id, jar); err == nil {
		if err := env.Files.Move(ctx, id, jar, backup); err != nil {
			return nil, fmt.Errorf("moving %s to %s: %w", jar, backup, err)
		}
		run.Logf("moved %s to %s", jar, backup)
		undo.Moves = append(undo.Moves, fileMove{From: backup, To: jar})
	} else if !IsNotFound(err) {
		return nil, err
	} else {
		undo.Created = append(undo.Created, jar)
	}
	if err := copyArtifact(ctx, env, ArtifactsFor(env), sha, id, jar); err != nil {
		// put the old jar back so the server still starts
		if len(undo.Moves) > 0 {
			if merr := env.Files.Move(ctx, id, backup, jar); merr != nil {
				run.Logf("restoring %s failed: %v", jar, merr)
			}
		}
		_ = startAfterReplace(ctx, env, run, id, wasRunning, undo.Policy)
		return nil, fmt.Errorf("writing %s: %w", jar, err)
	}
	run.Logf("wrote %s (%s)", jar, describeSoftware(dataString(run.Step, "type"), dataString(run.Step, "version"), dataString(run.Step, "build")))
	undoRaw := func() json.RawMessage { raw, _ := json.Marshal(undo); return raw }

	if name := dataString(run.Step, "versionVar"); name != "" {
		if def, err := env.Servers.Definition(ctx, id); err == nil {
			old := def.Variables[name].Value
			if err := env.Servers.SetVariables(ctx, id, map[string]any{name: dataString(run.Step, "version")}); err != nil {
				return undoRaw(), fmt.Errorf("setting variable %s: %w", name, err)
			}
			undo.Vars = map[string]any{name: old}
			run.Logf("set variable %s to %s", name, dataString(run.Step, "version"))
		}
	}
	InvalidateDetection(id)
	if err := startAfterReplace(ctx, env, run, id, wasRunning, undo.Policy); err != nil {
		return undoRaw(), err
	}
	return undoRaw(), nil
}

func (softwareUpgrade) UndoStep(ctx context.Context, env *Env, run *StepRun, undo json.RawMessage) error {
	return undoFiles(ctx, env, run, undo)
}
