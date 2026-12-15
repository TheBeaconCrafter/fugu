package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/audit"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/spf13/cast"
)

func registerSelfSessions(g *gin.RouterGroup) {
	g.Handle("GET", "/sessions", middleware.RequiresPermission(scopes.ScopeLogin), getSelfSessions)
	g.Handle("DELETE", "/sessions", middleware.RequiresPermission(scopes.ScopeLogin), revokeSelfSessions)
	g.Handle("OPTIONS", "/sessions", response.CreateOptions("GET", "DELETE"))

	g.Handle("DELETE", "/sessions/:sessionId", middleware.RequiresPermission(scopes.ScopeLogin), revokeSelfSession)
	g.Handle("OPTIONS", "/sessions/:sessionId", response.CreateOptions("DELETE"))
}

// @Summary List your sessions
// @Description Lists your active sessions (browser logins and tokens of your OAuth2 clients). "current" marks the one making this request.
// @Success 200 {array} models.SessionView
// @Router /api/self/sessions [get]
// @Security OAuth2Application[login]
func getSelfSessions(c *gin.Context) {
	user := currentUser(c)
	list, err := (&services.Session{DB: middleware.GetDatabase(c)}).ListForUser(user.ID, middleware.GetToken(c))
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusOK, list)
}

// @Summary Log out your other sessions
// @Description Ends all of your sessions except the current one.
// @Success 204 {object} nil
// @Router /api/self/sessions [delete]
// @Security OAuth2Application[login]
func revokeSelfSessions(c *gin.Context) {
	user := currentUser(c)
	n, err := (&services.Session{DB: middleware.GetDatabase(c)}).RevokeAllForUser(user.ID, middleware.GetToken(c))
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	audit.Record(c, userEntry("self.sessions.revoke", user, map[string]interface{}{"count": n}))
	c.Status(http.StatusNoContent)
}

// @Summary End one of your sessions
// @Success 204 {object} nil
// @Failure 404 {object} pufferpanel.ErrorResponse
// @Param sessionId path uint true "Session ID"
// @Router /api/self/sessions/{sessionId} [delete]
// @Security OAuth2Application[login]
func revokeSelfSession(c *gin.Context) {
	user := currentUser(c)
	sessionId, err := cast.ToUintE(c.Param("sessionId"))
	if err != nil || sessionId == 0 {
		response.HandleError(c, pufferpanel.ErrInvalidField("sessionId"), http.StatusBadRequest)
		return
	}
	if response.HandleError(c, (&services.Session{DB: middleware.GetDatabase(c)}).RevokeForUser(user.ID, sessionId), http.StatusInternalServerError) {
		return
	}
	audit.Record(c, userEntry("self.session.revoke", user, map[string]interface{}{"sessionId": sessionId}))
	c.Status(http.StatusNoContent)
}
