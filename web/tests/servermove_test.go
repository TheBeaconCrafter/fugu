package tests

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/servermove"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Fugu: server moves (docs/features/server-move.md) through the API. The move itself is covered by the
// servermove package tests and the two-node end-to-end test; here: who may use the routes, what they answer and
// what the panel refuses while a server moves.

// closedPort returns a local port nothing listens on.
func closedPort(t *testing.T) uint16 {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := l.Addr().(*net.TCPAddr).Port
	require.NoError(t, l.Close())
	return uint16(port)
}

func TestServerMoveAPI(t *testing.T) {
	db, err := database.GetConnection()
	require.NoError(t, err)
	admin, err := createSessionAdmin()
	require.NoError(t, err)

	const id = "mvapi001"
	srv := &models.Server{Identifier: id, Name: "MoveApi", Type: "minecraft-java", IP: "0.0.0.0", Port: 25598}
	require.NoError(t, db.Create(srv).Error)

	port := closedPort(t)
	down := &models.Node{Name: "moveDownNode", PublicHost: "127.0.0.1", PrivateHost: "127.0.0.1",
		PublicPort: port, PrivatePort: port, SFTPPort: closedPort(t), Secret: "move-down-node-secret"}
	require.NoError(t, db.Create(down).Error)

	// a server owner with every server scope, including server.admin, and a user without any
	f := newTransferFixture(t)
	owner := f.user("moveOwner", []*scopes.Scope{scopes.ScopeLogin}, map[string][]*scopes.Scope{id: {scopes.ScopeServerAdmin, scopes.ScopeServerView}})
	ownerSession := f.session(owner)
	plain := f.user("movePlain", []*scopes.Scope{scopes.ScopeLogin}, nil)
	plainSession := f.session(plain)

	old := &models.ServerMove{Kind: models.ServerMoveKindMove, ServerID: id, ServerName: "MoveApi", SourceNodeID: down.ID,
		SourceNodeName: down.Name, TargetNodeID: 0, TargetNodeName: "LocalNode", Status: models.ServerMoveStatusFailed,
		Error: "the target node did not answer", Log: "first\nsecond", StartedAt: time.Now().Add(-time.Minute)}
	require.NoError(t, db.Create(old).Error)

	r := servermove.New(db)
	prev := servermove.Started()
	servermove.SetDefault(r)
	t.Cleanup(func() {
		r.Stop()
		r.Wait()
		servermove.SetDefault(prev)
		db.Where("server_id = ?", id).Delete(&models.ServerMove{})
		db.Where("identifier = ?", id).Delete(&models.Server{})
		db.Delete(down)
	})

	routes := []struct{ method, path string }{
		{"GET", "/api/moves"},
		{"GET", "/api/moves?serverId=" + id},
		{"POST", "/api/moves"},
		{"POST", "/api/moves/check"},
		{"GET", fmt.Sprintf("/api/moves/%d", old.ID)},
		{"POST", fmt.Sprintf("/api/moves/%d/rollback", old.ID)},
		{"POST", fmt.Sprintf("/api/moves/%d/cleanup", old.ID)},
	}
	body := map[string]any{"serverId": id, "nodeId": down.ID}

	t.Run("OnlyPanelAdmins", func(t *testing.T) {
		for _, rt := range routes {
			assert.Equal(t, http.StatusUnauthorized, CallAPI(rt.method, rt.path, body, "").Code, rt.path)
			assert.Equal(t, http.StatusForbidden, CallAPI(rt.method, rt.path, body, ownerSession).Code, "owner: %s %s", rt.method, rt.path)
			assert.Equal(t, http.StatusForbidden, CallAPI(rt.method, rt.path, body, plainSession).Code, "plain: %s %s", rt.method, rt.path)
		}
		var count int64
		require.NoError(t, db.Model(&models.ServerMove{}).Where("server_id = ?", id).Count(&count).Error)
		assert.Equal(t, int64(1), count, "nothing was started")
	})

	t.Run("NetworkMoveOnlyForPanelAdmins", func(t *testing.T) {
		_ = config.NetworkEnabled.Set(true, false)
		defer func() { _ = config.NetworkEnabled.Set(false, false) }()
		editor := f.user("moveNetEditor", []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeNetworkView, scopes.ScopeNetworkEdit,
			scopes.ScopeNetworkServersCreate, scopes.ScopeServerCreate, scopes.ScopeServerDelete}, nil)
		editorSession := f.session(editor)
		req := map[string]any{"action": "move", "request": map[string]any{"server": id, "nodeId": down.ID}}
		assert.Equal(t, http.StatusForbidden, CallAPI("POST", "/api/network/plan", req, editorSession).Code)
		assert.Equal(t, http.StatusForbidden, CallAPI("POST", "/api/network/jobs", req, editorSession).Code)
		// an admin gets past the scope check (the plan then fails: the node is down)
		res := CallAPI("POST", "/api/network/plan", req, admin)
		assert.NotEqual(t, http.StatusForbidden, res.Code, res.Body.String())
	})

	t.Run("ServerApiShowsNothingAboutMoves", func(t *testing.T) {
		res := CallAPI("GET", "/api/servers/"+id, nil, ownerSession)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		assert.NotContains(t, res.Body.String(), "moves")
	})

	t.Run("ListAndGet", func(t *testing.T) {
		res := CallAPI("GET", "/api/moves?serverId="+id, nil, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var list []models.ServerMoveView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &list))
		require.Len(t, list, 1)
		assert.Equal(t, old.ID, list[0].ID)
		assert.Equal(t, []string{"first", "second"}, list[0].Log)
		assert.Equal(t, []string{}, list[0].Warnings)
		assert.False(t, list[0].CanRollback, "a failed move cannot be rolled back")
		assert.False(t, list[0].CanCleanup)

		res = CallAPI("GET", fmt.Sprintf("/api/moves/%d", old.ID), nil, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		assert.Equal(t, http.StatusNotFound, CallAPI("GET", "/api/moves/999999", nil, admin).Code)
		assert.Equal(t, http.StatusBadRequest, CallAPI("GET", "/api/moves/abc", nil, admin).Code)
	})

	t.Run("Check", func(t *testing.T) {
		res := CallAPI("POST", "/api/moves/check", body, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var chk servermove.Check
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &chk))
		assert.False(t, chk.Ready)
		assert.Equal(t, uint(0), chk.Source.ID)
		assert.Equal(t, down.ID, chk.Target.ID)
		require.NotEmpty(t, chk.Problems)
		assert.Contains(t, chk.Problems[0], "cannot be reached")

		res = CallAPI("POST", "/api/moves/check", map[string]any{"serverId": id, "nodeId": 0}, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &chk))
		assert.False(t, chk.Ready)
		assert.Contains(t, chk.Problems[0], "already on")

		assert.Equal(t, http.StatusNotFound, CallAPI("POST", "/api/moves/check", map[string]any{"serverId": "nosuchsv", "nodeId": down.ID}, admin).Code)
		assert.Equal(t, http.StatusBadRequest, CallAPI("POST", "/api/moves/check", map[string]any{"nodeId": down.ID}, admin).Code)
		assert.Equal(t, http.StatusBadRequest, CallAPI("POST", "/api/moves/check", map[string]any{"serverId": id, "nodeId": 987654}, admin).Code)
	})

	t.Run("StartRefusals", func(t *testing.T) {
		res := CallAPI("POST", "/api/moves", body, admin)
		assert.Equal(t, http.StatusConflict, res.Code, res.Body.String())
		assert.Equal(t, "ErrMoveNotPossible", errorCode(t, res.Body.Bytes()))

		res = CallAPI("POST", "/api/moves", map[string]any{"serverId": id, "nodeId": 0}, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code, res.Body.String())
		assert.Equal(t, "ErrMoveSameNode", errorCode(t, res.Body.Bytes()))

		res = CallAPI("POST", fmt.Sprintf("/api/moves/%d/rollback", old.ID), nil, admin)
		assert.Equal(t, http.StatusConflict, res.Code, res.Body.String())
		assert.Equal(t, "ErrMoveNotReversible", errorCode(t, res.Body.Bytes()))

		res = CallAPI("POST", fmt.Sprintf("/api/moves/%d/cleanup", old.ID), nil, admin)
		assert.Equal(t, http.StatusConflict, res.Code, res.Body.String())
		assert.Equal(t, "ErrMoveCleanupRefused", errorCode(t, res.Body.Bytes()))

		assert.Equal(t, http.StatusNotFound, CallAPI("POST", "/api/moves/999999/rollback", nil, admin).Code)
		assert.Equal(t, http.StatusNotFound, CallAPI("POST", "/api/moves/999999/cleanup", nil, admin).Code)
	})

	t.Run("PanelRefusesChangesWhileMoving", func(t *testing.T) {
		release, ok := services.MarkServerMoving(id)
		require.True(t, ok)
		defer release()

		for _, rt := range []struct{ method, path string }{
			{"POST", "/api/servers/" + id + "/start"},
			{"POST", "/api/servers/" + id + "/stop"},
			{"POST", "/api/servers/" + id + "/flags"},
			{"PUT", "/api/servers/" + id + "/file/server.properties"},
			{"POST", "/api/servers/" + id + "/console"},
		} {
			res := CallAPI(rt.method, rt.path, map[string]any{}, admin)
			assert.Equal(t, http.StatusConflict, res.Code, "%s %s: %s", rt.method, rt.path, res.Body.String())
			assert.Equal(t, "ErrServerMoving", errorCode(t, res.Body.Bytes()), rt.path)
		}

		res := CallAPI("DELETE", "/api/servers/"+id, nil, admin)
		assert.Equal(t, http.StatusConflict, res.Code, res.Body.String())

		// reading still works
		res = CallAPI("GET", "/api/servers/"+id, nil, admin)
		assert.Equal(t, http.StatusOK, res.Code, res.Body.String())

		// a second move of the same server is refused
		res = CallAPI("POST", "/api/moves/check", body, admin)
		require.Equal(t, http.StatusOK, res.Code)
		assert.Contains(t, res.Body.String(), "already running")
	})
}
