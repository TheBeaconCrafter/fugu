package contract

import (
	"fmt"
	"net/http"
	"testing"
)

// TestContractPermissions pins that scope checks return 403 (and never leak
// data) for authenticated callers that lack the required scope.
func TestContractPermissions(t *testing.T) {
	type req struct {
		method string
		path   string
		body   interface{}
	}

	adminOnly := []req{
		{http.MethodGet, "/api/users", nil},
		{http.MethodPost, "/api/users", map[string]string{"username": "contractdenied", "email": "denied@contract.test", "password": "pw-12345678"}},
		{http.MethodGet, fmt.Sprintf("/api/users/%d", adminUser.User.ID), nil},
		{http.MethodPost, fmt.Sprintf("/api/users/%d", adminUser.User.ID), map[string]string{"username": "contractpwned"}},
		{http.MethodDelete, fmt.Sprintf("/api/users/%d", adminUser.User.ID), nil},
		{http.MethodGet, fmt.Sprintf("/api/users/%d/perms", adminUser.User.ID), nil},
		{http.MethodPut, fmt.Sprintf("/api/users/%d/perms", loginOnlyUser.User.ID), map[string]interface{}{"scopes": []string{"admin"}}},
		{http.MethodGet, "/api/nodes", nil},
		{http.MethodGet, fmt.Sprintf("/api/nodes/%d", remoteNode.ID), nil},
		{http.MethodGet, "/api/templates", nil},
		{http.MethodGet, "/api/templates/0", nil},
		{http.MethodGet, "/api/settings/panel.settings.companyName", nil},
		{http.MethodPut, "/api/settings/panel.settings.companyName", map[string]string{"value": "pwned"}},
		{http.MethodPost, "/api/settings", map[string]string{"panel.settings.companyName": "pwned"}},
		{http.MethodGet, "/api/servers/" + ownedServer, nil},
		{http.MethodDelete, "/api/servers/" + ownedServer, nil},
	}

	for _, r := range adminOnly {
		t.Run("LoginOnly "+r.method+" "+r.path, func(t *testing.T) {
			res := call(t, r.method, r.path, r.body, loginOnlyUser.Token)
			expectStatus(t, res, http.StatusForbidden)
		})
	}

	t.Run("NoScopeUserCannotReadSelf", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/self", nil, noScopeUser.Token)
		expectStatus(t, res, http.StatusForbidden)
	})

	t.Run("ServerScopeDoesNotGrantGlobalAccess", func(t *testing.T) {
		for _, p := range []string{"/api/users", "/api/nodes", "/api/templates"} {
			res := call(t, http.MethodGet, p, nil, serverUser.Token)
			if res.Code != http.StatusForbidden {
				t.Errorf("%s: expected 403 for server-scoped user, got %d", p, res.Code)
			}
		}
	})

	t.Run("ServerScopeIsPerServer", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/servers/"+ownedServer, nil, serverUser.Token)
		expectStatus(t, res, http.StatusOK)
		res = call(t, http.MethodGet, "/api/servers/"+otherServer, nil, serverUser.Token)
		expectStatus(t, res, http.StatusForbidden)
		// server.view must not imply server.delete
		res = call(t, http.MethodDelete, "/api/servers/"+ownedServer, nil, serverUser.Token)
		expectStatus(t, res, http.StatusForbidden)
	})

	t.Run("DeniedWritesHadNoEffect", func(t *testing.T) {
		res := call(t, http.MethodGet, fmt.Sprintf("/api/users/%d", adminUser.User.ID), nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		if u := expectObject(t, res); u["username"] != adminUser.User.Username {
			t.Errorf("admin user was modified by a forbidden request: %v", u)
		}

		res = call(t, http.MethodGet, fmt.Sprintf("/api/users/%d/perms", loginOnlyUser.User.ID), nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		scopes := asArray(t, "$.scopes", expectObject(t, res)["scopes"])
		if len(scopes) != 1 || scopes[0] != "login" {
			t.Errorf("login-only user's scopes changed by a forbidden request: %v", scopes)
		}

		res = call(t, http.MethodGet, "/api/servers/"+ownedServer, nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
	})
}
