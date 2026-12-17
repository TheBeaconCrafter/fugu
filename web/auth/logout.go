package auth

import (
	"errors"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/audit"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/spf13/cast"
	"net/http"
)

func LogoutPost(c *gin.Context) {
	db := middleware.GetDatabase(c)
	ss := services.Session{DB: db}

	var err error
	cookie := c.Query("token")
	if cookie == "" {
		cookie, err = c.Cookie("puffer_auth")
		if errors.Is(err, http.ErrNoCookie) {
			c.Status(http.StatusNoContent)
			return
		}
	}

	//Fugu: record who signed out, when the session still belonged to someone
	if session, err := ss.Validate(cookie); err == nil && session.UserId != nil && session.User.ID != 0 {
		user := session.User
		audit.Record(c, audit.Entry{Action: "auth.logout", TargetType: audit.TargetUser, TargetId: cast.ToString(user.ID), TargetName: user.Username, Actor: &user})
	}
	_ = ss.Expire(cookie)

	setAuthCookies(c, "", 0)
	c.Status(http.StatusNoContent)
}
