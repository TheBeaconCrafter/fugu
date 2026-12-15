package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Fugu: deleting a user with ?transferTo= (or bulk delete with transferTo) moves their server access to another
// user in the same transaction.

type transferFixture struct {
	db *gorm.DB
	t  *testing.T
}

func newTransferFixture(t *testing.T) *transferFixture {
	db, err := database.GetConnection()
	require.NoError(t, err)
	return &transferFixture{db: db, t: t}
}

func (f *transferFixture) user(name string, global []*scopes.Scope, servers map[string][]*scopes.Scope) *models.User {
	u := &models.User{Username: name, Email: name + "@transfer.example.com", HashedPassword: "x"}
	require.NoError(f.t, f.db.Create(u).Error)
	if global != nil {
		require.NoError(f.t, f.db.Create(&models.Permissions{UserId: &u.ID, Scopes: global}).Error)
	}
	for id, list := range servers {
		serverId := id
		require.NoError(f.t, f.db.Create(&models.Permissions{UserId: &u.ID, ServerIdentifier: &serverId, Scopes: list}).Error)
	}
	return u
}

func (f *transferFixture) session(u *models.User) string {
	token, err := createSession(f.db, u)
	require.NoError(f.t, err)
	return token
}

// serverScopes returns the user's per-server scopes as strings, by server identifier.
func (f *transferFixture) serverScopes(userId uint) map[string][]string {
	perms, err := services.ServerPermissionsOf(f.db, userId)
	require.NoError(f.t, err)
	result := map[string][]string{}
	for _, p := range perms {
		for _, s := range p.Scopes {
			result[*p.ServerIdentifier] = append(result[*p.ServerIdentifier], s.String())
		}
	}
	return result
}

func (f *transferFixture) exists(userId uint) bool {
	var count int64
	require.NoError(f.t, f.db.Model(&models.User{}).Where("id = ?", userId).Count(&count).Error)
	return count == 1
}

func (f *transferFixture) permRows(userId uint) int64 {
	var count int64
	require.NoError(f.t, f.db.Model(&models.Permissions{}).Where("user_id = ?", userId).Count(&count).Error)
	return count
}

func errorCode(t *testing.T, body []byte) string {
	var parsed struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &parsed)
	return parsed.Error.Code
}

func TestDeleteUserTransfer(t *testing.T) {
	f := newTransferFixture(t)
	admin, err := createSessionAdmin()
	require.NoError(t, err)

	t.Run("moves server access and merges scopes", func(t *testing.T) {
		from := f.user("xfer-from", []*scopes.Scope{scopes.ScopeLogin}, map[string][]*scopes.Scope{
			"xfer-srv-a": {scopes.ScopeServerConsole},
			"xfer-srv-b": {scopes.ScopeServerFileView},
		})
		to := f.user("xfer-to", []*scopes.Scope{scopes.ScopeLogin}, map[string][]*scopes.Scope{
			"xfer-srv-b": {scopes.ScopeServerStart},
		})

		res := CallAPI("DELETE", fmt.Sprintf("/api/users/%d?transferTo=%d", from.ID, to.ID), nil, admin)
		require.Equal(t, http.StatusNoContent, res.Code, res.Body.String())

		assert.False(t, f.exists(from.ID))
		assert.Zero(t, f.permRows(from.ID), "no permission rows are left for the deleted user")
		got := f.serverScopes(to.ID)
		assert.ElementsMatch(t, []string{"server.console", "server.view"}, got["xfer-srv-a"])
		assert.ElementsMatch(t, []string{"server.start", "server.files.view", "server.view"}, got["xfer-srv-b"])

		var transfer models.AuditLog
		require.NoError(t, f.db.Where("action = ? AND target_id = ?", "user.servers.transfer", fmt.Sprint(from.ID)).First(&transfer).Error)
		assert.Contains(t, transfer.Details, "xfer-srv-a")
		assert.Contains(t, transfer.Details, "xfer-to")
		var deleted models.AuditLog
		require.NoError(t, f.db.Where("action = ? AND target_id = ?", "user.delete", fmt.Sprint(from.ID)).First(&deleted).Error)
		assert.Contains(t, deleted.Details, "transferTo")
	})

	t.Run("delete without transferTo is unchanged", func(t *testing.T) {
		u := f.user("xfer-plain", []*scopes.Scope{scopes.ScopeLogin}, map[string][]*scopes.Scope{
			"xfer-srv-plain": {scopes.ScopeServerConsole},
		})
		res := CallAPI("DELETE", fmt.Sprintf("/api/users/%d", u.ID), nil, admin)
		require.Equal(t, http.StatusNoContent, res.Code, res.Body.String())
		assert.Empty(t, res.Body.Bytes())
		assert.False(t, f.exists(u.ID))
		assert.Zero(t, f.permRows(u.ID))

		var count int64
		require.NoError(t, f.db.Model(&models.Permissions{}).Where("server_identifier = ?", "xfer-srv-plain").Count(&count).Error)
		assert.Zero(t, count, "the server access is dropped, not moved")
		require.NoError(t, f.db.Model(&models.AuditLog{}).Where("action = ? AND target_id = ?", "user.servers.transfer", fmt.Sprint(u.ID)).Count(&count).Error)
		assert.Zero(t, count)
	})

	t.Run("invalid transferTo changes nothing", func(t *testing.T) {
		u := f.user("xfer-invalid", nil, map[string][]*scopes.Scope{"xfer-srv-inv": {scopes.ScopeServerConsole}})
		for _, q := range []string{"abc", "0", "999999", fmt.Sprint(u.ID)} {
			res := CallAPI("DELETE", fmt.Sprintf("/api/users/%d?transferTo=%s", u.ID, q), nil, admin)
			assert.Equal(t, http.StatusBadRequest, res.Code, q)
			assert.Equal(t, "ErrInvalidField", errorCode(t, res.Body.Bytes()), q)
		}
		assert.True(t, f.exists(u.ID))
		assert.Len(t, f.serverScopes(u.ID)["xfer-srv-inv"], 2)
	})

	t.Run("needs users.perms.edit", func(t *testing.T) {
		editor := f.user("xfer-editor", []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeUserInfoEdit, scopes.ScopeUserInfoView}, nil)
		victim := f.user("xfer-victim", nil, map[string][]*scopes.Scope{"xfer-srv-v": {scopes.ScopeServerConsole}})
		other := f.user("xfer-other", nil, nil)
		token := f.session(editor)

		res := CallAPI("DELETE", fmt.Sprintf("/api/users/%d?transferTo=%d", victim.ID, other.ID), nil, token)
		assert.Equal(t, http.StatusForbidden, res.Code, res.Body.String())
		assert.Equal(t, "ErrMissingScope", errorCode(t, res.Body.Bytes()))
		assert.True(t, f.exists(victim.ID))

		res = CallAPI("POST", "/api/users/bulk", map[string]interface{}{"action": "delete", "userIds": []uint{victim.ID}, "transferTo": other.ID}, token)
		assert.Equal(t, http.StatusForbidden, res.Code, res.Body.String())
		assert.True(t, f.exists(victim.ID))

		//the upstream delete keeps working with users.info.edit alone
		res = CallAPI("DELETE", fmt.Sprintf("/api/users/%d", victim.ID), nil, token)
		assert.Equal(t, http.StatusNoContent, res.Code, res.Body.String())
		assert.False(t, f.exists(victim.ID))
	})

	t.Run("non-admin cannot grant server scopes they lack", func(t *testing.T) {
		editor := f.user("xfer-limited", []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeUserInfoEdit, scopes.ScopeUserPermsEdit}, map[string][]*scopes.Scope{
			"xfer-srv-l": {scopes.ScopeServerConsole},
		})
		victim := f.user("xfer-limited-victim", nil, map[string][]*scopes.Scope{"xfer-srv-l": {scopes.ScopeServerFileEdit}})
		other := f.user("xfer-limited-other", nil, nil)
		token := f.session(editor)

		res := CallAPI("DELETE", fmt.Sprintf("/api/users/%d?transferTo=%d", victim.ID, other.ID), nil, token)
		assert.Equal(t, http.StatusForbidden, res.Code, res.Body.String())
		assert.True(t, f.exists(victim.ID))
		assert.Empty(t, f.serverScopes(other.ID))

		//scopes the editor holds on the server can be moved
		easy := f.user("xfer-limited-easy", nil, map[string][]*scopes.Scope{"xfer-srv-l": {scopes.ScopeServerConsole}})
		res = CallAPI("DELETE", fmt.Sprintf("/api/users/%d?transferTo=%d", easy.ID, other.ID), nil, token)
		assert.Equal(t, http.StatusNoContent, res.Code, res.Body.String())
		assert.ElementsMatch(t, []string{"server.console", "server.view"}, f.serverScopes(other.ID)["xfer-srv-l"])
	})

	t.Run("cannot delete yourself with a transfer", func(t *testing.T) {
		editor := f.user("xfer-self", []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeUserInfoEdit, scopes.ScopeUserPermsEdit}, nil)
		other := f.user("xfer-self-other", nil, nil)
		res := CallAPI("DELETE", fmt.Sprintf("/api/users/%d?transferTo=%d", editor.ID, other.ID), nil, f.session(editor))
		assert.Equal(t, http.StatusBadRequest, res.Code)
		assert.Equal(t, "ErrCannotModifySelf", errorCode(t, res.Body.Bytes()))
		assert.True(t, f.exists(editor.ID))
	})

	t.Run("bulk delete with transfer", func(t *testing.T) {
		a := f.user("xfer-bulk-a", nil, map[string][]*scopes.Scope{"xfer-srv-ba": {scopes.ScopeServerConsole}})
		b := f.user("xfer-bulk-b", nil, map[string][]*scopes.Scope{"xfer-srv-bb": {scopes.ScopeServerStop}, "xfer-srv-ba": {scopes.ScopeServerStart}})
		to := f.user("xfer-bulk-to", nil, nil)

		res := CallAPI("POST", "/api/users/bulk", map[string]interface{}{"action": "delete", "userIds": []uint{a.ID, to.ID}, "transferTo": to.ID}, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code, "the target cannot be deleted in the same call")
		res = CallAPI("POST", "/api/users/bulk", map[string]interface{}{"action": "suspend", "userIds": []uint{a.ID}, "transferTo": to.ID}, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code, "transferTo only goes with delete")
		res = CallAPI("POST", "/api/users/bulk", map[string]interface{}{"action": "delete", "userIds": []uint{a.ID}, "transferTo": 999999}, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code)
		assert.True(t, f.exists(a.ID))

		res = CallAPI("POST", "/api/users/bulk", map[string]interface{}{"action": "delete", "userIds": []uint{a.ID, b.ID}, "transferTo": to.ID}, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		resp := &models.BulkUserResponse{}
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), resp))
		assert.Equal(t, 2, resp.Succeeded)
		assert.False(t, f.exists(a.ID))
		assert.False(t, f.exists(b.ID))
		got := f.serverScopes(to.ID)
		assert.ElementsMatch(t, []string{"server.console", "server.start", "server.view"}, got["xfer-srv-ba"])
		assert.ElementsMatch(t, []string{"server.stop", "server.view"}, got["xfer-srv-bb"])
	})
}
