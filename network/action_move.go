package network

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/services"
)

// Move: move a server to another node (docs/features/server-move.md) from the network screen, then point the
// proxies at its new address. The move itself runs in the panel's move runner (package servermove, reached
// through ServerMover so this package does not depend on it); this action adds a step per proxy whose server
// list has the moved server (or, when the moved server is a proxy, a step per backend it lists). Panel admins
// only (web/api/network.go). Rolling the job back re-addresses the proxies and moves the server back to the
// copy left on the old node.

const (
	kindMove      = "move"
	kindReaddress = "readdress"
)

// MoveCheck is what the move runner says about a planned move.
type MoveCheck struct {
	Ready      bool
	Problems   []string
	Warnings   []string
	SourceName string
	TargetName string
	Target     *models.Node
	Running    *bool
	Backups    int
	IP, NewIP  string
}

// MoveState is a move's progress.
type MoveState struct {
	ID     uint
	Status string // running, success, failed
	Step   string
	Error  string
}

// Mover runs server moves.
type Mover interface {
	Check(ctx context.Context, serverID string, nodeID uint) (*MoveCheck, error)
	Move(ctx context.Context, serverID string, nodeID uint, start *bool) (uint, error)
	Rollback(ctx context.Context, moveID uint) (uint, error)
	State(moveID uint) (*MoveState, error)
}

var (
	// ServerMover returns the mover the move action uses; nil (the default until web/api sets it) means moves
	// are not available.
	ServerMover func(env *Env) Mover
	// MovePoll is how often a move step checks its move.
	MovePoll = 2 * time.Second
)

// MoveRequest is the request of the move action.
type MoveRequest struct {
	// Server is the server to move (id, proxy name, slug or name).
	Server string `json:"server"`
	NodeID uint   `json:"nodeId"`
	// Start starts the server on the new node (default: when it was running).
	Start *bool `json:"start,omitempty"`
	// KeepAddresses leaves the proxies' server lists alone.
	KeepAddresses bool `json:"keepAddresses,omitempty"`
	// RestartProxies is what happens to a running proxy that cannot re-register a server at runtime: none
	// (default: the new address applies after its next restart), restart or when-empty.
	RestartProxies string `json:"restartProxies,omitempty"`
}

type moveStep struct {
	NodeID   uint   `json:"nodeId"`
	NodeName string `json:"nodeName"`
	Start    *bool  `json:"start,omitempty"`
}

type moveUndo struct {
	MoveID uint `json:"moveId"`
}

// readdressStep changes the address of one entry of a proxy's server list (the step's server is the proxy).
type readdressStep struct {
	Name     string `json:"name"`
	Software string `json:"software"`
	Address  string `json:"address"`
	Old      string `json:"old"`
	// Runtime re-registers the server on a running proxy with BeaconLabsVelocity 1.9.0+.
	Runtime bool   `json:"runtime"`
	Restart string `json:"restart,omitempty"`
}

type moveAction struct{}

func (moveAction) Name() string { return "move" }

func (moveAction) Plan(ctx context.Context, env *Env, raw json.RawMessage) (*Plan, error) {
	var req MoveRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, Invalid("invalid request: %s", err.Error())
	}
	switch req.RestartProxies {
	case "", RestartNone, RestartRestart, RestartWhenEmpty:
	default:
		return nil, Invalid("restartProxies must be none, restart or when-empty")
	}
	mv := moverFor(env)
	if mv == nil {
		return nil, Invalid("server moves are not available")
	}
	if req.Server == "" {
		return nil, Invalid("pick the server to move")
	}
	inv, err := BuildInventory(ctx, env)
	if err != nil {
		return nil, err
	}
	m := inv.Member(req.Server)
	if m == nil {
		return nil, Invalid("unknown server %s", req.Server)
	}
	if TearingDown(m.ServerID) {
		return nil, ErrTeardownRunning
	}
	chk, err := mv.Check(ctx, m.ServerID, req.NodeID)
	if err != nil {
		return nil, err
	}
	if !chk.Ready {
		return nil, Invalid("%s cannot be moved: %s", m.Name, strings.Join(chk.Problems, "; "))
	}

	plan := &Plan{Sequential: true, Warnings: append([]string{}, chk.Warnings...)}
	var steps []PlanStep
	isProxy := proxyOf(inv, m.ServerID).ServerID != ""
	if !req.KeepAddresses {
		entries, err := readdressEntries(ctx, env, inv, m, m.NodeID, chk.Target)
		if err != nil {
			return nil, err
		}
		for _, re := range entries {
			restart, running := req.RestartProxies, re.proxy.Running
			if re.own {
				// the moved proxy is started after its list changed: no runtime command, no restart
				restart, running = RestartNone, false
			}
			st, w := planReaddress(re.proxy, re.step, re.entry, re.addr, restart, running)
			steps = append(steps, st)
			plan.Warnings = append(plan.Warnings, w...)
		}
	}

	spec := moveStep{NodeID: req.NodeID, NodeName: chk.TargetName, Start: req.Start}
	start := chk.Running != nil && *chk.Running
	if req.Start != nil {
		start = *req.Start
	}
	startAfter := false
	if isProxy && len(steps) > 0 && start {
		// a moved proxy starts once its server list points at the backends from its new node
		f := false
		spec.Start = &f
		startAfter = true
	}
	ms := PlanStep{ServerID: m.ServerID, Name: "move " + m.Name + " to " + chk.TargetName, Changes: []Change{
		{Kind: "server", Summary: fmt.Sprintf("copy %s from %s to %s: files, tasks and %d backup(s), checked with SHA-256", m.Name, chk.SourceName, chk.TargetName, chk.Backups)},
		{Kind: "server", Summary: "the panel switches the server to " + chk.TargetName},
		{Kind: "server", Summary: "the copy on " + chk.SourceName + " stays, stopped and with its tasks off, for moving back"},
	}, Data: kindData(kindMove, spec)}
	if chk.Running != nil && *chk.Running {
		ms.Changes = append(ms.Changes, Change{Kind: "power", Summary: "stop on " + chk.SourceName + " (players are disconnected)"})
	}
	if start && !startAfter {
		ms.Changes = append(ms.Changes, Change{Kind: "power", Summary: "start on " + chk.TargetName})
	}
	if chk.NewIP != chk.IP {
		ms.Notes = append(ms.Notes, fmt.Sprintf("the server's IP changes from %s to %s", chk.IP, chk.NewIP))
	}
	ms.Notes = append(ms.Notes, "rolling this job back moves the server back to the copy on "+chk.SourceName+" (no copying)")
	plan.Steps = append(plan.Steps, ms)
	plan.Steps = append(plan.Steps, steps...)
	if startAfter {
		plan.Steps = append(plan.Steps, PlanStep{ServerID: m.ServerID, Name: "start " + m.Name + " on " + chk.TargetName,
			Changes: []Change{{Kind: "power", Summary: "start"}}, Data: kindData(kindPower, powerStep{Action: "start"})})
	}
	if len(steps) == 0 && !req.KeepAddresses && !isProxy && len(m.OnProxies) == 0 {
		plan.Warnings = append(plan.Warnings, m.Name+" is on no proxy's server list: nothing to re-address")
	}
	return plan, nil
}

func planReaddress(p ProxyView, stepServer string, e ProxyServerEntry, bh BackendHost, restart string, running bool) (PlanStep, []string) {
	var warnings []string
	st := PlanStep{ServerID: stepServer, Name: "re-address " + e.Name + " on " + p.Name, Changes: []Change{}}
	if bh.Address == e.Address {
		st.Skip = true
		st.Notes = append(st.Notes, fmt.Sprintf("%s reaches %s at %s from the new node too", p.Name, e.Name, e.Address))
		return st, nil
	}
	path := velocityToml
	if p.Software != SoftwareVelocity {
		path = "config.yml"
	}
	st.Changes = append(st.Changes, Change{Kind: "file", Path: path, Summary: fmt.Sprintf("%s: %s → %s", e.Name, e.Address, bh.Address)})
	if bh.Guess {
		warnings = append(warnings, fmt.Sprintf("%s: %s is a guess for reaching %s; set the node's addresses on the network nodes screen", p.Name, bh.Address, e.Name))
	}
	spec := readdressStep{Name: e.Name, Software: p.Software, Address: bh.Address, Old: e.Address, Restart: restart}
	spec.Runtime = running && p.Software == SoftwareVelocity && p.BeaconLabs != nil && p.BeaconLabs.RuntimeRegister
	switch {
	case !running:
	case spec.Runtime:
		st.Commands = append(st.Commands, "labsvelocity servers unregister "+e.Name, fmt.Sprintf("labsvelocity servers register %s %s", e.Name, bh.Address))
	case restart == RestartRestart:
		st.Changes = append(st.Changes, Change{Kind: "power", Summary: "restart " + p.Name})
	case restart == RestartWhenEmpty:
		st.Changes = append(st.Changes, Change{Kind: "power", Summary: "restart " + p.Name + " when it is empty"})
	default:
		st.Notes = append(st.Notes, p.Name+" uses the new address after its next restart")
		warnings = append(warnings, fmt.Sprintf("%s keeps sending players to the old address of %s until it restarts", p.Name, e.Name))
	}
	st.Data = kindData(kindReaddress, spec)
	return st, warnings
}

// readdressEntry is a proxy entry that points at a moved server, and the address it should use now.
type readdressEntry struct {
	proxy ProxyView
	// step is the server whose files change: the proxy
	step  string
	entry ProxyServerEntry
	addr  BackendHost
	// own: the moved server is this proxy and the entry one of its backends
	own bool
}

// readdressEntries finds the proxy entries that reach server m while it is on node from, and the address each
// should use once m is on node to: the entries of other proxies for m and, when m is a proxy, its own entries
// of backends as seen from its old node. Entries are matched by the node their host reaches and their port,
// not by the inventory's mapping (which follows the server's current node), so this works before the move
// (plan) and after the panel switched (ReaddressAfterMove).
func readdressEntries(ctx context.Context, env *Env, inv *Inventory, m *MemberView, from uint, to *models.Node) ([]readdressEntry, error) {
	book := addressBookFor(ctx, env, inv)
	reaches := func(addr string, proxyNode, node uint, ip string) bool {
		host, _ := SplitAddress(addr)
		h := normHost(host)
		if isLocalHost(h) {
			return proxyNode == node
		}
		if ip != "" && !isLocalHost(normHost(ip)) && normHost(ip) == h {
			return true
		}
		return book.nodesFor(ctx, h)[node]
	}
	var out []readdressEntry
	for _, p := range inv.Proxies {
		if p.ServerID == m.ServerID {
			continue
		}
		pn := nodeOfMember(inv, p.ServerID)
		for _, e := range p.Servers {
			_, port := SplitAddress(e.Address)
			if e.ServerID != m.ServerID {
				if e.ServerID != "" || port == 0 || port != m.Port || !reaches(e.Address, pn, from, m.IP) {
					continue
				}
				taken := false
				for _, o := range inv.Members {
					taken = taken || (o.ServerID != m.ServerID && o.NodeID == from && o.Port == port)
				}
				if taken {
					continue
				}
			}
			if port == 0 {
				port = m.Port
			}
			out = append(out, readdressEntry{proxy: p, step: p.ServerID, entry: e, addr: book.BackendAddress(pn, to, port)})
		}
	}
	own := proxyOf(inv, m.ServerID)
	if own.ServerID == "" {
		return out, nil
	}
	for _, e := range own.Servers {
		_, port := SplitAddress(e.Address)
		if port == 0 {
			continue
		}
		var backend *MemberView
		ambiguous := false
		for i := range inv.Members {
			b := &inv.Members[i]
			if b.ServerID == m.ServerID || b.Port != port || !reaches(e.Address, from, b.NodeID, b.IP) {
				continue
			}
			ambiguous = backend != nil
			backend = b
		}
		if backend == nil || ambiguous {
			continue
		}
		node, err := (&services.Node{DB: env.DB}).Get(backend.NodeID)
		if err != nil {
			return nil, fmt.Errorf("the node of %s: %w", e.Name, err)
		}
		out = append(out, readdressEntry{proxy: *own, step: m.ServerID, entry: e, addr: book.BackendAddress(to.ID, node, port), own: true})
	}
	return out, nil
}

// ReaddressAfterMove points the proxies at a server the panel just switched from node from to its current node
// (a move or rollback outside a network job, see servermove.AfterSwitch): their config files, and right away
// on proxies that can re-register servers at runtime (BeaconLabsVelocity 1.9.0+). Other running proxies use
// the new address after their next restart. When the server is a proxy, its own server list is re-addressed
// from its new node (it has not started there yet).
func ReaddressAfterMove(ctx context.Context, env *Env, serverID string, from uint, logf func(format string, args ...any)) error {
	ctx = services.AllowWhileMoving(ctx)
	InvalidateInventory()
	defer InvalidateInventory()
	inv, err := BuildInventory(ctx, env)
	if err != nil {
		return err
	}
	m := inv.Member(serverID)
	if m == nil {
		return nil
	}
	to, err := (&services.Node{DB: env.DB}).Get(m.NodeID)
	if err != nil {
		return err
	}
	entries, err := readdressEntries(ctx, env, inv, m, from, to)
	if err != nil {
		return err
	}
	var failed []string
	for _, re := range entries {
		if re.addr.Address == re.entry.Address {
			continue
		}
		running := re.proxy.Running && !re.own
		spec := readdressStep{Name: re.entry.Name, Software: re.proxy.Software, Address: re.addr.Address, Old: re.entry.Address, Restart: RestartNone,
			Runtime: running && re.proxy.Software == SoftwareVelocity && re.proxy.BeaconLabs != nil && re.proxy.BeaconLabs.RuntimeRegister}
		name := re.proxy.Name
		run := &StepRun{Step: PlanStep{ServerID: re.step}, Logf: func(format string, args ...any) { logf(name+": "+format, args...) }}
		run.Logf("%s: %s -> %s", re.entry.Name, re.entry.Address, re.addr.Address)
		if re.addr.Guess {
			run.Logf("%s is a guess for reaching the server; set the node's addresses on the network nodes screen", re.addr.Address)
		}
		if _, err := runReaddressStep(ctx, env, run, spec); err != nil {
			failed = append(failed, fmt.Sprintf("%s (%s): %s", name, re.entry.Name, err))
		}
	}
	if len(failed) > 0 {
		return errors.New(strings.Join(failed, "; "))
	}
	return nil
}

func nodeOfMember(inv *Inventory, serverID string) uint {
	n, _ := memberNode(inv, serverID)
	return n
}

func proxyOf(inv *Inventory, serverID string) *ProxyView {
	for i := range inv.Proxies {
		if inv.Proxies[i].ServerID == serverID {
			return &inv.Proxies[i]
		}
	}
	return &ProxyView{}
}

// entryPort is the port of a proxy entry's address, else def.
func entryPort(addr string, def int) int {
	if _, p, err := net.SplitHostPort(addr); err == nil {
		if n, err := strconv.Atoi(p); err == nil && n > 0 {
			return n
		}
	}
	if def > 0 {
		return def
	}
	return 25565
}

func moverFor(env *Env) Mover {
	if ServerMover == nil {
		return nil
	}
	return ServerMover(env)
}

func (moveAction) RunStep(ctx context.Context, env *Env, run *StepRun) (json.RawMessage, error) {
	return runKindStep(ctx, env, run)
}

func (moveAction) UndoStep(ctx context.Context, env *Env, run *StepRun, undo json.RawMessage) error {
	return undoKindStep(ctx, env, run, undo)
}

func runMoveStep(ctx context.Context, env *Env, run *StepRun, s moveStep) (any, error) {
	mv := moverFor(env)
	if mv == nil {
		return nil, errors.New("server moves are not available")
	}
	id, err := mv.Move(ctx, run.Step.ServerID, s.NodeID, s.Start)
	if err != nil {
		return nil, err
	}
	run.Logf("move #%d to %s started", id, s.NodeName)
	if err := waitMove(ctx, run, mv, id); err != nil {
		return nil, err
	}
	InvalidateInventory()
	return moveUndo{MoveID: id}, nil
}

func undoMoveStep(ctx context.Context, env *Env, run *StepRun, u moveUndo) error {
	mv := moverFor(env)
	if mv == nil {
		return errors.New("server moves are not available")
	}
	id, err := mv.Rollback(ctx, u.MoveID)
	if err != nil {
		return err
	}
	run.Logf("rollback #%d of move #%d started", id, u.MoveID)
	err = waitMove(ctx, run, mv, id)
	InvalidateInventory()
	return err
}

// waitMove follows a move until it finished, logging its steps.
func waitMove(ctx context.Context, run *StepRun, mv Mover, id uint) error {
	last := ""
	for {
		st, err := mv.State(id)
		if err != nil {
			return err
		}
		if st.Step != last && st.Step != "" {
			run.Logf("move #%d: %s", id, st.Step)
			last = st.Step
		}
		switch st.Status {
		case models.ServerMoveStatusSuccess:
			run.Logf("move #%d finished", id)
			return nil
		case models.ServerMoveStatusFailed:
			return fmt.Errorf("move #%d failed: %s", id, st.Error)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("stopped following move #%d, it goes on in the background (see the server's move history)", id)
		case <-time.After(MovePoll):
		}
	}
}

func runReaddressStep(ctx context.Context, env *Env, run *StepRun, s readdressStep) (any, error) {
	proxy := run.Step.ServerID
	undo := s
	undo.Address, undo.Old = s.Old, s.Address
	switch s.Software {
	case SoftwareVelocity:
		changed, err := editProxyFile(ctx, env, proxy, velocityToml, func(data []byte) ([]byte, error) {
			out, _ := VelocitySetServer(data, s.Name, s.Address)
			return out, nil
		})
		if err != nil {
			return nil, err
		}
		if changed {
			run.Logf("velocity.toml: %s = %s", s.Name, s.Address)
		}
	default:
		changed, err := editProxyFile(ctx, env, proxy, "config.yml", func(data []byte) ([]byte, error) {
			return PatchFile(FormatYAML, data, []Patch{{Op: PatchSet, Path: "servers." + escapeKey(s.Name) + ".address", Value: s.Address}})
		})
		if err != nil {
			return nil, err
		}
		if changed {
			run.Logf("config.yml: servers.%s.address = %s", s.Name, s.Address)
		}
	}
	running, err := env.Servers.Running(ctx, proxy)
	if err != nil || !running {
		if err == nil {
			run.Logf("the proxy is stopped: it uses the new address once it starts")
		}
		return undo, err
	}
	switch {
	case s.Runtime:
		if err := runLogged(ctx, env, run, proxy, "labsvelocity servers unregister "+s.Name,
			"BeaconLabs servers: unregistered "+s.Name, "BeaconLabs servers: error"); err != nil {
			run.Logf("runtime unregister failed (continuing): %s", err)
		}
		if err := runLogged(ctx, env, run, proxy, fmt.Sprintf("labsvelocity servers register %s %s", s.Name, s.Address),
			"BeaconLabs servers: registered "+s.Name, "BeaconLabs servers: error"); err != nil {
			return undo, err
		}
	case s.Restart == RestartRestart || s.Restart == RestartWhenEmpty:
		if s.Restart == RestartWhenEmpty {
			if err := waitEmpty(ctx, env, run, proxy, DefaultWhenEmptyTimeout); err != nil {
				return undo, err
			}
		}
		if err := restartServer(ctx, env, run, proxy); err != nil {
			return undo, err
		}
	default:
		run.Logf("the proxy uses the new address after its next restart")
	}
	return undo, nil
}

func undoReaddressStep(ctx context.Context, env *Env, run *StepRun, u readdressStep) error {
	_, err := runReaddressStep(ctx, env, run, u)
	return err
}

func init() {
	RegisterAction(moveAction{})
}
