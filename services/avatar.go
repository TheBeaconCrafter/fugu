package services

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/webp"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	// AvatarMaxUploadBytes is the largest picture file accepted.
	AvatarMaxUploadBytes = 2 << 20
	// AvatarSize is the edge length pictures are scaled down to.
	AvatarSize = 256
	// avatarMaxPixels and avatarMaxEdge stop decompression bombs before the image is decoded.
	avatarMaxPixels   = 40_000_000
	avatarMaxEdge     = 12_000
	avatarJpegQuality = 88
)

const (
	avatarFormatPNG  = "png"
	avatarFormatJPEG = "jpeg"
	avatarFormatGIF  = "gif"
	avatarFormatWEBP = "webp"
)

// DetectAvatarFormat identifies a PNG, JPEG, GIF or WebP file by its magic bytes. Anything else, SVG
// included, is "" no matter what the file name or content type claims.
func DetectAvatarFormat(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return avatarFormatPNG
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return avatarFormatJPEG
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return avatarFormatGIF
	case len(data) >= 12 && bytes.Equal(data[0:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return avatarFormatWEBP
	}
	return ""
}

// ProcessAvatar validates an uploaded picture and re-encodes it: it is cropped to a centered square,
// scaled down to at most AvatarSize pixels and written as JPEG (opaque) or PNG (with transparency). The
// re-encoding drops metadata such as EXIF location data. Animated GIFs keep their first frame.
func ProcessAvatar(data []byte) (out []byte, contentType string, err error) {
	if len(data) == 0 {
		return nil, "", pufferpanel.ErrAvatarInvalid("empty file")
	}
	if len(data) > AvatarMaxUploadBytes {
		return nil, "", pufferpanel.ErrAvatarInvalid("larger than 2 MB")
	}

	var decodeConfig func([]byte) (image.Config, error)
	var decode func([]byte) (image.Image, error)
	switch DetectAvatarFormat(data) {
	case avatarFormatPNG:
		decodeConfig = func(b []byte) (image.Config, error) { return png.DecodeConfig(bytes.NewReader(b)) }
		decode = func(b []byte) (image.Image, error) { return png.Decode(bytes.NewReader(b)) }
	case avatarFormatJPEG:
		decodeConfig = func(b []byte) (image.Config, error) { return jpeg.DecodeConfig(bytes.NewReader(b)) }
		decode = func(b []byte) (image.Image, error) { return jpeg.Decode(bytes.NewReader(b)) }
	case avatarFormatGIF:
		decodeConfig = func(b []byte) (image.Config, error) { return gif.DecodeConfig(bytes.NewReader(b)) }
		decode = func(b []byte) (image.Image, error) { return gif.Decode(bytes.NewReader(b)) }
	case avatarFormatWEBP:
		decodeConfig = func(b []byte) (image.Config, error) { return webp.DecodeConfig(bytes.NewReader(b)) }
		decode = func(b []byte) (image.Image, error) { return webp.Decode(bytes.NewReader(b)) }
	default:
		return nil, "", pufferpanel.ErrAvatarInvalid("only PNG, JPEG, GIF and WebP pictures are supported")
	}

	cfg, err := decodeConfig(data)
	if err != nil {
		return nil, "", pufferpanel.ErrAvatarInvalid("corrupt picture")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > avatarMaxEdge || cfg.Height > avatarMaxEdge || cfg.Width*cfg.Height > avatarMaxPixels {
		return nil, "", pufferpanel.ErrAvatarInvalid("picture dimensions too large")
	}

	src, err := decode(data)
	if err != nil {
		return nil, "", pufferpanel.ErrAvatarInvalid("corrupt picture")
	}

	dst := squareAvatar(src)

	buf := &bytes.Buffer{}
	if isOpaque(dst) {
		err = jpeg.Encode(buf, dst, &jpeg.Options{Quality: avatarJpegQuality})
		contentType = "image/jpeg"
	} else {
		err = (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(buf, dst)
		contentType = "image/png"
	}
	if err != nil {
		return nil, "", err
	}
	return buf.Bytes(), contentType, nil
}

// squareAvatar crops the centered square of src and scales it to at most AvatarSize x AvatarSize.
func squareAvatar(src image.Image) *image.NRGBA {
	b := src.Bounds()
	side := b.Dx()
	if b.Dy() < side {
		side = b.Dy()
	}
	x0 := b.Min.X + (b.Dx()-side)/2
	y0 := b.Min.Y + (b.Dy()-side)/2
	crop := image.Rect(x0, y0, x0+side, y0+side)

	size := side
	if size > AvatarSize {
		size = AvatarSize
	}
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	if size == side {
		draw.Draw(dst, dst.Bounds(), src, crop.Min, draw.Src)
	} else {
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, crop, xdraw.Src, nil)
	}
	return dst
}

func isOpaque(img *image.NRGBA) bool {
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] != 0xFF {
			return false
		}
	}
	return true
}

// SaveAvatar stores a processed picture for the user, replacing an earlier one.
func (ps *Profile) SaveAvatar(userId uint, data []byte, contentType string) (*models.UserAvatar, error) {
	sum := sha256.Sum256(data)
	avatar := &models.UserAvatar{
		UserID:      userId,
		ContentType: contentType,
		Hash:        hex.EncodeToString(sum[:]),
		Data:        data,
		UpdatedAt:   time.Now(),
	}
	err := ps.DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"content_type", "hash", "data", "updated_at"}),
	}).Create(avatar).Error
	return avatar, err
}

// GetAvatar returns the stored picture of the user, or gorm.ErrRecordNotFound.
func (ps *Profile) GetAvatar(userId uint) (*models.UserAvatar, error) {
	avatar := &models.UserAvatar{}
	err := ps.DB.Where("user_id = ?", userId).First(avatar).Error
	return avatar, err
}

// DeleteAvatar removes the stored picture of the user, if any.
func (ps *Profile) DeleteAvatar(userId uint) error {
	return ps.DB.Where("user_id = ?", userId).Delete(&models.UserAvatar{}).Error
}

// avatarMeta loads the picture without its data, or nil when the user has none.
func (ps *Profile) avatarMeta(userId uint) (*models.UserAvatar, error) {
	avatar := &models.UserAvatar{}
	err := ps.DB.Select("user_id", "content_type", "hash", "updated_at").Where("user_id = ?", userId).First(avatar).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return avatar, err
}

// ReplaceAvatarAsAdmin stores a picture for another user (admin edit) and makes it the one shown: the picture the
// user uploaded in the web UI (user settings) and a choice of "initials" or "upload" are cleared, so the stored
// picture wins over Gravatar.
func (ps *Profile) ReplaceAvatarAsAdmin(userId uint, data []byte, contentType string) (*models.UserAvatar, error) {
	var avatar *models.UserAvatar
	err := ps.DB.Transaction(func(tx *gorm.DB) error {
		var err error
		avatar, err = (&Profile{DB: tx}).SaveAvatar(userId, data, contentType)
		if err != nil {
			return err
		}
		return deleteUserSettings(tx, userId, PrefKeyAvatar, PrefKeyAvatarSource)
	})
	return avatar, err
}

// RemoveAvatarAsAdmin removes every uploaded picture of another user (admin edit): the stored one and the one
// uploaded in the web UI. A choice of "upload" falls back to the default (Gravatar); "initials" stays.
func (ps *Profile) RemoveAvatarAsAdmin(userId uint) error {
	return ps.DB.Transaction(func(tx *gorm.DB) error {
		if err := (&Profile{DB: tx}).DeleteAvatar(userId); err != nil {
			return err
		}
		if err := deleteUserSettings(tx, userId, PrefKeyAvatar); err != nil {
			return err
		}
		//map conditions quote the column names, "key" is reserved in MySQL
		return tx.Where(map[string]interface{}{"user_id": userId, "key": PrefKeyAvatarSource, "value": AvatarSourceUpload}).
			Delete(&models.UserSetting{}).Error
	})
}

func deleteUserSettings(db *gorm.DB, userId uint, keys ...string) error {
	return db.Where(map[string]interface{}{"user_id": userId, "key": keys}).Delete(&models.UserSetting{}).Error
}
