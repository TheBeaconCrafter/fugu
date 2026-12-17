package network

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// ProxyRegisterRequest adds servers that already exist to proxies' server lists (action proxy-register), the
// same registration a spin-up does for a new server.
type ProxyRegisterRequest struct {
	Selector Selector `json:"selector"`
	// Proxies are the proxies' server ids (or names); empty means every proxy.
	Proxies []string `json:"proxies,omitempty"`
	// Name is the key in the proxies' server lists, for a single server. Without it the server's proxy name is
	// used, else one made from its name.
	Name string `json:"name,omitempty"`
	// Try adds the server to the proxies' try lists (Velocity: after a restart).
	Try bool `json:"try,omitempty"`
	// RestartProxies is none (default), restart or when-empty, for proxies that cannot register at runtime.
	RestartProxies string `json:"restartProxies,omitempty"`
}

type proxyRegister struct{}

func init() { RegisterAction(proxyRegister{}) }

func (proxyRegister) Name() string { return "proxy-register" }

var notProxyName = regexp.MustCompile(`[^a-z0-9_-]+`)

// proxyNameFor is the server list key for a member: its proxy name, else its name made safe (Survival World 2
// -> survival-world-2).
func proxyNameFor(m *MemberView) string {
	if proxyNamePattern.MatchString(m.ProxyName) {
		return m.ProxyName
	}
	name := strings.Trim(notProxyName.ReplaceAllString(strings.ToLower(m.Name), "-"), "-")
	if len(name) > 64 {
		name = strings.TrimRight(name[:64], "-")
	}
	if name == "" {
		name = strings.ToLower(m.ServerID)
	}
	return name
}

func (proxyRegister) Plan(ctx context.Context, env *Env, raw json.RawMessage) (*Plan, error) {
	var req ProxyRegisterRequest
	if err := decodeRequest(raw, &req); err != nil {
		return nil, err
	}
	switch req.RestartProxies {
	case "", "none", "restart", "when-empty":
	default:
		return nil, Invalid("restartProxies must be none, restart or when-empty")
	}
	inv, ids, err := planTargets(ctx, env, req.Selector)
	if err != nil {
		return nil, err
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name != "" {
		if len(ids) != 1 {
			return nil, Invalid("name works for a single server only")
		}
		if !proxyNamePattern.MatchString(req.Name) {
			return nil, Invalid("name must be 1-64 characters of a-z, 0-9, _ and -")
		}
	}

	if len(inv.Proxies) == 0 {
		return nil, Invalid("the network has no proxy")
	}
	proxies, err := pickProxies(inv, req.Proxies, nil)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(proxies, func(i, j int) bool { return proxies[i].Name < proxies[j].Name })
	book := addressBookFor(ctx, env, inv)
	plan := &Plan{Steps: []PlanStep{}}
	for _, id := range ids {
		m := inv.Member(id)
		if m == nil {
			continue
		}
		if isProxySoftware(m.Software) || m.Role == "proxy" {
			plan.Warnings = append(plan.Warnings, m.Name+" is a proxy itself and is left out")
			continue
		}
		name := req.Name
		if name == "" {
			name = proxyNameFor(m)
		}
		node, err := findNode(env.DB, fmt.Sprint(m.NodeID))
		if err != nil {
			return nil, fmt.Errorf("node of %s: %w", m.Name, err)
		}
		for _, p := range proxies {
			proxyNode, _ := memberNode(inv, p.ServerID)
			bh := book.BackendAddress(proxyNode, node, m.Port)
			on := containsFold(m.OnProxies, p.ServerID)
			for _, e := range p.Servers {
				if e.ServerID == id || (strings.EqualFold(e.Name, name) && e.Address == bh.Address) {
					on = true
				}
			}
			if on {
				plan.Warnings = append(plan.Warnings, fmt.Sprintf("%s is already on %s", m.Name, p.Name))
				continue
			}
			for _, e := range p.Servers {
				if strings.EqualFold(e.Name, name) {
					return nil, Invalid("%s already has a server named %s; give %s another name", p.Name, name, m.Name)
				}
			}
			st, w, err := planRegisterEntry(ctx, env, p, registerStep{Name: name, Address: bh.Address, Software: p.Software,
				Try: req.Try, Restart: req.RestartProxies})
			if err != nil {
				return nil, err
			}
			st.Name = fmt.Sprintf("add %s to %s as %s", m.Name, p.Name, name)
			if bh.Source != AddrSourceLoopback {
				st.Notes = append(st.Notes, fmt.Sprintf("%s reaches %s at %s (%s)", p.Name, node.Name, bh.Address, bh.Source))
			}
			if bh.Guess {
				w = append(w, fmt.Sprintf("%s: no address is known for reaching %s from the proxy's node, %s is a guess; "+
					"set the node's addresses (PUT /api/network/nodes/%d/addresses)", p.Name, node.Name, bh.Address, node.ID))
			}
			if p.ForwardingMode == "modern" && (m.Software == SoftwarePaper || SoftwareFamily(m.Software) == SoftwarePaper) {
				st.Notes = append(st.Notes, "players get through only when the server accepts the proxy's modern forwarding "+
					"(config/paper-global.yml: proxies.velocity.enabled and the forwarding secret)")
			}
			plan.Warnings = append(plan.Warnings, w...)
			plan.Steps = append(plan.Steps, st)
		}
	}
	if len(plan.Steps) == 0 && len(plan.Warnings) == 0 {
		plan.Warnings = append(plan.Warnings, "nothing to add")
	}
	return plan, nil
}

func isProxySoftware(s string) bool {
	switch s {
	case SoftwareVelocity, SoftwareBungeeCord, SoftwareWaterfall:
		return true
	}
	return false
}

func (proxyRegister) RunStep(ctx context.Context, env *Env, run *StepRun) (json.RawMessage, error) {
	return runKindStep(ctx, env, run)
}

func (proxyRegister) UndoStep(ctx context.Context, env *Env, run *StepRun, undo json.RawMessage) error {
	return undoKindStep(ctx, env, run, undo)
}
