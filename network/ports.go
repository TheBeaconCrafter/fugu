package network

import (
	"context"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/spf13/cast"
)

// Free ports for new servers: in panel.network.portRange, not used by any server on the node (panel record and
// every *port* variable of its definition), not used by any proxy entry, and not reserved by a spin-up that is
// creating its server right now.

// PortsView is GET /api/network/ports.
type PortsView struct {
	NodeID   uint   `json:"nodeId"`
	NodeName string `json:"nodeName"`
	Range    string `json:"range"`
	Ports    []int  `json:"ports"`
	// Used is how many ports of the range are taken.
	Used int `json:"used"`
}

var (
	reservedMu sync.Mutex
	// reserved holds "node:port" of servers being created.
	reserved = map[string]bool{}
)

func reserveKey(node uint, port int) string {
	return strconv.FormatUint(uint64(node), 10) + ":" + strconv.Itoa(port)
}

// reservePort marks a port as taken until release is called. It fails when already reserved.
func reservePort(node uint, port int) (release func(), ok bool) {
	reservedMu.Lock()
	defer reservedMu.Unlock()
	k := reserveKey(node, port)
	if reserved[k] {
		return nil, false
	}
	reserved[k] = true
	return func() {
		reservedMu.Lock()
		delete(reserved, k)
		reservedMu.Unlock()
	}, true
}

// usedPorts returns the ports taken on a node.
func usedPorts(ctx context.Context, env *Env, inv *Inventory, nodeID uint) (map[int]bool, error) {
	all, err := env.Servers.List(ctx)
	if err != nil {
		return nil, err
	}
	used := map[int]bool{}
	for _, s := range all {
		if serverNode(s) != nodeID {
			continue
		}
		if s.Port > 0 {
			used[int(s.Port)] = true
		}
		def, err := env.Servers.Definition(ctx, s.Identifier)
		if err != nil || def == nil {
			continue
		}
		for name, v := range def.Variables {
			if !strings.Contains(strings.ToLower(name), "port") {
				continue
			}
			if p, err := cast.ToIntE(v.Value); err == nil && p > 0 && p < 65536 {
				used[p] = true
			}
		}
	}
	if inv != nil {
		for _, p := range inv.Proxies {
			for _, e := range p.Servers {
				if _, port, err := net.SplitHostPort(e.Address); err == nil {
					if n, err := strconv.Atoi(port); err == nil {
						used[n] = true
					}
				}
			}
		}
	}
	reservedMu.Lock()
	prefix := strconv.FormatUint(uint64(nodeID), 10) + ":"
	for k := range reserved {
		if strings.HasPrefix(k, prefix) {
			if n, err := strconv.Atoi(strings.TrimPrefix(k, prefix)); err == nil {
				used[n] = true
			}
		}
	}
	reservedMu.Unlock()
	return used, nil
}

func serverNode(s *models.Server) uint {
	if s.NodeID != 0 {
		return s.NodeID
	}
	if s.RawNodeID != nil {
		return *s.RawNodeID
	}
	return 0
}

// FreePorts lists up to count free ports of the range on a node.
func FreePorts(ctx context.Context, env *Env, inv *Inventory, nodeID uint, count int) (*PortsView, error) {
	rng := config.NetworkPortRange.Value()
	low, high, err := config.ParsePortRange(rng)
	if err != nil {
		return nil, Invalid("panel.network.portRange: %s", err.Error())
	}
	used, err := usedPorts(ctx, env, inv, nodeID)
	if err != nil {
		return nil, err
	}
	view := &PortsView{NodeID: nodeID, Range: rng, Ports: []int{}}
	for p := low; p <= high; p++ {
		if used[p] {
			view.Used++
			continue
		}
		if len(view.Ports) < count {
			view.Ports = append(view.Ports, p)
		}
	}
	sort.Ints(view.Ports)
	return view, nil
}

// PortsFor answers GET /ports: free ports on a node (id or name; default the node of the first proxy).
func PortsFor(ctx context.Context, env *Env, nodeRef string, count int) (*PortsView, error) {
	inv, err := BuildInventory(ctx, env)
	if err != nil {
		return nil, err
	}
	if nodeRef == "" && len(inv.Proxies) > 0 {
		if n, ok := memberNode(inv, inv.Proxies[0].ServerID); ok {
			nodeRef = strconv.FormatUint(uint64(n), 10)
		}
	}
	node, err := findNode(env.DB, nodeRef)
	if err != nil {
		return nil, err
	}
	view, err := FreePorts(ctx, env, inv, node.ID, count)
	if err != nil {
		return nil, err
	}
	view.NodeName = node.Name
	return view, nil
}
