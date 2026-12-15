package identity

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"

	"github.com/pufferpanel/pufferpanel/v3"
)

// ImageKind is the slot an uploaded image is stored in.
type ImageKind string

const (
	ImageBanner ImageKind = "banner"
	ImageIcon   ImageKind = "icon"
)

// ImageLimits bound what an upload may contain.
type ImageLimits struct {
	MaxBytes  int64
	MaxWidth  int
	MaxHeight int
}

var imageLimits = map[ImageKind]ImageLimits{
	ImageBanner: {MaxBytes: 5 << 20, MaxWidth: 4096, MaxHeight: 4096},
	ImageIcon:   {MaxBytes: 1 << 20, MaxWidth: 1024, MaxHeight: 1024},
}

// maxGifPixels bounds the decoded size of all frames of an animated GIF
// together (frames are paletted, one byte per pixel).
const maxGifPixels = 64 << 20

var (
	ErrImageKindInvalid  = pufferpanel.CreateError("image kind must be banner or icon", "ErrImageKindInvalid")
	ErrImageTooLarge     = pufferpanel.CreateError("image is too large", "ErrImageTooLarge")
	ErrImageType         = pufferpanel.CreateError("image must be a png, jpeg, webp or gif file", "ErrImageType")
	ErrImageInvalid      = pufferpanel.CreateError("image could not be read", "ErrImageInvalid")
	ErrImageDimensions   = pufferpanel.CreateError("image dimensions are too large", "ErrImageDimensions")
	ErrImageMissingField = pufferpanel.CreateError("multipart field \"file\" is required", "ErrImageMissingField")
)

// ParseImageKind validates the kind given in a URL.
func ParseImageKind(s string) (ImageKind, error) {
	switch ImageKind(s) {
	case ImageBanner, ImageIcon:
		return ImageKind(s), nil
	}
	return "", ErrImageKindInvalid
}

// Limits returns the upload limits of the kind.
func (k ImageKind) Limits() ImageLimits {
	return imageLimits[k]
}

// ContentTypes maps the stored file extensions to their content type. Only
// these are ever served; SVG and anything else are never accepted.
var ContentTypes = map[string]string{
	"png":  "image/png",
	"jpg":  "image/jpeg",
	"gif":  "image/gif",
	"webp": "image/webp",
}

// DetectImageType looks at the magic bytes only, never at a file name or a
// client supplied content type. It returns the file extension to store with.
func DetectImageType(data []byte) (string, bool) {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "png", true
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return "jpg", true
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return "gif", true
	case len(data) >= 12 && bytes.Equal(data[0:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return "webp", true
	}
	return "", false
}

// SanitizeImage validates an uploaded image and returns a cleaned copy:
// PNG and JPEG are decoded and re-encoded (drops every metadata chunk and
// anything appended to the file), GIF and WebP are parsed block by block
// and rebuilt from the image blocks only (keeps animation, drops comments,
// EXIF, XMP and ICC data). The returned extension is the stored format.
func SanitizeImage(kind ImageKind, data []byte) ([]byte, string, error) {
	limits, ok := imageLimits[kind]
	if !ok {
		return nil, "", ErrImageKindInvalid
	}
	if int64(len(data)) > limits.MaxBytes {
		return nil, "", ErrImageTooLarge
	}
	ext, ok := DetectImageType(data)
	if !ok {
		return nil, "", ErrImageType
	}

	checkSize := func(w, h int) error {
		if w <= 0 || h <= 0 {
			return ErrImageInvalid
		}
		if w > limits.MaxWidth || h > limits.MaxHeight {
			return ErrImageDimensions
		}
		return nil
	}

	var out []byte
	var err error
	switch ext {
	case "png":
		out, err = reencode(data, checkSize, func(buf *bytes.Buffer, img image.Image) error {
			return (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(buf, img)
		}, png.DecodeConfig, png.Decode)
	case "jpg":
		out, err = reencode(data, checkSize, func(buf *bytes.Buffer, img image.Image) error {
			return jpeg.Encode(buf, img, &jpeg.Options{Quality: 90})
		}, jpeg.DecodeConfig, jpeg.Decode)
	case "gif":
		out, err = sanitizeGif(data, checkSize)
	case "webp":
		out, err = sanitizeWebp(data, checkSize)
	}
	if err != nil {
		return nil, "", err
	}
	return out, ext, nil
}

func reencode(data []byte, checkSize func(w, h int) error, encode func(*bytes.Buffer, image.Image) error,
	decodeConfig func(r io.Reader) (image.Config, error), decode func(r io.Reader) (image.Image, error)) ([]byte, error) {
	cfg, err := decodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, ErrImageInvalid
	}
	if err = checkSize(cfg.Width, cfg.Height); err != nil {
		return nil, err
	}
	img, err := decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrImageInvalid
	}
	buf := &bytes.Buffer{}
	if err = encode(buf, img); err != nil {
		return nil, ErrImageInvalid
	}
	return buf.Bytes(), nil
}

// sanitizeGif walks the GIF block structure, keeps the header, the color
// tables, graphic control extensions, the NETSCAPE looping extension and the
// image data, and drops comments, plain text and other application
// extensions (e.g. XMP). The frame count and sizes are checked before the
// result is decoded completely, which guards against decompression bombs.
func sanitizeGif(data []byte, checkSize func(w, h int) error) ([]byte, error) {
	r := &byteReader{data: data}
	out := &bytes.Buffer{}

	header, ok := r.take(13)
	if !ok {
		return nil, ErrImageInvalid
	}
	width := int(binary.LittleEndian.Uint16(header[6:8]))
	height := int(binary.LittleEndian.Uint16(header[8:10]))
	if err := checkSize(width, height); err != nil {
		return nil, err
	}
	out.Write(header)
	if flags := header[10]; flags&0x80 != 0 {
		table, ok := r.take(3 * (1 << ((flags & 0x07) + 1)))
		if !ok {
			return nil, ErrImageInvalid
		}
		out.Write(table)
	}

	frames := 0
	pixels := 0
	for {
		b, ok := r.byte()
		if !ok {
			return nil, ErrImageInvalid
		}
		switch b {
		case 0x3B: //trailer
			out.WriteByte(b)
			if frames == 0 {
				return nil, ErrImageInvalid
			}
			if _, err := gif.DecodeAll(bytes.NewReader(out.Bytes())); err != nil {
				return nil, ErrImageInvalid
			}
			return out.Bytes(), nil
		case 0x21: //extension
			label, ok := r.byte()
			if !ok {
				return nil, ErrImageInvalid
			}
			start := r.pos
			keep := label == 0xF9
			if label == 0xFF {
				//application extension, keep only NETSCAPE2.0 / ANIMEXTS1.0 (looping)
				if size, ok := r.peek(); ok && size == 11 && r.pos+12 <= len(data) {
					app := string(data[r.pos+1 : r.pos+12])
					keep = app == "NETSCAPE2.0" || app == "ANIMEXTS1.0"
				}
			}
			if !r.skipSubBlocks() {
				return nil, ErrImageInvalid
			}
			if keep {
				out.WriteByte(0x21)
				out.WriteByte(label)
				out.Write(data[start:r.pos])
			}
		case 0x2C: //image descriptor
			desc, ok := r.take(9)
			if !ok {
				return nil, ErrImageInvalid
			}
			fw := int(binary.LittleEndian.Uint16(desc[4:6]))
			fh := int(binary.LittleEndian.Uint16(desc[6:8]))
			if fw > width || fh > height {
				return nil, ErrImageDimensions
			}
			frames++
			pixels += width * height
			if pixels > maxGifPixels {
				return nil, ErrImageDimensions
			}
			out.WriteByte(b)
			out.Write(desc)
			if flags := desc[8]; flags&0x80 != 0 {
				table, ok := r.take(3 * (1 << ((flags & 0x07) + 1)))
				if !ok {
					return nil, ErrImageInvalid
				}
				out.Write(table)
			}
			start := r.pos
			if _, ok = r.byte(); !ok { //LZW minimum code size
				return nil, ErrImageInvalid
			}
			if !r.skipSubBlocks() {
				return nil, ErrImageInvalid
			}
			out.Write(data[start:r.pos])
		default:
			return nil, ErrImageInvalid
		}
	}
}

// webpKeepChunks are the chunks needed to render a (possibly animated or
// transparent) WebP. EXIF, XMP, ICCP and unknown chunks are dropped.
var webpKeepChunks = map[string]bool{
	"VP8 ": true, "VP8L": true, "VP8X": true, "ALPH": true, "ANIM": true, "ANMF": true,
}

// sanitizeWebp validates the RIFF container of a WebP file, checks the canvas
// size, and rebuilds the file from its image chunks only. Go has no WebP
// decoder in the standard library, so the bitstreams themselves are passed
// through; they are served with an image/webp content type and nosniff, so
// a browser only ever hands them to its image decoder.
func sanitizeWebp(data []byte, checkSize func(w, h int) error) ([]byte, error) {
	if len(data) < 12 {
		return nil, ErrImageInvalid
	}
	riffSize := int(binary.LittleEndian.Uint32(data[4:8]))
	if riffSize < 4 || riffSize+8 > len(data) {
		return nil, ErrImageInvalid
	}
	body := data[12 : 8+riffSize]

	type chunk struct {
		fourcc  string
		payload []byte
	}
	var chunks []chunk
	for pos := 0; pos < len(body); {
		if pos+8 > len(body) {
			return nil, ErrImageInvalid
		}
		fourcc := string(body[pos : pos+4])
		size := int(binary.LittleEndian.Uint32(body[pos+4 : pos+8]))
		if size < 0 || pos+8+size > len(body) {
			return nil, ErrImageInvalid
		}
		chunks = append(chunks, chunk{fourcc: fourcc, payload: body[pos+8 : pos+8+size]})
		pos += 8 + size + size%2
	}
	if len(chunks) == 0 {
		return nil, ErrImageInvalid
	}

	var width, height int
	first := chunks[0]
	switch first.fourcc {
	case "VP8X":
		if len(first.payload) < 10 {
			return nil, ErrImageInvalid
		}
		width = 1 + int(uint32(first.payload[4])|uint32(first.payload[5])<<8|uint32(first.payload[6])<<16)
		height = 1 + int(uint32(first.payload[7])|uint32(first.payload[8])<<8|uint32(first.payload[9])<<16)
	case "VP8 ":
		p := first.payload
		if len(p) < 10 || p[3] != 0x9D || p[4] != 0x01 || p[5] != 0x2A {
			return nil, ErrImageInvalid
		}
		width = int(binary.LittleEndian.Uint16(p[6:8]) & 0x3FFF)
		height = int(binary.LittleEndian.Uint16(p[8:10]) & 0x3FFF)
	case "VP8L":
		p := first.payload
		if len(p) < 5 || p[0] != 0x2F {
			return nil, ErrImageInvalid
		}
		bits := binary.LittleEndian.Uint32(p[1:5])
		width = int(bits&0x3FFF) + 1
		height = int((bits>>14)&0x3FFF) + 1
	default:
		return nil, ErrImageInvalid
	}
	if err := checkSize(width, height); err != nil {
		return nil, err
	}

	out := &bytes.Buffer{}
	out.WriteString("RIFF\x00\x00\x00\x00WEBP")
	hasImage := false
	for i, c := range chunks {
		if !webpKeepChunks[c.fourcc] {
			continue
		}
		if c.fourcc == "VP8X" && i != 0 {
			return nil, ErrImageInvalid
		}
		payload := c.payload
		if c.fourcc == "VP8X" {
			//clear the ICC (0x20), EXIF (0x08) and XMP (0x04) flags since those chunks are dropped
			payload = append([]byte{}, payload...)
			payload[0] &^= 0x20 | 0x08 | 0x04
		} else if c.fourcc != "ALPH" && c.fourcc != "ANIM" {
			hasImage = true
		}
		out.WriteString(c.fourcc)
		_ = binary.Write(out, binary.LittleEndian, uint32(len(payload)))
		out.Write(payload)
		if len(payload)%2 == 1 {
			out.WriteByte(0)
		}
	}
	if !hasImage {
		return nil, ErrImageInvalid
	}
	result := out.Bytes()
	binary.LittleEndian.PutUint32(result[4:8], uint32(len(result)-8))
	return result, nil
}

type byteReader struct {
	data []byte
	pos  int
}

func (r *byteReader) take(n int) ([]byte, bool) {
	if n < 0 || r.pos+n > len(r.data) {
		return nil, false
	}
	b := r.data[r.pos : r.pos+n]
	r.pos += n
	return b, true
}

func (r *byteReader) byte() (byte, bool) {
	b, ok := r.take(1)
	if !ok {
		return 0, false
	}
	return b[0], true
}

func (r *byteReader) peek() (byte, bool) {
	if r.pos >= len(r.data) {
		return 0, false
	}
	return r.data[r.pos], true
}

// skipSubBlocks skips GIF data sub-blocks up to and including the
// terminating zero-length block.
func (r *byteReader) skipSubBlocks() bool {
	for {
		size, ok := r.byte()
		if !ok {
			return false
		}
		if size == 0 {
			return true
		}
		if _, ok = r.take(int(size)); !ok {
			return false
		}
	}
}
