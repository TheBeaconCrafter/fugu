package services

import (
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newOtpUser(t *testing.T, db *gorm.DB, email string) string {
	t.Helper()
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "Fugu", AccountName: email})
	require.NoError(t, err)
	user := &models.User{Username: email, Email: email, HashedPassword: "x", OtpSecret: key.Secret(), OtpActive: true}
	require.NoError(t, db.Create(user).Error)
	// Rows written before otp_last_valid existed hold NULL there.
	require.NoError(t, db.Exec("UPDATE users SET otp_last_valid = NULL WHERE id = ?", user.ID).Error)
	return key.Secret()
}

func TestValidOtpRejectsReuseAndLocksOutGuessing(t *testing.T) {
	db, _ := newProfileDb(t)
	require.NoError(t, db.AutoMigrate(&models.RecoveryCode{}))
	us := &User{DB: db}

	t.Run("a code works once", func(t *testing.T) {
		secret := newOtpUser(t, db, "reuse@example.com")
		code, err := totp.GenerateCode(secret, time.Now())
		require.NoError(t, err)

		_, err = us.ValidOtp("reuse@example.com", code, false)
		require.NoError(t, err)
		_, err = us.ValidOtp("reuse@example.com", code, false)
		assert.ErrorIs(t, err, pufferpanel.ErrInvalidCredentials)
	})

	t.Run("a wrong code with lockout burns the current code", func(t *testing.T) {
		secret := newOtpUser(t, db, "lockout@example.com")
		step := otpTimeStepCount(time.Now())
		code, err := totp.GenerateCode(secret, time.Now())
		require.NoError(t, err)
		wrong := "000000"
		if code == wrong {
			wrong = "111111"
		}

		_, err = us.ValidOtp("lockout@example.com", wrong, true)
		assert.ErrorIs(t, err, pufferpanel.ErrInvalidCredentials)
		_, err = us.ValidOtp("lockout@example.com", code, false)
		if otpTimeStepCount(time.Now()) != step {
			t.Skip("the TOTP step rolled over during the test")
		}
		assert.ErrorIs(t, err, pufferpanel.ErrInvalidCredentials)
	})

	t.Run("a wrong code without lockout keeps the correct one usable", func(t *testing.T) {
		secret := newOtpUser(t, db, "nolock@example.com")
		code, err := totp.GenerateCode(secret, time.Now())
		require.NoError(t, err)
		wrong := "000000"
		if code == wrong {
			wrong = "111111"
		}

		_, err = us.ValidOtp("nolock@example.com", wrong, false)
		assert.ErrorIs(t, err, pufferpanel.ErrInvalidCredentials)
		_, err = us.ValidOtp("nolock@example.com", code, false)
		assert.NoError(t, err)
	})

	t.Run("users without two-factor are rejected", func(t *testing.T) {
		secret := newOtpUser(t, db, "inactive@example.com")
		require.NoError(t, db.Exec("UPDATE users SET otp_active = ? WHERE email = ?", false, "inactive@example.com").Error)
		code, err := totp.GenerateCode(secret, time.Now())
		require.NoError(t, err)

		_, err = us.ValidOtp("inactive@example.com", code, false)
		assert.ErrorIs(t, err, pufferpanel.ErrInvalidCredentials)
	})
}
