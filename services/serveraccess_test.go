package services

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newAccessDB(t *testing.T) *gorm.DB {
	t.Helper()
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
	require.NoError(t, db.AutoMigrate(&models.Node{}, &models.Server{}, &models.User{}, &models.Permissions{}, &models.Client{}, &models.ServerAccessExpiry{}, &models.ServerUserLimit{}))
	return db
}

func TestServerAccessSetExpiry(t *testing.T) {
	db := newAccessDB(t)
	sa := &ServerAccess{DB: db}

	past := time.Now().Add(-time.Minute)
	assert.ErrorIs(t, sa.SetExpiry("S1", 1, &past, 2), ErrAccessExpiryInPast)
	tooLong := time.Now().Add(MaxAccessDuration + time.Hour)
	assert.ErrorIs(t, sa.SetExpiry("S1", 1, &tooLong, 2), ErrAccessExpiryTooLong)

	first := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	require.NoError(t, sa.SetExpiry("S1", 1, &first, 2))
	second := first.Add(time.Hour)
	require.NoError(t, sa.SetExpiry("S1", 1, &second, 3))

	got, err := sa.Expiry("S1", 1)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.True(t, second.Equal(*got))
	row := &models.ServerAccessExpiry{}
	require.NoError(t, db.First(row).Error)
	assert.Equal(t, uint(2), row.CreatedBy, "the first sharer is kept")

	all, err := sa.Expiries("S1")
	require.NoError(t, err)
	assert.Len(t, all, 1)

	require.NoError(t, sa.SetExpiry("S1", 1, nil, 2))
	got, err = sa.Expiry("S1", 1)
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestServerAccessExpire(t *testing.T) {
	db := newAccessDB(t)
	sa := &ServerAccess{DB: db}
	server := &models.Server{Identifier: "S1", Name: "event", Type: "minecraft-java"}
	other := &models.Server{Identifier: "S2", Name: "lobby", Type: "minecraft-java"}
	require.NoError(t, db.Create(server).Error)
	require.NoError(t, db.Create(other).Error)
	guest := &models.User{Username: "guest", Email: "guest@example.com", HashedPassword: "x"}
	keeper := &models.User{Username: "keeper", Email: "keeper@example.com", HashedPassword: "x"}
	require.NoError(t, db.Create(guest).Error)
	require.NoError(t, db.Create(keeper).Error)
	view := []*scopes.Scope{scopes.ScopeServerView}
	for _, p := range []*models.Permissions{
		{UserId: &guest.ID, Scopes: []*scopes.Scope{scopes.ScopeLogin}},
		{UserId: &guest.ID, ServerIdentifier: &server.Identifier, Scopes: view},
		{UserId: &guest.ID, ServerIdentifier: &other.Identifier, Scopes: view},
		{UserId: &keeper.ID, ServerIdentifier: &server.Identifier, Scopes: view},
	} {
		require.NoError(t, db.Create(p).Error)
	}
	// an OAuth2 client the guest made for the server
	client := &models.Client{ClientId: "c1", HashedClientSecret: "x", UserId: guest.ID, ServerId: &server.Identifier}
	require.NoError(t, db.Create(client).Error)
	require.NoError(t, db.Create(&models.Permissions{ClientId: &client.ID, ServerIdentifier: &server.Identifier, Scopes: view}).Error)

	now := time.Now()
	soon, later := now.Add(time.Minute), now.Add(time.Hour)
	require.NoError(t, sa.SetExpiry("S1", guest.ID, &soon, keeper.ID))
	require.NoError(t, sa.SetExpiry("S1", keeper.ID, &later, keeper.ID))
	// a stale end whose access is already gone
	require.NoError(t, sa.SetExpiry("S9", guest.ID, &soon, keeper.ID))
	two := 2
	require.NoError(t, (&ServerLimits{DB: db}).SetLimits("S1", guest.ID, &two, nil))

	expired, err := sa.Expire(now)
	require.NoError(t, err)
	assert.Empty(t, expired, "nothing is due yet")

	expired, err = sa.Expire(now.Add(2 * time.Minute))
	require.NoError(t, err)
	require.Len(t, expired, 1)
	assert.Equal(t, ExpiredAccess{ServerID: "S1", ServerName: "event", UserID: guest.ID, Email: guest.Email, Username: guest.Username}, expired[0])

	ps := &Permission{DB: db}
	p, err := ps.GetForUserAndServer(guest.ID, "S1")
	require.NoError(t, err)
	assert.Zero(t, p.ID, "the guest lost the access")
	p, err = ps.GetForUserAndServer(guest.ID, "S2")
	require.NoError(t, err)
	assert.NotZero(t, p.ID, "other servers are untouched")
	p, err = ps.GetForUserAndServer(guest.ID, "")
	require.NoError(t, err)
	assert.NotZero(t, p.ID, "the account stays")
	p, err = ps.GetForUserAndServer(keeper.ID, "S1")
	require.NoError(t, err)
	assert.NotZero(t, p.ID, "access that is not due stays")

	var clients, clientPerms, rows int64
	require.NoError(t, db.Model(&models.Client{}).Count(&clients).Error)
	require.NoError(t, db.Model(&models.Permissions{}).Where("client_id IS NOT NULL").Count(&clientPerms).Error)
	require.NoError(t, db.Model(&models.ServerAccessExpiry{}).Count(&rows).Error)
	assert.Zero(t, clients)
	assert.Zero(t, clientPerms)
	assert.Equal(t, int64(1), rows, "only the keeper's end is left")
	var limits int64
	require.NoError(t, db.Model(&models.ServerUserLimit{}).Count(&limits).Error)
	assert.Zero(t, limits, "the guest's backup limits go with the access")
}
