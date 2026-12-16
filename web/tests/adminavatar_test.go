package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Fugu: admins change and remove other users' profile pictures (PUT/POST/DELETE /api/users/:id/avatar).

func avatarUpload(t *testing.T, method, url, token string, picture []byte) *httptest.ResponseRecorder {
	body := &bytes.Buffer{}
	w := multipart.NewWriter(body)
	part, err := w.CreateFormFile("avatar", "a.png")
	require.NoError(t, err)
	_, _ = part.Write(picture)
	require.NoError(t, w.Close())
	req, _ := http.NewRequest(method, url, body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	pufferpanel.Engine.ServeHTTP(rec, req)
	return rec
}

func testPng(t *testing.T, size int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for i := 0; i < size*size; i++ {
		img.Set(i%size, i/size, color.NRGBA{R: uint8(i), G: 90, B: 200, A: 255})
	}
	buf := &bytes.Buffer{}
	require.NoError(t, png.Encode(buf, img))
	return buf.Bytes()
}

func TestUserAdminAvatar(t *testing.T) {
	f := newTransferFixture(t)
	admin, err := createSessionAdmin()
	require.NoError(t, err)

	target := f.user("admpic-target", []*scopes.Scope{scopes.ScopeLogin}, nil)
	viewer := f.user("admpic-viewer", []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeUserInfoView}, nil)
	viewerToken := f.session(viewer)
	url := fmt.Sprintf("/api/users/%d/avatar", target.ID)

	t.Run("non-admin is forbidden", func(t *testing.T) {
		assert.Equal(t, http.StatusForbidden, avatarUpload(t, "POST", url, viewerToken, testPng(t, 8)).Code)
		assert.Equal(t, http.StatusForbidden, avatarUpload(t, "PUT", url, viewerToken, testPng(t, 8)).Code)
		assert.Equal(t, http.StatusForbidden, CallAPI("DELETE", url, nil, viewerToken).Code)
		//the target cannot use it on themselves either (they have /api/self/avatar)
		assert.Equal(t, http.StatusForbidden, CallAPI("DELETE", url, nil, f.session(target)).Code)
	})

	t.Run("admin replaces the web UI picture", func(t *testing.T) {
		//the user picked a picture in the web UI before
		require.NoError(t, f.db.Create(&models.UserSetting{UserID: target.ID, Key: services.PrefKeyAvatar, Value: tinyPngDataUrl(t)}).Error)
		require.NoError(t, f.db.Create(&models.UserSetting{UserID: target.ID, Key: services.PrefKeyAvatarSource, Value: "upload"}).Error)

		res := avatarUpload(t, "PUT", url, admin, testPng(t, 32))
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		info := models.AvatarInfo{}
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &info))
		assert.Equal(t, "upload", info.Source)
		assert.Contains(t, info.Url, url)

		stored, err := (&services.Profile{DB: f.db}).GetAvatar(target.ID)
		require.NoError(t, err)
		img := CallAPI("GET", url, nil, admin)
		require.Equal(t, http.StatusOK, img.Code)
		assert.Equal(t, `"`+stored.Hash+`"`, img.Header().Get("ETag"), "the admin's picture is served, not the old one")

		var n int64
		f.db.Model(&models.UserSetting{}).Where(map[string]interface{}{"user_id": target.ID, "key": []string{services.PrefKeyAvatar, services.PrefKeyAvatarSource}}).Count(&n)
		assert.Zero(t, n)
	})

	t.Run("POST works too and invalid pictures are refused", func(t *testing.T) {
		assert.Equal(t, http.StatusOK, avatarUpload(t, "POST", url, admin, testPng(t, 16)).Code)
		assert.Equal(t, http.StatusBadRequest, avatarUpload(t, "POST", url, admin, []byte("not a picture")).Code)
		big := make([]byte, services.AvatarMaxUploadBytes+10)
		assert.Equal(t, http.StatusBadRequest, avatarUpload(t, "POST", url, admin, big).Code)
	})

	t.Run("admin removes the picture", func(t *testing.T) {
		res := CallAPI("DELETE", url, nil, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		info := models.AvatarInfo{}
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &info))
		assert.Equal(t, "gravatar", info.Source)
		assert.Equal(t, http.StatusNotFound, CallAPI("GET", url, nil, admin).Code)
	})

	t.Run("removing keeps a choice of initials", func(t *testing.T) {
		require.NoError(t, f.db.Create(&models.UserSetting{UserID: target.ID, Key: services.PrefKeyAvatarSource, Value: "initials"}).Error)
		require.Equal(t, http.StatusOK, CallAPI("DELETE", url, nil, admin).Code)
		var s models.UserSetting
		require.NoError(t, f.db.Where(map[string]interface{}{"user_id": target.ID, "key": services.PrefKeyAvatarSource}).First(&s).Error)
		assert.Equal(t, "initials", s.Value)
	})

	t.Run("audit log records the changes", func(t *testing.T) {
		var n int64
		f.db.Model(&models.AuditLog{}).Where("action IN ? AND target_id = ?", []string{"user.avatar.change", "user.avatar.remove"}, fmt.Sprint(target.ID)).Count(&n)
		assert.GreaterOrEqual(t, n, int64(3))
	})

	t.Run("unknown user", func(t *testing.T) {
		assert.Equal(t, http.StatusNotFound, CallAPI("DELETE", "/api/users/999999/avatar", nil, admin).Code)
	})

	t.Run("non-admin editor cannot touch an admin", func(t *testing.T) {
		editor := f.user("admpic-editor", []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeUserInfoEdit, scopes.ScopeUserInfoView}, nil)
		other := f.user("admpic-admin", []*scopes.Scope{scopes.ScopeAdmin}, nil)
		res := CallAPI("DELETE", fmt.Sprintf("/api/users/%d/avatar", other.ID), nil, f.session(editor))
		assert.Equal(t, http.StatusForbidden, res.Code, res.Body.String())
		res = avatarUpload(t, "POST", fmt.Sprintf("/api/users/%d/avatar", target.ID), f.session(editor), testPng(t, 8))
		assert.Equal(t, http.StatusOK, res.Code, res.Body.String())
	})
}
