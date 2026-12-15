package services

import (
	"errors"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
)

// UserSecurity manages Fugu's per-user account state (status, lockouts, last login, forced password reset).
type UserSecurity struct {
	DB *gorm.DB
}

// now is replaceable in tests.
var now = time.Now

// Get returns the security row of a user. A user without a row gets an unsaved default (active) row.
func (s *UserSecurity) Get(userId uint) (*models.UserSecurity, error) {
	sec := &models.UserSecurity{}
	err := s.DB.Where("user_id = ?", userId).First(sec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &models.UserSecurity{UserId: userId, Status: models.UserStatusActive}, nil
	}
	return sec, err
}

// GetMany returns the security rows of the given users; users without a row are missing from the map.
func (s *UserSecurity) GetMany(userIds []uint) (map[uint]*models.UserSecurity, error) {
	result := make(map[uint]*models.UserSecurity, len(userIds))
	if len(userIds) == 0 {
		return result, nil
	}
	var rows []*models.UserSecurity
	if err := s.DB.Where("user_id IN ?", userIds).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, v := range rows {
		result[v.UserId] = v
	}
	return result, nil
}

func (s *UserSecurity) save(sec *models.UserSecurity) error {
	if sec.Status == "" {
		sec.Status = models.UserStatusActive
	}
	return s.DB.Save(sec).Error
}

// CheckLogin returns ErrAccountSuspended or ErrAccountLocked if the user may not start a new session.
func (s *UserSecurity) CheckLogin(userId uint) error {
	sec, err := s.Get(userId)
	if err != nil {
		return err
	}
	return LoginError(sec, now())
}

// LoginError maps a security row to the error that blocks a login, or nil.
func LoginError(sec *models.UserSecurity, t time.Time) error {
	switch sec.EffectiveStatus(t) {
	case models.UserStatusSuspended:
		return pufferpanel.ErrAccountSuspended
	case models.UserStatusLocked:
		return pufferpanel.ErrAccountLocked
	}
	return nil
}

// BlocksSessions reports whether existing sessions and tokens of the user must be rejected. Suspensions and
// manual locks do; automatic, temporary lockouts only block new logins, so an attacker guessing passwords
// cannot kick a signed-in user out.
func BlocksSessions(sec *models.UserSecurity, t time.Time) bool {
	switch sec.EffectiveStatus(t) {
	case models.UserStatusSuspended:
		return true
	case models.UserStatusLocked:
		return sec.LockedUntil == nil
	}
	return false
}

// SetStatus changes a user's status. Blocking statuses revoke every session of the user.
func (s *UserSecurity) SetStatus(userId uint, status, reason string, actorId *uint) error {
	if !models.IsValidUserStatus(status) {
		return pufferpanel.ErrInvalidUserStatus
	}
	if len(reason) > 500 {
		return pufferpanel.ErrFieldLength("reason", 0, 500)
	}
	return s.DB.Transaction(func(tx *gorm.DB) error {
		ts := &UserSecurity{DB: tx}
		sec, err := ts.Get(userId)
		if err != nil {
			return err
		}
		t := now()
		sec.Status = status
		sec.StatusChangedAt = &t
		sec.StatusChangedBy = actorId
		sec.LockedUntil = nil
		if status == models.UserStatusActive {
			sec.StatusReason = ""
			sec.FailedLoginCount = 0
		} else {
			sec.StatusReason = reason
		}
		if err = ts.save(sec); err != nil {
			return err
		}
		if status != models.UserStatusActive {
			ss := &Session{DB: tx}
			if _, err = ss.RevokeAllForUser(userId, ""); err != nil {
				return err
			}
		}
		return nil
	})
}

// RecordLoginSuccess stores the time and IP of a successful login and resets the failure counter.
func (s *UserSecurity) RecordLoginSuccess(userId uint, ip string) error {
	sec, err := s.Get(userId)
	if err != nil {
		return err
	}
	t := now()
	sec.LastLoginAt = &t
	if len(ip) > 64 {
		ip = ip[:64]
	}
	sec.LastLoginIp = ip
	sec.FailedLoginCount = 0
	if sec.Status == models.UserStatusLocked && sec.LockedUntil != nil && !t.Before(*sec.LockedUntil) {
		//an expired automatic lockout ends with the next successful login
		sec.Status = models.UserStatusActive
		sec.StatusReason = ""
		sec.LockedUntil = nil
	}
	return s.save(sec)
}

// RecordLoginFailure counts a failed login. It returns true if this failure locked the account.
func (s *UserSecurity) RecordLoginFailure(userId uint) (bool, error) {
	sec, err := s.Get(userId)
	if err != nil {
		return false, err
	}
	t := now()
	sec.LastFailedLoginAt = &t
	sec.FailedLoginCount++

	locked := false
	attempts := config.LockoutAttempts.Value()
	if attempts > 0 && sec.FailedLoginCount >= attempts && sec.EffectiveStatus(t) == models.UserStatusActive {
		minutes := config.LockoutMinutes.Value()
		if minutes <= 0 {
			minutes = 15
		}
		until := t.Add(time.Duration(minutes) * time.Minute)
		sec.Status = models.UserStatusLocked
		sec.StatusReason = "too many failed login attempts"
		sec.StatusChangedAt = &t
		sec.StatusChangedBy = nil
		sec.LockedUntil = &until
		sec.FailedLoginCount = 0
		locked = true
	}
	return locked, s.save(sec)
}

// SetPasswordResetRequired sets or clears the "change password on next login" flag.
func (s *UserSecurity) SetPasswordResetRequired(userId uint, required bool) error {
	sec, err := s.Get(userId)
	if err != nil {
		return err
	}
	sec.PasswordResetRequired = required
	return s.save(sec)
}

// DeleteUserData removes every Fugu-owned row of a user. Call it when the user is deleted.
func DeleteUserData(db *gorm.DB, userId uint) error {
	return db.Transaction(func(tx *gorm.DB) error {
		for _, v := range []interface{}{&models.UserSecurity{}, &models.UserRole{}, &models.UserToken{}, &models.SessionInfo{}} {
			if err := tx.Where("user_id = ?", userId).Delete(v).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
