package network

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/services"
)

// Teardown: unregister servers from every proxy (runtime command, velocity.toml entry, try list, forced hosts,
// server guard rules), stop and delete them, and drop their network data. Only servers the network created,
// unless the request forces it.

// TeardownRequest is the request of the teardown action.
type TeardownRequest struct {
	Selector
	// Force allows servers the network did not create.
	Force bool `json:"force,omitempty"`
	// Reasons marks automatic teardowns (set by the ticker): server id to expired or empty. Such a step checks
	// the stored temporary state again right before it deletes the server and is skipped when the teardown
	// was cancelled, paused or extended meanwhile.
	Reasons map[string]string `json:"reasons,omitempty"`
}

type teardownProxy struct {
	ProxyID  string `json:"proxyId"`
	Name     string `json:"name"`
	Software string `json:"software"`
	Runtime  bool   `json:"runtime"`
	Guard    bool   `json:"guard"`
}

type teardownStep struct {
	ServerID  string          `json:"serverId"`
	ProxyName string          `json:"proxyName"`
	Proxies   []teardownProxy `json:"proxies"`
	// Auto is the reason of an automatic teardown (TeardownReasonExpired or TeardownReasonEmpty).
	Auto string `json:"auto,omitempty"`
}

type teardown struct{}

func (teardown) Name() string { return "teardown" }

func (teardown) Plan(ctx context.Context, env *Env, raw json.RawMessage) (*Plan, error) {
	var req TeardownRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, Invalid("invalid request: %s", err.Error())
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
	var rows []models.NetworkMember
	if err := env.DB.Where("server_id IN ?", ids).Find(&rows).Error; err != nil {
		return nil, err
	}
	created := map[string]bool{}
	for _, r := range rows {
		created[r.ServerID] = r.CreatedByNetwork
	}
	plan := &Plan{}
	for _, id := range ids {
		m := inv.Member(id)
		if m == nil {
			continue
		}
		if m.Role == RoleProxy || IsProxySoftware(m.Software) {
			return nil, Invalid("%s is a proxy; proxies are not torn down by the network", m.Name)
		}
		if !created[id] && !req.Force {
			return nil, Invalid("%s was not created by the network; tear it down with force", m.Name)
		}
		step, err := planTeardownServer(ctx, env, inv, m, req.Reasons[id])
		if err != nil {
			return nil, err
		}
		if !created[id] {
			step.Notes = append([]string{"WARNING: this server was NOT created by the network. It is deleted with all its files."}, step.Notes...)
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("%s was not created by the network and will be DELETED with all its files", m.Name))
		}
		plan.Steps = append(plan.Steps, step)
	}
	return plan, nil
}

func planTeardownServer(ctx context.Context, env *Env, inv *Inventory, m *MemberView, auto string) (PlanStep, error) {
	name := m.ProxyName
	if name == "" {
		name = m.Name
	}
	spec := teardownStep{ServerID: m.ServerID, ProxyName: name, Auto: auto}
	step := PlanStep{ServerID: m.ServerID, Name: "tear down " + m.Name, Changes: []Change{}}
	for _, p := range inv.Proxies {
		listed := false
		for _, e := range p.Servers {
			if e.ServerID == m.ServerID || strings.EqualFold(e.Name, name) {
				listed = true
				if e.Name != name {
					name = e.Name
					spec.ProxyName = name
				}
			}
		}
		tp := teardownProxy{ProxyID: p.ServerID, Name: p.Name, Software: p.Software,
			Runtime: p.BeaconLabs != nil && p.BeaconLabs.RuntimeRegister && p.Running}
		if listed {
			switch p.Software {
			case SoftwareVelocity:
				data, _, err := readVelocity(ctx, env, p.ServerID)
				if err != nil {
					return step, fmt.Errorf("reading velocity.toml of %s: %w", p.Name, err)
				}
				after, notes := VelocityUnregister(data, name)
				step.Changes = append(step.Changes, diffChange(velocityToml, p.Name+": "+strings.Join(notes, "; "), data, after))
			default:
				step.Changes = append(step.Changes, Change{Kind: "file", Path: "config.yml", Summary: p.Name + ": servers." + name + " removed"})
			}
			if tp.Runtime {
				step.Commands = append(step.Commands, p.Name+": labsvelocity servers unregister "+name)
			}
		}
		if p.BeaconLabs != nil {
			gpath := guardPath()
			data, err := env.Files.ReadFile(ctx, p.ServerID, gpath, MaxTextFile)
			if err == nil {
				if g, err := parseGuard(data); err == nil {
					if patches := guardPatches(g, name, AccessModeDefault, ""); len(patches) > 0 {
						tp.Guard = true
						after, err := PatchFile(FormatYAML, data, patches)
						if err != nil {
							return step, fmt.Errorf("patching %s on %s: %w", gpath, p.Name, err)
						}
						step.Changes = append(step.Changes, diffChange(gpath, p.Name+": server guard rule of "+name+" removed", data, after))
						if p.Running {
							step.Commands = append(step.Commands, p.Name+": serverguard reload")
						}
					}
				}
			}
		}
		if listed || tp.Guard {
			spec.Proxies = append(spec.Proxies, tp)
		}
	}
	step.Changes = append(step.Changes,
		Change{Kind: "power", Summary: "stop (kill after " + StopTimeout.String() + ")"},
		Change{Kind: "server", Summary: "delete the server and its files"})
	step.Notes = append(step.Notes, "LuckPerms permissions are kept (other servers may use them)")
	step.Data = kindData(kindTeardown, spec)
	return step, nil
}

func (teardown) RunStep(ctx context.Context, env *Env, run *StepRun) (json.RawMessage, error) {
	return runKindStep(ctx, env, run)
}

func (teardown) UndoStep(context.Context, *Env, *StepRun, json.RawMessage) error {
	return errors.New("a teardown cannot be undone")
}

func runTeardownStep(ctx context.Context, env *Env, run *StepRun, s teardownStep) (any, error) {
	var check func() error
	if s.Auto != "" {
		players, known := 0, false
		if running, err := env.Servers.Running(ctx, s.ServerID); err == nil {
			known = true
			if running {
				q, qerr := env.Servers.Query(ctx, s.ServerID)
				known = qerr == nil
				players = q.Players
			}
		}
		check = func() error { return checkAutomaticTeardown(env, s.ServerID, s.Auto, players, known) }
	}
	done, err := beginTeardown(s.ServerID, check)
	if err != nil {
		var skip *SkipStep
		if errors.As(err, &skip) {
			run.Logf("%s", skip.Reason)
		}
		return nil, err
	}
	defer done()
	// checked after the teardown mark: a move starting now sees the mark (servermove.Busy)
	if services.IsServerMoving(s.ServerID) {
		if s.Auto != "" {
			skip := &SkipStep{Reason: "not torn down: the server is being moved to another node; the next check tears it down"}
			run.Logf("%s", skip.Reason)
			return nil, skip
		}
		return nil, pufferpanel.ErrServerMoving
	}
	for _, p := range s.Proxies {
		run.Logf("unregistering from %s", p.Name)
		if err := unregisterFromProxy(ctx, env, run, p.ProxyID, p.Software, s.ProxyName, p.Runtime); err != nil {
			return nil, fmt.Errorf("%s: %w", p.Name, err)
		}
		if p.Guard {
			pr := &StepRun{JobID: run.JobID, Step: PlanStep{ServerID: p.ProxyID}, Logf: run.Logf}
			gpath := guardPath()
			data, err := env.Files.ReadFile(ctx, p.ProxyID, gpath, MaxTextFile)
			if err != nil {
				if IsNotFound(err) {
					continue
				}
				return nil, err
			}
			g, err := parseGuard(data)
			if err != nil {
				return nil, err
			}
			patches := guardPatches(g, s.ProxyName, AccessModeDefault, "")
			if len(patches) == 0 {
				continue
			}
			running, _ := env.Servers.Running(ctx, p.ProxyID)
			if _, err := runGuardStep(ctx, env, pr, guardStep{Path: gpath, Patches: patches, Reload: running}); err != nil {
				return nil, fmt.Errorf("%s: %w", p.Name, err)
			}
		}
	}
	if err := stopIfRunning(ctx, env, run, s.ServerID); err != nil && !errors.Is(err, pufferpanel.ErrServerNotFound) {
		return nil, fmt.Errorf("stopping: %w", err)
	}
	if err := env.Servers.Delete(ctx, s.ServerID); err != nil && !errors.Is(err, pufferpanel.ErrServerNotFound) {
		return nil, fmt.Errorf("deleting: %w", err)
	}
	run.Logf("deleted server %s", s.ServerID)
	if err := env.DB.Where("server_id = ?", s.ServerID).Delete(&models.NetworkMember{}).Error; err != nil {
		return nil, err
	}
	if err := removeFromGroups(env.DB, s.ServerID, nil, nil); err != nil {
		return nil, err
	}
	return nil, nil
}

func init() {
	RegisterAction(teardown{})
}
