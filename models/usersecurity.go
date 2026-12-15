package models

import "time"

const (
	UserStatusActive    = "active"
	UserStatusSuspended = "suspended"
	UserStatusLocked    = "locked"
)

// UserStatuses lists the accepted values of UserSecurity.Status.
var UserStatuses = []string{UserStatusActive, UserStatusSuspended, UserStatusLocked}

// UserSecurity holds Fugu's per-user account state. It lives in its own table so the upstream users table stays
// untouched; a user without a row is an active user that never logged in through Fugu.
type UserSecurity struct {
	UserId uint `gorm:"column:user_id;primaryKey;autoIncrement:false" json:"-"`

	Status          string     `gorm:"column:status;not null;size:20;default:'active';index" json:"-"`
	StatusReason    string     `gorm:"column:status_reason;not null;size:500;default:''" json:"-"`
	StatusChangedAt *time.Time `gorm:"column:status_changed_at" json:"-"`
	StatusChangedBy *uint      `gorm:"column:status_changed_by" json:"-"`
	// LockedUntil is set for automatic lockouts. A locked account whose LockedUntil is in the past is active again.
	LockedUntil *time.Time `gorm:"column:locked_until" json:"-"`

	PasswordResetRequired bool       `gorm:"column:password_reset_required;not null;default:false" json:"-"`
	FailedLoginCount      int        `gorm:"column:failed_login_count;not null;default:0" json:"-"`
	LastFailedLoginAt     *time.Time `gorm:"column:last_failed_login_at" json:"-"`
	LastLoginAt           *time.Time `gorm:"column:last_login_at;index" json:"-"`
	LastLoginIp           string     `gorm:"column:last_login_ip;not null;size:64;default:''" json:"-"`

	CreatedAt time.Time `json:"-"`
	UpdatedAt time.Time `json:"-"`
}

func (*UserSecurity) TableName() string {
	return "user_security"
}

// EffectiveStatus returns the status that applies at the given time: expired automatic lockouts count as active.
func (us *UserSecurity) EffectiveStatus(now time.Time) string {
	if us == nil || us.Status == "" {
		return UserStatusActive
	}
	if us.Status == UserStatusLocked && us.LockedUntil != nil && !now.Before(*us.LockedUntil) {
		return UserStatusActive
	}
	return us.Status
}

// IsValidUserStatus reports whether s is one of UserStatuses.
func IsValidUserStatus(s string) bool {
	for _, v := range UserStatuses {
		if v == s {
			return true
		}
	}
	return false
}
