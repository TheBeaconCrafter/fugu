package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func strPtr(s string) *string {
	return &s
}

func TestServerStatusChecker(t *testing.T) {
	status := []*scopes.Scope{scopes.ScopeServerView, scopes.ScopeServerStatus}
	view := []*scopes.Scope{scopes.ScopeServerView}

	tests := []struct {
		name  string
		perms []*models.Permissions
		want  map[string]bool
	}{
		{
			name:  "no permissions",
			perms: nil,
			want:  map[string]bool{"A": false, "B": false},
		},
		{
			name:  "nil entries are ignored",
			perms: []*models.Permissions{nil},
			want:  map[string]bool{"A": false},
		},
		{
			name: "server permission only applies to its server",
			perms: []*models.Permissions{
				{Scopes: []*scopes.Scope{scopes.ScopeLogin}},
				{ServerIdentifier: strPtr("A"), Scopes: status},
				{ServerIdentifier: strPtr("B"), Scopes: view},
			},
			want: map[string]bool{"A": true, "B": false, "C": false},
		},
		{
			name: "global permission applies to every server",
			perms: []*models.Permissions{
				{Scopes: []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeServerStatus}},
				{ServerIdentifier: strPtr("B"), Scopes: view},
			},
			want: map[string]bool{"A": true, "B": true},
		},
		{
			name: "empty server identifier is global",
			perms: []*models.Permissions{
				{ServerIdentifier: strPtr(""), Scopes: status},
			},
			want: map[string]bool{"A": true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			check := serverStatusChecker(tt.perms)
			for id, want := range tt.want {
				assert.Equal(t, want, check(id), "server %s", id)
			}
		})
	}
}

type searchFixture struct {
	db      *gorm.DB
	admin   *models.User
	regular *models.User
}

// newSearchFixture creates servers S000..S{n-1}. The regular user has access to every server, but may only
// get the status of servers with an even index.
func newSearchFixture(tb testing.TB, servers int) *searchFixture {
	tb.Helper()
	gin.SetMode(gin.TestMode)

	dsn := "file:" + filepath.Join(tb.TempDir(), "search.db") + "?_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000"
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

	f := &searchFixture{
		db:      db,
		admin:   &models.User{Username: "administrator", Email: "admin@example.com", HashedPassword: "x"},
		regular: &models.User{Username: "regularuser", Email: "user@example.com", HashedPassword: "x"},
	}
	require.NoError(tb, db.Create(f.admin).Error)
	require.NoError(tb, db.Create(f.regular).Error)
	require.NoError(tb, db.Create(&models.Permissions{UserId: &f.admin.ID, Scopes: []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeAdmin}}).Error)
	require.NoError(tb, db.Create(&models.Permissions{UserId: &f.regular.ID, Scopes: []*scopes.Scope{scopes.ScopeLogin}}).Error)

	for i := 0; i < servers; i++ {
		id := fmt.Sprintf("S%03d", i)
		require.NoError(tb, db.Create(&models.Server{Identifier: id, Name: "server-" + id, Type: "generic"}).Error)

		serverScopes := []*scopes.Scope{scopes.ScopeServerView}
		if i%2 == 0 {
			serverScopes = append(serverScopes, scopes.ScopeServerStatus)
		}
		require.NoError(tb, db.Create(&models.Permissions{UserId: &f.regular.ID, ServerIdentifier: strPtr(id), Scopes: serverScopes}).Error)
	}
	return f
}

func (f *searchFixture) search(tb testing.TB, user *models.User, query string) (int, *models.ServerSearchResponse) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/servers?"+query, nil)
	c.Set("db", f.db)
	c.Set("user", user)

	searchServers(c)

	if w.Code != http.StatusOK {
		return w.Code, nil
	}
	res := &models.ServerSearchResponse{}
	require.NoError(tb, json.Unmarshal(w.Body.Bytes(), res))
	return w.Code, res
}

func TestSearchServers_CanGetStatus(t *testing.T) {
	f := newSearchFixture(t, 6)

	t.Run("regular user", func(t *testing.T) {
		code, res := f.search(t, f.regular, "limit=100")
		require.Equal(t, http.StatusOK, code)
		require.Len(t, res.Servers, 6)
		assert.Equal(t, int64(6), res.Paging.Total)
		for i, s := range res.Servers {
			assert.Equal(t, fmt.Sprintf("S%03d", i), s.Identifier)
			assert.Equal(t, i%2 == 0, s.CanGetStatus, "server %s", s.Identifier)
		}
	})

	t.Run("admin", func(t *testing.T) {
		code, res := f.search(t, f.admin, "limit=100")
		require.Equal(t, http.StatusOK, code)
		require.Len(t, res.Servers, 6)
		for _, s := range res.Servers {
			assert.True(t, s.CanGetStatus, "server %s", s.Identifier)
		}
	})

	t.Run("regular user cannot list other users servers", func(t *testing.T) {
		code, res := f.search(t, f.regular, "username=administrator")
		require.Equal(t, http.StatusOK, code)
		assert.Empty(t, res.Servers)
	})

	t.Run("paging", func(t *testing.T) {
		code, res := f.search(t, f.regular, "limit=4&page=2")
		require.Equal(t, http.StatusOK, code)
		require.Len(t, res.Servers, 2)
		assert.Equal(t, "S004", res.Servers[0].Identifier)
		assert.True(t, res.Servers[0].CanGetStatus)
		assert.False(t, res.Servers[1].CanGetStatus)
	})
}

func TestProxyDaemonPath(t *testing.T) {
	tests := []struct {
		name     string
		rawURL   string
		serverId string
		want     string
		wantErr  bool
	}{
		{"normal file", "/api/servers/srvA/file/world/level.dat", "srvA", "/daemon/server/srvA/file/world/level.dat", false},
		{"trailing slash", "/api/servers/srvA/file/", "srvA", "/daemon/server/srvA/file/", false},
		{"with query", "/api/servers/srvA/file/sub?folder=true", "srvA", "/daemon/server/srvA/file/sub?folder=true", false},
		{"filename with double dots inside name", "/api/servers/srvA/file/my..file.txt", "srvA", "/daemon/server/srvA/file/my..file.txt", false},
		{"encoded question mark stays in path", "/api/servers/srvA/file/what%3Ffolder=true", "srvA", "/daemon/server/srvA/file/what%3Ffolder=true", false},
		{"encoded hash stays in path", "/api/servers/srvA/file/a%23b.txt", "srvA", "/daemon/server/srvA/file/a%23b.txt", false},
		{"cross-server traversal", "/api/servers/srvA/file/../../srvB/definition", "srvA", "", true},
		{"same-server scope escalation", "/api/servers/srvA/file/../definition", "srvA", "", true},
		{"encoded traversal", "/api/servers/srvA/file/..%2F..%2FsrvB%2Fconsole", "srvA", "", true},
		{"daemon overview traversal", "/api/servers/srvA/file/../../../overview", "srvA", "", true},
		{"backslash rejected", "/api/servers/srvA/file/a%5Cb", "srvA", "", true},
		{"mismatched server id", "/api/servers/srvB/file/a.txt", "srvA", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := url.ParseRequestURI(tt.rawURL)
			require.NoError(t, err)
			got, err := proxyDaemonPath(u, tt.serverId)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// BenchmarkSearchServers is a regular user listing a full page of servers (the server list page).
func BenchmarkSearchServers(b *testing.B) {
	f := newSearchFixture(b, 50)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		code, res := f.search(b, f.regular, "limit=50")
		if code != http.StatusOK || len(res.Servers) != 50 {
			b.Fatalf("unexpected response %d", code)
		}
	}
}
