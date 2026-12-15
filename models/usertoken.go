package models

import "time"

const (
	UserTokenPurposeReset  = "reset"
	UserTokenPurposeInvite = "invite"
)

// UserToken is a single-use token sent by email (password reset or invite). Only the SHA-256 hash is stored.
type UserToken struct {
	ID        uint       `gorm:"column:id;primaryKey;autoIncrement" json:"-"`
	UserId    uint       `gorm:"column:user_id;not null;index" json:"-"`
	Purpose   string     `gorm:"column:purpose;not null;size:20" json:"-"`
	TokenHash string     `gorm:"column:token_hash;not null;size:64;uniqueIndex" json:"-"`
	ExpiresAt time.Time  `gorm:"column:expires_at;not null;index" json:"-"`
	UsedAt    *time.Time `gorm:"column:used_at" json:"-"`
	CreatedBy *uint      `gorm:"column:created_by" json:"-"`
	CreatedAt time.Time  `json:"-"`
}

func (*UserToken) TableName() string {
	return "user_tokens"
}
