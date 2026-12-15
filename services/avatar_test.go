package services

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tinyWebp is a 3x2 lossless WebP picture.
const tinyWebp = "UklGRh4AAABXRUJQVlA4TBEAAAAvAkAAAAdQ5CrUo/+BiOh/AAA="

func testImage(w, h int, alpha uint8) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 100, A: alpha})
		}
	}
	return img
}

func encodePng(t *testing.T, img image.Image) []byte {
	buf := &bytes.Buffer{}
	require.NoError(t, png.Encode(buf, img))
	return buf.Bytes()
}

func encodeJpeg(t *testing.T, img image.Image) []byte {
	buf := &bytes.Buffer{}
	require.NoError(t, jpeg.Encode(buf, img, nil))
	return buf.Bytes()
}

func encodeGif(t *testing.T, img image.Image) []byte {
	buf := &bytes.Buffer{}
	require.NoError(t, gif.Encode(buf, img, nil))
	return buf.Bytes()
}

func TestDetectAvatarFormat(t *testing.T) {
	webp, err := base64.StdEncoding.DecodeString(tinyWebp)
	require.NoError(t, err)

	tests := []struct {
		name string
		data []byte
		want string
	}{
		{"png", encodePng(t, testImage(2, 2, 255)), "png"},
		{"jpeg", encodeJpeg(t, testImage(2, 2, 255)), "jpeg"},
		{"gif", encodeGif(t, testImage(2, 2, 255)), "gif"},
		{"webp", webp, "webp"},
		{"svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), ""},
		{"svg with xml prolog", []byte(`<?xml version="1.0"?><svg/>`), ""},
		{"html", []byte("<html>"), ""},
		{"riff but not webp", []byte("RIFF\x00\x00\x00\x00WAVEfmt "), ""},
		{"empty", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, DetectAvatarFormat(tt.data))
		})
	}
}

func TestProcessAvatar(t *testing.T) {
	webp, err := base64.StdEncoding.DecodeString(tinyWebp)
	require.NoError(t, err)

	tests := []struct {
		name     string
		data     []byte
		wantType string
		wantSize int
		wantErr  bool
	}{
		{name: "large opaque png is cropped and scaled to jpeg", data: encodePng(t, testImage(600, 400, 255)), wantType: "image/jpeg", wantSize: AvatarSize},
		{name: "transparent png stays png", data: encodePng(t, testImage(300, 300, 128)), wantType: "image/png", wantSize: AvatarSize},
		{name: "small picture is not upscaled", data: encodeJpeg(t, testImage(40, 60, 255)), wantType: "image/jpeg", wantSize: 40},
		{name: "gif", data: encodeGif(t, testImage(100, 100, 255)), wantType: "image/jpeg", wantSize: 100},
		{name: "webp", data: webp, wantType: "image/jpeg", wantSize: 2},
		{name: "svg is rejected", data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), wantErr: true},
		{name: "empty", data: nil, wantErr: true},
		{name: "truncated png", data: encodePng(t, testImage(50, 50, 255))[:40], wantErr: true},
		{name: "png magic with garbage", data: append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, 100)...), wantErr: true},
		{name: "too large file", data: append(encodePng(t, testImage(2, 2, 255)), make([]byte, AvatarMaxUploadBytes)...), wantErr: true},
		{name: "decompression bomb", data: pngHeaderOnly(t, 20000, 20000), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, contentType, err := ProcessAvatar(tt.data)
			if tt.wantErr {
				require.Error(t, err)
				assert.Equal(t, "ErrAvatarInvalid", pufferpanel.FromError(err).Code)
				return
			}
			require.NoError(t, err)
			if tt.wantType != "" {
				assert.Equal(t, tt.wantType, contentType)
			}
			cfg, format, err := image.DecodeConfig(bytes.NewReader(out))
			require.NoError(t, err)
			assert.Equal(t, contentType, "image/"+format)
			assert.Equal(t, tt.wantSize, cfg.Width)
			assert.Equal(t, tt.wantSize, cfg.Height)
		})
	}
}

// pngHeaderOnly builds a PNG that claims huge dimensions; decoding the config must be enough to reject it.
func pngHeaderOnly(t *testing.T, w, h int) []byte {
	full := encodePng(t, testImage(1, 1, 255))
	//IHDR data starts after the 8 byte signature, 4 byte length and 4 byte type
	data := append([]byte{}, full...)
	data[16], data[17], data[18], data[19] = byte(w>>24), byte(w>>16), byte(w>>8), byte(w)
	data[20], data[21], data[22], data[23] = byte(h>>24), byte(h>>16), byte(h>>8), byte(h)
	//fix the IHDR checksum so only the dimensions are wrong
	binary.BigEndian.PutUint32(data[29:33], crc32.ChecksumIEEE(data[12:29]))
	return data
}

func TestSquareAvatarKeepsCenter(t *testing.T) {
	//left third red, middle third green, right third blue: the crop must be green only
	img := image.NewNRGBA(image.Rect(0, 0, 300, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 300; x++ {
			c := color.NRGBA{R: 255, A: 255}
			if x >= 100 && x < 200 {
				c = color.NRGBA{G: 255, A: 255}
			} else if x >= 200 {
				c = color.NRGBA{B: 255, A: 255}
			}
			img.Set(x, y, c)
		}
	}
	out := squareAvatar(img)
	assert.Equal(t, 100, out.Bounds().Dx())
	for _, p := range []image.Point{{0, 0}, {99, 99}, {50, 50}} {
		assert.Equal(t, color.NRGBA{G: 255, A: 255}, out.NRGBAAt(p.X, p.Y))
	}
}

func TestAvatarStorage(t *testing.T) {
	db, user := newProfileDb(t)
	ps := &Profile{DB: db}

	_, err := ps.GetAvatar(user.ID)
	require.Error(t, err)
	meta, err := ps.avatarMeta(user.ID)
	require.NoError(t, err)
	assert.Nil(t, meta)

	first, err := ps.SaveAvatar(user.ID, []byte("one"), "image/png")
	require.NoError(t, err)
	second, err := ps.SaveAvatar(user.ID, []byte("two"), "image/jpeg")
	require.NoError(t, err)
	assert.NotEqual(t, first.Hash, second.Hash)

	stored, err := ps.GetAvatar(user.ID)
	require.NoError(t, err)
	assert.Equal(t, []byte("two"), stored.Data)
	assert.Equal(t, "image/jpeg", stored.ContentType)

	meta, err = ps.avatarMeta(user.ID)
	require.NoError(t, err)
	assert.Equal(t, second.Hash, meta.Hash)
	assert.Empty(t, meta.Data, "metadata must not load the picture")

	var count int64
	require.NoError(t, db.Model(stored).Count(&count).Error)
	assert.Equal(t, int64(1), count)

	require.NoError(t, ps.DeleteAvatar(user.ID))
	_, err = ps.GetAvatar(user.ID)
	require.Error(t, err)
	require.NoError(t, ps.DeleteAvatar(user.ID), "deleting twice is fine")
}
