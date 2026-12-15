package identity

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/color/palette"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testImage(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 128, A: 255})
		}
	}
	return img
}

func pngChunk(typ string, data []byte) []byte {
	out := &bytes.Buffer{}
	_ = binary.Write(out, binary.BigEndian, uint32(len(data)))
	out.WriteString(typ)
	out.Write(data)
	_ = binary.Write(out, binary.BigEndian, crc32.ChecksumIEEE(append([]byte(typ), data...)))
	return out.Bytes()
}

// testPng returns a PNG with a tEXt chunk after IHDR and HTML appended after IEND.
func testPng(t *testing.T, w, h int) []byte {
	buf := &bytes.Buffer{}
	require.NoError(t, png.Encode(buf, testImage(w, h)))
	data := buf.Bytes()
	const afterIHDR = 8 + 25
	out := append([]byte{}, data[:afterIHDR]...)
	out = append(out, pngChunk("tEXt", []byte("Comment\x00secret-metadata"))...)
	out = append(out, data[afterIHDR:]...)
	out = append(out, []byte("<html><script>alert(1)</script></html>")...)
	return out
}

// pngWithSize patches the IHDR of a small PNG to claim another size.
func pngWithSize(t *testing.T, w, h uint32) []byte {
	buf := &bytes.Buffer{}
	require.NoError(t, png.Encode(buf, testImage(2, 2)))
	data := buf.Bytes()
	ihdr := append([]byte{}, data[16:29]...)
	binary.BigEndian.PutUint32(ihdr[0:4], w)
	binary.BigEndian.PutUint32(ihdr[4:8], h)
	out := append([]byte{}, data[:8]...)
	out = append(out, pngChunk("IHDR", ihdr)...)
	return append(out, data[33:]...)
}

func testJpeg(t *testing.T, w, h int) []byte {
	buf := &bytes.Buffer{}
	require.NoError(t, jpeg.Encode(buf, testImage(w, h), nil))
	data := buf.Bytes()
	exif := append([]byte("Exif\x00\x00"), []byte("GPS secret-metadata")...)
	app1 := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(app1[2:4], uint16(len(exif)+2))
	out := append([]byte{}, data[:2]...)
	out = append(out, app1...)
	out = append(out, exif...)
	return append(out, data[2:]...)
}

// testGif returns a two frame looping GIF with a comment extension before the trailer.
func testGif(t *testing.T, w, h int) []byte {
	frame := func(c uint8) *image.Paletted {
		img := image.NewPaletted(image.Rect(0, 0, w, h), palette.Plan9)
		for i := range img.Pix {
			img.Pix[i] = c
		}
		return img
	}
	buf := &bytes.Buffer{}
	require.NoError(t, gif.EncodeAll(buf, &gif.GIF{
		Image:     []*image.Paletted{frame(1), frame(2)},
		Delay:     []int{10, 10},
		LoopCount: 0,
	}))
	data := buf.Bytes()
	comment := []byte{0x21, 0xFE, byte(len("secret-metadata"))}
	comment = append(comment, []byte("secret-metadata")...)
	comment = append(comment, 0x00)
	out := append([]byte{}, data[:len(data)-1]...)
	out = append(out, comment...)
	return append(out, 0x3B)
}

func webpChunk(fourcc string, payload []byte) []byte {
	out := &bytes.Buffer{}
	out.WriteString(fourcc)
	_ = binary.Write(out, binary.LittleEndian, uint32(len(payload)))
	out.Write(payload)
	if len(payload)%2 == 1 {
		out.WriteByte(0)
	}
	return out.Bytes()
}

func webpFile(chunks ...[]byte) []byte {
	body := bytes.Join(chunks, nil)
	out := &bytes.Buffer{}
	out.WriteString("RIFF")
	_ = binary.Write(out, binary.LittleEndian, uint32(len(body)+4))
	out.WriteString("WEBP")
	out.Write(body)
	return out.Bytes()
}

func vp8l(w, h int) []byte {
	bits := uint32(w-1) | uint32(h-1)<<14
	p := []byte{0x2F, 0, 0, 0, 0}
	binary.LittleEndian.PutUint32(p[1:], bits)
	return append(p, 0x01, 0x02, 0x03) //odd length, needs padding
}

func vp8x(flags byte, w, h int) []byte {
	p := make([]byte, 10)
	p[0] = flags
	cw, ch := w-1, h-1
	p[4], p[5], p[6] = byte(cw), byte(cw>>8), byte(cw>>16)
	p[7], p[8], p[9] = byte(ch), byte(ch>>8), byte(ch>>16)
	return p
}

func TestDetectImageType(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		want string
		ok   bool
	}{
		{name: "png", data: []byte("\x89PNG\r\n\x1a\nrest"), want: "png", ok: true},
		{name: "jpeg", data: []byte{0xFF, 0xD8, 0xFF, 0xE0}, want: "jpg", ok: true},
		{name: "gif87", data: []byte("GIF87a..."), want: "gif", ok: true},
		{name: "gif89", data: []byte("GIF89a..."), want: "gif", ok: true},
		{name: "webp", data: []byte("RIFF\x00\x00\x00\x00WEBPVP8 "), want: "webp", ok: true},
		{name: "riff but not webp", data: []byte("RIFF\x00\x00\x00\x00WAVEfmt "), ok: false},
		{name: "svg", data: []byte("<svg xmlns=\"http://www.w3.org/2000/svg\"></svg>"), ok: false},
		{name: "svg with xml prolog", data: []byte("<?xml version=\"1.0\"?><svg></svg>"), ok: false},
		{name: "html", data: []byte("<!DOCTYPE html><html></html>"), ok: false},
		{name: "empty", data: nil, ok: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := DetectImageType(tt.data)
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestSanitizeImage(t *testing.T) {
	tests := []struct {
		name    string
		kind    ImageKind
		data    []byte
		wantExt string
		wantErr error
		check   func(t *testing.T, out []byte)
	}{
		{
			name: "png is re-encoded without metadata or trailing data", kind: ImageBanner, data: testPng(t, 64, 32), wantExt: "png",
			check: func(t *testing.T, out []byte) {
				assert.NotContains(t, string(out), "secret-metadata")
				assert.NotContains(t, string(out), "<script>")
				img, err := png.Decode(bytes.NewReader(out))
				require.NoError(t, err)
				assert.Equal(t, image.Rect(0, 0, 64, 32), img.Bounds())
			},
		},
		{
			name: "jpeg is re-encoded without exif", kind: ImageIcon, data: testJpeg(t, 32, 32), wantExt: "jpg",
			check: func(t *testing.T, out []byte) {
				assert.NotContains(t, string(out), "secret-metadata")
				assert.NotContains(t, string(out), "Exif")
				_, err := jpeg.Decode(bytes.NewReader(out))
				assert.NoError(t, err)
			},
		},
		{
			name: "gif keeps animation and drops comments", kind: ImageIcon, data: testGif(t, 16, 16), wantExt: "gif",
			check: func(t *testing.T, out []byte) {
				assert.NotContains(t, string(out), "secret-metadata")
				g, err := gif.DecodeAll(bytes.NewReader(out))
				require.NoError(t, err)
				assert.Len(t, g.Image, 2)
				assert.Equal(t, 0, g.LoopCount)
			},
		},
		{
			name: "webp drops exif and clears its flag", kind: ImageBanner, wantExt: "webp",
			data: webpFile(webpChunk("VP8X", vp8x(0x08|0x04|0x10, 100, 50)), webpChunk("VP8L", vp8l(100, 50)), webpChunk("EXIF", []byte("secret-metadata"))),
			check: func(t *testing.T, out []byte) {
				assert.NotContains(t, string(out), "secret-metadata")
				assert.NotContains(t, string(out), "EXIF")
				assert.Equal(t, "RIFF", string(out[0:4]))
				assert.Equal(t, uint32(len(out)-8), binary.LittleEndian.Uint32(out[4:8]))
				assert.Equal(t, "VP8X", string(out[12:16]))
				assert.Equal(t, byte(0x10), out[20], "only the alpha flag may remain")
				assert.Contains(t, string(out), "VP8L")
			},
		},
		{
			name: "simple lossless webp", kind: ImageIcon, wantExt: "webp",
			data: webpFile(webpChunk("VP8L", vp8l(64, 64))),
		},
		{
			name: "webp too large for an icon", kind: ImageIcon, wantErr: ErrImageDimensions,
			data: webpFile(webpChunk("VP8L", vp8l(2000, 10))),
		},
		{
			name: "webp with truncated chunk", kind: ImageIcon, wantErr: ErrImageInvalid,
			data: func() []byte { d := webpFile(webpChunk("VP8L", vp8l(64, 64))); return d[:len(d)-4] }(),
		},
		{
			name: "webp with only metadata", kind: ImageIcon, wantErr: ErrImageInvalid,
			data: webpFile(webpChunk("VP8X", vp8x(0x08, 10, 10)), webpChunk("EXIF", []byte("x"))),
		},
		{
			name: "webp with unknown first chunk", kind: ImageIcon, wantErr: ErrImageInvalid,
			data: webpFile(webpChunk("JUNK", []byte("abcd"))),
		},
		{name: "svg is refused", kind: ImageIcon, data: []byte("<svg xmlns=\"http://www.w3.org/2000/svg\"><script>alert(1)</script></svg>"), wantErr: ErrImageType},
		{name: "text is refused", kind: ImageBanner, data: []byte("hello"), wantErr: ErrImageType},
		{name: "truncated png", kind: ImageBanner, data: testPng(t, 8, 8)[:40], wantErr: ErrImageInvalid},
		{name: "truncated gif", kind: ImageBanner, data: testGif(t, 8, 8)[:20], wantErr: ErrImageInvalid},
		{name: "png claiming huge dimensions", kind: ImageBanner, data: pngWithSize(t, 100000, 100000), wantErr: ErrImageDimensions},
		{name: "icon dimensions", kind: ImageIcon, data: pngWithSize(t, 1025, 10), wantErr: ErrImageDimensions},
		{name: "icon byte limit", kind: ImageIcon, data: append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 1<<20)...), wantErr: ErrImageTooLarge},
		{name: "banner byte limit", kind: ImageBanner, data: append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 5<<20)...), wantErr: ErrImageTooLarge},
		{name: "unknown kind", kind: ImageKind("avatar"), data: testPng(t, 8, 8), wantErr: ErrImageKindInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, ext, err := SanitizeImage(tt.kind, tt.data)
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantExt, ext)
			if tt.check != nil {
				tt.check(t, out)
			}
		})
	}
}

func TestSanitizeGifFrameBudget(t *testing.T) {
	//a GIF whose frames together exceed the pixel budget is refused before it is decoded
	w, h := 1024, 1024
	frames := maxGifPixels/(w*h) + 1
	g := &gif.GIF{}
	for i := 0; i < frames; i++ {
		g.Image = append(g.Image, image.NewPaletted(image.Rect(0, 0, w, h), palette.Plan9))
		g.Delay = append(g.Delay, 1)
	}
	buf := &bytes.Buffer{}
	require.NoError(t, gif.EncodeAll(buf, g))
	_, _, err := SanitizeImage(ImageBanner, buf.Bytes())
	assert.ErrorIs(t, err, ErrImageDimensions)
}

func TestParseImageKind(t *testing.T) {
	for _, tt := range []struct {
		in   string
		want ImageKind
		ok   bool
	}{
		{"banner", ImageBanner, true},
		{"icon", ImageIcon, true},
		{"avatar", "", false},
		{"", "", false},
	} {
		got, err := ParseImageKind(tt.in)
		assert.Equal(t, tt.want, got)
		assert.Equal(t, tt.ok, err == nil)
	}
}
