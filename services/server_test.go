package services

import (
	"fmt"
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

type serverSearchFixture struct {
	db     *gorm.DB
	remote *models.Node
}

// newServerSearchFixture creates 6 servers: S000..S002 on the local node, S003..S005 on a remote node. "owner" has
// permissions on S000, S001 and S004.
func newServerSearchFixture(tb testing.TB) *serverSearchFixture {
	tb.Helper()
	dsn := "file:" + filepath.Join(tb.TempDir(), "servers.db") + "?_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000"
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

	f := &serverSearchFixture{db: db, remote: &models.Node{
		Name: "remote", PublicHost: "remote.example.com", PrivateHost: "10.0.0.2", PublicPort: 8080, PrivatePort: 8080, SFTPPort: 5657, Secret: "secret",
	}}
	require.NoError(tb, db.Create(f.remote).Error)
	owner := &models.User{Username: "owner", Email: "owner@example.com", HashedPassword: "x"}
	require.NoError(tb, db.Create(owner).Error)

	for i := 0; i < 6; i++ {
		s := &models.Server{
			Identifier: fmt.Sprintf("S%03d", i),
			Name:       fmt.Sprintf("server-%d", i),
			IP:         "127.0.0.1",
			Port:       uint16(25565 + i),
			Type:       "minecraft-java",
			Icon:       "icon",
		}
		if i >= 3 {
			s.NodeID = f.remote.ID
			s.Node = *f.remote
		}
		require.NoError(tb, db.Create(s).Error)
		if i == 0 || i == 1 || i == 4 {
			require.NoError(tb, db.Create(&models.Permissions{UserId: &owner.ID, ServerIdentifier: &s.Identifier, Scopes: []*scopes.Scope{scopes.ScopeServerView}}).Error)
		}
	}
	return f
}

func TestServer_Search(t *testing.T) {
	f := newServerSearchFixture(t)
	ss := &Server{DB: f.db}

	tests := []struct {
		name     string
		criteria ServerSearch
		want     []string
		total    int64
	}{
		{name: "all", criteria: ServerSearch{}, want: []string{"S000", "S001", "S002", "S003", "S004", "S005"}, total: 6},
		{name: "paging", criteria: ServerSearch{PageSize: 2, Page: 2}, want: []string{"S002", "S003"}, total: 6},
		{name: "by user", criteria: ServerSearch{Username: "owner"}, want: []string{"S000", "S001", "S004"}, total: 3},
		{name: "by user and remote node name", criteria: ServerSearch{Username: "owner", NodeName: "remote"}, want: []string{"S004"}, total: 1},
		//upstream behaviour, pinned here because this test guards the results the performance changes must keep:
		//the node id filter is a struct condition on NodeID, which is not a column (gorm:"-"), and the LocalNode
		//filter one of zero values, which gorm ignores, so neither filters at all.
		{name: "by node id (does not filter)", criteria: ServerSearch{NodeId: f.remote.ID}, want: []string{"S000", "S001", "S002", "S003", "S004", "S005"}, total: 6},
		{name: "local node (does not filter)", criteria: ServerSearch{NodeName: "LocalNode"}, want: []string{"S000", "S001", "S002", "S003", "S004", "S005"}, total: 6},
		{name: "by name", criteria: ServerSearch{Name: "server-5"}, want: []string{"S005"}, total: 1},
		{name: "by name with wildcard", criteria: ServerSearch{Name: "server-*"}, want: []string{"S000", "S001", "S002", "S003", "S004", "S005"}, total: 6},
		{name: "unknown user", criteria: ServerSearch{Username: "nobody"}, want: []string{}, total: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := tt.criteria
			if c.PageSize == 0 {
				c.PageSize, c.Page = 100, 1
			}
			records, total, err := ss.Search(c)
			require.NoError(t, err)
			assert.Equal(t, tt.total, total)
			got := make([]string, 0, len(records))
			for _, r := range records {
				got = append(got, r.Identifier)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestServer_SearchFields checks that every field the server list shows is loaded, including the node.
func TestServer_SearchFields(t *testing.T) {
	f := newServerSearchFixture(t)
	records, _, err := (&Server{DB: f.db}).Search(ServerSearch{Username: "owner", PageSize: 100, Page: 1})
	require.NoError(t, err)
	require.Len(t, records, 3)

	local, remote := records[0], records[2]
	for i, r := range records {
		assert.Equal(t, fmt.Sprintf("server-%d", []int{0, 1, 4}[i]), r.Name)
		assert.Equal(t, "127.0.0.1", r.IP)
		assert.Equal(t, uint16(25565+[]int{0, 1, 4}[i]), r.Port)
		assert.Equal(t, "minecraft-java", r.Type)
		assert.Equal(t, "icon", r.Icon)
	}
	assert.True(t, local.Node.IsLocal(), "local servers get the local node")
	require.NotNil(t, remote.RawNodeID)
	assert.Equal(t, f.remote.ID, *remote.RawNodeID)
	assert.Equal(t, "remote", remote.Node.Name)
	assert.Equal(t, "remote.example.com", remote.Node.PublicHost)

	view := models.FromServer(remote)
	assert.Equal(t, "S004", view.Identifier)
	assert.Equal(t, "remote", view.Node.Name)
}

// BenchmarkServerSearch is an admin listing 100 servers (the server list with the largest page).
func BenchmarkServerSearch(b *testing.B) {
	f := newServerSearchFixture(b)
	for i := 6; i < 100; i++ {
		require.NoError(b, f.db.Create(&models.Server{Identifier: fmt.Sprintf("S%03d", i), Name: fmt.Sprintf("server-%d", i), Type: "generic"}).Error)
	}
	ss := &Server{DB: f.db}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		records, _, err := ss.Search(ServerSearch{PageSize: 100, Page: 1})
		if err != nil || len(records) != 100 {
			b.Fatalf("unexpected result %d %v", len(records), err)
		}
	}
}
