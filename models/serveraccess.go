package models

import "time"

// ServerAccessExpiry ends a user's access to a server at ExpiresAt: the panel then removes the user's permission
// set for the server (Fugu addition, table fugu_server_access_expiries, created by fugu-access-20261218-expiry).
// Upstream PufferPanel ignores the table, so access shared for a limited time stays until a Fugu panel runs.
type ServerAccessExpiry struct {
	ServerID  string    `gorm:"column:server_id;primaryKey;size:20" json:"serverId"`
	UserID    uint      `gorm:"column:user_id;primaryKey;autoIncrement:false" json:"userId"`
	ExpiresAt time.Time `gorm:"column:expires_at;not null;index" json:"expiresAt"`
	// CreatedBy is the user who shared the access (0: unknown).
	CreatedBy uint      `gorm:"column:created_by;not null;default:0" json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (ServerAccessExpiry) TableName() string { return "fugu_server_access_expiries" }
