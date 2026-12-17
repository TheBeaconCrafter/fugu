package network_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"gorm.io/gorm"
)

// Benchmarks of the network screen's hot paths on a synthetic network the size of a real one: 2 Velocity proxies
// and 10 Paper backends on two Minecraft versions, 130 distinct plugins (40 per backend, 20 per proxy), most
// with a remembered source and some unknown (found by a catalog search). The catalog answers after
// benchCatalogLatency and every daemon call takes benchDaemonLatency, so the numbers show how many round trips
// a page costs rather than how fast the fakes are.

// benchCatalogLatency and benchDaemonLatency are variables so tests on the same network can shorten them.
var (
	benchCatalogLatency = 40 * time.Millisecond
	benchDaemonLatency  = 3 * time.Millisecond
)

const (
	benchBackends     = 10
	benchPluginsEach  = 40
	benchPluginPool   = 110
	benchProxyPlugins = 20
	benchUnknownEvery = 9 // every 9th plugin has no remembered source
)

// slowFiles adds a daemon round trip to every call of the fake files.
type slowFiles struct {
	network.Files
	calls atomic.Int64
}

func (f *slowFiles) wait() {
	f.calls.Add(1)
	time.Sleep(benchDaemonLatency)
}

func (f *slowFiles) ReadFile(ctx context.Context, id, p string, max int64) ([]byte, error) {
	f.wait()
	return f.Files.ReadFile(ctx, id, p, max)
}

func (f *slowFiles) List(ctx context.Context, id, dir string) ([]pufferpanel.FileDesc, error) {
	f.wait()
	return f.Files.List(ctx, id, dir)
}

func (f *slowFiles) Stat(ctx context.Context, id, p string) (*pufferpanel.FileDesc, error) {
	f.wait()
	return f.Files.Stat(ctx, id, p)
}

func (f *slowFiles) Open(ctx context.Context, id, p string) (io.ReadCloser, int64, error) {
	f.wait()
	return f.Files.Open(ctx, id, p)
}

// benchCatalog is a slow Modrinth/Hangar: every project has three releases, every search finds the plugin.
type benchCatalog struct {
	*httptest.Server
	requests atomic.Int64
	// running and peak count the requests answered at the same time
	running, peak atomic.Int64
}

func newBenchCatalog(tb testing.TB) *benchCatalog {
	c := &benchCatalog{}
	c.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.requests.Add(1)
		r0 := c.running.Add(1)
		defer c.running.Add(-1)
		for p := c.peak.Load(); r0 > p && !c.peak.CompareAndSwap(p, r0); p = c.peak.Load() {
		}
		time.Sleep(benchCatalogLatency)
		switch {
		case strings.HasPrefix(r.URL.Path, "/v2/project/") && strings.HasSuffix(r.URL.Path, "/version"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v2/project/"), "/version")
			var out []string
			for i, v := range []string{"2.1.0", "2.0.5", "1.9.0"} {
				out = append(out, fmt.Sprintf(`{"id":"%s-%d","project_id":"%s","name":"%s","version_number":"%s","version_type":"release",`+
					`"game_versions":["1.21.4","1.21.1"],"loaders":["paper","velocity"],"date_published":"2026-12-0%dT00:00:00Z",`+
					`"files":[{"url":"%s/dl/%s-%s.jar","filename":"%s-%s.jar","primary":true,"hashes":{}}]}`,
					id, i, id, v, v, 9-i, c.URL, id, v, id, v))
			}
			_, _ = w.Write([]byte("[" + strings.Join(out, ",") + "]"))
		case strings.HasPrefix(r.URL.Path, "/dl/"):
			// /dl/<id>-<version>.jar
			name, version, _ := strings.Cut(strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/dl/"), ".jar"), "-")
			_, _ = w.Write(networktest.BukkitPlugin("P"+strings.TrimPrefix(name, "p"), version))
		case r.URL.Path == "/v2/search":
			q := r.URL.Query().Get("query")
			_, _ = fmt.Fprintf(w, `{"hits":[{"project_id":"%s","slug":"%s","title":"%s","author":"someone","downloads":50}]}`,
				strings.ToLower(q), strings.ToLower(q), q)
		case r.URL.Path == "/api/v1/projects":
			_, _ = w.Write([]byte(`{"result":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	tb.Cleanup(c.Close)
	return c
}

func (c *benchCatalog) catalog() *network.Catalog {
	return network.NewCatalog(network.CatalogURLs{Modrinth: c.URL, Hangar: c.URL, GitHub: c.URL})
}

// countQueries counts the database queries made through db.
func countQueries(db *gorm.DB) *atomic.Int64 {
	n := &atomic.Int64{}
	count := func(*gorm.DB) { n.Add(1) }
	_ = db.Callback().Query().After("gorm:query").Register("bench:count", count)
	_ = db.Callback().Create().After("gorm:create").Register("bench:count", count)
	_ = db.Callback().Raw().After("gorm:raw").Register("bench:count", count)
	return n
}

type benchNet struct {
	*networktest.Env
	files   *slowFiles
	cat     *benchCatalog
	queries *atomic.Int64
}

func benchPluginName(i int) string { return fmt.Sprintf("Plugin%03d", i) }

// newBenchNet builds the synthetic network. The catalog and the daemon calls are slow from the start.
func newBenchNet(tb testing.TB) *benchNet {
	tb.Helper()
	network.InvalidateDetection()
	network.ResetInventoryCache()
	tb.Cleanup(network.ResetInventoryCache)
	env := networktest.NewEnv(tb)
	n := &benchNet{Env: env, files: &slowFiles{Files: env.Files}, cat: newBenchCatalog(tb)}
	env.Env.Files = n.files
	for i := 0; i < benchBackends; i++ {
		id := fmt.Sprintf("paper%03d", i)
		mc := "1.21.4"
		if i%2 == 1 {
			mc = "1.21.1"
		}
		addServer(env, id, id, nodeNA, uint16(25600+i), "minecraft-java", nil)
		env.Files.PutBytes(id, "server.jar", networktest.PaperJar("paper", mc))
		for j := 0; j < benchPluginsEach; j++ {
			p := (i*7 + j) % benchPluginPool
			env.Files.PutBytes(id, "plugins/"+benchPluginName(p)+".jar", networktest.BukkitPlugin(benchPluginName(p), "2.0.0"))
		}
	}
	for i := 0; i < 2; i++ {
		id := fmt.Sprintf("velo%04d", i)
		addServer(env, id, id, nodeNA, uint16(25565+i), "minecraft-java", nil)
		env.Files.PutBytes(id, "velocity.jar", networktest.VelocityJar("3.4.0-SNAPSHOT", "500"))
		env.Servers.Def(id).Execution.Command = "java -jar velocity.jar"
		env.Files.Put(id, "velocity.toml", "[servers]\ntry = []\n")
		for j := 0; j < benchProxyPlugins; j++ {
			p := benchPluginPool + j
			name := benchPluginName(p)
			env.Files.PutBytes(id, "plugins/"+name+".jar", networktest.VelocityPlugin(strings.ToLower(name), name, "2.0.0"))
		}
	}
	for p := 0; p < benchPluginPool+benchProxyPlugins; p++ {
		if p%benchUnknownEvery == 0 {
			continue
		}
		name := benchPluginName(p)
		if _, err := network.SavePluginMapping(env.DB, strings.ToLower(name), network.PluginMappingRequest{Source: "modrinth", ID: strings.ToLower(name)}, 0); err != nil {
			tb.Fatal(err)
		}
	}
	n.queries = countQueries(env.DB)
	return n
}

func (n *benchNet) useCatalog(tb testing.TB, c *network.Catalog) {
	prev := network.CatalogFor
	network.CatalogFor = func(*network.Env) *network.Catalog { return c }
	tb.Cleanup(func() { network.CatalogFor = prev })
}

func (n *benchNet) inventory(tb testing.TB) *network.Inventory {
	inv, err := network.BuildInventory(context.Background(), n.Env.Env)
	if err != nil {
		tb.Fatal(err)
	}
	return inv
}

// BenchmarkPluginUpdatesCold is GET /api/network/plugins/updates with nothing cached in the catalog (the first
// load of the Plugins page, and every load after the catalog cache expired).
func BenchmarkPluginUpdatesCold(b *testing.B) {
	n := newBenchNet(b)
	inv := n.inventory(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		n.useCatalog(b, n.cat.catalog())
		req0, q0 := n.cat.requests.Load(), n.queries.Load()
		b.StartTimer()
		out, err := network.ListPluginUpdates(context.Background(), n.Env.Env, inv, network.PluginUpdatesOptions{Search: true})
		if err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		b.ReportMetric(float64(n.cat.requests.Load()-req0), "catalog-req/op")
		b.ReportMetric(float64(n.queries.Load()-q0), "db-queries/op")
		b.ReportMetric(float64(len(out.Items)), "items")
		b.StartTimer()
	}
}

// BenchmarkPluginUpdatesWarm is the same request with every catalog answer cached.
func BenchmarkPluginUpdatesWarm(b *testing.B) {
	n := newBenchNet(b)
	inv := n.inventory(b)
	n.useCatalog(b, n.cat.catalog())
	if _, err := network.ListPluginUpdates(context.Background(), n.Env.Env, inv, network.PluginUpdatesOptions{Search: true}); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		q0 := n.queries.Load()
		if _, err := network.ListPluginUpdates(context.Background(), n.Env.Env, inv, network.PluginUpdatesOptions{Search: true}); err != nil {
			b.Fatal(err)
		}
		b.ReportMetric(float64(n.queries.Load()-q0), "db-queries/op")
	}
}

// BenchmarkBuildInventory is a background rebuild of the network snapshot once the detections expired (the jar
// descriptors are cached in the database, as they are after the first build).
func BenchmarkBuildInventory(b *testing.B) {
	n := newBenchNet(b)
	n.inventory(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		network.InvalidateDetection()
		c0, q0 := n.files.calls.Load(), n.queries.Load()
		b.StartTimer()
		n.inventory(b)
		b.StopTimer()
		b.ReportMetric(float64(n.files.calls.Load()-c0), "daemon-calls/op")
		b.ReportMetric(float64(n.queries.Load()-q0), "db-queries/op")
		b.StartTimer()
	}
}

// BenchmarkBuildInventoryCold is the first build: every plugin jar is read from its node and inspected.
func BenchmarkBuildInventoryCold(b *testing.B) {
	n := newBenchNet(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		network.InvalidateDetection()
		if err := n.DB.Exec("DELETE FROM network_plugin_cache").Error; err != nil {
			b.Fatal(err)
		}
		c0 := n.files.calls.Load()
		b.StartTimer()
		n.inventory(b)
		b.StopTimer()
		b.ReportMetric(float64(n.files.calls.Load()-c0), "daemon-calls/op")
		b.StartTimer()
	}
}

// BenchmarkServerSoftwareView is GET /api/servers/:id/software for one backend with a cold catalog.
func BenchmarkServerSoftwareViewCold(b *testing.B) {
	n := newBenchNet(b)
	n.inventory(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		n.useCatalog(b, n.cat.catalog())
		network.InvalidateDetection()
		req0 := n.cat.requests.Load()
		b.StartTimer()
		if _, err := network.BuildServerSoftwareView(context.Background(), n.Env.Env, "paper000", true); err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		b.ReportMetric(float64(n.cat.requests.Load()-req0), "catalog-req/op")
		b.StartTimer()
	}
}

// BenchmarkAutoUpdatePlan is the plan of the scheduled plugin auto-update over every backend (40 tracked plugins
// each) with the jars already in the artifact store and a cold catalog.
func BenchmarkAutoUpdatePlan(b *testing.B) {
	n := newBenchNet(b)
	var plugins []network.BlueprintPlugin
	for p := 0; p < benchPluginPool; p++ {
		plugins = append(plugins, network.BlueprintPlugin{Source: network.PluginSourceModrinth, ID: strings.ToLower(benchPluginName(p)), Name: benchPluginName(p)})
	}
	bp := &network.BlueprintView{Name: "backend", Spec: network.BlueprintSpec{Software: network.BlueprintSoftware{Type: "paper"},
		AutoUpdate: &network.BlueprintAutoUpdate{Enabled: true, Plugins: true}, Plugins: plugins}}
	if err := network.SaveBlueprint(n.DB, bp); err != nil {
		b.Fatal(err)
	}
	for i := 0; i < benchBackends; i++ {
		if err := n.DB.Create(&models.NetworkMember{ServerID: fmt.Sprintf("paper%03d", i), BlueprintID: &bp.ID, CreatedByNetwork: true}).Error; err != nil {
			b.Fatal(err)
		}
	}
	store := &network.ArtifactStore{DB: n.DB, Dir: b.TempDir(), MaxBytes: 64 << 20}
	prev := network.ArtifactsFor
	network.ArtifactsFor = func(*network.Env) *network.ArtifactStore { return store }
	b.Cleanup(func() { network.ArtifactsFor = prev })
	plan := func() *network.Plan {
		p, err := network.PlanFor(context.Background(), n.Env.Env, network.ActionPluginAutoUpdate, json.RawMessage(`{}`))
		if err != nil {
			b.Fatal(err)
		}
		return p
	}
	n.useCatalog(b, n.cat.catalog())
	p := plan() // fills the artifact store
	updates := 0
	for _, s := range p.Steps {
		updates += len(s.Changes)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		n.useCatalog(b, n.cat.catalog())
		network.InvalidateDetection()
		req0, q0 := n.cat.requests.Load(), n.queries.Load()
		b.StartTimer()
		plan()
		b.StopTimer()
		b.ReportMetric(float64(n.cat.requests.Load()-req0), "catalog-req/op")
		b.ReportMetric(float64(n.queries.Load()-q0), "db-queries/op")
		b.ReportMetric(float64(updates), "changes")
		b.StartTimer()
	}
}
