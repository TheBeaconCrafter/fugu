package network_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	nodeNA = models.Node{ID: 1, Name: "nc1", PublicHost: "10.0.0.1", PrivateHost: "192.168.0.1"}
	nodeEU = models.Node{ID: 2, Name: "eu1", Nickname: "EU", PublicHost: "10.0.0.2", PrivateHost: "192.168.0.2"}
)

func addServer(env *networktest.Env, id, name string, node models.Node, port uint16, typ string, def *pufferpanel.Server) {
	nid := node.ID
	if def == nil {
		def = &pufferpanel.Server{}
	}
	if def.Execution.Command == nil {
		def.Execution.Command = "java -Xmx2G -jar server.jar nogui"
	}
	env.Servers.Add(&models.Server{Identifier: id, Name: name, RawNodeID: &nid, Node: node, Port: port, IP: "0.0.0.0", Type: typ}, def)
}

const velocityToml = `
bind = "0.0.0.0:25565"
player-info-forwarding-mode = "modern"

[servers]
lobby = "127.0.0.1:25601"
survival = "10.0.0.2:25602"
partner = "play.partner.net:25565"
try = ["lobby"]

[forced-hosts]
"survival.example.org" = ["survival"]
`

// networkFixture is a small network: a Velocity proxy with BeaconLabs on node NA, two Paper backends (one with a
// stale template version, one ASP fork on EU), a NanoLimbo, a Fabric server and a non-Minecraft server.
func networkFixture(t *testing.T) *networktest.Env {
	t.Helper()
	network.InvalidateDetection()
	stubAddresses(t, nil, nil)
	env := networktest.NewEnv(t)
	env.Now = func() time.Time { return time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC) }

	addServer(env, "proxy001", "NA Proxy", nodeNA, 25565, "minecraft-java", &pufferpanel.Server{Display: "Velocity"})
	env.Files.PutBytes("proxy001", "velocity.jar", networktest.VelocityJar("3.4.0-SNAPSHOT", "500"))
	env.Servers.Def("proxy001").Execution.Command = "java -jar velocity.jar"
	env.Files.Put("proxy001", "velocity.toml", velocityToml)
	env.Files.PutBytes("proxy001", "plugins/BeaconLabsVelocity-1.9.2.jar", networktest.VelocityPlugin("beaconlabsvelocity", "BeaconLabsVelocity", "1.9.2"))
	env.Files.Put("proxy001", "plugins/beaconlabsvelocity/config.yml", "lobby-server: lobby\nlimbo-server: limbo\nredis:\n  proxy-id: na\npublic-hostname: na.example.org\n")
	env.Files.Put("proxy001", "plugins/beaconlabsvelocity/servers.yml", "default-action: BLOCK\nalways-allowed: [lobby]\npermissions:\n  survival: beaconlabs.server.survival\n")
	env.Servers.SetRunning("proxy001", true, 7)

	addServer(env, "lobby001", "Lobby", nodeNA, 25601, "minecraft-java", &pufferpanel.Server{
		Variables: map[string]pufferpanel.Variable{"version": {Value: "1.20.1"}}})
	env.Files.PutBytes("lobby001", "server.jar", networktest.PaperJar("paper", "1.21.4"))
	env.Files.Put("lobby001", "version_history.json", `{"currentVersion":"git-Paper-232 (MC: 1.21.4)"}`)
	env.Files.PutBytes("lobby001", "plugins/LuckPerms.jar", networktest.BukkitPlugin("LuckPerms", "5.4.100"))
	env.Servers.SetRunning("lobby001", true, 3)

	addServer(env, "surv0001", "Survival", nodeEU, 25602, "minecraft-java", nil)
	env.Servers.Def("surv0001").Execution.Command = "java -jar asp-server.jar"
	env.Files.PutBytes("surv0001", "asp-server.jar", networktest.PaperJar("asp-server", "1.21.3"))
	env.Files.PutBytes("surv0001", "plugins/LuckPerms-5.4.102.jar", networktest.BukkitPlugin("LuckPerms", "5.4.102"))
	env.Files.Put("surv0001", "plugins/broken.jar", "not a zip")

	addServer(env, "limbo001", "Limbo", nodeNA, 25610, "minecraft-java", nil)
	env.Servers.Def("limbo001").Execution.Command = "java -jar NanoLimbo.jar"
	env.Files.PutBytes("limbo001", "NanoLimbo.jar", networktest.Jar(map[string]string{
		"META-INF/MANIFEST.MF": networktest.Manifest("Main-Class", "ua.nanit.limbo.NanoLimbo", "Implementation-Version", "1.9.8")}))
	env.Files.Put("limbo001", "settings.yml", "bind: {ip: 0.0.0.0, port: 25610}\n")

	addServer(env, "fabric01", "Modded", nodeEU, 25620, "minecraft-java", nil)
	env.Servers.Def("fabric01").Execution.Command = "java -jar fabric-server-launch.jar"
	env.Files.PutBytes("fabric01", "fabric-server-launch.jar", networktest.Jar(map[string]string{
		"META-INF/MANIFEST.MF": networktest.Manifest("Main-Class", "net.fabricmc.installer.ServerLauncher"),
		"install.properties":   "game-version=1.21.1\nloader-version=0.16.10\n"}))
	env.Files.PutBytes("fabric01", "mods/lithium.jar", networktest.FabricMod("lithium", "0.14.3"))
	env.Files.Put("fabric01", "mods/notes.txt", "x")

	addServer(env, "rust0001", "Rust", nodeEU, 28015, "rust", nil)
	return env
}

func TestBuildInventory(t *testing.T) {
	env := networkFixture(t)
	ctx := context.Background()
	until := env.Now().Add(2 * time.Hour)
	require.NoError(t, env.DB.Create(&models.NetworkMember{ServerID: "fabric01", Notes: "modded", TemporaryUntil: &until}).Error)
	spec, _ := json.Marshal(network.GroupSpec{Match: &network.Match{Software: []string{"paper"}}})
	require.NoError(t, env.DB.Create(&models.NetworkGroup{Name: "paper", RawSpec: string(spec)}).Error)
	spec, _ = json.Marshal(network.GroupSpec{Servers: []string{"lobby"}})
	require.NoError(t, env.DB.Create(&models.NetworkGroup{Name: "hub", RawSpec: string(spec)}).Error)

	inv, err := network.BuildInventory(ctx, env.Env)
	require.NoError(t, err)
	require.Len(t, inv.Members, 5, "the rust server is not a member")

	byID := map[string]network.MemberView{}
	for _, m := range inv.Members {
		byID[m.ServerID] = m
	}
	cases := []struct {
		id, software, version, role, proxyName, confidence, access string
	}{
		{"proxy001", "velocity", "3.4.0-SNAPSHOT", "proxy", "", "high", ""},
		{"lobby001", "paper", "1.21.4", "backend", "lobby", "high", "always"},
		{"surv0001", "paper", "1.21.3", "backend", "survival", "high", "permission"},
		{"limbo001", "nanolimbo", "1.9.8", "limbo", "", "high", ""},
		{"fabric01", "fabric", "1.21.1", "standalone", "", "high", ""},
	}
	for _, c := range cases {
		m, ok := byID[c.id]
		require.True(t, ok, c.id)
		assert.Equal(t, c.software, m.Software, c.id)
		assert.Equal(t, c.version, m.Version, c.id)
		assert.Equal(t, c.role, m.Role, c.id)
		assert.Equal(t, c.proxyName, m.ProxyName, c.id)
		assert.Equal(t, c.confidence, m.Confidence, c.id)
		assert.Equal(t, c.access, m.Access, c.id)
	}
	assert.Equal(t, "232", inv.Detections["lobby001"].Build, "build from version_history.json when the versions agree")
	assert.Equal(t, "asp-server.jar", byID["surv0001"].Jar)
	assert.Equal(t, "EU", byID["surv0001"].NodeName)
	assert.Equal(t, []string{"proxy001"}, byID["lobby001"].OnProxies)
	assert.Equal(t, 3, *byID["lobby001"].Players)
	assert.Nil(t, byID["surv0001"].Players)
	assert.Equal(t, "modded", byID["fabric01"].Notes)
	assert.Equal(t, []string{"hub", "paper"}, byID["lobby001"].Groups)
	assert.Equal(t, 1, byID["fabric01"].PluginCount)
	assert.Equal(t, "lithium", inv.Detections["fabric01"].Mods[0].ID)

	// a broken plugin jar is listed with an error, by file name
	plugins := inv.Detections["surv0001"].Plugins
	require.Len(t, plugins, 2)
	assert.Equal(t, "broken", plugins[0].ID)
	assert.NotEmpty(t, plugins[0].Error)

	require.Len(t, inv.Proxies, 1)
	p := inv.Proxies[0]
	assert.Equal(t, "na", p.ProxyID)
	assert.Equal(t, "na.example.org", p.PublicHostname)
	assert.Equal(t, "modern", p.ForwardingMode)
	assert.True(t, p.Running)
	assert.Equal(t, 7, *p.Players)
	require.NotNil(t, p.BeaconLabs)
	assert.True(t, p.BeaconLabs.RuntimeRegister)
	assert.Equal(t, "BLOCK", p.BeaconLabs.GuardDefault)
	assert.Equal(t, "lobby", p.BeaconLabs.LobbyServer)
	assert.Equal(t, []string{"lobby"}, p.Try)
	require.Len(t, inv.Externals, 1)
	assert.Equal(t, "partner", inv.Externals[0].Name)
	assert.NotNil(t, inv.Guards["proxy001"])

	require.Len(t, inv.Groups, 2)
	assert.Equal(t, "hub", inv.Groups[0].Name)
	assert.Equal(t, []string{"lobby001"}, inv.Groups[0].Members)
	assert.Equal(t, []string{"lobby001", "surv0001"}, inv.Groups[1].Members)

	kinds := map[string]network.Warning{}
	for _, w := range inv.Warnings {
		kinds[w.Kind] = w
	}
	assert.ElementsMatch(t, []string{"fabric01", "limbo001"}, kinds["not-on-proxy"].Servers)
	assert.ElementsMatch(t, []string{"lobby001", "surv0001"}, kinds["version-drift"].Servers)
	assert.ElementsMatch(t, []string{"lobby001", "surv0001"}, kinds["plugin-drift"].Servers)
	assert.Equal(t, []string{"fabric01"}, kinds["temporary-expiring"].Servers)
	assert.NotContains(t, kinds, "proxy-error")

	var cached int64
	env.DB.Model(&models.NetworkPluginCache{}).Count(&cached)
	assert.Positive(t, cached, "jar descriptors are cached")
}

func TestInventoryOverrides(t *testing.T) {
	env := networkFixture(t)
	require.NoError(t, env.DB.Create(&models.NetworkMember{ServerID: "limbo001", Role: network.RoleBackend, ProxyName: "void", Software: "paper"}).Error)
	require.NoError(t, env.DB.Create(&models.NetworkMember{ServerID: "rust0001", Role: network.RoleStandalone}).Error)
	inv, err := network.BuildInventory(context.Background(), env.Env)
	require.NoError(t, err)
	m := inv.Member("void")
	require.NotNil(t, m)
	assert.Equal(t, "limbo001", m.ServerID)
	assert.Equal(t, network.RoleBackend, m.Role)
	assert.Equal(t, "paper", m.Software)
	assert.NotNil(t, inv.Member("rust0001"), "a member row adds any server")
}

func TestInventoryDeadNodeDoesNotHang(t *testing.T) {
	env := networkFixture(t)
	for _, id := range []string{"surv0001", "fabric01", "rust0001"} {
		env.Files.Fail[id+":*"] = context.DeadlineExceeded
	}
	env.Files.Fail["proxy001:velocity.toml"] = network.Invalid("broken")
	start := time.Now()
	inv, err := network.BuildInventory(context.Background(), env.Env)
	require.NoError(t, err)
	assert.Less(t, time.Since(start), 5*time.Second)
	byID := map[string]network.MemberView{}
	for _, m := range inv.Members {
		byID[m.ServerID] = m
	}
	assert.Equal(t, network.SoftwareUnknown, byID["surv0001"].Software)
	assert.Contains(t, inv.Detections["surv0001"].Error, "deadline")
	assert.Equal(t, "paper", byID["lobby001"].Software, "servers on other nodes still work")
	kinds := map[string]bool{}
	for _, w := range inv.Warnings {
		kinds[w.Kind] = true
	}
	assert.True(t, kinds["server-error"])
	assert.True(t, kinds["proxy-error"])
	assert.Equal(t, "broken", inv.Proxies[0].Error)
}

func TestDetectionSignals(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name       string
		setup      func(env *networktest.Env)
		software   string
		version    string
		confidence string
	}{
		{"template version only", func(env *networktest.Env) {
			env.Servers.Def("s").Variables = map[string]pufferpanel.Variable{"version": {Value: "1.20.4"}}
			env.Servers.Def("s").Display = "Paper"
		}, "paper", "1.20.4", "low"},
		{"jar beats stale template", func(env *networktest.Env) {
			env.Servers.Def("s").Variables = map[string]pufferpanel.Variable{"version": {Value: "1.20.4"}}
			env.Files.PutBytes("s", "server.jar", networktest.PaperJar("purpur", "1.21.4"))
		}, "purpur", "1.21.4", "high"},
		{"forge libraries", func(env *networktest.Env) {
			env.Servers.Def("s").Execution.Command = "bash run.sh"
			env.Files.Put("s", "run.sh", "#!/bin/sh\njava @user_jvm_args.txt @libraries/net/minecraftforge/forge/1.20.1-47.2.0/unix_args.txt \"$@\"\n")
		}, "forge", "1.20.1", "high"},
		{"velocity by marker and log", func(env *networktest.Env) {
			env.Files.Put("s", "velocity.toml", "[servers]\n")
			env.Files.Put("s", "logs/latest.log", "[INFO]: Booting up Velocity 3.3.0-SNAPSHOT (git-x-b400)...\n")
		}, "velocity", "3.3.0-SNAPSHOT", "medium"},
		{"jar file name", func(env *networktest.Env) {
			env.Servers.Def("s").Execution.Command = "java -jar paper-1.21.4-232.jar"
			env.Files.Put("s", "paper-1.21.4-232.jar", "garbage")
		}, "paper", "1.21.4", "medium"},
		{"missing jar, vanilla files", func(env *networktest.Env) {
			env.Files.Put("s", "server.properties", "motd=x\n")
		}, "vanilla", "", "low"},
		{"bungee config", func(env *networktest.Env) {
			env.Files.Put("s", "config.yml", "listeners:\n- host: 0.0.0.0:25577\nservers: {}\n")
		}, "bungeecord", "", "low"},
		{"fabric via server jar", func(env *networktest.Env) {
			env.Servers.Def("s").Execution.Command = "java -jar fabric-server-launch.jar"
			env.Files.PutBytes("s", "fabric-server-launch.jar", networktest.Jar(map[string]string{
				"META-INF/MANIFEST.MF": networktest.Manifest("Main-Class", "net.fabricmc.loader.impl.launch.server.FabricServerLauncher")}))
			env.Files.Put("s", "fabric-server-launcher.properties", "serverJar=vanilla.jar\n")
			env.Files.PutBytes("s", "vanilla.jar", networktest.Jar(map[string]string{"version.json": `{"id":"1.21.1"}`}))
		}, "fabric", "1.21.1", "high"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := networktest.NewEnv(t)
			addServer(env, "s", "S", nodeNA, 25565, "minecraft-java", nil)
			c.setup(env)
			d := network.DetectServer(ctx, env.Env, "s")
			assert.Equal(t, c.software, d.Software, d.Sources)
			assert.Equal(t, c.version, d.Version, d.Sources)
			assert.Equal(t, c.confidence, d.Confidence, d.Sources)
		})
	}
}

// proxy entries map through DNS and the local node's interfaces, never through the port alone
func TestInventoryMapsRemoteEntries(t *testing.T) {
	env := networkFixture(t)
	stubAddresses(t, nil, &fakeResolver{hosts: map[string][]string{"eu.example.net": {"10.0.0.2"}}})
	env.Files.Put("proxy001", "velocity.toml", `
[servers]
lobby = "127.0.0.1:25601"
modded = "eu.example.net:25620"
fake = "203.0.113.9:25601"
partner = "play.partner.net:25565"
try = ["lobby"]
`)
	inv, err := network.BuildInventory(context.Background(), env.Env)
	require.NoError(t, err)
	byName := map[string]string{}
	for _, e := range inv.Proxies[0].Servers {
		byName[e.Name] = e.ServerID
	}
	assert.Equal(t, map[string]string{"lobby": "lobby001", "modded": "fabric01", "fake": "", "partner": ""}, byName)
	require.NotNil(t, inv.Addresses)
	assert.Equal(t, []network.NodeRoute{{FromNodeID: 1, Host: "eu.example.net"}}, inv.Addresses.Routes(2))
	var externals []string
	for _, e := range inv.Externals {
		externals = append(externals, e.Name)
	}
	assert.ElementsMatch(t, []string{"fake", "partner"}, externals)
}
