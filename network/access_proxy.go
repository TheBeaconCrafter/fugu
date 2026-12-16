package network

import (
	"context"
	"strings"
)

// Proxy file helpers: BeaconLabsVelocity's server guard (servers.yml), LuckPerms file storage, velocity.toml
// reads, and step kinds shared by access-apply, spin-up and teardown.

const velocityToml = "velocity.toml"

// findPluginDir finds plugins/<name> on a server without case (Velocity uses the lowercase plugin id, people often
// write the display name). It returns plugins/<id> when nothing matches.
func findPluginDir(ctx context.Context, env *Env, serverID, id string) string {
	entries, err := env.Files.List(ctx, serverID, "plugins")
	if err == nil {
		exact := ""
		for _, e := range entries {
			if e.File || !strings.EqualFold(e.Name, id) {
				continue
			}
			if e.Name == id {
				return "plugins/" + e.Name
			}
			if exact == "" {
				exact = e.Name
			}
		}
		if exact != "" {
			return "plugins/" + exact
		}
	}
	return "plugins/" + id
}

func guardPath() string { return BeaconLabsGuardFile }

// parseGuard reads servers.yml (an empty file is the plugin's defaults).
func parseGuard(data []byte) (*BeaconLabsGuard, error) {
	return ParseBeaconLabsGuard(data)
}

func guardAlways(g *BeaconLabsGuard, name string) bool {
	for _, a := range g.AlwaysAllowed {
		if strings.EqualFold(a, name) {
			return true
		}
	}
	return false
}

// guardRule returns always-allowed, permission or default for a server name, and the permission node.
func guardRule(g *BeaconLabsGuard, name string) (string, string) {
	if guardAlways(g, name) {
		return AccessAlways, ""
	}
	if p, ok := g.Permissions[name]; ok {
		return AccessPermission, p
	}
	return AccessDefault, ""
}

// newGuardFile is written when a proxy with BeaconLabsVelocity has no servers.yml yet.
const newGuardFile = "default-action: ALLOW\nalways-allowed: []\npermissions: {}\n"

// escapeKey escapes dots in a key for a Patch path.
func escapeKey(k string) string {
	return strings.ReplaceAll(k, ".", `\.`)
}

// guardPatches returns the servers.yml patches that give name a mode (open, permission or default).
func guardPatches(g *BeaconLabsGuard, name, mode, permission string) []Patch {
	var out []Patch
	isAlways := guardAlways(g, name)
	cur, hasPerm := g.Permissions[name]
	switch mode {
	case AccessModeOpen:
		if !isAlways {
			out = append(out, Patch{Op: PatchAppend, Path: "always-allowed", Value: name})
		}
		if hasPerm {
			out = append(out, Patch{Op: PatchUnset, Path: "permissions." + escapeKey(name)})
		}
	case AccessModePermission:
		if isAlways {
			out = append(out, Patch{Op: PatchRemove, Path: "always-allowed", Value: name})
		}
		if !hasPerm || cur != permission {
			out = append(out, Patch{Op: PatchSet, Path: "permissions." + escapeKey(name), Value: permission})
		}
	case AccessModeDefault:
		if isAlways {
			out = append(out, Patch{Op: PatchRemove, Path: "always-allowed", Value: name})
		}
		if hasPerm {
			out = append(out, Patch{Op: PatchUnset, Path: "permissions." + escapeKey(name)})
		}
	}
	return out
}

// readVelocity reads a proxy's velocity.toml (nil when missing).
func readVelocity(ctx context.Context, env *Env, proxyID string) ([]byte, *ProxyConfig, error) {
	data, err := env.Files.ReadFile(ctx, proxyID, velocityToml, MaxTextFile)
	if err != nil {
		return nil, nil, err
	}
	cfg, err := ParseVelocityConfig(data)
	return data, cfg, err
}

// groupSpecsOf returns the stored groups for Selector.Resolve (from the inventory, else the database).
func groupSpecsOf(env *Env, inv *Inventory) (map[string]GroupSpec, error) {
	if inv != nil && inv.GroupSpecs != nil {
		return inv.GroupSpecs, nil
	}
	_, specs, err := LoadGroupSpecs(env)
	return specs, err
}

// pickProxies returns the proxies named by refs (server id, name or proxy name), or all proxies passing keep
// when refs is empty.
func pickProxies(inv *Inventory, refs []string, keep func(*ProxyView) bool) ([]ProxyView, error) {
	var out []ProxyView
	if len(refs) == 0 {
		for _, p := range inv.Proxies {
			if keep == nil || keep(&p) {
				out = append(out, p)
			}
		}
		return out, nil
	}
	for _, ref := range refs {
		found := false
		for _, p := range inv.Proxies {
			if p.ServerID == ref || strings.EqualFold(p.Name, ref) || (p.ProxyID != "" && strings.EqualFold(p.ProxyID, ref)) {
				out = append(out, p)
				found = true
				break
			}
		}
		if !found {
			if m := inv.Member(ref); m != nil {
				for _, p := range inv.Proxies {
					if p.ServerID == m.ServerID {
						out = append(out, p)
						found = true
					}
				}
			}
		}
		if !found {
			return nil, Invalid("unknown proxy %q", ref)
		}
	}
	return out, nil
}

// diffChange builds a file change with before/after text (dropped above maxDiffText).
func diffChange(p, summary string, before, after []byte) Change {
	c := Change{Kind: "file", Path: p, Summary: summary}
	if len(before)+len(after) > maxDiffText {
		c.Truncated = true
		return c
	}
	c.Before, c.After = string(before), string(after)
	return c
}

const maxDiffText = 512 * 1024
