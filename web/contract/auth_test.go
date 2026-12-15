package contract

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestContractLogin(t *testing.T) {
	t.Run("Success", func(t *testing.T) {
		res := call(t, http.MethodPost, "/auth/login", map[string]string{
			"email":    loginOnlyUser.User.Email,
			"password": loginOnlyUser.Password,
		}, "")
		expectStatus(t, res, http.StatusOK)

		body := expectObject(t, res)
		assertShape(t, "$", body, shape{
			"scopes":            "array",
			"needsSecondFactor": "bool",
		})
		if body["needsSecondFactor"] != false {
			t.Errorf("needsSecondFactor: expected false, got %v", body["needsSecondFactor"])
		}
		scopes := asArray(t, "$.scopes", body["scopes"])
		if len(scopes) != 1 || scopes[0] != "login" {
			t.Errorf("scopes: expected [\"login\"], got %v", scopes)
		}

		// The frontend relies on these two cookie names.
		var authCookie string
		var hasExpires bool
		for _, c := range res.Result().Cookies() {
			switch c.Name {
			case "puffer_auth":
				authCookie = c.Value
				if !c.HttpOnly {
					t.Errorf("puffer_auth cookie must be HttpOnly")
				}
			case "puffer_auth_expires":
				hasExpires = true
			}
		}
		if authCookie == "" {
			t.Fatalf("puffer_auth cookie not set")
		}
		if !hasExpires {
			t.Errorf("puffer_auth_expires cookie not set")
		}

		// The session cookie alone must authenticate API calls.
		req := httpRequest(http.MethodGet, "/api/self")
		req.AddCookie(&http.Cookie{Name: "puffer_auth", Value: authCookie})
		self := serve(req)
		expectStatus(t, self, http.StatusOK)
		assertShape(t, "$", expectObject(t, self), userShape)
	})

	t.Run("WrongPassword", func(t *testing.T) {
		res := call(t, http.MethodPost, "/auth/login", map[string]string{
			"email":    loginOnlyUser.User.Email,
			"password": "not-the-password",
		}, "")
		expectStatus(t, res, http.StatusBadRequest)
		assertErrorBody(t, res, "ErrInvalidCredentials")
	})

	t.Run("UnknownUser", func(t *testing.T) {
		res := call(t, http.MethodPost, "/auth/login", map[string]string{
			"email":    "nobody@contract.test",
			"password": "whatever",
		}, "")
		expectStatus(t, res, http.StatusBadRequest)
		assertErrorBody(t, res, "ErrInvalidCredentials")
	})

	t.Run("NoLoginScope", func(t *testing.T) {
		res := call(t, http.MethodPost, "/auth/login", map[string]string{
			"email":    noScopeUser.User.Email,
			"password": noScopeUser.Password,
		}, "")
		expectStatus(t, res, http.StatusForbidden)
		assertErrorBody(t, res, "ErrLoginNotPermitted")
	})
}

func TestContractOAuth2Token(t *testing.T) {
	t.Run("ClientCredentials", func(t *testing.T) {
		res := callForm(t, "/oauth2/token", url.Values{
			"grant_type":    {"client_credentials"},
			"client_id":     {oauthClientId},
			"client_secret": {oauthClientSecret},
		})
		expectStatus(t, res, http.StatusOK)
		if cc := res.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("Cache-Control: expected no-store, got %q", cc)
		}

		body := expectObject(t, res)
		assertShape(t, "$", body, shape{
			"access_token": "string",
			"token_type":   "string",
			"expires_in":   "number",
			"scope":        "string",
		})
		if body["token_type"] != "Bearer" {
			t.Errorf("token_type: expected Bearer, got %v", body["token_type"])
		}
		if body["expires_in"].(interface{ String() string }).String() != "3600" {
			t.Errorf("expires_in: expected 3600, got %v", body["expires_in"])
		}
		// scope is a space separated list of the owning user's scopes
		if body["scope"] != "admin" {
			t.Errorf("scope: expected \"admin\", got %v", body["scope"])
		}

		// The issued token must be usable as a bearer token.
		token := body["access_token"].(string)
		self := call(t, http.MethodGet, "/api/self", nil, token)
		expectStatus(t, self, http.StatusOK)
		selfBody := expectObject(t, self)
		assertShape(t, "$", selfBody, userShape)
		if selfBody["username"] != adminUser.User.Username {
			t.Errorf("token resolved to %v, expected %s", selfBody["username"], adminUser.User.Username)
		}
	})

	oauthError := shape{"error": "string", "error_description": "?string"}

	t.Run("WrongSecret", func(t *testing.T) {
		res := callForm(t, "/oauth2/token", url.Values{
			"grant_type":    {"client_credentials"},
			"client_id":     {oauthClientId},
			"client_secret": {"wrong"},
		})
		expectStatus(t, res, http.StatusBadRequest)
		body := expectObject(t, res)
		assertShape(t, "$", body, oauthError)
		if body["error"] != "invalid_client" {
			t.Errorf("error: expected invalid_client, got %v", body["error"])
		}
	})

	t.Run("UnknownClient", func(t *testing.T) {
		res := callForm(t, "/oauth2/token", url.Values{
			"grant_type":    {"client_credentials"},
			"client_id":     {"does-not-exist"},
			"client_secret": {"wrong"},
		})
		expectStatus(t, res, http.StatusBadRequest)
		body := expectObject(t, res)
		assertShape(t, "$", body, oauthError)
		if body["error"] != "invalid_request" {
			t.Errorf("error: expected invalid_request, got %v", body["error"])
		}
	})

	t.Run("UnsupportedGrant", func(t *testing.T) {
		res := callForm(t, "/oauth2/token", url.Values{"grant_type": {"authorization_code"}})
		expectStatus(t, res, http.StatusBadRequest)
		body := expectObject(t, res)
		assertShape(t, "$", body, oauthError)
		if body["error"] != "unsupported_grant_type" {
			t.Errorf("error: expected unsupported_grant_type, got %v", body["error"])
		}
	})

	t.Run("PasswordGrantWithoutNodeAuth", func(t *testing.T) {
		res := callForm(t, "/oauth2/token", url.Values{
			"grant_type": {"password"},
			"username":   {adminUser.User.Email + "#" + ownedServer},
			"password":   {adminUser.Password},
		})
		expectStatus(t, res, http.StatusUnauthorized)
		if h := res.Header().Get("WWW-Authenticate"); h != "Bearer" {
			t.Errorf("WWW-Authenticate: expected Bearer, got %q", h)
		}
		body := expectObject(t, res)
		assertShape(t, "$", body, oauthError)
		if body["error"] != "invalid_client" {
			t.Errorf("error: expected invalid_client, got %v", body["error"])
		}
	})
}

func TestContractUnauthenticated(t *testing.T) {
	paths := []string{"/api/self", "/api/users", "/api/servers", "/api/nodes", "/api/templates", "/api/settings/panel.settings.companyName"}

	for _, p := range paths {
		t.Run("NoToken"+p, func(t *testing.T) {
			res := call(t, http.MethodGet, p, nil, "")
			expectStatus(t, res, http.StatusUnauthorized)
			if h := res.Header().Get("WWW-Authenticate"); !strings.HasPrefix(h, "Bearer") {
				t.Errorf("WWW-Authenticate: expected Bearer challenge, got %q", h)
			}
		})
	}

	t.Run("InvalidToken", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/self", nil, "00000000-0000-0000-0000-000000000000")
		expectStatus(t, res, http.StatusUnauthorized)
	})

	t.Run("MalformedHeader", func(t *testing.T) {
		req := httpRequest(http.MethodGet, "/api/self")
		req.Header.Set("Authorization", "Basic Zm9vOmJhcg==")
		expectStatus(t, serve(req), http.StatusUnauthorized)
	})

	t.Run("UnknownApiRouteIs404NotHtml", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/does-not-exist", nil, adminUser.Token)
		expectStatus(t, res, http.StatusNotFound)
		if strings.Contains(res.Header().Get("Content-Type"), "text/html") {
			t.Errorf("unknown /api/ routes must not fall through to the SPA index.html")
		}
	})
}
