package services

import (
	"context"
	"errors"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
)

// Fugu: per-user backup limits on a server (docs/features/server-access.md). A fugu_server_user_limits row caps
// how many backups a user keeps and how much space they take; fugu_backup_owners says who made which backup.

// ErrLimitNegative is returned for a negative limit.
var ErrLimitNegative = errors.New("a limit can't be negative")

// ServerLimits reads and changes per-user limits on servers.
type ServerLimits struct {
	DB *gorm.DB
}

// Limit returns the limits of userId on serverId (zero values: no limit).
func (sl *ServerLimits) Limit(serverId string, userId uint) (models.ServerUserLimit, error) {
	row := models.ServerUserLimit{}
	err := sl.DB.Where("server_id = ? AND user_id = ?", serverId, userId).Limit(1).Find(&row).Error
	return row, err
}

// Limits returns the limits on serverId by user ID. Users without limits are absent.
func (sl *ServerLimits) Limits(serverId string) (map[uint]models.ServerUserLimit, error) {
	var rows []models.ServerUserLimit
	if err := sl.DB.Where("server_id = ?", serverId).Find(&rows).Error; err != nil {
		return nil, err
	}
	result := make(map[uint]models.ServerUserLimit, len(rows))
	for _, r := range rows {
		result[r.UserID] = r
	}
	return result, nil
}

// SetLimits changes the limits of userId on serverId. A nil value keeps the current limit, 0 removes it.
func (sl *ServerLimits) SetLimits(serverId string, userId uint, maxBackups *int, maxStorageMB *int64) error {
	if maxBackups == nil && maxStorageMB == nil {
		return nil
	}
	if (maxBackups != nil && *maxBackups < 0) || (maxStorageMB != nil && *maxStorageMB < 0) {
		return ErrLimitNegative
	}
	row, err := sl.Limit(serverId, userId)
	if err != nil {
		return err
	}
	row.ServerID, row.UserID = serverId, userId
	if maxBackups != nil {
		row.MaxBackups = *maxBackups
	}
	if maxStorageMB != nil {
		row.MaxBackupStorageMB = *maxStorageMB
	}
	if row.MaxBackups == 0 && row.MaxBackupStorageMB == 0 {
		return sl.ClearLimits(serverId, userId)
	}
	return sl.DB.Save(&row).Error
}

// ClearLimits removes every limit of userId on serverId.
func (sl *ServerLimits) ClearLimits(serverId string, userId uint) error {
	return sl.DB.Where("server_id = ? AND user_id = ?", serverId, userId).Delete(&models.ServerUserLimit{}).Error
}

// RecordBackupOwner records that userId made the backup.
func (sl *ServerLimits) RecordBackupOwner(backup *models.Backup, userId uint) error {
	return sl.DB.Save(&models.BackupOwner{BackupID: backup.ID, ServerID: backup.ServerID, UserID: userId}).Error
}

// OwnedBackups returns the backups of serverId that userId made and that still exist.
func (sl *ServerLimits) OwnedBackups(serverId string, userId uint) ([]*models.Backup, error) {
	var backups []*models.Backup
	err := sl.DB.Model(&models.Backup{}).
		Joins("JOIN fugu_backup_owners ON fugu_backup_owners.backup_id = backups.id").
		Where("backups.server_id = ? AND fugu_backup_owners.user_id = ?", serverId, userId).
		Order("backups.id").Find(&backups).Error
	return backups, err
}

// BackupSize returns the size in bytes of a backup archive on its node (0 when the archive is gone).
type BackupSize func(ctx context.Context, backup *models.Backup) (int64, error)

// CheckBackupAllowed returns an error when userId may not start another backup of serverId: they already keep
// their limit of backups, or their backups take their storage limit. size is only called for a storage limit.
func (sl *ServerLimits) CheckBackupAllowed(ctx context.Context, serverId string, userId uint, size BackupSize) error {
	limit, err := sl.Limit(serverId, userId)
	if err != nil {
		return err
	}
	if limit.MaxBackups <= 0 && limit.MaxBackupStorageMB <= 0 {
		return nil
	}
	owned, err := sl.OwnedBackups(serverId, userId)
	if err != nil {
		return err
	}
	if limit.MaxBackups > 0 && len(owned) >= limit.MaxBackups {
		return pufferpanel.ErrBackupUserLimitReached(limit.MaxBackups)
	}
	if limit.MaxBackupStorageMB > 0 {
		var used int64
		for _, b := range owned {
			n, err := size(ctx, b)
			if err != nil {
				return err
			}
			used += n
		}
		if used >= limit.MaxBackupStorageMB*1024*1024 {
			return pufferpanel.ErrBackupStorageLimitReached(limit.MaxBackupStorageMB)
		}
	}
	return nil
}
