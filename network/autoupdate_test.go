package network_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// modrinthVersion is one entry of a recorded Modrinth version list.
func modrinthVersion(number, channel, file, published string, games ...string) string {
	g, _ := json.Marshal(games)
	return fmt.Sprintf(`{"id":"%s","project_id":"p","name":"%s","version_number":"%s","version_type":"%s","game_versions":%s,"loaders":["paper","velocity"],`+
		`"date_published":"%s","files":[{"url":"BASE/dl/%s","filename":"%s","primary":true,"hashes":{}}]}`, number, number, number, channel, g, published, file, file)
}

type autoUpdateFixture struct {
	*networktest.Env
	cs        *networktest.CatalogServer
	backend   uint
	proxyBP   uint
	pinned    uint
	runner    *network.Runner
	autoStore *network.ArtifactStore
}

// newAutoUpdateFixture is a network with servers spun up from blueprints that track LuckPerms:
//
//	paper001  Paper 1.21.4, running, LuckPerms 5.4.100 in plugins/ (update folder "updates" in bukkit.yml)
//	paper002  Paper 1.21.4, stopped, LuckPerms 5.4.100
//	paper003  Paper 1.21.4, stopped, LuckPerms 4.9.0 (only a major update would be newer)
//	paper004  Paper 1.20.1, stopped: no release for its Minecraft version
//	paper005  Paper 1.21.4, stopped, LuckPerms removed by the admin
//	paper006  Paper 1.21.4, stopped, not from a blueprint
//	paper007  Paper 1.21.4, stopped, excluded from the network screen
//	paper008  Paper 1.21.4, stopped, from a blueprint whose plugin is pinned (not tracked)
//	velo0001  Velocity, running, LuckPerms 5.4.100: no update folder, so the update stays pending
//	velo0002  Velocity, stopped: replaced at once
func newAutoUpdateFixture(t *testing.T) *autoUpdateFixture {
	t.Helper()
	network.InvalidateDetection()
	env := networktest.NewEnv(t)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	env.Now = func() time.Time { return now }
	f := &autoUpdateFixture{Env: env}

	paper := func(id, mc string, running bool, plugins map[string][]byte) {
		addServer(env, id, id, nodeNA, 25600, "minecraft-java", nil)
		env.Files.PutBytes(id, "server.jar", networktest.PaperJar("paper", mc))
		for file, data := range plugins {
			env.Files.PutBytes(id, file, data)
		}
		env.Servers.SetRunning(id, running, 0)
	}
	velocity := func(id string, running bool) {
		addServer(env, id, id, nodeNA, 25565, "minecraft-java", nil)
		env.Files.PutBytes(id, "velocity.jar", networktest.VelocityJar("3.4.0-SNAPSHOT", "500"))
		env.Servers.Def(id).Execution.Command = "java -jar velocity.jar"
		env.Files.Put(id, "velocity.toml", "[servers]\ntry = []\n")
		env.Files.PutBytes(id, "plugins/LuckPerms-Velocity-5.4.100.jar", networktest.VelocityPlugin("luckperms", "LuckPerms", "5.4.100"))
		env.Servers.SetRunning(id, running, 0)
	}
	lp := func(v string) map[string][]byte {
		return map[string][]byte{"plugins/LuckPerms-" + v + ".jar": networktest.BukkitPlugin("LuckPerms", v)}
	}
	paper("paper001", "1.21.4", true, lp("5.4.100"))
	env.Files.Put("paper001", "bukkit.yml", "settings:\n  allow-end: true\n  update-folder: updates\n")
	paper("paper002", "1.21.4", false, lp("5.4.100"))
	paper("paper003", "1.21.4", false, lp("4.9.0"))
	paper("paper004", "1.20.1", false, lp("5.4.100"))
	paper("paper005", "1.21.4", false, nil)
	paper("paper006", "1.21.4", false, lp("5.4.100"))
	paper("paper007", "1.21.4", false, lp("5.4.100"))
	paper("paper008", "1.21.4", false, lp("5.4.100"))
	velocity("velo0001", true)
	velocity("velo0002", false)

	yes := true
	save := func(name string, spec network.BlueprintSpec) uint {
		v := &network.BlueprintView{Name: name, Spec: spec}
		require.NoError(t, network.SaveBlueprint(env.DB, v))
		return v.ID
	}
	f.backend = save("backend", network.BlueprintSpec{Software: network.BlueprintSoftware{Type: "paper"},
		AutoUpdate: &network.BlueprintAutoUpdate{Enabled: true, Plugins: true},
		Plugins: []network.BlueprintPlugin{
			{Source: network.PluginSourceModrinth, ID: "luckperms", Name: "LuckPerms"},
			{Source: network.PluginSourceModrinth, ID: "other", Name: "Not tracked", AutoUpdate: new(bool)},
			{Source: network.PluginSourceArtifact, SHA256: strings.Repeat("c", 64), Name: "Private"},
		}})
	f.proxyBP = save("proxy", network.BlueprintSpec{Software: network.BlueprintSoftware{Type: "velocity"},
		AutoUpdate: &network.BlueprintAutoUpdate{Enabled: true},
		Plugins:    []network.BlueprintPlugin{{Source: network.PluginSourceModrinth, ID: "luckperms-velocity", Name: "LuckPerms", AutoUpdate: &yes}}})
	f.pinned = save("pinned", network.BlueprintSpec{Software: network.BlueprintSoftware{Type: "paper"},
		AutoUpdate: &network.BlueprintAutoUpdate{Enabled: true, Plugins: true},
		Plugins:    []network.BlueprintPlugin{{Source: network.PluginSourceModrinth, ID: "luckperms", Version: "5.4.100"}}})
	member := func(id string, bp uint, excluded bool) {
		require.NoError(t, env.DB.Create(&models.NetworkMember{ServerID: id, BlueprintID: &bp, CreatedByNetwork: true, Excluded: excluded}).Error)
	}
	for _, id := range []string{"paper001", "paper002", "paper003", "paper004", "paper005"} {
		member(id, f.backend, false)
	}
	member("paper007", f.backend, true)
	member("paper008", f.pinned, false)
	member("velo0001", f.proxyBP, false)
	member("velo0002", f.proxyBP, false)

	f.cs = networktest.NewCatalogServer(t, map[string][]byte{
		"/v2/project/luckperms/version": []byte("[" + strings.Join([]string{
			modrinthVersion("6.0.0", "release", "lp-6.0.0.jar", "2026-12-12T00:00:00Z", "1.21.4"),
			modrinthVersion("5.4.150", "beta", "lp-5.4.150.jar", "2026-12-11T00:00:00Z", "1.21.4"),
			modrinthVersion("5.4.146", "release", "lp-5.4.146.jar", "2026-12-10T00:00:00Z", "1.21.5"),
			modrinthVersion("5.4.145", "release", "lp-5.4.145.jar", "2026-12-09T00:00:00Z", "1.21.4", "1.21.3"),
			modrinthVersion("5.4.100", "release", "lp-5.4.100.jar", "2026-11-01T00:00:00Z", "1.21.4"),
		}, ",") + "]"),
		"/v2/project/luckperms-velocity/version": []byte("[" + modrinthVersion("5.4.145", "release", "lpv-5.4.145.jar", "2026-12-09T00:00:00Z", "1.21.4") + "]"),
		"/dl/lp-6.0.0.jar":                       networktest.BukkitPlugin("LuckPerms", "6.0.0"),
		"/dl/lp-5.4.150.jar":                     networktest.BukkitPlugin("LuckPerms", "5.4.150"),
		"/dl/lp-5.4.146.jar":                     networktest.BukkitPlugin("LuckPerms", "5.4.146"),
		"/dl/lp-5.4.145.jar":                     networktest.BukkitPlugin("LuckPerms", "5.4.145"),
		"/dl/lp-5.4.100.jar":                     networktest.BukkitPlugin("LuckPerms", "5.4.100"),
		"/dl/lpv-5.4.145.jar":                    networktest.VelocityPlugin("luckperms", "LuckPerms", "5.4.145"),
	})
	catalog := network.NewCatalog(network.CatalogURLs{Modrinth: f.cs.URL})
	f.autoStore = &network.ArtifactStore{DB: env.DB, Dir: t.TempDir(), MaxBytes: 64 << 20}
	prevA, prevC := network.ArtifactsFor, network.CatalogFor
	network.ArtifactsFor = func(*network.Env) *network.ArtifactStore { return f.autoStore }
	network.CatalogFor = func(*network.Env) *network.Catalog { return catalog }
	f.runner = network.NewRunner(env.Env, func() int { return 2 })
	t.Cleanup(func() {
		f.runner.Stop()
		network.ArtifactsFor, network.CatalogFor = prevA, prevC
		network.InvalidateDetection()
	})
	return f
}

func itemsOf(t *testing.T, step network.PlanStep) []network.AutoUpdateItem {
	t.Helper()
	raw, _ := json.Marshal(step.Data["items"])
	var items []network.AutoUpdateItem
	require.NoError(t, json.Unmarshal(raw, &items))
	return items
}

func TestAutoUpdatePlan(t *testing.T) {
	f := newAutoUpdateFixture(t)
	p := plan(t, f.Env, network.ActionPluginAutoUpdate, map[string]any{})

	var ids []string
	for _, s := range p.Steps {
		ids = append(ids, s.ServerID)
	}
	assert.Equal(t, []string{"paper001", "paper002", "paper003", "paper004", "paper005", "velo0001", "velo0002"}, ids,
		"only servers from a blueprint with tracked plugins; not excluded, not unlinked, not pinned")

	one := func(id string) network.AutoUpdateItem {
		items := itemsOf(t, planStep(p, id))
		require.Len(t, items, 1, "only LuckPerms is tracked on %s", id)
		return items[0]
	}

	// running Paper: newest 5.x release for 1.21.4 (not the beta, not the 1.21.5-only build, not 6.0.0), under its own name
	it := one("paper001")
	assert.Equal(t, network.AutoUpdateUpdate, it.Status)
	assert.Equal(t, network.AutoUpdateModeFolder, it.Mode)
	assert.Equal(t, "5.4.100", it.From)
	assert.Equal(t, "5.4.145", it.To)
	assert.Equal(t, "plugins/LuckPerms-5.4.145.jar", it.Target, "the new version in the file name, not the update folder")
	assert.Contains(t, it.Message, "6.0.0 is a major update")
	assert.False(t, planStep(p, "paper001").Skip)
	assert.Contains(t, planStep(p, "paper001").Changes[0].Summary, "applied at the next restart")

	it = one("paper002")
	assert.Equal(t, network.AutoUpdateUpdate, it.Status)
	assert.Equal(t, network.AutoUpdateModeReplace, it.Mode)
	assert.Equal(t, "plugins/LuckPerms-5.4.145.jar", it.Target)
	assert.Equal(t, "plugins/update", it.UpdateFolder, "default update folder")

	it = one("paper003")
	assert.Equal(t, network.AutoUpdateHeld, it.Status, "4.x has no newer 4.x release, 6.0.0 is a major update")
	assert.True(t, planStep(p, "paper003").Skip)

	it = one("paper004")
	assert.Equal(t, network.AutoUpdateNone, it.Status, "no release lists Minecraft 1.20.1")

	it = one("paper005")
	assert.Equal(t, network.AutoUpdateNotInstalled, it.Status)

	it = one("velo0001")
	assert.Equal(t, network.AutoUpdatePending, it.Status, "a running proxy has no update folder")
	assert.Equal(t, "5.4.145", it.To)
	assert.True(t, planStep(p, "velo0001").Skip)

	it = one("velo0002")
	assert.Equal(t, network.AutoUpdateUpdate, it.Status)
	assert.Equal(t, network.AutoUpdateModeReplace, it.Mode)

	summary := network.AutoUpdateSummary(p)
	assert.Equal(t, "automatic plugin update: 3 update(s) on 3 server(s), 1 pending until stopped, 1 held (major version)", summary)

	// selectors and blueprint filters
	p = plan(t, f.Env, network.ActionPluginAutoUpdate, map[string]any{"blueprint": "proxy"})
	assert.Len(t, p.Steps, 2)
	p = plan(t, f.Env, network.ActionPluginAutoUpdate, map[string]any{"selector": map[string]any{"servers": []string{"paper002"}}})
	assert.Len(t, p.Steps, 1)
	_, err := network.PlanFor(context.Background(), f.Env.Env, network.ActionPluginAutoUpdate, json.RawMessage(`{"selector":{"servers":["paper006"]}}`))
	require.Error(t, err, "a server not from a tracking blueprint")
	_, err = network.PlanFor(context.Background(), f.Env.Env, network.ActionPluginAutoUpdate, json.RawMessage(`{"selector":{"servers":["paper007"]}}`))
	require.Error(t, err, "excluded servers are unknown")
}

func TestAutoUpdateRunAndRollback(t *testing.T) {
	f := newAutoUpdateFixture(t)
	ctx := context.Background()
	job, err := network.RunAutoUpdate(ctx, f.runner)
	require.NoError(t, err)
	require.NotZero(t, job)
	f.runner.Wait()
	v, err := f.runner.View(job, true)
	require.NoError(t, err)
	assert.Equal(t, network.ActionPluginAutoUpdate, v.Action)
	assert.Equal(t, uint(0), v.CreatedBy, "automatic")
	assert.Contains(t, v.Summary, "automatic plugin update: 3 update(s)")
	assert.Equal(t, network.StatusSuccess, v.Status, "%+v", v.Steps)

	// running Paper: the new jar under its new name, the old one moved away; applied at the next restart
	updated, ok := f.Files.Get("paper001", "plugins/LuckPerms-5.4.145.jar")
	require.True(t, ok)
	assert.Equal(t, string(networktest.BukkitPlugin("LuckPerms", "5.4.145")), updated)
	_, ok = f.Files.Get("paper001", "plugins/LuckPerms-5.4.100.jar")
	assert.False(t, ok, "the old jar is not left next to the new one")
	_, ok = f.Files.Get("paper001", "plugins/updates/LuckPerms-5.4.100.jar")
	assert.False(t, ok, "nothing is staged under the old name")
	assert.NotContains(t, f.Servers.PowerLog, "paper001:stop", "never stopped")
	assert.Len(t, backupsOf(f.Env, "paper001", "plugins/LuckPerms-5.4.100.jar"), 1, "the current jar is kept for rollback")
	assert.Contains(t, stepFor(v, "paper001").Log, "applied at the next restart")

	// stopped Paper: replaced
	_, ok = f.Files.Get("paper002", "plugins/LuckPerms-5.4.100.jar")
	assert.False(t, ok)
	_, ok = f.Files.Get("paper002", "plugins/LuckPerms-5.4.145.jar")
	assert.True(t, ok)
	// stopped proxy: replaced; running proxy untouched
	_, ok = f.Files.Get("velo0002", "plugins/LuckPerms-5.4.145.jar")
	assert.True(t, ok)
	_, ok = f.Files.Get("velo0001", "plugins/LuckPerms-Velocity-5.4.100.jar")
	assert.True(t, ok)
	assert.Empty(t, f.Servers.PowerLog, "auto-update never changes the power state")

	// the next check sees the replaced jars
	network.InvalidateDetection()
	p := plan(t, f.Env, network.ActionPluginAutoUpdate, map[string]any{})
	assert.Equal(t, network.AutoUpdateHeld, itemsOf(t, planStep(p, "paper001"))[0].Status, "on the newest 5.x")
	assert.Equal(t, network.AutoUpdateHeld, itemsOf(t, planStep(p, "paper002"))[0].Status, "on the newest 5.x; 6.0.0 is reported")
	assert.True(t, planStep(p, "paper002").Skip)
	assert.Equal(t, network.AutoUpdateCurrent, itemsOf(t, planStep(p, "velo0002"))[0].Status)

	st, err := network.AutoUpdateStatusOf(f.runner, f.Now())
	require.NoError(t, err)
	require.NotNil(t, st.LastJob)
	assert.Equal(t, job, st.LastJob.ID)
	assert.Len(t, st.Servers, 7)
	var pending []string
	for _, it := range st.Pending {
		pending = append(pending, it.ServerID+":"+it.Status)
	}
	assert.ElementsMatch(t, []string{"paper003:held", "velo0001:pending"}, pending)
	require.Len(t, st.Blueprints, 3)
	assert.Equal(t, "backend", st.Blueprints[0].Name)
	assert.Equal(t, []string{"paper001", "paper002", "paper003", "paper004", "paper005"}, st.Blueprints[0].Servers, "excluded servers are left out")
	assert.True(t, st.Blueprints[0].Plugins[0].Tracked)
	assert.False(t, st.Blueprints[0].Plugins[1].Tracked)
	assert.Equal(t, "pinned", st.Blueprints[1].Name)
	assert.False(t, st.Blueprints[1].Plugins[0].Tracked, "pinned plugins are not tracked by default")

	// rollback restores the previous jars
	_, err = f.runner.Rollback(ctx, job, nil)
	require.NoError(t, err)
	_, ok = f.Files.Get("paper001", "plugins/LuckPerms-5.4.145.jar")
	assert.False(t, ok, "the new jar is removed")
	old, _ := f.Files.Get("paper001", "plugins/LuckPerms-5.4.100.jar")
	assert.Equal(t, string(networktest.BukkitPlugin("LuckPerms", "5.4.100")), old)
	_, ok = f.Files.Get("paper002", "plugins/LuckPerms-5.4.100.jar")
	assert.True(t, ok)
	_, ok = f.Files.Get("paper002", "plugins/LuckPerms-5.4.145.jar")
	assert.False(t, ok)
}

func TestAutoUpdateClearsJarStagedByOlderFugu(t *testing.T) {
	f := newAutoUpdateFixture(t)
	ctx := context.Background()
	// an older Fugu staged a jar under the installed name; once that jar is renamed Bukkit would never apply it
	f.Files.Put("paper001", "plugins/updates/LuckPerms-5.4.100.jar", string(networktest.BukkitPlugin("LuckPerms", "5.4.120")))
	raw := json.RawMessage(`{"selector":{"servers":["paper001"]}}`)
	job, err := f.runner.Start(ctx, network.ActionPluginAutoUpdate, raw, "", 1, "")
	require.NoError(t, err)
	f.runner.Wait()
	_, ok := f.Files.Get("paper001", "plugins/updates/LuckPerms-5.4.100.jar")
	assert.False(t, ok, "the stale staged jar is moved away")
	_, ok = f.Files.Get("paper001", "plugins/LuckPerms-5.4.145.jar")
	assert.True(t, ok)

	_, err = f.runner.Rollback(ctx, job.ID, nil)
	require.NoError(t, err)
	staged, ok := f.Files.Get("paper001", "plugins/updates/LuckPerms-5.4.100.jar")
	assert.True(t, ok, "rollback puts the staged jar back")
	assert.Equal(t, string(networktest.BukkitPlugin("LuckPerms", "5.4.120")), staged)
	old, _ := f.Files.Get("paper001", "plugins/LuckPerms-5.4.100.jar")
	assert.Equal(t, string(networktest.BukkitPlugin("LuckPerms", "5.4.100")), old)
}

func TestAutoUpdatePlanFromOlderFugu(t *testing.T) {
	f := newAutoUpdateFixture(t)
	ctx := context.Background()
	raw := json.RawMessage(`{"selector":{"servers":["paper001"]}}`)
	p, err := network.PlanFor(ctx, f.Env.Env, network.ActionPluginAutoUpdate, raw)
	require.NoError(t, err)
	// a plan saved before the update folder was dropped still targets it
	items := itemsOf(t, planStep(p, "paper001"))
	items[0].Target = "plugins/updates/LuckPerms-5.4.100.jar"
	for i := range p.Steps {
		if p.Steps[i].ServerID == "paper001" {
			p.Steps[i].Data["items"] = items
		}
	}
	_, err = f.runner.StartPlan(p, raw, 0, "")
	require.NoError(t, err)
	f.runner.Wait()
	_, ok := f.Files.Get("paper001", "plugins/updates/LuckPerms-5.4.100.jar")
	assert.False(t, ok, "never written into the update folder")
	_, ok = f.Files.Get("paper001", "plugins/LuckPerms-5.4.145.jar")
	assert.True(t, ok, "written next to the installed jar under the new name")
}

func TestAutoUpdateServerStartedAfterPlan(t *testing.T) {
	f := newAutoUpdateFixture(t)
	ctx := context.Background()
	raw := json.RawMessage(`{"selector":{"servers":["paper002","velo0002"]}}`)
	p, err := network.PlanFor(ctx, f.Env.Env, network.ActionPluginAutoUpdate, raw)
	require.NoError(t, err)
	f.Servers.SetRunning("paper002", true, 0)
	f.Servers.SetRunning("velo0002", true, 0)
	job, err := f.runner.StartPlan(p, raw, 0, "")
	require.NoError(t, err)
	f.runner.Wait()
	v, _ := f.runner.View(job.ID, true)
	assert.Equal(t, network.StatusSuccess, v.Status)
	_, ok := f.Files.Get("paper002", "plugins/LuckPerms-5.4.145.jar")
	assert.True(t, ok, "Paper is still updated, applied at the next restart")
	_, ok = f.Files.Get("paper002", "plugins/update/LuckPerms-5.4.100.jar")
	assert.False(t, ok, "not staged under the old name")
	_, ok = f.Files.Get("velo0002", "plugins/LuckPerms-Velocity-5.4.100.jar")
	assert.True(t, ok, "the proxy is left alone")
	assert.Contains(t, stepFor(v, "velo0002").Log, "stays pending")
}

func TestAutoUpdateTicker(t *testing.T) {
	f := newAutoUpdateFixture(t)
	ctx := context.Background()
	now := f.Now()
	f.Env.Now = func() time.Time { return now }
	tk := network.NewTicker(f.runner, func() bool { return true })
	tk.AutoUpdateEvery = func() time.Duration { return 24 * time.Hour }

	first, err := tk.AutoUpdateTick(ctx)
	require.NoError(t, err)
	require.NotZero(t, first, "first tick runs (no previous check)")
	f.runner.Wait()
	again, err := tk.AutoUpdateTick(ctx)
	require.NoError(t, err)
	assert.Zero(t, again, "not due again within the interval")

	// the job's time counts after a panel restart too: move the clock past the job, not past the interval
	now = now.Add(23 * time.Hour)
	assert.False(t, tk.AutoUpdateDue())
	now = now.Add(2 * time.Hour)
	var job models.NetworkJob
	require.NoError(t, f.DB.First(&job, first).Error)
	require.NoError(t, f.DB.Model(&job).Update("created_at", now.Add(-25*time.Hour)).Error)
	assert.True(t, tk.AutoUpdateDue())

	tk.AutoUpdateEvery = func() time.Duration { return 0 }
	assert.False(t, tk.AutoUpdateDue(), "0 hours switches it off")
	tk.AutoUpdateEvery = func() time.Duration { return time.Hour }
	tk.Enabled = func() bool { return false }
	assert.False(t, tk.AutoUpdateDue(), "not while the network screen is off")
}

func TestAutoUpdateNothingConfigured(t *testing.T) {
	env := networkFixture(t)
	r := network.NewRunner(env.Env, func() int { return 1 })
	t.Cleanup(r.Stop)
	job, err := network.RunAutoUpdate(context.Background(), r)
	require.NoError(t, err)
	assert.Zero(t, job)
	ok, err := network.AutoUpdateConfigured(env.DB)
	require.NoError(t, err)
	assert.False(t, ok)
	st, err := network.AutoUpdateStatusOf(r, env.Now())
	require.NoError(t, err)
	assert.Equal(t, config.NetworkPluginAutoUpdateHours.Value(), st.IntervalHours)
	assert.Nil(t, st.LastJob)
	assert.Empty(t, st.Blueprints)
	assert.NotNil(t, st.NextCheck)
}

func TestBlueprintAutoUpdateValidation(t *testing.T) {
	yes := true
	paper := network.BlueprintSoftware{Type: "paper"}
	cases := []struct {
		plugin network.BlueprintPlugin
		err    string
	}{
		{network.BlueprintPlugin{Source: network.PluginSourceModrinth, ID: "lp", AutoUpdate: &yes}, ""},
		{network.BlueprintPlugin{Source: network.PluginSourceGitHub, ID: "a/b", Version: "latest", AutoUpdate: &yes}, ""},
		{network.BlueprintPlugin{Source: network.PluginSourceURL, URL: "https://x/a.jar", AutoUpdate: &yes}, "catalog source"},
		{network.BlueprintPlugin{Source: network.PluginSourceModrinth, ID: "lp", Version: "5.4.1", AutoUpdate: &yes}, "newest version"},
		{network.BlueprintPlugin{Source: network.PluginSourceModrinth, ID: "lp", Version: "5.4.1", AutoUpdate: new(bool)}, ""},
	}
	for i, c := range cases {
		spec := network.BlueprintSpec{Software: paper, Plugins: []network.BlueprintPlugin{c.plugin}}
		err := spec.Validate()
		if c.err == "" {
			assert.NoError(t, err, i)
		} else {
			require.Error(t, err, i)
			assert.Contains(t, err.Error(), c.err, i)
		}
	}

	spec := network.BlueprintSpec{Software: paper, AutoUpdate: &network.BlueprintAutoUpdate{Plugins: true}, Plugins: []network.BlueprintPlugin{
		{Source: network.PluginSourceModrinth, ID: "lp"}}}
	assert.Empty(t, spec.TrackedPlugins(), "nothing is tracked until autoUpdate.enabled")
	spec.AutoUpdate.Enabled = true
	assert.Len(t, spec.TrackedPlugins(), 1)

	// the stored JSON of blueprints without autoUpdate does not change
	raw, _ := json.Marshal(network.BlueprintSpec{Software: paper, Plugins: []network.BlueprintPlugin{{Source: "modrinth", ID: "lp"}}})
	assert.NotContains(t, string(raw), "autoUpdate")
}
