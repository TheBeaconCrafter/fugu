package auth

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/audit"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/spf13/cast"
)

type passwordResetCheckRequest struct {
	Token string `json:"token"`
}

// PasswordResetCheck tells the reset page whether an emailed token is still usable (without consuming it).
// @Summary Check a password reset or invite token
// @Success 200 {object} models.PasswordResetTokenInfo
// @Router /auth/password-reset/check [post]
func PasswordResetCheck(c *gin.Context) {
	middleware.LoginRateLimit(c)
	if c.IsAborted() {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	req := &passwordResetCheckRequest{}
	if err := c.ShouldBindJSON(req); response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	db := middleware.GetDatabase(c)
	token, err := (&services.UserToken{DB: db}).Peek(req.Token)
	if err != nil {
		c.JSON(http.StatusOK, &models.PasswordResetTokenInfo{Valid: false})
		return
	}
	user, err := (&services.User{DB: db}).GetById(token.UserId)
	if err != nil {
		c.JSON(http.StatusOK, &models.PasswordResetTokenInfo{Valid: false})
		return
	}
	expires := token.ExpiresAt
	c.JSON(http.StatusOK, &models.PasswordResetTokenInfo{Valid: true, Purpose: token.Purpose, Email: user.Email, ExpiresAt: &expires})
}

// PasswordReset sets a new password with an emailed reset or invite token. Every session of the user ends.
// @Summary Complete a password reset or invite
// @Success 204 {object} nil
// @Failure 400 {object} pufferpanel.ErrorResponse
// @Param body body models.PasswordResetRequest true "Token and new password"
// @Router /auth/password-reset [post]
func PasswordReset(c *gin.Context) {
	middleware.LoginRateLimit(c)
	if c.IsAborted() {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	req := &models.PasswordResetRequest{}
	if err := c.ShouldBindJSON(req); response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	db := middleware.GetDatabase(c)
	us := &services.User{DB: db}

	//check the password first, so a rejected password does not burn the token
	if us.IsSecurePassword(req.Password) != nil || len(req.Password) > 72 {
		response.HandleError(c, pufferpanel.ErrPasswordRequirements, http.StatusBadRequest)
		return
	}

	token, err := (&services.UserToken{DB: db}).Consume(req.Token)
	if err != nil {
		audit.Record(c, audit.Entry{Action: "user.password.reset", TargetType: audit.TargetUser, Failed: true, Details: map[string]interface{}{"reason": "invalid token"}})
		response.HandleError(c, pufferpanel.ErrTokenInvalid, http.StatusBadRequest)
		return
	}

	user, err := us.GetById(token.UserId)
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	if response.HandleError(c, user.SetPassword(req.Password), http.StatusInternalServerError) {
		return
	}
	if response.HandleError(c, us.Update(user), http.StatusInternalServerError) {
		return
	}
	if err = (&services.UserSecurity{DB: db}).SetPasswordResetRequired(user.ID, false); err != nil {
		logging.Error.Printf("clearing password reset flag: %s", err)
	}
	if _, err = (&services.Session{DB: db}).RevokeAllForUser(user.ID, ""); err != nil {
		logging.Error.Printf("revoking sessions after password reset: %s", err)
	}

	audit.Record(c, audit.Entry{Action: "user.password.reset", TargetType: audit.TargetUser, TargetId: cast.ToString(user.ID), TargetName: user.Username, Actor: user,
		Details: map[string]interface{}{"purpose": token.Purpose}})

	if err = services.GetEmailService().SendEmail(user.Email, "passwordChanged", nil, true); err != nil {
		logging.Debug.Printf("sending passwordChanged email: %s", err)
	}
	c.Status(http.StatusNoContent)
}
