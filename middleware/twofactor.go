package middleware

import (
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"gorm.io/gorm"
)

// twoFactorExemptScopes stay usable for admins without a second factor, so they can still see who they are
// and enroll an authenticator app or a passkey under /api/self.
var twoFactorExemptScopes = []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeSelfEdit}

// adminMustEnrollTwoFactor reports whether panel.security.enforceAdminTwoFactor blocks this request: the
// user holds the global admin scope, has neither OTP nor a passkey, and the route needs more than the
// exempt scopes.
func adminMustEnrollTwoFactor(db *gorm.DB, user *models.User, global *models.Permissions, perm *scopes.Scope) (bool, error) {
	if !config.EnforceAdminTwoFactor.Value() || global == nil {
		return false, nil
	}
	for _, s := range twoFactorExemptScopes {
		if perm.Is(s) {
			return false, nil
		}
	}
	if !scopes.ContainsScope(global.Scopes, scopes.ScopeAdmin) {
		return false, nil
	}

	us := &services.User{DB: db}
	has, err := us.HasSecondFactor(user)
	return !has, err
}
