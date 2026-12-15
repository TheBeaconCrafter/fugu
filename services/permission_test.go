package services

import (
	"path/filepath"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type permissionFixture struct {
	db     *gorm.DB
	user   *models.User
	server *models.Server
}

func newPermissionFixture(tb testing.TB) *permissionFixture {
	tb.Helper()
	dsn := "file:" + filepath.Join(tb.TempDir(), "perms.db") + "?_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger:                                   logger.Default.LogMode(logger.Silent),
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	require.NoError(tb, err)
	sqlDb, err := db.DB()
	require.NoError(tb, err)
	sqlDb.SetMaxOpenConns(1)
	tb.Cleanup(func() { _ = sqlDb.Close() })
	require.NoError(tb, db.AutoMigrate(&models.Node{}, &models.Server{}, &models.User{}, &models.Permissions{}, &models.Client{}))

	f := &permissionFixture{
		db:     db,
		user:   &models.User{Username: "someone", Email: "someone@example.com", HashedPassword: "x"},
		server: &models.Server{Identifier: "ABCDEF12", Name: "server", Type: "generic"},
	}
	require.NoError(tb, db.Create(f.user).Error)
	require.NoError(tb, db.Create(f.server).Error)
	require.NoError(tb, db.Create(&models.Permissions{UserId: &f.user.ID, Scopes: []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeServerCreate}}).Error)
	require.NoError(tb, db.Create(&models.Permissions{UserId: &f.user.ID, ServerIdentifier: &f.server.Identifier, Scopes: []*scopes.Scope{scopes.ScopeServerConsole}}).Error)
	return f
}

func TestPermission_GetForUserAndServer(t *testing.T) {
	f := newPermissionFixture(t)
	ps := &Permission{DB: f.db}

	global, err := ps.GetForUserAndServer(f.user.ID, "")
	require.NoError(t, err)
	assert.NotZero(t, global.ID)
	assert.Nil(t, global.ServerIdentifier)
	assert.True(t, scopes.ContainsScope(global.Scopes, scopes.ScopeServerCreate))
	assert.False(t, scopes.ContainsScope(global.Scopes, scopes.ScopeServerConsole))

	server, err := ps.GetForUserAndServer(f.user.ID, f.server.Identifier)
	require.NoError(t, err)
	assert.NotZero(t, server.ID)
	assert.Equal(t, f.server.Identifier, *server.ServerIdentifier)
	assert.True(t, scopes.ContainsScope(server.Scopes, scopes.ScopeServerConsole))
	assert.True(t, scopes.ContainsScope(server.Scopes, scopes.ScopeServerView), "server sets always get view")

	//no permission set yet: an empty one ready to be saved
	missing, err := ps.GetForUserAndServer(f.user.ID, "OTHER")
	require.NoError(t, err)
	assert.Zero(t, missing.ID)
	assert.Equal(t, f.user.ID, *missing.UserId)
	assert.Equal(t, "OTHER", *missing.ServerIdentifier)
	assert.Empty(t, missing.Scopes)

	//saving a loaded set back (what the user edit endpoints do) keeps working without associations
	server.Scopes = append(server.Scopes, scopes.ScopeServerStart)
	require.NoError(t, ps.UpdatePermissions(server))
	server, err = ps.GetForUserAndServer(f.user.ID, f.server.Identifier)
	require.NoError(t, err)
	assert.True(t, scopes.ContainsScope(server.Scopes, scopes.ScopeServerStart))
}

func TestPermission_HasPermission(t *testing.T) {
	f := newPermissionFixture(t)
	ps := &Permission{DB: f.db}

	tests := []struct {
		name     string
		serverId string
		scope    *scopes.Scope
		want     bool
	}{
		{name: "global scope without server", scope: scopes.ScopeServerCreate, want: true},
		{name: "server scope without server", scope: scopes.ScopeServerConsole, want: false},
		{name: "server scope on server", serverId: f.server.Identifier, scope: scopes.ScopeServerConsole, want: true},
		{name: "global scope applies to server", serverId: f.server.Identifier, scope: scopes.ScopeServerCreate, want: true},
		{name: "server scope on other server", serverId: "OTHER", scope: scopes.ScopeServerConsole, want: false},
		{name: "missing scope", serverId: f.server.Identifier, scope: scopes.ScopeAdmin, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ps.HasPermission(f.user.ID, tt.serverId, tt.scope)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// BenchmarkPermissionCheck is the permission lookup every server API request makes (server and global set).
func BenchmarkPermissionCheck(b *testing.B) {
	f := newPermissionFixture(b)
	ps := &Permission{DB: f.db}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ps.GetForUserAndServer(f.user.ID, f.server.Identifier); err != nil {
			b.Fatal(err)
		}
		if _, err := ps.GetForUserAndServer(f.user.ID, ""); err != nil {
			b.Fatal(err)
		}
	}
}
