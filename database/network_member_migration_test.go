package database

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// network_members as fugu-network-20261216-tables first created it
type legacyNetworkMember struct {
	ServerID                 string     `gorm:"column:server_id;primaryKey;size:20"`
	Role                     string     `gorm:"column:role;not null;size:20;default:''"`
	ProxyName                string     `gorm:"column:proxy_name;not null;size:100;default:''"`
	Software                 string     `gorm:"column:software;not null;size:30;default:''"`
	Notes                    string     `gorm:"column:notes;not null;size:1000;default:''"`
	TemporaryUntil           *time.Time `gorm:"column:temporary_until"`
	TeardownWhenEmptyMinutes int        `gorm:"column:teardown_when_empty_minutes;not null;default:0"`
	BlueprintID              *uint      `gorm:"column:blueprint_id"`
	CreatedByNetwork         bool       `gorm:"column:created_by_network;not null;default:false"`
	CreatedAt                time.Time
	UpdatedAt                time.Time
}

func (legacyNetworkMember) TableName() string { return "network_members" }

func TestAddNetworkMemberColumns_ExistingDatabase(t *testing.T) {
	dsn := "file:" + filepath.Join(t.TempDir(), "members.db") + "?_foreign_keys=1&_busy_timeout=5000"
	db := openTestDb(t, dsn)
	require.NoError(t, db.Migrator().CreateTable(&legacyNetworkMember{}))
	require.NoError(t, db.Create(&legacyNetworkMember{ServerID: "abcd1234", Role: "proxy"}).Error)

	m := db.Migrator()
	assert.False(t, m.HasColumn(&models.NetworkMember{}, "Excluded"))
	require.NoError(t, addNetworkMemberColumns(db))
	for _, f := range models.NetworkMemberColumns {
		assert.True(t, m.HasColumn(&models.NetworkMember{}, f), f)
	}
	require.NoError(t, addNetworkMemberColumns(db), "running it again is a no-op")

	var row models.NetworkMember
	require.NoError(t, db.First(&row, "server_id = ?", "abcd1234").Error)
	assert.False(t, row.Excluded, "existing members stay included")
	assert.Equal(t, "proxy", row.Role)

	fresh := openTestDb(t, "file:"+filepath.Join(t.TempDir(), "fresh.db")+"?_foreign_keys=1")
	require.NoError(t, createNetworkTables(fresh))
	require.NoError(t, addNetworkMemberColumns(fresh))
	assert.True(t, fresh.Migrator().HasColumn(&models.NetworkMember{}, "Excluded"))
}

func TestNetworkSpinUpArgsAndPluginMappings_ExistingDatabase(t *testing.T) {
	db := openTestDb(t, "file:"+filepath.Join(t.TempDir(), "members.db")+"?_foreign_keys=1&_busy_timeout=5000")
	require.NoError(t, db.Migrator().CreateTable(&legacyNetworkMember{}))
	require.NoError(t, addNetworkMemberColumns(db))
	require.NoError(t, db.Create(&legacyNetworkMember{ServerID: "abcd1234", Role: "backend"}).Error)

	m := db.Migrator()
	assert.False(t, m.HasColumn(&models.NetworkMember{}, "RawSpinUpArgs"))
	require.NoError(t, addNetworkMemberSpinUpColumns(db))
	require.NoError(t, addNetworkMemberSpinUpColumns(db), "running it again is a no-op")
	assert.True(t, m.HasColumn(&models.NetworkMember{}, "RawSpinUpArgs"))
	var row models.NetworkMember
	require.NoError(t, db.First(&row, "server_id = ?", "abcd1234").Error)
	assert.Equal(t, "", row.RawSpinUpArgs, "existing members have no spin-up args")

	assert.False(t, m.HasTable(&models.NetworkPluginMapping{}))
	require.NoError(t, createPluginMappings(db))
	require.NoError(t, createPluginMappings(db))
	require.NoError(t, db.Create(&models.NetworkPluginMapping{Plugin: "luckperms", Platform: "velocity", Source: "modrinth", ProjectID: "luckperms"}).Error)
	require.NoError(t, db.Create(&models.NetworkPluginMapping{Plugin: "luckperms", Source: "modrinth", ProjectID: "luckperms"}).Error)
	require.Error(t, db.Create(&models.NetworkPluginMapping{Plugin: "luckperms", Platform: "velocity", Source: "hangar", ProjectID: "x"}).Error,
		"one mapping per plugin and platform")
}
