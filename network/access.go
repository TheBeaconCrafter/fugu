package network

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Access: BeaconLabsVelocity server guard (servers.yml on every proxy) plus LuckPerms groups
// (docs/features/network.md, Access).

// Access rules as GET /access reports them.
const (
	AccessAlways     = "always-allowed"
	AccessPermission = "permission"
	AccessDefault    = "default"
)

// Access modes an access-apply request sets.
const (
	AccessModeOpen       = "open"
	AccessModePermission = "permission"
	AccessModeDefault    = "default"
)

// AccessProxy is a proxy as the access view shows it.
type AccessProxy struct {
	ServerID   string `json:"serverId"`
	Name       string `json:"name"`
	BeaconLabs bool   `json:"beaconlabs"`
	// GuardDefault is ALLOW or BLOCK: what happens to servers without a rule.
	GuardDefault string `json:"guardDefault,omitempty"`
	GuardFile    string `json:"guardFile,omitempty"`
	// LuckPerms is the storage type ("" without LuckPerms); LuckPermsReadable tells whether groups were read.
	LuckPerms         string   `json:"luckperms,omitempty"`
	LuckPermsReadable bool     `json:"luckpermsReadable"`
	Notes             []string `json:"notes,omitempty"`
	Error             string   `json:"error,omitempty"`
}

// AccessEntry is the access of one proxy server name.
type AccessEntry struct {
	Name     string `json:"name"`
	ServerID string `json:"serverId,omitempty"`
	// Rule is always-allowed, permission or default (taken from the first proxy with BeaconLabsVelocity).
	Rule       string `json:"rule"`
	Permission string `json:"permission,omitempty"`
	// Effective is what players without the permission get: allowed or blocked.
	Effective string `json:"effective"`
	// Groups are the LuckPerms groups that have the permission; GroupsKnown is false when LuckPerms storage
	// cannot be read (database storage).
	Groups      []string `json:"groups"`
	GroupsKnown bool     `json:"groupsKnown"`
	// Proxies lists the proxies (server ids) that have the name in their server list.
	Proxies []string `json:"proxies"`
	// Rules has the rule per proxy (server id) when the proxies disagree.
	Rules map[string]string `json:"rules,omitempty"`
}

// AccessView is GET /api/network/access.
type AccessView struct {
	Proxies []AccessProxy `json:"proxies"`
	Entries []AccessEntry `json:"entries"`
	Notes   []string      `json:"notes,omitempty"`
}

// GetAccess reads servers.yml and LuckPerms of every proxy.
func GetAccess(ctx context.Context, env *Env) (*AccessView, error) {
	inv, err := BuildInventory(ctx, env)
	if err != nil {
		return nil, err
	}
	view := &AccessView{Proxies: []AccessProxy{}, Entries: []AccessEntry{}}
	guards := map[string]*BeaconLabsGuard{}
	var guardOrder []string
	var lp *luckPermsInfo
	entries := map[string]*AccessEntry{}
	entry := func(name string) *AccessEntry {
		e, ok := entries[name]
		if !ok {
			e = &AccessEntry{Name: name, Groups: []string{}, Proxies: []string{}}
			if m := inv.Member(name); m != nil {
				e.ServerID = m.ServerID
			}
			entries[name] = e
		}
		return e
	}
	for _, p := range inv.Proxies {
		ap := AccessProxy{ServerID: p.ServerID, Name: p.Name, BeaconLabs: p.BeaconLabs != nil}
		for _, s := range p.Servers {
			e := entry(s.Name)
			e.Proxies = append(e.Proxies, p.ServerID)
		}
		if ap.BeaconLabs {
			ap.GuardFile = guardPath()
			data, err := env.Files.ReadFile(ctx, p.ServerID, ap.GuardFile, MaxTextFile)
			if err != nil && !IsNotFound(err) {
				ap.Error = err.Error()
			} else {
				if IsNotFound(err) {
					ap.Notes = append(ap.Notes, "servers.yml does not exist yet; access-apply creates it")
				}
				g, perr := parseGuard(data)
				if perr != nil {
					ap.Error = perr.Error()
				} else {
					guards[p.ServerID] = g
					guardOrder = append(guardOrder, p.ServerID)
					ap.GuardDefault = g.DefaultAction
					for _, a := range g.AlwaysAllowed {
						entry(a)
					}
					for n := range g.Permissions {
						entry(n)
					}
				}
			}
		}
		if info := readLuckPerms(ctx, env, p.ServerID); info != nil {
			ap.LuckPerms = info.Storage
			ap.LuckPermsReadable = info.Readable
			if info.Note != "" {
				ap.Notes = append(ap.Notes, info.Note)
			}
			if lp == nil || (!lp.Readable && info.Readable) {
				lp = info
			}
		}
		view.Proxies = append(view.Proxies, ap)
	}
	if len(guardOrder) == 0 {
		view.Notes = append(view.Notes, "no proxy has BeaconLabsVelocity: every server is reachable by everyone the proxy lets in")
	}
	if lp == nil {
		view.Notes = append(view.Notes, "no proxy has LuckPerms")
	} else if !lp.Readable {
		view.Notes = append(view.Notes, "LuckPerms groups are unknown: "+lp.Note)
	}
	for _, e := range entries {
		e.Rule, e.Effective = AccessDefault, "allowed"
		for i, id := range guardOrder {
			rule, perm := guardRule(guards[id], e.Name)
			if i == 0 {
				e.Rule, e.Permission = rule, perm
				switch {
				case rule == AccessAlways:
					e.Effective = "allowed"
				case rule == AccessPermission:
					e.Effective = "permission"
				case guards[id].DefaultAction == "BLOCK":
					e.Effective = "blocked"
				}
			}
			if rule != e.Rule {
				if e.Rules == nil {
					e.Rules = map[string]string{}
				}
			}
		}
		if e.Rules != nil {
			for _, id := range guardOrder {
				e.Rules[id], _ = guardRule(guards[id], e.Name)
			}
		}
		if e.Permission != "" && lp != nil && lp.Readable {
			e.Groups, e.GroupsKnown = lp.groupsWith(e.Permission), true
		}
		view.Entries = append(view.Entries, *e)
	}
	sort.Slice(view.Entries, func(i, j int) bool { return view.Entries[i].Name < view.Entries[j].Name })
	return view, nil
}

// AccessEntryRequest sets the access of one proxy server name.
type AccessEntryRequest struct {
	Name string `json:"name"`
	// Mode is open (always-allowed), permission or default (no rule: the guard's default action applies).
	Mode string `json:"mode"`
	// Permission defaults to beaconlabs.server.<name> in permission mode.
	Permission string `json:"permission,omitempty"`
	// Groups are LuckPerms groups that get the permission.
	Groups []string `json:"groups,omitempty"`
}

// AccessApplyRequest is the request of the access-apply action.
type AccessApplyRequest struct {
	Entries []AccessEntryRequest `json:"entries"`
	// Proxies (server ids or names) to write servers.yml on; default every proxy with BeaconLabsVelocity.
	Proxies []string `json:"proxies,omitempty"`
	// LuckPermsProxy runs the lpv commands (storage is shared); default the first proxy with LuckPerms.
	LuckPermsProxy string `json:"luckpermsProxy,omitempty"`
}

var (
	proxyNamePattern  = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)
	permissionPattern = regexp.MustCompile(`^[A-Za-z0-9_.*-]{1,200}$`)
	lpGroupPattern    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

func (r *AccessEntryRequest) normalize() error {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" || strings.ContainsAny(r.Name, " \t\r\n\"'") || len(r.Name) > 100 {
		return Invalid("invalid server name %q", r.Name)
	}
	switch r.Mode {
	case AccessModeOpen, AccessModeDefault:
		r.Permission = ""
	case AccessModePermission:
		if r.Permission == "" {
			r.Permission = "beaconlabs.server." + strings.ToLower(r.Name)
		}
		if !permissionPattern.MatchString(r.Permission) {
			return Invalid("invalid permission %q", r.Permission)
		}
	default:
		return Invalid("mode of %s must be open, permission or default", r.Name)
	}
	for _, g := range r.Groups {
		if !lpGroupPattern.MatchString(g) {
			return Invalid("invalid LuckPerms group %q", g)
		}
	}
	if len(r.Groups) > 0 && r.Mode != AccessModePermission {
		return Invalid("groups need permission mode (%s)", r.Name)
	}
	return nil
}

// guardStep is the data of a step that patches servers.yml on a proxy.
type guardStep struct {
	Path    string  `json:"path"`
	Patches []Patch `json:"patches"`
	Create  bool    `json:"create,omitempty"`
	Reload  bool    `json:"reload"`
}

// luckPermsStep runs lpv commands on one proxy; Undo are the commands that revert them.
type luckPermsStep struct {
	Commands []string `json:"commands"`
	Undo     []string `json:"undo,omitempty"`
}

// planAccess plans servers.yml changes on proxies and LuckPerms commands for entries.
func planAccess(ctx context.Context, env *Env, inv *Inventory, entries []AccessEntryRequest, proxyRefs []string, lpRef string) ([]PlanStep, []string, error) {
	var warnings []string
	proxies, err := pickProxies(inv, proxyRefs, func(p *ProxyView) bool { return p.BeaconLabs != nil })
	if err != nil {
		return nil, nil, err
	}
	var steps []PlanStep
	needsGuard := false
	for _, e := range entries {
		needsGuard = needsGuard || e.Mode != ""
	}
	if len(proxies) == 0 && needsGuard {
		warnings = append(warnings, "no proxy has BeaconLabsVelocity: the server guard is not changed")
	}
	for _, p := range proxies {
		if p.BeaconLabs == nil {
			warnings = append(warnings, fmt.Sprintf("%s has no BeaconLabsVelocity, skipped", p.Name))
			continue
		}
		gpath := guardPath()
		data, err := env.Files.ReadFile(ctx, p.ServerID, gpath, MaxTextFile)
		create := false
		if IsNotFound(err) {
			data, create, err = []byte(newGuardFile), true, nil
		}
		if err != nil {
			return nil, nil, fmt.Errorf("reading %s on %s: %w", gpath, p.Name, err)
		}
		g, err := parseGuard(data)
		if err != nil {
			return nil, nil, fmt.Errorf("%s on %s: %w", gpath, p.Name, err)
		}
		var patches []Patch
		for _, e := range entries {
			patches = append(patches, guardPatches(g, e.Name, e.Mode, e.Permission)...)
		}
		step := PlanStep{ServerID: p.ServerID, Name: "server guard on " + p.Name, Changes: []Change{}}
		if len(patches) == 0 && !create {
			step.Skip = true
			step.Notes = []string{"servers.yml already matches"}
			steps = append(steps, step)
			continue
		}
		var before []byte
		if !create {
			before = data
		}
		after, err := PatchFile(FormatYAML, data, patches)
		if err != nil {
			return nil, nil, fmt.Errorf("patching %s on %s: %w", gpath, p.Name, err)
		}
		summary := fmt.Sprintf("%d rule change(s)", len(patches))
		if create {
			summary = "create servers.yml, " + summary
		}
		step.Changes = append(step.Changes, diffChange(gpath, summary, before, after))
		if p.Running {
			step.Commands = []string{"serverguard reload"}
		} else {
			step.Notes = append(step.Notes, "the proxy is stopped: the rules apply when it starts")
		}
		step.Data = map[string]any{"kind": kindGuard, "spec": guardStep{Path: gpath, Patches: patches, Create: create, Reload: p.Running}}
		steps = append(steps, step)
	}

	// LuckPerms
	var lpCommands, lpUndo []string
	var lpProxy *ProxyView
	var lpInfo *luckPermsInfo
	wantsLP := false
	for _, e := range entries {
		wantsLP = wantsLP || len(e.Groups) > 0
	}
	if wantsLP {
		cands, err := pickProxies(inv, nonEmpty(lpRef), nil)
		if err != nil {
			return nil, nil, err
		}
		for i := range cands {
			if info := readLuckPerms(ctx, env, cands[i].ServerID); info != nil {
				lpProxy, lpInfo = &cands[i], info
				break
			}
		}
		if lpProxy == nil {
			warnings = append(warnings, "no proxy has LuckPerms: groups are not changed")
		}
	}
	if lpProxy != nil {
		for _, e := range entries {
			have := map[string]bool{}
			for _, g := range lpInfo.groupsWith(e.Permission) {
				have[g] = true
			}
			for _, g := range e.Groups {
				if have[strings.ToLower(g)] {
					continue
				}
				lpCommands = append(lpCommands, fmt.Sprintf("lpv group %s permission set %s true", g, e.Permission))
				lpUndo = append(lpUndo, fmt.Sprintf("lpv group %s permission unset %s", g, e.Permission))
			}
		}
		step := PlanStep{ServerID: lpProxy.ServerID, Name: "LuckPerms on " + lpProxy.Name, Changes: []Change{}}
		if len(lpCommands) == 0 {
			step.Skip = true
			step.Notes = []string{"the groups already have the permissions"}
		} else {
			cmds := append(append([]string{}, lpCommands...), "lpv networksync")
			undo := append(append([]string{}, lpUndo...), "lpv networksync")
			step.Commands = cmds
			step.Changes = append(step.Changes, Change{Kind: "access", Summary: fmt.Sprintf("%d LuckPerms permission(s)", len(lpCommands))})
			if !lpInfo.Readable {
				step.Notes = append(step.Notes, "LuckPerms groups cannot be read ("+lpInfo.Storage+" storage): every listed group gets the permission set again; undo unsets all of them")
			}
			if !lpProxy.Running {
				step.Notes = append(step.Notes, "the proxy is stopped: the step fails unless it is started first")
			}
			step.Data = map[string]any{"kind": kindLuckPerms, "spec": luckPermsStep{Commands: cmds, Undo: undo}}
		}
		steps = append(steps, step)
	}
	return steps, warnings, nil
}

func nonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	return []string{s}
}

// accessApply is the access-apply action.
type accessApply struct{}

func (accessApply) Name() string { return "access-apply" }

func (accessApply) Plan(ctx context.Context, env *Env, raw json.RawMessage) (*Plan, error) {
	var req AccessApplyRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, Invalid("invalid request: %s", err.Error())
	}
	if len(req.Entries) == 0 {
		return nil, Invalid("give at least one entry")
	}
	seen := map[string]bool{}
	for i := range req.Entries {
		if err := req.Entries[i].normalize(); err != nil {
			return nil, err
		}
		if seen[req.Entries[i].Name] {
			return nil, Invalid("%s is listed twice", req.Entries[i].Name)
		}
		seen[req.Entries[i].Name] = true
	}
	inv, err := BuildInventory(ctx, env)
	if err != nil {
		return nil, err
	}
	steps, warnings, err := planAccess(ctx, env, inv, req.Entries, req.Proxies, req.LuckPermsProxy)
	if err != nil {
		return nil, err
	}
	if len(steps) == 0 {
		return nil, Invalid("nothing to change: no proxy has BeaconLabsVelocity or LuckPerms")
	}
	return &Plan{Steps: steps, Warnings: warnings, Sequential: true}, nil
}

func (accessApply) RunStep(ctx context.Context, env *Env, run *StepRun) (json.RawMessage, error) {
	return runKindStep(ctx, env, run)
}

func (accessApply) UndoStep(ctx context.Context, env *Env, run *StepRun, undo json.RawMessage) error {
	return undoKindStep(ctx, env, run, undo)
}

// guardUndo restores a file (or deletes it when it did not exist), then optionally runs a command.
type guardUndo struct {
	Path    string `json:"path"`
	Before  string `json:"before"`
	Existed bool   `json:"existed"`
	Command string `json:"command,omitempty"`
}

func runGuardStep(ctx context.Context, env *Env, run *StepRun, spec guardStep) (any, error) {
	id := run.Step.ServerID
	unlock := lockFile(id, spec.Path)
	defer unlock()
	data, err := env.Files.ReadFile(ctx, id, spec.Path, MaxTextFile)
	existed := true
	if IsNotFound(err) {
		data, existed, err = []byte(newGuardFile), false, nil
	}
	if err != nil {
		return nil, err
	}
	after, err := PatchFile(FormatYAML, data, spec.Patches)
	if err != nil {
		return nil, fmt.Errorf("patching %s: %w", spec.Path, err)
	}
	var before string
	if existed {
		before = string(data)
	}
	if existed && bytes.Equal(after, data) {
		run.Logf("%s already up to date", spec.Path)
	} else {
		if err = env.Files.WriteFile(ctx, id, spec.Path, bytes.NewReader(after), int64(len(after))); err != nil {
			return nil, fmt.Errorf("writing %s: %w", spec.Path, err)
		}
		run.Logf("wrote %s (%d change(s))", spec.Path, len(spec.Patches))
	}
	undo := guardUndo{Path: spec.Path, Before: before, Existed: existed}
	if spec.Reload {
		undo.Command = "serverguard reload"
		if err := runLogged(ctx, env, run, id, "serverguard reload", "", ""); err != nil {
			return undo, err
		}
	}
	return undo, nil
}

func undoFile(ctx context.Context, env *Env, run *StepRun, u guardUndo) error {
	id := run.Step.ServerID
	unlock := lockFile(id, u.Path)
	if u.Existed {
		if err := env.Files.WriteFile(ctx, id, u.Path, strings.NewReader(u.Before), int64(len(u.Before))); err != nil {
			unlock()
			return err
		}
		run.Logf("restored %s", u.Path)
	} else if err := env.Files.Delete(ctx, id, u.Path); err != nil && !IsNotFound(err) {
		unlock()
		return err
	} else {
		run.Logf("removed %s", u.Path)
	}
	unlock()
	if u.Command != "" {
		if running, _ := env.Servers.Running(ctx, id); running {
			return runLogged(ctx, env, run, id, u.Command, "", "")
		}
	}
	return nil
}

func runLuckPermsStep(ctx context.Context, env *Env, run *StepRun, spec luckPermsStep) (any, error) {
	var done []string
	for i, c := range spec.Commands {
		if err := runLogged(ctx, env, run, run.Step.ServerID, c, "", ""); err != nil {
			if len(done) > 0 {
				return luckPermsStep{Commands: spec.Undo[:len(done)]}, err
			}
			return nil, err
		}
		if i < len(spec.Undo) && !strings.HasSuffix(c, "networksync") {
			done = append(done, spec.Undo[i])
		}
	}
	return luckPermsStep{Commands: append(done, "lpv networksync")}, nil
}

// runLogged runs a console command and logs it and its output.
func runLogged(ctx context.Context, env *Env, run *StepRun, serverID, command, want, fail string) error {
	run.Logf("> %s", command)
	res, err := runCommand(ctx, env, serverID, command, want, fail)
	for _, l := range strings.Split(res.Output, "\n") {
		if l = consoleText(l); l != "" {
			run.Logf("  %s", l)
		}
	}
	return err
}

// terminalCodes matches the escape sequences a JLine console (Velocity, Paper) writes around its lines.
var terminalCodes = regexp.MustCompile(`\x1b\[[0-9;?$]*[ -/]*[@-~]|\x1b[=>]|[\r\x07]`)

// consoleText strips terminal escapes and the bare input prompt ("> ....") from a console line.
func consoleText(line string) string {
	line = strings.TrimSpace(terminalCodes.ReplaceAllString(line, ""))
	if strings.Trim(line, ">. ") == "" {
		return ""
	}
	return strings.TrimSpace(strings.TrimLeft(line, ">."))
}

func init() {
	RegisterAction(accessApply{})
}
