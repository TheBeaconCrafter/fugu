package services

import (
	"context"
	"errors"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckBackupAllowed(t *testing.T) {
	db, user := newProfileDb(t)
	require.NoError(t, db.AutoMigrate(&models.Server{}, &models.Backup{}, &models.ServerUserLimit{}, &models.BackupOwner{}))
	require.NoError(t, db.Create(&models.Server{Identifier: "S1", Name: "s", Type: "minecraft-java"}).Error)
	sl := &ServerLimits{DB: db}
	ctx := context.Background()
	sizes := map[string]int64{}
	calls := 0
	size := func(_ context.Context, b *models.Backup) (int64, error) { calls++; return sizes[b.FileName], nil }
	backup := func(file string, owner uint) *models.Backup {
		b := &models.Backup{Name: file, FileName: file, ServerID: "S1"}
		require.NoError(t, db.Create(b).Error)
		if owner != 0 {
			require.NoError(t, sl.RecordBackupOwner(b, owner))
		}
		return b
	}

	// no limits: nothing is counted or measured
	require.NoError(t, sl.CheckBackupAllowed(ctx, "S1", user.ID, size))
	assert.Zero(t, calls)

	two := 2
	require.NoError(t, sl.SetLimits("S1", user.ID, &two, nil))
	backup("scheduled.tar.gz", 0)
	backup("someone-else.tar.gz", user.ID+100)
	first := backup("a.tar.gz", user.ID)
	require.NoError(t, sl.CheckBackupAllowed(ctx, "S1", user.ID, size), "only the user's own backups count")
	backup("b.tar.gz", user.ID)
	err := sl.CheckBackupAllowed(ctx, "S1", user.ID, size)
	var perr *pufferpanel.Error
	require.True(t, errors.As(err, &perr), err)
	assert.Equal(t, "ErrBackupUserLimitReached", perr.Code)

	// a deleted backup frees its place
	require.NoError(t, db.Delete(first).Error)
	require.NoError(t, sl.CheckBackupAllowed(ctx, "S1", user.ID, size))
	assert.Zero(t, calls, "a count limit alone measures nothing")

	// a storage limit: new backups while the user's backups take less than it
	hundred := int64(100)
	require.NoError(t, sl.SetLimits("S1", user.ID, nil, &hundred))
	sizes["b.tar.gz"] = 99 << 20
	require.NoError(t, sl.CheckBackupAllowed(ctx, "S1", user.ID, size))
	sizes["b.tar.gz"] = 100 << 20
	err = sl.CheckBackupAllowed(ctx, "S1", user.ID, size)
	require.True(t, errors.As(err, &perr), err)
	assert.Equal(t, "ErrBackupStorageLimitReached", perr.Code)

	// a node that can't be asked stops the backup instead of letting it through
	err = sl.CheckBackupAllowed(ctx, "S1", user.ID, func(context.Context, *models.Backup) (int64, error) { return 0, errors.New("node down") })
	assert.EqualError(t, err, "node down")

	// both limits at 0 remove the row
	zero, zero64 := 0, int64(0)
	require.NoError(t, sl.SetLimits("S1", user.ID, &zero, &zero64))
	var n int64
	require.NoError(t, db.Model(&models.ServerUserLimit{}).Count(&n).Error)
	assert.Zero(t, n)
}
