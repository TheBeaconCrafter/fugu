package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type authzFixture struct {
	db      *gorm.DB
	admin1  *models.User
	admin2  *models.User
	editor  *models.User
	regular *models.User
}

func newAuthzFixture(t *testing.T) *authzFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dsn := "file:" + filepath.Join(t.TempDir(), "authz.db") + "?_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger:                                   logger.Default.LogMode(logger.Silent),
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	require.NoError(t, db.AutoMigrate(
		&models.User{}, &models.Permissions{}, &models.Role{}, &models.UserRole{},
		&models.UserSecurity{}, &models.Session{}, &models.Client{}, &models.UserAvatar{},
		&models.UserSetting{}, &models.UserToken{}, &models.AuditLog{},
	))

	mkUser := func(name, email string, sc []*scopes.Scope) *models.User {
		u := &models.User{Username: name, Email: email}
		require.NoError(t, u.SetPassword("InitialPass123!"))
		require.NoError(t, db.Create(u).Error)
		require.NoError(t, db.Create(&models.Permissions{UserId: &u.ID, Scopes: sc}).Error)
		return u
	}

	return &authzFixture{
		db:     db,
		admin1: mkUser("admin1", "admin1@example.com", []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeAdmin}),
		admin2: mkUser("admin2", "admin2@example.com", []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeAdmin}),
		editor: mkUser("editor", "editor@example.com", []*scopes.Scope{
			scopes.ScopeLogin,
			scopes.ScopeUserInfoView,
			scopes.ScopeUserInfoEdit,
			scopes.ScopeUserPermsView,
			scopes.ScopeUserPermsEdit,
			scopes.ScopeUserRolesView,
			scopes.ScopeUserRolesEdit,
		}),
		regular: mkUser("regular", "regular@example.com", []*scopes.Scope{scopes.ScopeLogin}),
	}
}

func (f *authzFixture) call(actor *models.User, method, target string, params gin.Params, body any, handler gin.HandlerFunc) *httptest.ResponseRecorder {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, target, bytes.NewReader(raw))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = params
	c.Set("db", f.db)
	c.Set("user", actor)
	handler(c)
	c.Writer.WriteHeaderNow()
	return w
}

func TestNonAdminCannotEditDeleteOrModifyAdmin(t *testing.T) {
	f := newAuthzFixture(t)
	us := &services.User{DB: f.db}

	// 1. Non-admin with users.info.edit cannot overwrite admin's password or email
	w := f.call(f.editor, http.MethodPost, "/api/users/"+strconv.Itoa(int(f.admin1.ID)),
		gin.Params{{Key: "id", Value: strconv.Itoa(int(f.admin1.ID))}},
		map[string]any{"username": "admin1", "email": "pwned@example.com", "password": "NewPassword123!"},
		updateUser)
	assert.Equal(t, http.StatusForbidden, w.Code)
	reloaded, err := us.GetById(f.admin1.ID)
	require.NoError(t, err)
	assert.Equal(t, "admin1@example.com", reloaded.Email)
	assert.True(t, us.IsValidCredentials(reloaded, "InitialPass123!"))

	// 2. Non-admin with users.info.edit cannot delete admin (even when two admins exist)
	w = f.call(f.editor, http.MethodDelete, "/api/users/"+strconv.Itoa(int(f.admin1.ID)),
		gin.Params{{Key: "id", Value: strconv.Itoa(int(f.admin1.ID))}},
		nil, deleteUser)
	assert.Equal(t, http.StatusForbidden, w.Code)
	_, err = us.GetById(f.admin1.ID)
	require.NoError(t, err)

	// 3. Non-admin with users.perms.edit cannot alter admin's global permissions
	w = f.call(f.editor, http.MethodPut, "/api/users/"+strconv.Itoa(int(f.admin1.ID))+"/perms",
		gin.Params{{Key: "id", Value: strconv.Itoa(int(f.admin1.ID))}},
		map[string]any{"scopes": []string{}},
		setUserPerms)
	assert.Equal(t, http.StatusForbidden, w.Code)
	perms, err := (&services.Permission{DB: f.db}).GetForUserAndServer(f.admin1.ID, "")
	require.NoError(t, err)
	assert.True(t, scopes.ContainsScope(perms.Scopes, scopes.ScopeLogin))
	assert.True(t, scopes.ContainsScope(perms.Scopes, scopes.ScopeAdmin))

	// 4. Non-admin CAN still edit a regular user
	w = f.call(f.editor, http.MethodPost, "/api/users/"+strconv.Itoa(int(f.regular.ID)),
		gin.Params{{Key: "id", Value: strconv.Itoa(int(f.regular.ID))}},
		map[string]any{"username": "regular", "email": "updated@example.com"},
		updateUser)
	assert.Equal(t, http.StatusNoContent, w.Code)
}

func TestRoleScopeEscalationAndRemovalGuards(t *testing.T) {
	f := newAuthzFixture(t)
	rs := &services.Role{DB: f.db}

	// Admin creates a privileged role containing ScopeAdmin and assigns it to admin1
	adminRole, err := rs.Create(&models.RoleRequest{Name: "SuperAdmins", Scopes: []string{"admin", "login"}})
	require.NoError(t, err)
	require.NoError(t, rs.SetAssignments(f.admin1.ID, []uint{adminRole.ID}, true))
	require.NoError(t, rs.SetAssignments(f.regular.ID, []uint{adminRole.ID}, true))

	// 1. Non-admin with users.roles.edit cannot create a role with scopes they don't hold
	w := f.call(f.editor, http.MethodPost, "/api/roles", nil,
		models.RoleRequest{Name: "SneakyAdmin", Scopes: []string{"admin"}},
		createRole)
	assert.Equal(t, http.StatusForbidden, w.Code)

	// 2. Non-admin CAN create a role with scopes they hold
	w = f.call(f.editor, http.MethodPost, "/api/roles", nil,
		models.RoleRequest{Name: "Viewers", Scopes: []string{"login", "users.info.view"}},
		createRole)
	require.Equal(t, http.StatusOK, w.Code)
	var created models.RoleView
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &created))

	// 3. Non-admin cannot poison their own role by adding admin scope
	w = f.call(f.editor, http.MethodPut, "/api/roles/"+strconv.Itoa(int(created.Id)),
		gin.Params{{Key: "roleId", Value: strconv.Itoa(int(created.Id))}},
		models.RoleRequest{Name: "Viewers", Scopes: []string{"login", "admin"}},
		updateRole)
	assert.Equal(t, http.StatusForbidden, w.Code)

	// 4. Non-admin cannot update or delete an existing admin role
	w = f.call(f.editor, http.MethodPut, "/api/roles/"+strconv.Itoa(int(adminRole.ID)),
		gin.Params{{Key: "roleId", Value: strconv.Itoa(int(adminRole.ID))}},
		models.RoleRequest{Name: "SuperAdmins", Scopes: []string{"login"}},
		updateRole)
	assert.Equal(t, http.StatusForbidden, w.Code)

	w = f.call(f.editor, http.MethodDelete, "/api/roles/"+strconv.Itoa(int(adminRole.ID)),
		gin.Params{{Key: "roleId", Value: strconv.Itoa(int(adminRole.ID))}},
		nil, deleteRole)
	assert.Equal(t, http.StatusForbidden, w.Code)

	// 5. Non-admin cannot remove a role from admin1 or remove an unheld-scope role from regular,
	// AND user_roles assignment must remain intact (not deleted before authorization fails)
	w = f.call(f.editor, http.MethodDelete, "/api/users/"+strconv.Itoa(int(f.admin1.ID))+"/roles/"+strconv.Itoa(int(adminRole.ID)),
		gin.Params{{Key: "id", Value: strconv.Itoa(int(f.admin1.ID))}, {Key: "roleId", Value: strconv.Itoa(int(adminRole.ID))}},
		nil, removeUserRole)
	assert.Equal(t, http.StatusForbidden, w.Code)
	rolesMap, err := rs.RolesForUsers([]uint{f.admin1.ID})
	require.NoError(t, err)
	assert.Len(t, rolesMap[f.admin1.ID], 1, "admin1 role assignment must not be dropped on 403")

	w = f.call(f.editor, http.MethodDelete, "/api/users/"+strconv.Itoa(int(f.regular.ID))+"/roles/"+strconv.Itoa(int(adminRole.ID)),
		gin.Params{{Key: "id", Value: strconv.Itoa(int(f.regular.ID))}, {Key: "roleId", Value: strconv.Itoa(int(adminRole.ID))}},
		nil, removeUserRole)
	assert.Equal(t, http.StatusForbidden, w.Code)
	rolesMap, err = rs.RolesForUsers([]uint{f.regular.ID})
	require.NoError(t, err)
	assert.Len(t, rolesMap[f.regular.ID], 1, "regular role assignment must not be dropped on 403")
}
