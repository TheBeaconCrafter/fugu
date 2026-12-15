package services

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
)

// UserToken issues and consumes the single-use tokens of password reset and invite emails.
type UserToken struct {
	DB *gorm.DB
}

const (
	ResetTokenLifetime  = 24 * time.Hour
	InviteTokenLifetime = 7 * 24 * time.Hour
)

// Issue creates a token for the user and returns its plain value. Older unused tokens of the same purpose are
// invalidated, so only the newest email works.
func (ts *UserToken) Issue(userId uint, purpose string, lifetime time.Duration, createdBy *uint) (string, *models.UserToken, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, err
	}
	plain := base64.RawURLEncoding.EncodeToString(raw)
	hashed, err := HashToken(plain)
	if err != nil {
		return "", nil, err
	}

	token := &models.UserToken{
		UserId:    userId,
		Purpose:   purpose,
		TokenHash: hashed,
		ExpiresAt: now().Add(lifetime),
		CreatedBy: createdBy,
	}
	err = ts.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ? AND purpose = ? AND used_at IS NULL", userId, purpose).Delete(&models.UserToken{}).Error; err != nil {
			return err
		}
		return tx.Create(token).Error
	})
	return plain, token, err
}

// Peek returns the valid (unused, unexpired) token for plain without consuming it.
func (ts *UserToken) Peek(plain string) (*models.UserToken, error) {
	if plain == "" || len(plain) > 128 {
		return nil, pufferpanel.ErrTokenInvalid
	}
	hashed, err := HashToken(plain)
	if err != nil {
		return nil, err
	}
	token := &models.UserToken{}
	err = ts.DB.Where("token_hash = ? AND used_at IS NULL AND expires_at > ?", hashed, now()).First(token).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, pufferpanel.ErrTokenInvalid
	}
	return token, err
}

// Consume marks the token as used and returns it. A token can be consumed only once, even concurrently.
func (ts *UserToken) Consume(plain string) (*models.UserToken, error) {
	token, err := ts.Peek(plain)
	if err != nil {
		return nil, err
	}
	t := now()
	res := ts.DB.Model(&models.UserToken{}).Where("id = ? AND used_at IS NULL", token.ID).Update("used_at", t)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected != 1 {
		return nil, pufferpanel.ErrTokenInvalid
	}
	token.UsedAt = &t
	return token, nil
}

// PruneExpired deletes used and expired tokens.
func (ts *UserToken) PruneExpired() error {
	return ts.DB.Where("used_at IS NOT NULL OR expires_at <= ?", now()).Delete(&models.UserToken{}).Error
}
