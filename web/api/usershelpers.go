package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/audit"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/spf13/cast"
	"gorm.io/gorm"
)

// Shared helpers of the Fugu user management endpoints. The do* functions hold the rules (self protection,
// last-admin protection, scope limits of non-admin editors, auditing) so single and bulk endpoints behave the same.

func uintString(id uint) string {
	return strconv.FormatUint(uint64(id), 10)
}

func currentUser(c *gin.Context) *models.User {
	return c.MustGet("user").(*models.User)
}

// userFromParam loads the user named by the :id route parameter, answering 400/404 itself on failure.
func userFromParam(c *gin.Context) (*models.User, bool) {
	id, err := cast.ToUintE(c.Param("id"))
	if err != nil || id == 0 {
		response.HandleError(c, pufferpanel.ErrInvalidField("id"), http.StatusBadRequest)
		return nil, false
	}
	user, err := (&services.User{DB: middleware.GetDatabase(c)}).GetById(id)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return nil, false
	}
	return user, true
}

// bindOptionalJSON binds a JSON body if one was sent; an empty body leaves target untouched.
func bindOptionalJSON(c *gin.Context, target interface{}) bool {
	if c.Request.ContentLength == 0 {
		return true
	}
	if err := c.ShouldBindJSON(target); err != nil {
		response.HandleError(c, err, http.StatusBadRequest)
		return false
	}
	return true
}

// statusFor maps the errors of the do* functions to HTTP status codes.
func statusFor(err error) int {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return http.StatusNotFound
	case errors.Is(err, pufferpanel.ErrLastAdmin):
		return http.StatusConflict
	case errors.Is(err, pufferpanel.ErrNoPermission):
		return http.StatusForbidden
	}
	var perr *pufferpanel.Error
	if errors.As(err, &perr) {
		if perr.Code == pufferpanel.ErrMissingScope.Code {
			return http.StatusForbidden
		}
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

func handleDoError(c *gin.Context, err error) bool {
	if err == nil {
		return false
	}
	response.HandleError(c, err, statusFor(err))
	return true
}

func userEntry(action string, user *models.User, details map[string]interface{}) audit.Entry {
	return audit.Entry{Action: action, TargetType: audit.TargetUser, TargetId: uintString(user.ID), TargetName: user.Username, Details: details}
}

func scopeNames(list []*scopes.Scope) []string {
	result := make([]string, len(list))
	for k, v := range list {
		result[k] = v.String()
	}
	return result
}

func hasExactScope(list []*scopes.Scope, scope *scopes.Scope) bool {
	for _, v := range list {
		if v.Is(scope) {
			return true
		}
	}
	return false
}

// guardAdminTarget refuses account actions by a non-admin on an admin's account. Without it, a holder of e.g.
// users.security.edit could fetch an admin's password reset link (or suspend them) and take over the panel.
func guardAdminTarget(db *gorm.DB, actor, user *models.User) error {
	if actor.ID == user.ID {
		return nil
	}
	actorAdmin, err := services.HasGlobalScope(db, actor.ID, scopes.ScopeAdmin)
	if err != nil || actorAdmin {
		return err
	}
	perms, err := (&services.Permission{DB: db}).GetForUserAndServer(user.ID, "")
	if err != nil {
		return err
	}
	if hasExactScope(perms.Scopes, scopes.ScopeAdmin) {
		return pufferpanel.ErrNoPermission
	}
	return nil
}

func doSetStatus(c *gin.Context, db *gorm.DB, actor, user *models.User, status, reason string) error {
	if !models.IsValidUserStatus(status) {
		return pufferpanel.ErrInvalidUserStatus
	}
	if err := guardAdminTarget(db, actor, user); err != nil {
		return err
	}
	reason = strings.TrimSpace(reason)
	if status != models.UserStatusActive {
		if user.ID == actor.ID {
			return pufferpanel.ErrCannotModifySelf
		}
		if err := services.CheckAdminRemoval(db, user.ID); err != nil {
			return err
		}
	}
	secs := &services.UserSecurity{DB: db}
	before, err := secs.Get(user.ID)
	if err != nil {
		return err
	}
	if err = secs.SetStatus(user.ID, status, reason, &actor.ID); err != nil {
		return err
	}
	audit.Record(c, userEntry("user.status.change", user, map[string]interface{}{
		"from":   before.EffectiveStatus(time.Now()),
		"to":     status,
		"reason": reason,
	}))
	return nil
}

func doDeleteUser(c *gin.Context, db *gorm.DB, actor, user *models.User) error {
	if user.ID == actor.ID {
		return pufferpanel.ErrCannotModifySelf
	}
	if err := guardAdminTarget(db, actor, user); err != nil {
		return err
	}
	if err := services.CheckAdminRemoval(db, user.ID); err != nil {
		return err
	}
	if err := (&services.User{DB: db}).Delete(user); err != nil {
		return err
	}
	if err := services.DeleteUserData(db, user.ID); err != nil {
		return err
	}
	audit.Record(c, userEntry("user.delete", user, map[string]interface{}{"email": user.Email}))
	return nil
}

// transferTarget loads the user named by transferTo (a query or body value) and checks that the caller may move
// server access: it needs users.perms.edit, and the target must exist.
func transferTarget(db *gorm.DB, actor *models.User, transferTo uint) (*models.User, error) {
	allowed, err := services.HasGlobalScope(db, actor.ID, scopes.ScopeUserPermsEdit)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, pufferpanel.CreateErrMissingScope(*scopes.ScopeUserPermsEdit)
	}
	target, err := (&services.User{DB: db}).GetById(transferTo)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, pufferpanel.ErrInvalidField("transferTo")
	}
	return target, err
}

// checkTransferGrants refuses a transfer by a non-admin that would grant scopes the caller does not hold on a
// server themselves (the rule of the upstream permission editors).
func checkTransferGrants(db *gorm.DB, actor *models.User, perms []*models.Permissions) error {
	ps := &services.Permission{DB: db}
	global, err := ps.GetForUserAndServer(actor.ID, "")
	if err != nil {
		return err
	}
	if scopes.ContainsScope(global.Scopes, scopes.ScopeAdmin) {
		return nil
	}
	for _, p := range perms {
		own, err := ps.GetForUserAndServer(actor.ID, *p.ServerIdentifier)
		if err != nil {
			return err
		}
		held := append(append([]*scopes.Scope{}, global.Scopes...), own.Scopes...)
		for _, s := range p.Scopes {
			if !scopes.ContainsScope(held, s) {
				return pufferpanel.ErrNoPermission
			}
		}
	}
	return nil
}

// doDeleteUserTransfer deletes a user like doDeleteUser, but first moves their server access to target, all in
// one transaction.
func doDeleteUserTransfer(c *gin.Context, db *gorm.DB, actor, user, target *models.User) error {
	if user.ID == actor.ID {
		return pufferpanel.ErrCannotModifySelf
	}
	if target.ID == user.ID {
		return pufferpanel.ErrInvalidField("transferTo")
	}
	if err := guardAdminTarget(db, actor, user); err != nil {
		return err
	}
	if err := services.CheckAdminRemoval(db, user.ID); err != nil {
		return err
	}
	perms, err := services.ServerPermissionsOf(db, user.ID)
	if err != nil {
		return err
	}
	if err = checkTransferGrants(db, actor, perms); err != nil {
		return err
	}
	servers, err := services.DeleteUserWithTransfer(db, user, target.ID)
	if err != nil {
		return err
	}
	//recorded after the commit: the audit log has its own connection
	audit.Record(c, userEntry("user.servers.transfer", user, map[string]interface{}{
		"to":      target.ID,
		"toName":  target.Username,
		"servers": servers,
	}))
	audit.Record(c, userEntry("user.delete", user, map[string]interface{}{
		"email":       user.Email,
		"transferTo":  target.ID,
		"serverCount": len(servers),
	}))
	return nil
}

// doSetGlobalScopes sets a user's global scopes to desired, limited to what the editor may grant, with
// last-admin protection.
func doSetGlobalScopes(c *gin.Context, db *gorm.DB, actor, user *models.User, desired []*scopes.Scope) error {
	if err := guardAdminTarget(db, actor, user); err != nil {
		return err
	}
	ps := &services.Permission{DB: db}
	perms, err := ps.GetForUserAndServer(user.ID, "")
	if err != nil {
		return err
	}
	editorPerms, err := ps.GetForUserAndServer(actor.ID, "")
	if err != nil {
		return err
	}
	before := append([]*scopes.Scope{}, perms.Scopes...)

	var replacement []*scopes.Scope
	if scopes.ContainsScope(editorPerms.Scopes, scopes.ScopeAdmin) {
		replacement = desired
	} else {
		replacement = scopes.UpdateScopesWhereGranted(perms.Scopes, desired, editorPerms.Scopes)
	}

	if hasExactScope(before, scopes.ScopeAdmin) && !hasExactScope(replacement, scopes.ScopeAdmin) {
		if err = services.CheckAdminRemoval(db, user.ID); err != nil {
			return err
		}
	}

	perms.Scopes = replacement
	if err = ps.UpdatePermissions(perms); err != nil {
		return err
	}
	audit.Record(c, userEntry("user.perms.change", user, map[string]interface{}{
		"from": scopeNames(before),
		"to":   scopeNames(replacement),
	}))
	return nil
}

// doApplyRoles copies the roles' scopes to the user (merge adds them, replace makes them the only global scopes)
// and records the assignment.
func doApplyRoles(c *gin.Context, db *gorm.DB, actor, user *models.User, roles []*models.Role, replace bool) error {
	expanded := services.ExpandScopes(roles)
	desired := expanded
	if !replace {
		perms, err := (&services.Permission{DB: db}).GetForUserAndServer(user.ID, "")
		if err != nil {
			return err
		}
		desired = append([]*scopes.Scope{}, perms.Scopes...)
		for _, s := range expanded {
			desired = scopes.AddScope(desired, s)
		}
	}
	if err := doSetGlobalScopes(c, db, actor, user, desired); err != nil {
		return err
	}
	ids := make([]uint, len(roles))
	names := make([]string, len(roles))
	for k, v := range roles {
		ids[k] = v.ID
		names[k] = v.Name
	}
	if err := (&services.Role{DB: db}).SetAssignments(user.ID, ids, replace); err != nil {
		return err
	}
	audit.Record(c, userEntry("user.roles.assign", user, map[string]interface{}{"roles": names, "replace": replace}))
	return nil
}

func doChangeScopes(c *gin.Context, db *gorm.DB, actor, user *models.User, add, remove []*scopes.Scope) error {
	perms, err := (&services.Permission{DB: db}).GetForUserAndServer(user.ID, "")
	if err != nil {
		return err
	}
	desired := append([]*scopes.Scope{}, perms.Scopes...)
	for _, s := range add {
		desired = scopes.AddScope(desired, s)
	}
	for _, s := range remove {
		desired = scopes.RemoveScope(desired, s)
	}
	return doSetGlobalScopes(c, db, actor, user, desired)
}

func doRevokeSessions(c *gin.Context, db *gorm.DB, actor, user *models.User, exceptToken string) error {
	if err := guardAdminTarget(db, actor, user); err != nil {
		return err
	}
	n, err := (&services.Session{DB: db}).RevokeAllForUser(user.ID, exceptToken)
	if err != nil {
		return err
	}
	audit.Record(c, userEntry("user.sessions.revoke", user, map[string]interface{}{"count": n}))
	return nil
}

func doRequirePasswordReset(c *gin.Context, db *gorm.DB, actor, user *models.User, required bool) error {
	if err := guardAdminTarget(db, actor, user); err != nil {
		return err
	}
	if err := (&services.UserSecurity{DB: db}).SetPasswordResetRequired(user.ID, required); err != nil {
		return err
	}
	audit.Record(c, userEntry("user.password.require_reset", user, map[string]interface{}{"required": required}))
	return nil
}

// parseBoolParam parses an optional boolean query value ("" means unset).
func parseBoolParam(field, value string) (*bool, error) {
	if value == "" {
		return nil, nil
	}
	b, err := strconv.ParseBool(value)
	if err != nil {
		return nil, pufferpanel.ErrInvalidField(field)
	}
	return &b, nil
}

// parseTimeParam parses an optional RFC 3339 query value.
func parseTimeParam(field, value string) (*time.Time, error) {
	if value == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return nil, pufferpanel.ErrInvalidField(field)
	}
	return &t, nil
}

// parseOrder accepts "", "asc" or "desc" and reports whether the order is descending.
func parseOrder(value string, defaultDesc bool) (bool, error) {
	switch strings.ToLower(value) {
	case "":
		return defaultDesc, nil
	case "asc":
		return false, nil
	case "desc":
		return true, nil
	}
	return false, pufferpanel.ErrInvalidField("order")
}

func clampPage(page, limit uint) (uint, uint) {
	if page == 0 {
		page = 1
	}
	if limit == 0 {
		limit = DefaultPageSize
	}
	if limit > MaxPageSize {
		limit = MaxPageSize
	}
	return page, limit
}
