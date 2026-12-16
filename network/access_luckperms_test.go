package network_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

// nc1ServersYml is BeaconLabsVelocity's servers.yml as a production proxy has it (BLOCK by default, bw1 guarded by
// a permission that does not follow the beaconlabs.server.<name> pattern).
const nc1ServersYml = `# Server Guard Configuration
# Controls which servers players can access

# Default action when a player attempts to join a server not explicitly allowed
# Options: ALLOW, BLOCK
default-action: BLOCK

# Servers that are always allowed (no permission required)
always-allowed:
  - lobby
  - hub
  - auth
  - limbo

# Permission-based server access
# Format: server-name: permission
permissions:
  survival: beaconlabs.server.survival
  survival2: beaconlabs.server.survival2
  bw1: beaconlabs.server.bw
  minigames: beaconlabs.server.minigames
  t430s: beaconlabs.server.t430s
`

// lpConfigYml is the shape of LuckPerms' config.yml on a Velocity proxy with MariaDB storage (comments, blank lines
// and quoted values as LuckPerms writes them; the credentials are fake).
func lpConfigYml(server, address, prefix string) string {
	return `####################################################################################################
# +----------------------------------------------------------------------------------------------+ #
# |                                    LuckPerms configuration                                    | #
####################################################################################################

# The name of the server, used for server specific permissions.
server: ` + server + `

# How the plugin should store data
storage-method: MariaDB

# The following block defines the settings for remote database storage methods.
data:

  # Define the address and port for the database.
  address: ` + address + `

  # The name of the database to store LuckPerms data in.
  database: luckperms

  # Credentials for the database.
  username: 'fugu_test'
  password: 'not-a-secret'

  pool-settings:

    maximum-pool-size: 10

    minimum-idle: 10

    connection-timeout: 5000 # 5 seconds

    properties:
      useUnicode: true
      characterEncoding: utf8

  # The prefix for all LuckPerms SQL tables.
  table-prefix: '` + prefix + `'

  mongodb-collection-prefix: ''

  mongodb-connection-uri: ''

split-storage:
  enabled: false
  methods:
    user: h2
    group: h2

sync-minutes: -1
watch-files: true
messaging-service: auto
auto-push-updates: true
`
}

// lpRow is a row of <prefix>group_permissions.
type lpRow struct {
	name, perm string
	value      bool
	server     string
	world      string
	expiry     int64
	contexts   string
}

// nc1Rows mirror the production rows: inheritance through group.<name> nodes, wildcards, server/world contexts.
var nc1Rows = []lpRow{
	{"admin", "group.seniorstaff", true, "global", "global", 0, "{}"},
	{"admin", "beaconlabs.*", true, "global", "global", 0, "{}"},
	{"default", "beaconlabs.servers.phg", true, "global", "global", 0, "{}"},
	{"default", "beaconlabs.core.tp", false, "global", "global", 0, "{}"},
	{"donator", "group.vip+", true, "global", "global", 0, "{}"},
	{"donator", "beaconlabs.server.t430s", true, "global", "global", 0, "{}"},
	{"ente", "*", true, "ente", "global", 0, "{}"},
	{"ente", "group.donator", true, "global", "global", 0, "{}"},
	{"headadmin", "*", true, "global", "global", 0, "{}"},
	{"headadmin", "group.admin", true, "global", "global", 0, "{}"},
	{"juniorstaff", "group.donator", true, "global", "global", 0, "{}"},
	{"seniorstaff", "group.staff", true, "global", "global", 0, "{}"},
	{"staff", "group.juniorstaff", true, "global", "global", 0, "{}"},
	{"vip", "beaconlabs.server.survival2", true, "global", "global", 0, "{}"},
	{"vip", "beaconlabs.server.bw", true, "global", "global", 0, "{}"},
	{"vip", "group.veteran", true, "global", "global", 0, "{}"},
	{"vip+", "group.vip", true, "global", "global", 0, "{}"},
	{"youtuber", "beaconlabs.server.minigames", true, "global", "global", 0, "{}"},
	{"youtuber", "group.default", true, "global", "global", 0, "{}"},
	// contexts that do not apply to every player on the proxy, except the proxy's own server name
	{"lobbyonly", "beaconlabs.server.survival2", true, "lobby", "global", 0, "{}"},
	{"proxyonly", "beaconlabs.server.survival2", true, "proxy", "global", 0, "{}"},
	{"worldonly", "beaconlabs.server.survival2", true, "global", "survival", 0, "{}"},
	{"expired", "beaconlabs.server.survival2", true, "global", "global", 1, "{}"},
	{"ctxonly", "beaconlabs.server.survival2", true, "global", "global", 0, `{"gamemode":["survival"]}`},
}

var nc1Groups = []string{"admin", "default", "donator", "ente", "headadmin", "juniorstaff", "seniorstaff", "staff", "veteran",
	"vip", "vip+", "youtuber", "lobbyonly", "proxyonly", "worldonly", "expired", "ctxonly"}

// lpDatabase is a sqlite database with LuckPerms' SQL tables standing in for MariaDB.
type lpDatabase struct {
	path    string
	mu      sync.Mutex
	opened  []network.LuckPermsSQLSource
	failFor map[string]error // by host
}

func newLuckPermsDB(t *testing.T, prefix string, rows []lpRow, groups []string) *lpDatabase {
	t.Helper()
	d := &lpDatabase{path: filepath.Join(t.TempDir(), "luckperms.db"), failFor: map[string]error{}}
	db, err := sql.Open("sqlite3", d.path)
	require.NoError(t, err)
	defer db.Close()
	for _, q := range []string{
		"CREATE TABLE " + prefix + "groups (name VARCHAR(36) PRIMARY KEY)",
		"CREATE TABLE " + prefix + "group_permissions (id INTEGER PRIMARY KEY AUTOINCREMENT, name VARCHAR(36) NOT NULL, permission VARCHAR(200) NOT NULL, value BOOLEAN NOT NULL, server VARCHAR(36) NOT NULL, world VARCHAR(64) NOT NULL, expiry BIGINT NOT NULL, contexts VARCHAR(200) NOT NULL)",
	} {
		_, err := db.Exec(q)
		require.NoError(t, err)
	}
	for _, g := range groups {
		_, err := db.Exec("INSERT INTO "+prefix+"groups (name) VALUES (?)", g)
		require.NoError(t, err)
	}
	for _, r := range rows {
		_, err := db.Exec("INSERT INTO "+prefix+"group_permissions (name, permission, value, server, world, expiry, contexts) VALUES (?, ?, ?, ?, ?, ?, ?)",
			r.name, r.perm, r.value, r.server, r.world, r.expiry, r.contexts)
		require.NoError(t, err)
	}
	network.SetLuckPermsSQL(t, func(src network.LuckPermsSQLSource) (*sql.DB, error) {
		d.mu.Lock()
		d.opened = append(d.opened, src)
		fail := d.failFor[src.Host]
		d.mu.Unlock()
		if fail != nil {
			return nil, fail
		}
		return sql.Open("sqlite3", "file:"+d.path+"?mode=ro")
	})
	return d
}

func (d *lpDatabase) sources() []network.LuckPermsSQLSource {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]network.LuckPermsSQLSource{}, d.opened...)
}

// newNC1Net is the fake network with the production proxies' files: servers.yml, LuckPerms on MariaDB at localhost
// (NA on the panel's node, EU on node 3).
func newNC1Net(t *testing.T) (*fakeNet, *lpDatabase) {
	f := newFakeNet(t)
	db := newLuckPermsDB(t, "luckperms_", nc1Rows, nc1Groups)
	for _, id := range []string{"proxyna1", "proxyeu1"} {
		f.Files.Put(id, "plugins/beaconlabsvelocity/servers.yml", nc1ServersYml)
		f.Files.Put(id, "plugins/luckperms/config.yml", lpConfigYml("proxy", "localhost", "luckperms_"))
		require.NoError(t, f.Files.Delete(context.Background(), id, "plugins/luckperms/yaml-storage/groups/default.yml"))
		require.NoError(t, f.Files.Delete(context.Background(), id, "plugins/luckperms/yaml-storage/groups/staff.yml"))
	}
	return f, db
}

func TestGetAccessLuckPermsDatabase(t *testing.T) {
	f, db := newNC1Net(t)
	view, err := network.GetAccess(context.Background(), f.Env.Env)
	require.NoError(t, err)

	// only the proxy on the panel's node is read: localhost on node 3 is another machine
	srcs := db.sources()
	require.Len(t, srcs, 1)
	assert.Equal(t, network.LuckPermsSQLSource{Driver: "mysql", Kind: "mariadb", Host: "localhost", Port: 3306, Database: "luckperms",
		User: "fugu_test", Password: "not-a-secret", Prefix: "luckperms_"}, srcs[0])

	na, eu := view.Proxies[0], view.Proxies[1]
	assert.Equal(t, "mariadb", na.LuckPerms)
	assert.True(t, na.LuckPermsReadable)
	assert.Equal(t, "MariaDB database luckperms on localhost:3306", na.LuckPermsSource)
	assert.Equal(t, "global and server=proxy", na.LuckPermsContext)
	assert.Empty(t, na.Notes)
	assert.False(t, eu.LuckPermsReadable)
	require.Len(t, eu.Notes, 1)
	assert.Contains(t, eu.Notes[0], "the proxy's node 3")
	assert.Contains(t, eu.Notes[0], "cannot reach")
	assert.Empty(t, view.Notes, "the NA proxy's groups are shown")
	assert.Equal(t, "proxyna1", view.LuckPermsProxy)
	assert.Contains(t, view.LuckPermsGroups, "vip+")
	assert.Len(t, view.LuckPermsGroups, len(nc1Groups))

	byName := map[string]network.AccessEntry{}
	for _, e := range view.Entries {
		byName[e.Name] = e
	}
	s2 := byName["survival2"]
	assert.True(t, s2.GroupsKnown)
	assert.Equal(t, "permission", s2.Effective)
	assert.Equal(t, []string{"proxyonly", "vip"}, s2.Groups)
	assert.Equal(t, []string{"admin", "donator", "ente", "headadmin", "juniorstaff", "seniorstaff", "staff", "vip+"}, s2.InheritedGroups,
		"through group.<name> parents and wildcards; lobby/world/other contexts and expired nodes do not count")

	bw := byName["bw1"]
	assert.Equal(t, "beaconlabs.server.bw", bw.Permission)
	assert.Equal(t, []string{"vip"}, bw.Groups)

	lobby := byName["lobby"]
	assert.Equal(t, network.AccessAlways, lobby.Rule)
	assert.True(t, lobby.GroupsKnown)
	assert.Empty(t, lobby.Groups)
	assert.Equal(t, "allowed", byName["hub"].Effective)
}

func TestGetAccessLuckPermsUnreachable(t *testing.T) {
	f, db := newNC1Net(t)
	// the EU proxy names a real host; the database refuses the panel
	f.Files.Put("proxyeu1", "plugins/luckperms/config.yml", lpConfigYml("proxy-eu", "db.example.com:3307", "luckperms_"))
	db.failFor["db.example.com"] = errors.New("Access denied for user 'fugu_test'@'panel'")
	// and the NA proxy's database is gone
	f.Files.Put("proxyna1", "plugins/luckperms/config.yml", lpConfigYml("proxy", "localhost", "lp_"))

	view, err := network.GetAccess(context.Background(), f.Env.Env)
	require.NoError(t, err)
	hosts := map[string]int{}
	for _, s := range db.sources() {
		hosts[s.Host] = s.Port
	}
	assert.Equal(t, map[string]int{"localhost": 3306, "db.example.com": 3307}, hosts)
	assert.Contains(t, view.Proxies[0].Notes[0], "could not read LuckPerms groups from MariaDB database luckperms on localhost:3306")
	assert.Contains(t, view.Proxies[1].Notes[0], "Access denied")
	assert.Equal(t, "global and server=proxy-eu", view.Proxies[1].LuckPermsContext)
	require.NotEmpty(t, view.Notes)
	assert.Contains(t, view.Notes[0], "LuckPerms groups are unknown")
	for _, e := range view.Entries {
		assert.False(t, e.GroupsKnown)
	}
	assert.Empty(t, view.LuckPermsGroups)
}

func TestAccessApplyLuckPermsDatabase(t *testing.T) {
	f, _ := newNC1Net(t)
	runner := network.NewRunner(f.Env.Env, func() int { return 2 })
	req, _ := json.Marshal(network.AccessApplyRequest{Entries: []network.AccessEntryRequest{
		{Name: "survival2", Mode: "permission", Groups: []string{"vip", "YouTuber", "vip+"}, ExactGroups: true},
		// no permission given: bw1 keeps beaconlabs.server.bw from servers.yml
		{Name: "bw1", Mode: "permission", Groups: []string{"vip"}},
	}})
	plan, err := network.PlanFor(context.Background(), f.Env.Env, "access-apply", req)
	require.NoError(t, err)
	require.Len(t, plan.Steps, 3)
	assert.True(t, plan.Steps[0].Skip, "servers.yml already matches")
	assert.True(t, plan.Steps[1].Skip)
	lp := plan.Steps[2]
	assert.Equal(t, "LuckPerms on Proxy NA", lp.Name)
	assert.Equal(t, []string{
		"lpv group youtuber permission set beaconlabs.server.survival2 true",
		"lpv group vip+ permission set beaconlabs.server.survival2 true",
		"lpv group proxyonly permission unset beaconlabs.server.survival2",
		"lpv networksync",
	}, lp.Commands)
	assert.Contains(t, lp.Notes[0], "groups read from MariaDB database luckperms on localhost:3306")
	require.Len(t, lp.Changes, 3)
	assert.Equal(t, "group proxyonly loses beaconlabs.server.survival2", lp.Changes[2].Summary)

	job, err := runner.StartPlan(plan, req, 1, "")
	require.NoError(t, err)
	runner.Wait()
	v, err := runner.View(job.ID, true)
	require.NoError(t, err)
	require.Equal(t, network.StatusSuccess, v.Status, v.Steps)
	assert.Contains(t, v.Steps[2].Log, "Set beaconlabs.server.survival2 to true for youtuber in context global")
	assert.Equal(t, nc1ServersYml, mustGet(t, f, "proxyna1", "plugins/beaconlabsvelocity/servers.yml"), "servers.yml untouched")

	f.Servers.Commands["proxyna1"] = nil
	_, err = runner.Rollback(context.Background(), job.ID, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{
		"lpv group proxyonly permission set beaconlabs.server.survival2 true",
		"lpv group vip+ permission unset beaconlabs.server.survival2",
		"lpv group youtuber permission unset beaconlabs.server.survival2",
		"lpv networksync",
	}, f.Servers.Commands["proxyna1"])
}

func TestAccessApplyLuckPermsDatabaseErrors(t *testing.T) {
	f, _ := newNC1Net(t)
	// unknown groups are refused while planning
	req := `{"entries":[{"name":"survival2","mode":"permission","groups":["vipp"]}]}`
	_, err := network.PlanFor(context.Background(), f.Env.Env, "access-apply", json.RawMessage(req))
	require.Error(t, err)
	assert.Contains(t, err.Error(), `LuckPerms has no group "vipp"`)

	// a stopped proxy with database storage: LuckPerms must make the change, so the step fails
	f.Servers.SetRunning("proxyna1", false, 0)
	f.Servers.SetRunning("proxyeu1", false, 0)
	runner := network.NewRunner(f.Env.Env, func() int { return 1 })
	req = `{"entries":[{"name":"survival2","mode":"permission","groups":["youtuber"]}]}`
	plan, err := network.PlanFor(context.Background(), f.Env.Env, "access-apply", json.RawMessage(req))
	require.NoError(t, err)
	lp := plan.Steps[len(plan.Steps)-1]
	assert.Contains(t, strings.Join(lp.Notes, "\n"), "the proxy is stopped and LuckPerms uses mariadb storage")
	job, err := runner.StartPlan(plan, json.RawMessage(req), 1, "")
	require.NoError(t, err)
	runner.Wait()
	v, _ := runner.View(job.ID, true)
	assert.Equal(t, network.StatusFailed, v.Status)
	assert.Contains(t, v.Steps[len(v.Steps)-1].Message, "start the proxy and run the job again")
	assert.Empty(t, f.Servers.Commands["proxyna1"])
}

func TestAccessApplyLuckPermsGroupMissingOnConsole(t *testing.T) {
	// groups cannot be read (h2): the console reply tells that a group does not exist
	f := newFakeNet(t)
	f.Files.Put("proxyna1", "plugins/luckperms/config.yml", "storage-method: h2\n")
	f.Files.Put("proxyeu1", "plugins/luckperms/config.yml", "storage-method: h2\n")
	runner := network.NewRunner(f.Env.Env, func() int { return 1 })
	req := json.RawMessage(`{"entries":[{"name":"survival","mode":"permission","groups":["nosuch"]}]}`)
	job, err := runner.Start(context.Background(), "access-apply", req, "", 1, "")
	require.NoError(t, err)
	runner.Wait()
	v, _ := runner.View(job.ID, true)
	assert.Equal(t, network.StatusFailed, v.Status)
	assert.Contains(t, v.Steps[len(v.Steps)-1].Message, "could not be found")
}

func TestAccessApplyLuckPermsFilesStopped(t *testing.T) {
	f := newFakeNet(t)
	f.Servers.SetRunning("proxyna1", false, 0)
	f.Servers.SetRunning("proxyeu1", false, 0)
	runner := network.NewRunner(f.Env.Env, func() int { return 1 })
	req := json.RawMessage(`{"entries":[{"name":"survival","mode":"permission","groups":["staff"],"exactGroups":true}],"proxies":["na"]}`)
	plan, err := network.PlanFor(context.Background(), f.Env.Env, "access-apply", req)
	require.NoError(t, err)
	lp := plan.Steps[len(plan.Steps)-1]
	assert.Contains(t, strings.Join(lp.Notes, "\n"), "group files are edited directly")
	job, err := runner.StartPlan(plan, req, 1, "")
	require.NoError(t, err)
	runner.Wait()
	v, _ := runner.View(job.ID, true)
	require.Equal(t, network.StatusSuccess, v.Status, v.Steps)
	assert.Empty(t, f.Servers.Commands["proxyna1"])

	perms := func(group string) []any {
		var doc map[string]any
		require.NoError(t, yaml.Unmarshal([]byte(mustGet(t, f, "proxyna1", "plugins/luckperms/yaml-storage/groups/"+group+".yml")), &doc))
		return doc["permissions"].([]any)
	}
	assert.Equal(t, []any{"beaconlabs.server.survival"}, perms("staff"), "staff had it set to false")
	assert.Equal(t, []any{"group.member"}, perms("default"))

	view, err := network.GetAccess(context.Background(), f.Env.Env)
	require.NoError(t, err)
	for _, e := range view.Entries {
		if e.Name == "survival" {
			assert.Equal(t, []string{"staff"}, e.Groups)
		}
	}

	_, err = runner.Rollback(context.Background(), job.ID, nil)
	require.NoError(t, err)
	assert.Equal(t, []any{map[string]any{"beaconlabs.server.survival": map[string]any{"value": false}}}, perms("staff"))
	assert.Equal(t, []any{"group.member", "beaconlabs.server.survival"}, perms("default"))
}

func TestAccessApplyBungeeLuckPerms(t *testing.T) {
	f := newFakeNet(t)
	p := f.proxies["proxyna1"]
	p.Software, p.BeaconLabs = network.SoftwareBungeeCord, nil
	f.proxies["proxyna1"] = p
	req := json.RawMessage(`{"entries":[{"name":"survival","mode":"permission","groups":["staff"]}],"luckpermsProxy":"proxyna1"}`)
	plan, err := network.PlanFor(context.Background(), f.Env.Env, "access-apply", req)
	require.NoError(t, err)
	lp := plan.Steps[len(plan.Steps)-1]
	assert.Equal(t, []string{"lpb group staff permission set beaconlabs.server.survival true", "lpb networksync"}, lp.Commands)
}

func mustGet(t *testing.T, f *fakeNet, id, p string) string {
	t.Helper()
	s, ok := f.Files.Get(id, p)
	require.True(t, ok, p)
	return s
}
