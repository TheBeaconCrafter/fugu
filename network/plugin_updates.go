package network

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// One-shot plugin updates: GET /api/network/plugins/updates lists, for every installed plugin on every server,
// where it comes from (plugin_registry.go) and the newest compatible release; the action plugin-update updates
// plugins by name ("luckperms", or all) without a catalog choice. The source is picked per server, so LuckPerms
// gets the Bukkit jar on Paper and the Velocity jar on Velocity.
//
// Safety: an update never crosses a major version unless allowMajor; a release whose gameVersions do not list
// the server's Minecraft version is skipped (GitHub releases have none and count as compatible); the downloaded
// jar must be the installed plugin (same descriptor id), else the item is "mismatch".

// ActionPluginUpdate is the one-shot plugin update action.
const ActionPluginUpdate = "plugin-update"

// Statuses of a PluginUpdateInfo in the updates list.
const (
	UpdateAvailable  = "update"
	UpdateHeld       = "held"
	UpdateCurrent    = "current"
	UpdateUnknown    = "unknown"
	UpdateUnresolved = "unresolved"
	UpdateNone       = "none"
	UpdateError      = "error"
)

var reVersionNumber = regexp.MustCompile(`\d+(?:\.\d+)+|\d+`)

var reCommitVersion = regexp.MustCompile(`(?i)^(?:git-)?[0-9a-f]{7,40}$`)

// IsCommitVersion reports a version that is a commit hash ("d77e669b"): such builds are told apart by the
// sha256 of their jar, not by their version.
func IsCommitVersion(v string) bool {
	v = strings.TrimSpace(v)
	return reCommitVersion.MatchString(v) && strings.IndexFunc(v, func(r rune) bool { return r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F' }) >= 0
}

// VersionNumber extracts the comparable version number of a catalog version or tag ("v5.5.95-bukkit" ->
// "5.5.95", "TAB.v6.2.1" -> "6.2.1"); "" when it has none.
func VersionNumber(v string) string {
	return reVersionNumber.FindString(v)
}

// PluginUpdateInfo is one installed plugin on one server in the updates list.
type PluginUpdateInfo struct {
	ServerID string `json:"serverId"`
	Server   string `json:"server"`
	Software string `json:"software"`
	// MC is the server's Minecraft version ("" for proxies or when unknown).
	MC string `json:"mc,omitempty"`
	// Plugin is the descriptor id (as in the plugin matrix), Name its display name, File the jar.
	Plugin    string `json:"plugin"`
	Name      string `json:"name"`
	File      string `json:"file"`
	Installed string `json:"installed"`
	PluginResolution
	// Latest is the newest compatible release (any major), Target the newest one an update installs without
	// allowMajor (same major version as installed).
	Latest *CandidateVersion `json:"latest,omitempty"`
	Target *CandidateVersion `json:"target,omitempty"`
	// Major is set when Latest is a newer major version than installed.
	Major bool `json:"major"`
	// Status is update, held (only a major update is newer), current, unknown (versions cannot be compared),
	// unresolved (no source), none (no release for the platform and Minecraft version) or error.
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
	// installedSHA256 is the sha256 of the installed jar.
	installedSHA256 string
}

// PluginUpdateSummary is one plugin across servers.
type PluginUpdateSummary struct {
	Plugin  string `json:"plugin"`
	Name    string `json:"name"`
	Logical string `json:"logical,omitempty"`
	Servers int    `json:"servers"`
	// Updates counts servers with status update, Held those with only a major update.
	Updates int `json:"updates"`
	Held    int `json:"held"`
	// Unresolved counts servers without a source.
	Unresolved int `json:"unresolved"`
}

// PluginUpdates is GET /api/network/plugins/updates.
type PluginUpdates struct {
	CheckedAt time.Time             `json:"checkedAt"`
	Items     []PluginUpdateInfo    `json:"items"`
	Plugins   []PluginUpdateSummary `json:"plugins"`
	Warnings  []string              `json:"warnings"`
	// Unchecked lists the servers whose plugins could not be read (their detection failed, e.g. while the
	// node's daemon starts), so "nothing to update" is not claimed for them.
	Unchecked []UncheckedServer `json:"unchecked"`
}

// UncheckedServer is a server whose plugins could not be read.
type UncheckedServer struct {
	ServerID string `json:"serverId"`
	Server   string `json:"server"`
	Message  string `json:"message"`
}

// PluginUpdatesOptions filter the updates list.
type PluginUpdatesOptions struct {
	// Servers limits the servers (ids); empty: every member.
	Servers []string
	// Plugins limits the plugins (descriptor ids or names, case-insensitive); empty: all.
	Plugins []string
	// Search lets unknown plugins be matched by a catalog search (at most MaxUpdateSearches of them).
	Search bool
}

// MaxUpdateSearches bounds the catalog searches of one updates list.
const MaxUpdateSearches = 40

// pluginWanted reports whether a plugin matches a list of ids or names ("all" or empty: every plugin).
func pluginWanted(list []string, p *PluginInfo, logical string) bool {
	if len(list) == 0 {
		return true
	}
	for _, w := range list {
		w = strings.ToLower(strings.TrimSpace(w))
		if w == "all" || w == p.ID || normName(w) == normName(p.Name) || (logical != "" && w == logical) {
			return true
		}
	}
	return false
}

type updateGroupKey struct{ plugin, software, mc string }

type updateGroupResult struct {
	res      PluginResolution
	versions []CatalogPluginVersion
	err      error
	// ident is the plugin the group resolves; search is set when it is looked up in the catalogs (an unknown
	// plugin among the first MaxUpdateSearches), warnings are that search's.
	ident    PluginIdent
	search   bool
	warnings []string
}

// candidateOf turns a catalog version into its short form.
func candidateOf(v *CatalogPluginVersion) *CandidateVersion {
	c := &CandidateVersion{Version: v.Version, Number: VersionNumber(v.Version), Channel: v.Channel, FileName: v.FileName,
		Published: v.Published, GameVersions: v.GameVersions}
	if v.Source == PluginSourceInfernalSuite || IsCommitVersion(v.Version) {
		// a build id or commit is not a version number
		c.Number = ""
	}
	return c
}

// compatibleReleases filters catalog versions: downloadable, stable (or prerelease when allowed), listing the
// Minecraft version when they list any.
func compatibleReleases(versions []CatalogPluginVersion, mc string, prerelease bool) []*CatalogPluginVersion {
	var out []*CatalogPluginVersion
	for i := range versions {
		v := &versions[i]
		if v.URL == "" || !acceptChannel(v.Channel, prerelease) {
			continue
		}
		if mc != "" && len(v.GameVersions) > 0 && !containsString(v.GameVersions, mc) {
			continue
		}
		out = append(out, v)
	}
	return out
}

// classifyUpdate fills Latest, Target, Major and Status from the compatible releases (newest first).
func classifyUpdate(it *PluginUpdateInfo, cands []*CatalogPluginVersion) {
	if len(cands) == 0 {
		it.Status = UpdateNone
		if it.Message == "" {
			it.Message = "no release for " + firstNonEmpty(it.Software, "this software")
			if it.MC != "" {
				it.Message += " " + it.MC
			}
		}
		return
	}
	it.Latest = candidateOf(cands[0])
	if sha := it.installedSHA256; sha != "" {
		if strings.EqualFold(cands[0].SHA256, sha) {
			it.Target, it.Status = it.Latest, UpdateCurrent
			return
		}
		if IsCommitVersion(it.Installed) && cands[0].SHA256 != "" {
			// builds versioned by commit: any other newest jar is the update
			it.Target, it.Status = it.Latest, UpdateAvailable
			return
		}
	}
	installed := VersionNumber(it.Installed)
	if installed == "" || it.Latest.Number == "" {
		it.Status, it.Message = UpdateUnknown, fmt.Sprintf("versions %q and %q cannot be compared", it.Installed, it.Latest.Version)
		return
	}
	major, okI := majorOf(installed)
	// the newest release of the installed major version
	for _, c := range cands {
		n := VersionNumber(c.Version)
		if cm, ok := majorOf(n); ok && okI && cm == major {
			it.Target = candidateOf(c)
			break
		}
	}
	lm, _ := majorOf(it.Latest.Number)
	it.Major = okI && lm > major && compareVersions(it.Latest.Number, installed) > 0
	switch {
	case it.Target != nil && compareVersions(it.Target.Number, installed) > 0:
		it.Status = UpdateAvailable
		if it.Major {
			it.Message = fmt.Sprintf("%s is a major update (allowMajor)", it.Latest.Number)
		}
	case it.Major:
		it.Status, it.Message = UpdateHeld, fmt.Sprintf("%s is a major update; update with allowMajor", it.Latest.Number)
	default:
		it.Status = UpdateCurrent
		if compareVersions(installed, it.Latest.Number) > 0 {
			it.Message = fmt.Sprintf("installed %s is newer than the newest release %s", installed, it.Latest.Number)
		}
	}
}

// ListPluginUpdates builds the updates list. Catalog lookups are shared by servers with the same plugin,
// software and Minecraft version (and cached by the catalog for 10 minutes); the lookups of different plugins
// run in parallel (CatalogConcurrency).
func ListPluginUpdates(ctx context.Context, env *Env, inv *Inventory, opts PluginUpdatesOptions) (*PluginUpdates, error) {
	out := &PluginUpdates{CheckedAt: env.now().UTC(), Items: []PluginUpdateInfo{}, Plugins: []PluginUpdateSummary{}, Warnings: []string{}, Unchecked: []UncheckedServer{}}
	only := map[string]bool{}
	for _, id := range opts.Servers {
		if id = strings.TrimSpace(id); id != "" {
			only[id] = true
		}
	}
	resolver := newPluginResolver(env.DB)
	groups := map[updateGroupKey]*updateGroupResult{}
	var groupOrder []*updateGroupResult
	searches := 0
	// 1. the items and their groups, resolved without the catalogs (mappings, registry, blueprints)
	for i := range inv.Members {
		m := &inv.Members[i]
		if len(only) > 0 && !only[m.ServerID] {
			continue
		}
		d := inv.Detections[m.ServerID]
		if d == nil {
			continue
		}
		if d.Error != "" {
			out.Unchecked = append(out.Unchecked, UncheckedServer{ServerID: m.ServerID, Server: m.Name, Message: d.Error})
			continue
		}
		mc := m.Version
		if IsProxySoftware(m.Software) {
			mc = ""
		}
		for _, list := range [][]PluginInfo{d.Plugins, d.Mods} {
			for j := range list {
				p := &list[j]
				if p.Error != "" {
					continue
				}
				known := FindKnownPlugin(p.ID)
				logical := ""
				if known != nil {
					logical = known.Key
				}
				if !pluginWanted(opts.Plugins, p, logical) {
					continue
				}
				key := updateGroupKey{p.ID, m.Software, mc}
				if groups[key] == nil {
					g := &updateGroupResult{ident: PluginIdent{ID: p.ID, Name: p.Name, Software: m.Software, MC: mc}}
					g.res, g.err = resolver.resolve(g.ident)
					if opts.Search && searches < MaxUpdateSearches && g.err == nil && needsSearch(g.res) {
						searches++
						g.search = true
					}
					groups[key] = g
					groupOrder = append(groupOrder, g)
				}
				out.Items = append(out.Items, PluginUpdateInfo{ServerID: m.ServerID, Server: m.Name, Software: m.Software, MC: mc, Plugin: p.ID,
					Name: p.Name, File: p.File, Installed: p.Version, installedSHA256: p.SHA256})
			}
		}
	}
	// 2. the catalog searches and version lists, in parallel
	forEachParallel(len(groupOrder), CatalogConcurrency, func(i int) {
		g := groupOrder[i]
		if g.search {
			_, g.warnings = searchResolve(ctx, env, g.ident, &g.res)
		}
		if g.err == nil && g.res.Source != nil {
			q := PluginQueryFor(*g.res.Source, g.ident.Software, g.ident.MC)
			g.versions, g.err = CatalogFor(env).PluginVersions(ctx, g.res.Source.Source, g.res.Source.ID, q)
		}
	})
	warned := map[string]bool{}
	for _, g := range groupOrder {
		for _, w := range g.warnings {
			if !warned[w] {
				warned[w] = true
				out.Warnings = append(out.Warnings, w)
			}
		}
	}
	// 3. the status of every item
	for i := range out.Items {
		it := &out.Items[i]
		g := groups[updateGroupKey{it.Plugin, it.Software, it.MC}]
		it.PluginResolution = g.res
		switch {
		case g.err != nil:
			it.Status, it.Message = UpdateError, g.err.Error()
		case g.res.Source == nil:
			it.Status = UpdateUnresolved
			if it.Message == "" {
				it.Message = "no known source; pick one with POST /api/network/plugins/resolve and remember it"
			}
		default:
			prerelease := g.res.Source.Prerelease
			classifyUpdate(it, compatibleReleases(g.versions, it.MC, prerelease))
		}
	}
	if searches >= MaxUpdateSearches && opts.Search {
		out.Warnings = append(out.Warnings, fmt.Sprintf("only the first %d unknown plugins were searched", MaxUpdateSearches))
	}
	sort.SliceStable(out.Items, func(i, j int) bool {
		if out.Items[i].Plugin != out.Items[j].Plugin {
			return out.Items[i].Plugin < out.Items[j].Plugin
		}
		return out.Items[i].Server < out.Items[j].Server
	})
	byPlugin := map[string]*PluginUpdateSummary{}
	var order []string
	for _, it := range out.Items {
		s := byPlugin[it.Plugin]
		if s == nil {
			s = &PluginUpdateSummary{Plugin: it.Plugin, Name: it.Name, Logical: it.Logical}
			byPlugin[it.Plugin] = s
			order = append(order, it.Plugin)
		}
		s.Servers++
		switch it.Status {
		case UpdateAvailable:
			s.Updates++
		case UpdateHeld:
			s.Held++
		case UpdateUnresolved:
			s.Unresolved++
		}
	}
	for _, k := range order {
		out.Plugins = append(out.Plugins, *byPlugin[k])
	}
	return out, nil
}

// PluginUpdateRequest is the request of plugin-update.
type PluginUpdateRequest struct {
	// Selector limits the servers (default: every member).
	Selector *Selector `json:"selector,omitempty"`
	// Plugins are descriptor ids, names or registry keys ("luckperms"); "all" (or All) updates every plugin
	// with a source.
	Plugins []string `json:"plugins,omitempty"`
	All     bool     `json:"all,omitempty"`
	// AllowMajor lets updates cross a major version.
	AllowMajor bool `json:"allowMajor,omitempty"`
	// Search lets plugins without a remembered, known or blueprint source use an exact-name catalog search
	// match (confidence medium). Low-confidence matches are never used.
	Search bool `json:"search,omitempty"`
	// RestartOptions: with restart or when-empty, running servers are stopped, updated and started again;
	// with none (default) running Paper servers get the jar in their update folder and running proxies stay
	// pending.
	RestartOptions
	// Backup runs a server backup (like "back up now") before the plugins are replaced; the step fails without
	// touching the server when the backup fails.
	Backup bool `json:"backup,omitempty"`
}

type pluginUpdateAction struct{}

func init() { RegisterAction(pluginUpdateAction{}) }

func (pluginUpdateAction) Name() string { return ActionPluginUpdate }

func (pluginUpdateAction) Plan(ctx context.Context, env *Env, raw json.RawMessage) (*Plan, error) {
	var req PluginUpdateRequest
	if err := decodeRequest(raw, &req); err != nil {
		return nil, err
	}
	if err := req.RestartOptions.validate(); err != nil {
		return nil, err
	}
	plugins := req.Plugins
	if req.All {
		plugins = nil
	} else if len(plugins) == 0 {
		return nil, Invalid("name the plugins to update, or all")
	}
	if len(plugins) > 200 {
		return nil, Invalid("at most 200 plugins")
	}
	var inv *Inventory
	var ids []string
	var err error
	if req.Selector != nil {
		if inv, ids, err = planTargets(ctx, env, *req.Selector); err != nil {
			return nil, err
		}
	} else {
		if inv, err = inventoryFor(ctx, env); err != nil {
			return nil, err
		}
		for _, m := range inv.Members {
			ids = append(ids, m.ServerID)
		}
	}
	policy := req.RestartOptions.policy()
	// 1. the servers and the plugins to look at
	type planServer struct {
		m            *MemberView
		running      bool
		updateFolder string
		plugins      []*PluginInfo
	}
	var servers []*planServer
	matched := false
	for _, id := range ids {
		m := inv.Member(id)
		d := inv.Detections[id]
		if m == nil || d == nil {
			continue
		}
		ps := &planServer{m: m, running: m.Running != nil && *m.Running}
		for _, list := range [][]PluginInfo{d.Plugins, d.Mods} {
			for j := range list {
				p := &list[j]
				if p.Error != "" {
					continue
				}
				known := FindKnownPlugin(p.ID)
				logical := ""
				if known != nil {
					logical = known.Key
				}
				if !pluginWanted(plugins, p, logical) {
					continue
				}
				matched = true
				ps.plugins = append(ps.plugins, p)
			}
		}
		servers = append(servers, ps)
	}
	// 2. every plugin is resolved and evaluated at the same time (bounded); the results keep their order
	type planEval struct {
		server int
		p      *PluginInfo
		res    PluginResolution
		err    error
		item   AutoUpdateItem
	}
	var evals []*planEval
	for i, ps := range servers {
		for _, p := range ps.plugins {
			evals = append(evals, &planEval{server: i, p: p})
		}
	}
	forEachParallel(len(servers), CatalogConcurrency, func(i int) {
		if ps := servers[i]; isBukkitFamily(ps.m.Software) {
			ps.updateFolder = bukkitUpdateFolder(ctx, env, ps.m.ServerID)
		}
	})
	resolver := newPluginResolver(env.DB)
	forEachParallel(len(evals), CatalogConcurrency, func(k int) {
		e := evals[k]
		ps, p := servers[e.server], e.p
		ident := PluginIdent{ID: p.ID, Name: p.Name, Software: ps.m.Software, MC: ps.m.Version}
		if req.Search {
			e.res, _, _, e.err = resolver.resolveWithSearch(ctx, env, ident)
		} else {
			e.res, e.err = resolver.resolve(ident)
		}
		if e.err != nil || e.res.Source == nil || confidenceRank(e.res.Confidence) < confidenceRank(ConfidenceMedium) {
			return
		}
		bp := BlueprintPlugin{Source: e.res.Source.Source, ID: e.res.Source.ID, Asset: e.res.Source.Asset, Prerelease: e.res.Source.Prerelease, Name: p.Name}
		e.item = evaluatePluginUpdate(ctx, env, inv, ps.m, bp, updateOptions{running: ps.running, updateFolder: ps.updateFolder, expectID: p.ID,
			allowMajor: req.AllowMajor, restart: policy != RestartNone})
	})
	for _, e := range evals {
		if e.err != nil {
			return nil, e.err
		}
	}
	// 3. the steps
	plan := &Plan{Steps: []PlanStep{}}
	next := 0
	for i, ps := range servers {
		m, id, running := ps.m, ps.m.ServerID, ps.running
		step := PlanStep{ServerID: id, Name: m.Name, Changes: []Change{}}
		items := []AutoUpdateItem{}
		updates := 0
		for ; next < len(evals) && evals[next].server == i; next++ {
			e := evals[next]
			p, res := e.p, e.res
			if res.Source == nil || confidenceRank(res.Confidence) < confidenceRank(ConfidenceMedium) {
				msg := firstNonEmpty(res.Message, "no remembered or known source")
				if res.Source != nil {
					msg = fmt.Sprintf("only a %s-confidence match (%s %s); remember a mapping first", res.Confidence, res.Source.Source, res.Source.ID)
				}
				it := AutoUpdateItem{Plugin: p.Name, PluginID: p.ID, Status: AutoUpdateNone, From: p.Version, File: p.File, Message: msg}
				items = append(items, it)
				if len(plugins) > 0 {
					step.Notes = append(step.Notes, fmt.Sprintf("%s: %s", p.Name, msg))
				}
				continue
			}
			it := e.item
			switch it.Status {
			case AutoUpdateUpdate:
				updates++
				if it.Mode == AutoUpdateModeFolder {
					step.Changes = append(step.Changes, Change{Kind: "plugin", Path: it.Target,
						Summary: fmt.Sprintf("%s %s → %s (in %s/, applied at the next restart)", it.Plugin, it.From, it.To, it.UpdateFolder)})
				} else {
					step.Changes = append(step.Changes, Change{Kind: "plugin", Path: it.Target, Summary: fmt.Sprintf("%s %s → %s", it.Plugin, it.From, it.To)},
						Change{Kind: "file", Path: it.File, Summary: "the current jar is moved to " + PreviousFolder + "/<time>/" + it.File})
				}
			case AutoUpdateError, AutoUpdateMismatch:
				plan.Warnings = append(plan.Warnings, fmt.Sprintf("%s: %s: %s", m.Name, it.Plugin, it.Message))
				step.Notes = append(step.Notes, fmt.Sprintf("%s (%s): %s", it.Plugin, it.Status, it.Message))
			case AutoUpdateCurrent:
			default:
				step.Notes = append(step.Notes, fmt.Sprintf("%s (%s): %s", it.Plugin, it.Status, it.Message))
			}
			items = append(items, it)
		}
		if len(items) == 0 {
			continue
		}
		step.Data = map[string]any{"items": items}
		if req.Backup && updates > 0 {
			step.Changes = append([]Change{{Kind: "backup", Summary: "back up the server first (" + backupWhere(env, id) + ")"}}, step.Changes...)
		}
		if updates == 0 {
			step.Skip = true
			if len(step.Notes) == 0 {
				step.Notes = append(step.Notes, "Nothing to update.")
			}
		} else if note, change := runningNote(running, policy); note != "" && policy != RestartNone {
			step.Notes = append(step.Notes, note)
			if change != nil {
				step.Changes = append(step.Changes, *change)
			}
		}
		plan.Steps = append(plan.Steps, step)
	}
	if !matched && len(plugins) > 0 {
		return nil, Invalid("no selected server has %s", strings.Join(plugins, ", "))
	}
	return plan, nil
}

func (pluginUpdateAction) RunStep(ctx context.Context, env *Env, run *StepRun) (json.RawMessage, error) {
	var req PluginUpdateRequest
	if err := json.Unmarshal(run.Request, &req); err != nil {
		return nil, err
	}
	id := run.Step.ServerID
	items := autoUpdateItems(run.Step)
	policy := req.RestartOptions.policy()
	undo := fileUndo{ServerID: id, Policy: policy}
	replace := false
	for _, it := range items {
		replace = replace || it.Status == AutoUpdateUpdate && it.Mode == AutoUpdateModeReplace
	}
	running, err := env.Servers.Running(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("checking whether the server runs: %w", err)
	}
	wasRunning := false
	if running && replace && policy != RestartNone {
		if wasRunning, err = stopForReplace(ctx, env, run, id, req.RestartOptions); err != nil {
			return nil, err
		}
		running = false
	}
	if req.Backup {
		if err := runServerBackup(ctx, env, run, id); err != nil {
			_ = startAfterReplace(ctx, env, run, id, wasRunning, policy)
			return nil, fmt.Errorf("backup before the update: %w; the server was not changed", err)
		}
	}
	failed := applyUpdateItems(ctx, env, run, id, items, running, &undo)
	if err := startAfterReplace(ctx, env, run, id, wasRunning, policy); err != nil {
		failed = append(failed, err.Error())
	}
	if len(failed) > 0 {
		return undo.raw(), errors.New(strings.Join(failed, "; "))
	}
	return undo.raw(), nil
}

func (pluginUpdateAction) UndoStep(ctx context.Context, env *Env, run *StepRun, undo json.RawMessage) error {
	return undoFiles(ctx, env, run, undo)
}
