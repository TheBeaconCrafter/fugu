package tests

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/web/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestNetworkConfigAPI(t *testing.T) {
	admin, err := createSessionAdmin()
	require.NoError(t, err)
	db, err := database.GetConnection()
	require.NoError(t, err)
	user, err := createSession(db, loginNoAdminWithServersUser)
	require.NoError(t, err)

	fakes := networktest.NewEnv(t)
	fakes.Servers.Add(&models.Server{Identifier: "cfglob01", Name: "Lobby"}, nil)
	fakes.Servers.Add(&models.Server{Identifier: "cfgsur01", Name: "Survival"}, nil)
	fakes.Files.Put("cfglob01", "server.properties", "#c\nmotd=old\nmax-players=20\n")
	fakes.Files.Put("cfglob01", "velocity.toml", "[servers]\nlobby = \"127.0.0.1:1\"\ntry = [\"lobby\"]\n")
	fakes.Files.Put("cfgsur01", "server.properties", "motd=Hub\nmax-players=20\n")
	fakes.Files.PutBytes("cfglob01", "plugins/LuckPerms.jar", networktest.BukkitPlugin("LuckPerms", "5.4"))
	inv := &network.Inventory{
		Members: []network.MemberView{
			{ServerID: "cfglob01", Name: "Lobby", ProxyName: "lobby", Role: "backend", Software: "paper", Groups: []string{"hub"}},
			{ServerID: "cfgsur01", Name: "Survival", ProxyName: "survival", Role: "backend", Software: "paper", Groups: []string{"hub"}},
		},
		Groups:     []network.GroupView{{Name: "hub", Servers: []string{"cfglob01", "cfgsur01"}, Vars: map[string]string{"motd": "Hub"}}},
		Detections: map[string]*network.Detection{"cfglob01": {Plugins: []network.PluginInfo{{File: "plugins/LuckPerms.jar", ID: "luckperms", Name: "LuckPerms", Version: "5.4"}}}},
	}

	runner := network.NewRunner(&network.Env{DB: db, Files: fakes.Files, Servers: fakes.Servers}, func() int { return 2 })
	prevRunner, prevInv, prevArtifacts := api.NetworkRunner, network.BuildInventory, network.ArtifactsFor
	api.NetworkRunner = func(*gorm.DB) *network.Runner { return runner }
	network.BuildInventory = func(context.Context, *network.Env) (*network.Inventory, error) { return inv, nil }
	network.ArtifactsFor = func(*network.Env) *network.ArtifactStore {
		return &network.ArtifactStore{DB: db, Dir: t.TempDir(), MaxBytes: 1 << 20}
	}
	prevKey := config.BackupSecretKey.Value()
	_ = config.BackupSecretKey.Set("00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff", false)
	_ = config.NetworkEnabled.Set(true, false)
	t.Cleanup(func() {
		runner.Stop()
		api.NetworkRunner, network.BuildInventory, network.ArtifactsFor = prevRunner, prevInv, prevArtifacts
		_ = config.BackupSecretKey.Set(prevKey, false)
		_ = config.NetworkEnabled.Set(false, false)
		db.Where("1 = 1").Delete(&models.NetworkConfigSet{})
		db.Where("1 = 1").Delete(&models.NetworkBlueprint{})
		db.Where("1 = 1").Delete(&models.NetworkBlueprintFile{})
		db.Where("1 = 1").Delete(&models.NetworkSecret{})
		db.Where("1 = 1").Delete(&models.NetworkGroup{})
		db.Where("1 = 1").Delete(&models.NetworkMember{})
		db.Where("1 = 1").Delete(&models.NetworkArtifact{})
	})

	t.Run("NeedsScopes", func(t *testing.T) {
		for _, r := range []struct{ method, path string }{
			{"GET", "/api/network/configsets"}, {"POST", "/api/network/configsets"}, {"GET", "/api/network/blueprints"},
			{"GET", "/api/network/secrets"}, {"PUT", "/api/network/secrets/x"}, {"GET", "/api/network/declarative"},
			{"POST", "/api/network/declarative/plan"}, {"GET", "/api/network/files/cfglob01?path=server.properties"},
			{"PUT", "/api/network/files/cfglob01?path=server.properties"}, {"GET", "/api/network/keyfiles/cfglob01"},
		} {
			res := CallAPI(r.method, r.path, map[string]any{}, user)
			assert.Equal(t, http.StatusForbidden, res.Code, r.method+" "+r.path)
		}
	})

	t.Run("ViewerCannotReadFiles", func(t *testing.T) {
		viewer := &models.User{Username: "networkViewer", Email: "network-viewer@example.com"}
		require.NoError(t, viewer.SetPassword("viewer-password"))
		require.NoError(t, db.Create(viewer).Error)
		perms := &models.Permissions{UserId: &viewer.ID, Scopes: []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeNetworkView}}
		require.NoError(t, db.Create(perms).Error)
		t.Cleanup(func() {
			db.Delete(perms)
			db.Delete(viewer)
		})
		session, err := createSession(db, viewer)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, CallAPI("GET", "/api/network/configsets", nil, session).Code, "viewers still see the network")
		for _, path := range []string{"/api/network/files/cfglob01?path=velocity.toml", "/api/network/keyfiles/cfglob01"} {
			assert.Equal(t, http.StatusForbidden, CallAPI("GET", path, nil, session).Code, "raw server files may hold secrets: "+path)
		}
	})

	var setID uint
	t.Run("ConfigSets", func(t *testing.T) {
		body := map[string]any{"name": "motd", "selector": map[string]any{"groups": []string{"hub"}},
			"files": []any{map[string]any{"path": "server.properties", "patches": []any{
				map[string]any{"op": "set", "path": "motd", "value": "{{ .Vars.motd }}"},
				map[string]any{"op": "set", "path": "max-players", "value": 50},
			}}}}
		res := CallAPI("POST", "/api/network/configsets", body, admin)
		require.Equal(t, http.StatusCreated, res.Code, res.Body.String())
		var cs network.ConfigSetView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &cs))
		setID = cs.ID
		res = CallAPI("POST", "/api/network/configsets", body, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code, "duplicate name")
		res = CallAPI("POST", "/api/network/configsets", map[string]any{"name": "x", "files": []any{map[string]any{"path": "../x", "raw": "a"}}}, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code)

		res = CallAPI("GET", "/api/network/configsets/motd", nil, admin)
		require.Equal(t, http.StatusOK, res.Code)
		res = CallAPI("GET", "/api/network/configsets/999", nil, admin)
		assert.Equal(t, http.StatusNotFound, res.Code)
		assert.Contains(t, res.Body.String(), "ErrNetworkConfigSetNotFound")

		body["description"] = "server list text"
		res = CallAPI("PUT", "/api/network/configsets/"+strconv.Itoa(int(setID)), body, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		res = CallAPI("GET", "/api/network/configsets", nil, admin)
		var list []network.ConfigSetView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &list))
		require.Len(t, list, 1)
		assert.Equal(t, "server list text", list[0].Description)

		res = CallAPIRaw("POST", "/api/network/configsets/motd/preview", nil, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var pv network.ConfigPreview
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &pv))
		require.Len(t, pv.Servers, 2)
		assert.Equal(t, "#c\nmotd=Hub\nmax-players=50\n", pv.Servers[0].Files[0].After)
		assert.True(t, pv.Servers[1].Files[0].Changed)

		// plan + job through the generic endpoints
		res = CallAPI("POST", "/api/network/plan", map[string]any{"action": "config-apply", "request": map[string]any{"configSet": "motd"}}, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var plan network.Plan
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &plan))
		res = CallAPI("POST", "/api/network/jobs", map[string]any{"action": "config-apply", "request": map[string]any{"configSet": "motd"}, "planHash": plan.Hash}, admin)
		require.Equal(t, http.StatusAccepted, res.Code, res.Body.String())
		runner.Wait()
		got, _ := fakes.Files.Get("cfglob01", "server.properties")
		assert.Equal(t, "#c\nmotd=Hub\nmax-players=50\n", got)
	})

	t.Run("KeyFiles", func(t *testing.T) {
		res := CallAPI("GET", "/api/network/keyfiles/cfglob01", nil, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var files []network.KeyFileEntry
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &files))
		require.Len(t, files, 2)
		res = CallAPI("GET", "/api/network/keyfiles/nosuchsv", nil, admin)
		assert.Equal(t, http.StatusNotFound, res.Code)

		res = CallAPI("GET", "/api/network/files/cfglob01?path=velocity.toml", nil, admin)
		require.Equal(t, http.StatusOK, res.Code)
		var kf network.KeyFileView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &kf))
		assert.Equal(t, "toml", kf.Format)
		assert.NotEmpty(t, kf.Editor)

		res = CallAPI("GET", "/api/network/files/cfglob01?path="+url.QueryEscape("../../etc/passwd"), nil, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code)

		res = CallAPI("PUT", "/api/network/files/cfglob01?path=velocity.toml", map[string]any{"patches": []any{map[string]any{"op": "append", "path": "servers.try", "value": "survival"}}}, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &kf))
		assert.NotEmpty(t, kf.Backup)
		got, _ := fakes.Files.Get("cfglob01", "velocity.toml")
		assert.Equal(t, "[servers]\nlobby = \"127.0.0.1:1\"\ntry = [\"lobby\", \"survival\"]\n", got)

		res = CallAPI("PUT", "/api/network/files/cfglob01?path=velocity.toml", map[string]any{"raw": "a = [\n"}, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code)
		assert.Contains(t, res.Body.String(), "invalid TOML")
	})

	t.Run("Secrets", func(t *testing.T) {
		res := CallAPI("PUT", "/api/network/secrets/forwarding", map[string]any{"value": "abc123"}, admin)
		require.Equal(t, http.StatusNoContent, res.Code, res.Body.String())
		res = CallAPI("PUT", "/api/network/secrets/bad%20name", map[string]any{"value": "abc123"}, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code)
		res = CallAPI("GET", "/api/network/secrets", nil, admin)
		require.Equal(t, http.StatusOK, res.Code)
		assert.Contains(t, res.Body.String(), "forwarding")
		assert.NotContains(t, res.Body.String(), "abc123")
		res = CallAPIRaw("DELETE", "/api/network/secrets/nope", nil, admin)
		assert.Equal(t, http.StatusNotFound, res.Code)
	})

	t.Run("Blueprints", func(t *testing.T) {
		body := map[string]any{"name": "minigame", "spec": map[string]any{"software": map[string]any{"type": "paper", "version": "26.3"}, "memory": 2048},
			"files": []any{map[string]any{"path": "server.properties", "content": "motd={{ .Server.Name }}\n", "template": true}}}
		res := CallAPI("POST", "/api/network/blueprints", body, admin)
		require.Equal(t, http.StatusCreated, res.Code, res.Body.String())
		var bp network.BlueprintView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &bp))
		assert.Equal(t, "motd={{ .Server.Name }}\n", *bp.Files[0].Content)
		res = CallAPI("POST", "/api/network/blueprints", map[string]any{"name": "x", "spec": map[string]any{"software": map[string]any{"type": "bedrock"}}}, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code)

		res = CallAPI("POST", "/api/network/blueprints/minigame/import", map[string]any{"server": "lobby", "files": []string{"velocity.toml"}, "plugins": []string{"luckperms"}}, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var imp network.BlueprintImportResult
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &imp))
		assert.Equal(t, "artifact", imp.Plugins[0].Source)
		assert.Len(t, imp.Blueprint.Files, 2)

		res = CallAPI("PUT", "/api/network/blueprints/"+strconv.Itoa(int(bp.ID)), map[string]any{"name": "minigame", "description": "d", "spec": bp.Spec}, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &bp))
		assert.Len(t, bp.Files, 2, "files kept when omitted")
		res = CallAPI("GET", "/api/network/blueprints", nil, admin)
		require.Equal(t, http.StatusOK, res.Code)
		assert.Contains(t, res.Body.String(), `"size":`)
	})

	t.Run("Declarative", func(t *testing.T) {
		res := CallAPI("GET", "/api/network/declarative", nil, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		assert.Contains(t, res.Header().Get("Content-Type"), "application/yaml")
		yaml := res.Body.String()
		assert.Contains(t, yaml, "apiVersion: fugu.network/v1")
		assert.NotContains(t, yaml, "abc123")

		res = CallAPI("POST", "/api/network/declarative/plan", map[string]any{"yaml": yaml}, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var plan network.DeclarativePlan
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &plan))
		assert.True(t, plan.NoOp, res.Body.String())

		res = CallAPI("POST", "/api/network/declarative/plan", map[string]any{"yaml": "apiVersion: fugu.network/v1\nkind: Network\nbogus: 1\n"}, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code)
		assert.Contains(t, res.Body.String(), "line 3")

		changed := "apiVersion: fugu.network/v1\nkind: Network\ngroups:\n  hub:\n    vars: { motd: Hub }\n  extra: {}\n"
		res = CallAPI("POST", "/api/network/declarative/plan", map[string]any{"yaml": changed}, admin)
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &plan))
		res = CallAPI("POST", "/api/network/declarative/apply", map[string]any{"yaml": changed, "planHash": "stale"}, admin)
		assert.Equal(t, http.StatusConflict, res.Code)
		res = CallAPI("POST", "/api/network/declarative/apply", map[string]any{"yaml": changed, "planHash": plan.Hash}, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var g models.NetworkGroup
		assert.NoError(t, db.Where("name = ?", "extra").First(&g).Error)
	})

	t.Run("Cleanup", func(t *testing.T) {
		res := CallAPIRaw("DELETE", "/api/network/configsets/"+strconv.Itoa(int(setID)), nil, admin)
		assert.Equal(t, http.StatusNoContent, res.Code)
		res = CallAPIRaw("DELETE", "/api/network/configsets/"+strconv.Itoa(int(setID)), nil, admin)
		assert.Equal(t, http.StatusNotFound, res.Code)
		res = CallAPIRaw("DELETE", "/api/network/blueprints/abc", nil, admin)
		assert.Equal(t, http.StatusNotFound, res.Code)
	})
}
