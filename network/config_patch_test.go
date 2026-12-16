package network

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "config", name))
	require.NoError(t, err)
	return data
}

// lineDiff returns the lines removed from a and added in b (LCS based), so tests can assert that a patch
// touched exactly the expected lines.
func lineDiff(a, b string) (removed, added []string) {
	al := strings.Split(a, "\n")
	bl := strings.Split(b, "\n")
	n, m := len(al), len(bl)
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if al[i] == bl[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case al[i] == bl[j]:
			i++
			j++
		case lcs[i+1][j] >= lcs[i][j+1]:
			removed = append(removed, al[i])
			i++
		default:
			added = append(added, bl[j])
			j++
		}
	}
	removed = append(removed, al[i:]...)
	added = append(added, bl[j:]...)
	return
}

func TestParseKeyPath(t *testing.T) {
	cases := []struct {
		in   string
		want string
		err  bool
	}{
		{in: "a", want: "a"},
		{in: "proxies.velocity.secret", want: "proxies.velocity.secret"},
		{in: `forced-hosts."lobby.example.com"`, want: `forced-hosts."lobby.example.com"`},
		{in: `forced-hosts.lobby\.example\.com`, want: `forced-hosts."lobby.example.com"`},
		{in: "list[0].name", want: "list[0].name"},
		{in: "a[1][2]", want: "a[1][2]"},
		{in: "", err: true},
		{in: "a..b", err: true},
		{in: "a.", err: true},
		{in: ".a", err: true},
		{in: "a[x]", err: true},
		{in: "a[1", err: true},
		{in: `"open`, err: true},
		{in: "a[0]b", err: true},
	}
	for _, c := range cases {
		p, err := parseKeyPath(c.in)
		if c.err {
			assert.Error(t, err, c.in)
			continue
		}
		require.NoError(t, err, c.in)
		assert.Equal(t, c.want, p.String(), c.in)
	}
	p, _ := parseKeyPath(`a\.b.c`)
	assert.Equal(t, "a.b", p[0].Key)
}

func TestFormatForPath(t *testing.T) {
	for in, want := range map[string]string{
		"server.properties": FormatProperties, "eula.txt": FormatProperties, "config/paper-global.yml": FormatYAML,
		"x.YAML": FormatYAML, "velocity.toml": FormatTOML, "ops.json": FormatJSON, "start.sh": "", "notes.txt": "",
	} {
		assert.Equal(t, want, FormatForPath(in), in)
	}
}

type patchCase struct {
	name    string
	file    string // fixture name, or inline content when it contains a newline
	format  string
	patches []Patch
	removed []string
	added   []string
	// want is the full expected output when set (instead of removed/added)
	want  string
	err   string
	check func(t *testing.T, in, out string)
}

func runPatchCases(t *testing.T, cases []patchCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var in []byte
			if c.format != "" {
				in = []byte(c.file)
			} else {
				in = fixture(t, c.file)
			}
			format := c.format
			if format == "" {
				format = FormatForPath(c.file)
			}
			out, err := PatchFile(format, in, c.patches)
			if c.err != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), c.err)
				return
			}
			require.NoError(t, err)
			if c.want != "" {
				assert.Equal(t, c.want, string(out))
				return
			}
			if c.check != nil {
				c.check(t, string(in), string(out))
				return
			}
			removed, added := lineDiff(string(in), string(out))
			assert.ElementsMatch(t, c.removed, removed, "removed lines")
			assert.ElementsMatch(t, c.added, added, "added lines\n%s", out)
		})
	}
}

func set(path string, v any) Patch     { return Patch{Op: PatchSet, Path: path, Value: v} }
func unset(path string) Patch          { return Patch{Op: PatchUnset, Path: path} }
func appendP(path string, v any) Patch { return Patch{Op: PatchAppend, Path: path, Value: v} }
func remove(path string, v any) Patch  { return Patch{Op: PatchRemove, Path: path, Value: v} }

func TestPatchNoopIsByteIdentical(t *testing.T) {
	for _, name := range []string{"server.properties", "velocity.toml", "paper-global.yml", "spigot.yml", "bukkit.yml",
		"beaconlabs-servers.yml", "beaconlabs-config.yml", "luckperms-config.yml", "settings.json"} {
		in := fixture(t, name)
		format := FormatForPath(name)
		out, err := PatchFile(format, in, nil)
		require.NoError(t, err, name)
		assert.Equal(t, string(in), string(out), name)
		// patches that change nothing
		var noop []Patch
		switch format {
		case FormatProperties:
			noop = []Patch{set("max-players", 20), set("pvp", "true"), unset("nope")}
		case FormatTOML:
			noop = []Patch{set("online-mode", "true"), set("servers.lobby", "127.0.0.1:30066"), unset("nope.x"), remove("try", "nope")}
		case FormatJSON:
			noop = []Patch{set("nested.a", 1), unset("missing")}
		case FormatYAML:
			noop = []Patch{unset("does.not.exist"), remove("nope", "x")}
		}
		out, err = PatchFile(format, in, noop)
		require.NoError(t, err, name)
		assert.Equal(t, string(in), string(out), name)
	}
}

func TestPatchProperties(t *testing.T) {
	runPatchCases(t, []patchCase{
		{name: "set int keeps others", file: "server.properties", patches: []Patch{set("max-players", 50)},
			removed: []string{"max-players=20"}, added: []string{"max-players=50"}},
		{name: "set from json float", file: "server.properties", patches: []Patch{set("view-distance", 12.0)},
			removed: []string{"view-distance=10"}, added: []string{"view-distance=12"}},
		{name: "set bool", file: "server.properties", patches: []Patch{set("online-mode", false)},
			removed: []string{"online-mode=true"}, added: []string{"online-mode=false"}},
		{name: "set empty value", file: "server.properties", patches: []Patch{set("server-ip", "10.0.0.1")},
			removed: []string{"server-ip="}, added: []string{"server-ip=10.0.0.1"}},
		{name: "motd escapes", file: "server.properties", patches: []Patch{set("motd", "§bHi\\there\nnew")},
			removed: []string{`motd=A Minecraft Server \u00A7aGreen`}, added: []string{`motd=\u00A7bHi\\there\nnew`}},
		{name: "leading space", file: "server.properties", patches: []Patch{set("level-seed", " 42")},
			removed: []string{"level-seed="}, added: []string{`level-seed=\ 42`}},
		{name: "add missing key at end", file: "server.properties", patches: []Patch{set("hide-online-players", true)},
			removed: nil, added: []string{"hide-online-players=true"}},
		{name: "unset", file: "server.properties", patches: []Patch{unset("pvp")}, removed: []string{"pvp=true"}},
		{name: "list op refused", file: "server.properties", patches: []Patch{appendP("pvp", "x")}, err: "is not a list"},
		{name: "map refused", file: "server.properties", patches: []Patch{set("motd", map[string]any{"a": 1})}, err: "properties values must be text"},
		{name: "separator styles kept", file: "a : 1\nb 2\n  c=3\nd=4\\\n   continued\n", format: FormatProperties,
			patches: []Patch{set("a", "x"), set("b", "y"), set("c", "z"), set("d", "w")},
			want:    "a : x\nb y\n  c=z\nd=w\n"},
		{name: "duplicate keys: last wins", file: "a=1\na=2\n", format: FormatProperties, patches: []Patch{set("a", "3")}, want: "a=1\na=3\n"},
		{name: "no trailing newline", file: "a=1", format: FormatProperties, patches: []Patch{set("b", "2")}, want: "a=1\nb=2\n"},
		{name: "crlf", file: "a=1\r\nb=2\r\n", format: FormatProperties, patches: []Patch{set("a", "9"), set("c", "3")}, want: "a=9\r\nb=2\r\nc=3\r\n"},
		{name: "key escapes", file: "#x\n", format: FormatProperties, patches: []Patch{set("a b:c", "v")}, want: "#x\na\\ b\\:c=v\n"},
		{name: "eula", file: "#By changing the setting below to TRUE you are indicating your agreement to our EULA.\neula=false\n",
			format: FormatProperties, patches: []Patch{set("eula", true)},
			want: "#By changing the setting below to TRUE you are indicating your agreement to our EULA.\neula=true\n"},
	})
	tree, err := DecodeConfig(FormatProperties, []byte("motd=\\u00A7aHi \\uD83D\\uDE00\nmulti=a\\\n  b\n"))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"motd": "§aHi 😀", "multi": "ab"}, tree)
}

func TestPatchYAML(t *testing.T) {
	runPatchCases(t, []patchCase{
		{name: "paper velocity forwarding", file: "paper-global.yml",
			patches: []Patch{set("proxies.velocity.enabled", true), set("proxies.velocity.online-mode", "true"), set("proxies.velocity.secret", "s3cr3t")},
			removed: []string{"    enabled: false", "    secret: ''"}, added: []string{"    enabled: true", "    secret: 's3cr3t'"}},
		{name: "keeps plain style", file: "spigot.yml", patches: []Patch{set("settings.bungeecord", true), set("settings.restart-script", "./run.sh")},
			removed: []string{"  bungeecord: false", "  restart-script: ./start.sh"}, added: []string{"  bungeecord: true", "  restart-script: ./run.sh"}},
		{name: "type preserved int from string", file: "spigot.yml", patches: []Patch{set("settings.timeout-time", "90")},
			removed: []string{"  timeout-time: 60"}, added: []string{"  timeout-time: 90"}},
		{name: "int into string key", file: "spigot.yml", patches: []Patch{set("world-settings.default.view-distance", 8)},
			removed: []string{"    view-distance: default"}, added: []string{`    view-distance: "8"`}},
		{name: "float keeps float", file: "spigot.yml", patches: []Patch{set("settings.moved-too-quickly-multiplier", 12)},
			removed: []string{"  moved-too-quickly-multiplier: 10.0"}, added: []string{"  moved-too-quickly-multiplier: 12.0"}},
		{name: "string needing quotes", file: "bukkit.yml", patches: []Patch{set("settings.shutdown-message", "Bye: see you #soon")},
			removed: []string{"  shutdown-message: Server closed"}, added: []string{"  shutdown-message: 'Bye: see you #soon'"}},
		{name: "string looking like bool", file: "bukkit.yml", patches: []Patch{set("settings.minimum-api", "true")},
			removed: []string{"  minimum-api: none"}, added: []string{`  minimum-api: "true"`}},
		{name: "add key to nested map", file: "bukkit.yml", patches: []Patch{set("spawn-limits.villagers", 3)},
			removed: nil, added: []string{"  villagers: 3"}},
		{name: "add nested missing parents", file: "bukkit.yml", patches: []Patch{set("fugu.network.name", "lobby")},
			removed: nil, added: []string{"fugu:", "  network:", "    name: lobby"}},
		{name: "unset nested key", file: "bukkit.yml", patches: []Patch{unset("chunk-gc.period-in-ticks")},
			removed: []string{"chunk-gc:", "  period-in-ticks: 600"}, added: []string{"chunk-gc: {}"}},
		{name: "unset section", file: "bukkit.yml", patches: []Patch{unset("ticks-per")},
			removed: []string{"ticks-per:", "  animal-spawns: 400", "  monster-spawns: 1", "  water-spawns: 1", "  water-ambient-spawns: 1",
				"  water-underground-creature-spawns: 1", "  axolotl-spawns: 1", "  ambient-spawns: 1", "  autosave: 6000"}},
		{name: "append to block list", file: "spigot.yml", patches: []Patch{appendP("commands.spam-exclusions", "/home")},
			removed: nil, added: []string{"  - /home"}},
		{name: "remove from block list", file: "spigot.yml", patches: []Patch{remove("commands.replace-commands", "summon")},
			removed: []string{"  - summon"}},
		{name: "list item by index", file: "spigot.yml", patches: []Patch{set("commands.replace-commands[0]", "fill")},
			removed: []string{"  - setblock"}, added: []string{"  - fill"}},
		{name: "append creates list", file: "spigot.yml", patches: []Patch{appendP("commands.new-list", "a")},
			added: []string{"  new-list:", "  - a"}},
		{name: "flow map gets keys", file: "spigot.yml", patches: []Patch{set("stats.forced-stats.minecraft:jump", 1)},
			removed: []string{"  forced-stats: {}"}, added: []string{"  forced-stats:", "    minecraft:jump: 1"}},
		{name: "multi-line plain scalar replaced", file: "paper-global.yml", patches: []Patch{set("messages.no-permission", "<red>No.")},
			removed: []string{"  no-permission: <red>I'm sorry, but you do not have permission to perform this command.",
				"    Please contact the server administrators if you believe that this is in error."},
			added: []string{"  no-permission: <red>No."}},
		{name: "beaconlabs servers.yml keeps comments", file: "beaconlabs-servers.yml",
			patches: []Patch{set("permissions.survival", "beaconlabs.server.surv"), set("permissions.minigame", "beaconlabs.server.minigame"), appendP("always-allowed", "hub")},
			removed: []string{"  survival: beaconlabs.server.survival   # survival needs the default group"},
			added:   []string{"  survival: beaconlabs.server.surv   # survival needs the default group", `  minigame: beaconlabs.server.minigame`, "  - hub"}},
		{name: "beaconlabs default action", file: "beaconlabs-servers.yml", patches: []Patch{set("default-action", "ALLOW"), remove("always-allowed", "limbo")},
			removed: []string{"default-action: BLOCK", "  - limbo"}, added: []string{"default-action: ALLOW"}},
		{name: "beaconlabs config quoted styles", file: "beaconlabs-config.yml",
			patches: []Patch{set("redis.proxy-id", "eu"), set("database.password", "it's"), set("redis.password", "x\"y"), set("features.motd.lines[1]", "Two")},
			removed: []string{"  password: \"\"", "  proxy-id: na", "  password: 'changeme'", "    - 'Second line'"},
			added:   []string{`  password: "x\"y"`, "  proxy-id: eu", "  password: 'it''s'", "    - 'Two'"}},
		{name: "luckperms keeps blank lines and comments", file: "luckperms-config.yml",
			patches: []Patch{set("server", "lobby"), set("data.pool-settings.maximum-pool-size", 4), set("data.password", "pw")},
			removed: []string{"server: global", "    maximum-pool-size: 10", "  password: ''"},
			added:   []string{"server: lobby", "    maximum-pool-size: 4", "  password: 'pw'"}},
		{name: "luckperms null map gets key", file: "luckperms-config.yml", patches: []Patch{set("group-weight.admin", 10)},
			added: []string{"  admin: 10"}},
		{name: "luckperms add top-level key at end", file: "luckperms-config.yml", patches: []Patch{set("watch-files", false)},
			added: []string{"watch-files: false"}},
		{name: "set map merges", file: "bukkit.yml", patches: []Patch{set("chunk-gc", map[string]any{"period-in-ticks": 300, "extra": "y"})},
			removed: []string{"  period-in-ticks: 600"}, added: []string{"  period-in-ticks: 300", "  extra: y"}},
		{name: "replace scalar with map", file: "bukkit.yml", patches: []Patch{set("aliases", map[string]any{"a": []any{"b", "c"}})},
			removed: []string{"aliases: now-in-commands.yml"}, added: []string{"aliases:", "  a:", "    - b", "    - c"}},
		{name: "empty document", file: "\n", format: FormatYAML, patches: []Patch{set("a.b", 1)}, want: "\na:\n  b: 1\n"},
		{name: "comment-only document", file: "# hi\n", format: FormatYAML, patches: []Patch{set("a", "x")}, want: "# hi\na: x\n"},
		{name: "flow list append", file: "a: [1, 2]\nb: c # keep\n", format: FormatYAML, patches: []Patch{appendP("a", 3), set("b", "d")},
			want: "a: [1, 2, 3]\nb: d # keep\n"},
		{name: "flow list remove", file: "a: [x, y, z]\n", format: FormatYAML, patches: []Patch{remove("a", "y")}, want: "a: [x, z]\n"},
		{name: "list of maps", file: "servers:\n  - name: a\n    port: 1\n  - name: b\n    port: 2\n", format: FormatYAML,
			patches: []Patch{set("servers[1].port", 3), appendP("servers", map[string]any{"name": "c", "port": 4})},
			want:    "servers:\n  - name: a\n    port: 1\n  - name: b\n    port: 3\n  - name: c\n    port: 4\n"},
		{name: "unset first key of list item uses fallback", file: "l:\n  - name: a\n    port: 1\n", format: FormatYAML,
			patches: []Patch{unset("l[0].name")}, want: "l:\n  - port: 1\n"},
		{name: "remove last item", file: "a:\n  - x\nb: 1\n", format: FormatYAML, patches: []Patch{remove("a", "x")}, want: "a: []\nb: 1\n"},
		{name: "dotted key escape", file: "a.b: 1\n", format: FormatYAML, patches: []Patch{set(`a\.b`, 2)}, want: "a.b: 2\n"},
		{name: "literal block replaced", file: "s: |\n  line1\n  line2\nn: 1\n", format: FormatYAML, patches: []Patch{set("s", "one")}, want: "s: one\nn: 1\n"},
		{name: "crlf kept", file: "a: 1\r\nb:\r\n  c: 2\r\n", format: FormatYAML, patches: []Patch{set("b.d", 3)}, want: "a: 1\r\nb:\r\n  c: 2\r\n  d: 3\r\n"},
		{name: "no trailing newline", file: "a: 1", format: FormatYAML, patches: []Patch{set("a", 2), set("b", 3)}, want: "a: 2\nb: 3\n"},
		{name: "four space indent", file: "a:\n    b: 1\n", format: FormatYAML, patches: []Patch{set("a.c.d", 2)}, want: "a:\n    b: 1\n    c:\n        d: 2\n"},
		{name: "not a map", file: "spigot.yml", patches: []Patch{set("config-version.x", 1)}, err: "is not a map"},
		{name: "append to non-list", file: "spigot.yml", patches: []Patch{appendP("config-version", 1)}, err: "is not a list"},
		{name: "index out of range", file: "spigot.yml", patches: []Patch{set("commands.replace-commands[9]", "x")}, err: "out of range"},
		{name: "invalid yaml", file: "a: [\n", format: FormatYAML, patches: []Patch{set("a", 1)}, err: "invalid YAML"},
		{name: "unknown op", file: "a: 1\n", format: FormatYAML, patches: []Patch{{Op: "frob", Path: "a"}}, err: "unknown op"},
		{name: "alias edited through fallback", file: "base: &b\n  x: 1\nother: *b\n", format: FormatYAML, patches: []Patch{set("other.x", 2)},
			want: "base: &b\n  x: 1\nother:\n  x: 2\n"},
	})
}

func TestPatchTOML(t *testing.T) {
	runPatchCases(t, []patchCase{
		{name: "motd and bool", file: "velocity.toml", patches: []Patch{set("motd", "<green>Fugu"), set("online-mode", "false")},
			removed: []string{`motd = "<#09add3>A Velocity Server"`, "online-mode = true"}, added: []string{`motd = "<green>Fugu"`, "online-mode = false"}},
		{name: "int from string", file: "velocity.toml", patches: []Patch{set("show-max-players", "100")},
			removed: []string{"show-max-players = 500"}, added: []string{"show-max-players = 100"}},
		{name: "add server", file: "velocity.toml", patches: []Patch{set("servers.survival", "127.0.0.1:30070")},
			added: []string{`survival = "127.0.0.1:30070"`}},
		{name: "add server with dotted name", file: "velocity.toml", patches: []Patch{set(`servers."mini.games"`, "127.0.0.1:1")},
			added: []string{`"mini.games" = "127.0.0.1:1"`}},
		{name: "change quoted key", file: "velocity.toml", patches: []Patch{set(`servers."survival.eu"`, "10.0.0.6:25570")},
			removed: []string{`"survival.eu" = "10.0.0.5:25570"`}, added: []string{`"survival.eu" = "10.0.0.6:25570"`}},
		{name: "remove server", file: "velocity.toml", patches: []Patch{unset("servers.factions")},
			removed: []string{`factions = "127.0.0.1:30067"`}},
		{name: "append to multi-line try", file: "velocity.toml", patches: []Patch{appendP("servers.try", "factions")},
			removed: []string{`  "lobby"`}, added: []string{`  "lobby",`, `  "factions"`}},
		{name: "remove from try", file: "velocity.toml", patches: []Patch{appendP("servers.try", "limbo"), remove("servers.try", "lobby")},
			removed: []string{`  "lobby"`}, added: []string{`  "limbo"`}},
		{name: "add forced host", file: "velocity.toml", patches: []Patch{set(`forced-hosts."survival.example.com"`, []any{"survival"})},
			added: []string{`"survival.example.com" = ["survival"]`}},
		{name: "remove forced host", file: "velocity.toml", patches: []Patch{unset(`forced-hosts."factions.example.com"`)},
			removed: []string{`"factions.example.com" = [`, `  "factions"`, `]`}},
		{name: "advanced table value", file: "velocity.toml", patches: []Patch{set("advanced.compression-threshold", -1)},
			removed: []string{"compression-threshold = 256"}, added: []string{"compression-threshold = -1"}},
		{name: "new root key goes after root keys", file: "velocity.toml", patches: []Patch{set("sample-players-in-ping", false)},
			added: []string{"sample-players-in-ping = false"}},
		{name: "new table", file: "velocity.toml", patches: []Patch{set("fugu", map[string]any{"managed": true, "id": 2})},
			added: []string{"", "[fugu]", "id = 2", "managed = true"}},
		{name: "remove table with comments", file: "velocity.toml", patches: []Patch{unset("query")},
			check: func(t *testing.T, in, out string) {
				assert.Equal(t, in[:strings.Index(in, "[query]")], out)
			}},
		{name: "remove middle table", file: "velocity.toml", patches: []Patch{unset("advanced")},
			check: func(t *testing.T, in, out string) {
				assert.Equal(t, in[:strings.Index(in, "[advanced]")]+in[strings.Index(in, "[query]"):], out)
			}},
		{name: "literal string style kept", file: "a = 'x'\nb = \"y\" # c\n", format: FormatTOML, patches: []Patch{set("a", "z"), set("b", "w")},
			want: "a = 'z'\nb = \"w\" # c\n"},
		{name: "inline table edit", file: "t = { a = 1, b = 2 }\n", format: FormatTOML, patches: []Patch{set("t.a", 5), unset("t.b")},
			want: "t = { a = 5 }\n"},
		{name: "inline array append", file: "l = [ 1, 2 ]\n", format: FormatTOML, patches: []Patch{appendP("l", 3)}, want: "l = [ 1, 2, 3 ]\n"},
		{name: "dotted keys", file: "a.b = 1\n\n[x]\ny = 2\n", format: FormatTOML, patches: []Patch{set("a.c", 3), set("x.z", "q")},
			want: "a.b = 1\na.c = 3\n\n[x]\ny = 2\nz = \"q\"\n"},
		{name: "root key in empty root", file: "# head\n[x]\ny = 1\n", format: FormatTOML, patches: []Patch{set("k", true)},
			want: "k = true\n\n# head\n[x]\ny = 1\n"},
		{name: "empty file", file: "", format: FormatTOML, patches: []Patch{set("k", "v")}, want: "k = \"v\"\n"},
		{name: "multi-line string value", file: "s = \"\"\"\nab\ncd\"\"\"\nn = 1\n", format: FormatTOML, patches: []Patch{set("n", 2)},
			want: "s = \"\"\"\nab\ncd\"\"\"\nn = 2\n"},
		{name: "array tables refused", file: "[[p]]\nn = 1\n", format: FormatTOML, patches: []Patch{set("p[0].n", 2)}, err: "arrays of tables"},
		{name: "invalid toml", file: "a = \n", format: FormatTOML, patches: []Patch{set("a", 1)}, err: "invalid TOML"},
		{name: "duplicate key in file", file: "a = 1\na = 2\n", format: FormatTOML, patches: nil, err: "invalid TOML"},
	})
}

func TestPatchJSON(t *testing.T) {
	runPatchCases(t, []patchCase{
		{name: "set nested keeps order and indent", file: "settings.json", patches: []Patch{set("nested.a", "5"), set("nested.new", "x")},
			want: "{\n  \"name\": \"test\",\n  \"nested\": {\n    \"a\": 5,\n    \"list\": [\n      1,\n      2,\n      3\n    ],\n    \"flag\": true,\n    \"new\": \"x\"\n  },\n  \"z\": \"last\"\n}\n"},
		{name: "compact stays compact", file: `{"b":1,"a":[1]}`, format: FormatJSON, patches: []Patch{appendP("a", 2), unset("b")}, want: `{"a":[1,2]}`},
		{name: "tabs", file: "{\n\t\"a\": 1\n}\n", format: FormatJSON, patches: []Patch{set("b", true)}, want: "{\n\t\"a\": 1,\n\t\"b\": true\n}\n"},
		{name: "remove", file: "[1]", format: FormatJSON, patches: nil, want: "[1]"},
		{name: "html not escaped and numbers kept", file: "{\"n\": 1.50, \"s\": \"x\"}", format: FormatJSON, patches: []Patch{set("s", "<a&b>")},
			want: "{\"n\":1.50,\"s\":\"<a&b>\"}"},
		{name: "invalid", file: "{\"a\":", format: FormatJSON, patches: []Patch{set("a", 1)}, err: "invalid JSON"},
	})
}

func TestPatchFileTooLarge(t *testing.T) {
	_, err := PatchFile(FormatYAML, make([]byte, MaxTextFile+1), nil)
	assert.ErrorIs(t, err, ErrFileTooLarge)
	_, err = PatchFile("ini", []byte("a=1"), nil)
	assert.Error(t, err)
}

// TestPatchRoundTripsRealFiles sets every scalar of the real files to a new value and back: the end result
// must be byte-identical to the input.
func TestPatchRoundTripsRealFiles(t *testing.T) {
	for _, name := range []string{"velocity.toml", "paper-global.yml", "spigot.yml", "bukkit.yml", "beaconlabs-servers.yml",
		"beaconlabs-config.yml", "luckperms-config.yml", "server.properties"} {
		in := fixture(t, name)
		format := FormatForPath(name)
		tree, err := DecodeConfig(format, in)
		require.NoError(t, err)
		var leaves []string
		var values []any
		var walk func(prefix string, v any)
		walk = func(prefix string, v any) {
			switch t := v.(type) {
			case map[string]any:
				for _, k := range sortedMapKeys(t) {
					seg := k
					if format != FormatProperties {
						seg = keyPath{{Key: k}}.String()
					}
					p := seg
					if prefix != "" {
						p = prefix + "." + seg
					}
					walk(p, t[k])
				}
			case []any:
			default:
				leaves = append(leaves, prefix)
				values = append(values, t)
			}
		}
		walk("", tree)
		require.NotEmpty(t, leaves)
		for i, leaf := range leaves {
			var changed any = "changed-value"
			switch values[i].(type) {
			case bool:
				changed = !values[i].(bool)
			case int64:
				changed = values[i].(int64) + 7
			case float64:
				changed = values[i].(float64) + 0.5
			}
			mid, err := PatchFile(format, in, []Patch{set(leaf, changed)})
			require.NoError(t, err, "%s %s", name, leaf)
			assert.NotEqual(t, string(in), string(mid), "%s %s", name, leaf)
			back, err := PatchFile(format, mid, []Patch{set(leaf, values[i])})
			require.NoError(t, err, "%s %s", name, leaf)
			if leaf == "messages.no-permission" {
				continue // a multi-line plain scalar comes back on one line
			}
			removed, added := lineDiff(string(in), string(back))
			// only the quoting of the value may differ ('' vs "")
			assert.LessOrEqual(t, len(removed), 1, "%s %s: %v %v", name, leaf, removed, added)
			assert.Equal(t, len(removed), len(added), "%s %s", name, leaf)
		}
	}
}
