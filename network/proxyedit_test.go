package network_test

import (
	"os"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// velView is the inventory's velocity.toml reader with a lookup by name.
type velView struct{ *network.ProxyConfig }

func (v velView) Server(name string) (string, bool) {
	for _, s := range v.Servers {
		if s.Name == name {
			return s.Address, true
		}
	}
	return "", false
}

// addrs maps server names to addresses.
func (v velView) addrs() map[string]string {
	out := map[string]string{}
	for _, s := range v.Servers {
		out[s.Name] = s.Address
	}
	return out
}

func parseVel(t *testing.T, data []byte) velView {
	t.Helper()
	cfg, err := network.ParseVelocityConfig(data)
	require.NoError(t, err, string(data))
	return velView{cfg}
}

func velocityFixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/velocity.toml")
	require.NoError(t, err)
	return data
}

// lineDiff returns the lines removed and added between a and b, after cutting the common prefix and suffix.
func lineDiff(a, b []byte) (removed, added []string) {
	al := strings.SplitAfter(string(a), "\n")
	bl := strings.SplitAfter(string(b), "\n")
	p := 0
	for p < len(al) && p < len(bl) && al[p] == bl[p] {
		p++
	}
	s := 0
	for s < len(al)-p && s < len(bl)-p && al[len(al)-1-s] == bl[len(bl)-1-s] {
		s++
	}
	return al[p : len(al)-s], bl[p : len(bl)-s]
}

func TestParseVelocityConfigFixture(t *testing.T) {
	cfg := parseVel(t, velocityFixture(t))
	assert.Equal(t, "modern", cfg.ForwardingMode)
	assert.Equal(t, "forwarding.secret", cfg.ForwardingSecretFile)
	assert.Equal(t, "0.0.0.0:25565", cfg.Bind)
	assert.Equal(t, map[string]string{"lobby": "127.0.0.1:25566", "survival": "127.0.0.1:25567", "minigames": "10.0.0.3:25568"}, cfg.addrs())
	assert.Equal(t, []string{"lobby"}, cfg.Try)
	assert.Equal(t, map[string][]string{
		"lobby.example.com":    {"lobby"},
		"survival.example.com": {"survival", "lobby"},
	}, cfg.ForcedHosts)
	addr, ok := cfg.Server("survival")
	assert.True(t, ok)
	assert.Equal(t, "127.0.0.1:25567", addr)
}

func TestVelocitySetServer(t *testing.T) {
	orig := velocityFixture(t)

	out, changed := network.VelocitySetServer(orig, "minigame-1", "127.0.0.1:25600")
	require.True(t, changed)
	removed, added := lineDiff(orig, out)
	assert.Empty(t, removed)
	assert.Equal(t, []string{"minigame-1 = \"127.0.0.1:25600\"\n"}, added)
	assert.Contains(t, string(out), "minigames = \"10.0.0.3:25568\" # on node 3\nminigame-1 = \"127.0.0.1:25600\"\n")

	// same value: unchanged
	again, changed := network.VelocitySetServer(out, "minigame-1", "127.0.0.1:25600")
	assert.False(t, changed)
	assert.Equal(t, out, again)

	// update in place keeps the comment
	upd, changed := network.VelocitySetServer(orig, "minigames", "10.0.0.3:25601")
	require.True(t, changed)
	removed, added = lineDiff(orig, upd)
	assert.Equal(t, []string{"minigames = \"10.0.0.3:25568\" # on node 3\n"}, removed)
	assert.Equal(t, []string{"minigames = \"10.0.0.3:25601\" # on node 3\n"}, added)

	// quoted keys are matched unquoted and updated in place
	upd, changed = network.VelocitySetServer(orig, "survival", "127.0.0.1:1")
	require.True(t, changed)
	_, added = lineDiff(orig, upd)
	assert.Equal(t, []string{"\"survival\" = \"127.0.0.1:1\"\n"}, added)

	// remove restores the original byte for byte
	back, changed := network.VelocityRemoveServer(out, "minigame-1")
	require.True(t, changed)
	assert.Equal(t, string(orig), string(back))

	_, changed = network.VelocityRemoveServer(orig, "nope")
	assert.False(t, changed)
	// "try" is not a server
	_, changed = network.VelocityRemoveServer(orig, "try")
	assert.False(t, changed)
}

func TestVelocitySetServerQuotedStyleAndEmptySection(t *testing.T) {
	in := []byte("[servers]\n\"lobby\" = \"127.0.0.1:1\"\ntry = [\"lobby\"]\n")
	out, changed := network.VelocitySetServer(in, "hub", "127.0.0.1:2")
	require.True(t, changed)
	assert.Equal(t, "[servers]\n\"lobby\" = \"127.0.0.1:1\"\n\"hub\" = \"127.0.0.1:2\"\ntry = [\"lobby\"]\n", string(out))

	in = []byte("bind = \"0.0.0.0:25565\"\n\n[servers]\n# comment about servers\n\n[advanced]\nx = 1\n")
	out, changed = network.VelocitySetServer(in, "lobby", "127.0.0.1:1")
	require.True(t, changed)
	assert.Equal(t, "bind = \"0.0.0.0:25565\"\n\n[servers]\n# comment about servers\nlobby = \"127.0.0.1:1\"\n\n[advanced]\nx = 1\n", string(out))

	// no [servers] at all, no final newline
	in = []byte("bind = \"0.0.0.0:25565\"")
	out, changed = network.VelocitySetServer(in, "lobby", "127.0.0.1:1")
	require.True(t, changed)
	assert.Equal(t, "bind = \"0.0.0.0:25565\"\n\n[servers]\nlobby = \"127.0.0.1:1\"\n", string(out))
	assert.Equal(t, "127.0.0.1:1", parseVel(t, out).Servers[0].Address)
}

func TestVelocityCRLF(t *testing.T) {
	orig := []byte(strings.ReplaceAll(string(velocityFixture(t)), "\n", "\r\n"))
	out, notes := network.VelocityRegister(orig, "mg", "127.0.0.1:25600", true, []string{"mg.example.com", "lobby.example.com"})
	assert.Len(t, notes, 4)
	assert.NotContains(t, strings.ReplaceAll(string(out), "\r\n", ""), "\n", "every line keeps CRLF")
	back, notes := network.VelocityUnregister(out, "mg")
	assert.Len(t, notes, 4)
	assert.Equal(t, string(orig), string(back))
}

func TestVelocityTry(t *testing.T) {
	orig := velocityFixture(t)
	out, changed := network.VelocityAddTry(orig, "limbo")
	require.True(t, changed)
	removed, added := lineDiff(orig, out)
	assert.Equal(t, []string{"  \"lobby\"\n"}, removed)
	assert.Equal(t, []string{"  \"lobby\",\n", "  \"limbo\"\n"}, added)
	assert.Equal(t, []string{"lobby", "limbo"}, parseVel(t, out).Try)

	_, changed = network.VelocityAddTry(out, "limbo")
	assert.False(t, changed)

	back, changed := network.VelocityRemoveTry(out, "limbo")
	require.True(t, changed)
	assert.Equal(t, string(orig), string(back))

	// removing the first of two keeps the second without a comma
	first, changed := network.VelocityRemoveTry(out, "lobby")
	require.True(t, changed)
	assert.Contains(t, string(first), "try = [\n  \"limbo\"\n]\n")

	// remove everything leaves an empty array
	empty, changed := network.VelocityRemoveTry(orig, "lobby")
	require.True(t, changed)
	assert.Contains(t, string(empty), "try = [\n]\n")
	assert.Empty(t, parseVel(t, empty).Try)
	re, changed := network.VelocityAddTry(empty, "lobby")
	require.True(t, changed)
	assert.Equal(t, string(orig), string(re))

	_, changed = network.VelocityRemoveTry(orig, "nope")
	assert.False(t, changed)
}

func TestVelocityTryLayouts(t *testing.T) {
	// single line keeps its separator style
	in := []byte("[servers]\na = \"x\"\ntry = [\"a\",\"b\"] # order\n")
	out, changed := network.VelocityAddTry(in, "c")
	require.True(t, changed)
	assert.Equal(t, "[servers]\na = \"x\"\ntry = [\"a\",\"b\",\"c\"] # order\n", string(out))
	out, _ = network.VelocityRemoveTry(out, "b")
	assert.Equal(t, "[servers]\na = \"x\"\ntry = [\"a\",\"c\"] # order\n", string(out))

	in = []byte("[servers]\ntry = [\"a\", \"b\"]\n")
	out, _ = network.VelocityAddTry(in, "c")
	assert.Equal(t, "[servers]\ntry = [\"a\", \"b\", \"c\"]\n", string(out))

	// trailing comma style is kept
	in = []byte("[servers]\ntry = [\n    \"a\",\n    # fallback\n    \"b\",\n]\n")
	out, _ = network.VelocityAddTry(in, "c")
	assert.Equal(t, "[servers]\ntry = [\n    \"a\",\n    # fallback\n    \"b\",\n    \"c\",\n]\n", string(out))
	back, _ := network.VelocityRemoveTry(out, "c")
	assert.Equal(t, string(in), string(back))

	// mixed layout is rewritten in Velocity's layout
	in = []byte("[servers]\ntry = [\"a\",\n  \"b\"]\n[advanced]\n")
	out, _ = network.VelocityAddTry(in, "c")
	assert.Equal(t, "[servers]\ntry = [\n  \"a\",\n  \"b\",\n  \"c\"\n]\n[advanced]\n", string(out))

	// no try list yet: created after the last server
	in = []byte("[servers]\na = \"x\"\n\n[forced-hosts]\n")
	out, _ = network.VelocityAddTry(in, "a")
	assert.Equal(t, "[servers]\na = \"x\"\ntry = [\n  \"a\"\n]\n\n[forced-hosts]\n", string(out))
}

func TestVelocityForcedHosts(t *testing.T) {
	orig := velocityFixture(t)
	out, changed := network.VelocityAddForcedHost(orig, "mg.example.com", "mg")
	require.True(t, changed)
	removed, added := lineDiff(orig, out)
	assert.Empty(t, removed)
	assert.Equal(t, []string{"\"mg.example.com\" = [\n", "  \"mg\"\n", "]\n"}, added)
	assert.Equal(t, []string{"mg"}, parseVel(t, out).ForcedHosts["mg.example.com"])

	out2, changed := network.VelocityAddForcedHost(out, "lobby.example.com", "mg")
	require.True(t, changed)
	assert.Equal(t, []string{"lobby", "mg"}, parseVel(t, out2).ForcedHosts["lobby.example.com"])
	_, changed = network.VelocityAddForcedHost(out2, "lobby.example.com", "mg")
	assert.False(t, changed)

	back, hosts := network.VelocityRemoveFromForcedHosts(out2, "mg")
	assert.ElementsMatch(t, []string{"lobby.example.com", "mg.example.com"}, hosts)
	assert.Equal(t, string(orig), string(back))

	// removing lobby drops lobby.example.com and shortens survival.example.com
	nolobby, hosts := network.VelocityRemoveFromForcedHosts(orig, "lobby")
	assert.ElementsMatch(t, []string{"lobby.example.com", "survival.example.com"}, hosts)
	cfg := parseVel(t, nolobby)
	assert.Equal(t, map[string][]string{"survival.example.com": {"survival"}}, cfg.ForcedHosts)
	assert.Contains(t, string(nolobby), "[forced-hosts]\n# Configure your forced hosts here.\n\"survival.example.com\" = [\n  \"survival\"\n]\n\n[advanced]")

	_, hosts = network.VelocityRemoveFromForcedHosts(orig, "nope")
	assert.Empty(t, hosts)

	// no section yet
	in := []byte("[servers]\na = \"x\"\n")
	out, _ = network.VelocityAddForcedHost(in, "a.example.com", "a")
	assert.Equal(t, "[servers]\na = \"x\"\n\n[forced-hosts]\n\"a.example.com\" = [\n  \"a\"\n]\n", string(out))
}

func TestVelocityRegisterRoundTrip(t *testing.T) {
	orig := velocityFixture(t)
	out, notes := network.VelocityRegister(orig, "mg-1", "10.0.0.3:25600", true, []string{"mg.example.com"})
	assert.Equal(t, []string{`[servers] mg-1 = "10.0.0.3:25600"`, `try += "mg-1"`, `[forced-hosts] "mg.example.com" += "mg-1"`}, notes)
	// everything outside [servers] and [forced-hosts] is untouched
	for _, section := range []string{"[advanced]", "[query]"} {
		i := strings.Index(string(orig), section)
		j := strings.Index(string(out), section)
		assert.Equal(t, string(orig)[i:], string(out)[j:])
	}
	assert.Equal(t, string(orig)[:strings.Index(string(orig), "[servers]")], string(out)[:strings.Index(string(out), "[servers]")])

	_, notes = network.VelocityRegister(out, "mg-1", "10.0.0.3:25600", true, []string{"mg.example.com"})
	assert.Empty(t, notes, "idempotent")

	back, notes := network.VelocityUnregister(out, "mg-1")
	assert.Len(t, notes, 3)
	assert.Equal(t, string(orig), string(back))
	_, notes = network.VelocityUnregister(orig, "mg-1")
	assert.Empty(t, notes)
}

func TestVelocityParseEdgeCases(t *testing.T) {
	in := []byte(`motd = """
multi
line [not an array]
"""
[servers]
'lit' = '127.0.0.1:1'
esc = "a\"b"
[forced-hosts]
"h" = [ "a", # comment ]
  "b" ]
`)
	cfg := parseVel(t, in)
	assert.Equal(t, map[string]string{"lit": "127.0.0.1:1", "esc": `a"b`}, cfg.addrs())
	assert.Equal(t, []string{"a", "b"}, cfg.ForcedHosts["h"])
	out, hosts := network.VelocityRemoveFromForcedHosts(in, "a")
	assert.Equal(t, []string{"h"}, hosts)
	assert.Equal(t, []string{"b"}, parseVel(t, out).ForcedHosts["h"])
	assert.True(t, strings.HasPrefix(string(out), "motd = \"\"\"\nmulti\nline [not an array]\n\"\"\"\n[servers]\n"))
}
