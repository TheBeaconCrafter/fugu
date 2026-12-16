package tests

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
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

func uploadJar(name string, data []byte, token string) *httptest.ResponseRecorder {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, _ := w.CreateFormFile("file", name)
	_, _ = part.Write(data)
	_ = w.Close()
	req, _ := http.NewRequest("POST", "/api/network/artifacts", &body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	pufferpanel.Engine.ServeHTTP(rec, req)
	return rec
}

func TestNetworkInventoryAPI(t *testing.T) {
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
	add("netprox1", "Proxy", 25565)
	fakes.Files.PutBytes("netprox1", "server.jar", networktest.VelocityJar("3.4.0-SNAPSHOT", "500"))
	fakes.Files.Put("netprox1", "velocity.toml", "[servers]\nlobby = \"127.0.0.1:25601\"\ntry = [\"lobby\"]\n")
	add("netlob01", "Lobby", 25601)
	fakes.Files.PutBytes("netlob01", "server.jar", networktest.PaperJar("paper", "1.21.4"))
	fakes.Files.PutBytes("netlob01", "plugins/LuckPerms.jar", networktest.BukkitPlugin("LuckPerms", "5.4.100"))
	add("netsur01", "Survival", 25602)
	fakes.Files.PutBytes("netsur01", "server.jar", networktest.PaperJar("paper", "1.21.3"))
	fakes.Files.PutBytes("netsur01", "plugins/LuckPerms.jar", networktest.BukkitPlugin("LuckPerms", "5.4.102"))
	network.InvalidateDetection()

	paperJar := networktest.PaperJar("paper", "1.21.5")
	paperSum := sha256.Sum256(paperJar)
	cs := networktest.NewCatalogServer(t, map[string][]byte{
		"/v3/projects/paper/versions": []byte(`{"versions":[{"version":{"id":"1.21.5"}},{"version":{"id":"1.21.4"}}]}`),
		"/v3/projects/paper/versions/1.21.5/builds": []byte(`[{"id":7,"channel":"STABLE","downloads":{"server:default":{"name":"paper-1.21.5-7.jar","checksums":{"sha256":"` +
			hex.EncodeToString(paperSum[:]) + `"},"url":"BASE/dl/paper.jar"}}}]`),
		"/v2/search":              []byte(`{"hits":[{"project_id":"abc","slug":"luckperms","title":"LuckPerms","downloads":5}]}`),
		"/v2/project/abc/version": []byte(`[{"id":"v1","project_id":"abc","version_number":"5.4.145","files":[{"url":"BASE/dl/lp.jar","filename":"lp.jar","primary":true,"hashes":{}}]}]`),
		"/dl/paper.jar":           paperJar,
	})
	catalog := network.NewCatalog(network.CatalogURLs{PaperMC: cs.URL, Modrinth: cs.URL})
	store := &network.ArtifactStore{DB: db, Dir: t.TempDir(), MaxBytes: 1 << 20}

	runner := network.NewRunner(&network.Env{DB: db, Files: fakes.Files, Servers: fakes.Servers}, func() int { return 2 })
	prevRunner, prevArtifacts, prevCatalog := api.NetworkRunner, network.ArtifactsFor, network.CatalogFor
	api.NetworkRunner = func(*gorm.DB) *network.Runner { return runner }
	network.ArtifactsFor = func(*network.Env) *network.ArtifactStore { return store }
	network.CatalogFor = func(*network.Env) *network.Catalog { return catalog }
	_ = config.NetworkEnabled.Set(true, false)
	t.Cleanup(func() {
		runner.Stop()
		api.NetworkRunner, network.ArtifactsFor, network.CatalogFor = prevRunner, prevArtifacts, prevCatalog
		_ = config.NetworkEnabled.Set(false, false)
		db.Where("1 = 1").Delete(&models.NetworkGroup{})
		db.Where("1 = 1").Delete(&models.NetworkMember{})
		db.Where("1 = 1").Delete(&models.NetworkArtifact{})
		db.Where("1 = 1").Delete(&models.NetworkPluginCache{})
		network.InvalidateDetection()
	})

	t.Run("NeedsScopes", func(t *testing.T) {
		for _, r := range []struct{ method, path string }{
			{"GET", "/api/network"}, {"GET", "/api/network/members/netlob01"}, {"PUT", "/api/network/members/netlob01"},
			{"POST", "/api/network/members/refresh"}, {"GET", "/api/network/groups"}, {"POST", "/api/network/groups"},
			{"DELETE", "/api/network/groups/x"}, {"GET", "/api/network/plugins"}, {"GET", "/api/network/catalog/software/paper"},
			{"GET", "/api/network/artifacts"}, {"POST", "/api/network/artifacts"}, {"DELETE", "/api/network/artifacts/x"},
			{"GET", "/api/network/excluded"}, {"POST", "/api/network/excluded"}, {"DELETE", "/api/network/excluded/netlob01"},
			{"GET", "/api/network/autoupdate"},
		} {
			res := CallAPI(r.method, r.path, map[string]any{}, user)
			assert.Equal(t, http.StatusForbidden, res.Code, r.method+" "+r.path)
		}
	})

	t.Run("Overview", func(t *testing.T) {
		res := CallAPI("GET", "/api/network", nil, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var ov network.Overview
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &ov))
		assert.True(t, ov.Enabled)
		require.Len(t, ov.Proxies, 1)
		assert.Equal(t, "netlob01", ov.Proxies[0].Servers[0].ServerID)
		ids := map[string]network.MemberView{}
		for _, m := range ov.Members {
			ids[m.ServerID] = m
		}
		assert.Equal(t, "lobby", ids["netlob01"].ProxyName)
		assert.Equal(t, network.RoleBackend, ids["netlob01"].Role)
		assert.Equal(t, network.RoleStandalone, ids["netsur01"].Role)
		assert.NotNil(t, ov.Jobs)
		assert.NotEmpty(t, ov.Warnings)
	})

	t.Run("Excluded", func(t *testing.T) {
		overview := func() network.Overview {
			res := CallAPI("GET", "/api/network", nil, admin)
			require.Equal(t, http.StatusOK, res.Code, res.Body.String())
			var ov network.Overview
			require.NoError(t, json.Unmarshal(res.Body.Bytes(), &ov))
			return ov
		}
		excluded := func(res *httptest.ResponseRecorder) []network.ExcludedServer {
			require.Equal(t, http.StatusOK, res.Code, res.Body.String())
			var list []network.ExcludedServer
			require.NoError(t, json.Unmarshal(res.Body.Bytes(), &list))
			return list
		}
		assert.Empty(t, excluded(CallAPI("GET", "/api/network/excluded", nil, admin)))

		res := CallAPI("POST", "/api/network/excluded", map[string]any{"servers": []string{}}, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code)
		res = CallAPI("POST", "/api/network/excluded", map[string]any{"servers": []string{"netprox1", "nope"}}, admin)
		assert.Equal(t, http.StatusNotFound, res.Code)
		assert.Empty(t, excluded(CallAPI("GET", "/api/network/excluded", nil, admin)), "a bad reference changes nothing")

		// by id and by name
		list := excluded(CallAPI("POST", "/api/network/excluded", map[string]any{"servers": []string{"netprox1", "Survival"}}, admin))
		require.Len(t, list, 2)
		assert.Equal(t, "Proxy", list[0].Name)
		assert.Equal(t, "netsur01", list[1].ServerID)
		assert.Equal(t, "nc1", list[1].NodeName)

		ov := overview()
		assert.Empty(t, ov.Proxies)
		require.Len(t, ov.Members, 1)
		assert.Equal(t, "netlob01", ov.Members[0].ServerID)
		for _, w := range ov.Warnings {
			assert.NotEqual(t, "plugin-drift", w.Kind, "the excluded survival server no longer drifts")
		}
		res = CallAPI("GET", "/api/network/members/netsur01", nil, admin)
		assert.Equal(t, http.StatusNotFound, res.Code)
		res = CallAPI("GET", "/api/network/plugins", nil, admin)
		require.Equal(t, http.StatusOK, res.Code)
		assert.NotContains(t, res.Body.String(), "netsur01")

		list = excluded(CallAPI("DELETE", "/api/network/excluded/netprox1", nil, admin))
		require.Len(t, list, 1)
		list = excluded(CallAPI("DELETE", "/api/network/excluded/netsur01", nil, admin))
		assert.Empty(t, list)
		res = CallAPI("DELETE", "/api/network/excluded/nope0000", nil, admin)
		assert.Equal(t, http.StatusNotFound, res.Code)
		ov = overview()
		assert.Len(t, ov.Proxies, 1)
		assert.Len(t, ov.Members, 3)
	})

	t.Run("AutoUpdate", func(t *testing.T) {
		res := CallAPI("GET", "/api/network/autoupdate", nil, user)
		assert.Equal(t, http.StatusForbidden, res.Code)
		status := func() network.AutoUpdateStatus {
			res := CallAPI("GET", "/api/network/autoupdate", nil, admin)
			require.Equal(t, http.StatusOK, res.Code, res.Body.String())
			var st network.AutoUpdateStatus
			require.NoError(t, json.Unmarshal(res.Body.Bytes(), &st))
			return st
		}
		st := status()
		assert.Equal(t, 24, st.IntervalHours)
		assert.Empty(t, st.Blueprints)
		assert.NotNil(t, st.Pending)

		res = CallAPI("POST", "/api/network/blueprints", map[string]any{"name": "auto-backend", "spec": map[string]any{
			"software":   map[string]any{"type": "paper"},
			"autoUpdate": map[string]any{"enabled": true, "plugins": true},
			"plugins":    []map[string]any{{"source": "modrinth", "id": "luckperms"}, {"source": "url", "url": "https://x.example/a.jar", "autoUpdate": false}},
		}}, admin)
		require.Equal(t, http.StatusCreated, res.Code, res.Body.String())
		var bp network.BlueprintView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &bp))
		require.NotNil(t, bp.Spec.AutoUpdate)
		assert.True(t, bp.Spec.AutoUpdate.Enabled)
		t.Cleanup(func() { _ = network.DeleteBlueprint(db, bp.ID) })

		res = CallAPI("POST", "/api/network/blueprints", map[string]any{"name": "bad-auto", "spec": map[string]any{
			"software": map[string]any{"type": "paper"},
			"plugins":  []map[string]any{{"source": "url", "url": "https://x.example/a.jar", "autoUpdate": true}},
		}}, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code, "autoUpdate needs a catalog source")

		res = CallAPI("PUT", "/api/network/members/netlob01", map[string]any{"blueprintId": 99999}, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code)
		res = CallAPI("PUT", "/api/network/members/netlob01", map[string]any{"blueprintId": bp.ID}, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var d network.MemberDetail
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &d))
		require.NotNil(t, d.Member.BlueprintID)
		assert.Equal(t, bp.ID, *d.Member.BlueprintID)

		st = status()
		require.Len(t, st.Blueprints, 1)
		assert.Equal(t, []string{"netlob01"}, st.Blueprints[0].Servers)
		assert.True(t, st.Blueprints[0].Plugins[0].Tracked)
		assert.False(t, st.Blueprints[0].Plugins[1].Tracked)

		res = CallAPI("PUT", "/api/network/members/netlob01", map[string]any{"blueprintId": 0}, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var cleared network.MemberDetail
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &cleared))
		assert.Nil(t, cleared.Member.BlueprintID)
	})

	t.Run("BlueprintTemplates", func(t *testing.T) {
		res := CallAPI("GET", "/api/network/blueprint-templates", nil, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var list []network.BlueprintTemplate
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &list))
		require.NotEmpty(t, list)
		var paper *network.BlueprintTemplate
		for i := range list {
			if list[i].ID == "paper-velocity-backend" {
				paper = &list[i]
			}
		}
		require.NotNil(t, paper, "the paper-velocity-backend template is listed")
		assert.Equal(t, []string{"velocity-forwarding-secret"}, paper.Secrets)

		res = CallAPI("POST", "/api/network/blueprint-templates/paper-velocity-backend", nil, user)
		assert.Equal(t, http.StatusForbidden, res.Code)
		res = CallAPI("POST", "/api/network/blueprint-templates/nope", nil, admin)
		assert.Equal(t, http.StatusNotFound, res.Code)
		res = CallAPI("POST", "/api/network/blueprint-templates/paper-velocity-backend", map[string]any{"name": "tmpl-backend"}, admin)
		require.Equal(t, http.StatusCreated, res.Code, res.Body.String())
		var bp network.BlueprintView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &bp))
		t.Cleanup(func() { _ = network.DeleteBlueprint(db, bp.ID) })
		assert.Equal(t, "tmpl-backend", bp.Name)
		assert.Equal(t, "paper", bp.Spec.Software.Type)
		res = CallAPI("POST", "/api/network/blueprint-templates/paper-velocity-backend", map[string]any{"name": "tmpl-backend"}, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code, "the name is taken")
	})

	t.Run("Members", func(t *testing.T) {
		res := CallAPI("GET", "/api/network/members/lobby", nil, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var d network.MemberDetail
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &d))
		assert.Equal(t, "netlob01", d.Member.ServerID)
		assert.Equal(t, "luckperms", d.Detection.Plugins[0].ID)
		require.Len(t, d.ProxyEntries, 1)
		assert.Equal(t, "netprox1", d.ProxyEntries[0].ProxyServerID)

		res = CallAPI("GET", "/api/network/members/nope", nil, admin)
		assert.Equal(t, http.StatusNotFound, res.Code)

		for _, bad := range []map[string]any{{"role": "boss"}, {"software": "bukkit"}, {"proxyName": "a b"}, {"groups": []string{"missing"}}} {
			res = CallAPI("PUT", "/api/network/members/netsur01", bad, admin)
			assert.Equal(t, http.StatusBadRequest, res.Code, bad)
		}
		res = CallAPI("PUT", "/api/network/members/nope0001", map[string]any{"notes": "x"}, admin)
		assert.Equal(t, http.StatusNotFound, res.Code)

		res = CallAPI("POST", "/api/network/groups", map[string]any{"name": "survival", "servers": []string{}}, admin)
		require.Equal(t, http.StatusCreated, res.Code, res.Body.String())
		res = CallAPI("PUT", "/api/network/members/netsur01", map[string]any{"role": "backend", "proxyName": "survival", "notes": "main",
			"groups": []string{"survival"}}, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &d))
		assert.Equal(t, network.RoleBackend, d.Member.Role)
		assert.Equal(t, "survival", d.Member.ProxyName)
		assert.Equal(t, "main", d.Member.Notes)
		assert.Equal(t, []string{"survival"}, d.Member.Groups)

		// omitted fields stay, empty ones go back to detection
		res = CallAPI("PUT", "/api/network/members/netsur01", map[string]any{"role": "", "groups": []string{}}, admin)
		require.Equal(t, http.StatusOK, res.Code)
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &d))
		assert.Equal(t, network.RoleStandalone, d.Member.Role)
		assert.Equal(t, "main", d.Member.Notes)
		assert.Empty(t, d.Member.Groups)
	})

	t.Run("Groups", func(t *testing.T) {
		for _, bad := range []map[string]any{{"name": "Bad Name"}, {"name": "-x"}, {"name": "ok", "servers": []string{"nope"}},
			{"name": "ok", "match": map[string]any{"software": []string{"bukkit"}}}, {"name": "ok", "vars": map[string]string{"1x": "a"}},
			{"name": "ok", "match": map[string]any{"version": []string{"newest"}}}} {
			res := CallAPI("POST", "/api/network/groups", bad, admin)
			assert.Equal(t, http.StatusBadRequest, res.Code, bad)
		}
		res := CallAPI("POST", "/api/network/groups", map[string]any{"name": "paper", "display": "Paper", "match": map[string]any{"software": []string{"paper"}},
			"servers": []string{"Proxy"}, "vars": map[string]string{"region": "na"}}, admin)
		require.Equal(t, http.StatusCreated, res.Code, res.Body.String())
		var g network.GroupView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &g))
		assert.Equal(t, []string{"netprox1"}, g.Servers, "servers are stored by id")
		assert.Equal(t, []string{"netlob01", "netprox1", "netsur01"}, g.Members)

		res = CallAPI("POST", "/api/network/groups", map[string]any{"name": "modern", "match": map[string]any{"version": []string{"1.21+"}}}, admin)
		require.Equal(t, http.StatusCreated, res.Code, res.Body.String())
		var modern network.GroupView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &modern))
		assert.Equal(t, []string{"1.21+"}, modern.Match.Version)
		assert.NotEmpty(t, modern.Members, "the fixture servers run 1.21.x")
		assert.Equal(t, http.StatusNoContent, CallAPI("DELETE", "/api/network/groups/modern", nil, admin).Code)

		res = CallAPI("POST", "/api/network/groups", map[string]any{"name": "paper"}, admin)
		assert.Equal(t, http.StatusConflict, res.Code)

		res = CallAPI("PUT", "/api/network/groups/paper", map[string]any{"name": "ignored", "servers": []string{"netlob01"}}, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &g))
		assert.Equal(t, "paper", g.Name)
		assert.Equal(t, []string{"netlob01"}, g.Members)

		res = CallAPI("GET", "/api/network/groups/paper", nil, admin)
		assert.Equal(t, http.StatusOK, res.Code)
		res = CallAPI("GET", "/api/network/groups", nil, admin)
		var all []network.GroupView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &all))
		assert.Len(t, all, 2)

		res = CallAPI("PUT", "/api/network/groups/missing", map[string]any{}, admin)
		assert.Equal(t, http.StatusNotFound, res.Code)
		res = CallAPIRaw("DELETE", "/api/network/groups/paper", nil, admin)
		assert.Equal(t, http.StatusNoContent, res.Code)
		res = CallAPIRaw("DELETE", "/api/network/groups/paper", nil, admin)
		assert.Equal(t, http.StatusNotFound, res.Code)
		res = CallAPI("GET", "/api/network/groups/paper", nil, admin)
		assert.Equal(t, http.StatusNotFound, res.Code)
	})

	t.Run("PluginsAndRefresh", func(t *testing.T) {
		res := CallAPI("GET", "/api/network/plugins", nil, admin)
		require.Equal(t, http.StatusOK, res.Code)
		var m network.PluginMatrix
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &m))
		require.Len(t, m.Plugins, 1)
		assert.Equal(t, "luckperms", m.Plugins[0].ID)
		assert.Equal(t, "5.4.102", m.Plugins[0].Latest)
		assert.True(t, m.Plugins[0].Drift)
		assert.Len(t, m.Plugins[0].Installs, 2)

		res = CallAPI("GET", "/api/network/plugins?servers=netlob01", nil, admin)
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &m))
		assert.Len(t, m.Servers, 1)
		assert.False(t, m.Plugins[0].Drift)

		fakes.Files.PutBytes("netsur01", "plugins/LuckPerms.jar", networktest.BukkitPlugin("LuckPerms", "5.4.100"))
		res = CallAPI("POST", "/api/network/members/refresh", map[string]any{"servers": []string{"netsur01"}}, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		res = CallAPI("GET", "/api/network/plugins", nil, admin)
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &m))
		assert.False(t, m.Plugins[0].Drift, "refresh re-read the jar")
		res = CallAPIRaw("POST", "/api/network/members/refresh", nil, admin)
		assert.Equal(t, http.StatusOK, res.Code)
	})

	t.Run("Catalog", func(t *testing.T) {
		res := CallAPI("GET", "/api/network/catalog/software/paper", nil, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var versions []network.CatalogVersion
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &versions))
		assert.Equal(t, "1.21.5", versions[0].Version)
		res = CallAPI("GET", "/api/network/catalog/software/paper/1.21.5", nil, admin)
		require.Equal(t, http.StatusOK, res.Code)
		var builds []network.CatalogBuild
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &builds))
		assert.Equal(t, "7", builds[0].Build)
		res = CallAPI("GET", "/api/network/catalog/software/paper/9.9", nil, admin)
		assert.Equal(t, http.StatusNotFound, res.Code)
		res = CallAPI("GET", "/api/network/catalog/software/spigot", nil, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code)
		assert.Contains(t, res.Body.String(), "ErrNetworkCatalogUnsupported")

		res = CallAPI("GET", "/api/network/catalog/plugins/search?q=luck&platform=paper", nil, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		assert.Contains(t, res.Body.String(), `"name":"LuckPerms"`)
		res = CallAPI("GET", "/api/network/catalog/plugins/modrinth/abc/versions", nil, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		assert.Contains(t, res.Body.String(), `"version":"5.4.145"`)
		res = CallAPI("GET", "/api/network/catalog/plugins/nope/abc/versions", nil, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code)
	})

	t.Run("Artifacts", func(t *testing.T) {
		res := uploadJar("ViaVersion.jar", networktest.BukkitPlugin("ViaVersion", "5.2.1"), admin)
		require.Equal(t, http.StatusCreated, res.Code, res.Body.String())
		var a network.ArtifactView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &a))
		assert.Equal(t, network.ArtifactPlugin, a.Kind)
		assert.Equal(t, "ViaVersion", a.Name)
		assert.Equal(t, "5.2.1", a.Version)
		assert.Equal(t, "upload", a.Source)
		require.NotNil(t, a.Descriptor)
		assert.Len(t, a.SHA256, 64)

		res = uploadJar("paper.jar", networktest.PaperJar("paper", "1.21.5"), admin)
		require.Equal(t, http.StatusCreated, res.Code)
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &a))
		assert.Equal(t, network.ArtifactSoftware, a.Kind)
		assert.Equal(t, "1.21.5", a.Version)

		res = uploadJar("readme.txt", []byte("hello"), admin)
		assert.Equal(t, http.StatusBadRequest, res.Code)
		assert.Contains(t, res.Body.String(), "ErrNetworkNotAJar")
		res = uploadJar("big.jar", bytes.Repeat([]byte{1}, 3<<20), admin)
		assert.Equal(t, http.StatusRequestEntityTooLarge, res.Code)
		res = CallAPI("POST", "/api/network/artifacts", map[string]any{}, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code)

		res = CallAPI("GET", "/api/network/artifacts", nil, admin)
		var list []network.ArtifactView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &list))
		assert.Len(t, list, 2)

		res = CallAPIRaw("DELETE", "/api/network/artifacts/"+a.SHA256, nil, admin)
		assert.Equal(t, http.StatusNoContent, res.Code)
		res = CallAPIRaw("DELETE", "/api/network/artifacts/"+a.SHA256, nil, admin)
		assert.Equal(t, http.StatusNotFound, res.Code)
	})

	t.Run("SoftwareUpgradeJob", func(t *testing.T) {
		req := map[string]any{"action": "software-upgrade", "request": map[string]any{"selector": map[string]any{"servers": []string{"netsur01"}},
			"target": map[string]any{"type": "paper", "version": "latest"}}}
		res := CallAPI("POST", "/api/network/plan", req, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var plan network.Plan
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &plan))
		require.Len(t, plan.Steps, 1)
		assert.Equal(t, "paper 1.21.3 → paper 1.21.5 (build 7)", plan.Steps[0].Changes[0].Summary)
		req["planHash"] = plan.Hash
		res = CallAPI("POST", "/api/network/jobs", req, admin)
		require.Equal(t, http.StatusAccepted, res.Code, res.Body.String())
		runner.Wait()
		got, _ := fakes.Files.Get("netsur01", "server.jar")
		assert.Equal(t, string(paperJar), got)
	})
}
