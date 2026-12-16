package network

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"go.yaml.in/yaml/v3"
	"gorm.io/gorm"
)

// Proxy file helpers: BeaconLabsVelocity's server guard (servers.yml), LuckPerms file storage, velocity.toml
// reads, and step kinds shared by access-apply, spin-up and teardown.

const velocityToml = "velocity.toml"

// pluginDir finds plugins/<name> on a server without case (Velocity uses the lowercase plugin id, people often
// write the display name). It returns plugins/<id> when nothing matches.
func pluginDir(ctx context.Context, env *Env, serverID, id string) string {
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

func guardPath(ctx context.Context, env *Env, proxyID string) string {
	return pluginDir(ctx, env, proxyID, "beaconlabsvelocity") + "/servers.yml"
}

// guardConfig is BeaconLabsVelocity's servers.yml.
type guardConfig struct {
	DefaultAction string            `yaml:"default-action"`
	AlwaysAllowed []string          `yaml:"always-allowed"`
	Permissions   map[string]string `yaml:"permissions"`
}

func parseGuard(data []byte) (*guardConfig, error) {
	g := &guardConfig{}
	if len(bytes.TrimSpace(data)) > 0 {
		if err := yaml.Unmarshal(data, g); err != nil {
			return nil, fmt.Errorf("servers.yml: %w", err)
		}
	}
	if g.Permissions == nil {
		g.Permissions = map[string]string{}
	}
	g.DefaultAction = strings.ToUpper(g.DefaultAction)
	if g.DefaultAction == "" {
		g.DefaultAction = "ALLOW"
	}
	return g, nil
}

func (g *guardConfig) always(name string) bool {
	for _, a := range g.AlwaysAllowed {
		if strings.EqualFold(a, name) {
			return true
		}
	}
	return false
}

// rule returns always-allowed, permission or default for a server name, and the permission node.
func (g *guardConfig) rule(name string) (string, string) {
	if g.always(name) {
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
func guardPatches(g *guardConfig, name, mode, permission string) []Patch {
	var out []Patch
	isAlways := g.always(name)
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

// luckPermsInfo is what Fugu can read of LuckPerms on a proxy.
type luckPermsInfo struct {
	Storage string
	// Readable is true for yaml/json file storage; Groups is then group -> permissions set to true.
	Readable bool
	Groups   map[string][]string
	Note     string
}

// maxLuckPermsGroups caps how many group files are read.
const maxLuckPermsGroups = 300

func readLuckPerms(ctx context.Context, env *Env, proxyID string) *luckPermsInfo {
	dir := pluginDir(ctx, env, proxyID, "luckperms")
	cfgData, err := env.Files.ReadFile(ctx, proxyID, dir+"/config.yml", MaxTextFile)
	if err != nil {
		if IsNotFound(err) {
			return nil
		}
		return &luckPermsInfo{Note: "could not read LuckPerms config.yml: " + err.Error()}
	}
	var cfg struct {
		Storage string `yaml:"storage-method"`
	}
	_ = yaml.Unmarshal(cfgData, &cfg)
	info := &luckPermsInfo{Storage: strings.ToLower(cfg.Storage)}
	if info.Storage == "" {
		info.Storage = "h2"
	}
	var folder string
	switch info.Storage {
	case "yaml", "json":
		folder = dir + "/" + info.Storage + "-storage/groups"
	default:
		info.Note = fmt.Sprintf("LuckPerms uses %s storage; Fugu reads groups only from yaml or json file storage, so which groups have a permission is unknown", info.Storage)
		return info
	}
	entries, err := env.Files.List(ctx, proxyID, folder)
	if err != nil {
		info.Note = "could not list LuckPerms groups: " + err.Error()
		return info
	}
	info.Readable = true
	info.Groups = map[string][]string{}
	n := 0
	for _, e := range entries {
		ext := path.Ext(e.Name)
		if !e.File || (ext != ".yml" && ext != ".yaml" && ext != ".json") {
			continue
		}
		if n++; n > maxLuckPermsGroups {
			info.Note = fmt.Sprintf("only the first %d groups were read", maxLuckPermsGroups)
			break
		}
		data, err := env.Files.ReadFile(ctx, proxyID, folder+"/"+e.Name, MaxTextFile)
		if err != nil {
			continue
		}
		name, perms := parseLuckPermsGroup(data)
		if name == "" {
			name = strings.TrimSuffix(e.Name, ext)
		}
		info.Groups[strings.ToLower(name)] = perms
	}
	return info
}

// parseLuckPermsGroup reads a LuckPerms yaml/json group file and returns its name and the permissions set to
// true (without context). Accepted item shapes: "perm", {perm: {value: true}}, {permission: perm, value: true}.
func parseLuckPermsGroup(data []byte) (string, []string) {
	var doc struct {
		Name        string `yaml:"name"`
		Permissions []any  `yaml:"permissions"`
	}
	if yaml.Unmarshal(data, &doc) != nil {
		return "", nil
	}
	var out []string
	for _, item := range doc.Permissions {
		switch v := item.(type) {
		case string:
			out = append(out, v)
		case map[string]any:
			if p, ok := v["permission"].(string); ok {
				if val, ok := v["value"].(bool); !ok || val {
					out = append(out, p)
				}
				continue
			}
			for k, inner := range v {
				m, _ := inner.(map[string]any)
				if val, ok := m["value"].(bool); ok && !val {
					continue
				}
				out = append(out, k)
			}
		}
	}
	sort.Strings(out)
	return doc.Name, out
}

// groupsWith returns the groups that have a permission.
func (l *luckPermsInfo) groupsWith(perm string) []string {
	out := []string{}
	if l == nil || !l.Readable {
		return out
	}
	for g, perms := range l.Groups {
		for _, p := range perms {
			if strings.EqualFold(p, perm) {
				out = append(out, g)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}

// readVelocity reads a proxy's velocity.toml (nil when missing).
func readVelocity(ctx context.Context, env *Env, proxyID string) ([]byte, *VelocityConfig, error) {
	data, err := env.Files.ReadFile(ctx, proxyID, velocityToml, MaxTextFile)
	if err != nil {
		return nil, nil, err
	}
	return data, ParseVelocityConfig(data), nil
}

// selectorGroups loads the stored group specs for Selector.Resolve.
func selectorGroups(db *gorm.DB) (map[string]GroupSpec, error) {
	var rows []models.NetworkGroup
	if err := db.Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]GroupSpec, len(rows))
	for _, r := range rows {
		var spec GroupSpec
		_ = json.Unmarshal([]byte(r.RawSpec), &spec)
		out[r.Name] = spec
	}
	return out, nil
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
