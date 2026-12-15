package services

import (
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTransferServerAccess(t *testing.T) {
	db, from := newProfileDb(t)
	to := &models.User{Username: "touser", Email: "to@example.com", HashedPassword: "x"}
	require.NoError(t, db.Create(to).Error)
	a, b := "srv-a", "srv-b"
	require.NoError(t, db.Create(&models.Permissions{UserId: &from.ID, Scopes: []*scopes.Scope{scopes.ScopeLogin}}).Error)
	require.NoError(t, db.Create(&models.Permissions{UserId: &from.ID, ServerIdentifier: &a, Scopes: []*scopes.Scope{scopes.ScopeServerConsole}}).Error)
	require.NoError(t, db.Create(&models.Permissions{UserId: &from.ID, ServerIdentifier: &b, Scopes: []*scopes.Scope{scopes.ScopeServerStop}}).Error)
	require.NoError(t, db.Create(&models.Permissions{UserId: &to.ID, ServerIdentifier: &b, Scopes: []*scopes.Scope{scopes.ScopeServerStart}}).Error)

	servers, err := TransferServerAccess(db, from.ID, to.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"srv-a", "srv-b"}, servers)

	left, err := ServerPermissionsOf(db, from.ID)
	require.NoError(t, err)
	assert.Empty(t, left)
	global, err := (&Permission{DB: db}).GetForUserAndServer(from.ID, "")
	require.NoError(t, err)
	assert.True(t, scopes.ContainsScope(global.Scopes, scopes.ScopeLogin), "global scopes are not moved")

	moved, err := ServerPermissionsOf(db, to.ID)
	require.NoError(t, err)
	require.Len(t, moved, 2)
	assert.ElementsMatch(t, []string{"server.console", "server.view"}, scopeStrings(moved[0].Scopes))
	assert.ElementsMatch(t, []string{"server.start", "server.stop", "server.view"}, scopeStrings(moved[1].Scopes))
}

func scopeStrings(list []*scopes.Scope) []string {
	out := make([]string, len(list))
	for k, v := range list {
		out[k] = v.String()
	}
	return out
}
