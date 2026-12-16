package network_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeGitHub serves release lists and records the Authorization headers it got.
type fakeGitHub struct {
	*httptest.Server
	mu       sync.Mutex
	auth     []string
	requests map[string]int
	releases map[string]string
	limited  map[string]bool
}

func newFakeGitHub(t *testing.T, releases map[string]string) *fakeGitHub {
	g := &fakeGitHub{requests: map[string]int{}, releases: releases, limited: map[string]bool{}}
	g.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		g.auth = append(g.auth, r.Header.Get("Authorization"))
		g.requests[r.URL.Path]++
		body, ok := g.releases[r.URL.Path]
		limited := g.limited[r.URL.Path]
		g.mu.Unlock()
		switch {
		case limited:
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", "4102444800") // 2100-01-01
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
		case !ok:
			http.NotFound(w, r)
		default:
			_, _ = w.Write([]byte(strings.ReplaceAll(body, "BASE", g.URL)))
		}
	}))
	t.Cleanup(g.Close)
	return g
}

func (g *fakeGitHub) count(path string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.requests[path]
}

func TestGitHubReleasesSource(t *testing.T) {
	gh := newFakeGitHub(t, map[string]string{"/repos/acme/Core/releases": githubCoreReleases})
	prev := config.NetworkGitHubToken.Value()
	require.NoError(t, config.NetworkGitHubToken.Set("ghp_test", false))
	t.Cleanup(func() { _ = config.NetworkGitHubToken.Set(prev, false) })
	c := network.NewCatalog(network.CatalogURLs{GitHub: gh.URL})
	ctx := context.Background()

	versions, err := c.PluginVersions(ctx, "github", "acme/Core", network.PluginQuery{})
	require.NoError(t, err)
	require.Len(t, versions, 3, "drafts are skipped")
	assert.Equal(t, "2.0.0-beta1", versions[0].Version, "the tag without v")
	assert.Equal(t, "prerelease", versions[0].Channel)
	assert.Equal(t, "Core-1.3.1.jar", versions[1].FileName, "sources jars are skipped")
	assert.Empty(t, versions[1].GameVersions, "GitHub has no Minecraft versions")
	assert.Equal(t, "Bearer ghp_test", gh.auth[0], "the token goes to the API")

	v, err := c.ResolvePluginVersion(ctx, "github", "acme/Core", "latest", network.PluginQuery{})
	require.NoError(t, err)
	assert.Equal(t, "1.3.1", v.Version, "latest skips prereleases")
	v, err = c.ResolvePluginVersion(ctx, "github", "acme:Core", "", network.PluginQuery{Prerelease: true})
	require.NoError(t, err)
	assert.Equal(t, "2.0.0-beta1", v.Version)
	v, err = c.ResolvePluginVersion(ctx, "github", "acme/Core", "v1.3.0", network.PluginQuery{})
	require.NoError(t, err)
	assert.Equal(t, "1.3.0", v.Version, "a tag with v")
	v, err = c.ResolvePluginVersion(ctx, "github", "acme/Core", "latest", network.PluginQuery{Asset: `-sources\.jar$`})
	require.NoError(t, err)
	assert.Equal(t, "Core-1.3.1-sources.jar", v.FileName, "the asset regular expression picks the file")
	_, err = c.PluginVersions(ctx, "github", "acme/Core", network.PluginQuery{Asset: "("})
	assert.ErrorIs(t, err, network.ErrInvalidRequest)
	assert.Equal(t, 1, gh.count("/repos/acme/Core/releases"), "answers are cached")

	// rate limits: no retry until the reset, a clear error
	gh.mu.Lock()
	gh.limited["/repos/acme/Limited/releases"] = true
	gh.mu.Unlock()
	_, err = c.PluginVersions(ctx, "github", "acme/Limited", network.PluginQuery{})
	require.ErrorIs(t, err, network.ErrCatalogRateLimited)
	assert.Contains(t, err.Error(), "2100-01-01")
	_, err = c.PluginVersions(ctx, "github", "acme/Other", network.PluginQuery{})
	require.ErrorIs(t, err, network.ErrCatalogRateLimited, "the whole host waits")
	assert.Zero(t, gh.count("/repos/acme/Other/releases"))
	_, err = c.PluginVersions(ctx, "github", "acme/Core", network.PluginQuery{})
	assert.NoError(t, err, "cached answers are still served")
}

func TestAutoUpdateFromGitHub(t *testing.T) {
	network.InvalidateDetection()
	env := networktest.NewEnv(t)
	addServer(env, "paper101", "paper101", nodeNA, 25600, "minecraft-java", nil)
	env.Files.PutBytes("paper101", "server.jar", networktest.PaperJar("paper", "1.21.4"))
	env.Files.PutBytes("paper101", "plugins/Core-1.3.0.jar", networktest.BukkitPlugin("Core", "1.3.0"))
	addServer(env, "paper102", "paper102", nodeNA, 25601, "minecraft-java", nil)
	env.Files.PutBytes("paper102", "server.jar", networktest.PaperJar("paper", "1.21.4"))
	env.Files.PutBytes("paper102", "plugins/Core-1.3.0.jar", networktest.BukkitPlugin("Core", "1.3.0"))
	t.Cleanup(func() { network.InvalidateDetection() })

	releases := `[
	 {"tag_name":"v2.0.0","published_at":"2026-12-12T00:00:00Z","assets":[{"name":"Core-2.0.0.jar","browser_download_url":"BASE/dl/core-2.0.0.jar"}]},
	 {"tag_name":"v1.4.0-rc1","prerelease":true,"published_at":"2026-12-11T00:00:00Z","assets":[{"name":"Core-1.4.0-rc1.jar","browser_download_url":"BASE/dl/core-1.4.0-rc1.jar"}]},
	 {"tag_name":"v1.3.1","published_at":"2026-12-10T00:00:00Z","assets":[{"name":"Core-1.3.1.jar","browser_download_url":"BASE/dl/core-1.3.1.jar"}]},
	 {"tag_name":"v1.3.0","published_at":"2026-12-01T00:00:00Z","assets":[{"name":"Core-1.3.0.jar","browser_download_url":"BASE/dl/core-1.3.0.jar"}]}]`
	cs := networktest.NewCatalogServer(t, map[string][]byte{
		"/repos/acme/Core/releases": []byte(releases),
		"/dl/core-2.0.0.jar":        networktest.BukkitPlugin("Core", "2.0.0"),
		"/dl/core-1.4.0-rc1.jar":    networktest.BukkitPlugin("Core", "1.4.0-rc1"),
		"/dl/core-1.3.1.jar":        networktest.BukkitPlugin("Core", "1.3.1"),
	})
	catalog := network.NewCatalog(network.CatalogURLs{GitHub: cs.URL})
	store := &network.ArtifactStore{DB: env.DB, Dir: t.TempDir(), MaxBytes: 64 << 20}
	prevA, prevC := network.ArtifactsFor, network.CatalogFor
	network.ArtifactsFor = func(*network.Env) *network.ArtifactStore { return store }
	network.CatalogFor = func(*network.Env) *network.Catalog { return catalog }
	t.Cleanup(func() { network.ArtifactsFor, network.CatalogFor = prevA, prevC })

	yes := true
	save := func(name string, prerelease bool) uint {
		v := &network.BlueprintView{Name: name, Spec: network.BlueprintSpec{Software: network.BlueprintSoftware{Type: "paper"},
			AutoUpdate: &network.BlueprintAutoUpdate{Enabled: true},
			Inputs:     []network.BlueprintInput{{Name: "coreVersion", Type: network.InputVersion}},
			Plugins: []network.BlueprintPlugin{{Source: network.PluginSourceGitHub, ID: "acme/Core", Asset: `^Core-.*\.jar$`, Name: "Core",
				Version: "{{ .Inputs.coreVersion }}", AutoUpdate: &yes, Prerelease: prerelease}}}}
		require.NoError(t, network.SaveBlueprint(env.DB, v))
		return v.ID
	}
	stable, pre := save("stable", false), save("pre", true)
	require.NoError(t, env.DB.Create(&models.NetworkMember{ServerID: "paper101", BlueprintID: &stable, CreatedByNetwork: true}).Error)
	require.NoError(t, env.DB.Create(&models.NetworkMember{ServerID: "paper102", BlueprintID: &pre, CreatedByNetwork: true}).Error)

	p := plan(t, env, network.ActionPluginAutoUpdate, map[string]any{})
	it := itemsOf(t, planStep(p, "paper101"))[0]
	assert.Equal(t, network.AutoUpdateUpdate, it.Status)
	assert.Equal(t, "1.3.1", it.To, "no prerelease, no major jump to 2.0.0")
	assert.Contains(t, it.Message, "2.0.0 is a major update")
	assert.Equal(t, "github", it.Source)
	it = itemsOf(t, planStep(p, "paper102"))[0]
	assert.Equal(t, "1.4.0-rc1", it.To, "prereleases when the plugin asks for them")

	// a server spun up with a pinned version is not tracked
	args, _ := json.Marshal(network.SpinUpArgs{Inputs: map[string]any{"coreVersion": "1.3.0"}})
	require.NoError(t, env.DB.Model(&models.NetworkMember{}).Where("server_id = ?", "paper101").Update("spin_up_args", string(args)).Error)
	network.InvalidateDetection()
	p = plan(t, env, network.ActionPluginAutoUpdate, map[string]any{})
	for _, s := range p.Steps {
		assert.NotEqual(t, "paper101", s.ServerID, "pinned by its spin-up input")
	}
}
