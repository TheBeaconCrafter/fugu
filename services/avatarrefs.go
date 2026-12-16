package services

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"image"
	"regexp"
	"strings"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
)

// User setting keys the web UI writes for the profile picture: the picture itself as a small data URL, and which
// picture to show ("auto" = Gravatar, "initials", "upload").
const (
	PrefKeyAvatar       = "fugu.avatar"
	PrefKeyAvatarSource = "fugu.avatarSource"

	AvatarSourceInitials = "initials"
)

var avatarDataUrlPattern = regexp.MustCompile(`^data:image/(png|jpeg|webp|gif);base64,([A-Za-z0-9+/]+=*)$`)

// maxAvatarSettingLength matches the size of the user settings value column, and maxAvatarSettingEdge
// stops small compressed images with huge dimensions (decompression bombs) from allocating hundreds of MB.
const (
	maxAvatarSettingLength = 4000
	maxAvatarSettingEdge   = 512
)

// DecodeAvatarDataUrl returns the image bytes of a picture the web UI stored in the user settings, or nil when the
// value is not a base64 data URL of a PNG, JPEG, GIF or WebP picture (checked by its magic bytes and dimensions,
// not the claimed type).
func DecodeAvatarDataUrl(value string) []byte {
	if len(value) > maxAvatarSettingLength {
		return nil
	}
	m := avatarDataUrlPattern.FindStringSubmatch(value)
	if m == nil {
		return nil
	}
	data, err := base64.StdEncoding.DecodeString(m[2])
	if err != nil || DetectAvatarFormat(data) == "" {
		return nil
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxAvatarSettingEdge || cfg.Height > maxAvatarSettingEdge {
		return nil
	}
	return data
}

func settingHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// gravatarListUrl is the Gravatar URL for user lists: d=404 makes a missing picture fail, so the client shows
// initials instead of a placeholder figure (like the web UI always did).
func gravatarListUrl(email string) string {
	return strings.TrimSuffix(GravatarUrl(email), "?d=mp") + "?d=404"
}

type avatarSettings struct {
	source  string
	picture string
}

func loadAvatarSettings(db *gorm.DB, ids []uint) (map[uint]*avatarSettings, error) {
	result := map[uint]*avatarSettings{}
	if len(ids) == 0 {
		return result, nil
	}
	var rows []*models.UserSetting
	//map conditions quote the column names, "key" is reserved in MySQL
	err := db.Where(map[string]interface{}{"user_id": ids, "key": []string{PrefKeyAvatar, PrefKeyAvatarSource}}).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		s := result[r.UserID]
		if s == nil {
			s = &avatarSettings{}
			result[r.UserID] = s
		}
		if r.Key == PrefKeyAvatar {
			s.picture = r.Value
		} else {
			s.source = r.Value
		}
	}
	return result, nil
}

// AvatarRefs returns which picture to show for each of the given users, with two queries no matter how many users
// there are. It follows what the user picked in their profile: a picture uploaded in the web UI (source
// "upload"), initials only, or (source "auto", the default) a picture uploaded through POST /api/self/avatar and
// else their Gravatar. emails maps user IDs to email addresses for the Gravatar URL; users missing from it get
// "initials" instead of "gravatar".
func AvatarRefs(db *gorm.DB, emails map[uint]string) (map[uint]*models.AvatarRef, error) {
	ids := make([]uint, 0, len(emails))
	for id := range emails {
		ids = append(ids, id)
	}
	result := make(map[uint]*models.AvatarRef, len(ids))
	if len(ids) == 0 {
		return result, nil
	}

	allowed := config.AllowUserAvatars.Value()
	settings, err := loadAvatarSettings(db, ids)
	if err != nil {
		return nil, err
	}
	uploads := map[uint]string{}
	if allowed {
		var rows []*models.UserAvatar
		if err = db.Select("user_id", "hash").Where("user_id IN ?", ids).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			uploads[r.UserID] = r.Hash
		}
	}

	for _, id := range ids {
		s := settings[id]
		if s == nil {
			s = &avatarSettings{}
		}
		switch {
		case s.source == AvatarSourceInitials:
			result[id] = &models.AvatarRef{Source: AvatarSourceInitials}
		case allowed && s.source == AvatarSourceUpload && DecodeAvatarDataUrl(s.picture) != nil:
			result[id] = &models.AvatarRef{Source: AvatarSourceUpload, Url: AvatarUrl(id, settingHash(s.picture))}
		case uploads[id] != "":
			result[id] = &models.AvatarRef{Source: AvatarSourceUpload, Url: AvatarUrl(id, uploads[id])}
		case strings.TrimSpace(emails[id]) != "":
			result[id] = &models.AvatarRef{Source: AvatarSourceGravatar, Url: gravatarListUrl(emails[id])}
		default:
			result[id] = &models.AvatarRef{Source: AvatarSourceInitials}
		}
	}
	return result, nil
}

// AvatarImage is a picture ready to serve.
type AvatarImage struct {
	ContentType string
	Hash        string
	Data        []byte
}

// ResolveAvatarImage returns the picture GET /api/users/{id}/avatar serves: the one uploaded in the web UI when
// the user picked it, else the one uploaded through POST /api/self/avatar. gorm.ErrRecordNotFound when there is
// none. Pictures from the user settings are re-encoded like uploads, so only clean PNG or JPEG data is served.
func ResolveAvatarImage(db *gorm.DB, userId uint) (*AvatarImage, error) {
	settings, err := loadAvatarSettings(db, []uint{userId})
	if err != nil {
		return nil, err
	}
	if s := settings[userId]; s != nil && s.source == AvatarSourceUpload {
		if data := DecodeAvatarDataUrl(s.picture); data != nil {
			if out, contentType, err := ProcessAvatar(data); err == nil {
				return &AvatarImage{ContentType: contentType, Hash: settingHash(s.picture), Data: out}, nil
			}
		}
	}

	avatar, err := (&Profile{DB: db}).GetAvatar(userId)
	if err != nil {
		return nil, err
	}
	return &AvatarImage{ContentType: avatar.ContentType, Hash: avatar.Hash, Data: avatar.Data}, nil
}
