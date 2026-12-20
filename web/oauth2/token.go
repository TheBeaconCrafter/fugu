package oauth2

import (
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/audit"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/oauth2"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"net/http"
	"strings"
	"time"
)

const expiresIn = int64(time.Hour / time.Second)

// @Summary Authenticate
// @Description Get a OAuth2 token to consume this API
// @Param request formData OAuth2TokenRequest true "OAuth2 token request"
// @Success 200 {object} oauth2.TokenResponse
// @Failure 400 {object} oauth2.ErrorResponse
// @Failure 401 {object} oauth2.ErrorResponse
// @Failure 500 {object} oauth2.ErrorResponse
// @Accept x-www-form-urlencoded
// @Produce json
// @Router /oauth2/token [post]
func handleTokenRequest(c *gin.Context) {
	var request OAuth2TokenRequest
	err := c.MustBindWith(&request, binding.FormPost)
	if err != nil {
		c.JSON(http.StatusBadRequest, &oauth2.ErrorResponse{Error: "invalid_request", ErrorDescription: err.Error()})
		return
	}

	db := middleware.GetDatabase(c)
	if db == nil {
		c.JSON(http.StatusInternalServerError, &oauth2.ErrorResponse{Error: "invalid_request", ErrorDescription: "database not available"})
		return
	}

	session := &services.Session{DB: db}

	switch strings.ToLower(request.GrantType) {
	case "client_credentials":
		{
			os := &services.OAuth2{DB: db}
			client, err := os.Get(request.ClientId)
			if err != nil {
				c.JSON(http.StatusBadRequest, &oauth2.ErrorResponse{Error: "invalid_request", ErrorDescription: err.Error()})
				return
			}

			if !client.ValidateSecret(request.ClientSecret) {
				audit.Record(c, audit.Entry{Action: "oauth2.token.failed", TargetType: audit.TargetClient, TargetId: client.ClientId, Failed: true})
				c.JSON(http.StatusBadRequest, &oauth2.ErrorResponse{Error: "invalid_client"})
				return
			}

			//Fugu: clients of suspended or locked accounts get no tokens
			if err = (&services.UserSecurity{DB: db}).CheckLogin(client.UserId); err != nil {
				audit.Record(c, audit.Entry{Action: "oauth2.token.failed", TargetType: audit.TargetClient, TargetId: client.ClientId, Failed: true,
					Details: map[string]interface{}{"reason": pufferpanel.FromError(err).Code}})
				c.JSON(http.StatusBadRequest, &oauth2.ErrorResponse{Error: "unauthorized_client", ErrorDescription: pufferpanel.FromError(err).Message})
				return
			}

			token, err := session.CreateForClientWithOrigin(client, services.SessionOrigin{Ip: c.ClientIP(), UserAgent: c.Request.UserAgent()})
			if err != nil {
				if response.HandleError(c, err, http.StatusInternalServerError) {
					return
				}
			}

			var serverId string
			if client.Server != nil {
				serverId = client.Server.Identifier
			}

			var allScopes []string
			ps := &services.Permission{DB: db}
			perms, err := ps.GetForUserAndServer(client.UserId, serverId)
			if response.HandleError(c, err, http.StatusInternalServerError) {
				return
			}

			if !scopes.ContainsScope(perms.Scopes, scopes.ScopeLogin) {
				//because servers don't have an explicit login scope, we need to check the root user
				if serverId == "" {
					c.AbortWithStatus(http.StatusForbidden)
					return
				}

				userPerms, err := ps.GetForUserAndServer(client.UserId, "")
				if response.HandleError(c, err, http.StatusInternalServerError) {
					return
				}

				if !scopes.ContainsScope(userPerms.Scopes, scopes.ScopeLogin) {
					c.AbortWithStatus(http.StatusForbidden)
					return
				}
			}
			for _, v := range perms.Scopes {
				allScopes = append(allScopes, v.String())
			}

			c.JSON(http.StatusOK, &oauth2.TokenResponse{
				AccessToken: token,
				TokenType:   "Bearer",
				Scope:       strings.Join(allScopes, " "),
				ExpiresIn:   expiresIn,
			})
			return
		}
	case "password":
		{
			auth := strings.TrimSpace(c.GetHeader("Authorization"))
			if auth == "" || !strings.HasPrefix(auth, "Bearer ") {
				c.Header("WWW-Authenticate", "Bearer")
				c.JSON(http.StatusUnauthorized, &oauth2.ErrorResponse{Error: "invalid_client"})
				return
			}

			//validate this is a bearer token and a good JWT token
			auth = strings.TrimPrefix(auth, "Bearer ")
			node, err := session.ValidateNode(auth)
			if err != nil {
				c.JSON(http.StatusBadRequest, &oauth2.ErrorResponse{Error: "invalid_request", ErrorDescription: err.Error()})
				return
			}

			us := &services.User{DB: db}
			ss := &services.Server{DB: db}

			//get user and server information
			parts := strings.SplitN(request.Username, "#", 2)
			if len(parts) != 2 {
				c.JSON(http.StatusBadRequest, &oauth2.ErrorResponse{Error: "invalid_request", ErrorDescription: "bad username"})
				return
			}
			user, err := us.GetByEmail(parts[0])
			if err != nil {
				c.JSON(http.StatusBadRequest, &oauth2.ErrorResponse{Error: "invalid_request", ErrorDescription: err.Error()})
				return
			}

			server, err := ss.Get(parts[1])
			if err != nil {
				c.JSON(http.StatusBadRequest, &oauth2.ErrorResponse{Error: "invalid_request", ErrorDescription: err.Error()})
				return
			}

			//ensure the node asking for the credential check is where this server is
			if server.Node.ID != node.ID {
				c.JSON(http.StatusBadRequest, &oauth2.ErrorResponse{Error: "invalid_request", ErrorDescription: "no access"})
				return
			}

			//Fugu: no file changes while the server is moved to another node (docs/features/server-move.md)
			if services.IsServerMoving(server.Identifier) {
				recordSftpLogin(c, user, server, node, false, "server is being moved")
				c.JSON(http.StatusBadRequest, &oauth2.ErrorResponse{Error: "invalid_request", ErrorDescription: "no access"})
				return
			}

			//validate their credentials
			var token string
			result, err := us.ValidatePasswordLogin(user.Email, request.Password)
			if err != nil {
				recordSftpLogin(c, user, server, node, false, "invalid credentials")
				c.JSON(http.StatusBadRequest, &oauth2.ErrorResponse{Error: "invalid_request", ErrorDescription: "no access"})
				return
			}

			user = result.User

			//confirm user has access to this server
			ps := &services.Permission{DB: db}
			allowed, err := ps.HasPermission(user.ID, server.Identifier, scopes.ScopeServerSftp)
			if err != nil {
				c.JSON(http.StatusBadRequest, &oauth2.ErrorResponse{Error: "invalid_request", ErrorDescription: err.Error()})
				return
			}

			if !allowed {
				recordSftpLogin(c, user, server, node, false, "no sftp permission")
				c.JSON(http.StatusBadRequest, &oauth2.ErrorResponse{Error: "invalid_request", ErrorDescription: "no access"})
				return
			}

			//at this point, their login credentials were valid, and we need to shortcut because otp
			sessionService := &services.Session{DB: db}
			token, err = sessionService.CreateForUser(user)
			if err != nil {
				logging.Error.Printf("Error generating token: %s", err.Error())
				c.JSON(http.StatusBadRequest, &oauth2.ErrorResponse{Error: "invalid_request", ErrorDescription: "no access"})
				return
			}

			recordSftpLogin(c, user, server, node, true, "")
			c.JSON(http.StatusOK, &oauth2.TokenResponse{
				AccessToken: token,
				TokenType:   "Bearer",
				Scope:       server.Identifier + ":" + scopes.ScopeServerSftp.String(),
				ExpiresIn:   expiresIn,
			})
		}
	default:
		c.JSON(http.StatusBadRequest, &oauth2.ErrorResponse{Error: "unsupported_grant_type"})
	}
}

type OAuth2TokenRequest struct {
	GrantType    string `form:"grant_type"`
	ClientId     string `form:"client_id"`
	ClientSecret string `form:"client_secret"`
	Username     string `form:"username"`
	Password     string `form:"password"`
} //@name OAuth2TokenRequest

// recordSftpLogin records an SFTP sign-in checked for a node. The IP is the node's: the SFTP client's address
// is not passed on.
func recordSftpLogin(c *gin.Context, user *models.User, server *models.Server, node *models.Node, ok bool, reason string) {
	e := audit.Entry{Action: "auth.sftp", TargetType: audit.TargetServer, TargetId: server.Identifier, TargetName: server.Name,
		Failed: !ok, Details: map[string]interface{}{"node": node.DisplayName()}}
	if !ok {
		e.Action = "auth.sftp.failed"
		e.Details["reason"] = reason
		e.Details["email"] = user.Email
	} else {
		e.Actor = user
	}
	audit.Record(c, e)
}
