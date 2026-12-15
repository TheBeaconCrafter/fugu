package contract

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/web/api"
)

// Fugu: contract of the installation status page API (docs/features/status.md).

var statusTotalsShape = shape{
	"servers": "number", "running": "number", "stopped": "number", "installing": "number", "crashed": "number",
	"unknown": "number", "nodes": "number", "nodesOnline": "number", "users": "number", "playersOnline": "number",
	"playersKnown": "bool", "activeBackups": "number", "activeAutomationRuns": "number",
}

var statusNodeShape = shape{
	"id": "number", "name": "string", "nickname": "?string", "isLocal": "bool", "state": "string", "error": "?string",
	"version": "?string", "os": "?string", "arch": "?string", "startedAt": "?string", "host": "?object",
	"responseMs": "number", "servers": "number", "running": "number", "players": "number",
}

var statusServerShape = shape{
	"id": "string", "name": "string", "type": "string", "nodeId": "number", "state": "string",
	"cpu": "?number", "memory": "?number", "players": "?number", "maxPlayers": "?number", "startedAt": "?string",
	"backingUp": "?bool",
}

func TestContractStatus(t *testing.T) {
	// the seeded remote node (TEST-NET address) never answers; keep its timeout short
	previous := api.StatusNodeTimeout
	api.StatusNodeTimeout = 500 * time.Millisecond
	t.Cleanup(func() { api.StatusNodeTimeout = previous })

	t.Run("RequiresScope", func(t *testing.T) {
		expectStatus(t, call(t, http.MethodGet, "/api/status", nil, ""), http.StatusUnauthorized)
		expectStatus(t, call(t, http.MethodGet, "/api/status", nil, loginOnlyUser.Token), http.StatusForbidden)
		expectStatus(t, call(t, http.MethodGet, "/api/status", nil, serverUser.Token), http.StatusForbidden)
	})

	t.Run("Admin", func(t *testing.T) {
		start := time.Now()
		res := call(t, http.MethodGet, "/api/status", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		if elapsed := time.Since(start); elapsed > 5*time.Second {
			t.Errorf("status took %s with an unreachable node, the node timeout is 500ms", elapsed)
		}
		body := expectObject(t, res)
		assertShape(t, "$", body, shape{"generatedAt": "string", "panel": "object", "totals": "object", "nodes": "array", "servers": "array"})
		assertShape(t, "$.panel", asObject(t, "$.panel", body["panel"]), shape{"version": "string", "startedAt": "string"})
		totals := asObject(t, "$.totals", body["totals"])
		assertShape(t, "$.totals", totals, statusTotalsShape)
		if fmt.Sprint(totals["servers"]) != fmt.Sprint(totalServers) {
			t.Errorf("totals.servers = %v, want %d", totals["servers"], totalServers)
		}

		nodes := asArray(t, "$.nodes", body["nodes"])
		if len(nodes) != 2 {
			t.Fatalf("expected the local and the remote node, got %d", len(nodes))
		}
		for i, n := range nodes {
			obj := asObject(t, fmt.Sprintf("$.nodes[%d]", i), n)
			assertShape(t, fmt.Sprintf("$.nodes[%d]", i), obj, statusNodeShape)
			// the local daemon is disabled in these tests and the remote node is unreachable
			if obj["state"] != "offline" {
				t.Errorf("$.nodes[%d].state = %v, want offline", i, obj["state"])
			}
		}
		servers := asArray(t, "$.servers", body["servers"])
		if len(servers) != totalServers {
			t.Fatalf("expected %d servers, got %d", totalServers, len(servers))
		}
		for i, s := range servers {
			obj := asObject(t, fmt.Sprintf("$.servers[%d]", i), s)
			assertShape(t, fmt.Sprintf("$.servers[%d]", i), obj, statusServerShape)
			if obj["state"] != "unknown" {
				t.Errorf("$.servers[%d].state = %v, want unknown while every node is offline", i, obj["state"])
			}
		}
	})

	t.Run("ExplicitScope", func(t *testing.T) {
		viewer := newManagedUser(t, "contractstatusviewer", scopes.ScopeLogin, scopes.ScopeStatusView)
		expectStatus(t, call(t, http.MethodGet, "/api/status", nil, viewer.Token), http.StatusOK)
	})
}
