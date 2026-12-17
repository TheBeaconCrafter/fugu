package network_test

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "catalog", name))
	require.NoError(t, err)
	return data
}

// catalogFixture serves every provider from recorded answers.
func catalogFixture(t *testing.T) (*network.Catalog, *networktest.CatalogServer) {
	t.Helper()
	cs := networktest.NewCatalogServer(t, map[string][]byte{
		"/v3/projects/paper/versions":               fixture(t, "paper_versions.json"),
		"/v3/projects/paper/versions/1.21.4/builds": fixture(t, "paper_builds.json"),
		"/v2/purpur":                           fixture(t, "purpur_versions.json"),
		"/v2/purpur/1.21.4":                    fixture(t, "purpur_builds.json"),
		"/v2/purpur/1.21.4/2400":               fixture(t, "purpur_build.json"),
		"/v2/versions/game":                    fixture(t, "fabric_game.json"),
		"/v2/versions/loader/1.21.4":           fixture(t, "fabric_loader.json"),
		"/v2/versions/installer":               fixture(t, "fabric_installer.json"),
		"/mojang/manifest.json":                fixture(t, "mojang_manifest.json"),
		"/v1/1.21.4.json":                      fixture(t, "mojang_1.21.4.json"),
		"/repos/Nan1t/NanoLimbo/releases":      fixture(t, "github_nanolimbo.json"),
		"/v2/search":                           fixture(t, "modrinth_search.json"),
		"/v2/project/luckperms/version":        fixture(t, "modrinth_versions.json"),
		"/api/v1/projects":                     fixture(t, "hangar_search.json"),
		"/api/v1/projects/ViaVersion/versions": fixture(t, "hangar_versions.json"),
	})
	u := cs.URL
	return network.NewCatalog(network.CatalogURLs{PaperMC: u, Purpur: u, Fabric: u, Mojang: u + "/mojang/manifest.json", GitHub: u, Modrinth: u, Hangar: u}), cs
}

func TestCatalogSoftware(t *testing.T) {
	c, cs := catalogFixture(t)
	ctx := context.Background()

	versions, err := c.Versions(ctx, "paper")
	require.NoError(t, err)
	require.Len(t, versions, 3)
	assert.Equal(t, network.CatalogVersion{Version: "1.21.5-pre1", Stable: false}, versions[0], "newest first")
	assert.Equal(t, "1.21.4", versions[1].Version)

	builds, err := c.Builds(ctx, "paper", "1.21.4")
	require.NoError(t, err)
	require.Len(t, builds, 2)
	assert.Equal(t, "232", builds[0].Build)
	assert.Equal(t, "SHA_232", builds[0].SHA256)
	assert.Equal(t, cs.URL+"/objects/232/paper-1.21.4-232.jar", builds[0].URL)
	assert.Equal(t, "stable", builds[0].Channel)

	b, err := c.ResolveBuild(ctx, "paper", "latest", "")
	require.NoError(t, err)
	assert.Equal(t, "1.21.4", b.Version, "latest skips pre-releases")
	assert.Equal(t, "232", b.Build)
	b, err = c.ResolveBuild(ctx, "paper", "1.21.4", "231")
	require.NoError(t, err)
	assert.Equal(t, "SHA_231", b.SHA256)
	_, err = c.ResolveBuild(ctx, "paper", "1.21.4", "999")
	assert.ErrorIs(t, err, network.ErrCatalogNotFound)
	_, err = c.Builds(ctx, "paper", "9.9")
	assert.ErrorIs(t, err, network.ErrCatalogNotFound)

	purpur, err := c.Builds(ctx, "purpur", "1.21.4")
	require.NoError(t, err)
	require.Len(t, purpur, 3)
	assert.Equal(t, "2400", purpur[0].Build)
	assert.Equal(t, "MD5_2400", purpur[0].MD5)
	assert.Equal(t, cs.URL+"/v2/purpur/1.21.4/2400/download", purpur[0].URL)
	pv, err := c.Versions(ctx, "purpur")
	require.NoError(t, err)
	assert.Equal(t, "1.21.4", pv[0].Version)

	fabric, err := c.Builds(ctx, "fabric", "1.21.4")
	require.NoError(t, err)
	require.Len(t, fabric, 2)
	assert.Equal(t, "0.16.10", fabric[0].Build)
	assert.Equal(t, cs.URL+"/v2/versions/loader/1.21.4/0.16.10/1.0.1/server/jar", fabric[0].URL, "the stable installer")
	fv, err := c.Versions(ctx, "fabric")
	require.NoError(t, err)
	assert.False(t, fv[0].Stable && fv[0].Version == "25w02a")

	vanilla, err := c.ResolveBuild(ctx, "vanilla", "", "")
	require.NoError(t, err)
	assert.Equal(t, "1.21.4", vanilla.Version)
	assert.Equal(t, "SHA1_SERVER", vanilla.SHA1)

	limbo, err := c.ResolveBuild(ctx, "nanolimbo", "latest", "")
	require.NoError(t, err)
	assert.Equal(t, "1.9.8", limbo.Version)
	assert.Equal(t, "NanoLimbo-1.9.8-all.jar", limbo.FileName, "sources jars are skipped")
	assert.Equal(t, "SHA_LIMBO", limbo.SHA256)

	_, err = c.Versions(ctx, "spigot")
	assert.ErrorIs(t, err, network.ErrCatalogUnsupported)

	for _, ua := range cs.UserAgents {
		assert.True(t, strings.HasPrefix(ua, "Fugu/") && strings.HasSuffix(ua, "(network catalog)"), ua)
	}
	n := len(cs.Requests)
	_, _ = c.Versions(ctx, "paper")
	assert.Equal(t, n, len(cs.Requests), "answers are cached")
}

func TestCatalogPlugins(t *testing.T) {
	c, cs := catalogFixture(t)
	ctx := context.Background()

	hits, err := c.SearchPlugins(ctx, "modrinth", network.PluginQuery{Query: "luck", Platform: "paper", MC: "1.21.4"})
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "Vebnzrzj", hits[0].ID)
	assert.Equal(t, "LuckPerms", hits[0].Name)
	last := cs.Requests[len(cs.Requests)-1]
	assert.Contains(t, last, "facets=")
	assert.Contains(t, last, "project_type%3Aplugin")

	versions, err := c.PluginVersions(ctx, "modrinth", "luckperms", network.PluginQuery{Platform: "paper"})
	require.NoError(t, err)
	require.Len(t, versions, 2)
	assert.Equal(t, "5.4.145", versions[0].Version, "newest first")
	assert.Equal(t, "S512_NEW", versions[0].SHA512, "the primary file")
	assert.Equal(t, "LuckPerms-Bukkit-5.4.145.jar", versions[0].FileName)
	assert.Contains(t, cs.Requests[len(cs.Requests)-1], "loaders=")

	v, err := c.ResolvePluginVersion(ctx, "modrinth", "luckperms", "5.4.140", network.PluginQuery{})
	require.NoError(t, err)
	assert.Equal(t, "old", v.ID)

	hh, err := c.SearchPlugins(ctx, "hangar", network.PluginQuery{Query: "via", Platform: "velocity"})
	require.NoError(t, err)
	require.Len(t, hh, 1)
	assert.Equal(t, "ViaVersion", hh[0].ID)
	assert.Contains(t, cs.Requests[len(cs.Requests)-1], "platform=VELOCITY")

	hv, err := c.PluginVersions(ctx, "hangar", "ViaVersion", network.PluginQuery{Platform: "velocity"})
	require.NoError(t, err)
	require.Len(t, hv, 1)
	assert.Equal(t, []string{"velocity"}, hv[0].Platforms)
	assert.Equal(t, "SHA_VIA", hv[0].SHA256)

	gh, err := c.PluginVersions(ctx, "github", "Nan1t:NanoLimbo", network.PluginQuery{Asset: `-all\.jar$`})
	require.NoError(t, err)
	require.Len(t, gh, 2)
	assert.Equal(t, "prerelease", gh[1].Channel)
	_, err = c.PluginVersions(ctx, "github", "../etc", network.PluginQuery{})
	assert.Error(t, err)
	_, err = c.SearchPlugins(ctx, "github", network.PluginQuery{Query: "x"})
	assert.ErrorIs(t, err, network.ErrCatalogUnsupported)
	_, err = c.SearchPlugins(ctx, "spigotmc", network.PluginQuery{})
	assert.ErrorIs(t, err, network.ErrCatalogUnsupported)
}

func TestCatalogUpstreamErrors(t *testing.T) {
	cs := networktest.NewCatalogServer(t, map[string][]byte{"/v3/projects/paper/versions": []byte("not json")})
	c := network.NewCatalog(network.CatalogURLs{PaperMC: cs.URL})
	_, err := c.Versions(context.Background(), "paper")
	assert.ErrorContains(t, err, "did not answer as expected")
}

func newStore(t *testing.T, maxBytes int64) *network.ArtifactStore {
	env := networktest.NewEnv(t)
	return &network.ArtifactStore{DB: env.DB, Dir: t.TempDir(), MaxBytes: maxBytes}
}

func sum256(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func TestArtifactStore(t *testing.T) {
	store := newStore(t, 1<<20)
	ctx := context.Background()
	paper := networktest.PaperJar("paper", "1.21.4")
	plugin := networktest.BukkitPlugin("LuckPerms", "5.4.145")
	s512 := sha512.Sum512(plugin)

	cs := networktest.NewCatalogServer(t, map[string][]byte{"/dl/paper.jar": paper, "/dl/lp.jar": plugin, "/dl/bad.txt": []byte("hello")})

	a, err := store.FetchBuild(ctx, &network.CatalogBuild{Type: "paper", Version: "1.21.4", Build: "232", URL: cs.URL + "/dl/paper.jar",
		FileName: "paper-1.21.4-232.jar", Checksums: network.Checksums{SHA256: sum256(paper)}})
	require.NoError(t, err)
	assert.Equal(t, network.ArtifactSoftware, a.Kind)
	assert.Equal(t, "paper-1.21.4-232.jar", a.FileName)
	assert.FileExists(t, store.Path(a.SHA256))
	n := len(cs.Requests)
	_, err = store.FetchBuild(ctx, &network.CatalogBuild{Type: "paper", URL: cs.URL + "/dl/paper.jar", Checksums: network.Checksums{SHA256: sum256(paper)}})
	require.NoError(t, err)
	assert.Equal(t, n, len(cs.Requests), "a cached jar is not downloaded again")

	p, err := store.FetchPluginVersion(ctx, &network.CatalogPluginVersion{Source: "modrinth", Version: "5.4.145", URL: cs.URL + "/dl/lp.jar",
		FileName: "LuckPerms.jar", Checksums: network.Checksums{SHA512: hex.EncodeToString(s512[:])}})
	require.NoError(t, err)
	assert.Equal(t, network.ArtifactPlugin, p.Kind)
	assert.Equal(t, "LuckPerms", p.Name)
	view := network.ArtifactViewOf(p)
	require.NotNil(t, view.Descriptor)
	assert.Equal(t, "luckperms", view.Descriptor.Plugins[0].ID)

	// Modrinth gives sha512 and sha1, no sha256: the cached jar is checked instead of downloading it again
	s1 := sha1.Sum(plugin)
	modrinth := network.Checksums{SHA512: hex.EncodeToString(s512[:]), SHA1: hex.EncodeToString(s1[:])}
	n = len(cs.Requests)
	again, err := store.FetchPluginVersion(ctx, &network.CatalogPluginVersion{Source: "modrinth", Version: "5.4.145", URL: cs.URL + "/dl/lp.jar",
		FileName: "LuckPerms.jar", Checksums: modrinth})
	require.NoError(t, err)
	assert.Equal(t, p.SHA256, again.SHA256)
	assert.Equal(t, n, len(cs.Requests), "a cached plugin is not downloaded again for every plan")
	// a different file behind the same URL is downloaded again (and fails the checksum here)
	_, err = store.Fetch(ctx, cs.URL+"/dl/lp.jar", network.ArtifactMeta{}, network.Checksums{SHA512: strings.Repeat("0", 128)})
	assert.ErrorIs(t, err, network.ErrChecksumMismatch)
	assert.Equal(t, n+1, len(cs.Requests))

	_, err = store.Fetch(ctx, cs.URL+"/dl/lp.jar", network.ArtifactMeta{}, network.Checksums{SHA1: "00"})
	assert.ErrorIs(t, err, network.ErrChecksumMismatch)
	_, err = store.Fetch(ctx, cs.URL+"/dl/bad.txt", network.ArtifactMeta{}, network.Checksums{})
	assert.ErrorIs(t, err, network.ErrNotAJar)
	_, err = store.Fetch(ctx, "file:///etc/passwd", network.ArtifactMeta{}, network.Checksums{})
	assert.ErrorIs(t, err, network.ErrUnsupportedURL)
	_, err = store.Fetch(ctx, cs.URL+"/dl/missing.jar", network.ArtifactMeta{}, network.Checksums{})
	assert.ErrorContains(t, err, "HTTP 404")

	list, err := store.List()
	require.NoError(t, err)
	assert.Len(t, list, 2)
	entries, _ := os.ReadDir(store.Dir)
	assert.Len(t, entries, 2, "no temporary files left")

	require.NoError(t, store.Delete(p.SHA256))
	assert.NoFileExists(t, store.Path(p.SHA256))
	assert.ErrorIs(t, store.Delete(p.SHA256), network.ErrArtifactNotFound)
	assert.ErrorIs(t, store.Delete("../x"), network.ErrArtifactNotFound)
	_, err = store.Get(p.SHA256)
	assert.ErrorIs(t, err, network.ErrArtifactNotFound)
}

func TestArtifactStoreLimits(t *testing.T) {
	a := networktest.BukkitPlugin("A", "1")
	b := networktest.BukkitPlugin("B", "1")
	store := newStore(t, int64(len(a)+len(b)/2))
	first, err := store.Put(strings.NewReader(string(a)), network.ArtifactMeta{FileName: "a.jar"}, network.Checksums{})
	require.NoError(t, err)
	second, err := store.Put(strings.NewReader(string(b)), network.ArtifactMeta{FileName: "../../b.jar"}, network.Checksums{})
	require.NoError(t, err)
	assert.Equal(t, "b.jar", second.FileName)
	var rows []models.NetworkArtifact
	store.DB.Find(&rows)
	require.Len(t, rows, 1, "the least recently used jar is evicted")
	assert.Equal(t, second.SHA256, rows[0].SHA256)
	assert.NoFileExists(t, store.Path(first.SHA256))

	small := newStore(t, 10)
	_, err = small.Put(strings.NewReader(string(a)), network.ArtifactMeta{}, network.Checksums{})
	assert.ErrorIs(t, err, network.ErrArtifactTooLarge)
}
