package network

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/go-version"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"go.yaml.in/yaml/v3"
	"gorm.io/gorm"
)

// Plugin auto-update: blueprints can track the newest release of their catalog plugins (BlueprintSpec.AutoUpdate,
// BlueprintPlugin.AutoUpdate). The action plugin-autoupdate updates those plugins on the servers spun up from such a
// blueprint (NetworkMember.BlueprintID); the network ticker runs it every panel.network.pluginAutoUpdateHours.
//
//   - The candidate is the newest release-channel version the catalog lists for the server's platform and
//     Minecraft version (proxies are not filtered by game version). Versions whose gameVersions do not list the
//     server's Minecraft version are skipped.
//   - Updates never cross a major version (first version number) and never downgrade: the newest release of the
//     installed major version is used, and a newer major is only reported ("held" when it is the only newer one).
//   - Running Paper/Bukkit servers get the new jar in the update folder (bukkit.yml settings.update-folder,
//     default plugins/update/) under the installed jar's file name, so the server applies it on its next
//     restart; it is never stopped. Stopped servers get the jar replaced right away.
//   - Proxies and mod loaders have no update folder: they are only updated while stopped, otherwise the update
//     stays "pending".
//   - Plugins the server no longer has are not installed again.
//
// Each run is a normal job (rollback restores the previous jar from .fugu/previous/<time>/).

// ActionPluginAutoUpdate is the action name of the automatic plugin update.
const ActionPluginAutoUpdate = "plugin-autoupdate"

// maxAutoUpdateCandidates bounds how many catalog releases one plugin check looks at (newest first).
const maxAutoUpdateCandidates = 10

// Statuses of an AutoUpdateItem.
const (
	// AutoUpdateUpdate is applied by the job.
	AutoUpdateUpdate = "update"
	// AutoUpdatePending waits until the server is stopped (no update folder on proxies and mod loaders).
	AutoUpdatePending = "pending"
	// AutoUpdateStaged is already in the update folder and applied at the server's next restart.
	AutoUpdateStaged = "staged"
	// AutoUpdateHeld is a newer release across a major version (or versions that cannot be compared).
	AutoUpdateHeld = "held"
	// AutoUpdateCurrent is up to date.
	AutoUpdateCurrent = "current"
	// AutoUpdateNotInstalled means the server does not have the plugin (any more); it is not installed again.
	AutoUpdateNotInstalled = "not-installed"
	// AutoUpdateNone means the catalog has no release for the server's platform and Minecraft version.
	AutoUpdateNone = "none"
	// AutoUpdateError means the catalog or the download failed.
	AutoUpdateError = "error"
	// AutoUpdateMismatch means the catalog's newest release is a different plugin than the installed one (a
	// wrong mapping); nothing is changed.
	AutoUpdateMismatch = "mismatch"
)

// Modes of an update.
const (
	// AutoUpdateModeFolder writes the jar into the update folder (applied at the next restart).
	AutoUpdateModeFolder = "update-folder"
	// AutoUpdateModeReplace replaces the jar of a stopped server.
	AutoUpdateModeReplace = "replace"
)

// AutoUpdateItem is what plugin-autoupdate found for one tracked plugin on one server.
type AutoUpdateItem struct {
	// Plugin is the blueprint plugin's name (else its catalog id).
	Plugin string `json:"plugin"`
	Source string `json:"source"`
	ID     string `json:"id"`
	// PluginID is the descriptor id of the plugin (as in the plugin matrix), when the candidate was downloaded.
	PluginID string `json:"pluginId,omitempty"`
	Status   string `json:"status"`
	// From is the installed version, To the candidate's version.
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`
	// Mode is update-folder or replace (status update).
	Mode string `json:"mode,omitempty"`
	// File is the installed jar, Target the file the update writes.
	File   string `json:"file,omitempty"`
	Target string `json:"target,omitempty"`
	// UpdateFolder is the server's update folder (Paper/Bukkit with the jar in plugins/), else empty.
	UpdateFolder string `json:"updateFolder,omitempty"`
	// Artifact is the candidate jar in the artifact cache.
	Artifact string `json:"artifact,omitempty"`
	Message  string `json:"message,omitempty"`
}

// AutoUpdateRequest is the request of plugin-autoupdate. Empty: every server spun up from a blueprint with
// autoUpdate enabled.
type AutoUpdateRequest struct {
	// Selector limits the servers.
	Selector *Selector `json:"selector,omitempty"`
	// Blueprint limits the servers to one blueprint (id or name).
	Blueprint string `json:"blueprint,omitempty"`
}

type autoUpdateAction struct{}

func init() { RegisterAction(autoUpdateAction{}) }

func (autoUpdateAction) Name() string { return ActionPluginAutoUpdate }

// autoUpdateTarget is a server whose blueprint tracks plugins.
type autoUpdateTarget struct {
	member    *MemberView
	blueprint models.NetworkBlueprint
	plugins   []BlueprintPlugin
}

// loadTrackingBlueprints returns the blueprints that may track at least one plugin (for some inputs), by id.
func loadTrackingBlueprints(db *gorm.DB) (map[uint]models.NetworkBlueprint, map[uint]*BlueprintSpec, error) {
	var rows []models.NetworkBlueprint
	if err := db.Order("name").Find(&rows).Error; err != nil {
		return nil, nil, err
	}
	bps := map[uint]models.NetworkBlueprint{}
	specs := map[uint]*BlueprintSpec{}
	for _, r := range rows {
		spec := &BlueprintSpec{}
		if r.RawSpec == "" || json.Unmarshal([]byte(r.RawSpec), spec) != nil {
			continue
		}
		if spec.mayTrack() {
			bps[r.ID] = r
			specs[r.ID] = spec
		}
	}
	return bps, specs, nil
}

// memberTrackedPlugins are the plugins a blueprint tracks on a server, with the inputs and variables the server
// was spun up with (inputs the blueprint no longer declares are ignored; invalid ones fall back to defaults).
func memberTrackedPlugins(spec *BlueprintSpec, args *SpinUpArgs) []BlueprintPlugin {
	if args == nil {
		return spec.TrackedPlugins()
	}
	declared := map[string]any{}
	for _, in := range spec.Inputs {
		if v, ok := args.Inputs[in.Name]; ok {
			declared[in.Name] = v
		}
	}
	inputs, err := ResolveInputs(spec.Inputs, declared)
	if err != nil {
		inputs = spec.DefaultInputs()
	}
	vars := map[string]string{}
	for k, v := range spec.Vars {
		vars[k] = v
	}
	for k, v := range args.Variables {
		vars[k] = v
	}
	return spec.TrackedPluginsWith(inputs, vars)
}

// AutoUpdateConfigured reports whether any (not excluded) server was spun up from a blueprint that tracks plugins.
func AutoUpdateConfigured(db *gorm.DB) (bool, error) {
	bps, _, err := loadTrackingBlueprints(db)
	if err != nil || len(bps) == 0 {
		return false, err
	}
	ids := make([]uint, 0, len(bps))
	for id := range bps {
		ids = append(ids, id)
	}
	var n int64
	err = db.Model(&models.NetworkMember{}).Where("blueprint_id IN ? AND excluded = ?", ids, false).Count(&n).Error
	return n > 0, err
}

func autoUpdateTargets(db *gorm.DB, inv *Inventory, req AutoUpdateRequest) ([]autoUpdateTarget, error) {
	bps, specs, err := loadTrackingBlueprints(db)
	if err != nil {
		return nil, err
	}
	var only map[string]bool
	if req.Selector != nil {
		if err := req.Selector.Match.Validate(); err != nil {
			return nil, err
		}
		ids, missing := req.Selector.Resolve(inv.Members, inv.GroupSpecs)
		if len(missing) > 0 {
			return nil, Invalid("unknown servers or groups: %s", strings.Join(missing, ", "))
		}
		only = map[string]bool{}
		for _, id := range ids {
			only[id] = true
		}
	}
	var out []autoUpdateTarget
	for i := range inv.Members {
		m := &inv.Members[i]
		if m.BlueprintID == nil || (only != nil && !only[m.ServerID]) {
			continue
		}
		bp, ok := bps[*m.BlueprintID]
		if !ok {
			continue
		}
		if req.Blueprint != "" && req.Blueprint != bp.Name && req.Blueprint != strconv.FormatUint(uint64(bp.ID), 10) {
			continue
		}
		plugins := memberTrackedPlugins(specs[bp.ID], m.SpinUp)
		if len(plugins) == 0 {
			continue
		}
		out = append(out, autoUpdateTarget{member: m, blueprint: bp, plugins: plugins})
	}
	return out, nil
}

func (autoUpdateAction) Plan(ctx context.Context, env *Env, raw json.RawMessage) (*Plan, error) {
	var req AutoUpdateRequest
	if err := decodeRequest(raw, &req); err != nil {
		return nil, err
	}
	inv, err := BuildInventory(ctx, env)
	if err != nil {
		return nil, err
	}
	targets, err := autoUpdateTargets(env.DB, inv, req)
	if err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		return nil, Invalid("no server spun up from a blueprint with autoUpdate matches")
	}
	// every tracked plugin of every server is looked up at the same time (bounded): one catalog round trip per
	// plugin made the plan as slow as all of them in a row
	folders := make([]string, len(targets))
	items := make([][]AutoUpdateItem, len(targets))
	type evaluation struct{ target, plugin int }
	var evals []evaluation
	for i, t := range targets {
		items[i] = make([]AutoUpdateItem, len(t.plugins))
		for j := range t.plugins {
			evals = append(evals, evaluation{i, j})
		}
	}
	forEachParallel(len(targets), CatalogConcurrency, func(i int) {
		if m := targets[i].member; isBukkitFamily(m.Software) {
			folders[i] = bukkitUpdateFolder(ctx, env, m.ServerID)
		}
	})
	forEachParallel(len(evals), CatalogConcurrency, func(k int) {
		e := evals[k]
		t := targets[e.target]
		running := t.member.Running != nil && *t.member.Running
		items[e.target][e.plugin] = evaluateAutoUpdate(ctx, env, inv, t.member, t.plugins[e.plugin], running, folders[e.target])
	})
	plan := &Plan{Steps: []PlanStep{}}
	for i, t := range targets {
		plan.Steps = append(plan.Steps, planAutoUpdate(t, items[i], plan))
	}
	return plan, nil
}

func isBukkitFamily(software string) bool {
	switch software {
	case SoftwarePaper, SoftwarePurpur, SoftwareASP, SoftwareFolia, SoftwareSpigot:
		return true
	}
	return false
}

// bukkitUpdateFolder is the update folder of a Paper/Bukkit server relative to its root (bukkit.yml
// settings.update-folder, default "update", inside plugins/).
func bukkitUpdateFolder(ctx context.Context, env *Env, serverID string) string {
	name := "update"
	if data, err := env.Files.ReadFile(ctx, serverID, "bukkit.yml", 1<<20); err == nil {
		var doc struct {
			Settings struct {
				UpdateFolder *string `yaml:"update-folder"`
			} `yaml:"settings"`
		}
		if yaml.Unmarshal(data, &doc) == nil && doc.Settings.UpdateFolder != nil {
			if v := strings.TrimSpace(*doc.Settings.UpdateFolder); v != "" && !strings.ContainsAny(v, `/\`) && v != "." && v != ".." {
				name = v
			}
		}
	}
	return path.Join("plugins", name)
}

func stableChannel(c string) bool {
	switch strings.ToLower(c) {
	case "", "release", "stable":
		return true
	}
	return false
}

// acceptChannel reports whether a plugin release of a channel is offered. prerelease (a source's "prerelease"
// flag) adds GitHub prereleases and beta builds, for plugins that publish nothing else (FancyHolograms); alpha
// builds are never offered.
func acceptChannel(c string, prerelease bool) bool {
	if stableChannel(c) {
		return true
	}
	switch strings.ToLower(c) {
	case "prerelease", "beta":
		return prerelease
	}
	return false
}

// majorOf returns the first number of a version.
func majorOf(v string) (int, bool) {
	pv, err := version.NewVersion(strings.TrimPrefix(strings.TrimSpace(v), "v"))
	if err != nil {
		return 0, false
	}
	return pv.Segments()[0], true
}

// planAutoUpdate is the step of one server from the evaluated items of its tracked plugins (in their order).
func planAutoUpdate(t autoUpdateTarget, items []AutoUpdateItem, plan *Plan) PlanStep {
	m := t.member
	step := PlanStep{ServerID: m.ServerID, Name: m.Name, Changes: []Change{}}
	updates := 0
	for _, it := range items {
		switch it.Status {
		case AutoUpdateUpdate:
			updates++
			if it.Mode == AutoUpdateModeFolder {
				step.Changes = append(step.Changes, Change{Kind: "plugin", Path: it.Target,
					Summary: fmt.Sprintf("%s %s → %s (in %s/, applied at the next restart)", it.Plugin, it.From, it.To, path.Dir(it.Target))})
			} else {
				step.Changes = append(step.Changes, Change{Kind: "plugin", Path: it.Target, Summary: fmt.Sprintf("%s %s → %s", it.Plugin, it.From, it.To)},
					Change{Kind: "file", Path: it.File, Summary: "the current jar is moved to " + PreviousFolder + "/<time>/" + it.File})
			}
		case AutoUpdateError:
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("%s: %s: %s", m.Name, it.Plugin, it.Message))
			step.Notes = append(step.Notes, fmt.Sprintf("%s: %s", it.Plugin, it.Message))
		case AutoUpdateCurrent:
		default:
			step.Notes = append(step.Notes, fmt.Sprintf("%s (%s): %s", it.Plugin, it.Status, it.Message))
		}
	}
	step.Data = map[string]any{"blueprint": t.blueprint.Name, "items": items}
	if updates == 0 {
		step.Skip = true
		if len(step.Notes) == 0 {
			step.Notes = append(step.Notes, "Every tracked plugin is up to date.")
		}
	}
	return step
}

func evaluateAutoUpdate(ctx context.Context, env *Env, inv *Inventory, m *MemberView, p BlueprintPlugin, running bool, updateFolder string) AutoUpdateItem {
	return evaluatePluginUpdate(ctx, env, inv, m, p, updateOptions{running: running, updateFolder: updateFolder})
}

// updateOptions tune evaluatePluginUpdate.
type updateOptions struct {
	running      bool
	updateFolder string
	// expectID is the installed plugin's descriptor id the candidate must have (else status mismatch); empty:
	// whatever plugin the newest release is.
	expectID string
	// allowMajor picks the newest release even across a major version.
	allowMajor bool
	// restart lets a running server be stopped for the update (plugin-update with a restart policy): its jar is
	// replaced instead of staged or left pending.
	restart bool
}

// evaluatePluginUpdate finds the update of one plugin on one server (auto-update and plugin-update).
func evaluatePluginUpdate(ctx context.Context, env *Env, inv *Inventory, m *MemberView, p BlueprintPlugin, o updateOptions) AutoUpdateItem {
	running, updateFolder := o.running, o.updateFolder
	it := AutoUpdateItem{Plugin: firstNonEmpty(p.Name, p.ID), Source: p.Source, ID: p.ID}
	if p.Source == PluginSourceAuto {
		r, err := resolveAutoPlugin(env.DB, p, m.Software)
		if err != nil {
			it.Status, it.Message = AutoUpdateNone, err.Error()
			return it
		}
		p = r
		it.Source, it.ID = p.Source, p.ID
	}
	proxy := IsProxySoftware(m.Software)
	platform := sourcePlatform(inv, []string{m.ServerID})
	if platform == "" {
		it.Status, it.Message = AutoUpdateNone, fmt.Sprintf("the server's software (%s) has no plugin platform", m.Software)
		return it
	}
	mc := m.Version
	if proxy {
		mc = ""
	} else if mc == "" {
		it.Status, it.Message = AutoUpdateNone, "the server's Minecraft version is unknown"
		return it
	}
	versions, err := CatalogFor(env).PluginVersions(ctx, p.Source, p.ID, PluginQuery{Platform: platform, MC: mc, Asset: p.Asset, Prerelease: p.Prerelease})
	if err != nil {
		it.Status, it.Message = AutoUpdateError, err.Error()
		return it
	}
	var cands []*CatalogPluginVersion
	for i := range versions {
		v := &versions[i]
		if v.URL == "" || !acceptChannel(v.Channel, p.Prerelease) {
			continue
		}
		if mc != "" && len(v.GameVersions) > 0 && !containsString(v.GameVersions, mc) {
			continue
		}
		cands = append(cands, v)
	}
	if len(cands) == 0 {
		if proxy {
			it.Status, it.Message = AutoUpdateNone, fmt.Sprintf("no release for %s", platform)
		} else {
			it.Status, it.Message = AutoUpdateNone, fmt.Sprintf("no release for %s %s", platform, mc)
		}
		return it
	}
	store := ArtifactsFor(env)
	fetch := func(v *CatalogPluginVersion) (*models.NetworkArtifact, *PluginInfo, error) {
		a, err := store.FetchPluginVersion(ctx, v)
		if err != nil {
			return nil, nil, err
		}
		_, info, err := store.Info(a.SHA256)
		if err != nil {
			return nil, nil, err
		}
		if len(info.Plugins) == 0 {
			return nil, nil, fmt.Errorf("%s has no plugin descriptor", a.FileName)
		}
		return a, &info.Plugins[0], nil
	}
	// the newest release tells which plugin this is and whether the server has it
	a, target, err := fetch(cands[0])
	if err != nil {
		it.Status, it.Message = AutoUpdateError, err.Error()
		return it
	}
	it.PluginID = target.ID
	if o.expectID != "" && !strings.EqualFold(target.ID, o.expectID) {
		it.Status, it.Message = AutoUpdateMismatch, fmt.Sprintf("the newest release of %s %s is the plugin %s, not %s; check the mapping", p.Source, p.ID, target.ID, o.expectID)
		return it
	}
	installed := FindPlugin(inv.Detections[m.ServerID], target.ID)
	if installed == nil {
		it.Status, it.Message = AutoUpdateNotInstalled, "not installed on the server; auto-update does not install it again"
		return it
	}
	it.From, it.File = installed.Version, installed.File
	if installed.SHA256 != "" && strings.EqualFold(installed.SHA256, a.SHA256) {
		it.Status = AutoUpdateCurrent
		return it
	}
	// plugins versioned by commit (the ASP plugin) cannot be ordered: a different newest jar is the update
	byHash := installed.SHA256 != "" && IsCommitVersion(installed.Version) && IsCommitVersion(target.Version)
	major, okMajor := majorOf(installed.Version)
	// pick the newest release of the installed major version; newer majors are only reported
	held := ""
	var chosenArt *models.NetworkArtifact
	var chosen *PluginInfo
	if byHash {
		chosenArt, chosen = a, target
	}
	for i, c := range cands {
		if i >= maxAutoUpdateCandidates || byHash {
			break
		}
		ca, ct := a, target
		if i > 0 {
			if cm, ok := majorOf(c.Version); ok && okMajor && cm != major && !o.allowMajor {
				continue
			}
			if ca, ct, err = fetch(c); err != nil || !strings.EqualFold(ct.ID, target.ID) {
				continue
			}
		}
		tm, okT := majorOf(ct.Version)
		if !okMajor || !okT {
			if compareVersions(ct.Version, installed.Version) > 0 && ct.Version != installed.Version {
				it.To = ct.Version
				it.Status, it.Message = AutoUpdateHeld, fmt.Sprintf("versions %s and %s cannot be compared; update with plugin-upgrade", installed.Version, ct.Version)
				return it
			}
			break
		}
		if tm != major && !o.allowMajor {
			if tm > major && held == "" {
				held = fmt.Sprintf("%s is a major update; update with plugin-upgrade", ct.Version)
			}
			continue
		}
		chosenArt, chosen = ca, ct
		break
	}
	if !byHash && (chosen == nil || chosen.Version == installed.Version || compareVersions(chosen.Version, installed.Version) <= 0) {
		if held != "" {
			it.Status, it.Message = AutoUpdateHeld, held
			return it
		}
		it.Status = AutoUpdateCurrent
		return it
	}
	it.To, it.Artifact, it.Message = chosen.Version, chosenArt.SHA256, held
	a, target = chosenArt, chosen
	dir := path.Dir(installed.File)
	if updateFolder != "" && dir == "plugins" {
		it.UpdateFolder = updateFolder
	}
	switch {
	case running && o.restart:
		it.Mode, it.Target = AutoUpdateModeReplace, path.Join(dir, safeJarName(target.Name, target.Version))
	case running && it.UpdateFolder != "":
		it.Mode, it.Target = AutoUpdateModeFolder, path.Join(it.UpdateFolder, path.Base(installed.File))
		if st, err := env.Files.Stat(ctx, m.ServerID, it.Target); err == nil && st.Size == a.Size {
			it.Status, it.Message = AutoUpdateStaged, fmt.Sprintf("already in %s/, applied at the next restart", it.UpdateFolder)
			return it
		}
	case running:
		it.Status, it.Message = AutoUpdatePending, fmt.Sprintf("the server is running and %s has no update folder; updated once it is stopped", m.Software)
		return it
	default:
		it.Mode, it.Target = AutoUpdateModeReplace, path.Join(dir, safeJarName(target.Name, target.Version))
	}
	it.Status = AutoUpdateUpdate
	return it
}

func autoUpdateItems(step PlanStep) []AutoUpdateItem {
	if step.Data == nil {
		return nil
	}
	raw, err := json.Marshal(step.Data["items"])
	if err != nil {
		return nil
	}
	var items []AutoUpdateItem
	_ = json.Unmarshal(raw, &items)
	return items
}

// copyServerFile copies a file within a server.
func copyServerFile(ctx context.Context, env *Env, serverID, from, to string) error {
	r, size, err := env.Files.Open(ctx, serverID, from)
	if err != nil {
		return err
	}
	defer r.Close()
	return env.Files.WriteFile(ctx, serverID, to, r, size)
}

func (autoUpdateAction) RunStep(ctx context.Context, env *Env, run *StepRun) (json.RawMessage, error) {
	id := run.Step.ServerID
	running, err := env.Servers.Running(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("checking whether the server runs: %w", err)
	}
	undo := fileUndo{ServerID: id, Policy: RestartNone}
	failed := applyUpdateItems(ctx, env, run, id, autoUpdateItems(run.Step), running, &undo)
	if len(failed) > 0 {
		return undo.raw(), errors.New(strings.Join(failed, "; "))
	}
	return undo.raw(), nil
}

// raw is the undo record of an update step (nil when it changed nothing).
func (u *fileUndo) raw() json.RawMessage {
	if len(u.Moves) == 0 && len(u.Created) == 0 {
		return nil
	}
	raw, _ := json.Marshal(u)
	return raw
}

// applyUpdateItems writes the update items of a step (status update) and records the moves in undo. A running
// server gets replace items staged in the update folder (or left pending without one). It returns the failures.
func applyUpdateItems(ctx context.Context, env *Env, run *StepRun, id string, items []AutoUpdateItem, running bool, undo *fileUndo) []string {
	store := ArtifactsFor(env)
	stamp := runStamp(env)
	var failed []string
	updated := 0
	for _, it := range items {
		if it.Status != AutoUpdateUpdate {
			continue
		}
		fail := func(format string, args ...any) {
			msg := fmt.Sprintf(format, args...)
			run.Logf("%s: %s", it.Plugin, msg)
			failed = append(failed, it.Plugin+": "+msg)
		}
		if _, err := env.Files.Stat(ctx, id, it.File); err != nil {
			if IsNotFound(err) {
				fail("%s is no longer there; plan again", it.File)
			} else {
				fail("%v", err)
			}
			continue
		}
		if _, err := store.Get(it.Artifact); err != nil {
			fail("artifact %s: %v", it.Artifact, err)
			continue
		}
		mode, target := it.Mode, it.Target
		if mode == AutoUpdateModeReplace && running {
			if it.UpdateFolder == "" {
				run.Logf("%s: the server started since the plan; the update stays pending", it.Plugin)
				continue
			}
			mode, target = AutoUpdateModeFolder, path.Join(it.UpdateFolder, path.Base(it.File))
		}
		switch mode {
		case AutoUpdateModeFolder:
			// keep a copy of the current jar: the server swaps it on restart, and a rollback restores it
			keep := backupPath(stamp, it.File)
			if err := copyServerFile(ctx, env, id, it.File, keep); err != nil {
				fail("copying %s to %s: %v", it.File, keep, err)
				continue
			}
			if _, err := env.Files.Stat(ctx, id, target); err == nil {
				prev := backupPath(stamp, target)
				if err := env.Files.Move(ctx, id, target, prev); err != nil {
					fail("moving the staged %s away: %v", target, err)
					continue
				}
				undo.Moves = append(undo.Moves, fileMove{From: prev, To: target})
			}
			if err := copyArtifact(ctx, env, store, it.Artifact, id, target); err != nil {
				fail("writing %s: %v", target, err)
				continue
			}
			undo.Moves = append(undo.Moves, fileMove{From: keep, To: it.File})
			undo.Created = append(undo.Created, target)
			run.Logf("%s %s → %s: wrote %s (applied at the next restart)", it.Plugin, it.From, it.To, target)
		default:
			backup := backupPath(stamp, it.File)
			if err := env.Files.Move(ctx, id, it.File, backup); err != nil {
				fail("moving %s to %s: %v", it.File, backup, err)
				continue
			}
			if err := copyArtifact(ctx, env, store, it.Artifact, id, target); err != nil {
				if merr := env.Files.Move(ctx, id, backup, it.File); merr != nil {
					run.Logf("restoring %s failed: %v", it.File, merr)
				}
				fail("writing %s: %v", target, err)
				continue
			}
			undo.Moves = append(undo.Moves, fileMove{From: backup, To: it.File})
			undo.Created = append(undo.Created, target)
			run.Logf("%s %s → %s: replaced %s with %s (previous jar in %s)", it.Plugin, it.From, it.To, it.File, target, backup)
		}
		updated++
	}
	if updated > 0 {
		InvalidateDetection(id)
	}
	return failed
}

func (autoUpdateAction) UndoStep(ctx context.Context, env *Env, run *StepRun, undo json.RawMessage) error {
	return undoFiles(ctx, env, run, undo)
}

// AutoUpdateSummary is the job summary of an automatic run of a plan.
func AutoUpdateSummary(plan *Plan) string {
	counts := map[string]int{}
	servers := 0
	for _, s := range plan.Steps {
		n := 0
		for _, it := range autoUpdateItems(s) {
			counts[it.Status]++
			if it.Status == AutoUpdateUpdate {
				n++
			}
		}
		if n > 0 {
			servers++
		}
	}
	var parts []string
	if counts[AutoUpdateUpdate] > 0 {
		parts = append(parts, fmt.Sprintf("%d update(s) on %d server(s)", counts[AutoUpdateUpdate], servers))
	} else {
		parts = append(parts, "nothing to update")
	}
	for _, c := range []struct{ status, label string }{
		{AutoUpdateStaged, "staged for restart"}, {AutoUpdatePending, "pending until stopped"},
		{AutoUpdateHeld, "held (major version)"}, {AutoUpdateError, "failed to check"},
	} {
		if counts[c.status] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[c.status], c.label))
		}
	}
	return "automatic plugin update: " + strings.Join(parts, ", ")
}

// planNeedsJob reports whether an automatic plan is worth a job: something to update, or something the
// admin should see (pending, held, failed).
func planNeedsJob(plan *Plan) bool {
	for _, s := range plan.Steps {
		for _, it := range autoUpdateItems(s) {
			switch it.Status {
			case AutoUpdateUpdate, AutoUpdatePending, AutoUpdateHeld, AutoUpdateError:
				return true
			}
		}
	}
	return false
}

// AutoUpdateInterval is panel.network.pluginAutoUpdateHours as a duration (0: off).
func AutoUpdateInterval() time.Duration {
	h := config.NetworkPluginAutoUpdateHours.Value()
	if h <= 0 {
		return 0
	}
	return time.Duration(h) * time.Hour
}

// LastAutoUpdateCheck is the time of the last automatic check: the newer of the runner's last check (also kept
// when it started no job) and the last plugin-autoupdate job.
func (r *Runner) LastAutoUpdateCheck() time.Time {
	r.mu.Lock()
	last := r.autoUpdateChecked
	r.mu.Unlock()
	db := r.Env.DB
	var job models.NetworkJob
	if db.Where("action = ?", ActionPluginAutoUpdate).Order("created_at DESC").Limit(1).Find(&job).Error == nil && job.ID != 0 &&
		job.CreatedAt.After(last) {
		last = job.CreatedAt
	}
	return last
}

func (r *Runner) markAutoUpdateChecked(t time.Time) {
	r.mu.Lock()
	r.autoUpdateChecked = t
	r.mu.Unlock()
}

// RunAutoUpdate checks the tracked plugins once and starts a plugin-autoupdate job when there is something to
// update or to show. It returns the job id (0 when none was started).
func RunAutoUpdate(ctx context.Context, r *Runner) (uint, error) {
	env := r.Env
	r.markAutoUpdateChecked(env.now())
	ok, err := AutoUpdateConfigured(env.DB)
	if err != nil || !ok {
		return 0, err
	}
	req := json.RawMessage(`{}`)
	plan, err := PlanFor(ctx, env, ActionPluginAutoUpdate, req)
	if err != nil {
		return 0, err
	}
	if !planNeedsJob(plan) {
		env.logf("network: automatic plugin update: every tracked plugin is up to date")
		return 0, nil
	}
	summary := AutoUpdateSummary(plan)
	job, err := r.StartPlan(plan, req, 0, summary)
	if err != nil {
		return 0, err
	}
	env.logf("network: started job %d (%s)", job.ID, summary)
	return job.ID, nil
}

// AutoUpdateBlueprintPlugin is a plugin of a blueprint and whether it is tracked.
type AutoUpdateBlueprintPlugin struct {
	Source  string `json:"source"`
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Tracked bool   `json:"tracked"`
}

// AutoUpdateBlueprint is a blueprint with autoUpdate enabled.
type AutoUpdateBlueprint struct {
	ID      uint                        `json:"id"`
	Name    string                      `json:"name"`
	Display string                      `json:"display"`
	Plugins []AutoUpdateBlueprintPlugin `json:"plugins"`
	// Servers are the (not excluded) servers spun up from the blueprint.
	Servers []string `json:"servers"`
}

// AutoUpdateServer is one server of the last automatic run.
type AutoUpdateServer struct {
	ServerID  string `json:"serverId"`
	Name      string `json:"name"`
	Blueprint string `json:"blueprint"`
	// Status is the job step's status (success, skipped, failed, ...).
	Status string           `json:"status"`
	Items  []AutoUpdateItem `json:"items"`
}

// AutoUpdatePendingItem is an update that waits: pending (server running), staged (restart) or held (major).
type AutoUpdatePendingItem struct {
	ServerID string `json:"serverId"`
	Name     string `json:"name"`
	AutoUpdateItem
}

// AutoUpdateStatus is GET /api/network/autoupdate.
type AutoUpdateStatus struct {
	// IntervalHours is panel.network.pluginAutoUpdateHours (0: automatic runs are off).
	IntervalHours int `json:"intervalHours"`
	// LastCheck is the last automatic or manual run; NextCheck when the ticker runs next (absent when off).
	LastCheck *time.Time `json:"lastCheck,omitempty"`
	NextCheck *time.Time `json:"nextCheck,omitempty"`
	// LastJob is the last plugin-autoupdate job.
	LastJob    *JobView              `json:"lastJob,omitempty"`
	Blueprints []AutoUpdateBlueprint `json:"blueprints"`
	// Servers and Pending come from the last job's plan.
	Servers []AutoUpdateServer      `json:"servers"`
	Pending []AutoUpdatePendingItem `json:"pending"`
}

// AutoUpdateStatusOf reads the auto-update configuration and the result of the last run.
func AutoUpdateStatusOf(r *Runner, now time.Time) (*AutoUpdateStatus, error) {
	db := r.Env.DB
	st := &AutoUpdateStatus{IntervalHours: config.NetworkPluginAutoUpdateHours.Value(), Blueprints: []AutoUpdateBlueprint{},
		Servers: []AutoUpdateServer{}, Pending: []AutoUpdatePendingItem{}}
	if st.IntervalHours < 0 {
		st.IntervalHours = 0
	}
	var rows []models.NetworkBlueprint
	if err := db.Order("name").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows {
		var spec BlueprintSpec
		if r.RawSpec == "" || json.Unmarshal([]byte(r.RawSpec), &spec) != nil || spec.AutoUpdate == nil || !spec.AutoUpdate.Enabled {
			continue
		}
		b := AutoUpdateBlueprint{ID: r.ID, Name: r.Name, Display: r.Display, Plugins: []AutoUpdateBlueprintPlugin{}, Servers: []string{}}
		for _, p := range spec.Plugins {
			b.Plugins = append(b.Plugins, AutoUpdateBlueprintPlugin{Source: p.Source, ID: firstNonEmpty(p.ID, p.URL, p.SHA256), Name: p.Name, Tracked: spec.Tracks(p)})
		}
		if err := db.Model(&models.NetworkMember{}).Where("blueprint_id = ? AND excluded = ?", r.ID, false).Order("server_id").
			Pluck("server_id", &b.Servers).Error; err != nil {
			return nil, err
		}
		st.Blueprints = append(st.Blueprints, b)
	}

	if last := r.LastAutoUpdateCheck(); !last.IsZero() {
		l := last.UTC()
		st.LastCheck = &l
	}
	if every := AutoUpdateInterval(); every > 0 {
		next := now.UTC()
		if st.LastCheck != nil && st.LastCheck.Add(every).After(next) {
			next = st.LastCheck.Add(every)
		}
		st.NextCheck = &next
	}

	var job models.NetworkJob
	if err := db.Where("action = ?", ActionPluginAutoUpdate).Order("created_at DESC").Limit(1).Find(&job).Error; err != nil {
		return nil, err
	}
	if job.ID == 0 {
		return st, nil
	}
	var steps []models.NetworkJobStep
	if err := db.Where("job_id = ?", job.ID).Order("id").Find(&steps).Error; err != nil {
		return nil, err
	}
	v := jobView(&job, steps, false)
	st.LastJob = &v
	var stored jobRequest
	if json.Unmarshal([]byte(job.RawRequest), &stored) != nil || stored.Plan == nil {
		return st, nil
	}
	for i, s := range stored.Plan.Steps {
		items := autoUpdateItems(s)
		bp, _ := s.Data["blueprint"].(string)
		srv := AutoUpdateServer{ServerID: s.ServerID, Name: s.Name, Blueprint: bp, Items: items}
		if srv.Items == nil {
			srv.Items = []AutoUpdateItem{}
		}
		if i < len(steps) {
			srv.Status = steps[i].Status
		}
		st.Servers = append(st.Servers, srv)
		for _, it := range items {
			switch it.Status {
			case AutoUpdatePending, AutoUpdateStaged, AutoUpdateHeld:
				st.Pending = append(st.Pending, AutoUpdatePendingItem{ServerID: s.ServerID, Name: s.Name, AutoUpdateItem: it})
			}
		}
	}
	return st, nil
}
