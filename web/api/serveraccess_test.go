package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type accessFixture struct {
	db     *gorm.DB
	server *models.Server
	admin  *models.User
	owner  *models.User
	guest  *models.User
}

func newAccessFixture(t *testing.T) *accessFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dsn := "file:" + filepath.Join(t.TempDir(), "access.db") + "?_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger:                                   logger.Default.LogMode(logger.Silent),
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&models.Node{}, &models.Server{}, &models.User{}, &models.Permissions{}, &models.Client{},
		&models.UserAvatar{}, &models.UserSetting{}, &models.ServerAccessExpiry{}, &models.NetworkMember{}))

	f := &accessFixture{db: db, server: &models.Server{Identifier: "S1", Name: "event", Type: "minecraft-java"}}
	require.NoError(t, db.Create(f.server).Error)
	mk := func(name string, global, server []*scopes.Scope) *models.User {
		u := &models.User{Username: name, Email: name + "@example.com", HashedPassword: "x"}
		require.NoError(t, db.Create(u).Error)
		require.NoError(t, db.Create(&models.Permissions{UserId: &u.ID, Scopes: global}).Error)
		if server != nil {
			require.NoError(t, db.Create(&models.Permissions{UserId: &u.ID, ServerIdentifier: &f.server.Identifier, Scopes: server}).Error)
		}
		return u
	}
	f.admin = mk("admin", []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeAdmin}, nil)
	f.owner = mk("owner", []*scopes.Scope{scopes.ScopeLogin}, []*scopes.Scope{scopes.ScopeServerView, scopes.ScopeServerUserView, scopes.ScopeServerUserEdit, scopes.ScopeServerUserDelete})
	f.guest = mk("guest", []*scopes.Scope{scopes.ScopeLogin}, nil)
	return f
}

// call runs handler like the router does: in a transaction, with the user and server set.
func (f *accessFixture) call(t *testing.T, actor *models.User, method, email string, body any, handler gin.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, "/api/servers/S1/user/"+email, bytes.NewReader(raw))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "serverId", Value: "S1"}, {Key: "email", Value: email}}
	tx := f.db.Begin()
	c.Set("db", tx)
	c.Set("user", actor)
	c.Set("server", f.server)
	handler(c)
	c.Writer.WriteHeaderNow()
	tx.Rollback()
	return w
}

func (f *accessFixture) users(t *testing.T) map[string]*models.UserPermissionsView {
	t.Helper()
	w := f.call(t, f.admin, http.MethodGet, "", nil, getServerUsers)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var list []*models.UserPermissionsView
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &list))
	result := map[string]*models.UserPermissionsView{}
	for _, u := range list {
		result[u.Email] = u
	}
	return result
}

func TestServerAccessExpiry(t *testing.T) {
	f := newAccessFixture(t)
	in := func(d time.Duration) time.Time { return time.Now().Add(d).UTC().Truncate(time.Second) }

	// shared for two days
	end := in(48 * time.Hour)
	w := f.call(t, f.admin, http.MethodPut, f.guest.Email, map[string]any{"scopes": []string{"server.view"}, "expiresAt": end}, editServerUser)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	u := f.users(t)
	require.NotNil(t, u[f.guest.Email])
	require.NotNil(t, u[f.guest.Email].ExpiresAt)
	assert.True(t, end.Equal(*u[f.guest.Email].ExpiresAt))
	assert.Nil(t, u[f.owner.Email].ExpiresAt, "permanent access has no end")

	// changing scopes keeps the end
	w = f.call(t, f.admin, http.MethodPut, f.guest.Email, map[string]any{"scopes": []string{"server.view", "server.start"}}, editServerUser)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	require.NotNil(t, f.users(t)[f.guest.Email].ExpiresAt)

	// an end in the past is refused
	w = f.call(t, f.admin, http.MethodPut, f.guest.Email, map[string]any{"scopes": []string{"server.view"}, "expiresAt": in(-time.Hour)}, editServerUser)
	assert.Equal(t, http.StatusBadRequest, w.Code)

	// permanent removes the end
	w = f.call(t, f.admin, http.MethodPut, f.guest.Email, map[string]any{"scopes": []string{"server.view"}, "permanent": true}, editServerUser)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	assert.Nil(t, f.users(t)[f.guest.Email].ExpiresAt)

	// removing the access removes its end
	w = f.call(t, f.admin, http.MethodPut, f.guest.Email, map[string]any{"scopes": []string{"server.view"}, "expiresAt": end}, editServerUser)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	w = f.call(t, f.admin, http.MethodDelete, f.guest.Email, nil, removeServerUser)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	var count int64
	require.NoError(t, f.db.Model(&models.ServerAccessExpiry{}).Count(&count).Error)
	assert.Zero(t, count)
}

func TestServerAccessExpiryCannotOutlastTheSharer(t *testing.T) {
	f := newAccessFixture(t)
	ownEnd := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Second)
	require.NoError(t, (&services.ServerAccess{DB: f.db}).SetExpiry("S1", f.owner.ID, &ownEnd, f.admin.ID))

	// new access without an end ends with the sharer's
	w := f.call(t, f.owner, http.MethodPut, f.guest.Email, map[string]any{"scopes": []string{"server.view"}}, editServerUser)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	got := f.users(t)[f.guest.Email].ExpiresAt
	require.NotNil(t, got)
	assert.True(t, ownEnd.Equal(*got))

	// a later end is cut to the sharer's
	w = f.call(t, f.owner, http.MethodPut, f.guest.Email, map[string]any{"scopes": []string{"server.view"}, "expiresAt": time.Now().Add(7 * 24 * time.Hour)}, editServerUser)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	assert.True(t, ownEnd.Equal(*f.users(t)[f.guest.Email].ExpiresAt))

	// an earlier end is kept
	earlier := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	w = f.call(t, f.owner, http.MethodPut, f.guest.Email, map[string]any{"scopes": []string{"server.view"}, "expiresAt": earlier}, editServerUser)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	assert.True(t, earlier.Equal(*f.users(t)[f.guest.Email].ExpiresAt))

	// nor can the sharer make anyone's access permanent, their own included
	for _, email := range []string{f.guest.Email, f.owner.Email} {
		w = f.call(t, f.owner, http.MethodPut, email, map[string]any{"scopes": []string{"server.view"}, "permanent": true}, editServerUser)
		assert.Equal(t, http.StatusForbidden, w.Code, email)
	}
	assert.NotNil(t, f.users(t)[f.owner.Email].ExpiresAt)
}

func TestNewAccessDropsStaleExpiry(t *testing.T) {
	f := newAccessFixture(t)
	// an upstream panel removed the access but left the end behind
	stale := time.Now().Add(time.Hour)
	require.NoError(t, (&services.ServerAccess{DB: f.db}).SetExpiry("S1", f.guest.ID, &stale, f.admin.ID))

	w := f.call(t, f.admin, http.MethodPut, f.guest.Email, map[string]any{"scopes": []string{"server.view"}}, editServerUser)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	assert.Nil(t, f.users(t)[f.guest.Email].ExpiresAt)
}

func TestAddTemporaryViews(t *testing.T) {
	f := newAccessFixture(t)
	until := time.Now().Add(3 * time.Hour).UTC().Truncate(time.Second)
	require.NoError(t, f.db.Create(&models.Server{Identifier: "S2", Name: "two", Type: "minecraft-java"}).Error)
	require.NoError(t, f.db.Create(&models.Server{Identifier: "S3", Name: "three", Type: "minecraft-java"}).Error)
	require.NoError(t, f.db.Create(&models.NetworkMember{ServerID: "S1", CreatedByNetwork: true, TemporaryUntil: &until, TeardownPaused: true}).Error)
	require.NoError(t, f.db.Create(&models.NetworkMember{ServerID: "S2", CreatedByNetwork: true, TeardownWhenEmptyMinutes: 15}).Error)
	// not made by the network: never torn down
	require.NoError(t, f.db.Create(&models.NetworkMember{ServerID: "S3", TemporaryUntil: &until}).Error)

	views := func() []*models.ServerView {
		return []*models.ServerView{{Identifier: "S1"}, {Identifier: "S2"}, {Identifier: "S3"}}
	}

	// the network screen is off: its ticker tears nothing down
	list := views()
	addTemporaryViews(f.db, list)
	for _, v := range list {
		assert.Nil(t, v.Temporary, v.Identifier)
	}

	require.NoError(t, config.NetworkEnabled.Set(true, false))
	t.Cleanup(func() { _ = config.NetworkEnabled.Set(false, false) })
	list = views()
	addTemporaryViews(f.db, list)
	require.NotNil(t, list[0].Temporary)
	assert.True(t, until.Equal(*list[0].Temporary.ExpiresAt))
	assert.True(t, list[0].Temporary.Paused)
	require.NotNil(t, list[1].Temporary)
	assert.Equal(t, 15, list[1].Temporary.EmptyMinutes)
	assert.Nil(t, list[1].Temporary.ExpiresAt)
	assert.Nil(t, list[2].Temporary)
}

func TestNewAccessIncludesSoftwareScopes(t *testing.T) {
	f := newAccessFixture(t)
	has := func(email string, s *scopes.Scope) bool {
		u := f.users(t)[email]
		require.NotNil(t, u, email)
		return scopes.ContainsScope(u.Scopes, s)
	}

	// a new user gets the Software tab with their access
	w := f.call(t, f.admin, http.MethodPut, f.guest.Email, map[string]any{"scopes": []string{"server.view"}}, editServerUser)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	assert.True(t, has(f.guest.Email, scopes.ScopeServerSoftwareView))
	assert.True(t, has(f.guest.Email, scopes.ScopeServerSoftwareEdit))
	assert.True(t, has(f.guest.Email, scopes.ScopeServerView))

	// and it can be turned off again
	w = f.call(t, f.admin, http.MethodPut, f.guest.Email, map[string]any{"scopes": []string{"server.view"}}, editServerUser)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	assert.False(t, has(f.guest.Email, scopes.ScopeServerSoftwareView), "only the first access gets the default")
	assert.False(t, has(f.guest.Email, scopes.ScopeServerSoftwareEdit))

	// a request that decides about it is kept as it is
	w = f.call(t, f.admin, http.MethodPut, "viewer@example.com", map[string]any{"scopes": []string{"server.view", "server.software.view"}}, editServerUser)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	assert.True(t, has("viewer@example.com", scopes.ScopeServerSoftwareView))
	assert.False(t, has("viewer@example.com", scopes.ScopeServerSoftwareEdit))

	// a sharer without the Software scopes can't hand them out
	w = f.call(t, f.owner, http.MethodPut, "friend@example.com", map[string]any{"scopes": []string{"server.view"}}, editServerUser)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	assert.False(t, has("friend@example.com", scopes.ScopeServerSoftwareEdit))
}
