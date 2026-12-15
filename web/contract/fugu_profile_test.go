package contract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/config"
)

var profileShape = shape{
	"displayName":   "string",
	"timezone":      "string",
	"locale":        "string",
	"dateFormat":    "string",
	"timeFormat":    "string",
	"theme":         "string",
	"sidebarMode":   "string",
	"console":       "object",
	"notifications": "object",
	"avatar":        "object",
	"initials":      "string",
	"effective":     "object",
	"twoFactor":     "object",
}

var avatarShape = shape{
	"source":      "string",
	"url":         "string",
	"gravatarUrl": "string",
}

func assertProfileShape(t *testing.T, body map[string]interface{}) {
	t.Helper()
	assertShape(t, "$", body, profileShape)
	assertShape(t, "$.console", asObject(t, "$.console", body["console"]), shape{"fontSize": "number", "timestamps": "bool"})
	assertShape(t, "$.notifications", asObject(t, "$.notifications", body["notifications"]), shape{
		"loginNewIp": "bool", "serverCrash": "bool", "backupFailure": "bool",
	})
	assertShape(t, "$.avatar", asObject(t, "$.avatar", body["avatar"]), avatarShape)
	assertShape(t, "$.effective", asObject(t, "$.effective", body["effective"]), shape{"locale": "string", "theme": "string"})
	assertShape(t, "$.twoFactor", asObject(t, "$.twoFactor", body["twoFactor"]), shape{"enabled": "bool", "required": "bool"})
}

func jsonBody(t *testing.T, v interface{}) io.ReadCloser {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return io.NopCloser(bytes.NewReader(data))
}

func TestContractSelfProfile(t *testing.T) {
	t.Run("Defaults", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/self/profile", nil, profileUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		assertProfileShape(t, body)
		if body["sidebarMode"] != "contextual" || body["dateFormat"] != "auto" {
			t.Errorf("defaults: got %v / %v", body["sidebarMode"], body["dateFormat"])
		}
		avatar := asObject(t, "$.avatar", body["avatar"])
		if avatar["source"] != "gravatar" || !strings.HasPrefix(avatar["url"].(string), "https://www.gravatar.com/avatar/") {
			t.Errorf("default avatar: got %v", avatar)
		}
	})

	t.Run("Update", func(t *testing.T) {
		res := call(t, http.MethodPut, "/api/self/profile", map[string]interface{}{
			"displayName":   "Profile Person",
			"timezone":      "Europe/Berlin",
			"locale":        "de_DE",
			"sidebarMode":   "classic",
			"console":       map[string]interface{}{"fontSize": 16, "timestamps": true},
			"notifications": map[string]interface{}{"loginNewIp": true},
		}, profileUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		assertProfileShape(t, body)
		if body["displayName"] != "Profile Person" || body["initials"] != "PP" || body["sidebarMode"] != "classic" {
			t.Errorf("update not applied: %v", body)
		}
		assertNumber(t, "$.console.fontSize", asObject(t, "$.console", body["console"])["fontSize"], 16)
		if asObject(t, "$.effective", body["effective"])["locale"] != "de_DE" {
			t.Errorf("effective locale: %v", body["effective"])
		}

		//a partial update keeps the other fields
		res = call(t, http.MethodPut, "/api/self/profile", map[string]interface{}{"timeFormat": "24h"}, profileUser.Token)
		expectStatus(t, res, http.StatusOK)
		body = expectObject(t, res)
		if body["displayName"] != "Profile Person" || body["timeFormat"] != "24h" {
			t.Errorf("partial update: %v", body)
		}
	})

	t.Run("Invalid", func(t *testing.T) {
		res := call(t, http.MethodPut, "/api/self/profile", map[string]interface{}{"displayName": "Changed", "sidebarMode": "floating"}, profileUser.Token)
		expectStatus(t, res, http.StatusBadRequest)
		assertErrorBody(t, res, "ErrFieldInvalid")

		res = call(t, http.MethodPut, "/api/self/profile", map[string]interface{}{"timezone": "Mars/Base"}, profileUser.Token)
		expectStatus(t, res, http.StatusBadRequest)

		res = call(t, http.MethodGet, "/api/self/profile", nil, profileUser.Token)
		if expectObject(t, res)["displayName"] != "Profile Person" {
			t.Errorf("rejected update was applied")
		}
	})

	t.Run("NeedsSelfEdit", func(t *testing.T) {
		//login-only users have no self.edit
		expectStatus(t, call(t, http.MethodGet, "/api/self/profile", nil, loginOnlyUser.Token), http.StatusOK)
		expectStatus(t, call(t, http.MethodPut, "/api/self/profile", map[string]interface{}{"displayName": "x"}, loginOnlyUser.Token), http.StatusForbidden)
		expectStatus(t, call(t, http.MethodGet, "/api/self/profile", nil, noScopeUser.Token), http.StatusForbidden)
	})
}

func TestContractUserProfileAdminRead(t *testing.T) {
	res := call(t, http.MethodGet, fmt.Sprintf("/api/users/%d/profile", profileUser.User.ID), nil, adminUser.Token)
	expectStatus(t, res, http.StatusOK)
	assertProfileShape(t, expectObject(t, res))

	expectStatus(t, call(t, http.MethodGet, fmt.Sprintf("/api/users/%d/profile", adminUser.User.ID), nil, loginOnlyUser.Token), http.StatusForbidden)
	expectStatus(t, call(t, http.MethodGet, "/api/users/99999/profile", nil, adminUser.Token), http.StatusNotFound)
	expectStatus(t, call(t, http.MethodGet, "/api/users/0/profile", nil, adminUser.Token), http.StatusNotFound)
	expectStatus(t, call(t, http.MethodGet, "/api/users/abc/profile", nil, adminUser.Token), http.StatusBadRequest)
}

func TestContractUserSettingsValidation(t *testing.T) {
	put := func(key, value string) int {
		return call(t, http.MethodPut, "/api/userSettings/"+key, map[string]string{"value": value}, profileUser.Token).Code
	}
	if code := put("someUpstreamKey", "anything"); code != http.StatusNoContent {
		t.Errorf("upstream key: got %d", code)
	}
	if code := put("theme", "AnyTheme"); code != http.StatusNoContent {
		t.Errorf("theme: got %d", code)
	}
	if code := put("fugu.sidebarMode", "floating"); code != http.StatusBadRequest {
		t.Errorf("invalid profile value: got %d", code)
	}
	if code := put("fugu.sidebarMode", "classic"); code != http.StatusNoContent {
		t.Errorf("valid profile value: got %d", code)
	}
	if code := put("fugu.internal.knownLoginIps", "[]"); code != http.StatusBadRequest {
		t.Errorf("internal key: got %d", code)
	}
}

func avatarUpload(t *testing.T, token, field string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	buf := &bytes.Buffer{}
	w := multipart.NewWriter(buf)
	part, err := w.CreateFormFile(field, "picture.png")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(data)
	_ = w.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/self/avatar", buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	return serve(req)
}

func testPng(t *testing.T, size int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for i := range img.Pix {
		img.Pix[i] = byte(i)
	}
	img.Set(0, 0, color.NRGBA{A: 255})
	buf := &bytes.Buffer{}
	if err := png.Encode(buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestContractAvatar(t *testing.T) {
	avatarPath := fmt.Sprintf("/api/users/%d/avatar", profileUser.User.ID)

	t.Run("NoneUploaded", func(t *testing.T) {
		expectStatus(t, call(t, http.MethodGet, avatarPath, nil, adminUser.Token), http.StatusNotFound)
	})

	t.Run("Upload", func(t *testing.T) {
		res := avatarUpload(t, profileUser.Token, "avatar", testPng(t, 400))
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		assertShape(t, "$", body, avatarShape)
		if body["source"] != "upload" || !strings.HasPrefix(body["url"].(string), avatarPath+"?v=") {
			t.Errorf("avatar info: %v", body)
		}

		res = call(t, http.MethodGet, "/api/self/profile", nil, profileUser.Token)
		if asObject(t, "$.avatar", expectObject(t, res)["avatar"])["source"] != "upload" {
			t.Errorf("profile does not show the upload")
		}
	})

	t.Run("Serve", func(t *testing.T) {
		//any logged-in user may load it
		res := call(t, http.MethodGet, avatarPath, nil, loginOnlyUser.Token)
		expectStatus(t, res, http.StatusOK)
		ct := res.Header().Get("Content-Type")
		if ct != "image/png" && ct != "image/jpeg" {
			t.Errorf("content type: %q", ct)
		}
		if cc := res.Header().Get("Cache-Control"); !strings.Contains(cc, "max-age=") || strings.Contains(cc, "no-store") {
			t.Errorf("cache control: %q", cc)
		}
		if res.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("missing nosniff")
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(res.Body.Bytes()))
		if err != nil {
			t.Fatalf("served picture does not decode: %s", err)
		}
		if cfg.Width != 256 || cfg.Height != 256 {
			t.Errorf("served picture is %dx%d, want 256x256", cfg.Width, cfg.Height)
		}

		etag := res.Header().Get("ETag")
		req := httpRequest(http.MethodGet, avatarPath)
		req.Header.Set("Authorization", "Bearer "+loginOnlyUser.Token)
		req.Header.Set("If-None-Match", etag)
		expectStatus(t, serve(req), http.StatusNotModified)

		expectStatus(t, call(t, http.MethodGet, avatarPath, nil, noScopeUser.Token), http.StatusForbidden)
		expectStatus(t, call(t, http.MethodGet, avatarPath, nil, ""), http.StatusUnauthorized)
	})

	t.Run("Rejects", func(t *testing.T) {
		svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`)
		res := avatarUpload(t, profileUser.Token, "avatar", svg)
		expectStatus(t, res, http.StatusBadRequest)
		assertErrorBody(t, res, "ErrAvatarInvalid")

		res = avatarUpload(t, profileUser.Token, "picture", testPng(t, 10))
		expectStatus(t, res, http.StatusBadRequest)
		assertErrorBody(t, res, "ErrAvatarInvalid")

		big := append(testPng(t, 10), make([]byte, 2<<20)...)
		res = avatarUpload(t, profileUser.Token, "avatar", big)
		expectStatus(t, res, http.StatusBadRequest)
		assertErrorBody(t, res, "ErrAvatarInvalid")

		res = call(t, http.MethodPost, "/api/self/avatar", map[string]string{"avatar": "x"}, profileUser.Token)
		expectStatus(t, res, http.StatusBadRequest)

		//login-only users have no self.edit
		expectStatus(t, avatarUpload(t, loginOnlyUser.Token, "avatar", testPng(t, 10)), http.StatusForbidden)
	})

	t.Run("Disabled", func(t *testing.T) {
		resetSetting(t, config.AllowUserAvatars.Key())
		_ = config.AllowUserAvatars.Set(false, false)

		res := avatarUpload(t, profileUser.Token, "avatar", testPng(t, 10))
		expectStatus(t, res, http.StatusForbidden)
		assertErrorBody(t, res, "ErrAvatarsDisabled")
		expectStatus(t, call(t, http.MethodGet, avatarPath, nil, adminUser.Token), http.StatusNotFound)

		res = call(t, http.MethodGet, "/api/self/profile", nil, profileUser.Token)
		if asObject(t, "$.avatar", expectObject(t, res)["avatar"])["source"] != "gravatar" {
			t.Errorf("disabled avatars must fall back to gravatar")
		}
	})

	t.Run("Delete", func(t *testing.T) {
		res := call(t, http.MethodDelete, "/api/self/avatar", nil, profileUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		assertShape(t, "$", body, avatarShape)
		if body["source"] != "gravatar" {
			t.Errorf("after delete: %v", body)
		}
		expectStatus(t, call(t, http.MethodGet, avatarPath, nil, adminUser.Token), http.StatusNotFound)
	})
}
