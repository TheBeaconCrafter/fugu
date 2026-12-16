package network_test

import (
	"context"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// paperBuilds is a fill.papermc.io build list (newest first) with the given ids and channels.
func paperBuilds(version string, builds ...[2]string) []byte {
	out := "["
	for i, b := range builds {
		if i > 0 {
			out += ","
		}
		out += `{"id":` + b[0] + `,"channel":"` + b[1] + `","downloads":{"server:default":{"name":"paper-` + version + `-` + b[0] +
			`.jar","url":"BASE/paper.jar"}}}`
	}
	return []byte(out + "]")
}

// stableCatalog is Paper the way it looks right after a Minecraft release: 26.4 has only alpha builds, 26.3 has
// stable ones on top of older betas, 26.2 is old.
func stableCatalog(t *testing.T) *network.Catalog {
	t.Helper()
	cs := networktest.NewCatalogServer(t, map[string][]byte{
		"/v3/projects/paper/versions": []byte(`{"versions":[{"version":{"id":"26.4"}},{"version":{"id":"26.4-rc-1"}},` +
			`{"version":{"id":"26.3"}},{"version":{"id":"26.2"}}]}`),
		"/v3/projects/paper/versions/26.4/builds": paperBuilds("26.4", [2]string{"71", "ALPHA"}, [2]string{"70", "ALPHA"}),
		"/v3/projects/paper/versions/26.3/builds": paperBuilds("26.3", [2]string{"280", "BETA"}, [2]string{"277", "STABLE"},
			[2]string{"276", "STABLE"}),
		"/v3/projects/paper/versions/26.2/builds": paperBuilds("26.2", [2]string{"90", "STABLE"}),
	})
	return network.NewCatalog(network.CatalogURLs{PaperMC: cs.URL})
}

func TestResolveBuildPrefersStableBuilds(t *testing.T) {
	c, ctx := stableCatalog(t), context.Background()

	b, err := c.ResolveBuild(ctx, "paper", "latest", "latest")
	require.NoError(t, err)
	assert.Equal(t, "26.3", b.Version, "26.4 has only alpha builds")
	assert.Equal(t, "277", b.Build, "the newest stable build, not the newer beta")

	b, err = c.ResolveBuild(ctx, "paper", "", "")
	require.NoError(t, err)
	assert.Equal(t, [2]string{"26.3", "277"}, [2]string{b.Version, b.Build})

	b, err = c.ResolveBuild(ctx, "paper", "26.3", "latest")
	require.NoError(t, err)
	assert.Equal(t, "277", b.Build, "an explicit version also prefers its stable builds")

	b, err = c.ResolveBuild(ctx, "paper", "26.4", "latest")
	require.NoError(t, err)
	assert.Equal(t, "71", b.Build, "a version without stable builds that was chosen explicitly: its newest build")
	assert.Equal(t, "alpha", b.Channel)

	b, err = c.ResolveBuild(ctx, "paper", "26.3", "280")
	require.NoError(t, err)
	assert.Equal(t, "280", b.Build, "an explicit build is taken as it is")
	_, err = c.ResolveBuild(ctx, "paper", "26.3", "1")
	assert.ErrorIs(t, err, network.ErrCatalogNotFound)

	for _, ch := range []string{"", "stable", "STABLE", "release", "recommended"} {
		assert.True(t, network.IsStableChannel(ch), ch)
	}
	for _, ch := range []string{"alpha", "beta", "prerelease", "snapshot"} {
		assert.False(t, network.IsStableChannel(ch), ch)
	}
}

func TestResolveBuildWithoutAnyStableBuild(t *testing.T) {
	cs := networktest.NewCatalogServer(t, map[string][]byte{
		"/v3/projects/paper/versions":             []byte(`{"versions":[{"version":{"id":"26.4"}}]}`),
		"/v3/projects/paper/versions/26.4/builds": paperBuilds("26.4", [2]string{"71", "ALPHA"}),
	})
	c := network.NewCatalog(network.CatalogURLs{PaperMC: cs.URL})
	b, err := c.ResolveBuild(context.Background(), "paper", "latest", "latest")
	require.NoError(t, err)
	assert.Equal(t, [2]string{"26.4", "71"}, [2]string{b.Version, b.Build}, "nothing stable anywhere: the newest build, as before")
}

func TestSoftwareUpdateForSkipsAlphaBuilds(t *testing.T) {
	catalog := stableCatalog(t)
	prev := network.CatalogFor
	network.CatalogFor = func(*network.Env) *network.Catalog { return catalog }
	t.Cleanup(func() { network.CatalogFor = prev })
	env, ctx := &network.Env{}, context.Background()

	u := network.SoftwareUpdateFor(ctx, env, "paper", "26.3", "276")
	require.NotNil(t, u.Latest)
	assert.Equal(t, [2]string{"26.3", "277"}, [2]string{u.Latest.Version, u.Latest.Build}, "the beta build 280 is not offered")
	assert.True(t, u.Available)
	require.Len(t, u.Newer, 1)
	assert.Equal(t, "26.4", u.Newer[0].Version)

	u = network.SoftwareUpdateFor(ctx, env, "paper", "26.3", "277")
	assert.False(t, u.Available, "already on the newest stable build")

	// a server already on the alpha line keeps getting that line's newest build
	u = network.SoftwareUpdateFor(ctx, env, "paper", "26.4", "70")
	require.NotNil(t, u.Latest)
	assert.Equal(t, "71", u.Latest.Build)
	assert.True(t, u.Available)
}

func TestSpinUpPinsTheNewestStableBuild(t *testing.T) {
	f := newFakeNet(t)
	catalog := stableCatalog(t)
	prev := network.CatalogFor
	network.CatalogFor = func(*network.Env) *network.Catalog { return catalog }
	t.Cleanup(func() { network.CatalogFor = prev })
	ctx := context.Background()

	plan, err := network.PlanFor(ctx, f.Env.Env, "spinup", spinReq(func(r *network.SpinUpRequest) { r.Spec.Software.Version = "latest" }))
	require.NoError(t, err)
	assert.Contains(t, plan.Steps[0].Changes[0].Summary, "paper 26.3", "latest is the newest version with a stable build")
	assert.Contains(t, plan.Steps[1].Name, "26.3")
	assert.NotContains(t, plan.Steps[1].Name, "latest")

	plan, err = network.PlanFor(ctx, f.Env.Env, "spinup", spinReq(func(r *network.SpinUpRequest) { r.Spec.Software.Version = "26.4" }))
	require.NoError(t, err)
	assert.Contains(t, plan.Warnings, "paper 26.4 has no stable build yet; build 71 is alpha")
}

func TestSpinUpWarnsWhenLatestCannotBeResolved(t *testing.T) {
	f := newFakeNet(t) // the package's offline catalog: every lookup fails
	plan, err := network.PlanFor(context.Background(), f.Env.Env, "spinup", spinReq(func(r *network.SpinUpRequest) { r.Spec.Software.Version = "latest" }))
	require.NoError(t, err)
	found := false
	for _, w := range plan.Warnings {
		found = found || strings.HasPrefix(w, "could not look up the newest stable paper build")
	}
	assert.True(t, found, plan.Warnings)
	assert.Contains(t, plan.Steps[1].Name, "latest", "the installer's latest stays")
}

func TestVersionsWithLatestMarksTheStableVersion(t *testing.T) {
	out, err := stableCatalog(t).VersionsWithLatest(context.Background(), "paper")
	require.NoError(t, err)
	var latest []string
	for _, v := range out {
		if v.Latest {
			latest = append(latest, v.Version)
		}
	}
	assert.Equal(t, []string{"26.3"}, latest, "26.4 has no stable build yet")
	assert.Equal(t, "26.4", out[0].Version, "the list itself is unchanged, newest first")
}
