package network

import (
	"context"
	"fmt"
	"github.com/pufferpanel/pufferpanel/v3/beaconlabs"
	"net"
	"sort"
	"strconv"
	"strings"

	"github.com/hashicorp/go-version"
	"github.com/pelletier/go-toml/v2"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/spf13/cast"
)

// ProxyConfig is a proxy's server list as its config file has it.
type ProxyConfig struct {
	Bind                 string             `json:"bind,omitempty"`
	ForwardingMode       string             `json:"forwardingMode,omitempty"`
	ForwardingSecretFile string             `json:"forwardingSecretFile,omitempty"`
	Servers              []ProxyServerEntry `json:"servers"`
	Try                  []string           `json:"try"`
	// ForcedHosts maps a hostname to the servers it tries.
	ForcedHosts map[string][]string `json:"forcedHosts,omitempty"`
}

// ParseVelocityConfig reads velocity.toml.
func ParseVelocityConfig(data []byte) (*ProxyConfig, error) {
	var raw map[string]any
	if err := toml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("velocity.toml: %w", err)
	}
	cfg := &ProxyConfig{
		Bind:                 cast.ToString(raw["bind"]),
		ForwardingMode:       strings.ToLower(cast.ToString(raw["player-info-forwarding-mode"])),
		ForwardingSecretFile: cast.ToString(raw["forwarding-secret-file"]),
		Try:                  []string{},
		ForcedHosts:          map[string][]string{},
	}
	servers, _ := raw["servers"].(map[string]any)
	for name, v := range servers {
		if name == "try" {
			cfg.Try = cast.ToStringSlice(v)
			continue
		}
		if s, ok := v.(string); ok {
			cfg.Servers = append(cfg.Servers, ProxyServerEntry{Name: name, Address: s})
		}
	}
	if fh, ok := raw["forced-hosts"].(map[string]any); ok {
		for host, v := range fh {
			cfg.ForcedHosts[host] = cast.ToStringSlice(v)
		}
	}
	cfg.finish()
	return cfg, nil
}

// ParseBungeeConfig reads a BungeeCord or Waterfall config.yml.
func ParseBungeeConfig(data []byte) (*ProxyConfig, error) {
	var raw struct {
		Servers map[string]struct {
			Address string `yaml:"address"`
		} `yaml:"servers"`
		Listeners []struct {
			Host        string            `yaml:"host"`
			Priorities  []string          `yaml:"priorities"`
			ForcedHosts map[string]string `yaml:"forced_hosts"`
		} `yaml:"listeners"`
		IPForward bool `yaml:"ip_forward"`
	}
	if err := beaconlabs.DecodeYAML(data, &raw); err != nil {
		return nil, fmt.Errorf("config.yml: %w", err)
	}
	cfg := &ProxyConfig{Try: []string{}, ForcedHosts: map[string][]string{}}
	if raw.IPForward {
		cfg.ForwardingMode = "legacy"
	} else {
		cfg.ForwardingMode = "none"
	}
	for name, s := range raw.Servers {
		cfg.Servers = append(cfg.Servers, ProxyServerEntry{Name: name, Address: s.Address})
	}
	if len(raw.Listeners) > 0 {
		l := raw.Listeners[0]
		cfg.Bind = l.Host
		if l.Priorities != nil {
			cfg.Try = l.Priorities
		}
		for host, server := range l.ForcedHosts {
			cfg.ForcedHosts[host] = []string{server}
		}
	}
	cfg.finish()
	return cfg, nil
}

// finish sorts entries and marks try lists and forced hosts on them.
func (cfg *ProxyConfig) finish() {
	sort.Slice(cfg.Servers, func(i, j int) bool { return cfg.Servers[i].Name < cfg.Servers[j].Name })
	hosts := make([]string, 0, len(cfg.ForcedHosts))
	for h := range cfg.ForcedHosts {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)
	for i := range cfg.Servers {
		e := &cfg.Servers[i]
		e.TryIndex = -1
		for j, t := range cfg.Try {
			if t == e.Name {
				e.Try, e.TryIndex = true, j
				break
			}
		}
		for _, h := range hosts {
			for _, s := range cfg.ForcedHosts[h] {
				if s == e.Name {
					e.ForcedHosts = append(e.ForcedHosts, h)
				}
			}
		}
	}
}

// BeaconLabsConfig is BeaconLabsVelocity's plugins/beaconlabsvelocity/config.yml.
type BeaconLabsConfig struct {
	LobbyServer    string `json:"lobbyServer,omitempty"`
	LimboServer    string `json:"limboServer,omitempty"`
	ProxyID        string `json:"proxyId,omitempty"`
	PublicHostname string `json:"publicHostname,omitempty"`
}

// BeaconLabsGuard is BeaconLabsVelocity's server guard (plugins/beaconlabsvelocity/servers.yml).
type BeaconLabsGuard struct {
	// DefaultAction is ALLOW or BLOCK for servers that are not listed.
	DefaultAction string   `json:"defaultAction"`
	AlwaysAllowed []string `json:"alwaysAllowed"`
	// Permissions maps a proxy server name to the permission that allows joining it.
	Permissions map[string]string `json:"permissions"`
}

// BeaconLabs file locations on a proxy.
const (
	BeaconLabsFolder     = "plugins/beaconlabsvelocity"
	BeaconLabsConfigFile = BeaconLabsFolder + "/config.yml"
	BeaconLabsGuardFile  = BeaconLabsFolder + "/servers.yml"
	BeaconLabsPluginID   = "beaconlabsvelocity"
)

// findKey looks for a key in a YAML tree, top level first, then nested maps (depth first).
func findKey(node map[string]any, key string) (any, bool) {
	if v, ok := node[key]; ok {
		return v, true
	}
	keys := make([]string, 0, len(node))
	for k := range node {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if child, ok := node[k].(map[string]any); ok {
			if v, ok := findKey(child, key); ok {
				return v, true
			}
		}
	}
	return nil, false
}

// ParseBeaconLabsConfig reads config.yml (keys may sit in sections, e.g. redis.proxy-id).
func ParseBeaconLabsConfig(data []byte) (*BeaconLabsConfig, error) {
	var raw map[string]any
	if err := beaconlabs.DecodeYAML(data, &raw); err != nil {
		return nil, fmt.Errorf("beaconlabsvelocity config.yml: %w", err)
	}
	str := func(key string) string {
		v, _ := findKey(raw, key)
		return cast.ToString(v)
	}
	return &BeaconLabsConfig{LobbyServer: str("lobby-server"), LimboServer: str("limbo-server"), ProxyID: str("proxy-id"),
		PublicHostname: str("public-hostname")}, nil
}

// ParseBeaconLabsGuard reads servers.yml.
func ParseBeaconLabsGuard(data []byte) (*BeaconLabsGuard, error) {
	var raw map[string]any
	if err := beaconlabs.DecodeYAML(data, &raw); err != nil {
		return nil, fmt.Errorf("beaconlabsvelocity servers.yml: %w", err)
	}
	g := &BeaconLabsGuard{DefaultAction: "ALLOW", AlwaysAllowed: []string{}, Permissions: map[string]string{}}
	if v, ok := findKey(raw, "default-action"); ok && cast.ToString(v) != "" {
		g.DefaultAction = strings.ToUpper(cast.ToString(v))
	}
	if v, ok := findKey(raw, "always-allowed"); ok {
		g.AlwaysAllowed = cast.ToStringSlice(v)
	}
	if v, ok := findKey(raw, "permissions"); ok {
		for name, perm := range cast.ToStringMap(v) {
			g.Permissions[name] = cast.ToString(perm)
		}
	}
	return g, nil
}

// AccessFor returns the guard's rule for a proxy server name: always, permission, blocked or open.
func (g *BeaconLabsGuard) AccessFor(name string) string {
	if g == nil {
		return ""
	}
	for _, a := range g.AlwaysAllowed {
		if strings.EqualFold(a, name) {
			return "always"
		}
	}
	for n := range g.Permissions {
		if strings.EqualFold(n, name) {
			return "permission"
		}
	}
	if strings.EqualFold(g.DefaultAction, "BLOCK") {
		return "blocked"
	}
	return "open"
}

// RuntimeRegisterVersion is the first BeaconLabsVelocity version with "labsvelocity servers register".
const RuntimeRegisterVersion = "1.9.0"

// SupportsRuntimeRegister reports whether a BeaconLabsVelocity version can register servers at runtime.
func SupportsRuntimeRegister(v string) bool {
	have, err := version.NewVersion(strings.TrimPrefix(strings.TrimSpace(v), "v"))
	if err != nil {
		return false
	}
	return have.Core().GreaterThanOrEqual(version.Must(version.NewVersion(RuntimeRegisterVersion)))
}

// ProxyRead is everything read from one proxy.
type ProxyRead struct {
	View   ProxyView
	Config *ProxyConfig
	Guard  *BeaconLabsGuard
}

// ReadProxy reads a proxy's config (velocity.toml or config.yml) and BeaconLabsVelocity files. Errors are
// recorded in View.Error; a proxy whose config cannot be read still has a view.
func ReadProxy(ctx context.Context, env *Env, server *models.Server, d *Detection) *ProxyRead {
	pr := &ProxyRead{View: ProxyView{ServerID: server.Identifier, Name: server.Name, Servers: []ProxyServerEntry{}, Try: []string{}}}
	if d != nil {
		pr.View.Software, pr.View.Version = d.Software, d.Version
	}
	var cfg *ProxyConfig
	var err error
	if d != nil && d.Software == SoftwareVelocity {
		var data []byte
		if data, err = env.Files.ReadFile(ctx, server.Identifier, "velocity.toml", MaxTextFile); err == nil {
			cfg, err = ParseVelocityConfig(data)
		}
	} else {
		var data []byte
		if data, err = env.Files.ReadFile(ctx, server.Identifier, "config.yml", MaxTextFile); err == nil {
			cfg, err = ParseBungeeConfig(data)
		}
	}
	if err != nil {
		pr.View.Error = err.Error()
	} else {
		pr.Config = cfg
		pr.View.Servers = cfg.Servers
		pr.View.Try = cfg.Try
		pr.View.ForwardingMode = cfg.ForwardingMode
	}

	if p := FindPlugin(d, BeaconLabsPluginID); p != nil {
		info := &BeaconLabsInfo{Version: p.Version, RuntimeRegister: SupportsRuntimeRegister(p.Version)}
		if data, err := env.Files.ReadFile(ctx, server.Identifier, BeaconLabsConfigFile, MaxTextFile); err == nil {
			if c, err := ParseBeaconLabsConfig(data); err == nil {
				info.LobbyServer, info.LimboServer = c.LobbyServer, c.LimboServer
				pr.View.ProxyID, pr.View.PublicHostname = c.ProxyID, c.PublicHostname
			} else if pr.View.Error == "" {
				pr.View.Error = err.Error()
			}
		}
		if data, err := env.Files.ReadFile(ctx, server.Identifier, BeaconLabsGuardFile, MaxTextFile); err == nil {
			if g, err := ParseBeaconLabsGuard(data); err == nil {
				pr.Guard = g
				info.GuardDefault = g.DefaultAction
			} else if pr.View.Error == "" {
				pr.View.Error = err.Error()
			}
		}
		pr.View.BeaconLabs = info
	}
	return pr
}

// ReadBeaconLabsGuard reads a proxy's server guard (nil, nil when the proxy has none).
func ReadBeaconLabsGuard(ctx context.Context, env *Env, proxyServerID string) (*BeaconLabsGuard, error) {
	data, err := env.Files.ReadFile(ctx, proxyServerID, BeaconLabsGuardFile, MaxTextFile)
	if IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return ParseBeaconLabsGuard(data)
}

// NodeIDOf returns the node id of a server record (the local node's id for local servers).
func NodeIDOf(s *models.Server) uint {
	if s.RawNodeID != nil {
		return *s.RawNodeID
	}
	if s.NodeID != 0 {
		return s.NodeID
	}
	return s.Node.ID
}

func isLocalHost(host string) bool {
	switch strings.ToLower(host) {
	case "127.0.0.1", "localhost", "0.0.0.0", "::1", "::", "":
		return true
	}
	return strings.HasPrefix(host, "127.")
}

// SplitAddress splits host:port (port 25565 when missing).
func SplitAddress(addr string) (string, int) {
	addr = strings.TrimSpace(addr)
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return strings.Trim(addr, "[]"), 25565
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return host, 0
	}
	return host, port
}

// MapAddress finds the Fugu server a proxy entry's address points to: a loopback address means the proxy's
// node, otherwise the nodes whose public or private host (or a server's bound IP) matches; then the port.
// It returns "" for external servers.
func MapAddress(addr string, proxy *models.Server, servers []*models.Server) string {
	host, port := SplitAddress(addr)
	if port == 0 {
		return ""
	}
	nodes := map[uint]bool{}
	if isLocalHost(host) {
		nodes[NodeIDOf(proxy)] = true
	} else {
		for _, s := range servers {
			n := s.Node
			if strings.EqualFold(n.PublicHost, host) || strings.EqualFold(n.PrivateHost, host) {
				nodes[NodeIDOf(s)] = true
			}
		}
		if strings.EqualFold(proxy.Node.PublicHost, host) || strings.EqualFold(proxy.Node.PrivateHost, host) {
			nodes[NodeIDOf(proxy)] = true
		}
	}
	for _, s := range servers {
		if s.Identifier == proxy.Identifier || int(s.Port) != port {
			continue
		}
		if nodes[NodeIDOf(s)] || (!isLocalHost(host) && strings.EqualFold(s.IP, host)) {
			return s.Identifier
		}
	}
	return ""
}
