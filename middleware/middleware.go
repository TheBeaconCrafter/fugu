package middleware

import (
	"errors"
	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/servers"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/pufferpanel/pufferpanel/v3/utils"
	"net/http"
	"runtime/debug"
	"strings"
)

func ResponseAndRecover(c *gin.Context) {
	defer func() {
		if err := recover(); err != nil {
			if _, ok := err.(error); !ok {
				err = errors.New(utils.ToString(err))
			}
			response.HandleError(c, err.(error), http.StatusInternalServerError)

			logging.Error.Printf("Error handling route\n%+v\n%s", err, debug.Stack())
			c.Abort()
		}
	}()

	c.Next()
}

func Recover(c *gin.Context) {
	defer func() {
		if err := recover(); err != nil {
			logging.Error.Printf("Error handling route\n%+v\n%s", err, debug.Stack())
			c.AbortWithStatus(http.StatusInternalServerError)
		}
	}()

	c.Next()
}

func RequiresPermission(perm *scopes.Scope) gin.HandlerFunc {
	return func(c *gin.Context) {
		requiresPermission(c, perm)
	}
}

// RequiresAnyPermission lets the request through when the user holds at least one of the scopes.
func RequiresAnyPermission(perms ...*scopes.Scope) gin.HandlerFunc {
	return func(c *gin.Context) {
		requiresPermission(c, perms...)
	}
}

func requiresPermission(c *gin.Context, required ...*scopes.Scope) {
	//fail-safe in the event something pukes, we don't end up accidentally giving rights to something they should not
	actuallyFinished := false
	defer func() {
		if !actuallyFinished && !c.IsAborted() {
			c.AbortWithStatus(http.StatusInternalServerError)
		}
	}()

	if len(required) == 0 {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}

	NeedsDatabase(c)
	if c.IsAborted() {
		return
	}

	userGin, exists := c.Get("user")
	if !exists {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	user, ok := userGin.(*models.User)
	if !ok {
		panic("user not defined")
	}

	//we now have a user and they are allowed to access something, let's confirm they have server access
	serverId := c.Param("serverId")
	for _, perm := range required {
		if perm.ForServer && serverId == "" {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
	}

	db := GetDatabase(c)
	ps := &services.Permission{DB: db}

	//the global permission set applies to every server, so for server routes both sets are checked, in one query
	allowed, global, err := ps.HasAnyPermission(user.ID, serverId, required...)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	if !allowed {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}

	if needsTwoFactor, err := adminMustEnrollTwoFactor(db, user, global, required...); response.HandleError(c, err, http.StatusInternalServerError) {
		return
	} else if needsTwoFactor {
		response.HandleError(c, pufferpanel.ErrTwoFactorRequired, http.StatusForbidden)
		return
	}

	//upstream always stored an empty list here; kept for handlers that read it
	c.Set("scopes", make([]*scopes.Scope, 0))
	actuallyFinished = true
}

func GetToken(c *gin.Context) string {
	//use header first, because we set that a lot
	authHeader := c.Request.Header.Get("Authorization")

	if authHeader != "" {
		authHeader = strings.TrimSpace(authHeader)
		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) != 2 {
			return ""
		}

		if parts[0] != "Bearer" || parts[1] == "" {
			return ""
		}

		return parts[1]
	}

	cookie, err := c.Cookie("puffer_auth")
	if errors.Is(err, http.ErrNoCookie) {
		return ""
	}
	return strings.TrimSpace(cookie)
}

func ResolveServerPanel(c *gin.Context) {
	serverId := c.Param("serverId")
	if serverId == "" {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}

	db := GetDatabase(c)
	ss := &services.Server{DB: db}
	server, err := ss.Get(serverId)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	} else if server == nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	// Fugu: while a server is moved to another node (docs/features/server-move.md) nothing may change it;
	// reading (files, console, status) still works
	if blockedByMove(c.Request.Method, serverId) {
		response.HandleError(c, pufferpanel.ErrServerMoving, http.StatusConflict)
		return
	}
	c.Set("server", server)
}

// blockedByMove reports whether a request with this method must wait until the server's move finished.
func blockedByMove(method, serverId string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return services.IsServerMoving(serverId)
}

func ResolveServerNode(c *gin.Context) {
	serverId := c.Param("serverId")
	if serverId == "" {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}

	server := servers.GetFromCache(serverId)
	if server == nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	c.Set("program", server)
}
