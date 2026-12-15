package middleware

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "fugu-middleware-test")
	if err != nil {
		panic(err)
	}
	_ = config.DatabaseDialect.Set("sqlite3", false)
	_ = config.DatabaseUrl.Set("file:"+filepath.Join(dir, "middleware.db"), false)
	code := m.Run()
	database.Close()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

type permissionFixture struct {
	db       *gorm.DB
	user     *models.User
	other    *models.User
	serverId string
	otherId  string
}

func newPermissionFixture(t *testing.T) *permissionFixture {
	t.Helper()
	db, err := database.GetConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.Node{}, &models.Server{}, &models.User{}, &models.Permissions{}, &models.Client{}))
	require.NoError(t, db.Exec("DELETE FROM permissions").Error)
	require.NoError(t, db.Exec("DELETE FROM servers").Error)
	require.NoError(t, db.Exec("DELETE FROM users").Error)

	f := &permissionFixture{
		db:       db,
		user:     &models.User{Username: "someone", Email: "someone@example.com", HashedPassword: "x"},
		other:    &models.User{Username: "nobodyatall", Email: "nobody@example.com", HashedPassword: "x"},
		serverId: "AAAAAAAA",
		otherId:  "BBBBBBBB",
	}
	require.NoError(t, db.Create(f.user).Error)
	require.NoError(t, db.Create(f.other).Error)
	for _, id := range []string{f.serverId, f.otherId} {
		require.NoError(t, db.Create(&models.Server{Identifier: id, Name: "server " + id, Type: "generic"}).Error)
	}
	//global: login and server.create; on serverId: console
	require.NoError(t, db.Create(&models.Permissions{UserId: &f.user.ID, Scopes: []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeServerCreate}}).Error)
	require.NoError(t, db.Create(&models.Permissions{UserId: &f.user.ID, ServerIdentifier: &f.serverId, Scopes: []*scopes.Scope{scopes.ScopeServerView, scopes.ScopeServerConsole}}).Error)
	//the other user has console (and, oddly, server.create) on the other server only: neither may leak to the
	//first user, and server.create on a server must not count as global
	require.NoError(t, db.Create(&models.Permissions{UserId: &f.other.ID, ServerIdentifier: &f.otherId, Scopes: []*scopes.Scope{scopes.ScopeServerConsole, scopes.ScopeServerCreate}}).Error)
	return f
}

// call runs RequiresPermission for a request by user (nil: no user) on serverId and returns the status code and
// if the request got through to the handler.
func call(user *models.User, serverId string, perm *scopes.Scope) (int, bool) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	reached := false
	handler := func(c *gin.Context) {
		reached = true
		c.Status(http.StatusNoContent)
	}
	setUser := func(c *gin.Context) {
		if user != nil {
			c.Set("user", user)
		}
	}
	router.GET("/global", setUser, RequiresPermission(perm), handler)
	router.GET("/server/:serverId", setUser, RequiresPermission(perm), handler)

	path := "/global"
	if serverId != "" {
		path = "/server/" + serverId
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w.Code, reached
}

func TestRequiresPermission(t *testing.T) {
	f := newPermissionFixture(t)

	tests := []struct {
		name     string
		user     *models.User
		serverId string
		perm     *scopes.Scope
		want     int
	}{
		{name: "global scope", user: f.user, perm: scopes.ScopeServerCreate, want: http.StatusNoContent},
		{name: "missing global scope", user: f.user, perm: scopes.ScopeAdmin, want: http.StatusForbidden},
		{name: "server scope on its server", user: f.user, serverId: f.serverId, perm: scopes.ScopeServerConsole, want: http.StatusNoContent},
		{name: "global scope applies to a server", user: f.user, serverId: f.serverId, perm: scopes.ScopeServerCreate, want: http.StatusNoContent},
		{name: "global scope applies to a server without a server set", user: f.user, serverId: f.otherId, perm: scopes.ScopeServerCreate, want: http.StatusNoContent},
		{name: "server scope on another server", user: f.user, serverId: f.otherId, perm: scopes.ScopeServerConsole, want: http.StatusForbidden},
		{name: "missing server scope", user: f.user, serverId: f.serverId, perm: scopes.ScopeServerStart, want: http.StatusForbidden},
		{name: "user without global permissions", user: f.other, perm: scopes.ScopeLogin, want: http.StatusForbidden},
		{name: "scope of a server set is not global", user: f.other, perm: scopes.ScopeServerCreate, want: http.StatusForbidden},
		{name: "user with server permissions only", user: f.other, serverId: f.otherId, perm: scopes.ScopeServerConsole, want: http.StatusNoContent},
		{name: "unknown server", user: f.user, serverId: "CCCCCCCC", perm: scopes.ScopeServerConsole, want: http.StatusForbidden},
		{name: "no user", serverId: f.serverId, perm: scopes.ScopeServerConsole, want: http.StatusForbidden},
		{name: "server scope on a route without server", user: f.user, perm: scopes.ScopeServerConsole, want: http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, reached := call(tt.user, tt.serverId, tt.perm)
			assert.Equal(t, tt.want, code)
			assert.Equal(t, tt.want == http.StatusNoContent, reached)
		})
	}
}

func TestRequiresPermission_OneQuery(t *testing.T) {
	f := newPermissionFixture(t)
	count := 0
	const name = "test:count_queries"
	require.NoError(t, f.db.Callback().Query().After("gorm:query").Register(name, func(*gorm.DB) { count++ }))
	defer func() { _ = f.db.Callback().Query().Remove(name) }()

	code, _ := call(f.user, f.serverId, scopes.ScopeServerCreate)
	assert.Equal(t, http.StatusNoContent, code)
	assert.Equal(t, 1, count, "server and global permission sets are read with one query")
}

func TestRequiresAnyPermission(t *testing.T) {
	f := newPermissionFixture(t)
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name     string
		serverId string
		perms    []*scopes.Scope
		want     int
	}{
		{name: "one of the global scopes", perms: []*scopes.Scope{scopes.ScopeAdmin, scopes.ScopeServerCreate}, want: http.StatusNoContent},
		{name: "none of the global scopes", perms: []*scopes.Scope{scopes.ScopeAdmin, scopes.ScopeUserInfoEdit}, want: http.StatusForbidden},
		{name: "server scope or global scope on a server", serverId: f.serverId, perms: []*scopes.Scope{scopes.ScopeServerStart, scopes.ScopeServerConsole}, want: http.StatusNoContent},
		{name: "none on another server", serverId: f.otherId, perms: []*scopes.Scope{scopes.ScopeServerStart, scopes.ScopeServerConsole}, want: http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := gin.New()
			reached := false
			setUser := func(c *gin.Context) { c.Set("user", f.user) }
			handler := func(c *gin.Context) {
				reached = true
				c.Status(http.StatusNoContent)
			}
			router.GET("/global", setUser, RequiresAnyPermission(tt.perms...), handler)
			router.GET("/server/:serverId", setUser, RequiresAnyPermission(tt.perms...), handler)
			path := "/global"
			if tt.serverId != "" {
				path = "/server/" + tt.serverId
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
			assert.Equal(t, tt.want, w.Code)
			assert.Equal(t, tt.want == http.StatusNoContent, reached)
		})
	}
}

func TestHasAnyPermission_ReturnsGlobalSet(t *testing.T) {
	f := newPermissionFixture(t)
	ps := &services.Permission{DB: f.db}

	allowed, global, err := ps.HasAnyPermission(f.user.ID, f.serverId, scopes.ScopeServerConsole)
	require.NoError(t, err)
	assert.True(t, allowed)
	if assert.NotNil(t, global) {
		assert.Nil(t, global.ServerIdentifier)
		assert.True(t, scopes.ContainsScope(global.Scopes, scopes.ScopeServerCreate))
	}

	//a user with only a server set has no global set
	allowed, global, err = ps.HasAnyPermission(f.other.ID, f.otherId, scopes.ScopeServerConsole)
	require.NoError(t, err)
	assert.True(t, allowed)
	assert.Nil(t, global)
}
