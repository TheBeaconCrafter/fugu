package database

import (
	"path/filepath"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGrantServerSoftwareScopes(t *testing.T) {
	db := openTestDb(t, "file:"+filepath.Join(t.TempDir(), "perms.db")+"?_foreign_keys=0")
	require.NoError(t, db.AutoMigrate(&models.Permissions{}))
	server := "abcd1234"
	owner, sub, global := uint(1), uint(2), uint(3)
	insert := func(user uint, srv *string, raw string) uint {
		res := db.Exec("INSERT INTO permissions (user_id, server_identifier, scopes) VALUES (?, ?, ?)", user, srv, raw)
		require.NoError(t, res.Error)
		var id uint
		require.NoError(t, db.Raw("SELECT MAX(id) FROM permissions").Scan(&id).Error)
		return id
	}
	ownerRow := insert(owner, &server, "server.view,server.files.view,server.files.edit,server.users.view,server.users.edit")
	subRow := insert(sub, &server, "server.view,server.console")
	globalRow := insert(global, nil, "login,server.users.edit,server.files.edit")
	already := insert(sub, &server, "server.view,server.files.edit,server.users.edit,server.software.view")

	require.NoError(t, grantServerSoftwareScopes(db))
	require.NoError(t, grantServerSoftwareScopes(db), "running it again changes nothing")

	scopesOf := func(id uint) string {
		var raw string
		require.NoError(t, db.Raw("SELECT scopes FROM permissions WHERE id = ?", id).Scan(&raw).Error)
		return raw
	}
	assert.Equal(t, "server.view,server.files.view,server.files.edit,server.users.view,server.users.edit,server.software.view,server.software.edit", scopesOf(ownerRow))
	assert.Equal(t, "server.view,server.console", scopesOf(subRow), "sub-users are granted in the Users tab")
	assert.Equal(t, "login,server.users.edit,server.files.edit", scopesOf(globalRow), "global rows are left alone")
	assert.Equal(t, "server.view,server.files.edit,server.users.edit,server.software.view,server.software.edit", scopesOf(already))
}

func TestGrantServerSoftwareScopesToUsers(t *testing.T) {
	db := openTestDb(t, "file:"+filepath.Join(t.TempDir(), "perms.db")+"?_foreign_keys=0")
	require.NoError(t, db.AutoMigrate(&models.Permissions{}))
	server := "abcd1234"
	insert := func(user uint, srv *string, raw string) uint {
		require.NoError(t, db.Exec("INSERT INTO permissions (user_id, server_identifier, scopes) VALUES (?, ?, ?)", user, srv, raw).Error)
		var id uint
		require.NoError(t, db.Raw("SELECT MAX(id) FROM permissions").Scan(&id).Error)
		return id
	}
	sub := insert(2, &server, "server.view,server.console")
	viewOnly := insert(3, &server, "server.view,server.software.view")
	noAccess := insert(4, &server, "server.console")
	global := insert(5, nil, "login,server.view")

	require.NoError(t, grantServerSoftwareScopesToUsers(db))
	require.NoError(t, grantServerSoftwareScopesToUsers(db), "running it again changes nothing")

	scopesOf := func(id uint) string {
		var raw string
		require.NoError(t, db.Raw("SELECT scopes FROM permissions WHERE id = ?", id).Scan(&raw).Error)
		return raw
	}
	assert.Equal(t, "server.view,server.console,server.software.view,server.software.edit", scopesOf(sub))
	assert.Equal(t, "server.view,server.software.view", scopesOf(viewOnly), "a choice made by hand is kept")
	assert.Equal(t, "server.console", scopesOf(noAccess), "rows without server.view are left alone")
	assert.Equal(t, "login,server.view", scopesOf(global), "global rows are left alone")
}
