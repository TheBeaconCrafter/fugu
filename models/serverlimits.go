package models

import "time"

// ServerUserLimit caps what a user may keep on a server (Fugu addition, table fugu_server_user_limits, created
// by fugu-limits-20261218-backups): MaxBackups backups at the same time, and new backups only while the user's
// backups take less than MaxBackupStorageMB. 0 means no limit. Upstream PufferPanel ignores the table.
type ServerUserLimit struct {
	ServerID           string    `gorm:"column:server_id;primaryKey;size:20" json:"serverId"`
	UserID             uint      `gorm:"column:user_id;primaryKey;autoIncrement:false" json:"userId"`
	MaxBackups         int       `gorm:"column:max_backups;not null;default:0" json:"maxBackups"`
	MaxBackupStorageMB int64     `gorm:"column:max_backup_storage_mb;not null;default:0" json:"maxBackupStorageMb"`
	UpdatedAt          time.Time `json:"updatedAt"`
}

func (ServerUserLimit) TableName() string { return "fugu_server_user_limits" }

// BackupOwner records who started a backup (Fugu addition, table fugu_backup_owners), so per-user backup limits
// count the backups a user made. Backups made by schedules or by an upstream panel have no owner.
type BackupOwner struct {
	BackupID  uint      `gorm:"column:backup_id;primaryKey;autoIncrement:false" json:"backupId"`
	ServerID  string    `gorm:"column:server_id;size:20;not null;index" json:"serverId"`
	UserID    uint      `gorm:"column:user_id;not null;index" json:"userId"`
	CreatedAt time.Time `json:"createdAt"`
}

func (BackupOwner) TableName() string { return "fugu_backup_owners" }
