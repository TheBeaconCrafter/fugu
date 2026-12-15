package tests

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Fugu: user lists carry which profile picture to show, so the UI needs no extra request per user.

func tinyPngDataUrl(t *testing.T) string {
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for i := 0; i < 16; i++ {
		img.Set(i%4, i/4, color.NRGBA{R: 200, G: uint8(i * 10), B: 50, A: 255})
	}
	buf := &bytes.Buffer{}
	require.NoError(t, png.Encode(buf, img))
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestUserListAvatars(t *testing.T) {
	f := newTransferFixture(t)
	admin, err := createSessionAdmin()
	require.NoError(t, err)

	pictured := f.user("avatar-pictured", nil, nil)
	initials := f.user("avatar-initials", nil, nil)
	plain := f.user("avatar-plain", nil, nil)
	for _, s := range []*models.UserSetting{
		{UserID: pictured.ID, Key: services.PrefKeyAvatar, Value: tinyPngDataUrl(t)},
		{UserID: pictured.ID, Key: services.PrefKeyAvatarSource, Value: "upload"},
		{UserID: initials.ID, Key: services.PrefKeyAvatarSource, Value: "initials"},
	} {
		require.NoError(t, f.db.Create(s).Error)
	}

	res := CallAPI("GET", "/api/users/details?q=avatar-&limit=100", nil, admin)
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	list := &models.UserDetailSearchResponse{}
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), list))
	byName := map[string]*models.UserDetailView{}
	for _, u := range list.Users {
		byName[u.Username] = u
	}
	require.Len(t, byName, 3)

	require.NotNil(t, byName["avatar-pictured"].Avatar)
	assert.Equal(t, "upload", byName["avatar-pictured"].Avatar.Source)
	assert.Regexp(t, fmt.Sprintf(`^/api/users/%d/avatar\?v=[0-9a-f]{16}$`, pictured.ID), byName["avatar-pictured"].Avatar.Url)
	assert.Equal(t, "initials", byName["avatar-initials"].Avatar.Source)
	assert.Empty(t, byName["avatar-initials"].Avatar.Url)
	assert.Equal(t, "gravatar", byName["avatar-plain"].Avatar.Source)
	assert.Contains(t, byName["avatar-plain"].Avatar.Url, "d=404")

	//the URL serves the picture, re-encoded, with cache headers
	img := CallAPI("GET", byName["avatar-pictured"].Avatar.Url, nil, admin)
	require.Equal(t, http.StatusOK, img.Code)
	assert.Equal(t, "image/jpeg", img.Header().Get("Content-Type"))
	assert.Contains(t, img.Header().Get("Cache-Control"), "max-age")
	etag := img.Header().Get("ETag")
	require.NotEmpty(t, etag)

	//the detail view of one user has it too
	res = CallAPI("GET", fmt.Sprintf("/api/users/%d/details", pictured.ID), nil, admin)
	require.Equal(t, http.StatusOK, res.Code)
	one := &models.UserDetailView{}
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), one))
	assert.Equal(t, byName["avatar-pictured"].Avatar, one.Avatar)

	//users without a picture still answer 404
	assert.Equal(t, http.StatusNotFound, CallAPI("GET", fmt.Sprintf("/api/users/%d/avatar", plain.ID), nil, admin).Code)

	//audit entries carry the actor's picture (the delete records one)
	require.Equal(t, http.StatusNoContent, CallAPI("DELETE", fmt.Sprintf("/api/users/%d", plain.ID), nil, admin).Code)
	res = CallAPI("GET", fmt.Sprintf("/api/audit?actor=%d&limit=1", loginAdminUser.ID), nil, admin)
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	var audit struct {
		Entries []*models.AuditLogView `json:"entries"`
	}
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &audit))
	if assert.NotEmpty(t, audit.Entries) {
		require.NotNil(t, audit.Entries[0].ActorAvatar)
		assert.Equal(t, "gravatar", audit.Entries[0].ActorAvatar.Source)
	}
}
