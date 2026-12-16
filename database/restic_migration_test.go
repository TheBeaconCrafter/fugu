package database

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// the restic tables as fugu-network-20261216-tables first created them
type legacyResticProfile struct {
	ID                    uint   `gorm:"column:id;primaryKey;autoIncrement"`
	Name                  string `gorm:"column:name;not null;size:100"`
	NodeID                uint   `gorm:"column:node_id;not null;default:0;index"`
	Repository            string `gorm:"column:repository;not null;size:1000"`
	EncryptedPassword     string `gorm:"column:password;not null;size:4096;default:''"`
	EncryptedEnv          string `gorm:"column:env;not null;size:65536;default:''"`
	EncryptedRcloneConfig string `gorm:"column:rclone_config;not null;size:65536;default:''"`
	RawPaths              string `gorm:"column:paths;not null;size:65536;default:'[]'"`
	RawExcludes           string `gorm:"column:excludes;not null;size:65536;default:'[]'"`
	RawTags               string `gorm:"column:tags;not null;size:4096;default:'[]'"`
	Host                  string `gorm:"column:host;not null;size:200;default:''"`
	CreatedAt             time.Time
	UpdatedAt             time.Time
}

func (legacyResticProfile) TableName() string { return "restic_profiles" }

type legacyResticRun struct {
	ID          uint       `gorm:"column:id;primaryKey;autoIncrement"`
	ProfileID   uint       `gorm:"column:profile_id;not null;index"`
	NodeID      uint       `gorm:"column:node_id;not null;default:0"`
	DaemonRunID string     `gorm:"column:daemon_run_id;not null;size:64;default:''"`
	Status      string     `gorm:"column:status;not null;size:20"`
	RawSummary  string     `gorm:"column:summary;not null;size:65536;default:''"`
	Error       string     `gorm:"column:error;not null;size:2000;default:''"`
	CreatedBy   uint       `gorm:"column:created_by;not null;default:0"`
	StartedAt   time.Time  `gorm:"column:started_at"`
	FinishedAt  *time.Time `gorm:"column:finished_at"`
}

func (legacyResticRun) TableName() string { return "restic_runs" }

func TestAddResticColumns_ExistingDatabase(t *testing.T) {
	dsn := "file:" + filepath.Join(t.TempDir(), "restic.db") + "?_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000"
	db := openTestDb(t, dsn)
	require.NoError(t, db.Migrator().CreateTable(&legacyResticProfile{}, &legacyResticRun{}))
	require.NoError(t, db.Create(&legacyResticProfile{Name: "old", Repository: "/srv/repo"}).Error)
	require.NoError(t, db.Create(&legacyResticRun{ProfileID: 1, Status: "success", StartedAt: time.Now()}).Error)

	m := db.Migrator()
	assert.False(t, m.HasColumn(&models.ResticProfile{}, "Schedule"))
	require.NoError(t, addResticColumns(db))
	for _, f := range models.ResticProfileColumns {
		assert.True(t, m.HasColumn(&models.ResticProfile{}, f), f)
	}
	for _, f := range models.ResticRunColumns {
		assert.True(t, m.HasColumn(&models.ResticRun{}, f), f)
	}
	// running it again is a no-op
	require.NoError(t, addResticColumns(db))

	var p models.ResticProfile
	require.NoError(t, db.First(&p).Error)
	assert.Equal(t, "[]", p.RawAllowedRoots)
	assert.Equal(t, "", p.Schedule)
	assert.False(t, p.InitRepo)
	var r models.ResticRun
	require.NoError(t, db.First(&r).Error)
	assert.Equal(t, "", r.Trigger)
	assert.Nil(t, r.NetworkJobID)

	// new databases get the columns from the table creation, the migration skips them
	fresh := openTestDb(t, "file:"+filepath.Join(t.TempDir(), "fresh.db")+"?_foreign_keys=1")
	require.NoError(t, createNetworkTables(fresh))
	require.NoError(t, addResticColumns(fresh))
	assert.True(t, fresh.Migrator().HasColumn(&models.ResticRun{}, "Trigger"))
}
