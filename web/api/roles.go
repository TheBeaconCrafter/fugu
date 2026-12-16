package api

import (
	"net/http"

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

func registerRoles(g *gin.RouterGroup) {
	g.Handle("GET", "", middleware.RequiresPermission(scopes.ScopeUserRolesView), listRoles)
	g.Handle("POST", "", middleware.RequiresPermission(scopes.ScopeUserRolesEdit), createRole)
	g.Handle("OPTIONS", "", response.CreateOptions("GET", "POST"))

	g.Handle("GET", "/:roleId", middleware.RequiresPermission(scopes.ScopeUserRolesView), getRole)
	g.Handle("PUT", "/:roleId", middleware.RequiresPermission(scopes.ScopeUserRolesEdit), updateRole)
	g.Handle("DELETE", "/:roleId", middleware.RequiresPermission(scopes.ScopeUserRolesEdit), deleteRole)
	g.Handle("OPTIONS", "/:roleId", response.CreateOptions("GET", "PUT", "DELETE"))
}

func registerScopes(g *gin.RouterGroup) {
	g.Handle("GET", "", middleware.RequiresPermission(scopes.ScopeLogin), listScopes)
	g.Handle("OPTIONS", "", response.CreateOptions("GET"))
}

// ScopeInfo describes a registered scope.
type ScopeInfo struct {
	Value     string `json:"value"`
	ForServer bool   `json:"forServer"`
} //@name ScopeInfo

// @Summary List all scopes
// @Description Lists every scope the panel knows, for permission and role editors. forServer marks scopes that also apply per server.
// @Success 200 {array} ScopeInfo
// @Router /api/scopes [get]
// @Security OAuth2Application[login]
func listScopes(c *gin.Context) {
	all := scopes.All()
	result := make([]ScopeInfo, len(all))
	for k, v := range all {
		result[k] = ScopeInfo{Value: v.Value, ForServer: v.ForServer}
	}
	c.JSON(http.StatusOK, result)
}

func roleFromParam(c *gin.Context) (*models.Role, bool) {
	id, err := cast.ToUintE(c.Param("roleId"))
	if err != nil || id == 0 {
		response.HandleError(c, pufferpanel.ErrInvalidField("roleId"), http.StatusBadRequest)
		return nil, false
	}
	role, err := (&services.Role{DB: middleware.GetDatabase(c)}).Get(id)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return nil, false
	}
	return role, true
}

func roleEntry(action string, role *models.Role, details map[string]interface{}) audit.Entry {
	return audit.Entry{Action: action, TargetType: audit.TargetRole, TargetId: uintString(role.ID), TargetName: role.Name, Details: details}
}

// guardRoleScopes refuses non-admins creating, editing, or deleting roles that contain scopes the actor does not hold.
func guardRoleScopes(db *gorm.DB, actor *models.User, roleScopes []*scopes.Scope) error {
	if len(roleScopes) == 0 {
		return nil
	}
	perms, err := (&services.Permission{DB: db}).GetForUserAndServer(actor.ID, "")
	if err != nil {
		return err
	}
	if scopes.ContainsScope(perms.Scopes, scopes.ScopeAdmin) {
		return nil
	}
	for _, s := range roleScopes {
		if !scopes.ContainsScope(perms.Scopes, s) {
			return pufferpanel.ErrNoPermission
		}
	}
	return nil
}

// @Summary List roles
// @Success 200 {array} models.RoleView
// @Router /api/roles [get]
// @Security OAuth2Application[users.roles.view]
func listRoles(c *gin.Context) {
	roles, err := (&services.Role{DB: middleware.GetDatabase(c)}).List()
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusOK, roles)
}

// @Summary Get a role
// @Success 200 {object} models.RoleView
// @Failure 404 {object} pufferpanel.ErrorResponse
// @Param roleId path uint true "Role ID"
// @Router /api/roles/{roleId} [get]
// @Security OAuth2Application[users.roles.view]
func getRole(c *gin.Context) {
	role, ok := roleFromParam(c)
	if !ok {
		return
	}
	view, err := (&services.Role{DB: middleware.GetDatabase(c)}).View(role)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusOK, view)
}

// @Summary Create a role
// @Success 200 {object} models.RoleView
// @Failure 400 {object} pufferpanel.ErrorResponse
// @Param body body models.RoleRequest true "Role"
// @Router /api/roles [post]
// @Security OAuth2Application[users.roles.edit]
func createRole(c *gin.Context) {
	req := &models.RoleRequest{}
	if err := c.ShouldBindJSON(req); response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	parsed, err := services.ParseScopes(req.Scopes)
	if handleDoError(c, err) {
		return
	}
	db := middleware.GetDatabase(c)
	if handleDoError(c, guardRoleScopes(db, currentUser(c), parsed)) {
		return
	}
	rs := &services.Role{DB: db}
	role, err := rs.Create(req)
	if handleDoError(c, err) {
		return
	}
	audit.Record(c, roleEntry("role.create", role, map[string]interface{}{"scopes": scopeNames(role.Scopes)}))
	c.JSON(http.StatusOK, models.FromRole(role, 0))
}

// @Summary Update a role
// @Description Changes name, description and scopes. Users who already received the role keep the scopes they got; apply the role again to update them.
// @Success 200 {object} models.RoleView
// @Failure 400 {object} pufferpanel.ErrorResponse
// @Failure 404 {object} pufferpanel.ErrorResponse
// @Param roleId path uint true "Role ID"
// @Param body body models.RoleRequest true "Role"
// @Router /api/roles/{roleId} [put]
// @Security OAuth2Application[users.roles.edit]
func updateRole(c *gin.Context) {
	role, ok := roleFromParam(c)
	if !ok {
		return
	}
	req := &models.RoleRequest{}
	if err := c.ShouldBindJSON(req); response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	parsed, err := services.ParseScopes(req.Scopes)
	if handleDoError(c, err) {
		return
	}
	db := middleware.GetDatabase(c)
	actor := currentUser(c)
	if handleDoError(c, guardRoleScopes(db, actor, role.Scopes)) {
		return
	}
	if handleDoError(c, guardRoleScopes(db, actor, parsed)) {
		return
	}
	rs := &services.Role{DB: db}
	before := scopeNames(role.Scopes)
	if handleDoError(c, rs.Update(role, req)) {
		return
	}
	view, err := rs.View(role)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	audit.Record(c, roleEntry("role.update", role, map[string]interface{}{"from": before, "to": scopeNames(role.Scopes)}))
	c.JSON(http.StatusOK, view)
}

// @Summary Delete a role
// @Description Deletes the role and its assignments. Scopes users already received stay.
// @Success 204 {object} nil
// @Failure 404 {object} pufferpanel.ErrorResponse
// @Param roleId path uint true "Role ID"
// @Router /api/roles/{roleId} [delete]
// @Security OAuth2Application[users.roles.edit]
func deleteRole(c *gin.Context) {
	role, ok := roleFromParam(c)
	if !ok {
		return
	}
	db := middleware.GetDatabase(c)
	if handleDoError(c, guardRoleScopes(db, currentUser(c), role.Scopes)) {
		return
	}
	if response.HandleError(c, (&services.Role{DB: db}).Delete(role.ID), http.StatusInternalServerError) {
		return
	}
	audit.Record(c, roleEntry("role.delete", role, nil))
	c.Status(http.StatusNoContent)
}
