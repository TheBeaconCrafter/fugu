package api

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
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
)

// registerUsersAdmin adds Fugu's user management endpoints next to the upstream /api/users routes.
func registerUsersAdmin(g *gin.RouterGroup) {
	g.Handle("GET", "/details", middleware.RequiresPermission(scopes.ScopeUserInfoSearch), searchUserDetails)
	g.Handle("OPTIONS", "/details", response.CreateOptions("GET"))

	g.Handle("POST", "/bulk", middleware.RequiresPermission(scopes.ScopeUserInfoView), bulkUsers)
	g.Handle("OPTIONS", "/bulk", response.CreateOptions("POST"))

	g.Handle("GET", "/:id/details", middleware.RequiresPermission(scopes.ScopeUserInfoView), getUserDetails)
	g.Handle("OPTIONS", "/:id/details", response.CreateOptions("GET"))

	g.Handle("PUT", "/:id/status", middleware.RequiresPermission(scopes.ScopeUserStatusEdit), setUserStatus)
	g.Handle("OPTIONS", "/:id/status", response.CreateOptions("PUT"))

	g.Handle("PUT", "/:id/password-reset-required", middleware.RequiresPermission(scopes.ScopeUserSecurityEdit), setUserPasswordResetRequired)
	g.Handle("OPTIONS", "/:id/password-reset-required", response.CreateOptions("PUT"))

	g.Handle("POST", "/:id/password-reset", middleware.RequiresPermission(scopes.ScopeUserSecurityEdit), sendUserPasswordReset)
	g.Handle("OPTIONS", "/:id/password-reset", response.CreateOptions("POST"))

	g.Handle("POST", "/:id/invite", middleware.RequiresPermission(scopes.ScopeUserSecurityEdit), sendUserInvite)
	g.Handle("OPTIONS", "/:id/invite", response.CreateOptions("POST"))

	g.Handle("POST", "/:id/2fa/reset", middleware.RequiresPermission(scopes.ScopeUserSecurityEdit), resetUserTwoFactor)
	g.Handle("OPTIONS", "/:id/2fa/reset", response.CreateOptions("POST"))

	g.Handle("GET", "/:id/sessions", middleware.RequiresPermission(scopes.ScopeUserSessionsView), getUserSessions)
	g.Handle("DELETE", "/:id/sessions", middleware.RequiresPermission(scopes.ScopeUserSessionsEdit), revokeUserSessions)
	g.Handle("OPTIONS", "/:id/sessions", response.CreateOptions("GET", "DELETE"))

	g.Handle("DELETE", "/:id/sessions/:sessionId", middleware.RequiresPermission(scopes.ScopeUserSessionsEdit), revokeUserSession)
	g.Handle("OPTIONS", "/:id/sessions/:sessionId", response.CreateOptions("DELETE"))

	g.Handle("GET", "/:id/clients", middleware.RequiresPermission(scopes.ScopeUserSessionsView), getUserClients)
	g.Handle("OPTIONS", "/:id/clients", response.CreateOptions("GET"))

	g.Handle("DELETE", "/:id/clients/:clientId", middleware.RequiresPermission(scopes.ScopeUserSessionsEdit), revokeUserClient)
	g.Handle("OPTIONS", "/:id/clients/:clientId", response.CreateOptions("DELETE"))

	g.Handle("GET", "/:id/servers", middleware.RequiresPermission(scopes.ScopeUserPermsView), getUserServerAccess)
	g.Handle("OPTIONS", "/:id/servers", response.CreateOptions("GET"))

	g.Handle("PUT", "/:id/roles", middleware.RequiresPermission(scopes.ScopeUserPermsEdit), applyUserRoles)
	g.Handle("OPTIONS", "/:id/roles", response.CreateOptions("PUT"))

	g.Handle("DELETE", "/:id/roles/:roleId", middleware.RequiresPermission(scopes.ScopeUserPermsEdit), removeUserRole)
	g.Handle("OPTIONS", "/:id/roles/:roleId", response.CreateOptions("DELETE"))
}

// @Summary Search users with details
// @Description Lists users with status, last login, admin flag and roles. Filters: q (username or email contains), username/email (* wildcards), status, role (role ID), admin, lastLoginAfter/lastLoginBefore (RFC 3339), neverLoggedIn. Sort: id, username, email, createdAt, lastLogin, status; order asc or desc.
// @Success 200 {object} models.UserDetailSearchResponse
// @Failure 400 {object} pufferpanel.ErrorResponse
// @Failure 403 {object} pufferpanel.ErrorResponse
// @Param query query models.UserDetailSearch false "Filters"
// @Router /api/users/details [get]
// @Security OAuth2Application[users.info.search]
func searchUserDetails(c *gin.Context) {
	search := &models.UserDetailSearch{}
	if err := c.ShouldBindQuery(search); err != nil {
		response.HandleError(c, pufferpanel.ErrInvalidField("query"), http.StatusBadRequest)
		return
	}

	filter := services.UserFilter{
		Query:    search.Query,
		Username: search.Username,
		Email:    search.Email,
		Status:   search.Status,
		RoleId:   search.RoleId,
		Sort:     search.Sort,
	}
	var err error
	if filter.Admin, err = parseBoolParam("admin", search.Admin); response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	if filter.NeverLoggedIn, err = parseBoolParam("neverLoggedIn", search.NeverLoggedIn); response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	if filter.LastLoginAfter, err = parseTimeParam("lastLoginAfter", search.LastLoginAfter); response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	if filter.LastLoginBefore, err = parseTimeParam("lastLoginBefore", search.LastLoginBefore); response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	if filter.Desc, err = parseOrder(search.Order, false); response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	if !services.IsValidUserSort(filter.Sort) {
		response.HandleError(c, pufferpanel.ErrInvalidField("sort"), http.StatusBadRequest)
		return
	}
	if filter.Status != "" && !models.IsValidUserStatus(filter.Status) {
		response.HandleError(c, pufferpanel.ErrInvalidField("status"), http.StatusBadRequest)
		return
	}
	filter.Page, filter.PageSize = clampPage(search.Page, search.PageLimit)

	us := &services.User{DB: middleware.GetDatabase(c)}
	users, total, err := us.SearchDetails(filter)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	c.JSON(http.StatusOK, &models.UserDetailSearchResponse{
		Users: users,
		Metadata: &pufferpanel.Metadata{Paging: &pufferpanel.Paging{
			Page:    filter.Page,
			Size:    filter.PageSize,
			MaxSize: MaxPageSize,
			Total:   total,
		}},
	})
}

// @Summary Get user details
// @Success 200 {object} models.UserDetailView
// @Failure 400 {object} pufferpanel.ErrorResponse
// @Failure 404 {object} pufferpanel.ErrorResponse
// @Param id path uint true "User ID"
// @Router /api/users/{id}/details [get]
// @Security OAuth2Application[users.info.view]
func getUserDetails(c *gin.Context) {
	user, ok := userFromParam(c)
	if !ok {
		return
	}
	details, err := (&services.User{DB: middleware.GetDatabase(c)}).GetDetails(user)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusOK, details)
}

// @Summary Set user status
// @Description Suspends, locks or reactivates a user. Blocking statuses end every session at once. You cannot block yourself or the last active admin.
// @Success 204 {object} nil
// @Failure 400 {object} pufferpanel.ErrorResponse
// @Failure 404 {object} pufferpanel.ErrorResponse
// @Failure 409 {object} pufferpanel.ErrorResponse
// @Param id path uint true "User ID"
// @Param body body models.UserStatusRequest true "New status"
// @Router /api/users/{id}/status [put]
// @Security OAuth2Application[users.status.edit]
func setUserStatus(c *gin.Context) {
	user, ok := userFromParam(c)
	if !ok {
		return
	}
	req := &models.UserStatusRequest{}
	if err := c.ShouldBindJSON(req); response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	if handleDoError(c, doSetStatus(c, middleware.GetDatabase(c), currentUser(c), user, req.Status, req.Reason)) {
		return
	}
	c.Status(http.StatusNoContent)
}

// @Summary Require a password change
// @Description Sets or clears "change password on next login". While set, the user's sessions can only read their account and change the password.
// @Success 204 {object} nil
// @Param id path uint true "User ID"
// @Param body body models.PasswordResetRequiredRequest true "Flag"
// @Router /api/users/{id}/password-reset-required [put]
// @Security OAuth2Application[users.security.edit]
func setUserPasswordResetRequired(c *gin.Context) {
	user, ok := userFromParam(c)
	if !ok {
		return
	}
	req := &models.PasswordResetRequiredRequest{}
	if err := c.ShouldBindJSON(req); response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	if handleDoError(c, doRequirePasswordReset(c, middleware.GetDatabase(c), currentUser(c), user, req.Required)) {
		return
	}
	c.Status(http.StatusNoContent)
}

// @Summary Send a password reset email
// @Description Emails the user a single-use link (valid 24h) to set a new password. With returnLink the link is also returned.
// @Success 200 {object} models.UserEmailActionResponse
// @Failure 400 {object} pufferpanel.ErrorResponse
// @Param id path uint true "User ID"
// @Param body body models.UserEmailActionRequest false "Options"
// @Router /api/users/{id}/password-reset [post]
// @Security OAuth2Application[users.security.edit]
func sendUserPasswordReset(c *gin.Context) {
	sendUserToken(c, models.UserTokenPurposeReset)
}

// @Summary Send (or resend) an invite email
// @Description Emails the user a single-use link (valid 7 days) to choose their password. Older invite links stop working.
// @Success 200 {object} models.UserEmailActionResponse
// @Failure 400 {object} pufferpanel.ErrorResponse
// @Param id path uint true "User ID"
// @Param body body models.UserEmailActionRequest false "Options"
// @Router /api/users/{id}/invite [post]
// @Security OAuth2Application[users.security.edit]
func sendUserInvite(c *gin.Context) {
	sendUserToken(c, models.UserTokenPurposeInvite)
}

func sendUserToken(c *gin.Context, purpose string) {
	user, ok := userFromParam(c)
	if !ok {
		return
	}
	req := &models.UserEmailActionRequest{}
	if !bindOptionalJSON(c, req) {
		return
	}
	db := middleware.GetDatabase(c)
	actor := currentUser(c)
	if handleDoError(c, guardAdminTarget(db, actor, user)) {
		return
	}

	lifetime := services.ResetTokenLifetime
	template := "passwordReset"
	action := "user.password.reset_email"
	if purpose == models.UserTokenPurposeInvite {
		lifetime = services.InviteTokenLifetime
		template = "accountInvite"
		action = "user.invite"
	}

	plain, token, err := (&services.UserToken{DB: db}).Issue(user.ID, purpose, lifetime, &actor.ID)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	link := strings.TrimRight(config.MasterUrl.Value(), "/") + "/auth/reset-password?token=" + url.QueryEscape(plain)
	if purpose == models.UserTokenPurposeInvite {
		link += "&invite=1"
	}
	data := map[string]interface{}{
		"RESET_LINK":  link,
		"INVITE_LINK": link,
		"USERNAME":    user.Username,
		"EMAIL":       user.Email,
	}

	es := services.GetEmailService()
	err = es.SendEmail(user.Email, template, data, false)
	if err != nil && pufferpanel.FromError(err).Code == "ErrNoTemplate" && template != "passwordReset" {
		//custom template folders made before Fugu have no invite template; the reset template carries the same link
		err = es.SendEmail(user.Email, "passwordReset", data, false)
	}

	resp := &models.UserEmailActionResponse{Sent: err == nil, ExpiresAt: token.ExpiresAt}
	if err != nil {
		logging.Error.Printf("sending %s email: %s", template, err)
		if !req.ReturnLink {
			status := http.StatusInternalServerError
			if pufferpanel.FromError(err).Code == pufferpanel.ErrEmailNotConfigured.Code {
				status = http.StatusBadRequest
			}
			response.HandleError(c, err, status)
			return
		}
		resp.Error = pufferpanel.FromError(err).Code
	}
	if req.ReturnLink {
		resp.Link = link
	}

	audit.Record(c, userEntry(action, user, map[string]interface{}{"sent": resp.Sent, "linkReturned": req.ReturnLink}))
	c.JSON(http.StatusOK, resp)
}

// @Summary Reset a user's second factors
// @Description Removes the user's OTP (with recovery codes) and/or passkeys. Without a body both are removed.
// @Success 204 {object} nil
// @Param id path uint true "User ID"
// @Param body body models.TwoFactorResetRequest false "What to remove"
// @Router /api/users/{id}/2fa/reset [post]
// @Security OAuth2Application[users.security.edit]
func resetUserTwoFactor(c *gin.Context) {
	user, ok := userFromParam(c)
	if !ok {
		return
	}
	req := &models.TwoFactorResetRequest{}
	if !bindOptionalJSON(c, req) {
		return
	}
	resetOtp := req.Otp == nil || *req.Otp
	resetPasskeys := req.Passkeys == nil || *req.Passkeys

	db := middleware.GetDatabase(c)
	if handleDoError(c, guardAdminTarget(db, currentUser(c), user)) {
		return
	}
	us := &services.User{DB: db}
	hadOtp := user.OtpActive || user.OtpSecret != ""
	if resetOtp && hadOtp {
		if err := us.DisableOtp(user.ID); response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}
		if err := services.GetEmailService().SendEmail(user.Email, "otpDisabled", nil, true); err != nil {
			logging.Debug.Printf("sending otpDisabled email: %s", err)
		}
	}
	if resetPasskeys {
		if err := us.DeleteAllPasskeys(user.ID); response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}
	}
	audit.Record(c, userEntry("user.2fa.reset", user, map[string]interface{}{"otp": resetOtp && hadOtp, "passkeys": resetPasskeys}))
	c.Status(http.StatusNoContent)
}

// @Summary List a user's sessions
// @Success 200 {array} models.SessionView
// @Param id path uint true "User ID"
// @Router /api/users/{id}/sessions [get]
// @Security OAuth2Application[users.sessions.view]
func getUserSessions(c *gin.Context) {
	user, ok := userFromParam(c)
	if !ok {
		return
	}
	list, err := (&services.Session{DB: middleware.GetDatabase(c)}).ListForUser(user.ID, middleware.GetToken(c))
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusOK, list)
}

// @Summary Revoke all sessions of a user
// @Description Ends every session of the user, including tokens issued to their OAuth2 clients (the caller's own session is kept).
// @Success 204 {object} nil
// @Param id path uint true "User ID"
// @Router /api/users/{id}/sessions [delete]
// @Security OAuth2Application[users.sessions.edit]
func revokeUserSessions(c *gin.Context) {
	user, ok := userFromParam(c)
	if !ok {
		return
	}
	if handleDoError(c, doRevokeSessions(c, middleware.GetDatabase(c), currentUser(c), user, middleware.GetToken(c))) {
		return
	}
	c.Status(http.StatusNoContent)
}

// @Summary Revoke one session of a user
// @Success 204 {object} nil
// @Failure 404 {object} pufferpanel.ErrorResponse
// @Param id path uint true "User ID"
// @Param sessionId path uint true "Session ID"
// @Router /api/users/{id}/sessions/{sessionId} [delete]
// @Security OAuth2Application[users.sessions.edit]
func revokeUserSession(c *gin.Context) {
	user, ok := userFromParam(c)
	if !ok {
		return
	}
	sessionId, err := cast.ToUintE(c.Param("sessionId"))
	if err != nil || sessionId == 0 {
		response.HandleError(c, pufferpanel.ErrInvalidField("sessionId"), http.StatusBadRequest)
		return
	}
	db := middleware.GetDatabase(c)
	if handleDoError(c, guardAdminTarget(db, currentUser(c), user)) {
		return
	}
	if response.HandleError(c, (&services.Session{DB: db}).RevokeForUser(user.ID, sessionId), http.StatusInternalServerError) {
		return
	}
	audit.Record(c, userEntry("user.session.revoke", user, map[string]interface{}{"sessionId": sessionId}))
	c.Status(http.StatusNoContent)
}

// @Summary List a user's OAuth2 clients
// @Success 200 {array} models.ClientView
// @Param id path uint true "User ID"
// @Router /api/users/{id}/clients [get]
// @Security OAuth2Application[users.sessions.view]
func getUserClients(c *gin.Context) {
	user, ok := userFromParam(c)
	if !ok {
		return
	}
	clients, err := (&services.OAuth2{DB: middleware.GetDatabase(c)}).GetForUser(user.ID)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	result := make([]*models.ClientView, len(clients))
	for k, v := range clients {
		result[k] = &models.ClientView{ClientId: v.ClientId, Name: v.Name, Description: v.Description}
		if v.ServerId != nil {
			result[k].ServerId = *v.ServerId
		}
	}
	c.JSON(http.StatusOK, result)
}

// @Summary Revoke a user's OAuth2 client
// @Description Deletes the client, its permissions and every token issued to it.
// @Success 204 {object} nil
// @Failure 404 {object} pufferpanel.ErrorResponse
// @Param id path uint true "User ID"
// @Param clientId path string true "Client ID"
// @Router /api/users/{id}/clients/{clientId} [delete]
// @Security OAuth2Application[users.sessions.edit]
func revokeUserClient(c *gin.Context) {
	user, ok := userFromParam(c)
	if !ok {
		return
	}
	db := middleware.GetDatabase(c)
	if handleDoError(c, guardAdminTarget(db, currentUser(c), user)) {
		return
	}
	client, err := (&services.OAuth2{DB: db}).Get(c.Param("clientId"))
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	if client.UserId != user.ID {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	if response.HandleError(c, services.DeleteClient(db, client), http.StatusInternalServerError) {
		return
	}
	audit.Record(c, userEntry("user.client.revoke", user, map[string]interface{}{"clientId": client.ClientId, "name": client.Name}))
	c.Status(http.StatusNoContent)
}

// @Summary Server access overview of a user
// @Description Lists the servers the user has explicit permissions on, and their global scopes.
// @Success 200 {object} models.UserServerAccessResponse
// @Param id path uint true "User ID"
// @Router /api/users/{id}/servers [get]
// @Security OAuth2Application[users.perms.view]
func getUserServerAccess(c *gin.Context) {
	user, ok := userFromParam(c)
	if !ok {
		return
	}
	access, err := (&services.User{DB: middleware.GetDatabase(c)}).ServerAccess(user.ID)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusOK, access)
}

// @Summary Apply roles to a user
// @Description Copies the roles' scopes into the user's global permissions (mode merge adds them, replace makes them the only global scopes) and remembers the assignment. Non-admin editors can only grant scopes they hold.
// @Success 204 {object} nil
// @Failure 404 {object} pufferpanel.ErrorResponse
// @Failure 409 {object} pufferpanel.ErrorResponse
// @Param id path uint true "User ID"
// @Param body body models.UserRolesRequest true "Roles"
// @Router /api/users/{id}/roles [put]
// @Security OAuth2Application[users.perms.edit]
func applyUserRoles(c *gin.Context) {
	user, ok := userFromParam(c)
	if !ok {
		return
	}
	req := &models.UserRolesRequest{}
	if err := c.ShouldBindJSON(req); response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	replace, err := parseRoleMode(req.Mode)
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	db := middleware.GetDatabase(c)
	roles, err := (&services.Role{DB: db}).GetMany(req.RoleIds)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	if handleDoError(c, doApplyRoles(c, db, currentUser(c), user, roles, replace)) {
		return
	}
	c.Status(http.StatusNoContent)
}

// @Summary Remove a role from a user
// @Description Drops the assignment and removes the scopes only this role (among the user's roles) granted.
// @Success 204 {object} nil
// @Failure 404 {object} pufferpanel.ErrorResponse
// @Param id path uint true "User ID"
// @Param roleId path uint true "Role ID"
// @Router /api/users/{id}/roles/{roleId} [delete]
// @Security OAuth2Application[users.perms.edit]
func removeUserRole(c *gin.Context) {
	user, ok := userFromParam(c)
	if !ok {
		return
	}
	roleId, err := cast.ToUintE(c.Param("roleId"))
	if err != nil || roleId == 0 {
		response.HandleError(c, pufferpanel.ErrInvalidField("roleId"), http.StatusBadRequest)
		return
	}
	db := middleware.GetDatabase(c)
	actor := currentUser(c)
	if handleDoError(c, guardAdminTarget(db, actor, user)) {
		return
	}
	role, err := (&services.Role{DB: db}).Get(roleId)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	if handleDoError(c, guardRoleScopes(db, actor, role.Scopes)) {
		return
	}
	//check the admin rule before dropping the assignment, so a refused removal changes nothing
	if hasExactScope(role.Scopes, scopes.ScopeAdmin) {
		perms, err := (&services.Permission{DB: db}).GetForUserAndServer(user.ID, "")
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}
		if hasExactScope(perms.Scopes, scopes.ScopeAdmin) {
			if handleDoError(c, services.CheckAdminRemoval(db, user.ID)) {
				return
			}
		}
	}
	exclusive, err := (&services.Role{DB: db}).RemoveAssignment(user.ID, roleId)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	if handleDoError(c, doChangeScopes(c, db, actor, user, nil, exclusive)) {
		return
	}
	audit.Record(c, userEntry("user.roles.remove", user, map[string]interface{}{"role": role.Name}))
	c.Status(http.StatusNoContent)
}

func parseRoleMode(mode string) (bool, error) {
	switch mode {
	case "", "merge":
		return false, nil
	case "replace":
		return true, nil
	}
	return false, pufferpanel.ErrInvalidField("mode")
}

// bulkActionScopes maps each bulk action to the scope the caller needs for it.
var bulkActionScopes = map[string]*scopes.Scope{
	"suspend":              scopes.ScopeUserStatusEdit,
	"lock":                 scopes.ScopeUserStatusEdit,
	"activate":             scopes.ScopeUserStatusEdit,
	"delete":               scopes.ScopeUserInfoEdit,
	"assignRoles":          scopes.ScopeUserPermsEdit,
	"addScopes":            scopes.ScopeUserPermsEdit,
	"removeScopes":         scopes.ScopeUserPermsEdit,
	"revokeSessions":       scopes.ScopeUserSessionsEdit,
	"requirePasswordReset": scopes.ScopeUserSecurityEdit,
}

const maxBulkUsers = 500

// @Summary Bulk user actions
// @Description Runs one action on many users and reports the result per user. Actions: suspend, lock, activate (users.status.edit), delete (users.info.edit), assignRoles, addScopes, removeScopes (users.perms.edit), revokeSessions (users.sessions.edit), requirePasswordReset (users.security.edit). Your own account and the last active admin are protected; those entries fail with ErrCannotModifySelf / ErrLastAdmin.
// @Success 200 {object} models.BulkUserResponse
// @Failure 400 {object} pufferpanel.ErrorResponse
// @Failure 403 {object} pufferpanel.ErrorResponse
// @Param body body models.BulkUserRequest true "Action"
// @Router /api/users/bulk [post]
// @Security OAuth2Application[users.info.view]
func bulkUsers(c *gin.Context) {
	req := &models.BulkUserRequest{}
	if err := c.ShouldBindJSON(req); response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	scope, ok := bulkActionScopes[req.Action]
	if !ok {
		response.HandleError(c, pufferpanel.ErrInvalidBulkAction, http.StatusBadRequest)
		return
	}
	if len(req.UserIds) == 0 {
		response.HandleError(c, pufferpanel.ErrFieldRequired("userIds"), http.StatusBadRequest)
		return
	}
	if len(req.UserIds) > maxBulkUsers {
		response.HandleError(c, pufferpanel.ErrFieldTooLarge("userIds", maxBulkUsers), http.StatusBadRequest)
		return
	}

	db := middleware.GetDatabase(c)
	actor := currentUser(c)
	allowed, err := services.HasGlobalScope(db, actor.ID, scope)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	if !allowed {
		response.HandleError(c, pufferpanel.CreateErrMissingScope(*scope), http.StatusForbidden)
		return
	}

	//validate the action's arguments once, before touching any user
	var transferUser *models.User
	if req.TransferTo != 0 {
		if req.Action != "delete" {
			response.HandleError(c, pufferpanel.ErrInvalidField("transferTo"), http.StatusBadRequest)
			return
		}
		for _, id := range req.UserIds {
			if id == req.TransferTo {
				response.HandleError(c, pufferpanel.ErrInvalidField("transferTo"), http.StatusBadRequest)
				return
			}
		}
		if transferUser, err = transferTarget(db, actor, req.TransferTo); err != nil {
			handleDoError(c, err)
			return
		}
	}
	var roles []*models.Role
	var replace bool
	var scopeList []*scopes.Scope
	switch req.Action {
	case "assignRoles":
		if len(req.RoleIds) == 0 {
			response.HandleError(c, pufferpanel.ErrFieldRequired("roleIds"), http.StatusBadRequest)
			return
		}
		if replace, err = parseRoleMode(req.Mode); response.HandleError(c, err, http.StatusBadRequest) {
			return
		}
		if roles, err = (&services.Role{DB: db}).GetMany(req.RoleIds); response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}
	case "addScopes", "removeScopes":
		if len(req.Scopes) == 0 {
			response.HandleError(c, pufferpanel.ErrFieldRequired("scopes"), http.StatusBadRequest)
			return
		}
		if scopeList, err = services.ParseScopes(req.Scopes); response.HandleError(c, err, http.StatusBadRequest) {
			return
		}
	}

	us := &services.User{DB: db}
	resp := &models.BulkUserResponse{Results: make([]*models.BulkUserResult, 0, len(req.UserIds))}
	seen := map[uint]bool{}
	for _, id := range req.UserIds {
		if seen[id] {
			continue
		}
		seen[id] = true

		result := &models.BulkUserResult{Id: id}
		user, err := us.GetById(id)
		if err == nil {
			switch req.Action {
			case "suspend":
				err = doSetStatus(c, db, actor, user, models.UserStatusSuspended, req.Reason)
			case "lock":
				err = doSetStatus(c, db, actor, user, models.UserStatusLocked, req.Reason)
			case "activate":
				err = doSetStatus(c, db, actor, user, models.UserStatusActive, "")
			case "delete":
				if transferUser != nil {
					err = doDeleteUserTransfer(c, db, actor, user, transferUser)
				} else {
					err = doDeleteUser(c, db, actor, user)
				}
			case "assignRoles":
				err = doApplyRoles(c, db, actor, user, roles, replace)
			case "addScopes":
				err = doChangeScopes(c, db, actor, user, scopeList, nil)
			case "removeScopes":
				err = doChangeScopes(c, db, actor, user, nil, scopeList)
			case "revokeSessions":
				err = doRevokeSessions(c, db, actor, user, middleware.GetToken(c))
			case "requirePasswordReset":
				err = doRequirePasswordReset(c, db, actor, user, true)
			}
		}
		if err != nil {
			if statusFor(err) == http.StatusNotFound {
				result.Error = pufferpanel.ErrUserNotFound
			} else {
				result.Error = pufferpanel.FromError(err)
			}
			resp.Failed++
		} else {
			result.Ok = true
			resp.Succeeded++
		}
		resp.Results = append(resp.Results, result)
	}

	details := map[string]interface{}{
		"action":    req.Action,
		"users":     len(resp.Results),
		"succeeded": resp.Succeeded,
		"failed":    resp.Failed,
	}
	if transferUser != nil {
		details["transferTo"] = transferUser.ID
	}
	audit.Record(c, audit.Entry{Action: "user.bulk", TargetType: audit.TargetUser, Details: details})
	c.JSON(http.StatusOK, resp)
}
