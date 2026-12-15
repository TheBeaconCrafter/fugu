package auth

import (
	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
)

func RegisterRoutes(rg *gin.RouterGroup) {
	rg.Use(func(c *gin.Context) {
		middleware.ResponseAndRecover(c)
	})
	rg.POST("login", middleware.LoginRateLimit, middleware.NeedsDatabase, LoginPost)
	rg.POST("logout", middleware.NeedsDatabase, LogoutPost)
	rg.POST("otp", middleware.LoginRateLimit, middleware.NeedsDatabase, OtpPost)
	rg.POST("passkey", middleware.LoginRateLimit, middleware.NeedsDatabase, PasskeyStart)
	rg.PUT("passkey", middleware.LoginRateLimit, middleware.NeedsDatabase, PasskeyFinish)
	rg.POST("register", middleware.LoginRateLimit, middleware.NeedsDatabase, RegisterPost)
	rg.POST("reauth", middleware.AuthMiddleware, middleware.NeedsDatabase, Reauth)
	rg.POST("password-reset", middleware.NeedsDatabase, PasswordReset)
	rg.POST("password-reset/check", middleware.NeedsDatabase, PasswordResetCheck)

	rg.GET("publickey", TokenServiceGetPublicKey)
}
