package auth

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSetAuthCookiesFlags(t *testing.T) {
	gin.SetMode(gin.TestMode)
	oldSameSite := config.PanelWebCookiesSameSite.Value()
	oldSecure := config.PanelWebCookiesSecure.Value()
	t.Cleanup(func() {
		_ = config.PanelWebCookiesSameSite.Set(oldSameSite, false)
		_ = config.PanelWebCookiesSecure.Set(oldSecure, false)
	})

	_ = config.PanelWebCookiesSameSite.Set("Strict", false)
	_ = config.PanelWebCookiesSecure.Set(true, false)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/auth/login", nil)

	setAuthCookies(c, "tok123", 3600)

	cookies := w.Result().Cookies()
	require.Len(t, cookies, 2)
	var authCookie *http.Cookie
	for _, ck := range cookies {
		if ck.Name == "puffer_auth" {
			authCookie = ck
		}
	}
	require.NotNil(t, authCookie)
	assert.True(t, authCookie.HttpOnly)
	assert.True(t, authCookie.Secure, "PanelWebCookiesSecure=true must set Secure even without direct TLS")
	assert.Equal(t, http.SameSiteStrictMode, authCookie.SameSite)

	_ = config.PanelWebCookiesSameSite.Set("Lax", false)
	_ = config.PanelWebCookiesSecure.Set(false, false)
	w2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(w2)
	c2.Request = httptest.NewRequest(http.MethodPost, "/auth/login", nil)
	setAuthCookies(c2, "tok456", 3600)
	for _, ck := range w2.Result().Cookies() {
		if ck.Name == "puffer_auth" {
			assert.False(t, ck.Secure)
			assert.Equal(t, http.SameSiteLaxMode, ck.SameSite)
		}
	}
}

func TestTwoFactorEndpointsRejectMissingSessionWithoutPanic(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(sessions.Sessions("session", cookie.NewStore([]byte("0123456789abcdef0123456789abcdef"))))
	r.Use(func(c *gin.Context) {
		c.Set("db", nil)
		c.Next()
	})
	r.POST("/otp", OtpPost)
	r.POST("/passkey", PasskeyFinish)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/otp", strings.NewReader(`{"token":"123456"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)

	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/passkey", strings.NewReader(`{}`))
	req2.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w2, req2)
	assert.Equal(t, http.StatusBadRequest, w2.Code)
}

func TestPasswordResetEnforcesRateLimitAndSizeLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	oldLimit := config.LoginRateLimit.Value()
	_ = config.LoginRateLimit.Set(2, false)
	t.Cleanup(func() { _ = config.LoginRateLimit.Set(oldLimit, false) })

	r := gin.New()
	r.POST("/check", PasswordResetCheck)

	// Oversized body rejected cleanly
	w := httptest.NewRecorder()
	big := bytes.Repeat([]byte("a"), 8192)
	req := httptest.NewRequest(http.MethodPost, "/check", bytes.NewReader(append([]byte(`{"token":"`), append(big, []byte(`"}`)...)...)))
	req.RemoteAddr = "203.0.113.55:1234"
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)

	// Rate limit kicks in after burst from same IP
	var hit429 bool
	for i := 0; i < 10; i++ {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/check", strings.NewReader(`{`))
		req.RemoteAddr = "203.0.113.99:1234"
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		if w.Code == http.StatusTooManyRequests {
			hit429 = true
			break
		}
	}
	assert.True(t, hit429, "password reset check must enforce login rate limit")
}
