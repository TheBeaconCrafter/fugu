package network_test

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// velocityLuckPermsURI is the Modrinth version query of LuckPerms for a Velocity proxy (no Minecraft version).
const velocityLuckPermsURI = "/v2/project/luckperms/version?loaders=%5B%22velocity%22%5D"

// newUpdatesFixture is the auto-update fixture with a Velocity build of LuckPerms, an unknown plugin
// (CoolThing 1.0.0 on paper006) that a catalog search finds, and Modrinth, Hangar and GitHub on one server.
func newUpdatesFixture(t *testing.T) *autoUpdateFixture {
	t.Helper()
	f := newAutoUpdateFixture(t)
	f.cs.Set(velocityLuckPermsURI, []byte("["+modrinthVersion("5.4.145", "release", "lpv-5.4.145.jar", "2026-12-09T00:00:00Z", "1.21.4")+"]"))
	f.cs.Set("/v2/search", []byte(`{"hits":[{"project_id":"cool1","slug":"coolthing","title":"CoolThing","author":"someone","downloads":50},`+
		`{"project_id":"cool2","slug":"coolthing-addon","title":"CoolThing Addon","downloads":5}]}`))
	f.cs.Set("/api/v1/projects", []byte(`{"result":[]}`))
	f.cs.Set("/v2/project/cool1/version", []byte("["+modrinthVersion("1.2.0", "release", "cool-1.2.0.jar", "2026-12-09T00:00:00Z", "1.21.4")+"]"))
	f.cs.Set("/dl/cool-1.2.0.jar", networktest.BukkitPlugin("CoolThing", "1.2.0"))
	f.cs.Set("/v2/project/other/version", []byte("["+modrinthVersion("9.0.0", "release", "other.jar", "2026-12-09T00:00:00Z", "1.21.4")+"]"))
	f.cs.Set("/dl/other.jar", networktest.BukkitPlugin("SomethingElse", "9.0.0"))
	f.Files.PutBytes("paper006", "plugins/CoolThing-1.0.0.jar", networktest.BukkitPlugin("CoolThing", "1.0.0"))
	network.InvalidateDetection()
	catalog := network.NewCatalog(network.CatalogURLs{Modrinth: f.cs.URL, Hangar: f.cs.URL, GitHub: f.cs.URL})
	prev := network.CatalogFor
	network.CatalogFor = func(*network.Env) *network.Catalog { return catalog }
	t.Cleanup(func() { network.CatalogFor = prev })
	return f
}

func TestKnownPluginsRegistry(t *testing.T) {
	reKey := regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*$`)
	valid := map[string]bool{"paper": true, "purpur": true, "folia": true, "spigot": true, "bukkit": true, "velocity": true, "bungeecord": true,
		"waterfall": true, "fabric": true, "forge": true, "neoforge": true, "sponge": true, "asp": true}
	seen := map[string]bool{}
	for _, l := range network.KnownPlugins() {
		assert.Regexp(t, reKey, l.Key)
		assert.False(t, seen[l.Key], "duplicate %s", l.Key)
		seen[l.Key] = true
		require.NotEmpty(t, l.Variants, l.Key)
		for _, id := range l.IDs {
			assert.Equal(t, strings.ToLower(id), id, l.Key)
		}
		for _, v := range l.Variants {
			for _, p := range v.Platforms {
				assert.True(t, valid[p], "%s: platform %s", l.Key, p)
			}
			switch v.Source {
			case "modrinth", "hangar", "infernalsuite":
			case "github":
				assert.Equal(t, 1, strings.Count(v.ID, "/"), l.Key)
				_, err := regexp.Compile(v.Asset)
				assert.NoError(t, err, l.Key)
			default:
				t.Errorf("%s: source %s", l.Key, v.Source)
			}
		}
	}

	lp := network.FindKnownPlugin("LuckPerms")
	require.NotNil(t, lp)
	v, k := lp.Variant(network.SoftwareVelocity)
	require.NotNil(t, v)
	assert.Equal(t, "velocity", k)
	g := network.FindKnownPlugin("geyser-spigot")
	require.NotNil(t, g, "descriptor ids differ per platform")
	assert.Equal(t, "geyser", g.Key)
	tb := network.FindKnownPlugin("TAB-Bridge")
	require.NotNil(t, tb)
	v, _ = tb.Variant(network.SoftwarePaper)
	assert.Equal(t, `Bukkit\.jar$`, v.Asset)
	v, _ = tb.Variant(network.SoftwareFabric)
	assert.Equal(t, `Fabric\.jar$`, v.Asset)
	v, _ = tb.Variant(network.SoftwareVelocity)
	assert.Nil(t, v, "TAB-Bridge has no proxy build")
	papi := network.FindKnownPlugin("placeholderapi")
	v, _ = papi.Variant(network.SoftwareVelocity)
	assert.Nil(t, v, "PlaceholderAPI is Bukkit only")
	core := network.FindKnownPlugin("BeaconLabsCore")
	require.NotNil(t, core)
	v, _ = core.Variant(network.SoftwarePurpur)
	require.NotNil(t, v)
	assert.Equal(t, "TheBeaconCrafter/BeaconLabsCore", v.ID)
	assert.Equal(t, []string{"purpur", "paper", "spigot", "bukkit"}, network.PlatformKeys(network.SoftwarePurpur))
}

func TestResolvePluginOrderAndMappings(t *testing.T) {
	db := networktest.NewDB(t)
	res, err := network.ResolvePlugin(db, network.PluginIdent{ID: "luckperms", Name: "LuckPerms", Software: network.SoftwareVelocity})
	require.NoError(t, err)
	assert.Equal(t, network.ResolvedKnown, res.By)
	assert.Equal(t, network.ConfidenceHigh, res.Confidence)
	assert.Equal(t, "velocity", res.Platform)
	assert.Equal(t, &network.PluginRef{Source: "modrinth", ID: "luckperms"}, res.Source)

	res, err = network.ResolvePlugin(db, network.PluginIdent{ID: "spark", Name: "spark", Software: network.SoftwarePaper})
	require.NoError(t, err)
	assert.Nil(t, res.Source)
	assert.Equal(t, "spark", res.Logical)
	assert.Contains(t, res.Message, "no known build for paper")

	// a remembered mapping wins, per platform first, then for every platform
	_, err = network.SavePluginMapping(db, "LuckPerms", network.PluginMappingRequest{Platform: "velocity", Source: "hangar", ID: "LuckPerms"}, 1)
	require.NoError(t, err)
	_, err = network.SavePluginMapping(db, "luckperms", network.PluginMappingRequest{Source: "github", ID: "LuckPerms/LuckPerms", Asset: `Bukkit.*\.jar$`}, 1)
	require.NoError(t, err)
	res, _ = network.ResolvePlugin(db, network.PluginIdent{ID: "luckperms", Software: network.SoftwareVelocity})
	assert.Equal(t, network.ResolvedRemembered, res.By)
	assert.Equal(t, "hangar", res.Source.Source)
	res, _ = network.ResolvePlugin(db, network.PluginIdent{ID: "luckperms", Software: network.SoftwarePaper})
	assert.Equal(t, "github", res.Source.Source)
	assert.Equal(t, `Bukkit.*\.jar$`, res.Source.Asset)
	// replacing keeps one row
	_, err = network.SavePluginMapping(db, "luckperms", network.PluginMappingRequest{Source: "modrinth", ID: "luckperms"}, 2)
	require.NoError(t, err)
	rows, err := network.ListPluginMappings(db)
	require.NoError(t, err)
	assert.Len(t, rows, 2)

	for name, req := range map[string]network.PluginMappingRequest{
		"bad platform": {Platform: "bedrock", Source: "modrinth", ID: "x"},
		"bad source":   {Source: "spigot", ID: "1234"},
		"bad repo":     {Source: "github", ID: "justarepo"},
		"bad asset":    {Source: "github", ID: "a/b", Asset: "("},
		"asset off gh": {Source: "modrinth", ID: "x", Asset: "y"},
	} {
		_, err := network.SavePluginMapping(db, "x", req, 1)
		assert.ErrorIs(t, err, network.ErrInvalidRequest, name)
	}
	require.NoError(t, network.DeletePluginMapping(db, "luckperms", "velocity"))
	assert.ErrorIs(t, network.DeletePluginMapping(db, "luckperms", "velocity"), network.ErrNotFound)

	// blueprint plugins with the same name are a medium-confidence source
	v := &network.BlueprintView{Name: "bp", Spec: network.BlueprintSpec{Software: network.BlueprintSoftware{Type: "paper"},
		Plugins: []network.BlueprintPlugin{{Source: "github", ID: "acme/Widget", Name: "Widget", Asset: "Widget.*"}}}}
	require.NoError(t, network.SaveBlueprint(db, v))
	res, _ = network.ResolvePlugin(db, network.PluginIdent{ID: "widget", Name: "Widget", Software: network.SoftwarePurpur})
	assert.Equal(t, network.ResolvedBlueprint, res.By)
	assert.Equal(t, network.ConfidenceMedium, res.Confidence)
	res, _ = network.ResolvePlugin(db, network.PluginIdent{ID: "widget", Name: "Widget", Software: network.SoftwareVelocity})
	assert.Equal(t, network.ResolvedNone, res.By, "a Paper blueprint's plugin is not used for a proxy")
}

func findItem(items []network.PluginUpdateInfo, server, plugin string) *network.PluginUpdateInfo {
	for i := range items {
		if items[i].ServerID == server && items[i].Plugin == plugin {
			return &items[i]
		}
	}
	return nil
}

func TestListPluginUpdates(t *testing.T) {
	f := newUpdatesFixture(t)
	ctx := context.Background()
	inv, err := network.BuildInventory(ctx, f.Env.Env)
	require.NoError(t, err)
	out, err := network.ListPluginUpdates(ctx, f.Env.Env, inv, network.PluginUpdatesOptions{Search: true})
	require.NoError(t, err)

	it := findItem(out.Items, "paper001", "luckperms")
	require.NotNil(t, it)
	assert.Equal(t, network.UpdateAvailable, it.Status)
	assert.Equal(t, network.ResolvedKnown, it.By)
	assert.Equal(t, "luckperms", it.Logical)
	assert.Equal(t, "5.4.145", it.Target.Number, "newest 5.x for 1.21.4: not the beta, not the 1.21.5-only build")
	assert.Equal(t, "6.0.0", it.Latest.Number)
	assert.True(t, it.Major)
	assert.Equal(t, "1.21.4", it.MC)

	assert.Equal(t, network.UpdateHeld, findItem(out.Items, "paper003", "luckperms").Status, "4.9.0: only 6.0.0 is newer")
	assert.Equal(t, network.UpdateNone, findItem(out.Items, "paper004", "luckperms").Status, "nothing for 1.20.1")
	assert.Nil(t, findItem(out.Items, "paper007", "luckperms"), "excluded servers are left out")

	velo := findItem(out.Items, "velo0002", "luckperms")
	require.NotNil(t, velo)
	assert.Equal(t, "velocity", velo.Platform)
	assert.Equal(t, "", velo.MC)
	assert.Equal(t, "lpv-5.4.145.jar", velo.Latest.FileName, "the Velocity build")
	assert.False(t, velo.Major)
	assert.Equal(t, network.UpdateAvailable, velo.Status)

	cool := findItem(out.Items, "paper006", "coolthing")
	require.NotNil(t, cool)
	assert.Equal(t, network.ResolvedSearch, cool.By)
	assert.Equal(t, network.ConfidenceMedium, cool.Confidence)
	assert.Equal(t, "cool1", cool.Source.ID)
	assert.Equal(t, network.UpdateAvailable, cool.Status)

	var lp *network.PluginUpdateSummary
	for i := range out.Plugins {
		if out.Plugins[i].Plugin == "luckperms" {
			lp = &out.Plugins[i]
		}
	}
	require.NotNil(t, lp)
	assert.Equal(t, 1, lp.Held)
	assert.GreaterOrEqual(t, lp.Updates, 5)

	// without search, unknown plugins are unresolved; filters
	out, err = network.ListPluginUpdates(ctx, f.Env.Env, inv, network.PluginUpdatesOptions{Plugins: []string{"CoolThing"}})
	require.NoError(t, err)
	require.Len(t, out.Items, 1)
	assert.Equal(t, network.UpdateUnresolved, out.Items[0].Status)
	out, err = network.ListPluginUpdates(ctx, f.Env.Env, inv, network.PluginUpdatesOptions{Servers: []string{"velo0001"}})
	require.NoError(t, err)
	require.Len(t, out.Items, 1)
	assert.Equal(t, "velo0001", out.Items[0].ServerID)
}

func TestResolvePluginsEndpointLogic(t *testing.T) {
	f := newUpdatesFixture(t)
	ctx := context.Background()
	inv, err := network.BuildInventory(ctx, f.Env.Env)
	require.NoError(t, err)
	res, err := network.ResolvePlugins(ctx, f.Env.Env, inv, network.PluginResolveRequest{Plugins: []network.PluginResolveQuery{
		{Name: "CoolThing", ServerID: "paper006"},
		{Plugin: "luckperms", ServerID: "velo0001"},
	}})
	require.NoError(t, err)
	require.Len(t, res, 2)
	cool := res[0]
	assert.Equal(t, "coolthing", cool.Query.Plugin, "the server's detection fills the id")
	assert.Equal(t, "1.0.0", cool.Query.Version)
	assert.Equal(t, network.ResolvedSearch, cool.By)
	require.Len(t, cool.Candidates, 2)
	assert.Equal(t, "exact", cool.Candidates[0].Match)
	require.NotNil(t, cool.Candidates[0].Latest)
	assert.Equal(t, "1.2.0", cool.Candidates[0].Latest.Version)

	lp := res[1]
	assert.Equal(t, network.ResolvedKnown, lp.By)
	require.NotEmpty(t, lp.Candidates)
	assert.Equal(t, "known", lp.Candidates[0].Match)
	assert.Equal(t, "lpv-5.4.145.jar", lp.Candidates[0].Latest.FileName)

	_, err = network.ResolvePlugins(ctx, f.Env.Env, inv, network.PluginResolveRequest{Plugins: []network.PluginResolveQuery{{}}})
	assert.ErrorIs(t, err, network.ErrInvalidRequest)

	// remembering the mapping makes it automatic
	_, err = network.SavePluginMapping(f.Env.DB, "coolthing", network.PluginMappingRequest{Source: "modrinth", ID: "cool1"}, 1)
	require.NoError(t, err)
	res, err = network.ResolvePlugins(ctx, f.Env.Env, inv, network.PluginResolveRequest{Plugins: []network.PluginResolveQuery{{Plugin: "coolthing", Software: "paper"}}})
	require.NoError(t, err)
	assert.Equal(t, network.ResolvedRemembered, res[0].By)
	assert.Len(t, res[0].Candidates, 1, "no search for a resolved plugin by default")
}

func TestPluginUpdateAction(t *testing.T) {
	f := newUpdatesFixture(t)
	ctx := context.Background()
	p := plan(t, f.Env, network.ActionPluginUpdate, map[string]any{"plugins": []string{"LuckPerms"}})
	item := func(p *network.Plan, id string) network.AutoUpdateItem {
		items := itemsOf(t, planStep(p, id))
		require.Len(t, items, 1, id)
		return items[0]
	}
	it := item(p, "paper001")
	assert.Equal(t, network.AutoUpdateUpdate, it.Status)
	assert.Equal(t, network.AutoUpdateModeFolder, it.Mode, "running Paper: update folder")
	assert.Equal(t, "5.4.145", it.To)
	assert.Equal(t, network.AutoUpdateModeReplace, item(p, "paper006").Mode, "servers not from a blueprint too")
	assert.Equal(t, network.AutoUpdateHeld, item(p, "paper003").Status)
	assert.Equal(t, network.AutoUpdatePending, item(p, "velo0001").Status)
	velo := item(p, "velo0002")
	assert.Equal(t, network.AutoUpdateUpdate, velo.Status)
	assert.Equal(t, "5.4.145", velo.To)
	for _, s := range p.Steps {
		assert.NotEqual(t, "paper005", s.ServerID, "servers without the plugin get no step")
	}

	job, err := f.runner.Start(ctx, network.ActionPluginUpdate, json.RawMessage(`{"plugins":["luckperms"]}`), "", 1, "")
	require.NoError(t, err)
	f.runner.Wait()
	v, err := f.runner.View(job.ID, true)
	require.NoError(t, err)
	assert.Equal(t, network.StatusSuccess, v.Status, "%+v", v.Steps)
	got, ok := f.Files.Get("velo0002", "plugins/LuckPerms-5.4.145.jar")
	require.True(t, ok)
	assert.Equal(t, string(networktest.VelocityPlugin("luckperms", "LuckPerms", "5.4.145")), got, "the Velocity jar on the proxy")
	got, ok = f.Files.Get("paper002", "plugins/LuckPerms-5.4.145.jar")
	require.True(t, ok)
	assert.Equal(t, string(networktest.BukkitPlugin("LuckPerms", "5.4.145")), got, "the Bukkit jar on Paper")
	assert.Empty(t, f.Servers.PowerLog, "restart none never changes the power state")

	// a restart policy stops a running proxy, replaces the jar and starts it again
	network.InvalidateDetection()
	raw := json.RawMessage(`{"plugins":["luckperms"],"restart":"restart","selector":{"servers":["velo0001"]}}`)
	p, err = network.PlanFor(ctx, f.Env.Env, network.ActionPluginUpdate, raw)
	require.NoError(t, err)
	assert.Equal(t, network.AutoUpdateModeReplace, item(p, "velo0001").Mode)
	job, err = f.runner.Start(ctx, network.ActionPluginUpdate, raw, "", 1, "")
	require.NoError(t, err)
	f.runner.Wait()
	v, _ = f.runner.View(job.ID, true)
	assert.Equal(t, network.StatusSuccess, v.Status, "%+v", v.Steps)
	assert.Contains(t, f.Servers.PowerLog, "velo0001:stop")
	assert.Contains(t, f.Servers.PowerLog, "velo0001:start")
	_, ok = f.Files.Get("velo0001", "plugins/LuckPerms-5.4.145.jar")
	assert.True(t, ok)

	// allowMajor crosses the major version
	p = plan(t, f.Env, network.ActionPluginUpdate, map[string]any{"plugins": []string{"luckperms"}, "allowMajor": true,
		"selector": map[string]any{"servers": []string{"paper003"}}})
	assert.Equal(t, "6.0.0", item(p, "paper003").To)

	// unknown plugins need search (an exact-name match) or a mapping
	p = plan(t, f.Env, network.ActionPluginUpdate, map[string]any{"plugins": []string{"CoolThing"}})
	assert.Equal(t, network.AutoUpdateNone, item(p, "paper006").Status)
	p = plan(t, f.Env, network.ActionPluginUpdate, map[string]any{"plugins": []string{"CoolThing"}, "search": true})
	assert.Equal(t, "1.2.0", item(p, "paper006").To)

	// a wrong mapping is caught by the jar's descriptor
	_, err = network.SavePluginMapping(f.Env.DB, "coolthing", network.PluginMappingRequest{Source: "modrinth", ID: "other"}, 1)
	require.NoError(t, err)
	p = plan(t, f.Env, network.ActionPluginUpdate, map[string]any{"plugins": []string{"coolthing"}})
	assert.Equal(t, network.AutoUpdateMismatch, item(p, "paper006").Status)
	assert.NotEmpty(t, p.Warnings)

	_, err = network.PlanFor(ctx, f.Env.Env, network.ActionPluginUpdate, json.RawMessage(`{}`))
	assert.ErrorIs(t, err, network.ErrInvalidRequest, "name plugins or all")
	_, err = network.PlanFor(ctx, f.Env.Env, network.ActionPluginUpdate, json.RawMessage(`{"plugins":["nothere"]}`))
	assert.ErrorIs(t, err, network.ErrInvalidRequest)
	p = plan(t, f.Env, network.ActionPluginUpdate, map[string]any{"all": true, "selector": map[string]any{"servers": []string{"paper003"}}})
	assert.Len(t, p.Steps, 1)
}

func TestPluginUpgradeWithoutSource(t *testing.T) {
	f := newUpdatesFixture(t)
	p := plan(t, f.Env, "plugin-upgrade", map[string]any{"plugin": "LuckPerms",
		"selector": map[string]any{"servers": []string{"paper002", "velo0002", "paper005"}}})
	paper := planStep(p, "paper002")
	require.False(t, paper.Skip, "%+v", paper.Notes)
	assert.Contains(t, paper.Changes[0].Summary, "5.4.100 → 6.0.0", "an explicit upgrade takes the newest release")
	velo := planStep(p, "velo0002")
	require.False(t, velo.Skip, "%+v", velo.Notes)
	assert.Contains(t, velo.Changes[0].Summary, "→ 5.4.145", "the Velocity build")
	assert.True(t, planStep(p, "paper005").Skip, "not installed")

	// a pinned version through source.version
	p = plan(t, f.Env, "plugin-upgrade", map[string]any{"plugin": "luckperms", "source": map[string]any{"version": "5.4.145"},
		"selector": map[string]any{"servers": []string{"paper002"}}})
	assert.Contains(t, planStep(p, "paper002").Changes[0].Summary, "→ 5.4.145")

	// plugin-install by name through the registry
	p = plan(t, f.Env, "plugin-install", map[string]any{"plugin": "luckperms", "selector": map[string]any{"servers": []string{"paper005"}}})
	assert.Contains(t, planStep(p, "paper005").Changes[0].Summary, "install LuckPerms")
}

// TestBeaconLabsPluginsResolveToTheirGitHubReleases: every BeaconLabs plugin with jars in its GitHub releases is
// known for the software it runs on, and the asset pattern matches the release asset names (as of v1.9.0 / 1.6.4).
func TestBeaconLabsPluginsResolveToTheirGitHubReleases(t *testing.T) {
	db := networktest.NewDB(t)
	cases := []struct {
		id, name, software, repo, asset string
	}{
		{"beaconlabscore", "BeaconLabsCore", network.SoftwarePaper, "TheBeaconCrafter/BeaconLabsCore", "BeaconLabsCore-1.3.1.jar"},
		{"beaconlabsvelocitylink", "BeaconLabsVelocityLink", network.SoftwarePaper, "TheBeaconCrafter/BeaconLabsVelocityLink", "BeaconLabsVelocityLink-1.1.3.jar"},
		{"beaconlabslobby", "BeaconLabsLobby", network.SoftwarePaper, "TheBeaconCrafter/BeaconLabsLobby", "BeaconLabsLobby-1.6.4.jar"},
		{"beaconlabsminigames", "BeaconLabsMinigames", network.SoftwarePurpur, "TheBeaconCrafter/BeaconLabsMinigames", "BeaconLabsMinigames-1.1.5.jar"},
		{"beaconlabsvelocity", "BeaconLabsVelocity", network.SoftwareVelocity, "TheBeaconCrafter/BeaconLabsVelocity", "beaconlabsvelocity-1.9.0.jar"},
		{"pufferlinkv", "PufferLinkV", network.SoftwareVelocity, "TheBeaconCrafter/PufferLinkV", "PufferLinkV-1.1.2.jar"},
		{"viaserverconfig", "ViaServerConfig", network.SoftwareVelocity, "TheBeaconCrafter/ViaServerConfig", "viaserverconfig-1.0.jar"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := network.ResolvePlugin(db, network.PluginIdent{ID: c.id, Name: c.name, Software: c.software})
			require.NoError(t, err)
			require.NotNil(t, res.Source)
			assert.Equal(t, network.ResolvedKnown, res.By)
			assert.Equal(t, "github", res.Source.Source)
			assert.Equal(t, c.repo, res.Source.ID)
			assert.Regexp(t, res.Source.Asset, c.asset)
		})
	}
	// the Paper plugins are not offered for a proxy, the proxy plugins not for Paper
	res, err := network.ResolvePlugin(db, network.PluginIdent{ID: "beaconlabslobby", Software: network.SoftwareVelocity})
	require.NoError(t, err)
	assert.Nil(t, res.Source)
	res, err = network.ResolvePlugin(db, network.PluginIdent{ID: "pufferlinkv", Software: network.SoftwarePaper})
	require.NoError(t, err)
	assert.Nil(t, res.Source)
}

// TestListPluginUpdatesReportsUncheckedServers: a server whose detection failed (its daemon was starting) is
// listed as unchecked instead of counting as a server without updates.
func TestListPluginUpdatesReportsUncheckedServers(t *testing.T) {
	env := networktest.NewEnv(t)
	inv := &network.Inventory{
		Members: []network.MemberView{{ServerID: "lobby001", Name: "Lobby", Software: network.SoftwareUnknown}, {ServerID: "surv0001", Name: "Survival", Software: network.SoftwarePaper}},
		Detections: map[string]*network.Detection{
			"lobby001": {Software: network.SoftwareUnknown, Error: "reading the server definition: file not found"},
			"surv0001": {Software: network.SoftwarePaper},
		},
	}
	out, err := network.ListPluginUpdates(context.Background(), env.Env, inv, network.PluginUpdatesOptions{})
	require.NoError(t, err)
	assert.Empty(t, out.Items)
	assert.Equal(t, []network.UncheckedServer{{ServerID: "lobby001", Server: "Lobby", Message: "reading the server definition: file not found"}}, out.Unchecked)

	// a server filter applies to them too
	out, err = network.ListPluginUpdates(context.Background(), env.Env, inv, network.PluginUpdatesOptions{Servers: []string{"surv0001"}})
	require.NoError(t, err)
	assert.Empty(t, out.Unchecked)
	assert.NotNil(t, out.Unchecked, "an empty list, not null")
}

// TestCommunityPluginsResolve: the plugins of the user's network resolve to their download source on the
// software they run, and the ASP plugin only on ASP.
func TestCommunityPluginsResolve(t *testing.T) {
	db := networktest.NewDB(t)
	cases := []struct {
		id, name, software, source, project string
		prerelease                          bool
	}{
		{"fancyholograms", "FancyHolograms", network.SoftwareASP, "modrinth", "fancyholograms", true},
		{"fancynpcs", "FancyNpcs", network.SoftwarePaper, "modrinth", "fancynpcs", true},
		{"multiverse-core", "Multiverse-Core", network.SoftwarePurpur, "modrinth", "multiverse-core", false},
		{"ambassador", "Ambassador", network.SoftwareVelocity, "modrinth", "ambassador", false},
		{"signedvelocity", "SignedVelocity", network.SoftwareVelocity, "modrinth", "signedvelocity", false},
		{"axiompaper", "AxiomPaper", network.SoftwarePaper, "modrinth", "axiom-paper-plugin", false},
		{"basichomes", "BasicHomes", network.SoftwarePaper, "modrinth", "basichomes", false},
		{"voicechat", "voicechat", network.SoftwarePaper, "modrinth", "simple-voice-chat", false},
		{"voidworld", "VoidWorld", network.SoftwareASP, "modrinth", "voidworld", false},
		{"velocity-scoreboard-api", "VelocityScoreboardAPI", network.SoftwareVelocity, "modrinth", "velocityscoreboardapi", false},
		{"xclaim", "XClaim", network.SoftwarePaper, "hangar", "XClaim", false},
		{"aspaperplugin", "ASPaperPlugin", network.SoftwareASP, "infernalsuite", "asp", false},
		{"luckperms", "LuckPerms", network.SoftwareASP, "modrinth", "luckperms", false},
		{"tab", "TAB", network.SoftwareVelocity, "modrinth", "tab-was-taken", false},
		{"tab-bridge", "TAB-Bridge", network.SoftwareASP, "github", "NEZNAMY/TAB-Bridge", false},
		{"fastasyncworldedit", "FastAsyncWorldEdit", network.SoftwareASP, "modrinth", "fastasyncworldedit", false},
		{"viarewind", "ViaRewind", network.SoftwareVelocity, "modrinth", "viarewind", false},
		{"placeholderapi", "PlaceholderAPI", network.SoftwareASP, "modrinth", "placeholderapi", false},
	}
	for _, c := range cases {
		t.Run(c.name+" on "+c.software, func(t *testing.T) {
			res, err := network.ResolvePlugin(db, network.PluginIdent{ID: c.id, Name: c.name, Software: c.software})
			require.NoError(t, err)
			require.NotNil(t, res.Source)
			assert.Equal(t, network.ResolvedKnown, res.By)
			assert.Equal(t, c.source, res.Source.Source)
			assert.Equal(t, c.project, res.Source.ID)
			assert.Equal(t, c.prerelease, res.Source.Prerelease)
		})
	}
	res, err := network.ResolvePlugin(db, network.PluginIdent{ID: "aspaperplugin", Software: network.SoftwarePaper})
	require.NoError(t, err)
	assert.Nil(t, res.Source, "the ASP plugin is not offered for Paper")
	res, err = network.ResolvePlugin(db, network.PluginIdent{ID: "ambassador", Software: network.SoftwarePaper})
	require.NoError(t, err)
	assert.Nil(t, res.Source, "a proxy plugin is not offered for Paper")
}

// TestPrereleaseSourcesTakeBetaBuilds: a source marked prerelease (FancyHolograms only publishes betas) gets beta
// builds, never alpha ones; other sources keep to releases.
func TestPrereleaseSourcesTakeBetaBuilds(t *testing.T) {
	network.InvalidateDetection()
	env := networktest.NewEnv(t)
	addServer(env, "paper001", "Paper", nodeNA, 25600, "minecraft-java", nil)
	env.Files.PutBytes("paper001", "server.jar", networktest.PaperJar("paper", "26.3"))
	env.Files.PutBytes("paper001", "plugins/FancyHolograms-2.11.0.jar", networktest.BukkitPlugin("FancyHolograms", "2.11.0"))
	env.Files.PutBytes("paper001", "plugins/voicechat-bukkit-2.6.21.jar", networktest.BukkitPlugin("voicechat", "2.6.21"))
	cs := networktest.NewCatalogServer(t, map[string][]byte{
		"/v2/project/fancyholograms/version": []byte("[" + modrinthVersion("3.0.0-SNAPSHOT.96", "alpha", "fh3.jar", "2026-12-10T00:00:00Z", "26.3") + "," +
			modrinthVersion("2.12.0+200", "beta", "fh2.jar", "2026-12-01T00:00:00Z", "26.3") + "]"),
		"/v2/project/simple-voice-chat/version": []byte("[" + modrinthVersion("bukkit-2.6.28", "beta", "vc28.jar", "2026-12-10T00:00:00Z", "26.3") + "," +
			modrinthVersion("bukkit-2.6.25", "release", "vc25.jar", "2026-11-01T00:00:00Z", "26.3") + "]"),
	})
	catalog := network.NewCatalog(network.CatalogURLs{Modrinth: cs.URL})
	prev := network.CatalogFor
	network.CatalogFor = func(*network.Env) *network.Catalog { return catalog }
	t.Cleanup(func() { network.CatalogFor = prev })

	inv, err := network.BuildServerInventory(context.Background(), env.Env, "paper001")
	require.NoError(t, err)
	out, err := network.ListPluginUpdates(context.Background(), env.Env, inv, network.PluginUpdatesOptions{})
	require.NoError(t, err)
	byID := map[string]network.PluginUpdateInfo{}
	for _, it := range out.Items {
		byID[it.Plugin] = it
	}
	fh := byID["fancyholograms"]
	assert.Equal(t, network.UpdateAvailable, fh.Status, fh.Message)
	require.NotNil(t, fh.Target)
	assert.Equal(t, "2.12.0+200", fh.Target.Version, "the beta, not the alpha")
	vc := byID["voicechat"]
	assert.Equal(t, network.UpdateAvailable, vc.Status, vc.Message)
	require.NotNil(t, vc.Target)
	assert.Equal(t, "2.6.25", vc.Target.Number, "the release, not the beta")

	ctx := context.Background()
	v, err := catalog.ResolvePluginVersion(ctx, "modrinth", "simple-voice-chat", "latest", network.PluginQuery{Platform: "paper", MC: "26.3"})
	require.NoError(t, err)
	assert.Equal(t, "bukkit-2.6.25", v.Version, "latest is the newest release")
	v, err = catalog.ResolvePluginVersion(ctx, "modrinth", "fancyholograms", "latest", network.PluginQuery{Platform: "paper", MC: "26.3", Prerelease: true})
	require.NoError(t, err)
	assert.Equal(t, "2.12.0+200", v.Version)
	v, err = catalog.ResolvePluginVersion(ctx, "modrinth", "fancyholograms", "latest", network.PluginQuery{Platform: "paper", MC: "26.3"})
	require.NoError(t, err)
	assert.Equal(t, "3.0.0-SNAPSHOT.96", v.Version, "a project without releases still resolves to its newest build")
}
