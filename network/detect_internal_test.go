package network

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func zipOf(t *testing.T, files map[string]string) *zip.Reader {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		f, err := w.Create(n)
		require.NoError(t, err)
		_, _ = f.Write([]byte(files[n]))
	}
	require.NoError(t, w.Close())
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	require.NoError(t, err)
	return zr
}

func manifest(kv ...string) string {
	s := "Manifest-Version: 1.0\r\n"
	for i := 0; i+1 < len(kv); i += 2 {
		s += kv[i] + ": " + kv[i+1] + "\r\n"
	}
	return s + "\r\n"
}

func TestInspectJarSoftware(t *testing.T) {
	cases := []struct {
		name                     string
		files                    map[string]string
		software, version, build string
	}{
		{"paper", map[string]string{"META-INF/MANIFEST.MF": manifest("Main-Class", "io.papermc.paperclip.Main"),
			"META-INF/versions.list": "x\tpaper-1.21.4\tpaper-1.21.4.jar\n", "version.json": `{"id":"1.21.4"}`}, SoftwarePaper, "1.21.4", ""},
		{"asp fork is asp", map[string]string{"META-INF/MANIFEST.MF": manifest("Main-Class", "io.papermc.paperclip.Main"),
			"META-INF/versions.list": "x\tasp-server-1.21.4\tasp-server-1.21.4.jar\n"}, SoftwareASP, "1.21.4", ""},
		{"aspaper bundle", map[string]string{"META-INF/MANIFEST.MF": manifest("Main-Class", "io.papermc.paperclip.Main"),
			"META-INF/versions.list": "d77e669b\t26.3\t26.3/aspaper-26.3.jar\n"}, SoftwareASP, "26.3", ""},
		{"pufferfish stays paper", map[string]string{"META-INF/MANIFEST.MF": manifest("Main-Class", "io.papermc.paperclip.Main"),
			"META-INF/versions.list": "x\t1.21.4\tpufferfish-1.21.4.jar\n"}, SoftwarePaper, "1.21.4", ""},
		{"purpur", map[string]string{"META-INF/MANIFEST.MF": manifest("Main-Class", "io.papermc.paperclip.Main"),
			"META-INF/versions.list": "x\tpurpur-1.21.3\tpurpur-1.21.3.jar\n"}, SoftwarePurpur, "1.21.3", ""},
		{"folia", map[string]string{"META-INF/versions.list": "x\tfolia-1.21.4\tfolia-1.21.4.jar\n"}, SoftwareFolia, "1.21.4", ""},
		{"velocity", map[string]string{"META-INF/MANIFEST.MF": manifest("Main-Class", "com.velocitypowered.proxy.Velocity",
			"Implementation-Version", "3.4.0-SNAPSHOT (git-abc123-b500)")}, SoftwareVelocity, "3.4.0-SNAPSHOT", "500"},
		{"waterfall", map[string]string{"META-INF/MANIFEST.MF": manifest("Main-Class", "net.md_5.bungee.Bootstrap",
			"Implementation-Version", "git:Waterfall-Bootstrap:1.21-R0.1-SNAPSHOT:abc:582")}, SoftwareWaterfall, "1.21", "582"},
		{"bungeecord", map[string]string{"META-INF/MANIFEST.MF": manifest("Main-Class", "net.md_5.bungee.Bootstrap",
			"Implementation-Version", "git:BungeeCord-Bootstrap:1.21-R0.1-SNAPSHOT:abc:1900")}, SoftwareBungeeCord, "1.21", "1900"},
		{"nanolimbo", map[string]string{"META-INF/MANIFEST.MF": manifest("Main-Class", "ua.nanit.limbo.NanoLimbo", "Implementation-Version", "1.9.8")},
			SoftwareNanoLimbo, "1.9.8", ""},
		{"fabric launcher", map[string]string{"META-INF/MANIFEST.MF": manifest("Main-Class", "net.fabricmc.installer.ServerLauncher"),
			"install.properties": "game-version=1.21.4\nloader-version=0.16.10\n"}, SoftwareFabric, "1.21.4", "0.16.10"},
		{"vanilla", map[string]string{"META-INF/MANIFEST.MF": manifest("Main-Class", "net.minecraft.bundler.Main"), "version.json": `{"id":"1.21.4"}`},
			SoftwareVanilla, "1.21.4", ""},
		{"spigot", map[string]string{"META-INF/versions.list": "x\tspigot-1.21.4-R0.1-SNAPSHOT\tspigot-1.21.4-R0.1-SNAPSHOT.jar\n"},
			SoftwareSpigot, "1.21.4", ""},
		{"not server software", map[string]string{"plugin.yml": "name: X\nversion: 1\n"}, "", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			info := inspectJar(zipOf(t, c.files))
			assert.Equal(t, c.software, info.Software)
			assert.Equal(t, c.version, info.Version)
			assert.Equal(t, c.build, info.Build)
		})
	}
}

func TestParseManifestContinuation(t *testing.T) {
	m := parseManifest([]byte("Manifest-Version: 1.0\r\nImplementation-Title: Very long\r\n  title\r\nMain-Class: a.B\r\n\r\nName: x\r\nMain-Class: no\r\n"))
	assert.Equal(t, "Very long title", m["Implementation-Title"])
	assert.Equal(t, "a.B", m["Main-Class"])
}

func TestParseDescriptors(t *testing.T) {
	cases := []struct {
		name                  string
		files                 map[string]string
		id, version, platform string
		count                 int
	}{
		{"plugin.yml", map[string]string{"plugin.yml": "name: LuckPerms\nversion: 5.4.102\nauthor: Luck\n"}, "luckperms", "5.4.102", PlatformBukkit, 1},
		{"numeric version", map[string]string{"plugin.yml": "name: X\nversion: 1.5\n"}, "x", "1.5", PlatformBukkit, 1},
		{"paper-plugin.yml wins over plugin.yml", map[string]string{"paper-plugin.yml": "name: P\nversion: 2\n", "plugin.yml": "name: P\nversion: 2\n"}, "p", "2", PlatformPaper, 1},
		{"bungee", map[string]string{"bungee.yml": "name: B\nversion: '1'\n"}, "b", "1", PlatformBungee, 1},
		{"velocity and bukkit in one jar", map[string]string{"plugin.yml": "name: Both\nversion: 1\n", "velocity-plugin.json": `{"id":"both","version":"1"}`},
			"both", "1", PlatformBukkit, 2},
		{"velocity", map[string]string{"velocity-plugin.json": `{"id":"beaconlabsvelocity","name":"BeaconLabsVelocity","version":"1.9.2"}`},
			"beaconlabsvelocity", "1.9.2", PlatformVelocity, 1},
		{"fabric", map[string]string{"fabric.mod.json": `{"id":"lithium","version":"0.14.3","authors":["a",{"name":"b"}]}`}, "lithium", "0.14.3", PlatformFabric, 1},
		{"quilt", map[string]string{"quilt.mod.json": `{"quilt_loader":{"id":"qm","version":"1.0","metadata":{"name":"Q"}}}`}, "qm", "1.0", PlatformQuilt, 1},
		{"forge with jarVersion", map[string]string{"META-INF/mods.toml": "modLoader=\"javafml\"\n[[mods]]\nmodId=\"jei\"\nversion=\"${file.jarVersion}\"\ndisplayName=\"JEI\"\n",
			"META-INF/MANIFEST.MF": manifest("Implementation-Version", "19.21.0.247")}, "jei", "19.21.0.247", PlatformForge, 1},
		{"neoforge", map[string]string{"META-INF/neoforge.mods.toml": "[[mods]]\nmodId=\"create\"\nversion=\"6.0.0\"\n"}, "create", "6.0.0", PlatformNeoForge, 1},
		{"none", map[string]string{"a.txt": "x"}, "", "", "", 0},
		{"broken yaml", map[string]string{"plugin.yml": "name: [\n"}, "", "", "", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := parseDescriptors(zipOf(t, c.files))
			require.Len(t, got, c.count)
			if c.count > 0 {
				assert.Equal(t, c.id, got[0].ID)
				assert.Equal(t, c.version, got[0].Version)
				assert.Equal(t, c.platform, got[0].Platform)
			}
		})
	}
}

func TestParseVersionFiles(t *testing.T) {
	v, b := parseVersionHistory([]byte(`{"currentVersion":"git-Paper-232 (MC: 1.21.4)"}`))
	assert.Equal(t, "1.21.4", v)
	assert.Equal(t, "232", b)
	v, b = parseVersionHistory([]byte(`{"currentVersion":"1.21.10-97-main@abc (2025-10-01T00:00:00Z)"}`))
	assert.Equal(t, "1.21.10", v)
	assert.Equal(t, "97", b)
	v, _ = parseVersionHistory([]byte(`{}`))
	assert.Empty(t, v)

	s, v := parseLatestLog([]byte("[12:00:00 INFO]: Booting up Velocity 3.4.0-SNAPSHOT (git-abc-b500)...\n"))
	assert.Equal(t, SoftwareVelocity, s)
	assert.Equal(t, "3.4.0-SNAPSHOT", v)
	s, v = parseLatestLog([]byte("Starting minecraft server version 1.21.4\nThis server is running Paper version 1.21.4-232-main@abc (2025-01-01) (Implementing API version 1.21.4-R0.1-SNAPSHOT)\n"))
	assert.Equal(t, SoftwarePaper, s)
	assert.Equal(t, "1.21.4", v)
	s, v = parseLatestLog([]byte("This server is running Purpur version git-Purpur-2400 (MC: 1.21.3)"))
	assert.Equal(t, SoftwarePurpur, s)
	assert.Equal(t, "1.21.3", v)
	s, v = parseLatestLog([]byte("Starting minecraft server version 1.20.1"))
	assert.Empty(t, s)
	assert.Equal(t, "1.20.1", v)
}

func TestJarNameSoftware(t *testing.T) {
	cases := []struct{ name, software, version, build string }{
		{"paper-1.21.4-232.jar", SoftwarePaper, "1.21.4", "232"},
		{"purpur-1.21.3-2400.jar", SoftwarePurpur, "1.21.3", "2400"},
		{"velocity-3.4.0-SNAPSHOT-500.jar", SoftwareVelocity, "3.4.0-SNAPSHOT", "500"},
		{"velocity.jar", SoftwareVelocity, "", ""},
		{"NanoLimbo-1.9.8-all.jar", SoftwareNanoLimbo, "1.9.8", ""},
		{"asp-server.jar", SoftwareASP, "", ""},
		{"aspaper-26.3.jar", SoftwareASP, "26.3", ""},
		{"fabric-server-launch.jar", SoftwareFabric, "", ""},
		{"BungeeCord.jar", SoftwareBungeeCord, "", ""},
		{"forge-1.20.1-47.2.0.jar", SoftwareForge, "1.20.1", ""},
		{"server.jar", "", "", ""},
	}
	for _, c := range cases {
		s, v, b := jarNameSoftware(c.name)
		assert.Equal(t, c.software, s, c.name)
		assert.Equal(t, c.version, v, c.name)
		assert.Equal(t, c.build, b, c.name)
	}
}

func TestParseCommand(t *testing.T) {
	def := &pufferpanel.Server{Variables: map[string]pufferpanel.Variable{"jarfile": {Value: "paper.jar"}, "memory": {Value: 2048}}}
	def.Execution.Command = "java -Xmx${memory}M -jar ${jarfile} nogui"
	info := ParseCommand(def)
	assert.Equal(t, "paper.jar", info.Jar)
	assert.Equal(t, "jarfile", info.JarVariable)

	def.Execution.Command = []any{map[string]any{"command": `java -jar "./server.jar"`}}
	info = ParseCommand(def)
	assert.Equal(t, "server.jar", info.Jar)
	assert.Empty(t, info.JarVariable)

	def.Execution.Command = "java @user_jvm_args.txt @libraries/net/minecraftforge/forge/1.20.1-47.2.0/unix_args.txt nogui"
	info = ParseCommand(def)
	assert.Equal(t, SoftwareForge, info.Software)
	assert.Equal(t, "1.20.1-47.2.0", info.Version)
	assert.Empty(t, info.Jar)

	def.Execution.Command = "java @libraries/net/neoforged/neoforge/21.1.77/unix_args.txt"
	assert.Equal(t, SoftwareNeoForge, ParseCommand(def).Software)
	assert.Empty(t, ParseCommand(nil).Jar)
}

func TestParseProxyConfigs(t *testing.T) {
	velocity := `
bind = "0.0.0.0:25565"
player-info-forwarding-mode = "MODERN"
forwarding-secret-file = "forwarding.secret"

[servers]
lobby = "127.0.0.1:25601"
survival = "10.0.0.2:25602"
"mini.games" = "play.example.org:25565"
try = ["lobby", "survival"]

[forced-hosts]
"survival.example.org" = ["survival"]
"lobby.example.org" = ["lobby", "survival"]
`
	cfg, err := ParseVelocityConfig([]byte(velocity))
	require.NoError(t, err)
	assert.Equal(t, "modern", cfg.ForwardingMode)
	assert.Equal(t, "0.0.0.0:25565", cfg.Bind)
	assert.Equal(t, []string{"lobby", "survival"}, cfg.Try)
	require.Len(t, cfg.Servers, 3)
	assert.Equal(t, "lobby", cfg.Servers[0].Name)
	assert.True(t, cfg.Servers[0].Try)
	assert.Equal(t, 0, cfg.Servers[0].TryIndex)
	assert.Equal(t, []string{"lobby.example.org"}, cfg.Servers[0].ForcedHosts)
	assert.Equal(t, "mini.games", cfg.Servers[1].Name)
	assert.False(t, cfg.Servers[1].Try)
	assert.Equal(t, -1, cfg.Servers[1].TryIndex)
	assert.Equal(t, []string{"lobby.example.org", "survival.example.org"}, cfg.Servers[2].ForcedHosts)

	_, err = ParseVelocityConfig([]byte("[servers\n"))
	assert.Error(t, err)

	bungee := `
ip_forward: true
listeners:
- host: 0.0.0.0:25577
  priorities: [lobby]
  forced_hosts:
    pvp.md-5.net: pvp
servers:
  lobby:
    address: localhost:25565
    restricted: false
  pvp:
    address: 10.0.0.3:25566
`
	cfg, err = ParseBungeeConfig([]byte(bungee))
	require.NoError(t, err)
	assert.Equal(t, "legacy", cfg.ForwardingMode)
	assert.Equal(t, []string{"lobby"}, cfg.Try)
	require.Len(t, cfg.Servers, 2)
	assert.Equal(t, "localhost:25565", cfg.Servers[0].Address)
	assert.Equal(t, []string{"pvp.md-5.net"}, cfg.Servers[1].ForcedHosts)
}

func TestBeaconLabsFiles(t *testing.T) {
	c, err := ParseBeaconLabsConfig([]byte("lobby-server: lobby\nlimbo-server: limbo\npublic-hostname: play.example.org\nredis:\n  host: localhost\n  proxy-id: na\n"))
	require.NoError(t, err)
	assert.Equal(t, &BeaconLabsConfig{LobbyServer: "lobby", LimboServer: "limbo", ProxyID: "na", PublicHostname: "play.example.org"}, c)

	g, err := ParseBeaconLabsGuard([]byte("# guard\ndefault-action: block\nalways-allowed:\n  - lobby\n  - limbo\npermissions:\n  survival: beaconlabs.server.survival\n"))
	require.NoError(t, err)
	assert.Equal(t, "BLOCK", g.DefaultAction)
	assert.Equal(t, "always", g.AccessFor("Lobby"))
	assert.Equal(t, "permission", g.AccessFor("survival"))
	assert.Equal(t, "blocked", g.AccessFor("creative"))
	g.DefaultAction = "ALLOW"
	assert.Equal(t, "open", g.AccessFor("creative"))
	var nilGuard *BeaconLabsGuard
	assert.Empty(t, nilGuard.AccessFor("x"))

	assert.True(t, SupportsRuntimeRegister("1.9.0"))
	assert.True(t, SupportsRuntimeRegister("v1.10.2-SNAPSHOT"))
	assert.False(t, SupportsRuntimeRegister("1.8.9"))
	assert.False(t, SupportsRuntimeRegister("dev"))
}

func TestOpenJarStreamSpoolsBigJars(t *testing.T) {
	prevMem, prevMax := jarMemoryLimit, MaxJarRead
	t.Cleanup(func() { jarMemoryLimit, MaxJarRead = prevMem, prevMax })
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, _ := w.Create("plugin.yml")
	_, _ = f.Write([]byte("name: Big\nversion: 1\n"))
	f, _ = w.CreateHeader(&zip.FileHeader{Name: "pad.bin", Method: zip.Store})
	_, _ = f.Write(bytes.Repeat([]byte{1}, 4096))
	require.NoError(t, w.Close())

	jarMemoryLimit = 1024
	j, err := openJarStream(bytes.NewReader(buf.Bytes()), -1)
	require.NoError(t, err)
	assert.NotNil(t, j.closer, "spooled to a temporary file")
	assert.Equal(t, "big", inspectJar(j.Reader).Plugins[0].ID)
	sum := sha256.Sum256(buf.Bytes())
	want := hex.EncodeToString(sum[:])
	assert.Equal(t, want, j.SHA256, "hashed while spooling")
	j.Close()

	// a size that lies about the content still works
	j, err = openJarStream(bytes.NewReader(buf.Bytes()), 10)
	require.NoError(t, err)
	assert.Equal(t, want, j.SHA256)
	j.Close()

	// small jars are hashed in memory
	jarMemoryLimit = 1 << 20
	j, err = openJarStream(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	require.NoError(t, err)
	assert.Nil(t, j.closer, "kept in memory")
	assert.Equal(t, want, j.SHA256)
	j.Close()

	MaxJarRead = 1024
	_, err = openJarStream(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	assert.ErrorIs(t, err, ErrJarTooLarge)
	_, err = openJarStream(bytes.NewReader(buf.Bytes()), -1)
	assert.ErrorIs(t, err, ErrJarTooLarge)
}
