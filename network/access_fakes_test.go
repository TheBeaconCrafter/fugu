package network_test

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

// fakeNet is a small network for proxy tests: two Velocity proxies (na on the local node, eu on node 3), both
// with BeaconLabsVelocity and LuckPerms, and a lobby backend. BuildInventory is replaced with a builder that
// reads the fakes (servers, member rows, velocity.toml), and PatchFile with a map-based YAML patcher.
type fakeNet struct {
	*networktest.Env
	proxies map[string]network.ProxyView
}

const testSecret = "s3cr3tForwarding"

func newFakeNet(t *testing.T) *fakeNet {
	t.Helper()
	network.FastTimings(t)
	network.ResetInventoryCache()
	t.Cleanup(network.ResetInventoryCache)
	env := networktest.NewEnv(t, &models.Node{})
	require.NoError(t, env.DB.Create(&models.Node{ID: 3, Name: "node3", PublicHost: "eu.example.com", PrivateHost: "10.0.0.3",
		PublicPort: 8080, PrivatePort: 8080, SFTPPort: 5657, Secret: "x"}).Error)
	f := &fakeNet{Env: env, proxies: map[string]network.ProxyView{}}
	stubAddresses(t, nil, nil)
	// the EU proxy reaches the local node over WireGuard
	require.NoError(t, env.DB.Create(&models.NetworkNodeAddress{NodeID: 0, Address: "10.66.66.1"}).Error)

	node0, node3 := uint(0), uint(3)
	add := func(id, name string, node *uint, port uint16, vars map[string]pufferpanel.Variable) {
		env.Servers.Add(&models.Server{Identifier: id, Name: name, RawNodeID: node, Port: port, Type: "minecraft-java"},
			&pufferpanel.Server{Variables: vars})
	}
	add("proxyna1", "Proxy NA", &node0, 25565, nil)
	add("proxyeu1", "Proxy EU", &node3, 25565, nil)
	add("lobby001", "lobby", &node0, 25566, map[string]pufferpanel.Variable{"port": {Value: 25566}, "rcon-port": {Value: "25601"}})
	env.Servers.SetRunning("proxyna1", true, 3)
	env.Servers.SetRunning("proxyeu1", true, 0)
	env.Servers.SetRunning("lobby001", true, 2)

	toml := "player-info-forwarding-mode = \"modern\"\nforwarding-secret-file = \"forwarding.secret\"\n\n[servers]\nlobby = \"127.0.0.1:25566\"\ntry = [\n  \"lobby\"\n]\n\n[forced-hosts]\n\"lobby.example.com\" = [\n  \"lobby\"\n]\n\n[advanced]\nlogin-ratelimit = 3000\n"
	for _, id := range []string{"proxyna1", "proxyeu1"} {
		env.Files.Put(id, "velocity.toml", toml)
		env.Files.Put(id, "forwarding.secret", testSecret+"\n")
		env.Files.Put(id, "plugins/beaconlabsvelocity/servers.yml", "# server guard\ndefault-action: BLOCK\nalways-allowed:\n  - lobby\npermissions:\n  survival: beaconlabs.server.survival\n")
		env.Files.Put(id, "plugins/luckperms/config.yml", "storage-method: yaml\n")
		env.Files.Put(id, "plugins/luckperms/yaml-storage/groups/default.yml", "name: default\npermissions:\n- group.member\n- beaconlabs.server.survival:\n    value: true\n")
		env.Files.Put(id, "plugins/luckperms/yaml-storage/groups/staff.yml", "name: staff\npermissions:\n- beaconlabs.server.survival:\n    value: false\n")
	}
	f.proxies["proxyna1"] = network.ProxyView{ServerID: "proxyna1", Name: "Proxy NA", Software: network.SoftwareVelocity, ProxyID: "na",
		BeaconLabs: &network.BeaconLabsInfo{Version: "1.9.0", RuntimeRegister: true, GuardDefault: "BLOCK"}}
	f.proxies["proxyeu1"] = network.ProxyView{ServerID: "proxyeu1", Name: "Proxy EU", Software: network.SoftwareVelocity, ProxyID: "eu",
		BeaconLabs: &network.BeaconLabsInfo{Version: "1.9.0", RuntimeRegister: true, GuardDefault: "BLOCK"}}

	// BeaconLabsVelocity 1.9.0 console replies
	env.Servers.OnCommand = func(id, cmd string) {
		parts := strings.Fields(cmd)
		switch {
		case len(parts) == 5 && parts[0] == "labsvelocity" && parts[2] == "register":
			env.Servers.AppendConsole(id, fmt.Sprintf("[12:00:00 INFO]: BeaconLabs servers: registered %s -> %s", parts[3], parts[4]))
		case len(parts) == 4 && parts[0] == "labsvelocity" && parts[2] == "unregister":
			env.Servers.AppendConsole(id, "[12:00:00 INFO]: BeaconLabs servers: unregistered "+parts[3])
		case len(parts) >= 6 && (parts[0] == "lpv" || parts[0] == "lpb") && parts[1] == "group" && parts[3] == "permission":
			// LuckPerms 5 replies (console colours stripped)
			switch {
			case parts[2] == "nosuch":
				env.Servers.AppendConsole(id, "[12:00:00 INFO]: [LP] A group named nosuch could not be found.")
			case parts[4] == "set" && len(parts) == 7:
				env.Servers.AppendConsole(id, fmt.Sprintf("[12:00:00 INFO]: [LP] Set %s to %s for %s in context global.", parts[5], parts[6], parts[2]))
			case parts[4] == "unset":
				env.Servers.AppendConsole(id, fmt.Sprintf("[12:00:00 INFO]: [LP] Unset %s for %s in context global.", parts[5], parts[2]))
			}
		case strings.HasPrefix(cmd, "lpv ") || strings.HasPrefix(cmd, "lpb ") || cmd == "serverguard reload":
			env.Servers.AppendConsole(id, "[12:00:00 INFO]: ok")
		}
	}

	prevInv, prevPatch := network.BuildInventory, network.PatchFile
	network.BuildInventory = f.build
	network.PatchFile = fakePatchFile
	t.Cleanup(func() { network.BuildInventory, network.PatchFile = prevInv, prevPatch })
	return f
}

func (f *fakeNet) build(ctx context.Context, env *network.Env) (*network.Inventory, error) {
	servers, err := env.Servers.List(ctx)
	if err != nil {
		return nil, err
	}
	var rows []models.NetworkMember
	env.DB.Find(&rows)
	byID := map[string]models.NetworkMember{}
	for _, r := range rows {
		byID[r.ServerID] = r
	}
	inv := &network.Inventory{}
	for _, s := range servers {
		node := uint(0)
		if s.RawNodeID != nil {
			node = *s.RawNodeID
		}
		mv := network.MemberView{ServerID: s.Identifier, Name: s.Name, NodeID: node, Port: int(s.Port), Type: s.Type,
			Role: network.RoleBackend, Software: network.SoftwarePaper, ProxyName: s.Name}
		if _, ok := f.proxies[s.Identifier]; ok {
			mv.Role, mv.Software = network.RoleProxy, network.SoftwareVelocity
		}
		if r, ok := byID[s.Identifier]; ok {
			if r.ProxyName != "" {
				mv.ProxyName = r.ProxyName
			}
			mv.CreatedByNetwork = r.CreatedByNetwork
			mv.TemporaryUntil = r.TemporaryUntil
		}
		inv.Members = append(inv.Members, mv)
	}
	for _, id := range []string{"proxyna1", "proxyeu1"} {
		p, ok := f.proxies[id]
		if !ok {
			continue
		}
		p.Running, _ = env.Servers.Running(ctx, id)
		p.Servers = nil
		if data, err := env.Files.ReadFile(ctx, id, "velocity.toml", 1<<20); err == nil {
			cfg, err := network.ParseVelocityConfig(data)
			if err != nil {
				return nil, err
			}
			p.ForwardingMode = cfg.ForwardingMode
			p.Try = cfg.Try
			for _, s := range cfg.Servers {
				e := network.ProxyServerEntry{Name: s.Name, Address: s.Address}
				for _, m := range inv.Members {
					if strings.EqualFold(m.ProxyName, s.Name) && m.Role != network.RoleProxy {
						e.ServerID = m.ServerID
					}
				}
				p.Servers = append(p.Servers, e)
			}
		}
		inv.Proxies = append(inv.Proxies, p)
	}
	return inv, nil
}

// fakePatchFile applies patches to YAML through maps (key order and comments are not kept: the real engine does
// that).
func fakePatchFile(format string, data []byte, patches []network.Patch) ([]byte, error) {
	if format != network.FormatYAML {
		return nil, fmt.Errorf("fake PatchFile only knows yaml, got %s", format)
	}
	root := map[string]any{}
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, err
	}
	if root == nil {
		root = map[string]any{}
	}
	for _, p := range patches {
		keys := splitPath(p.Path)
		parent := root
		for _, k := range keys[:len(keys)-1] {
			next, ok := parent[k].(map[string]any)
			if !ok {
				next = map[string]any{}
				parent[k] = next
			}
			parent = next
		}
		last := keys[len(keys)-1]
		switch p.Op {
		case network.PatchSet:
			parent[last] = p.Value
		case network.PatchUnset:
			delete(parent, last)
		case network.PatchAppend:
			list, _ := parent[last].([]any)
			parent[last] = append(list, p.Value)
		case network.PatchRemove:
			list, _ := parent[last].([]any)
			var kept []any
			for _, v := range list {
				if v != p.Value {
					kept = append(kept, v)
				}
			}
			if kept == nil {
				kept = []any{}
			}
			parent[last] = kept
		default:
			return nil, fmt.Errorf("unknown op %s", p.Op)
		}
	}
	return yaml.Marshal(root)
}

func splitPath(p string) []string {
	var out []string
	var cur strings.Builder
	for i := 0; i < len(p); i++ {
		if p[i] == '\\' && i+1 < len(p) && p[i+1] == '.' {
			cur.WriteByte('.')
			i++
			continue
		}
		if p[i] == '.' {
			out = append(out, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(p[i])
	}
	return append(out, cur.String())
}

func guardOf(t *testing.T, f *fakeNet, proxy string) map[string]any {
	t.Helper()
	data, ok := f.Files.Get(proxy, "plugins/beaconlabsvelocity/servers.yml")
	require.True(t, ok)
	out := map[string]any{}
	require.NoError(t, yaml.Unmarshal([]byte(data), &out))
	return out
}

func hostPort(addr string) (string, int) {
	h, p, _ := net.SplitHostPort(addr)
	n, _ := strconv.Atoi(p)
	return h, n
}
