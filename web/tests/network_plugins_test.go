package tests

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/pufferpanel/pufferpanel/v3/web/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestNetworkPluginsAPI(t *testing.T) {
	admin, err := createSessionAdmin()
	require.NoError(t, err)
	db, err := database.GetConnection()
	require.NoError(t, err)
	user, err := createSession(db, loginNoAdminWithServersUser)
	require.NoError(t, err)

	fakes := networktest.NewEnv(t)
	node := models.Node{ID: 1, Name: "nc1", PublicHost: "10.0.0.1", PrivateHost: "10.0.0.1"}
	nid := node.ID
	add := func(id, name string, port uint16) {
		fakes.Servers.Add(&models.Server{Identifier: id, Name: name, RawNodeID: &nid, Node: node, Port: port, Type: "minecraft-java"},
			&pufferpanel.Server{Execution: pufferpanel.Execution{Command: "java -jar server.jar"}})
	}
	add("plgprox1", "Proxy", 25565)
	fakes.Files.PutBytes("plgprox1", "server.jar", networktest.VelocityJar("3.4.0-SNAPSHOT", "500"))
	fakes.Files.Put("plgprox1", "velocity.toml", "[servers]\nlobby = \"127.0.0.1:25601\"\ntry = [\"lobby\"]\n")
	fakes.Files.PutBytes("plgprox1", "plugins/LuckPerms-Velocity.jar", networktest.VelocityPlugin("luckperms", "LuckPerms", "5.4.100"))
	add("plglob01", "Lobby", 25601)
	fakes.Files.PutBytes("plglob01", "server.jar", networktest.PaperJar("paper", "1.21.4"))
	fakes.Files.PutBytes("plglob01", "plugins/LuckPerms.jar", networktest.BukkitPlugin("LuckPerms", "5.4.100"))
	network.InvalidateDetection()

	version := func(number, file string) string {
		return `{"id":"` + number + `","project_id":"lp","version_number":"v` + number + `","version_type":"release","game_versions":["1.21.4"],` +
			`"date_published":"2026-12-10T00:00:00Z","files":[{"url":"BASE/dl/` + file + `","filename":"` + file + `","primary":true,"hashes":{}}]}`
	}
	cs := networktest.NewCatalogServer(t, map[string][]byte{
		"/v2/project/luckperms/version":                              []byte("[" + version("5.4.145", "LuckPerms-Bukkit-5.4.145.jar") + "]"),
		"/v2/project/luckperms/version?loaders=%5B%22velocity%22%5D": []byte("[" + version("5.4.145", "LuckPerms-Velocity-5.4.145.jar") + "]"),
		"/dl/LuckPerms-Bukkit-5.4.145.jar":                           networktest.BukkitPlugin("LuckPerms", "5.4.145"),
		"/dl/LuckPerms-Velocity-5.4.145.jar":                         networktest.VelocityPlugin("luckperms", "LuckPerms", "5.4.145"),
	})
	catalog := network.NewCatalog(network.CatalogURLs{Modrinth: cs.URL, Hangar: cs.URL, GitHub: cs.URL})
	store := &network.ArtifactStore{DB: db, Dir: t.TempDir(), MaxBytes: 16 << 20}
	runner := network.NewRunner(&network.Env{DB: db, Files: fakes.Files, Servers: fakes.Servers}, func() int { return 2 })
	prevRunner, prevArtifacts, prevCatalog := api.NetworkRunner, network.ArtifactsFor, network.CatalogFor
	api.NetworkRunner = func(*gorm.DB) *network.Runner { return runner }
	network.ArtifactsFor = func(*network.Env) *network.ArtifactStore { return store }
	network.CatalogFor = func(*network.Env) *network.Catalog { return catalog }
	_ = config.NetworkEnabled.Set(true, false)
	network.InvalidateDetection()
	t.Cleanup(func() {
		runner.Stop()
		api.NetworkRunner, network.ArtifactsFor, network.CatalogFor = prevRunner, prevArtifacts, prevCatalog
		_ = config.NetworkEnabled.Set(false, false)
		db.Where("1 = 1").Delete(&models.NetworkMember{})
		db.Where("1 = 1").Delete(&models.NetworkArtifact{})
		db.Where("1 = 1").Delete(&models.NetworkPluginCache{})
		db.Where("1 = 1").Delete(&models.NetworkPluginMapping{})
		db.Where("1 = 1").Delete(&models.NetworkBlueprint{})
		network.InvalidateDetection()
		network.InvalidateDetection()
	})

	t.Run("NeedsScopes", func(t *testing.T) {
		for _, r := range []struct{ method, path string }{
			{"GET", "/api/network/plugins/updates"}, {"GET", "/api/network/plugins/resolve?name=x"}, {"POST", "/api/network/plugins/resolve"},
			{"GET", "/api/network/plugins/registry"}, {"GET", "/api/network/plugins/mappings"},
			{"PUT", "/api/network/plugins/mappings/luckperms"}, {"DELETE", "/api/network/plugins/mappings/luckperms"},
		} {
			res := CallAPI(r.method, r.path, map[string]any{}, user)
			assert.Equal(t, http.StatusForbidden, res.Code, r.method+" "+r.path)
		}
	})

	t.Run("Registry", func(t *testing.T) {
		res := CallAPI("GET", "/api/network/plugins/registry", nil, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var list []network.LogicalPlugin
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &list))
		assert.NotNil(t, network.FindKnownPlugin("luckperms"))
		assert.NotEmpty(t, list)
	})

	t.Run("Mappings", func(t *testing.T) {
		res := CallAPI("PUT", "/api/network/plugins/mappings/coolthing", map[string]any{"source": "spigot", "id": "1"}, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code, res.Body.String())
		res = CallAPI("PUT", "/api/network/plugins/mappings/coolthing", map[string]any{"source": "github", "id": "acme/Cool", "asset": `Cool-.*\.jar$`, "platform": "paper"}, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var row models.NetworkPluginMapping
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &row))
		assert.Equal(t, "acme/Cool", row.ProjectID)
		assert.Equal(t, "paper", row.Platform)
		res = CallAPI("GET", "/api/network/plugins/mappings", nil, admin)
		require.Equal(t, http.StatusOK, res.Code)
		assert.Contains(t, res.Body.String(), `"id":"acme/Cool"`)
		res = CallAPI("DELETE", "/api/network/plugins/mappings/coolthing?platform=paper", nil, admin)
		assert.Equal(t, http.StatusNoContent, res.Code)
		res = CallAPI("DELETE", "/api/network/plugins/mappings/coolthing?platform=paper", nil, admin)
		assert.Equal(t, http.StatusNotFound, res.Code)
	})

	t.Run("Resolve", func(t *testing.T) {
		res := CallAPI("GET", "/api/network/plugins/resolve?plugin=luckperms&server=plgprox1", nil, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var r network.PluginResolveResult
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &r))
		assert.Equal(t, network.ResolvedKnown, r.By)
		assert.Equal(t, "velocity", r.Platform)
		require.NotEmpty(t, r.Candidates)
		require.NotNil(t, r.Candidates[0].Latest)
		assert.Equal(t, "LuckPerms-Velocity-5.4.145.jar", r.Candidates[0].Latest.FileName)

		res = CallAPI("POST", "/api/network/plugins/resolve", map[string]any{"plugins": []any{}}, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code)
		res = CallAPI("POST", "/api/network/plugins/resolve", map[string]any{"plugins": []any{map[string]any{"name": "LuckPerms", "serverId": "plglob01"}},
			"versions": false}, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var list []network.PluginResolveResult
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &list))
		require.Len(t, list, 1)
		assert.Equal(t, "paper", list[0].Platform)
	})

	t.Run("UpdatesAndUpdateAction", func(t *testing.T) {
		res := CallAPI("GET", "/api/network/plugins/updates?search=false", nil, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var out network.PluginUpdates
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &out))
		require.Len(t, out.Items, 2)
		for _, it := range out.Items {
			assert.Equal(t, network.UpdateAvailable, it.Status, it.ServerID)
			assert.Equal(t, "5.4.145", it.Target.Number)
		}
		require.Len(t, out.Plugins, 1)
		assert.Equal(t, 2, out.Plugins[0].Updates)

		res = CallAPI("POST", "/api/network/plan", map[string]any{"action": "plugin-update", "request": map[string]any{"plugins": []string{"LuckPerms"}}}, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var plan network.Plan
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &plan))
		require.Len(t, plan.Steps, 2)
		res = CallAPI("POST", "/api/network/plan", map[string]any{"action": "plugin-update", "request": map[string]any{}}, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code)
	})

	t.Run("BlueprintInputs", func(t *testing.T) {
		bp := map[string]any{"name": "inputs-bp", "spec": map[string]any{
			"software": map[string]any{"type": "paper", "version": "{{ .Inputs.paperVersion }}"},
			"inputs": []any{
				map[string]any{"name": "paperVersion", "type": "version", "default": "latest", "versionOf": "software"},
				map[string]any{"name": "difficulty", "type": "select", "options": []string{"easy", "hard"}, "default": "easy"},
				map[string]any{"name": "motd", "type": "string", "required": true},
			},
			"proxy": map[string]any{}, "access": map[string]any{}, "temporary": map[string]any{}}, "files": []any{}}
		res := CallAPI("POST", "/api/network/blueprints", bp, admin)
		require.Equal(t, http.StatusCreated, res.Code, res.Body.String())
		var v network.BlueprintView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &v))
		require.Len(t, v.Spec.Inputs, 3, "the blueprint API exposes the inputs")
		assert.Equal(t, []string{"easy", "hard"}, v.Spec.Inputs[1].Options)

		bad := map[string]any{"name": "bad-bp", "spec": map[string]any{"software": map[string]any{"type": "paper"},
			"inputs": []any{map[string]any{"name": "x", "type": "select"}}}}
		res = CallAPI("POST", "/api/network/blueprints", bad, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code, res.Body.String())

		for name, inputs := range map[string]map[string]any{
			"unknown input": {"motd": "x", "nope": 1},
			"missing input": {},
			"bad select":    {"motd": "x", "difficulty": "insane"},
		} {
			res = CallAPI("POST", "/api/network/servers", map[string]any{"name": "inp-1", "blueprintId": v.ID, "inputs": inputs}, admin)
			assert.Equal(t, http.StatusBadRequest, res.Code, name+": "+res.Body.String())
		}
	})
}
