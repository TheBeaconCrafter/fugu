package models

import "time"

// UserAvatar is an uploaded profile picture (Fugu addition). Data is always a re-encoded PNG or JPEG of at
// most AvatarSize x AvatarSize pixels, never the uploaded bytes.
type UserAvatar struct {
	UserID      uint      `gorm:"column:user_id;primaryKey;autoIncrement:false" json:"-"`
	ContentType string    `gorm:"column:content_type;size:32;not null" json:"-"`
	Hash        string    `gorm:"column:hash;size:64;not null" json:"-"`
	Data        []byte    `gorm:"column:data;not null" json:"-"`
	UpdatedAt   time.Time `gorm:"column:updated_at" json:"-"`
}

func (*UserAvatar) TableName() string {
	return "fugu_user_avatars"
}
