package tests

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3"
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

// TestNetworkProxyAPI covers GET /access, GET /ports, POST /servers and the extra scopes of spinup and teardown,
// against the real router with fake servers and a fake inventory (one Velocity proxy without BeaconLabs).
func TestNetworkProxyAPI(t *testing.T) {
	admin, err := createSessionAdmin()
	require.NoError(t, err)
	db, err := database.GetConnection()
	require.NoError(t, err)

	// a user with network.edit but neither network.servers.create nor server.create
	editor := &models.User{Username: "networkEditor", Email: "network-editor@example.com"}
	require.NoError(t, editor.SetPassword("networkEditorPass1"))
	require.NoError(t, db.Create(editor).Error)
	require.NoError(t, db.Create(&models.Permissions{UserId: &editor.ID,
		Scopes: []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeNetworkView, scopes.ScopeNetworkEdit}}).Error)
	editorSession, err := createSession(db, editor)
	require.NoError(t, err)

	fakes := networktest.NewEnv(t)
	node := models.LocalNode.ID
	fakes.Servers.Add(&models.Server{Identifier: "netprox1", Name: "proxy", RawNodeID: &node, Port: 25577}, &pufferpanel.Server{})
	fakes.Servers.SetRunning("netprox1", true, 0)
	fakes.Files.Put("netprox1", "velocity.toml", "player-info-forwarding-mode = \"modern\"\nforwarding-secret-file = \"forwarding.secret\"\n\n[servers]\nlobby = \"127.0.0.1:25566\"\ntry = [\n  \"lobby\"\n]\n")
	fakes.Files.Put("netprox1", "forwarding.secret", "apisecret")
	env := &network.Env{DB: db, Files: fakes.Files, Servers: fakes.Servers}
	runner := network.NewRunner(env, func() int { return 2 })

	prevRunner, prevInv := api.NetworkRunner, network.BuildInventory
	api.NetworkRunner = func(*gorm.DB) *network.Runner { return runner }
	network.BuildInventory = func(ctx context.Context, e *network.Env) (*network.Inventory, error) {
		inv := &network.Inventory{}
		servers, _ := e.Servers.List(ctx)
		for _, s := range servers {
			role := network.RoleBackend
			if s.Identifier == "netprox1" {
				role = network.RoleProxy
			}
			name := s.Name
			var m models.NetworkMember
			if e.DB.First(&m, "server_id = ?", s.Identifier).Error == nil && m.ProxyName != "" {
				name = m.ProxyName
			}
			inv.Members = append(inv.Members, network.MemberView{ServerID: s.Identifier, Name: s.Name, ProxyName: name, Role: role, Port: int(s.Port)})
		}
		data, _ := e.Files.ReadFile(ctx, "netprox1", "velocity.toml", 1<<20)
		p := network.ProxyView{ServerID: "netprox1", Name: "proxy", Software: network.SoftwareVelocity, Running: true}
		cfg, err := network.ParseVelocityConfig(data)
		if err != nil {
			return nil, err
		}
		p.Servers = cfg.Servers
		inv.Proxies = []network.ProxyView{p}
		return inv, nil
	}
	// GET /access reads the cached inventory: drop what other tests cached
	network.InvalidateInventory()
	require.NoError(t, config.NetworkEnabled.Set(true, false))
	t.Cleanup(func() {
		runner.Stop()
		network.InvalidateInventory()
		api.NetworkRunner, network.BuildInventory = prevRunner, prevInv
		_ = config.NetworkEnabled.Set(false, false)
	})

	t.Run("ScopeCheck", func(t *testing.T) {
		for _, action := range []string{"spinup", "teardown"} {
			res := CallAPI("POST", "/api/network/plan", map[string]any{"action": action, "request": map[string]any{"name": "x"}}, editorSession)
			assert.Equal(t, http.StatusForbidden, res.Code, action)
			res = CallAPI("POST", "/api/network/jobs", map[string]any{"action": action, "request": map[string]any{"name": "x"}}, editorSession)
			assert.Equal(t, http.StatusForbidden, res.Code, action)
		}
		res := CallAPI("POST", "/api/network/servers", map[string]any{"name": "x"}, editorSession)
		assert.Equal(t, http.StatusForbidden, res.Code)
		// network.edit is enough for power plans and reading access
		res = CallAPI("POST", "/api/network/plan", map[string]any{"action": "power", "request": map[string]any{"servers": []string{"proxy"}, "action": "restart"}}, editorSession)
		assert.Equal(t, http.StatusOK, res.Code, res.Body.String())
		res = CallAPI("GET", "/api/network/access", nil, editorSession)
		assert.Equal(t, http.StatusOK, res.Code, res.Body.String())
	})

	t.Run("Access", func(t *testing.T) {
		fakes.Files.Put("netprox1", "plugins/luckperms/config.yml", "server: proxy\nstorage-method: YAML\n")
		fakes.Files.Put("netprox1", "plugins/luckperms/yaml-storage/groups/vip.yml", "name: vip\npermissions:\n- beaconlabs.server.lobby\n")
		res := CallAPI("GET", "/api/network/access", nil, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var view network.AccessView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &view))
		require.Len(t, view.Proxies, 1)
		assert.False(t, view.Proxies[0].BeaconLabs)
		require.Len(t, view.Entries, 1)
		assert.Equal(t, "lobby", view.Entries[0].Name)
		assert.Equal(t, network.AccessDefault, view.Entries[0].Rule)
		assert.Equal(t, []string{"netprox1"}, view.Entries[0].Proxies)
		assert.True(t, view.Proxies[0].LuckPermsReadable)
		assert.Equal(t, "global and server=proxy", view.Proxies[0].LuckPermsContext)
		assert.Equal(t, "netprox1", view.LuckPermsProxy)
		assert.Equal(t, []string{"vip"}, view.LuckPermsGroups)
		assert.True(t, view.Entries[0].GroupsKnown)
		assert.NotNil(t, view.InventoryAt)
		assert.Contains(t, res.Body.String(), `"inheritedGroups":[]`)
	})

	t.Run("Ports", func(t *testing.T) {
		res := CallAPI("GET", "/api/network/ports?count=3", nil, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var view network.PortsView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &view))
		assert.Len(t, view.Ports, 3)
		assert.Equal(t, "25600-25799", view.Range)
		assert.Equal(t, models.LocalNode.Name, view.NodeName)
		res = CallAPI("GET", "/api/network/ports?count=x", nil, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code)
		res = CallAPI("GET", "/api/network/ports?node=nosuchnode", nil, admin)
		assert.Equal(t, http.StatusNotFound, res.Code)
	})

	t.Run("SpinUpAndTeardown", func(t *testing.T) {
		res := CallAPI("POST", "/api/network/servers", map[string]any{"name": "Bad Name", "spec": map[string]any{}}, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code, res.Body.String())
		res = CallAPI("POST", "/api/network/servers", map[string]any{"name": "apitest", "spec": map[string]any{}, "planHash": "stale"}, admin)
		assert.Equal(t, http.StatusConflict, res.Code)

		body := map[string]any{"name": "apitest", "spec": map[string]any{"software": map[string]any{"type": "paper", "version": "1.21.4"}, "memory": 1024},
			"temporary": map[string]any{"minutes": 60}}
		res = CallAPI("POST", "/api/network/plan", map[string]any{"action": "spinup", "request": body}, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var plan network.Plan
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &plan))
		assert.NotContains(t, res.Body.String(), "apisecret")
		body["planHash"] = plan.Hash

		res = CallAPI("POST", "/api/network/servers", body, admin)
		require.Equal(t, http.StatusAccepted, res.Code, res.Body.String())
		var job network.JobView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &job))
		assert.Equal(t, "spinup", job.Action)
		assert.Equal(t, "spin up apitest", job.Summary)
		runner.Wait()
		res = CallAPI("GET", "/api/network/jobs/"+strconv.Itoa(int(job.ID)), nil, admin)
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &job))
		require.Equal(t, network.StatusSuccess, job.Status, job.Steps)

		created := fakes.Servers.Created[len(fakes.Servers.Created)-1]
		assert.NotZero(t, created.OwnerID)
		toml, _ := fakes.Files.Get("netprox1", "velocity.toml")
		assert.Contains(t, toml, "apitest = \"127.0.0.1:")
		var member models.NetworkMember
		require.NoError(t, db.First(&member, "proxy_name = ?", "apitest").Error)
		assert.True(t, member.CreatedByNetwork)
		assert.NotNil(t, member.TemporaryUntil)

		res = CallAPI("POST", "/api/network/jobs", map[string]any{"action": "teardown", "request": map[string]any{"servers": []string{"apitest"}}}, admin)
		require.Equal(t, http.StatusAccepted, res.Code, res.Body.String())
		runner.Wait()
		toml, _ = fakes.Files.Get("netprox1", "velocity.toml")
		assert.NotContains(t, toml, "apitest")
		assert.Error(t, db.First(&member, "proxy_name = ?", "apitest").Error)
	})
}
