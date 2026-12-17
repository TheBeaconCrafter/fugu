package network_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The plugin updates list, the auto-update plan and the plugin-update plan look plugins up in parallel; they must
// come out exactly as when every lookup runs after the other.

func shortBenchLatency(t *testing.T) {
	prevC, prevD := benchCatalogLatency, benchDaemonLatency
	benchCatalogLatency, benchDaemonLatency = 5*time.Millisecond, 0
	t.Cleanup(func() { benchCatalogLatency, benchDaemonLatency = prevC, prevD })
}

func withCatalogConcurrency(t *testing.T, n int) {
	prev := network.CatalogConcurrency
	network.CatalogConcurrency = n
	t.Cleanup(func() { network.CatalogConcurrency = prev })
}

func jsonOf(t *testing.T, v any) string {
	data, err := json.MarshalIndent(v, "", " ")
	require.NoError(t, err)
	return string(data)
}

func TestPluginUpdatesParallelMatchesSequential(t *testing.T) {
	shortBenchLatency(t)
	n := newBenchNet(t)
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	n.Env.Now = func() time.Time { return now }
	inv := n.inventory(t)
	list := func(concurrency int) (*network.PluginUpdates, int64, int64) {
		withCatalogConcurrency(t, concurrency)
		n.useCatalog(t, n.cat.catalog())
		n.cat.peak.Store(0)
		q0 := n.queries.Load()
		out, err := network.ListPluginUpdates(context.Background(), n.Env.Env, inv, network.PluginUpdatesOptions{Search: true})
		require.NoError(t, err)
		return out, n.queries.Load() - q0, n.cat.peak.Load()
	}
	seq, _, seqPeak := list(1)
	par, queries, peak := list(8)
	assert.EqualValues(t, 1, seqPeak)
	assert.Greater(t, peak, int64(1), "lookups run at the same time")
	assert.LessOrEqual(t, peak, int64(8))
	assert.LessOrEqual(t, queries, int64(2), "mappings and blueprints are read once, not per plugin")
	require.Len(t, par.Items, benchBackends*benchPluginsEach+2*benchProxyPlugins)
	assert.Equal(t, jsonOf(t, seq), jsonOf(t, par))
	// the unknown plugins were found by a search
	searched := 0
	for _, it := range par.Items {
		if it.By == network.ResolvedSearch {
			searched++
		}
	}
	assert.Greater(t, searched, 0)
}

func benchBlueprintMembers(t *testing.T, n *benchNet) {
	var plugins []network.BlueprintPlugin
	for p := 0; p < benchPluginPool; p++ {
		plugins = append(plugins, network.BlueprintPlugin{Source: network.PluginSourceModrinth, ID: strings.ToLower(benchPluginName(p)), Name: benchPluginName(p)})
	}
	bp := &network.BlueprintView{Name: "backend", Spec: network.BlueprintSpec{Software: network.BlueprintSoftware{Type: "paper"},
		AutoUpdate: &network.BlueprintAutoUpdate{Enabled: true, Plugins: true}, Plugins: plugins}}
	require.NoError(t, network.SaveBlueprint(n.DB, bp))
	for i := 0; i < benchBackends; i++ {
		require.NoError(t, n.DB.Create(&models.NetworkMember{ServerID: fmt.Sprintf("paper%03d", i), BlueprintID: &bp.ID, CreatedByNetwork: true}).Error)
	}
	// one backend runs and stages its updates in the update folder
	n.Env.Servers.SetRunning("paper001", true, 0)
	n.Env.Files.Put("paper001", "bukkit.yml", "settings:\n  update-folder: staged\n")
	store := &network.ArtifactStore{DB: n.DB, Dir: t.TempDir(), MaxBytes: 64 << 20}
	prev := network.ArtifactsFor
	network.ArtifactsFor = func(*network.Env) *network.ArtifactStore { return store }
	t.Cleanup(func() { network.ArtifactsFor = prev })
}

func TestPluginPlansParallelMatchSequential(t *testing.T) {
	shortBenchLatency(t)
	n := newBenchNet(t)
	benchBlueprintMembers(t, n)
	for _, tc := range []struct{ action, request string }{
		{network.ActionPluginAutoUpdate, `{}`},
		{network.ActionPluginUpdate, `{"all":true,"search":true}`},
		{network.ActionPluginUpdate, `{"plugins":["plugin001","Plugin009","plugin113"],"restart":"restart"}`},
	} {
		plan := func(concurrency int) string {
			withCatalogConcurrency(t, concurrency)
			n.useCatalog(t, n.cat.catalog())
			network.InvalidateDetection()
			p, err := network.PlanFor(context.Background(), n.Env.Env, tc.action, json.RawMessage(tc.request))
			require.NoError(t, err, tc.request)
			return jsonOf(t, p)
		}
		seq := plan(1)
		par := plan(8)
		assert.Equal(t, seq, par, "%s %s", tc.action, tc.request)
		assert.Contains(t, par, "Plugin001 2.0.0 → 2.1.0")
	}
}
