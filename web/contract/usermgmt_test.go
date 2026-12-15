package contract

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
)

// Contract tests of Fugu's user management, roles, sessions and audit log endpoints. These are Fugu additions,
// so the shapes below pin the API the UI is built against; changing them later must stay additive too.

var userDetailShape = shape{
	"id":                     "number",
	"username":               "string",
	"email":                  "string",
	"otpActive":              "bool",
	"allowPasswordlessLogin": "bool",
	"passkeyCount":           "number",
	"status":                 "string",
	"statusReason":           "string",
	"statusChangedAt":        "string|null",
	"lockedUntil":            "string|null",
	"passwordResetRequired":  "bool",
	"failedLoginCount":       "number",
	"lastLoginAt":            "string|null",
	"lastLoginIp":            "string",
	"createdAt":              "string",
	"updatedAt":              "string",
	"admin":                  "bool",
	"roles":                  "array",
	"avatar":                 "?object",
}

var roleShape = shape{
	"id":          "number",
	"name":        "string",
	"description": "string",
	"scopes":      "array",
	"userCount":   "number",
	"createdAt":   "string",
	"updatedAt":   "string",
}

var sessionShape = shape{
	"id":         "number",
	"createdAt":  "?string",
	"expiresAt":  "string",
	"ip":         "?string",
	"userAgent":  "?string",
	"clientId":   "?string",
	"clientName": "?string",
	"current":    "bool",
}

var clientSummaryShape = shape{
	"clientId":    "string",
	"name":        "string",
	"description": "string",
	"serverId":    "?string",
}

var auditEntryShape = shape{
	"id":            "number",
	"createdAt":     "string",
	"actorType":     "string",
	"actorId":       "number|null",
	"actorName":     "string",
	"actorClientId": "?string",
	"action":        "string",
	"targetType":    "string",
	"targetId":      "string",
	"targetName":    "string",
	"ip":            "string",
	"userAgent":     "string",
	"success":       "bool",
	"details":       "object",
	"actorAvatar":   "?object",
}

// newManagedUser seeds a throw-away user with the given global scopes and a session token.
func newManagedUser(t *testing.T, name string, s ...*scopes.Scope) *fixture {
	t.Helper()
	db, err := database.GetConnection()
	if err != nil {
		t.Fatalf("database: %s", err)
	}
	f := &fixture{User: &models.User{Username: name, Email: name + "@contract.test"}, Password: name + "-password-1"}
	if err = f.User.SetPassword(f.Password); err != nil {
		t.Fatal(err)
	}
	if err = db.Create(f.User).Error; err != nil {
		t.Fatalf("creating user: %s", err)
	}
	if len(s) > 0 {
		if err = db.Create(&models.Permissions{UserId: &f.User.ID, Scopes: s}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if f.Token, err = (&services.Session{DB: db}).CreateForUser(f.User); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.Where("user_id = ?", f.User.ID).Delete(&models.Permissions{}).Error
		_ = db.Where("user_id = ?", f.User.ID).Delete(&models.Session{}).Error
		_ = services.DeleteUserData(db, f.User.ID)
		_ = db.Delete(&models.User{}, f.User.ID).Error
	})
	return f
}

func userPath(f *fixture, suffix string) string {
	return fmt.Sprintf("/api/users/%d%s", f.User.ID, suffix)
}

func TestContractUserManagementScopes(t *testing.T) {
	target := fmt.Sprintf("/api/users/%d", serverUser.User.ID)
	cases := []struct {
		method, path string
		body         interface{}
		scope        string
	}{
		{http.MethodGet, "/api/users/details", nil, "users.info.search"},
		{http.MethodGet, target + "/details", nil, "users.info.view"},
		{http.MethodPut, target + "/status", map[string]string{"status": "suspended"}, "users.status.edit"},
		{http.MethodPut, target + "/password-reset-required", map[string]bool{"required": true}, "users.security.edit"},
		{http.MethodPost, target + "/password-reset", nil, "users.security.edit"},
		{http.MethodPost, target + "/invite", nil, "users.security.edit"},
		{http.MethodPost, target + "/2fa/reset", nil, "users.security.edit"},
		{http.MethodGet, target + "/sessions", nil, "users.sessions.view"},
		{http.MethodDelete, target + "/sessions", nil, "users.sessions.edit"},
		{http.MethodDelete, target + "/sessions/1", nil, "users.sessions.edit"},
		{http.MethodGet, target + "/clients", nil, "users.sessions.view"},
		{http.MethodDelete, target + "/clients/x", nil, "users.sessions.edit"},
		{http.MethodGet, target + "/servers", nil, "users.perms.view"},
		{http.MethodPut, target + "/roles", map[string]interface{}{"roleIds": []int{1}}, "users.perms.edit"},
		{http.MethodDelete, target + "/roles/1", nil, "users.perms.edit"},
		{http.MethodPost, "/api/users/bulk", map[string]interface{}{"action": "suspend", "userIds": []uint{serverUser.User.ID}}, "users.info.view"},
		{http.MethodGet, "/api/roles", nil, "users.roles.view"},
		{http.MethodPost, "/api/roles", map[string]string{"name": "x"}, "users.roles.edit"},
		{http.MethodGet, "/api/roles/1", nil, "users.roles.view"},
		{http.MethodPut, "/api/roles/1", map[string]string{"name": "x"}, "users.roles.edit"},
		{http.MethodDelete, "/api/roles/1", nil, "users.roles.edit"},
		{http.MethodGet, "/api/audit", nil, "audit.view"},
		{http.MethodGet, "/api/audit/actions", nil, "audit.view"},
	}
	for _, c := range cases {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			res := call(t, c.method, c.path, c.body, loginOnlyUser.Token)
			expectStatus(t, res, http.StatusForbidden)

			res = call(t, c.method, c.path, c.body, "")
			expectStatus(t, res, http.StatusUnauthorized)
		})
	}

	t.Run("BulkChecksTheActionScope", func(t *testing.T) {
		viewer := newManagedUser(t, "contractbulkviewer", scopes.ScopeLogin, scopes.ScopeUserInfoView)
		res := call(t, http.MethodPost, "/api/users/bulk", map[string]interface{}{"action": "delete", "userIds": []uint{serverUser.User.ID}}, viewer.Token)
		expectStatus(t, res, http.StatusForbidden)
		assertErrorBody(t, res, "ErrMissingScope")
	})
}

func TestContractScopesList(t *testing.T) {
	res := call(t, http.MethodGet, "/api/scopes", nil, loginOnlyUser.Token)
	expectStatus(t, res, http.StatusOK)
	list := expectArray(t, res)
	found := map[string]bool{}
	for i, v := range list {
		obj := asObject(t, fmt.Sprintf("$[%d]", i), v)
		assertShape(t, fmt.Sprintf("$[%d]", i), obj, shape{"value": "string", "forServer": "bool"})
		found[obj["value"].(string)] = true
	}
	for _, want := range []string{"admin", "login", "server.view", "users.status.edit", "audit.view"} {
		if !found[want] {
			t.Errorf("scope %s missing from /api/scopes", want)
		}
	}
}

func TestContractUserDetails(t *testing.T) {
	t.Run("Search", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/users/details?sort=username&order=asc&limit=2", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		assertShape(t, "$", body, shape{"users": "array", "paging": "object"})
		assertShape(t, "$.paging", asObject(t, "$.paging", body["paging"]), pagingShape)
		users := asArray(t, "$.users", body["users"])
		if len(users) != 2 {
			t.Fatalf("expected 2 users, got %d", len(users))
		}
		for i, u := range users {
			assertShape(t, fmt.Sprintf("$.users[%d]", i), asObject(t, "$.users[]", u), userDetailShape)
		}
	})

	t.Run("FilterAdmin", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/users/details?admin=true", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		users := asArray(t, "$.users", expectObject(t, res)["users"])
		if len(users) == 0 {
			t.Fatalf("expected the seeded admin")
		}
		for _, u := range users {
			if asObject(t, "$.users[]", u)["admin"] != true {
				t.Errorf("non-admin returned by admin=true: %v", u)
			}
		}
	})

	t.Run("InvalidParams", func(t *testing.T) {
		for _, q := range []string{"sort=password", "order=sideways", "status=gone", "admin=maybe", "lastLoginAfter=yesterday", "limit=abc"} {
			res := call(t, http.MethodGet, "/api/users/details?"+q, nil, adminUser.Token)
			if res.Code != http.StatusBadRequest {
				t.Errorf("%s: expected 400, got %d", q, res.Code)
			}
		}
	})

	t.Run("Get", func(t *testing.T) {
		res := call(t, http.MethodGet, userPath(adminUser, "/details"), nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		assertShape(t, "$", body, userDetailShape)
		if body["admin"] != true || body["status"] != "active" {
			t.Errorf("unexpected details for the admin: %v", body)
		}
	})

	t.Run("GetUnknown", func(t *testing.T) {
		expectStatus(t, call(t, http.MethodGet, "/api/users/999999/details", nil, adminUser.Token), http.StatusNotFound)
	})
}

func TestContractSuspendedUser(t *testing.T) {
	victim := newManagedUser(t, "contractsuspended", scopes.ScopeLogin, scopes.ScopeSelfClients)

	//an OAuth2 client of the user, to check that tokens are refused as well
	db, _ := database.GetConnection()
	client := &models.Client{ClientId: "contract-suspended-client", Name: "c", UserId: victim.User.ID}
	if err := client.SetClientSecret("contract-suspended-secret"); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(client).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = services.DeleteClient(db, client) })
	tokenForm := url.Values{"grant_type": {"client_credentials"}, "client_id": {client.ClientId}, "client_secret": {"contract-suspended-secret"}}
	expectStatus(t, callForm(t, "/oauth2/token", tokenForm), http.StatusOK)

	expectStatus(t, call(t, http.MethodGet, "/api/self", nil, victim.Token), http.StatusOK)

	res := call(t, http.MethodPut, userPath(victim, "/status"), map[string]string{"status": "suspended", "reason": "contract test"}, adminUser.Token)
	expectStatus(t, res, http.StatusNoContent)

	t.Run("ExistingTokenRejected", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/self", nil, victim.Token)
		expectStatus(t, res, http.StatusUnauthorized)
	})

	t.Run("LoginRefused", func(t *testing.T) {
		res := call(t, http.MethodPost, "/auth/login", map[string]string{"email": victim.User.Email, "password": victim.Password}, "")
		expectStatus(t, res, http.StatusForbidden)
		assertErrorBody(t, res, "ErrAccountSuspended")
	})

	t.Run("WrongPasswordDoesNotRevealStatus", func(t *testing.T) {
		res := call(t, http.MethodPost, "/auth/login", map[string]string{"email": victim.User.Email, "password": "wrong-password"}, "")
		expectStatus(t, res, http.StatusBadRequest)
		assertErrorBody(t, res, "ErrInvalidCredentials")
	})

	t.Run("ClientTokenRefused", func(t *testing.T) {
		res := callForm(t, "/oauth2/token", tokenForm)
		expectStatus(t, res, http.StatusBadRequest)
		body := expectObject(t, res)
		if body["error"] != "unauthorized_client" {
			t.Errorf("expected unauthorized_client, got %v", body)
		}
	})

	t.Run("DetailsShowStatus", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/users/details?status=suspended", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		users := asArray(t, "$.users", expectObject(t, res)["users"])
		found := false
		for _, u := range users {
			obj := asObject(t, "$.users[]", u)
			if obj["username"] == victim.User.Username {
				found = true
				if obj["statusReason"] != "contract test" {
					t.Errorf("statusReason: %v", obj["statusReason"])
				}
			}
		}
		if !found {
			t.Errorf("suspended user not found with status=suspended")
		}
	})

	t.Run("Reactivate", func(t *testing.T) {
		res := call(t, http.MethodPut, userPath(victim, "/status"), map[string]string{"status": "active"}, adminUser.Token)
		expectStatus(t, res, http.StatusNoContent)
		res = call(t, http.MethodPost, "/auth/login", map[string]string{"email": victim.User.Email, "password": victim.Password}, "")
		expectStatus(t, res, http.StatusOK)
		expectStatus(t, callForm(t, "/oauth2/token", tokenForm), http.StatusOK)
	})

	t.Run("InvalidStatus", func(t *testing.T) {
		res := call(t, http.MethodPut, userPath(victim, "/status"), map[string]string{"status": "banished"}, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)
		assertErrorBody(t, res, "ErrInvalidUserStatus")
	})

	t.Run("Audited", func(t *testing.T) {
		res := call(t, http.MethodGet, fmt.Sprintf("/api/audit?action=user.status.change&targetId=%d", victim.User.ID), nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		assertShape(t, "$", body, shape{"entries": "array", "paging": "object"})
		entries := asArray(t, "$.entries", body["entries"])
		if len(entries) != 2 {
			t.Fatalf("expected 2 status changes, got %d", len(entries))
		}
		first := asObject(t, "$.entries[0]", entries[0])
		assertShape(t, "$.entries[0]", first, auditEntryShape)
		if first["actorName"] != adminUser.User.Username || first["targetName"] != victim.User.Username {
			t.Errorf("unexpected audit entry: %v", first)
		}
		if asObject(t, "$.entries[0].details", first["details"])["to"] != "active" {
			t.Errorf("newest entry should be the reactivation: %v", first)
		}

		res = call(t, http.MethodGet, "/api/audit?action=auth.login.failed&success=false", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		if len(asArray(t, "$.entries", expectObject(t, res)["entries"])) == 0 {
			t.Errorf("failed logins are not audited")
		}
	})
}

func TestContractLastAdminProtection(t *testing.T) {
	db, _ := database.GetConnection()
	active, err := services.ActiveAdminIds(db)
	if err != nil || len(active) != 1 || active[0] != adminUser.User.ID {
		t.Fatalf("precondition: adminUser must be the only active admin, got %v (%v)", active, err)
	}

	t.Run("CannotSuspendSelf", func(t *testing.T) {
		res := call(t, http.MethodPut, userPath(adminUser, "/status"), map[string]string{"status": "suspended"}, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)
		assertErrorBody(t, res, "ErrCannotModifySelf")
	})

	t.Run("CannotDemoteLastAdmin", func(t *testing.T) {
		res := call(t, http.MethodPut, userPath(adminUser, "/perms"), map[string]interface{}{"scopes": []string{"login"}}, adminUser.Token)
		expectStatus(t, res, http.StatusConflict)
		assertErrorBody(t, res, "ErrLastAdmin")
	})

	t.Run("CannotDeleteLastAdmin", func(t *testing.T) {
		res := call(t, http.MethodDelete, userPath(adminUser, ""), nil, adminUser.Token)
		expectStatus(t, res, http.StatusConflict)
		assertErrorBody(t, res, "ErrLastAdmin")
	})

	t.Run("BulkSkipsSelf", func(t *testing.T) {
		other := newManagedUser(t, "contractbulkother", scopes.ScopeLogin)
		res := call(t, http.MethodPost, "/api/users/bulk", map[string]interface{}{
			"action":  "suspend",
			"userIds": []uint{adminUser.User.ID, other.User.ID, 999999},
			"reason":  "bulk",
		}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		assertShape(t, "$", body, shape{"results": "array", "succeeded": "number", "failed": "number"})
		assertNumber(t, "$.succeeded", body["succeeded"], 1)
		assertNumber(t, "$.failed", body["failed"], 2)
		codes := map[string]string{}
		for i, r := range asArray(t, "$.results", body["results"]) {
			obj := asObject(t, fmt.Sprintf("$.results[%d]", i), r)
			assertShape(t, fmt.Sprintf("$.results[%d]", i), obj, shape{"id": "number", "ok": "bool", "error": "?object"})
			if e, ok := obj["error"].(map[string]interface{}); ok {
				codes[fmt.Sprint(obj["id"])] = fmt.Sprint(e["code"])
			}
		}
		if codes[fmt.Sprint(adminUser.User.ID)] != "ErrCannotModifySelf" {
			t.Errorf("self entry: %v", codes)
		}
		if codes["999999"] != "ErrUserNotFound" {
			t.Errorf("unknown entry: %v", codes)
		}
		expectStatus(t, call(t, http.MethodGet, "/api/self", nil, adminUser.Token), http.StatusOK)
	})

	t.Run("BulkValidation", func(t *testing.T) {
		cases := map[string]map[string]interface{}{
			"UnknownAction": {"action": "explode", "userIds": []uint{1}},
			"NoUsers":       {"action": "suspend"},
			"NoRoles":       {"action": "assignRoles", "userIds": []uint{1}},
			"BadScope":      {"action": "addScopes", "userIds": []uint{1}, "scopes": []string{"root"}},
		}
		for name, body := range cases {
			t.Run(name, func(t *testing.T) {
				res := call(t, http.MethodPost, "/api/users/bulk", body, adminUser.Token)
				expectStatus(t, res, http.StatusBadRequest)
				assertErrorBody(t, res, "")
			})
		}
	})

	t.Run("SecondAdminCanBeRemoved", func(t *testing.T) {
		second := newManagedUser(t, "contractsecondadmin", scopes.ScopeAdmin)
		res := call(t, http.MethodPut, userPath(second, "/status"), map[string]string{"status": "locked", "reason": "x"}, adminUser.Token)
		expectStatus(t, res, http.StatusNoContent)
		res = call(t, http.MethodPut, userPath(second, "/status"), map[string]string{"status": "active"}, adminUser.Token)
		expectStatus(t, res, http.StatusNoContent)
	})

	t.Run("NonAdminCannotTargetAdmin", func(t *testing.T) {
		helpdesk := newManagedUser(t, "contracthelpdesk", scopes.ScopeLogin, scopes.ScopeUserSecurityEdit, scopes.ScopeUserStatusEdit, scopes.ScopeUserSessionsEdit)
		for _, c := range []struct{ method, path string }{
			{http.MethodPost, userPath(adminUser, "/password-reset")},
			{http.MethodPost, userPath(adminUser, "/2fa/reset")},
			{http.MethodPut, userPath(adminUser, "/password-reset-required")},
			{http.MethodPut, userPath(adminUser, "/status")},
			{http.MethodDelete, userPath(adminUser, "/sessions")},
		} {
			var body interface{}
			switch {
			case strings.HasSuffix(c.path, "/status"):
				body = map[string]string{"status": "suspended"}
			case strings.HasSuffix(c.path, "-required"):
				body = map[string]bool{"required": true}
			case strings.HasSuffix(c.path, "/password-reset"):
				body = map[string]bool{"returnLink": true}
			}
			res := call(t, c.method, c.path, body, helpdesk.Token)
			if res.Code != http.StatusForbidden {
				t.Errorf("%s %s: expected 403, got %d (%s)", c.method, c.path, res.Code, truncate(res.Body.String()))
			}
		}
		expectStatus(t, call(t, http.MethodGet, "/api/self", nil, adminUser.Token), http.StatusOK)

		//but they can act on ordinary users
		plain := newManagedUser(t, "contracthelped", scopes.ScopeLogin)
		res := call(t, http.MethodPut, userPath(plain, "/status"), map[string]string{"status": "suspended"}, helpdesk.Token)
		expectStatus(t, res, http.StatusNoContent)
	})
}

func TestContractPasswordChangeRequired(t *testing.T) {
	u := newManagedUser(t, "contractmustchange", scopes.ScopeLogin, scopes.ScopeSelfEdit, scopes.ScopeServerView)

	res := call(t, http.MethodPut, userPath(u, "/password-reset-required"), map[string]bool{"required": true}, adminUser.Token)
	expectStatus(t, res, http.StatusNoContent)

	res = call(t, http.MethodPost, "/auth/login", map[string]string{"email": u.User.Email, "password": u.Password}, "")
	expectStatus(t, res, http.StatusOK)
	if expectObject(t, res)["passwordChangeRequired"] != true {
		t.Errorf("login response must carry passwordChangeRequired")
	}

	expectStatus(t, call(t, http.MethodGet, "/api/self", nil, u.Token), http.StatusOK)
	res = call(t, http.MethodGet, "/api/servers", nil, u.Token)
	expectStatus(t, res, http.StatusForbidden)
	assertErrorBody(t, res, "ErrPasswordChangeRequired")

	res = call(t, http.MethodPut, "/api/self", map[string]string{
		"username":    u.User.Username,
		"email":       u.User.Email,
		"password":    u.Password,
		"newPassword": "a-brand-new-password-2",
	}, u.Token)
	expectStatus(t, res, http.StatusNoContent)

	expectStatus(t, call(t, http.MethodGet, "/api/servers", nil, u.Token), http.StatusOK)
}

func TestContractPasswordResetFlow(t *testing.T) {
	u := newManagedUser(t, "contractforgot", scopes.ScopeLogin)

	res := call(t, http.MethodPost, userPath(u, "/password-reset"), map[string]bool{"returnLink": true}, adminUser.Token)
	expectStatus(t, res, http.StatusOK)
	body := expectObject(t, res)
	assertShape(t, "$", body, shape{"sent": "bool", "expiresAt": "string", "link": "?string", "error": "?string"})
	link, _ := body["link"].(string)
	parsed, err := url.Parse(link)
	if err != nil || parsed.Query().Get("token") == "" {
		t.Fatalf("no token in link %q", link)
	}
	token := parsed.Query().Get("token")

	res = call(t, http.MethodPost, "/auth/password-reset/check", map[string]string{"token": token}, "")
	expectStatus(t, res, http.StatusOK)
	check := expectObject(t, res)
	assertShape(t, "$", check, shape{"valid": "bool", "purpose": "?string", "email": "?string", "expiresAt": "?string"})
	if check["valid"] != true || check["purpose"] != "reset" {
		t.Errorf("unexpected check result: %v", check)
	}

	res = call(t, http.MethodPost, "/auth/password-reset", map[string]string{"token": token, "password": "a"}, "")
	expectStatus(t, res, http.StatusBadRequest)
	assertErrorBody(t, res, "ErrPasswordRequirements")

	res = call(t, http.MethodPost, "/auth/password-reset", map[string]string{"token": token, "password": "reset-password-12345"}, "")
	expectStatus(t, res, http.StatusNoContent)

	expectStatus(t, call(t, http.MethodGet, "/api/self", nil, u.Token), http.StatusUnauthorized)

	res = call(t, http.MethodPost, "/auth/login", map[string]string{"email": u.User.Email, "password": "reset-password-12345"}, "")
	expectStatus(t, res, http.StatusOK)

	res = call(t, http.MethodPost, "/auth/password-reset", map[string]string{"token": token, "password": "reset-password-67890"}, "")
	expectStatus(t, res, http.StatusBadRequest)
	assertErrorBody(t, res, "ErrTokenInvalid")

	res = call(t, http.MethodPost, "/auth/password-reset/check", map[string]string{"token": token}, "")
	expectStatus(t, res, http.StatusOK)
	if expectObject(t, res)["valid"] != false {
		t.Errorf("used token must be invalid")
	}

	res = call(t, http.MethodPost, userPath(u, "/invite"), map[string]bool{"returnLink": true}, adminUser.Token)
	expectStatus(t, res, http.StatusOK)
	if l, _ := expectObject(t, res)["link"].(string); !strings.Contains(l, "invite=1") {
		t.Errorf("invite link: %q", l)
	}

	//without returnLink and without email setup, the request fails instead of pretending
	res = call(t, http.MethodPost, userPath(u, "/password-reset"), nil, adminUser.Token)
	if res.Code < 400 {
		if sent, _ := expectObject(t, res)["sent"].(bool); !sent {
			t.Errorf("a 2xx answer without returnLink must mean the email was sent")
		}
	}
}

func TestContractTwoFactorReset(t *testing.T) {
	u := newManagedUser(t, "contract2fa", scopes.ScopeLogin)
	expectStatus(t, call(t, http.MethodPost, userPath(u, "/2fa/reset"), nil, adminUser.Token), http.StatusNoContent)
	expectStatus(t, call(t, http.MethodPost, userPath(u, "/2fa/reset"), map[string]bool{"otp": true, "passkeys": false}, adminUser.Token), http.StatusNoContent)
}

func TestContractSessions(t *testing.T) {
	u := newManagedUser(t, "contractsessions", scopes.ScopeLogin, scopes.ScopeSelfClients)
	res := call(t, http.MethodPost, "/auth/login", map[string]string{"email": u.User.Email, "password": u.Password}, "")
	expectStatus(t, res, http.StatusOK)

	res = call(t, http.MethodGet, "/api/self/sessions", nil, u.Token)
	expectStatus(t, res, http.StatusOK)
	list := expectArray(t, res)
	if len(list) != 2 {
		t.Fatalf("expected 2 sessions, got %d", len(list))
	}
	var loginSession map[string]interface{}
	for i, s := range list {
		obj := asObject(t, fmt.Sprintf("$[%d]", i), s)
		assertShape(t, fmt.Sprintf("$[%d]", i), obj, sessionShape)
		if obj["current"] != true {
			loginSession = obj
		}
	}
	if loginSession == nil || loginSession["ip"] == nil {
		t.Fatalf("the login session should be listed with its origin: %v", list)
	}

	res = call(t, http.MethodGet, userPath(u, "/sessions"), nil, adminUser.Token)
	expectStatus(t, res, http.StatusOK)
	if n := len(expectArray(t, res)); n != 2 {
		t.Errorf("admin view: expected 2 sessions, got %d", n)
	}

	//another user's session ID is not found under this user
	res = call(t, http.MethodDelete, fmt.Sprintf("%s/%v", userPath(adminUser, "/sessions"), loginSession["id"]), nil, adminUser.Token)
	expectStatus(t, res, http.StatusNotFound)

	res = call(t, http.MethodDelete, fmt.Sprintf("/api/self/sessions/%v", loginSession["id"]), nil, u.Token)
	expectStatus(t, res, http.StatusNoContent)
	res = call(t, http.MethodDelete, "/api/self/sessions/abc", nil, u.Token)
	expectStatus(t, res, http.StatusBadRequest)

	res = call(t, http.MethodDelete, "/api/self/sessions", nil, u.Token)
	expectStatus(t, res, http.StatusNoContent)
	expectStatus(t, call(t, http.MethodGet, "/api/self", nil, u.Token), http.StatusOK)

	res = call(t, http.MethodDelete, userPath(u, "/sessions"), nil, adminUser.Token)
	expectStatus(t, res, http.StatusNoContent)
	expectStatus(t, call(t, http.MethodGet, "/api/self", nil, u.Token), http.StatusUnauthorized)
}

func TestContractUserClients(t *testing.T) {
	res := call(t, http.MethodGet, userPath(adminUser, "/clients"), nil, adminUser.Token)
	expectStatus(t, res, http.StatusOK)
	list := expectArray(t, res)
	if len(list) == 0 {
		t.Fatalf("expected the seeded OAuth2 client")
	}
	for i, c := range list {
		obj := asObject(t, fmt.Sprintf("$[%d]", i), c)
		assertShape(t, fmt.Sprintf("$[%d]", i), obj, clientSummaryShape)
	}

	u := newManagedUser(t, "contractclients", scopes.ScopeLogin)
	db, _ := database.GetConnection()
	client := &models.Client{ClientId: "contract-revoke-client", Name: "revoke me", UserId: u.User.ID}
	_ = client.SetClientSecret("revoke-secret")
	if err := db.Create(client).Error; err != nil {
		t.Fatal(err)
	}

	//a client of another user is not found under this user
	expectStatus(t, call(t, http.MethodDelete, userPath(u, "/clients/"+oauthClientId), nil, adminUser.Token), http.StatusNotFound)
	expectStatus(t, call(t, http.MethodDelete, userPath(u, "/clients/"+client.ClientId), nil, adminUser.Token), http.StatusNoContent)
	expectStatus(t, call(t, http.MethodDelete, userPath(u, "/clients/"+client.ClientId), nil, adminUser.Token), http.StatusNotFound)
}

func TestContractUserServerAccess(t *testing.T) {
	res := call(t, http.MethodGet, userPath(serverUser, "/servers"), nil, adminUser.Token)
	expectStatus(t, res, http.StatusOK)
	body := expectObject(t, res)
	assertShape(t, "$", body, shape{"admin": "bool", "allServers": "bool", "globalScopes": "array", "servers": "array"})
	servers := asArray(t, "$.servers", body["servers"])
	if len(servers) != 1 {
		t.Fatalf("expected 1 server, got %d", len(servers))
	}
	srv := asObject(t, "$.servers[0]", servers[0])
	assertShape(t, "$.servers[0]", srv, shape{"serverId": "string", "serverName": "string", "nodeId": "number", "nodeName": "string", "scopes": "array"})
	if srv["serverId"] != ownedServer {
		t.Errorf("serverId: %v", srv["serverId"])
	}

	res = call(t, http.MethodGet, userPath(adminUser, "/servers"), nil, adminUser.Token)
	expectStatus(t, res, http.StatusOK)
	if body := expectObject(t, res); body["admin"] != true || body["allServers"] != true {
		t.Errorf("admin access: %v", body)
	}
}

func TestContractRoles(t *testing.T) {
	res := call(t, http.MethodPost, "/api/roles", map[string]interface{}{
		"name":        "Contract Operators",
		"description": "can see nodes",
		"scopes":      []string{"login", "nodes.view"},
	}, adminUser.Token)
	expectStatus(t, res, http.StatusOK)
	role := expectObject(t, res)
	assertShape(t, "$", role, roleShape)
	roleId := role["id"]

	res = call(t, http.MethodPost, "/api/roles", map[string]interface{}{"name": "Contract Operators"}, adminUser.Token)
	expectStatus(t, res, http.StatusBadRequest)
	assertErrorBody(t, res, "ErrRoleExists")

	res = call(t, http.MethodPost, "/api/roles", map[string]interface{}{"name": "bad", "scopes": []string{"superuser"}}, adminUser.Token)
	expectStatus(t, res, http.StatusBadRequest)
	assertErrorBody(t, res, "ErrUnknownScope")

	res = call(t, http.MethodGet, "/api/roles", nil, adminUser.Token)
	expectStatus(t, res, http.StatusOK)
	for i, r := range expectArray(t, res) {
		assertShape(t, fmt.Sprintf("$[%d]", i), asObject(t, "$[]", r), roleShape)
	}

	u := newManagedUser(t, "contractroleuser")
	res = call(t, http.MethodPut, userPath(u, "/roles"), map[string]interface{}{"roleIds": []interface{}{roleId}}, adminUser.Token)
	expectStatus(t, res, http.StatusNoContent)

	res = call(t, http.MethodGet, userPath(u, "/perms"), nil, adminUser.Token)
	expectStatus(t, res, http.StatusOK)
	perms := asArray(t, "$.scopes", expectObject(t, res)["scopes"])
	if len(perms) != 2 {
		t.Errorf("role scopes not applied: %v", perms)
	}

	res = call(t, http.MethodGet, userPath(u, "/details"), nil, adminUser.Token)
	expectStatus(t, res, http.StatusOK)
	if roles := asArray(t, "$.roles", expectObject(t, res)["roles"]); len(roles) != 1 {
		t.Errorf("assignment not recorded: %v", roles)
	}

	res = call(t, http.MethodGet, fmt.Sprintf("/api/users/details?role=%v", roleId), nil, adminUser.Token)
	expectStatus(t, res, http.StatusOK)
	if n := len(asArray(t, "$.users", expectObject(t, res)["users"])); n != 1 {
		t.Errorf("role filter: expected 1 user, got %d", n)
	}

	res = call(t, http.MethodGet, fmt.Sprintf("/api/roles/%v", roleId), nil, adminUser.Token)
	expectStatus(t, res, http.StatusOK)
	assertNumber(t, "$.userCount", expectObject(t, res)["userCount"], 1)

	res = call(t, http.MethodPut, fmt.Sprintf("/api/roles/%v", roleId), map[string]interface{}{"name": "Contract Ops", "scopes": []string{"login", "nodes.view", "templates.view"}}, adminUser.Token)
	expectStatus(t, res, http.StatusOK)
	assertShape(t, "$", expectObject(t, res), roleShape)

	res = call(t, http.MethodPut, userPath(u, "/roles"), map[string]interface{}{"roleIds": []int{999999}}, adminUser.Token)
	expectStatus(t, res, http.StatusNotFound)
	res = call(t, http.MethodPut, userPath(u, "/roles"), map[string]interface{}{"roleIds": []interface{}{roleId}, "mode": "sideways"}, adminUser.Token)
	expectStatus(t, res, http.StatusBadRequest)

	res = call(t, http.MethodDelete, fmt.Sprintf("%s/%v", userPath(u, "/roles"), roleId), nil, adminUser.Token)
	expectStatus(t, res, http.StatusNoContent)
	res = call(t, http.MethodGet, userPath(u, "/perms"), nil, adminUser.Token)
	expectStatus(t, res, http.StatusOK)
	if perms := asArray(t, "$.scopes", expectObject(t, res)["scopes"]); len(perms) != 0 {
		t.Errorf("role scopes not removed: %v", perms)
	}

	res = call(t, http.MethodPost, "/api/users/bulk", map[string]interface{}{"action": "assignRoles", "userIds": []uint{u.User.ID}, "roleIds": []interface{}{roleId}}, adminUser.Token)
	expectStatus(t, res, http.StatusOK)
	assertNumber(t, "$.succeeded", expectObject(t, res)["succeeded"], 1)

	expectStatus(t, call(t, http.MethodDelete, fmt.Sprintf("/api/roles/%v", roleId), nil, adminUser.Token), http.StatusNoContent)
	expectStatus(t, call(t, http.MethodGet, fmt.Sprintf("/api/roles/%v", roleId), nil, adminUser.Token), http.StatusNotFound)
	expectStatus(t, call(t, http.MethodGet, "/api/roles/abc", nil, adminUser.Token), http.StatusBadRequest)
}

func TestContractAuditQuery(t *testing.T) {
	res := call(t, http.MethodGet, "/api/audit?limit=5", nil, adminUser.Token)
	expectStatus(t, res, http.StatusOK)
	body := expectObject(t, res)
	assertShape(t, "$", body, shape{"entries": "array", "paging": "object"})
	paging := asObject(t, "$.paging", body["paging"])
	assertShape(t, "$.paging", paging, pagingShape)
	assertNumber(t, "$.paging.pageSize", paging["pageSize"], 5)
	for i, e := range asArray(t, "$.entries", body["entries"]) {
		assertShape(t, fmt.Sprintf("$.entries[%d]", i), asObject(t, "$.entries[]", e), auditEntryShape)
	}

	res = call(t, http.MethodGet, "/api/audit/actions", nil, adminUser.Token)
	expectStatus(t, res, http.StatusOK)
	expectArray(t, res)

	for _, q := range []string{"actor=abc", "success=perhaps", "since=last-week", "order=up"} {
		res := call(t, http.MethodGet, "/api/audit?"+q, nil, adminUser.Token)
		if res.Code != http.StatusBadRequest {
			t.Errorf("%s: expected 400, got %d", q, res.Code)
		}
	}
}
