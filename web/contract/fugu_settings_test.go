package contract

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/spf13/viper"
)

// resetSetting puts panel settings back to their defaults once the test is done, so the shared router
// state does not leak into other tests.
func resetSetting(t *testing.T, keys ...string) {
	t.Helper()
	t.Cleanup(func() {
		for _, k := range keys {
			viper.Set(k, nil)
		}
	})
}

var settingInfoShape = shape{
	"key":         "string",
	"group":       "string",
	"type":        "string",
	"description": "string",
	"default":     "string|bool|number|array|null",
	"value":       "string|bool|number|array|null",
	"secret":      "bool",
	"hasValue":    "bool",
	"options":     "?array",
	"min":         "?number",
	"max":         "?number",
}

func TestContractSettingsSchema(t *testing.T) {
	resetSetting(t, config.EmailPassword.Key())
	_ = config.EmailPassword.Set("contract-secret", false)

	res := call(t, http.MethodGet, "/api/settings", nil, adminUser.Token)
	expectStatus(t, res, http.StatusOK)
	body := expectObject(t, res)
	assertShape(t, "$", body, shape{"groups": "array", "settings": "array"})

	groups := map[string]bool{}
	for i, g := range asArray(t, "$.groups", body["groups"]) {
		path := fmt.Sprintf("$.groups[%d]", i)
		group := asObject(t, path, g)
		assertShape(t, path, group, shape{"key": "string", "description": "string"})
		groups[group["key"].(string)] = true
	}
	for _, g := range []string{"general", "security", "email", "servers", "backups", "appearance"} {
		if !groups[g] {
			t.Errorf("group %s missing", g)
		}
	}

	byKey := map[string]map[string]interface{}{}
	for i, s := range asArray(t, "$.settings", body["settings"]) {
		path := fmt.Sprintf("$.settings[%d]", i)
		setting := asObject(t, path, s)
		assertShape(t, path, setting, settingInfoShape)
		if !groups[setting["group"].(string)] {
			t.Errorf("%s: unknown group %v", path, setting["group"])
		}
		byKey[setting["key"].(string)] = setting
	}

	for _, k := range []string{"panel.settings.companyName", "panel.registrationEnabled", "panel.security.passwordMinLength",
		"panel.security.sessionLifetime", "panel.security.enforceAdminTwoFactor", "panel.security.loginRateLimit",
		"panel.servers.allowedTypes", "panel.backups.maxPerServer", "panel.appearance.allowUserAvatars", "panel.email.provider"} {
		if byKey[k] == nil {
			t.Errorf("setting %s missing from schema", k)
		}
	}

	secret := byKey["panel.email.password"]
	if secret["secret"] != true || secret["value"] != nil || secret["default"] != nil || secret["hasValue"] != true {
		t.Errorf("secret must be write-only, got %v", secret)
	}
	if _, leaked := byKey["panel.sessionKey"]; leaked {
		t.Errorf("internal secret listed")
	}
	minLen := byKey["panel.security.passwordMinLength"]
	assertNumber(t, "passwordMinLength.min", minLen["min"], 8)
	assertNumber(t, "passwordMinLength.value", minLen["value"], 8)

	t.Run("RequiresSettingsEdit", func(t *testing.T) {
		expectStatus(t, call(t, http.MethodGet, "/api/settings", nil, loginOnlyUser.Token), http.StatusForbidden)
	})
}

func TestContractSettingsValidation(t *testing.T) {
	resetSetting(t, config.PasswordMinLength.Key(), config.CompanyName.Key(), config.AllowedServerTypes.Key())

	t.Run("InvalidBatchChangesNothing", func(t *testing.T) {
		res := call(t, http.MethodPost, "/api/settings", map[string]interface{}{
			"panel.settings.companyName":       "Changed",
			"panel.security.passwordMinLength": 4,
		}, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)
		assertErrorBody(t, res, "ErrSettingInvalid")
		if config.CompanyName.Value() == "Changed" {
			t.Errorf("a rejected batch changed another setting")
		}
	})

	t.Run("PutInvalid", func(t *testing.T) {
		res := call(t, http.MethodPut, "/api/settings/panel.servers.allowedTypes", map[string]interface{}{"value": "not-an-array"}, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)
		assertErrorBody(t, res, "ErrSettingInvalid")
	})

	t.Run("ValidBatch", func(t *testing.T) {
		res := call(t, http.MethodPost, "/api/settings", map[string]interface{}{
			"panel.security.passwordMinLength": 12,
			"panel.servers.allowedTypes":       []string{"minecraft-java"},
		}, adminUser.Token)
		expectStatus(t, res, http.StatusNoContent)

		res = call(t, http.MethodGet, "/api/settings/panel.security.passwordMinLength", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		assertNumber(t, "$.value", expectObject(t, res)["value"], 12)
	})
}

func TestContractPasswordPolicy(t *testing.T) {
	resetSetting(t, config.PasswordMinLength.Key(), config.PasswordComplexity.Key(), config.RegistrationEnabled.Key())
	_ = config.RegistrationEnabled.Set(true, false)
	_ = config.PasswordMinLength.Set(12, false)
	_ = config.PasswordComplexity.Set(config.PasswordComplexityMixed, false)

	res := call(t, http.MethodPost, "/auth/register", map[string]string{
		"username": "contractweak", "email": "weak@contract.test", "password": "abcdefghij",
	}, "")
	expectStatus(t, res, http.StatusBadRequest)
	assertErrorBody(t, res, "ErrPasswordRequirements")

	res = call(t, http.MethodPost, "/auth/register", map[string]string{
		"username": "contractstrong", "email": "strong@contract.test", "password": "Abcdefghijk1",
	}, "")
	expectStatus(t, res, http.StatusOK)

	res = call(t, http.MethodGet, "/api/config", nil, "")
	policy := asObject(t, "$.passwordPolicy", expectObject(t, res)["passwordPolicy"])
	assertNumber(t, "$.passwordPolicy.minLength", policy["minLength"], 12)
	if policy["complexity"] != "mixed" {
		t.Errorf("complexity: got %v", policy["complexity"])
	}
}

func TestContractSessionLifetime(t *testing.T) {
	resetSetting(t, config.SessionLifetimeMinutes.Key())
	_ = config.SessionLifetimeMinutes.Set(120, false)

	res := call(t, http.MethodPost, "/auth/login", map[string]string{
		"email": loginOnlyUser.User.Email, "password": loginOnlyUser.Password,
	}, "")
	expectStatus(t, res, http.StatusOK)
	found := false
	for _, c := range res.Result().Cookies() {
		if c.Name == "puffer_auth" {
			found = true
			if c.MaxAge != 7200 {
				t.Errorf("cookie max age: got %d, want 7200", c.MaxAge)
			}
		}
	}
	if !found {
		t.Fatalf("no session cookie")
	}
}

func TestContractLoginRateLimit(t *testing.T) {
	resetSetting(t, config.LoginRateLimit.Key())
	_ = config.LoginRateLimit.Set(2, false)

	login := func(ip string) int {
		req := httpRequest(http.MethodPost, "/auth/login")
		req.RemoteAddr = ip + ":4000"
		req.Body = jsonBody(t, map[string]string{"email": "nobody@contract.test", "password": "wrong"})
		req.Header.Set("Content-Type", "application/json")
		return serve(req).Code
	}

	for i := 0; i < 2; i++ {
		if code := login("198.51.100.77"); code != http.StatusBadRequest {
			t.Fatalf("attempt %d: got %d", i, code)
		}
	}
	if code := login("198.51.100.77"); code != http.StatusTooManyRequests {
		t.Fatalf("third attempt: got %d, want 429", code)
	}
	if code := login("198.51.100.78"); code != http.StatusBadRequest {
		t.Fatalf("other IP: got %d", code)
	}
}

func TestContractEnforceAdminTwoFactor(t *testing.T) {
	resetSetting(t, config.EnforceAdminTwoFactor.Key())
	_ = config.EnforceAdminTwoFactor.Set(true, false)

	res := call(t, http.MethodGet, "/api/users", nil, adminUser.Token)
	expectStatus(t, res, http.StatusForbidden)
	assertErrorBody(t, res, "ErrTwoFactorRequired")

	//the admin can still reach their own account to enroll
	expectStatus(t, call(t, http.MethodGet, "/api/self", nil, adminUser.Token), http.StatusOK)
	expectStatus(t, call(t, http.MethodGet, "/api/self/otp", nil, adminUser.Token), http.StatusOK)
	res = call(t, http.MethodGet, "/api/self/profile", nil, adminUser.Token)
	expectStatus(t, res, http.StatusOK)
	tf := asObject(t, "$.twoFactor", expectObject(t, res)["twoFactor"])
	if tf["required"] != true || tf["enabled"] != false {
		t.Errorf("twoFactor: got %v", tf)
	}

	//non-admins are not affected
	expectStatus(t, call(t, http.MethodGet, "/api/servers/"+ownedServer, nil, serverUser.Token), http.StatusOK)

	//with OTP enabled the admin gets through again
	db, err := database.GetConnection()
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Model(&models.User{}).Where("id = ?", adminUser.User.ID).UpdateColumn("otp_active", true).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.Model(&models.User{}).Where("id = ?", adminUser.User.ID).UpdateColumn("otp_active", false).Error
	})
	expectStatus(t, call(t, http.MethodGet, "/api/users", nil, adminUser.Token), http.StatusOK)
}

func TestContractServerTypeAllowlist(t *testing.T) {
	resetSetting(t, config.AllowedServerTypes.Key())
	_ = config.AllowedServerTypes.Set([]string{"minecraft-java"}, false)

	res := call(t, http.MethodPut, "/api/servers/ctrdeny1", map[string]interface{}{
		"type": "forbidden-type",
		"node": 0,
		"name": "denied",
	}, adminUser.Token)
	expectStatus(t, res, http.StatusBadRequest)
	assertErrorBody(t, res, "ErrServerTypeNotAllowed")
}

func TestContractBackupLimit(t *testing.T) {
	resetSetting(t, config.MaxBackupsPerServer.Key())
	_ = config.MaxBackupsPerServer.Set(1, false)

	db, err := database.GetConnection()
	if err != nil {
		t.Fatal(err)
	}
	backup := &models.Backup{Name: "existing", FileName: "existing.tar.gz", ServerID: ownedServer}
	if err = db.Create(backup).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Delete(backup) })

	res := call(t, http.MethodPost, "/api/servers/"+ownedServer+"/backup/create?name=another", nil, adminUser.Token)
	expectStatus(t, res, http.StatusBadRequest)
	assertErrorBody(t, res, "ErrBackupLimitReached")
}
