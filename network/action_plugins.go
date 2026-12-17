package network

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"
)

// PluginSource is where a plugin jar comes from: an artifact in the cache, a catalog (modrinth, hangar, github)
// or a URL.
type PluginSource struct {
	// Type is artifact, modrinth, hangar, github or url.
	Type string `json:"type"`
	// ID is the catalog project (Modrinth id or slug, Hangar slug, GitHub owner:repo).
	ID string `json:"id,omitempty"`
	// Version is a catalog version ("" or latest: the newest).
	Version string `json:"version,omitempty"`
	// Platform and MC filter catalog versions (default: from the selected servers).
	Platform string `json:"platform,omitempty"`
	MC       string `json:"mc,omitempty"`
	// Asset is a regular expression for GitHub release assets.
	Asset    string `json:"asset,omitempty"`
	URL      string `json:"url,omitempty"`
	Artifact string `json:"artifact,omitempty"`
	SHA256   string `json:"sha256,omitempty"`
	SHA512   string `json:"sha512,omitempty"`
}

// PluginRequest is the request of plugin-install, plugin-upgrade and plugin-remove.
type PluginRequest struct {
	Selector Selector `json:"selector"`
	// Plugin is the plugin or mod id to upgrade or remove (as listed by GET /api/network/plugins), or its name.
	Plugin string `json:"plugin,omitempty"`
	// Source is where the jar comes from. Without one (or with type "" or "auto", optionally with a version),
	// install and upgrade pick the source per server from the remembered mapping or the built-in registry
	// (plugin_registry.go): the Bukkit jar on Paper, the Velocity jar on Velocity, ...
	Source *PluginSource `json:"source,omitempty"`
	// Backup runs a server backup (like "back up now") before the change; the step fails without touching the
	// server when the backup fails.
	Backup bool `json:"backup,omitempty"`
	RestartOptions
}

type pluginAction struct{ mode string }

func init() {
	RegisterAction(pluginAction{"install"})
	RegisterAction(pluginAction{"upgrade"})
	RegisterAction(pluginAction{"remove"})
}

func (a pluginAction) Name() string { return "plugin-" + a.mode }

// resolvedPlugin is the jar a plugin action installs.
type resolvedPlugin struct {
	SHA256       string
	Info         PluginInfo
	Platforms    []string
	GameVersions []string
}

// sourcePlatform picks the catalog platform from the selected servers' software.
func sourcePlatform(inv *Inventory, ids []string) string {
	for _, id := range ids {
		if m := inv.Member(id); m != nil {
			switch m.Software {
			case SoftwareVelocity:
				return PlatformVelocity
			case SoftwareBungeeCord, SoftwareWaterfall:
				return SoftwareWaterfall
			case SoftwareFabric, SoftwareForge, SoftwareNeoForge:
				return m.Software
			case SoftwarePaper, SoftwarePurpur, SoftwareASP, SoftwareFolia, SoftwareSpigot:
				return PlatformPaper
			}
		}
	}
	return ""
}

// resolvePluginSource puts the jar into the artifact cache (downloading it if needed) and reads its descriptor.
// Plans of plugin-install and plugin-upgrade may therefore download into the panel's cache; they never touch
// servers.
func resolvePluginSource(ctx context.Context, env *Env, src *PluginSource, inv *Inventory, ids []string) (*resolvedPlugin, error) {
	if src == nil {
		return nil, Invalid("source is required")
	}
	store := ArtifactsFor(env)
	res := &resolvedPlugin{}
	var sha string
	switch src.Type {
	case "artifact":
		sha = src.Artifact
	case "url":
		a, err := store.Fetch(ctx, src.URL, ArtifactMeta{Source: "url"}, Checksums{SHA256: src.SHA256, SHA512: src.SHA512})
		if err != nil {
			return nil, err
		}
		sha = a.SHA256
	case "modrinth", "hangar", "github", PluginSourceInfernalSuite:
		if src.ID == "" {
			return nil, Invalid("source.id is required for %s", src.Type)
		}
		q := PluginQuery{Platform: firstNonEmpty(src.Platform, sourcePlatform(inv, ids)), MC: src.MC, Asset: src.Asset}
		v, err := CatalogFor(env).ResolvePluginVersion(ctx, src.Type, src.ID, src.Version, q)
		if err != nil {
			return nil, err
		}
		a, err := store.FetchPluginVersion(ctx, v)
		if err != nil {
			return nil, err
		}
		sha = a.SHA256
		res.GameVersions = v.GameVersions
	default:
		return nil, Invalid("source.type must be artifact, modrinth, hangar, github or url")
	}
	a, info, err := store.Info(sha)
	if err != nil {
		return nil, err
	}
	if len(info.Plugins) == 0 {
		return nil, Invalid("%s has no plugin or mod descriptor", a.FileName)
	}
	res.SHA256 = a.SHA256
	res.Info = info.Plugins[0]
	for _, p := range info.Plugins {
		res.Platforms = append(res.Platforms, p.Platform)
	}
	return res, nil
}

// pluginCompatible reports whether a jar with these platforms runs on software ("" when unknown).
func pluginCompatible(software string, platforms []string) bool {
	accepts := map[string][]string{
		SoftwareVelocity:   {PlatformVelocity},
		SoftwareBungeeCord: {PlatformBungee},
		SoftwareWaterfall:  {PlatformBungee},
		SoftwarePaper:      {PlatformPaper, PlatformBukkit},
		SoftwarePurpur:     {PlatformPaper, PlatformBukkit},
		SoftwareASP:        {PlatformPaper, PlatformBukkit},
		SoftwareFolia:      {PlatformPaper, PlatformBukkit},
		SoftwareSpigot:     {PlatformBukkit},
		SoftwareFabric:     {PlatformFabric},
		SoftwareForge:      {PlatformForge},
		SoftwareNeoForge:   {PlatformNeoForge, PlatformForge},
	}
	ok, known := accepts[software]
	if !known {
		return true
	}
	for _, p := range platforms {
		for _, a := range ok {
			if p == a {
				return true
			}
		}
	}
	return false
}

func pluginDir(platform string) string {
	if modLoaders[platform] {
		return "mods"
	}
	return "plugins"
}

func (a pluginAction) Plan(ctx context.Context, env *Env, raw json.RawMessage) (*Plan, error) {
	var req PluginRequest
	if err := decodeRequest(raw, &req); err != nil {
		return nil, err
	}
	if err := req.RestartOptions.validate(); err != nil {
		return nil, err
	}
	req.Plugin = strings.ToLower(strings.TrimSpace(req.Plugin))
	if a.mode != "install" && req.Plugin == "" {
		return nil, Invalid("plugin is required")
	}
	inv, ids, err := planTargets(ctx, env, req.Selector)
	if err != nil {
		return nil, err
	}
	// a plugin given by its name: use its id
	if req.Plugin != "" {
		found := false
		var byName string
		for _, id := range ids {
			if d := inv.Detections[id]; d != nil {
				if FindPlugin(d, req.Plugin) != nil {
					found = true
					break
				}
				for _, list := range [][]PluginInfo{d.Plugins, d.Mods} {
					for i := range list {
						if byName == "" && normName(list[i].Name) == normName(req.Plugin) {
							byName = list[i].ID
						}
					}
				}
			}
		}
		if !found && byName != "" {
			req.Plugin = byName
		}
	}
	autoSource := a.mode != "remove" && (req.Source == nil || req.Source.Type == "" || req.Source.Type == PluginSourceAuto)
	if autoSource && req.Plugin == "" {
		return nil, Invalid("give the plugin (or a source)")
	}
	var target *resolvedPlugin
	if a.mode != "remove" && !autoSource {
		if target, err = resolvePluginSource(ctx, env, req.Source, inv, ids); err != nil {
			return nil, err
		}
		if a.mode == "upgrade" && target.Info.ID != req.Plugin {
			return nil, Invalid("the jar is %s, not %s", target.Info.ID, req.Plugin)
		}
	}
	autoTargets := map[string]*resolvedPlugin{}
	autoTarget := func(m *MemberView) (*resolvedPlugin, string) {
		res, err := ResolvePlugin(env.DB, PluginIdent{ID: req.Plugin, Name: req.Plugin, Software: m.Software})
		if err != nil {
			return nil, err.Error()
		}
		if res.Source == nil {
			return nil, firstNonEmpty(res.Message, fmt.Sprintf("no remembered or known source for %s on %s; pass a source or remember a mapping", req.Plugin, m.Software))
		}
		mc := m.Version
		if IsProxySoftware(m.Software) {
			mc = ""
		}
		src := &PluginSource{Type: res.Source.Source, ID: res.Source.ID, Asset: res.Source.Asset, Platform: queryPlatform(m.Software), MC: mc}
		if req.Source != nil {
			src.Version = req.Source.Version
		}
		key := strings.Join([]string{src.Type, src.ID, src.Asset, src.Platform, src.MC, src.Version}, "|")
		if t, ok := autoTargets[key]; ok {
			return t, ""
		}
		t, err := resolvePluginSource(ctx, env, src, inv, []string{m.ServerID})
		if err != nil {
			return nil, fmt.Sprintf("%s %s: %v", src.Type, src.ID, err)
		}
		autoTargets[key] = t
		return t, ""
	}
	plan := &Plan{Steps: []PlanStep{}}
	policy := req.RestartOptions.policy()
	for _, id := range ids {
		m := inv.Member(id)
		d := inv.Detections[id]
		step := PlanStep{ServerID: id, Name: m.Name, Changes: []Change{}}
		target := target
		if autoSource {
			if a.mode == "upgrade" && FindPlugin(d, req.Plugin) == nil {
				step.Skip = true
				step.Notes = append(step.Notes, "Not installed; use plugin-install.")
				plan.Steps = append(plan.Steps, step)
				continue
			}
			t, msg := autoTarget(m)
			if t == nil {
				step.Skip = true
				step.Notes = append(step.Notes, msg)
				plan.Warnings = append(plan.Warnings, fmt.Sprintf("%s skipped: %s", m.Name, msg))
				plan.Steps = append(plan.Steps, step)
				continue
			}
			if a.mode == "upgrade" && t.Info.ID != req.Plugin {
				step.Skip = true
				msg := fmt.Sprintf("the resolved jar is %s, not %s; check the mapping", t.Info.ID, req.Plugin)
				step.Notes = append(step.Notes, msg)
				plan.Warnings = append(plan.Warnings, fmt.Sprintf("%s skipped: %s", m.Name, msg))
				plan.Steps = append(plan.Steps, step)
				continue
			}
			target = t
		}
		pluginID := req.Plugin
		if target != nil {
			pluginID = target.Info.ID
		}
		installed := FindPlugin(d, pluginID)
		data := map[string]any{}
		stamp := PreviousFolder + "/<time>/"

		switch a.mode {
		case "remove":
			if installed == nil {
				step.Skip = true
				step.Notes = append(step.Notes, "Not installed.")
				break
			}
			step.Changes = append(step.Changes, Change{Kind: "plugin", Path: installed.File,
				Summary: fmt.Sprintf("remove %s %s (moved to %s%s)", installed.Name, installed.Version, stamp, installed.File)})
			data["old"] = installed.File
			data["name"], data["from"] = installed.Name, installed.Version
		default:
			if !pluginCompatible(m.Software, target.Platforms) {
				step.Skip = true
				step.Notes = append(step.Notes, fmt.Sprintf("%s is for %s and does not run on %s.", target.Info.Name, strings.Join(target.Platforms, "/"), m.Software))
				plan.Warnings = append(plan.Warnings, fmt.Sprintf("%s skipped: %s does not run on %s", m.Name, target.Info.Name, m.Software))
				break
			}
			if m.Software == SoftwareUnknown {
				plan.Warnings = append(plan.Warnings, fmt.Sprintf("%s: unknown software, cannot check that %s runs on it", m.Name, target.Info.Name))
			}
			if len(target.GameVersions) > 0 && m.Version != "" && !IsProxySoftware(m.Software) && !containsString(target.GameVersions, m.Version) {
				plan.Warnings = append(plan.Warnings, fmt.Sprintf("%s runs Minecraft %s; %s %s lists %s", m.Name, m.Version, target.Info.Name,
					target.Info.Version, strings.Join(target.GameVersions, ", ")))
			}
			dir := pluginDir(target.Info.Platform)
			newFile := path.Join(dir, safeJarName(target.Info.Name, target.Info.Version))
			if a.mode == "install" && installed != nil {
				step.Skip = true
				step.Notes = append(step.Notes, fmt.Sprintf("Already installed (%s %s in %s); use plugin-upgrade.", installed.Name, installed.Version, installed.File))
				break
			}
			if a.mode == "upgrade" {
				if installed == nil {
					step.Skip = true
					step.Notes = append(step.Notes, "Not installed; use plugin-install.")
					break
				}
				if installed.Version == target.Info.Version {
					step.Skip = true
					step.Notes = append(step.Notes, "Already on "+installed.Version+".")
					break
				}
				dir = path.Dir(installed.File)
				newFile = path.Join(dir, safeJarName(target.Info.Name, target.Info.Version))
				step.Changes = append(step.Changes, Change{Kind: "plugin", Path: newFile,
					Summary: fmt.Sprintf("%s %s → %s", target.Info.Name, installed.Version, target.Info.Version)},
					Change{Kind: "file", Path: installed.File, Summary: "the current jar is moved to " + stamp + installed.File})
				data["old"] = installed.File
				data["from"] = installed.Version
			} else {
				step.Changes = append(step.Changes, Change{Kind: "plugin", Path: newFile, Summary: fmt.Sprintf("install %s %s", target.Info.Name, target.Info.Version)})
			}
			data["new"] = newFile
			data["artifact"] = target.SHA256
			data["name"], data["to"] = target.Info.Name, target.Info.Version
		}
		if !step.Skip {
			if req.Backup {
				step.Changes = append([]Change{{Kind: "backup", Summary: "back up the server first (" + backupWhere(env, id) + ")"}}, step.Changes...)
			}
			running := m.Running != nil && *m.Running
			if note, change := runningNote(running, policy); note != "" {
				step.Notes = append(step.Notes, note)
				if change != nil {
					step.Changes = append(step.Changes, *change)
				}
			}
			step.Data = data
		}
		plan.Steps = append(plan.Steps, step)
	}
	return plan, nil
}

func (a pluginAction) RunStep(ctx context.Context, env *Env, run *StepRun) (json.RawMessage, error) {
	var req PluginRequest
	if err := json.Unmarshal(run.Request, &req); err != nil {
		return nil, err
	}
	id := run.Step.ServerID
	oldFile := dataString(run.Step, "old")
	newFile := dataString(run.Step, "new")
	sha := dataString(run.Step, "artifact")
	if oldFile != "" {
		if _, err := env.Files.Stat(ctx, id, oldFile); err != nil {
			if IsNotFound(err) {
				return nil, fmt.Errorf("%s is no longer there; plan again", oldFile)
			}
			return nil, err
		}
	}
	if sha != "" {
		if _, err := ArtifactsFor(env).Get(sha); err != nil {
			return nil, fmt.Errorf("artifact %s: %w", sha, err)
		}
	}
	wasRunning, err := stopForReplace(ctx, env, run, id, req.RestartOptions)
	if err != nil {
		return nil, err
	}
	if req.Backup {
		if err := runServerBackup(ctx, env, run, id); err != nil {
			_ = startAfterReplace(ctx, env, run, id, wasRunning, req.RestartOptions.policy())
			return nil, fmt.Errorf("backup before the change: %w; the server was not changed", err)
		}
	}
	undo := fileUndo{ServerID: id, Policy: req.RestartOptions.policy()}
	undoRaw := func() json.RawMessage { raw, _ := json.Marshal(undo); return raw }
	backup := ""
	if oldFile != "" {
		backup = backupPath(runStamp(env), oldFile)
		if err := env.Files.Move(ctx, id, oldFile, backup); err != nil {
			_ = startAfterReplace(ctx, env, run, id, wasRunning, undo.Policy)
			return nil, fmt.Errorf("moving %s to %s: %w", oldFile, backup, err)
		}
		run.Logf("moved %s to %s", oldFile, backup)
		undo.Moves = append(undo.Moves, fileMove{From: backup, To: oldFile})
	}
	if newFile != "" {
		if err := copyArtifact(ctx, env, ArtifactsFor(env), sha, id, newFile); err != nil {
			if backup != "" {
				if merr := env.Files.Move(ctx, id, backup, oldFile); merr != nil {
					run.Logf("restoring %s failed: %v", oldFile, merr)
				}
			}
			_ = startAfterReplace(ctx, env, run, id, wasRunning, undo.Policy)
			return nil, fmt.Errorf("writing %s: %w", newFile, err)
		}
		run.Logf("wrote %s", newFile)
		undo.Created = append(undo.Created, newFile)
	}
	InvalidateDetection(id)
	if err := startAfterReplace(ctx, env, run, id, wasRunning, undo.Policy); err != nil {
		return undoRaw(), err
	}
	return undoRaw(), nil
}

func (a pluginAction) UndoStep(ctx context.Context, env *Env, run *StepRun, undo json.RawMessage) error {
	return undoFiles(ctx, env, run, undo)
}
