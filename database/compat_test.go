package database

import (
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/go-gormigrate/gormigrate/v2"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// upstreamMigrations are the migrations of upstream PufferPanel v3 (as of the fork point), per group, in order.
// A database created by upstream must upgrade cleanly, and a database upgraded by Fugu must still be usable by
// upstream (rollback), so these must never be removed, renamed or reordered.
var upstreamMigrations = [][]string{
	{"1726675832-mysql", "1726675832"},
	{"1658926619", "1677250619", "permissions-from-v2"},
}

// fuguMigrationPrefix marks migrations added by Fugu. They must come after the upstream ones of their group,
// so an upstream database only ever gets Fugu migrations appended.
const fuguMigrationPrefix = "fugu-"

func TestMigrations_UpstreamUnchanged(t *testing.T) {
	require.Len(t, migrations, len(upstreamMigrations), "migration groups must not be added or removed")

	for g, upstream := range upstreamMigrations {
		var ids []string
		for _, m := range migrations[g] {
			ids = append(ids, m.ID)
		}
		require.GreaterOrEqual(t, len(ids), len(upstream), "group %d lost migrations", g)
		assert.Equal(t, upstream, ids[:len(upstream)], "group %d: upstream migrations must stay first and in order", g)
		for _, id := range ids[len(upstream):] {
			assert.True(t, strings.HasPrefix(id, fuguMigrationPrefix), "group %d: added migration %q must start with %q", g, id, fuguMigrationPrefix)
		}
	}
}

// TestUpgrade_UpstreamDatabase upgrades a database that only has the upstream migrations applied, like one
// created by upstream PufferPanel, and checks that data survives and the Fugu migrations are applied.
func TestUpgrade_UpstreamDatabase(t *testing.T) {
	dsn := "file:" + filepath.Join(t.TempDir(), "upstream.db") + "?_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000"
	db := openTestDb(t, dsn)

	original := migrations
	t.Cleanup(func() { migrations = original })
	migrations = upstreamOnly(original)
	require.NoError(t, Upgrade(db, false))
	migrations = original

	require.False(t, db.Migrator().HasIndex(&backupServerIndex{}, "idx_backups_server_id"))
	user := &models.User{Username: "upstream", Email: "upstream@example.com", HashedPassword: "x"}
	require.NoError(t, db.Create(user).Error)
	require.NoError(t, db.Create(&models.Backup{Name: "b", FileName: "b.tar.gz", ServerID: "ABCDEF12"}).Error)

	require.NoError(t, Upgrade(db, false))

	assert.True(t, db.Migrator().HasIndex(&backupServerIndex{}, "idx_backups_server_id"))
	assert.True(t, db.Migrator().HasIndex(&clientServerIndex{}, "idx_clients_server_id"))
	assert.Equal(t, allMigrationIds(original), appliedMigrationIds(t, db))

	var count int64
	assert.NoError(t, db.Model(&models.User{}).Where("email = ?", "upstream@example.com").Count(&count).Error)
	assert.Equal(t, int64(1), count)
	assert.NoError(t, db.Model(&models.Backup{}).Where("server_id = ?", "ABCDEF12").Count(&count).Error)
	assert.Equal(t, int64(1), count)
}

// TestUpgrade_ToleratesUnknownMigrations makes sure a database that was touched by a newer version (with
// migrations this build does not know) still upgrades. Upstream PufferPanel uses the same option, which is what
// lets it open a database upgraded by Fugu after a rollback.
func TestUpgrade_ToleratesUnknownMigrations(t *testing.T) {
	dsn := "file:" + filepath.Join(t.TempDir(), "unknown.db") + "?_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000"
	db := openTestDb(t, dsn)

	require.NoError(t, Upgrade(db, false))
	require.NoError(t, db.Table("migrations").Create(map[string]interface{}{"id": "fugu-9999999999-from-the-future"}).Error)
	assert.NoError(t, Upgrade(db, false))
}

func upstreamOnly(groups [][]*gormigrate.Migration) [][]*gormigrate.Migration {
	result := make([][]*gormigrate.Migration, len(groups))
	for g, group := range groups {
		for _, m := range group {
			if !strings.HasPrefix(m.ID, fuguMigrationPrefix) {
				result[g] = append(result[g], m)
			}
		}
	}
	return result
}

func allMigrationIds(groups [][]*gormigrate.Migration) []string {
	var ids []string
	for _, group := range groups {
		for _, m := range group {
			ids = append(ids, m.ID)
		}
	}
	sort.Strings(ids)
	return ids
}

func appliedMigrationIds(t *testing.T, db *gorm.DB) []string {
	t.Helper()
	var ids []string
	require.NoError(t, db.Table("migrations").Order("id").Pluck("id", &ids).Error)
	return ids
}

// TestUpgrade_CreatesUserAvatars checks the profile picture table comes from its named migration, works
// with the model and survives a second upgrade.
func TestUpgrade_CreatesUserAvatars(t *testing.T) {
	dsn := "file:" + filepath.Join(t.TempDir(), "avatars.db") + "?_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000"
	db := openTestDb(t, dsn)

	require.NoError(t, Upgrade(db, false))
	require.True(t, db.Migrator().HasTable(&models.UserAvatar{}))
	assert.Contains(t, appliedMigrationIds(t, db), "fugu-profile-avatars-20261215")

	require.NoError(t, db.Create(&models.UserAvatar{UserID: 7, ContentType: "image/png", Hash: "abc", Data: []byte{1, 2, 3}}).Error)
	require.NoError(t, Upgrade(db, false))

	var avatar models.UserAvatar
	require.NoError(t, db.First(&avatar, "user_id = ?", 7).Error)
	assert.Equal(t, []byte{1, 2, 3}, avatar.Data)

	assert.Contains(t, Models(), interface{}(&models.UserAvatar{}))
}
