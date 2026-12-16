package services

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func pngDataUrl(t *testing.T) string {
	buf := &bytes.Buffer{}
	require.NoError(t, png.Encode(buf, testImage(6, 4, 128)))
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestDecodeAvatarDataUrl(t *testing.T) {
	valid := pngDataUrl(t)
	assert.NotNil(t, DecodeAvatarDataUrl(valid))
	assert.NotNil(t, DecodeAvatarDataUrl("data:image/webp;base64,"+tinyWebp))

	svg := base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`))
	for name, value := range map[string]string{
		"empty":           "",
		"svg type":        "data:image/svg+xml;base64," + svg,
		"svg claimed png": "data:image/png;base64," + svg,
		"not base64":      "data:image/png;base64,***",
		"url":             "https://example.com/a.png",
		"too long":        "data:image/png;base64," + strings.Repeat("A", 4000),
	} {
		assert.Nil(t, DecodeAvatarDataUrl(value), name)
	}

	// Small compressed PNG claiming huge dimensions (decompression bomb) must be rejected
	bombBuf := &bytes.Buffer{}
	require.NoError(t, png.Encode(bombBuf, testImage(1024, 1024, 255)))
	bombURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(bombBuf.Bytes())
	assert.Nil(t, DecodeAvatarDataUrl(bombURL), "oversized dimension PNG must be rejected")

	// ValidateUserSetting enforces PrefKeyAvatar validation
	_, err := ValidateUserSetting(PrefKeyAvatar, bombURL)
	assert.Error(t, err)
	_, err = ValidateUserSetting(PrefKeyAvatar, "data:image/svg+xml;base64,"+svg)
	assert.Error(t, err)
	got, err := ValidateUserSetting(PrefKeyAvatar, valid)
	assert.NoError(t, err)
	assert.Equal(t, valid, got)
	got, err = ValidateUserSetting(PrefKeyAvatar, "")
	assert.NoError(t, err)
	assert.Equal(t, "", got)
}

func setSetting(t *testing.T, db *gorm.DB, userId uint, key, value string) {
	require.NoError(t, db.Create(&models.UserSetting{UserID: userId, Key: key, Value: value}).Error)
}

func TestAvatarRefs(t *testing.T) {
	t.Cleanup(func() { _ = config.AllowUserAvatars.Set(true, false) })
	_ = config.AllowUserAvatars.Set(true, false)
	db, first := newProfileDb(t)

	mk := func(name string) *models.User {
		u := &models.User{Username: name, Email: name + "@example.com", HashedPassword: "x"}
		require.NoError(t, db.Create(u).Error)
		return u
	}
	webUpload, initials, apiUpload, bothPickedAuto := mk("webupload"), mk("initials"), mk("apiupload"), mk("autopick")
	setSetting(t, db, webUpload.ID, PrefKeyAvatar, pngDataUrl(t))
	setSetting(t, db, webUpload.ID, PrefKeyAvatarSource, "upload")
	setSetting(t, db, initials.ID, PrefKeyAvatarSource, "initials")
	ps := &Profile{DB: db}
	_, err := ps.SaveAvatar(apiUpload.ID, []byte("png-bytes"), "image/png")
	require.NoError(t, err)
	//a stored picture is ignored while "auto" (Gravatar) is picked in the web UI
	setSetting(t, db, bothPickedAuto.ID, PrefKeyAvatar, pngDataUrl(t))
	setSetting(t, db, bothPickedAuto.ID, PrefKeyAvatarSource, "auto")

	emails := map[uint]string{first.ID: first.Email, webUpload.ID: webUpload.Email, initials.ID: initials.Email,
		apiUpload.ID: apiUpload.Email, bothPickedAuto.ID: bothPickedAuto.Email, 999: ""}
	refs, err := AvatarRefs(db, emails)
	require.NoError(t, err)

	assert.Equal(t, AvatarSourceGravatar, refs[first.ID].Source)
	assert.Equal(t, strings.TrimSuffix(GravatarUrl(first.Email), "?d=mp")+"?d=404", refs[first.ID].Url)
	assert.Equal(t, AvatarSourceUpload, refs[webUpload.ID].Source)
	assert.Regexp(t, `^/api/users/\d+/avatar\?v=[0-9a-f]{16}$`, refs[webUpload.ID].Url)
	assert.Equal(t, &models.AvatarRef{Source: AvatarSourceInitials}, refs[initials.ID])
	assert.Equal(t, AvatarSourceUpload, refs[apiUpload.ID].Source)
	assert.Equal(t, AvatarSourceGravatar, refs[bothPickedAuto.ID].Source)
	assert.Equal(t, AvatarSourceInitials, refs[999].Source, "no email, no Gravatar")

	img, err := ResolveAvatarImage(db, webUpload.ID)
	require.NoError(t, err)
	assert.Equal(t, "image/png", img.ContentType, "the picture has transparency")
	assert.Equal(t, PNGHeader, string(img.Data[:8]))
	assert.Contains(t, refs[webUpload.ID].Url, img.Hash[:16])

	img, err = ResolveAvatarImage(db, apiUpload.ID)
	require.NoError(t, err)
	assert.Equal(t, []byte("png-bytes"), img.Data)

	_, err = ResolveAvatarImage(db, initials.ID)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)

	_ = config.AllowUserAvatars.Set(false, false)
	refs, err = AvatarRefs(db, emails)
	require.NoError(t, err)
	assert.Equal(t, AvatarSourceGravatar, refs[webUpload.ID].Source, "disabled pictures fall back to Gravatar")
	assert.Equal(t, AvatarSourceGravatar, refs[apiUpload.ID].Source)
}

const PNGHeader = "\x89PNG\r\n\x1a\n"
