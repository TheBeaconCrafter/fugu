package network

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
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
	ServerID string `json:"serverId"`
	Name     string `json:"name"`
	Software string `json:"software,omitempty"`
	Running  bool   `json:"running"`
	// BeaconLabs is true when the proxy has BeaconLabsVelocity (the server guard).
	BeaconLabs bool `json:"beaconlabs"`
	// GuardDefault is ALLOW or BLOCK: what happens to servers without a rule.
	GuardDefault string `json:"guardDefault,omitempty"`
	GuardFile    string `json:"guardFile,omitempty"`
	// LuckPerms is the storage type ("" without LuckPerms); LuckPermsReadable tells whether groups were read.
	LuckPerms         string `json:"luckperms,omitempty"`
	LuckPermsReadable bool   `json:"luckpermsReadable"`
	// LuckPermsSource says where groups were read from (a database or a folder); LuckPermsContext which contexts
	// count ("global", or "global and server=<LuckPerms server name>").
	LuckPermsSource  string   `json:"luckpermsSource,omitempty"`
	LuckPermsContext string   `json:"luckpermsContext,omitempty"`
	Notes            []string `json:"notes,omitempty"`
	Error            string   `json:"error,omitempty"`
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
	// Groups are the LuckPerms groups that set the permission themselves (what access-apply changes);
	// InheritedGroups have it only through parent groups or wildcards. GroupsKnown is false when LuckPerms storage
	// cannot be read.
	Groups          []string `json:"groups"`
	InheritedGroups []string `json:"inheritedGroups"`
	GroupsKnown     bool     `json:"groupsKnown"`
	// Proxies lists the proxies (server ids) that have the name in their server list.
	Proxies []string `json:"proxies"`
	// Rules has the rule per proxy (server id) when the proxies disagree.
	Rules map[string]string `json:"rules,omitempty"`
}

// AccessView is GET /api/network/access.
type AccessView struct {
	Proxies []AccessProxy `json:"proxies"`
	Entries []AccessEntry `json:"entries"`
	// LuckPermsProxy is the proxy whose LuckPerms groups the entries show; LuckPermsGroups are all its groups.
	LuckPermsProxy  string   `json:"luckpermsProxy,omitempty"`
	LuckPermsGroups []string `json:"luckpermsGroups"`
	// InventoryAt is when the proxy list was read (the network inventory cache).
	InventoryAt *time.Time `json:"inventoryAt,omitempty"`
	Notes       []string   `json:"notes,omitempty"`
}

// proxyAccessRead is what GetAccess and access-apply read from one proxy.
type proxyAccessRead struct {
	guard    *BeaconLabsGuard
	guardErr error
	missing  bool
	lp       *luckPermsInfo
}

// readProxiesAccessWith reads servers.yml and LuckPerms of proxies in parallel (database reads may wait for
// timeouts). With the inventory's address book, LuckPerms databases on the panel's own node are reached through
// 127.0.0.1; proxies sharing a database read it once.
func readProxiesAccessWith(ctx context.Context, env *Env, proxies []ProxyView, withGuard bool, book *AddressBook) []proxyAccessRead {
	if book == nil {
		book = LoadAddressBook(ctx, env, nil)
	}
	reads := newLPReads(book)
	out := make([]proxyAccessRead, len(proxies))
	var wg sync.WaitGroup
	for i := range proxies {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			p := &proxies[i]
			r := &out[i]
			if withGuard && p.BeaconLabs != nil {
				data, err := env.Files.ReadFile(ctx, p.ServerID, guardPath(), MaxTextFile)
				switch {
				case IsNotFound(err):
					r.missing = true
					r.guard, r.guardErr = parseGuard([]byte(newGuardFile))
				case err != nil:
					r.guardErr = err
				default:
					r.guard, r.guardErr = parseGuard(data)
				}
			}
			r.lp = readLuckPermsWith(ctx, env, p.ServerID, reads)
		}(i)
	}
	wg.Wait()
	return out
}

// bestLuckPerms picks the LuckPerms to show or change: an explicit proxy, else by score (running, readable,
// with BeaconLabsVelocity), first proxy first on ties. It returns -1 when no proxy has LuckPerms.
func bestLuckPerms(proxies []ProxyView, reads []proxyAccessRead, preferRunning bool) int {
	best, bestScore := -1, -1
	for i, r := range reads {
		if r.lp == nil {
			continue
		}
		score := 0
		if r.lp.Readable {
			score += 2
		}
		if proxies[i].BeaconLabs != nil {
			score++
		}
		if preferRunning && proxies[i].Running {
			score += 4
		}
		if score > bestScore {
			best, bestScore = i, score
		}
	}
	return best
}

// GetAccess reads servers.yml and LuckPerms of every proxy. The proxy list comes from the inventory cache, the files
// and LuckPerms storage are read now.
func GetAccess(ctx context.Context, env *Env) (*AccessView, error) {
	snap, err := CachedInventory(ctx, env)
	if err != nil {
		return nil, err
	}
	inv := snap.Inventory
	view := &AccessView{Proxies: []AccessProxy{}, Entries: []AccessEntry{}, LuckPermsGroups: []string{}}
	if !snap.BuiltAt.IsZero() {
		at := snap.BuiltAt
		view.InventoryAt = &at
	}
	reads := readProxiesAccessWith(ctx, env, inv.Proxies, true, addressBookFor(ctx, env, inv))
	guards := map[string]*BeaconLabsGuard{}
	var guardOrder []string
	entries := map[string]*AccessEntry{}
	entry := func(name string) *AccessEntry {
		e, ok := entries[name]
		if !ok {
			e = &AccessEntry{Name: name, Groups: []string{}, InheritedGroups: []string{}, Proxies: []string{}}
			if m := inv.Member(name); m != nil {
				e.ServerID = m.ServerID
			}
			entries[name] = e
		}
		return e
	}
	for i, p := range inv.Proxies {
		r := reads[i]
		ap := AccessProxy{ServerID: p.ServerID, Name: p.Name, Software: p.Software, Running: p.Running, BeaconLabs: p.BeaconLabs != nil}
		for _, s := range p.Servers {
			e := entry(s.Name)
			e.Proxies = append(e.Proxies, p.ServerID)
		}
		if ap.BeaconLabs {
			ap.GuardFile = guardPath()
			if r.missing {
				ap.Notes = append(ap.Notes, "servers.yml does not exist yet; access-apply creates it")
			}
			if r.guardErr != nil {
				ap.Error = r.guardErr.Error()
			} else {
				g := r.guard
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
		if info := r.lp; info != nil {
			ap.LuckPerms, ap.LuckPermsReadable = info.Storage, info.Readable
			ap.LuckPermsSource, ap.LuckPermsContext = info.Source, info.Context
			if info.Note != "" {
				ap.Notes = append(ap.Notes, info.Note)
			}
		}
		view.Proxies = append(view.Proxies, ap)
	}
	var lp *luckPermsInfo
	if i := bestLuckPerms(inv.Proxies, reads, false); i >= 0 {
		lp = reads[i].lp
		if lp.Readable {
			view.LuckPermsProxy = inv.Proxies[i].ServerID
			view.LuckPermsGroups = lp.GroupNames()
		}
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
			if rule != e.Rule && e.Rules == nil {
				e.Rules = map[string]string{}
			}
		}
		if e.Rules != nil {
			for _, id := range guardOrder {
				e.Rules[id], _ = guardRule(guards[id], e.Name)
			}
		}
		if lp != nil && lp.Readable {
			e.GroupsKnown = true
			if e.Permission != "" {
				e.Groups, e.InheritedGroups = lp.groupsWith(e.Permission), lp.groupsInheriting(e.Permission)
			}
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
	// Permission defaults to the name's current permission in servers.yml, else beaconlabs.server.<name>.
	Permission string `json:"permission,omitempty"`
	// Groups are LuckPerms groups that get the permission (permission mode only; ignored otherwise).
	Groups []string `json:"groups,omitempty"`
	// ExactGroups makes Groups the complete list: groups that set the permission themselves and are not listed
	// lose it. It needs readable LuckPerms storage.
	ExactGroups bool `json:"exactGroups,omitempty"`
}

// AccessApplyRequest is the request of the access-apply action.
type AccessApplyRequest struct {
	Entries []AccessEntryRequest `json:"entries"`
	// Proxies (server ids or names) to write servers.yml on; default every proxy with BeaconLabsVelocity.
	Proxies []string `json:"proxies,omitempty"`
	// LuckPermsProxy runs the LuckPerms commands (storage is shared); default the best proxy with LuckPerms
	// (running, readable storage, with BeaconLabsVelocity).
	LuckPermsProxy string `json:"luckpermsProxy,omitempty"`
}

var (
	proxyNamePattern  = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)
	permissionPattern = regexp.MustCompile(`^[A-Za-z0-9_.*-]{1,200}$`)
	lpGroupPattern    = regexp.MustCompile(`^[A-Za-z0-9_+.-]{1,64}$`)
)

// normalize validates an entry; it returns a warning when groups are ignored.
func (r *AccessEntryRequest) normalize() (string, error) {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" || strings.ContainsAny(r.Name, " \t\r\n\"'") || len(r.Name) > 100 {
		return "", Invalid("invalid server name %q", r.Name)
	}
	switch r.Mode {
	case AccessModeOpen, AccessModeDefault:
		r.Permission = ""
	case AccessModePermission:
		r.Permission = strings.TrimSpace(r.Permission)
		if r.Permission != "" && !permissionPattern.MatchString(r.Permission) {
			return "", Invalid("invalid permission %q", r.Permission)
		}
	default:
		return "", Invalid("mode of %s must be open, permission or default", r.Name)
	}
	for i, g := range r.Groups {
		g = strings.ToLower(strings.TrimSpace(g))
		if !lpGroupPattern.MatchString(g) {
			return "", Invalid("invalid LuckPerms group %q", g)
		}
		r.Groups[i] = g
	}
	if r.Mode != AccessModePermission {
		warn := ""
		if len(r.Groups) > 0 {
			warn = fmt.Sprintf("%s is %s: its LuckPerms groups are not changed", r.Name, r.Mode)
		}
		r.Groups, r.ExactGroups = nil, false
		return warn, nil
	}
	return "", nil
}

// guardStep is the data of a step that patches servers.yml on a proxy.
type guardStep struct {
	Path    string  `json:"path"`
	Patches []Patch `json:"patches"`
	Create  bool    `json:"create,omitempty"`
	Reload  bool    `json:"reload"`
}

// defaultPermission returns the permission servers.yml of the first proxy has for name, else beaconlabs.server.<name>.
func defaultPermission(guards []*BeaconLabsGuard, name string) string {
	for _, g := range guards {
		if g == nil {
			continue
		}
		if p, ok := g.Permissions[name]; ok && p != "" {
			return p
		}
		for n, p := range g.Permissions {
			if strings.EqualFold(n, name) && p != "" {
				return p
			}
		}
	}
	return "beaconlabs.server." + strings.ToLower(name)
}

// planAccess plans servers.yml changes on proxies and LuckPerms changes for entries.
func planAccess(ctx context.Context, env *Env, inv *Inventory, entries []AccessEntryRequest, proxyRefs []string, lpRef string) ([]PlanStep, []string, error) {
	var warnings []string
	proxies, err := pickProxies(inv, proxyRefs, func(p *ProxyView) bool { return p.BeaconLabs != nil })
	if err != nil {
		return nil, nil, err
	}
	var guardProxies []ProxyView
	for _, p := range proxies {
		if p.BeaconLabs == nil {
			warnings = append(warnings, fmt.Sprintf("%s has no BeaconLabsVelocity, skipped", p.Name))
			continue
		}
		guardProxies = append(guardProxies, p)
	}
	if len(guardProxies) == 0 {
		warnings = append(warnings, "no proxy has BeaconLabsVelocity: the server guard is not changed")
	}
	reads := readProxiesAccessWith(ctx, env, guardProxies, true, addressBookFor(ctx, env, inv))
	var guards []*BeaconLabsGuard
	for i, r := range reads {
		if r.guardErr != nil {
			return nil, nil, fmt.Errorf("%s on %s: %w", guardPath(), guardProxies[i].Name, r.guardErr)
		}
		guards = append(guards, r.guard)
	}
	for i := range entries {
		if entries[i].Mode == AccessModePermission && entries[i].Permission == "" {
			entries[i].Permission = defaultPermission(guards, entries[i].Name)
		}
	}

	var steps []PlanStep
	for i, p := range guardProxies {
		g, create := reads[i].guard, reads[i].missing
		gpath := guardPath()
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
		data := []byte(newGuardFile)
		var before []byte
		if !create {
			if data, err = env.Files.ReadFile(ctx, p.ServerID, gpath, MaxTextFile); err != nil {
				return nil, nil, fmt.Errorf("reading %s on %s: %w", gpath, p.Name, err)
			}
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

	lpStep, lpWarnings, err := planLuckPerms(ctx, env, inv, entries, lpRef)
	if err != nil {
		return nil, nil, err
	}
	warnings = append(warnings, lpWarnings...)
	if lpStep != nil {
		steps = append(steps, *lpStep)
	}
	return steps, warnings, nil
}

// planLuckPerms plans the LuckPerms step: set the permission for listed groups and, with ExactGroups, unset it for
// groups that are not listed.
func planLuckPerms(ctx context.Context, env *Env, inv *Inventory, entries []AccessEntryRequest, lpRef string) (*PlanStep, []string, error) {
	var warnings []string
	wantsLP := false
	for _, e := range entries {
		wantsLP = wantsLP || len(e.Groups) > 0 || e.ExactGroups
	}
	if !wantsLP {
		return nil, nil, nil
	}
	cands, err := pickProxies(inv, nonEmpty(lpRef), nil)
	if err != nil {
		return nil, nil, err
	}
	reads := readProxiesAccessWith(ctx, env, cands, false, addressBookFor(ctx, env, inv))
	best := bestLuckPerms(cands, reads, true)
	if best < 0 {
		return nil, []string{"no proxy has LuckPerms: groups are not changed"}, nil
	}
	proxy, info := cands[best], reads[best].lp
	prefix := lpCommandPrefix(proxy.Software)
	var ops, undo []lpOp
	var changes []Change
	for _, e := range entries {
		if e.Mode != AccessModePermission {
			continue
		}
		listed := map[string]bool{}
		for _, g := range e.Groups {
			listed[g] = true
			if info.Readable {
				if _, ok := info.Groups[g]; !ok {
					return nil, nil, Invalid("LuckPerms has no group %q (groups: %s)", g, strings.Join(info.GroupNames(), ", "))
				}
				if v, ok := info.direct(g, e.Permission); ok && v {
					continue
				}
			}
			ops = append(ops, lpOp{Group: g, Permission: e.Permission, Value: boolPtr(true)})
			u := lpOp{Group: g, Permission: e.Permission}
			if info.Readable {
				if v, ok := info.direct(g, e.Permission); ok {
					u.Value = boolPtr(v)
				}
			}
			undo = append(undo, u)
			changes = append(changes, Change{Kind: "access", Summary: fmt.Sprintf("group %s gets %s", g, e.Permission)})
		}
		if !e.ExactGroups {
			continue
		}
		if !info.Readable {
			warnings = append(warnings, fmt.Sprintf("LuckPerms groups cannot be read (%s storage): groups not listed for %s keep %s", info.Storage, e.Name, e.Permission))
			continue
		}
		for _, g := range info.groupsWith(e.Permission) {
			if listed[g] {
				continue
			}
			ops = append(ops, lpOp{Group: g, Permission: e.Permission})
			undo = append(undo, lpOp{Group: g, Permission: e.Permission, Value: boolPtr(true)})
			changes = append(changes, Change{Kind: "access", Summary: fmt.Sprintf("group %s loses %s", g, e.Permission)})
		}
	}
	step := PlanStep{ServerID: proxy.ServerID, Name: "LuckPerms on " + proxy.Name, Changes: []Change{}}
	if info.Source != "" {
		step.Notes = append(step.Notes, "groups read from "+info.Source+" ("+info.Context+")")
	}
	if len(ops) == 0 {
		step.Skip = true
		step.Notes = append(step.Notes, "the groups already have the permissions")
		return &step, warnings, nil
	}
	spec := luckPermsStep{Prefix: prefix, Ops: ops, UndoOps: undo, Storage: info.Storage, Dir: info.Dir}
	for _, o := range ops {
		spec.Commands = append(spec.Commands, o.command(prefix))
	}
	for _, o := range undo {
		spec.Undo = append(spec.Undo, o.command(prefix))
	}
	step.Changes = changes
	if !info.Readable {
		step.Notes = append(step.Notes, "LuckPerms groups cannot be read ("+info.Storage+" storage): every listed group gets the permission set again; undo unsets all of them")
	}
	if proxy.Running {
		step.Commands = append(append([]string{}, spec.Commands...), prefix+" networksync")
	} else if info.Storage == "yaml" || info.Storage == "json" {
		step.Notes = append(step.Notes, "the proxy is stopped: the LuckPerms group files are edited directly (if it is still stopped when the step runs)")
	} else {
		step.Notes = append(step.Notes, fmt.Sprintf("the proxy is stopped and LuckPerms uses %s storage: the step fails unless the proxy is started first", info.Storage))
		step.Commands = append(append([]string{}, spec.Commands...), prefix+" networksync")
	}
	step.Data = map[string]any{"kind": kindLuckPerms, "spec": spec}
	return &step, warnings, nil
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
	var warnings []string
	seen := map[string]bool{}
	for i := range req.Entries {
		warn, err := req.Entries[i].normalize()
		if err != nil {
			return nil, err
		}
		if warn != "" {
			warnings = append(warnings, warn)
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
	steps, more, err := planAccess(ctx, env, inv, req.Entries, req.Proxies, req.LuckPermsProxy)
	if err != nil {
		return nil, err
	}
	warnings = append(warnings, more...)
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
