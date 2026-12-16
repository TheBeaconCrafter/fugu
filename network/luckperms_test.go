package network

import (
	"context"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

func TestLuckPermsApplies(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for _, c := range []struct {
		server, world, contexts string
		expiry                  int64
		want                    bool
	}{
		{"global", "global", "{}", 0, true},
		{"", "", "", 0, true},
		{"GLOBAL", "global", "{}", 0, true},
		{"proxy", "global", "{}", 0, true},
		{"lobby", "global", "{}", 0, false},
		{"global", "survival", "{}", 0, false},
		{"global", "global", `{"gamemode":["survival"]}`, 0, false},
		{"global", "global", "not json", 0, false},
		{"global", "global", "{}", now.Unix() + 60, true},
		{"global", "global", "{}", now.Unix() - 60, false},
	} {
		assert.Equal(t, c.want, lpApplies("proxy", c.server, c.world, c.contexts, c.expiry, now), "%+v", c)
	}
	assert.False(t, lpApplies("global", "proxy", "global", "{}", 0, now), "a server-specific node needs the proxy's name")
}

func TestLuckPermsResolution(t *testing.T) {
	l := &luckPermsInfo{Readable: true, Groups: map[string][]lpNode{
		"default":  {{"beaconlabs.server.fun", false}},
		"vip":      {{"beaconlabs.server.survival", true}, {"group.default", true}},
		"vip+":     {{"group.vip", true}},
		"admin":    {{"beaconlabs.*", true}, {"beaconlabs.server.fun", false}},
		"owner":    {{"*", true}},
		"denied":   {{"group.vip", true}, {"beaconlabs.server.survival", false}},
		"servers":  {{"beaconlabs.server.*", true}, {"beaconlabs.*", false}},
		"loop1":    {{"group.loop2", true}},
		"loop2":    {{"group.loop1", true}, {"beaconlabs.server.survival", true}},
		"disabled": {{"group.vip", false}},
	}}
	has := func(g, p string) bool { return l.has(g, p) }
	assert.True(t, has("vip", "beaconlabs.server.survival"))
	assert.True(t, has("vip+", "beaconlabs.server.survival"), "inherited")
	assert.True(t, has("admin", "beaconlabs.server.survival"), "wildcard")
	assert.False(t, has("admin", "beaconlabs.server.fun"), "an exact node beats a wildcard")
	assert.True(t, has("owner", "beaconlabs.server.fun"))
	assert.False(t, has("denied", "beaconlabs.server.survival"), "the group's own node beats its parent")
	assert.True(t, has("servers", "beaconlabs.server.fun"), "the longer wildcard wins")
	assert.True(t, has("loop1", "beaconlabs.server.survival"), "cycles end")
	assert.False(t, has("disabled", "beaconlabs.server.survival"), "a false parent node is no parent")
	assert.False(t, has("default", "beaconlabs.server.fun"))
	assert.False(t, has("missing", "beaconlabs.server.fun"))
	assert.Equal(t, []string{"loop2", "vip"}, l.groupsWith("beaconlabs.server.survival"))
	assert.Equal(t, []string{"admin", "loop1", "owner", "servers", "vip+"}, l.groupsInheriting("beaconlabs.server.survival"))
}

func TestParseLuckPermsGroupFiles(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	yml := `name: vip
permissions:
- beaconlabs.server.survival
- beaconlabs.server.fun:
    value: false
- beaconlabs.server.lobbyonly:
    value: true
    context:
      server: lobby
- beaconlabs.server.proxyonly:
    context:
      server: proxy
- beaconlabs.server.temp:
    expiry: 1
parents:
- default
- staff:
    context:
      world: survival
`
	name, nodes := parseLuckPermsGroup([]byte(yml), "proxy", now)
	assert.Equal(t, "vip", name)
	assert.Equal(t, []lpNode{{"beaconlabs.server.survival", true}, {"beaconlabs.server.fun", false}, {"beaconlabs.server.proxyonly", true},
		{"group.default", true}}, nodes)

	js := `{"name":"staff","permissions":[{"permission":"beaconlabs.server.survival","value":true},
		{"permission":"beaconlabs.server.fun","value":false,"context":{"server":["lobby"]}}],"parents":[{"group":"default"}]}`
	name, nodes = parseLuckPermsGroup([]byte(js), "proxy", now)
	assert.Equal(t, "staff", name)
	assert.Equal(t, []lpNode{{"beaconlabs.server.survival", true}, {"group.default", true}}, nodes)
}

func TestEditLuckPermsGroupFiles(t *testing.T) {
	yml := []byte("name: staff\npermissions:\n- group.member\n- beaconlabs.server.survival:\n    value: false\n- beaconlabs.server.survival:\n    value: true\n    context:\n      server: lobby\n")
	out, err := lpEditGroupYAML(yml, lpOp{Group: "staff", Permission: "beaconlabs.server.survival", Value: boolPtr(true)})
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, yaml.Unmarshal(out, &doc))
	assert.Equal(t, []any{"group.member",
		map[string]any{"beaconlabs.server.survival": map[string]any{"value": true, "context": map[string]any{"server": "lobby"}}},
		"beaconlabs.server.survival"}, doc["permissions"], "the lobby-only node stays")
	again, err := lpEditGroupYAML(out, lpOp{Group: "staff", Permission: "beaconlabs.server.survival", Value: boolPtr(true)})
	require.NoError(t, err)
	assert.Equal(t, string(out), string(again), "nothing to change")
	unset, err := lpEditGroupYAML(out, lpOp{Group: "staff", Permission: "beaconlabs.server.survival"})
	require.NoError(t, err)
	require.NoError(t, yaml.Unmarshal(unset, &doc))
	assert.Len(t, doc["permissions"], 2)
	fresh, err := lpEditGroupYAML([]byte("name: new\n"), lpOp{Group: "new", Permission: "a.b", Value: boolPtr(false)})
	require.NoError(t, err)
	assert.Equal(t, "name: new\npermissions:\n  - a.b:\n      value: false\n", string(fresh))

	js := []byte(`{"name":"staff","permissions":[{"permission":"beaconlabs.server.survival","value":false}]}`)
	out, err = lpEditGroupJSON(js, lpOp{Group: "staff", Permission: "beaconlabs.server.survival", Value: boolPtr(true)})
	require.NoError(t, err)
	assert.JSONEq(t, `{"name":"staff","permissions":[{"permission":"beaconlabs.server.survival","value":true}]}`, string(out))
	same, err := lpEditGroupJSON(out, lpOp{Group: "staff", Permission: "beaconlabs.server.survival", Value: boolPtr(true)})
	require.NoError(t, err)
	assert.Equal(t, out, same)
	out, err = lpEditGroupJSON(out, lpOp{Group: "staff", Permission: "beaconlabs.server.survival"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"name":"staff","permissions":[]}`, string(out))
}

// TestGuardPatchesProductionFile runs the real YAML engine over a production servers.yml: comments and the list
// indentation stay, and the plugin reads the result back.
func TestGuardPatchesProductionFile(t *testing.T) {
	data := []byte(`# Server Guard Configuration
# Controls which servers players can access

# Default action when a player attempts to join a server not explicitly allowed
# Options: ALLOW, BLOCK
default-action: BLOCK

# Servers that are always allowed (no permission required)
always-allowed:
  - lobby
  - hub
  - limbo

# Permission-based server access
# Format: server-name: permission
permissions:
  survival: beaconlabs.server.survival
  bw1: beaconlabs.server.bw
  april: beaconlabs.server.april
`)
	g, err := ParseBeaconLabsGuard(data)
	require.NoError(t, err)
	var patches []Patch
	patches = append(patches, guardPatches(g, "minigames", AccessModePermission, "beaconlabs.server.minigames")...)
	patches = append(patches, guardPatches(g, "april", AccessModeOpen, "")...)
	patches = append(patches, guardPatches(g, "hub", AccessModeDefault, "")...)
	patches = append(patches, guardPatches(g, "bw1", AccessModePermission, "beaconlabs.server.bw")...)
	out, err := PatchFile(FormatYAML, data, patches)
	require.NoError(t, err)
	got, err := ParseBeaconLabsGuard(out)
	require.NoError(t, err)
	assert.Equal(t, "BLOCK", got.DefaultAction)
	assert.Equal(t, []string{"lobby", "limbo", "april"}, got.AlwaysAllowed)
	assert.Equal(t, map[string]string{"survival": "beaconlabs.server.survival", "bw1": "beaconlabs.server.bw",
		"minigames": "beaconlabs.server.minigames"}, got.Permissions)
	assert.Contains(t, string(out), "# Server Guard Configuration\n")
	assert.Contains(t, string(out), "# Format: server-name: permission\npermissions:\n  survival: beaconlabs.server.survival\n")
	assert.Contains(t, string(out), "  - limbo\n")
}

// fakeServers answers Get and Definition for lpSource.
type fakeServers struct {
	Servers
	server *models.Server
	env    string
}

func (f fakeServers) Get(context.Context, string) (*models.Server, error) { return f.server, nil }
func (f fakeServers) Definition(context.Context, string) (*pufferpanel.Server, error) {
	return &pufferpanel.Server{Environment: pufferpanel.MetadataType{Type: f.env}}, nil
}

func TestLuckPermsSource(t *testing.T) {
	cfg := func(storage, addr string, prefix *string) *lpConfig {
		c := &lpConfig{Storage: storage}
		c.Data.Address, c.Data.Database, c.Data.Username, c.Data.Password, c.Data.TablePrefix = addr, "luckperms", "u", "p", prefix
		return c
	}
	local := &models.Server{Node: *models.LocalNode}
	remoteID := uint(4)
	remote := &models.Server{RawNodeID: &remoteID, Node: models.Node{ID: 4, Name: "nc-nano-nur", PublicHost: "eu.example.com", PrivateHost: "eu.example.com"}}
	envFor := func(s *models.Server, envType string) *Env {
		return &Env{Servers: fakeServers{server: s, env: envType}}
	}
	custom := "lp_"
	bad := "lp; DROP"

	src, note := lpSource(context.Background(), envFor(local, "host"), "p", "mariadb", cfg("MariaDB", "localhost", nil))
	assert.Empty(t, note)
	assert.Equal(t, lpSQLSource{Driver: "mysql", Kind: "mariadb", Host: "localhost", Port: 3306, Database: "luckperms", User: "u", Password: "p", Prefix: "luckperms_"}, src)

	src, note = lpSource(context.Background(), envFor(local, "host"), "p", "postgresql", cfg("postgresql", "[::1]:5433", &custom))
	assert.Empty(t, note)
	assert.Equal(t, "pgx", src.Driver)
	assert.Equal(t, "::1", src.Host)
	assert.Equal(t, 5433, src.Port)
	assert.Equal(t, "lp_", src.Prefix)
	assert.Equal(t, "PostgreSQL database luckperms on [::1]:5433", src.String())

	_, note = lpSource(context.Background(), envFor(remote, "host"), "p", "mariadb", cfg("MariaDB", "127.0.0.1:3306", nil))
	assert.Contains(t, note, "the proxy's node nc-nano-nur")
	assert.Contains(t, note, "cannot reach it")

	src, note = lpSource(context.Background(), envFor(remote, "host"), "p", "mysql", cfg("MySQL", "db.example.com", nil))
	assert.Empty(t, note, "a real host is reachable from anywhere")
	assert.Equal(t, "db.example.com", src.Host)

	_, note = lpSource(context.Background(), envFor(local, "docker"), "p", "mariadb", cfg("MariaDB", "localhost", nil))
	assert.Contains(t, note, "Docker container")

	_, note = lpSource(context.Background(), envFor(local, "host"), "p", "mariadb", cfg("MariaDB", "localhost", &bad))
	assert.Contains(t, note, "table prefix")
}

func TestLuckPermsConfigStorage(t *testing.T) {
	var cfg lpConfig
	require.NoError(t, yaml.Unmarshal([]byte("server: proxy\nstorage-method: yaml\nsplit-storage:\n  enabled: true\n  methods:\n    group: MariaDB\n"), &cfg))
	assert.Equal(t, "proxy", cfg.Server)
	assert.True(t, cfg.Split.Enabled)
	assert.Equal(t, "mariadb", lpNormalizeStorage(cfg.Split.Methods["group"]))
	assert.Equal(t, "h2", lpNormalizeStorage(""))
	assert.Equal(t, "postgresql", lpNormalizeStorage("PostgreSQL"))
	assert.Equal(t, "lpv", lpCommandPrefix(SoftwareVelocity))
	assert.Equal(t, "lpb", lpCommandPrefix(SoftwareWaterfall))
}
