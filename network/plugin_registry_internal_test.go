package network

import (
	"regexp"
	"strings"
	"testing"
)

// findKnownPluginScan is FindKnownPlugin as a scan of the registry (the indexed lookup must agree with it).
var reScanNonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

func findKnownPluginScan(ref string) *LogicalPlugin {
	all := KnownPlugins()
	norm := func(s string) string { return reScanNonAlnum.ReplaceAllString(strings.ToLower(s), "") }
	l, n := strings.ToLower(strings.TrimSpace(ref)), norm(ref)
	for i := range all {
		if all[i].Key == l || containsString(all[i].IDs, l) {
			return &all[i]
		}
	}
	for i := range all {
		if n != "" && (norm(all[i].Name) == n || norm(all[i].Key) == n) {
			return &all[i]
		}
	}
	return nil
}

func TestFindKnownPluginMatchesScan(t *testing.T) {
	refs := []string{"", " ", "unknown-plugin", "Plugin042", "  LuckPerms ", "LUCKPERMS", "luck-perms", "Fancy Holograms", "é", "ViaVersion!"}
	for _, l := range KnownPlugins() {
		refs = append(refs, l.Key, strings.ToUpper(l.Key), l.Name, " "+l.Name+" ", strings.ToUpper(l.Name), strings.ReplaceAll(l.Name, "", "-"))
		refs = append(refs, l.IDs...)
	}
	for _, ref := range refs {
		if got, want := FindKnownPlugin(ref), findKnownPluginScan(ref); got != want {
			t.Errorf("FindKnownPlugin(%q) = %v, the scan finds %v", ref, got, want)
		}
	}
}

func TestNormName(t *testing.T) {
	re := regexp.MustCompile(`[^a-z0-9]+`)
	for _, s := range []string{"", "LuckPerms", "Fancy Holograms", "a-b_c.d", "ÄÖÜ plugin 2", "İstanbul", "ǅ", "x y", "Ⅻ12"} {
		if got, want := normName(s), re.ReplaceAllString(strings.ToLower(s), ""); got != want {
			t.Errorf("normName(%q) = %q, want %q", s, got, want)
		}
	}
}

func BenchmarkFindKnownPlugin(b *testing.B) {
	for i := 0; i < b.N; i++ {
		FindKnownPlugin("someunknownplugin")
		FindKnownPlugin("LuckPerms")
	}
}

// BenchmarkFindKnownPluginScan is the scan FindKnownPlugin replaced, for comparison.
func BenchmarkFindKnownPluginScan(b *testing.B) {
	for i := 0; i < b.N; i++ {
		findKnownPluginScan("someunknownplugin")
		findKnownPluginScan("LuckPerms")
	}
}
