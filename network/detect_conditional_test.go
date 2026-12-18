package network_test

import (
	"context"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// minecraftJavaTemplate mirrors the run commands of the standard "minecraft-java" template: one conditional
// line per mod launcher and environment, the Fabric line first, and an unconditional server.jar fallback.
func minecraftJavaTemplate(modlauncher string) *pufferpanel.Server {
	cmd := func(ifs, line string) map[string]any { return map[string]any{"if": ifs, "command": line} }
	return &pufferpanel.Server{
		Environment: pufferpanel.MetadataType{Type: "host"},
		Variables: map[string]pufferpanel.Variable{
			"modlauncher": {Value: modlauncher}, "version": {Value: "1.20.1"}, "forgebuild": {Value: "47.4.0"},
			"resolvedForgeVersion": {Value: "47.4.0"}, "memory": {Value: 2048}, "javaversion": {Value: "21"},
		},
		Execution: pufferpanel.Execution{Command: []any{
			cmd("env == 'host' && file_exists('fabric-server-launch.jar')", "java${javaversion} -Xmx${memory}M -jar fabric-server-launch.jar nogui"),
			cmd("env != 'host' && file_exists('fabric-server-launch.jar')", "java -Xmx${memory}M -jar fabric-server-launch.jar nogui"),
			cmd("env == 'host' && modlauncher == 'forge' && file_exists('libraries/net/minecraftforge/forge/' + version + '-' + forgebuild + '/unix_args.txt')",
				"java${javaversion} @user_jvm_args.txt @libraries/net/minecraftforge/forge/${version}-${forgebuild}/unix_args.txt nogui"),
			cmd("env == 'host' && modlauncher == 'forge' && os == 'windows' && file_exists('libraries/net/minecraftforge/forge/' + version + '-' + forgebuild + '/win_args.txt')",
				"java${javaversion} @user_jvm_args.txt @libraries/net/minecraftforge/forge/${version}-${forgebuild}/win_args.txt nogui"),
			cmd("env == 'host' && file_exists('server.jar') && modlauncher != 'forge'", "java${javaversion} -Xmx${memory}M -jar server.jar nogui"),
			cmd("", "java -Xmx${memory}M -jar server.jar nogui"),
		}},
	}
}

func TestActiveCommandFollowsConditions(t *testing.T) {
	files := func(names ...string) func(string) bool {
		return func(p string) bool {
			for _, n := range names {
				if n == p {
					return true
				}
			}
			return false
		}
	}
	assert.Contains(t, network.ActiveCommand(minecraftJavaTemplate("paper"), files("server.jar")), "-jar server.jar")
	assert.Contains(t, network.ActiveCommand(minecraftJavaTemplate("fabric"), files("fabric-server-launch.jar", "server.jar")), "fabric-server-launch.jar")
	assert.Contains(t, network.ActiveCommand(minecraftJavaTemplate("forge"), files("libraries/net/minecraftforge/forge/1.20.1-47.4.0/unix_args.txt")), "unix_args.txt")
	// nothing matches but the unconditional fallback
	assert.Equal(t, "java -Xmx${memory}M -jar server.jar nogui", network.ActiveCommand(minecraftJavaTemplate("forge"), files()))
	assert.Equal(t, "", network.ActiveCommand(&pufferpanel.Server{}, files()))

	info := network.ParseActiveCommand(minecraftJavaTemplate("forge"), files("libraries/net/minecraftforge/forge/1.20.1-47.4.0/unix_args.txt"))
	assert.Equal(t, network.SoftwareForge, info.Software)
	assert.Equal(t, "1.20.1-47.4.0", info.Version)
	assert.Empty(t, info.Jar)
}

func TestDetectWithConditionalTemplate(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name, modlauncher string
		setup             func(env *networktest.Env)
		software, version string
	}{
		{"paper server.jar is not fabric", "paper", func(env *networktest.Env) {
			env.Files.PutBytes("s", "server.jar", networktest.PaperJar("paper", "1.21.4"))
		}, "paper", "1.21.4"},
		{"asp fork", "paper", func(env *networktest.Env) {
			env.Servers.Def("s").Execution.Command = "java -jar asp-server.jar nogui"
			env.Files.PutBytes("s", "asp-server.jar", networktest.PaperJar("asp-server", "1.21.4"))
		}, "asp", "1.21.4"},
		{"forge modpack via unix_args", "forge", func(env *networktest.Env) {
			env.Files.Put("s", "libraries/net/minecraftforge/forge/1.20.1-47.4.0/unix_args.txt", "x")
			env.Files.Put("s", "run.sh", "java @user_jvm_args.txt @libraries/net/minecraftforge/forge/1.20.1-47.4.0/unix_args.txt \"$@\"\n")
		}, "forge", "1.20.1"},
		{"command jar missing falls back to run.sh", "forge", func(env *networktest.Env) {
			env.Files.Put("s", "run.sh", "java @user_jvm_args.txt @libraries/net/minecraftforge/forge/1.18.2-40.3.0/unix_args.txt \"$@\"\n")
		}, "forge", "1.18.2"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := networktest.NewEnv(t)
			addServer(env, "s", "S", nodeNA, 25565, "minecraft-java", minecraftJavaTemplate(c.modlauncher))
			c.setup(env)
			d := network.DetectServer(ctx, env.Env, "s")
			assert.Equal(t, c.software, d.Software, d.Sources)
			assert.Equal(t, c.version, d.Version, d.Sources)
		})
	}
}

// TestDetectPaperWhenTheJarCannotBeRead covers a Paper 26 server whose jar could not be downloaded in time (a
// slow node): Paper keeps NeoForged's remapping tools in libraries/net/neoforged and no version_history.json in
// its root, which must not read as NeoForge or Spigot.
func TestDetectPaperWhenTheJarCannotBeRead(t *testing.T) {
	ctx := context.Background()
	paper26 := func(env *networktest.Env) {
		env.Files.Put("s", "server.jar", "jar")
		env.Files.Put("s", "spigot.yml", "x")
		env.Files.Put("s", "bukkit.yml", "x")
		env.Files.Put("s", "config/paper-global.yml", "x")
		env.Files.Put("s", "libraries/net/neoforged/AutoRenamingTool/2.0.3/AutoRenamingTool-2.0.3.jar", "x")
		env.Files.Put("s", "libraries/net/neoforged/srgutils/1.0.9/srgutils-1.0.9.jar", "x")
	}
	cases := []struct {
		name, modlauncher string
		setup             func(env *networktest.Env)
		software          string
	}{
		{"the template says paper", "paper", paper26, network.SoftwarePaper},
		{"paper's config folder without a template hint", "", paper26, network.SoftwarePaper},
		{"spigot.yml alone is spigot", "", func(env *networktest.Env) {
			env.Files.Put("s", "server.jar", "jar")
			env.Files.Put("s", "spigot.yml", "x")
			env.Files.Put("s", "bukkit.yml", "x")
		}, network.SoftwareSpigot},
		{"a real neoforge install", "", func(env *networktest.Env) {
			env.Files.Put("s", "server.jar", "jar")
			env.Files.Put("s", "libraries/net/neoforged/neoforge/21.1.77/neoforge-21.1.77-universal.jar", "x")
		}, network.SoftwareNeoForge},
		{"a real forge install", "", func(env *networktest.Env) {
			env.Files.Put("s", "server.jar", "jar")
			env.Files.Put("s", "libraries/net/minecraftforge/forge/1.20.1-47.4.0/forge-1.20.1-47.4.0-universal.jar", "x")
		}, network.SoftwareForge},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := networktest.NewEnv(t)
			addServer(env, "s", "S", nodeNA, 25565, "minecraft-java", minecraftJavaTemplate(c.modlauncher))
			c.setup(env)
			if env.Files.Fail == nil {
				env.Files.Fail = map[string]error{}
			}
			env.Files.Fail["s:server.jar"] = context.DeadlineExceeded
			d := network.DetectServer(ctx, env.Env, "s")
			assert.Equal(t, c.software, d.Software, d.Sources)
			assert.Equal(t, "1.20.1", d.Version, d.Sources)
		})
	}
}

func TestBeaconLabsConfigWithSurrogateEscapes(t *testing.T) {
	// real configs contain emoji written as UTF-16 surrogate escapes, which SnakeYAML accepts
	cfg, err := network.ParseBeaconLabsConfig([]byte("prefix: \"\\uD83D\\uDE00 BeaconLabs\"\nlobby-server: lobby\nlimbo-server: limbo\nredis:\n  proxy-id: na\n"))
	require.NoError(t, err)
	assert.Equal(t, "lobby", cfg.LobbyServer)
	assert.Equal(t, "limbo", cfg.LimboServer)
	assert.Equal(t, "na", cfg.ProxyID)
	g, err := network.ParseBeaconLabsGuard([]byte("default-action: block\ndefault-action: BLOCK\nalways-allowed: [lobby]\n"))
	require.NoError(t, err, "duplicate keys: last wins like SnakeYAML")
	assert.Equal(t, "BLOCK", g.DefaultAction)
}

func TestModDriftOnlyWithinAMinecraftVersion(t *testing.T) {
	ctx := context.Background()
	env := networktest.NewEnv(t)
	fabric := func(id, mc, api string) {
		addServer(env, id, id, nodeNA, 25600, "minecraft-java", &pufferpanel.Server{Execution: pufferpanel.Execution{Command: "java -jar fabric-server-launch.jar"}})
		env.Files.PutBytes(id, "fabric-server-launch.jar", networktest.Jar(map[string]string{
			"META-INF/MANIFEST.MF": networktest.Manifest("Main-Class", "net.fabricmc.loader.impl.launch.server.FabricServerLauncher")}))
		env.Files.PutBytes(id, "server.jar", networktest.Jar(map[string]string{"version.json": `{"id":"` + mc + `"}`}))
		env.Files.PutBytes(id, "mods/fabric-api.jar", networktest.FabricMod("fabric-api", api))
	}
	fabric("a", "1.21.11", "0.141.6")
	fabric("b", "1.20.1", "0.92.6")
	fabric("c", "1.20.1", "0.92.7")
	inv, err := network.BuildInventory(ctx, env.Env)
	require.NoError(t, err)
	var drift []network.Warning
	for _, w := range inv.Warnings {
		if w.Kind == "plugin-drift" {
			drift = append(drift, w)
		}
	}
	require.Len(t, drift, 1, "%+v", drift)
	assert.Equal(t, []string{"b", "c"}, drift[0].Servers)
}
