package network

import (
	"context"
	"sort"
	"strings"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
)

// MemberProxyEntry is an entry of a proxy's server list that points at a member.
type MemberProxyEntry struct {
	ProxyServerID string           `json:"proxyServerId"`
	ProxyName     string           `json:"proxyName"`
	Entry         ProxyServerEntry `json:"entry"`
	// Access is the BeaconLabs server guard rule of the entry on that proxy (empty without BeaconLabs).
	Access string `json:"access,omitempty"`
}

// MemberDetail is GET /api/network/members/:serverId.
type MemberDetail struct {
	Member       MemberView         `json:"member"`
	Detection    *Detection         `json:"detection"`
	ProxyEntries []MemberProxyEntry `json:"proxyEntries"`
	// Proxy is set when the member is a proxy.
	Proxy *ProxyView `json:"proxy,omitempty"`
}

// MemberDetailOf builds a member's detail from an inventory (nil when ref is no member).
func MemberDetailOf(inv *Inventory, ref string) *MemberDetail {
	m := inv.Member(ref)
	if m == nil {
		return nil
	}
	d := &MemberDetail{Member: *m, Detection: inv.Detections[m.ServerID], ProxyEntries: []MemberProxyEntry{}}
	for i := range inv.Proxies {
		p := &inv.Proxies[i]
		if p.ServerID == m.ServerID {
			pv := *p
			d.Proxy = &pv
		}
		for _, e := range p.Servers {
			if e.ServerID == m.ServerID {
				d.ProxyEntries = append(d.ProxyEntries, MemberProxyEntry{ProxyServerID: p.ServerID, ProxyName: p.Name, Entry: e,
					Access: inv.Guards[p.ServerID].AccessFor(e.Name)})
			}
		}
	}
	return d
}

// PluginInstall is one plugin on one server.
type PluginInstall struct {
	ServerID string `json:"serverId"`
	Version  string `json:"version"`
	File     string `json:"file"`
	Platform string `json:"platform"`
	Error    string `json:"error,omitempty"`
}

// PluginRow is one plugin or mod across servers.
type PluginRow struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind is plugin or mod.
	Kind      string          `json:"kind"`
	Platforms []string        `json:"platforms"`
	Versions  []string        `json:"versions"`
	Latest    string          `json:"latest"`
	Drift     bool            `json:"drift"`
	Installs  []PluginInstall `json:"installs"`
}

// PluginMatrixServer is a column of the plugin matrix.
type PluginMatrixServer struct {
	ServerID string `json:"serverId"`
	Name     string `json:"name"`
	Software string `json:"software"`
	Version  string `json:"version"`
}

// PluginMatrix is GET /api/network/plugins.
type PluginMatrix struct {
	Servers []PluginMatrixServer `json:"servers"`
	Plugins []PluginRow          `json:"plugins"`
}

// BuildPluginMatrix lists every plugin and mod by id with the servers that have it. Latest is the highest
// installed version; Drift marks plugins installed in more than one version.
func BuildPluginMatrix(inv *Inventory, serverIDs []string) PluginMatrix {
	include := map[string]bool{}
	for _, id := range serverIDs {
		include[id] = true
	}
	out := PluginMatrix{Servers: []PluginMatrixServer{}, Plugins: []PluginRow{}}
	rows := map[string]*PluginRow{}
	for _, m := range inv.Members {
		if len(include) > 0 && !include[m.ServerID] {
			continue
		}
		out.Servers = append(out.Servers, PluginMatrixServer{ServerID: m.ServerID, Name: m.Name, Software: m.Software, Version: m.Version})
		d := inv.Detections[m.ServerID]
		if d == nil {
			continue
		}
		for kind, list := range map[string][]PluginInfo{"plugin": d.Plugins, "mod": d.Mods} {
			for _, p := range list {
				r := rows[p.ID]
				if r == nil {
					r = &PluginRow{ID: p.ID, Name: p.Name, Kind: kind, Platforms: []string{}, Versions: []string{}, Installs: []PluginInstall{}}
					rows[p.ID] = r
				}
				r.Installs = append(r.Installs, PluginInstall{ServerID: m.ServerID, Version: p.Version, File: p.File, Platform: p.Platform, Error: p.Error})
				if p.Platform != "" && !containsString(r.Platforms, p.Platform) {
					r.Platforms = append(r.Platforms, p.Platform)
				}
				if p.Version != "" && !containsString(r.Versions, p.Version) {
					r.Versions = append(r.Versions, p.Version)
				}
			}
		}
	}
	for _, id := range sortedMapKeys(rows) {
		r := rows[id]
		sort.Strings(r.Platforms)
		sort.SliceStable(r.Versions, func(i, j int) bool { return compareVersions(r.Versions[i], r.Versions[j]) > 0 })
		if len(r.Versions) > 0 {
			r.Latest = r.Versions[0]
		}
		r.Drift = len(r.Versions) > 1
		out.Plugins = append(out.Plugins, *r)
	}
	sort.SliceStable(out.Plugins, func(i, j int) bool {
		return strings.ToLower(out.Plugins[i].Name) < strings.ToLower(out.Plugins[j].Name)
	})
	return out
}

// Group errors.
var (
	ErrGroupNotFound = pufferpanel.CreateError("group not found", "ErrNetworkGroupNotFound")
	ErrGroupExists   = pufferpanel.CreateError("a group with this name exists", "ErrNetworkGroupExists")
)

// Refresh drops cached detections and jar descriptors of the servers (all when none given), so the next
// inventory reads everything again.
func Refresh(_ context.Context, env *Env, serverIDs []string) error {
	InvalidateDetection(serverIDs...)
	q := env.DB.Where("1 = 1")
	if len(serverIDs) > 0 {
		q = env.DB.Where("server_id IN ?", serverIDs)
	}
	return q.Delete(&models.NetworkPluginCache{}).Error
}
