package network

import (
	"context"
	"errors"
	"strings"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
)

// Single-server plans for the server Software tab (docs/features/server-software.md). A scoped Env (ScopedEnv)
// plans against an inventory of one server: no other server, proxy or node is read, nothing network-wide
// (proxy registration, declarative, groups) is involved, and it works while the network screen is disabled.

// ErrOutOfScope is returned when a scoped plan selects another server than its scope.
var ErrOutOfScope = Invalid("only this server can be changed here")

// ScopedEnv returns a copy of env whose plans only see serverID.
func ScopedEnv(env *Env, serverID string) *Env {
	e := *env
	e.Scope = serverID
	return &e
}

// inventoryFor is the inventory plans resolve selectors over: one server for a scoped Env, else the network.
func inventoryFor(ctx context.Context, env *Env) (*Inventory, error) {
	if env.Scope != "" {
		return BuildServerInventory(ctx, env, env.Scope)
	}
	return BuildInventory(ctx, env)
}

// checkScope refuses selections outside a scoped Env.
func checkScope(env *Env, ids []string) error {
	if env.Scope == "" {
		return nil
	}
	for _, id := range ids {
		if id != env.Scope {
			return ErrOutOfScope
		}
	}
	return nil
}

// BuildServerInventory detects one server and returns an inventory with it as the only member. It works for
// servers excluded from the network screen and for servers of any type; callers check eligibility.
func BuildServerInventory(ctx context.Context, env *Env, serverID string) (*Inventory, error) {
	s, err := env.Servers.Get(ctx, serverID)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, ErrNotFound
	}
	row, err := memberRow(env.DB, serverID)
	if err != nil {
		return nil, err
	}
	u := &unreachable{nodeOf: map[string]uint{serverID: NodeIDOf(s)}, down: map[uint]error{}}
	tenv := &Env{DB: env.DB, Files: &timeoutFiles{Files: env.Files, u: u}, Servers: &timeoutServers{Servers: env.Servers, u: u},
		Now: env.Now, Logf: env.Logf, Scope: env.Scope}

	var running *bool
	var query *QueryResult
	statusDone := make(chan struct{})
	go func() {
		defer close(statusDone)
		if r, err := tenv.Servers.Running(ctx, serverID); err == nil {
			running = &r
			if r {
				if q, err := tenv.Servers.Query(ctx, serverID); err == nil && q.Online {
					query = &q
				}
			}
		}
	}()
	det := Detect(ctx, tenv, serverID)
	<-statusDone

	software := det.Software
	if row != nil && row.Software != "" {
		software = row.Software
	}
	m := MemberView{ServerID: s.Identifier, Name: s.Name, NodeID: NodeIDOf(s), NodeName: nodeName(s), IP: s.IP, Port: int(s.Port),
		Type: s.Type, Software: software, Version: det.Version, Jar: det.Jar, Confidence: det.Confidence, Groups: []string{},
		OnProxies: []string{}, PluginCount: len(det.Plugins) + len(det.Mods), Running: running}
	if s.Slug != nil {
		m.Slug = *s.Slug
	}
	if row != nil {
		m.Role, m.ProxyName, m.Notes = row.Role, row.ProxyName, row.Notes
	}
	if m.Role == "" {
		switch {
		case IsProxySoftware(m.Software):
			m.Role = RoleProxy
		case m.Software == SoftwareNanoLimbo:
			m.Role = RoleLimbo
		default:
			m.Role = RoleStandalone
		}
	}
	if query != nil {
		players, max := query.Players, query.MaxPlayers
		m.Players, m.MaxPlayers = &players, &max
	}
	return &Inventory{Members: []MemberView{m}, Proxies: []ProxyView{}, Groups: []GroupView{}, Externals: []ProxyServerEntry{},
		Warnings: []Warning{}, Detections: map[string]*Detection{serverID: det}, Guards: map[string]*BeaconLabsGuard{},
		ProxyConfigs: map[string]*ProxyConfig{}, GroupSpecs: map[string]GroupSpec{}, Servers: map[string]*models.Server{serverID: s},
		Excluded: map[string]bool{}}, nil
}

// memberRow returns the stored network member of a server (nil when there is none).
func memberRow(db *gorm.DB, serverID string) (*models.NetworkMember, error) {
	if db == nil {
		return nil, nil
	}
	var row models.NetworkMember
	err := db.Where("server_id = ?", serverID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		// the network tables are created by the migrations; a missing table means no member
		if strings.Contains(strings.ToLower(err.Error()), "no such table") {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}
