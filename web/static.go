package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/gin-gonic/gin"
	"github.com/klauspost/compress/gzip"
)

const (
	cacheControlImmutable  = "public, max-age=31536000, immutable"
	cacheControlRevalidate = "no-cache"

	// files smaller than this are not worth compressing
	minCompressSize = 1024
	// brotli quality used for precompressing. 11 is ~60x slower to produce (2.5s vs 42ms for the main bundle)
	// for ~7% smaller output, which would make the first request of a large bundle after a restart slow.
	brotliQuality = 9
)

// hashedAssetName matches the file names vite emits for build output ([name]-[hash].[ext]).
var hashedAssetName = regexp.MustCompile(`^.+-([A-Za-z0-9_-]{8})\.[A-Za-z0-9]+$`)

// compressibleExtensions are the file types that benefit from gzip/brotli. Already compressed formats
// (woff2, png, jpg, ...) are deliberately excluded.
var compressibleExtensions = map[string]bool{
	".js": true, ".mjs": true, ".css": true, ".map": true, ".json": true, ".wasm": true, ".svg": true,
	".html": true, ".txt": true, ".xml": true, ".ttf": true, ".otf": true, ".eot": true, ".tar": true,
}

// staticHandler serves files out of an fs.FS with strong caching:
//   - hashed build output (e.g. js/index-CftFSUta.js) is cached forever (immutable)
//   - everything else must be revalidated, which is cheap thanks to a strong ETag
//   - compressible files are compressed once (gzip and brotli) and kept in memory instead of
//     being compressed again on every request
type staticHandler struct {
	fsys        fs.FS
	contentType string
	entries     sync.Map // name -> *staticEntry
}

type staticEntry struct {
	data        []byte
	modTime     time.Time
	size        int64
	etag        string
	contentType string
	immutable   bool
	compress    bool

	gzipOnce sync.Once
	gzip     []byte

	brotliOnce sync.Once
	brotli     []byte
}

func newStaticHandler(fsys fs.FS, contentType string) *staticHandler {
	return &staticHandler{fsys: fsys, contentType: contentType}
}

// register adds the GET and HEAD routes (/*filepath) to the group
func (h *staticHandler) register(group gin.IRoutes) {
	group.GET("/*filepath", h.serve)
	group.HEAD("/*filepath", h.serve)
}

func (h *staticHandler) serve(c *gin.Context) {
	name := strings.TrimPrefix(path.Clean("/"+c.Param("filepath")), "/")
	if name == "" || !fs.ValidPath(name) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}

	entry, err := h.getEntry(name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			c.AbortWithStatus(http.StatusNotFound)
		} else {
			c.AbortWithStatus(http.StatusInternalServerError)
		}
		return
	}

	header := c.Writer.Header()
	header.Set("Content-Type", entry.contentType)
	//browsers must use the type above and never guess one from the content (e.g. run a file as html or script)
	header.Set("X-Content-Type-Options", "nosniff")
	if entry.immutable {
		header.Set("Cache-Control", cacheControlImmutable)
	} else {
		header.Set("Cache-Control", cacheControlRevalidate)
	}

	data := entry.data
	etag := entry.etag
	if entry.compress {
		header.Add("Vary", "Accept-Encoding")
		switch negotiateEncoding(c.GetHeader("Accept-Encoding")) {
		case "br":
			if compressed := entry.brotliData(); compressed != nil {
				data = compressed
				etag = etag[:len(etag)-1] + "-br\""
				header.Set("Content-Encoding", "br")
			}
		case "gzip":
			if compressed := entry.gzipData(); compressed != nil {
				data = compressed
				etag = etag[:len(etag)-1] + "-gz\""
				header.Set("Content-Encoding", "gzip")
			}
		}
	}
	header.Set("ETag", etag)

	http.ServeContent(c.Writer, c.Request, name, entry.modTime, bytes.NewReader(data))
}

// getEntry returns the cached entry for a file, (re)loading it if it does not exist yet or the file changed.
// Embedded files never change, files from a web root on disk are reloaded when their size or mod time changes.
func (h *staticHandler) getEntry(name string) (*staticEntry, error) {
	fi, err := fs.Stat(h.fsys, name)
	if err != nil {
		return nil, err
	}
	if fi.IsDir() {
		return nil, fs.ErrNotExist
	}

	if cached, ok := h.entries.Load(name); ok {
		entry := cached.(*staticEntry)
		if entry.size == fi.Size() && entry.modTime.Equal(fi.ModTime()) {
			return entry, nil
		}
	}

	data, err := fs.ReadFile(h.fsys, name)
	if err != nil {
		return nil, err
	}

	sum := sha256.Sum256(data)
	ext := strings.ToLower(path.Ext(name))

	entry := &staticEntry{
		data:        data,
		modTime:     fi.ModTime(),
		size:        fi.Size(),
		etag:        "\"" + base64.RawURLEncoding.EncodeToString(sum[:18]) + "\"",
		contentType: h.contentType,
		immutable:   isHashedAsset(name),
		compress:    compressibleExtensions[ext] && len(data) >= minCompressSize,
	}
	if entry.contentType == "" {
		entry.contentType = mime.TypeByExtension(ext)
		if entry.contentType == "" {
			entry.contentType = sniffContentType(data)
		}
	}

	h.entries.Store(name, entry)
	return entry, nil
}

// sniffContentType guesses the type of a file without a known extension. Asset folders never hold html pages, so
// content that looks like html is served as a download instead of a page that would run in the panel's origin.
func sniffContentType(data []byte) string {
	contentType := http.DetectContentType(data)
	if strings.HasPrefix(contentType, "text/html") {
		return "application/octet-stream"
	}
	return contentType
}

func (e *staticEntry) gzipData() []byte {
	e.gzipOnce.Do(func() {
		buf := &bytes.Buffer{}
		w, err := gzip.NewWriterLevel(buf, gzip.BestCompression)
		if err != nil {
			return
		}
		if _, err = w.Write(e.data); err != nil {
			return
		}
		if err = w.Close(); err != nil {
			return
		}
		e.gzip = keepIfSmaller(buf.Bytes(), len(e.data))
	})
	return e.gzip
}

func (e *staticEntry) brotliData() []byte {
	e.brotliOnce.Do(func() {
		buf := &bytes.Buffer{}
		w := brotli.NewWriterLevel(buf, brotliQuality)
		if _, err := w.Write(e.data); err != nil {
			return
		}
		if err := w.Close(); err != nil {
			return
		}
		e.brotli = keepIfSmaller(buf.Bytes(), len(e.data))
	})
	return e.brotli
}

// keepIfSmaller only keeps the compressed copy if it saves at least 10%
func keepIfSmaller(compressed []byte, original int) []byte {
	if len(compressed) >= original-original/10 {
		return nil
	}
	return compressed
}

// isHashedAsset reports if a file is build output with a content hash in its name, which means it can be cached
// forever. Only files directly in the served folder count: vite never emits hashed files in sub folders, while
// copied public files (like js/ace/ext-beautify.js) could look like they have a hash.
// A real hash is base64 so contains an upper case letter or digit, which "beautify" or "code_len" do not.
func isHashedAsset(name string) bool {
	if strings.Contains(name, "/") {
		return false
	}
	m := hashedAssetName.FindStringSubmatch(name)
	if m == nil {
		return false
	}
	return strings.ContainsAny(m[1], "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789")
}

// negotiateEncoding picks the best supported content encoding from an Accept-Encoding header.
// Returns "br", "gzip" or "" (identity).
func negotiateEncoding(header string) string {
	if header == "" {
		return ""
	}
	var br, gz, wildcard = -1.0, -1.0, -1.0
	for _, part := range strings.Split(header, ",") {
		coding, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		q := 1.0
		for _, param := range strings.Split(params, ";") {
			k, v, found := strings.Cut(strings.TrimSpace(param), "=")
			if found && strings.EqualFold(strings.TrimSpace(k), "q") {
				parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
				if err != nil {
					parsed = 0
				}
				q = parsed
			}
		}
		switch strings.ToLower(strings.TrimSpace(coding)) {
		case "br":
			br = q
		case "gzip", "x-gzip":
			gz = q
		case "*":
			wildcard = q
		}
	}
	if br < 0 {
		br = wildcard
	}
	if gz < 0 {
		gz = wildcard
	}
	switch {
	case br > 0 && br >= gz:
		return "br"
	case gz > 0:
		return "gzip"
	default:
		return ""
	}
}
