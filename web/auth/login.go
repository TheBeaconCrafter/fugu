package auth

import (
	"encoding/json"
	"errors"
	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/audit"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/spf13/cast"
	"net/http"
	"time"
)

func LoginPost(c *gin.Context) {
	db := middleware.GetDatabase(c)
	us := &services.User{DB: db}

	request := &LoginRequestData{}

	err := c.BindJSON(request)
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	result, err := us.ValidatePasswordLogin(request.Email, request.Password)
	if errors.Is(err, pufferpanel.ErrInvalidCredentials) {
		recordFailedLogin(c, request.Email, "password")
		response.HandleError(c, err, http.StatusBadRequest)
		return
	}
	if errors.Is(err, pufferpanel.ErrAccountSuspended) || errors.Is(err, pufferpanel.ErrAccountLocked) {
		recordBlockedLogin(c, result.User, err)
		response.HandleError(c, err, http.StatusForbidden)
		return
	}
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	if result.NeedsSecondFactor {
		sessionDataJson, err := json.Marshal(result.WebauthnSessionData)
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}

		userSession := sessions.Default(c)
		userSession.Set("user", result.User.Email)
		userSession.Set("time", time.Now().Unix())
		userSession.Set("otpAttempts", 0)
		userSession.Set("passkeyLogin", sessionDataJson)
		err = userSession.Save()
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}
		c.JSON(http.StatusOK, result)
		return
	}

	createLoginSession(c, result.User)
}

func OtpPost(c *gin.Context) {
	db := middleware.GetDatabase(c)
	us := &services.User{DB: db}

	request := &OtpRequestData{}

	err := c.BindJSON(request)
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	userSession := sessions.Default(c)
	email, _ := userSession.Get("user").(string)
	timestamp, _ := userSession.Get("time").(int64)
	attempts, _ := userSession.Get("otpAttempts").(int)

	if email == "" {
		response.HandleError(c, pufferpanel.ErrInvalidSession, http.StatusBadRequest)
		return
	}

	if timestamp < time.Now().Unix()-300 {
		userSession.Clear()
		_ = userSession.Save()
		response.HandleError(c, pufferpanel.ErrSessionExpired, http.StatusBadRequest)
		return
	}

	// After five wrong codes the current code is burned and the session
	// ends, so a second-factor code can't be guessed by repetition.
	lockout := attempts >= 5
	user, err := us.ValidOtp(email, request.Token, lockout)
	if err != nil {
		recordFailedLogin(c, email, "otp")
	}
	if errors.Is(err, pufferpanel.ErrInvalidCredentials) {
		if lockout {
			userSession.Clear()
		} else {
			userSession.Set("otpAttempts", attempts+1)
		}
		_ = userSession.Save()
	}
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	userSession.Clear()
	_ = userSession.Save()

	createLoginSession(c, user)
}

func PasskeyStart(c *gin.Context) {
	db := middleware.GetDatabase(c)
	us := &services.User{DB: db}

	request := &PasskeyLoginRequest{}

	err := c.BindJSON(request)
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	challenge, sessionData, err := us.StartPasskeyLogin(request.Email)
	if errors.Is(err, pufferpanel.ErrInvalidCredentials) {
		response.HandleError(c, err, http.StatusBadRequest)
		return
	}
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	sessionDataJson, err := json.Marshal(sessionData)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	userSession := sessions.Default(c)
	userSession.Set("user", request.Email)
	userSession.Set("time", time.Now().Unix())
	userSession.Set("passkeyLogin", sessionDataJson)
	err = userSession.Save()
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	c.JSON(http.StatusOK, challenge)
}

func PasskeyFinish(c *gin.Context) {
	db := middleware.GetDatabase(c)
	us := &services.User{DB: db}

	sessionData := webauthn.SessionData{}

	userSession := sessions.Default(c)
	email, _ := userSession.Get("user").(string)
	sessionDataJson, _ := userSession.Get("passkeyLogin").([]byte)
	timestamp, _ := userSession.Get("time").(int64)
	if email == "" || len(sessionDataJson) == 0 {
		response.HandleError(c, pufferpanel.ErrInvalidSession, http.StatusBadRequest)
		return
	}
	if timestamp > 0 && timestamp < time.Now().Unix()-300 {
		userSession.Clear()
		_ = userSession.Save()
		response.HandleError(c, pufferpanel.ErrSessionExpired, http.StatusBadRequest)
		return
	}
	err := json.Unmarshal(sessionDataJson, &sessionData)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	user, err := us.ValidatePasskeyLogin(email, c.Request, sessionData)
	if errors.Is(err, pufferpanel.ErrInvalidCredentials) {
		recordFailedLogin(c, email, "passkey")
		response.HandleError(c, err, http.StatusBadRequest)
		return
	}
	if err != nil {
		recordFailedLogin(c, email, "passkey")
	}
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	userSession.Clear()
	_ = userSession.Save()

	createLoginSession(c, user)
}

// createLoginSession finishes an interactive login: it creates the session and records the login.
func createLoginSession(c *gin.Context, user *models.User) {
	createSessionFor(c, user, true)
}

// createSession creates a session without counting it as a login (used by reauth).
func createSession(c *gin.Context, user *models.User) {
	createSessionFor(c, user, false)
}

func createSessionFor(c *gin.Context, user *models.User, isLogin bool) {
	db := middleware.GetDatabase(c)
	ps := &services.Permission{DB: db}
	ss := &services.Session{DB: db}
	secs := &services.UserSecurity{DB: db}

	perms, err := ps.GetForUserAndServer(user.ID, "")
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	if !scopes.ContainsScope(perms.Scopes, scopes.ScopeLogin) {
		if isLogin {
			recordBlockedLogin(c, user, pufferpanel.ErrLoginNotPermitted)
		}
		response.HandleError(c, pufferpanel.ErrLoginNotPermitted, http.StatusForbidden)
		return
	}

	sec, err := secs.Get(user.ID)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	if err = services.LoginError(sec, time.Now()); err != nil {
		if isLogin {
			recordBlockedLogin(c, user, err)
		}
		response.HandleError(c, err, http.StatusForbidden)
		return
	}

	session, err := ss.CreateForUserWithOrigin(user, services.SessionOrigin{Ip: c.ClientIP(), UserAgent: c.Request.UserAgent()})
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	if isLogin {
		if err = secs.RecordLoginSuccess(user.ID, c.ClientIP()); err != nil {
			logging.Error.Printf("recording login: %s", err)
		}
		audit.Record(c, audit.Entry{Action: "auth.login", TargetType: audit.TargetUser, TargetId: cast.ToString(user.ID), TargetName: user.Username, Actor: user})
		services.NotifyLoginFromNewIp(&services.Profile{DB: db}, user, c.ClientIP())
	}

	data := &LoginResponse{}
	data.Scopes = perms.Scopes
	data.PasswordChangeRequired = sec.PasswordResetRequired

	maxAge := int(services.UserSessionLifetime() / time.Second)
	setAuthCookies(c, session, maxAge)

	c.JSON(http.StatusOK, data)
}

func authCookieSameSite() http.SameSite {
	switch config.PanelWebCookiesSameSite.Value() {
	case "None":
		return http.SameSiteNoneMode
	case "Lax":
		return http.SameSiteLaxMode
	default:
		return http.SameSiteStrictMode
	}
}

func setAuthCookies(c *gin.Context, session string, maxAge int) {
	secure := c.Request.TLS != nil || config.PanelWebCookiesSecure.Value()
	c.SetSameSite(authCookieSameSite())
	c.SetCookie("puffer_auth", session, maxAge, "/", "", secure, true)
	c.SetCookie("puffer_auth_expires", "", maxAge, "/", "", secure, false)
}

type LoginRequestData struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type LoginResponse struct {
	Scopes            []*scopes.Scope `json:"scopes,omitempty"`
	NeedsSecondFactor bool            `json:"needsSecondFactor"`
	// PasswordChangeRequired (Fugu) is set when an administrator requires a new password; until it is changed
	// through PUT /api/self, other API calls answer 403 ErrPasswordChangeRequired.
	PasswordChangeRequired bool `json:"passwordChangeRequired,omitempty"`
}

type OtpRequestData struct {
	Token string `json:"token"`
}

type PasskeyLoginRequest struct {
	Email string `json:"email"`
}

// recordFailedLogin counts a failed attempt against the account of email (if it exists), locks it when the
// lockout threshold is reached, and records the attempt in the audit log.
func recordFailedLogin(c *gin.Context, email, method string) {
	db := middleware.GetDatabase(c)
	us := &services.User{DB: db}

	if len(email) > 255 {
		email = email[:255]
	}
	entry := audit.Entry{
		Action:     "auth.login.failed",
		TargetType: audit.TargetUser,
		Failed:     true,
		Details:    map[string]interface{}{"email": email, "method": method},
	}

	user, err := us.GetByEmail(email)
	if err == nil && user != nil && user.ID != 0 {
		entry.TargetId = cast.ToString(user.ID)
		entry.TargetName = user.Username
		locked, err := (&services.UserSecurity{DB: db}).RecordLoginFailure(user.ID)
		if err != nil {
			logging.Error.Printf("recording failed login: %s", err)
		}
		if locked {
			audit.Record(c, audit.Entry{
				Action:     "user.lock.auto",
				TargetType: audit.TargetUser,
				TargetId:   cast.ToString(user.ID),
				TargetName: user.Username,
				Details:    map[string]interface{}{"reason": "too many failed login attempts"},
			})
		}
	}
	audit.Record(c, entry)
}

// recordBlockedLogin records a login with valid credentials that was refused (suspended, locked, no login scope).
func recordBlockedLogin(c *gin.Context, user *models.User, reason error) {
	entry := audit.Entry{
		Action:     "auth.login.failed",
		TargetType: audit.TargetUser,
		Failed:     true,
		Details:    map[string]interface{}{"reason": pufferpanel.FromError(reason).Code},
	}
	if user != nil {
		entry.TargetId = cast.ToString(user.ID)
		entry.TargetName = user.Username
	}
	audit.Record(c, entry)
}
