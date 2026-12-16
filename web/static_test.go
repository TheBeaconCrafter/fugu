package web

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/andybalholm/brotli"
	ginGzip "github.com/gin-contrib/gzip"
	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/client/frontend/dist"
	"github.com/stretchr/testify/assert"
)

var testJs = []byte(strings.Repeat("console.log('hello world from a fairly compressible javascript file');\n", 200))

func newTestStaticRouter(fsys fs.FS, contentType string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	newStaticHandler(fsys, contentType).register(r.Group("/js"))
	return r
}

func doRequest(r http.Handler, method, target string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestStaticHandler(t *testing.T) {
	fsys := fstest.MapFS{
		"index-CftFSUta.js":     {Data: testJs},
		"plain.js":              {Data: testJs},
		"tiny-Ab3dEfGh.js":      {Data: []byte("var a=1;")},
		"ace/ext-beautify.js":   {Data: testJs},
		"ace/ext-Ab3dEfGh.js":   {Data: testJs},
		"image-Ab3dEfGh.png":    {Data: []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("x", 4096))},
		"folder/nested-file.js": {Data: testJs},
	}
	r := newTestStaticRouter(fsys, "application/javascript")

	tests := []struct {
		name             string
		method           string
		path             string
		acceptEncoding   string
		wantStatus       int
		wantCacheControl string
		wantEncoding     string
		wantBody         []byte
	}{
		{name: "hashed asset is immutable", path: "/js/index-CftFSUta.js", wantStatus: 200, wantCacheControl: cacheControlImmutable, wantBody: testJs},
		{name: "unhashed asset must revalidate", path: "/js/plain.js", wantStatus: 200, wantCacheControl: cacheControlRevalidate, wantBody: testJs},
		{name: "public file in sub folder is never immutable", path: "/js/ace/ext-beautify.js", wantStatus: 200, wantCacheControl: cacheControlRevalidate, wantBody: testJs},
		{name: "hash-like file in sub folder is never immutable", path: "/js/ace/ext-Ab3dEfGh.js", wantStatus: 200, wantCacheControl: cacheControlRevalidate, wantBody: testJs},
		{name: "gzip", path: "/js/index-CftFSUta.js", acceptEncoding: "gzip, deflate", wantStatus: 200, wantCacheControl: cacheControlImmutable, wantEncoding: "gzip", wantBody: testJs},
		{name: "brotli preferred", path: "/js/index-CftFSUta.js", acceptEncoding: "gzip, deflate, br", wantStatus: 200, wantCacheControl: cacheControlImmutable, wantEncoding: "br", wantBody: testJs},
		{name: "brotli refused", path: "/js/index-CftFSUta.js", acceptEncoding: "gzip, br;q=0", wantStatus: 200, wantCacheControl: cacheControlImmutable, wantEncoding: "gzip", wantBody: testJs},
		{name: "tiny files are not compressed", path: "/js/tiny-Ab3dEfGh.js", acceptEncoding: "gzip, br", wantStatus: 200, wantCacheControl: cacheControlImmutable, wantBody: []byte("var a=1;")},
		{name: "head", method: http.MethodHead, path: "/js/plain.js", wantStatus: 200, wantCacheControl: cacheControlRevalidate, wantBody: nil},
		{name: "missing file", path: "/js/missing-Ab3dEfGh.js", wantStatus: 404},
		{name: "directory is not listed", path: "/js/folder/", wantStatus: 404},
		{name: "directory without slash is not listed", path: "/js/folder", wantStatus: 404},
		{name: "root is not listed", path: "/js/", wantStatus: 404},
		{name: "path traversal", path: "/js/../../etc/passwd", wantStatus: 404},
		{name: "nested file", path: "/js/folder/nested-file.js", wantStatus: 200, wantCacheControl: cacheControlRevalidate, wantBody: testJs},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			method := tt.method
			if method == "" {
				method = http.MethodGet
			}
			headers := map[string]string{}
			if tt.acceptEncoding != "" {
				headers["Accept-Encoding"] = tt.acceptEncoding
			}
			w := doRequest(r, method, tt.path, headers)
			if !assert.Equal(t, tt.wantStatus, w.Code) || tt.wantStatus != http.StatusOK {
				return
			}
			assert.Equal(t, tt.wantCacheControl, w.Header().Get("Cache-Control"))
			assert.Equal(t, "application/javascript", w.Header().Get("Content-Type"))
			assert.Equal(t, tt.wantEncoding, w.Header().Get("Content-Encoding"))
			assert.NotEmpty(t, w.Header().Get("ETag"))
			assert.Equal(t, tt.wantBody, decode(t, tt.wantEncoding, w.Body.Bytes()))
		})
	}
}

func TestStaticHandler_ContentTypeByExtension(t *testing.T) {
	fsys := fstest.MapFS{
		"logo.svg":   {Data: []byte("<svg xmlns=\"http://www.w3.org/2000/svg\"></svg>")},
		"font.woff2": {Data: []byte("wOF2" + strings.Repeat("\x00", 2048))},
	}
	r := newTestStaticRouter(fsys, "")

	w := doRequest(r, http.MethodGet, "/js/logo.svg", nil)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "image/svg+xml", w.Header().Get("Content-Type"))

	//woff2 is already compressed, so it should never be compressed again
	w = doRequest(r, http.MethodGet, "/js/font.woff2", map[string]string{"Accept-Encoding": "gzip, br"})
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "", w.Header().Get("Content-Encoding"))
	assert.Equal(t, "", w.Header().Get("Vary"))
}

func TestStaticHandler_NoSniff(t *testing.T) {
	fsys := fstest.MapFS{
		"plain.js":          {Data: testJs},
		"index-Ab3dEfGh.js": {Data: testJs},
		"tiny.js":           {Data: []byte("var a=1;")},
	}
	r := newTestStaticRouter(fsys, "application/javascript")

	for _, tt := range []struct{ path, encoding string }{
		{"/js/plain.js", ""},
		{"/js/plain.js", "gzip"},
		{"/js/index-Ab3dEfGh.js", "br"},
		{"/js/tiny.js", "gzip, br"},
	} {
		w := doRequest(r, http.MethodGet, tt.path, map[string]string{"Accept-Encoding": tt.encoding})
		assert.Equal(t, http.StatusOK, w.Code, tt.path)
		assert.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"), tt.path+" "+tt.encoding)
	}
}

func TestStaticHandler_SniffedHtmlIsNotServedAsHtml(t *testing.T) {
	fsys := fstest.MapFS{
		//no extension, so the type has to be sniffed from the content
		"evil":   {Data: []byte("<!DOCTYPE html><html><script>alert(document.cookie)</script></html>")},
		"pixel":  {Data: []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("x", 64))},
		"readme": {Data: []byte("just some text")},
	}
	r := newTestStaticRouter(fsys, "")

	w := doRequest(r, http.MethodGet, "/js/evil", nil)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "application/octet-stream", w.Header().Get("Content-Type"))
	assert.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))

	w = doRequest(r, http.MethodGet, "/js/pixel", nil)
	assert.Equal(t, "image/png", w.Header().Get("Content-Type"))

	w = doRequest(r, http.MethodGet, "/js/readme", nil)
	assert.Equal(t, "text/plain; charset=utf-8", w.Header().Get("Content-Type"))
}

func TestStaticHandler_ConditionalRequests(t *testing.T) {
	fsys := fstest.MapFS{"plain.js": {Data: testJs}}
	r := newTestStaticRouter(fsys, "application/javascript")

	for _, encoding := range []string{"", "gzip", "br"} {
		t.Run("encoding="+encoding, func(t *testing.T) {
			headers := map[string]string{"Accept-Encoding": encoding}
			w := doRequest(r, http.MethodGet, "/js/plain.js", headers)
			assert.Equal(t, http.StatusOK, w.Code)
			etag := w.Header().Get("ETag")
			assert.NotEmpty(t, etag)
			assert.Equal(t, "Accept-Encoding", w.Header().Get("Vary"))

			headers["If-None-Match"] = etag
			w = doRequest(r, http.MethodGet, "/js/plain.js", headers)
			assert.Equal(t, http.StatusNotModified, w.Code)
			assert.Empty(t, w.Body.Bytes())
			assert.Equal(t, cacheControlRevalidate, w.Header().Get("Cache-Control"))
		})
	}

	//each representation must have its own etag
	identity := doRequest(r, http.MethodGet, "/js/plain.js", nil).Header().Get("ETag")
	gz := doRequest(r, http.MethodGet, "/js/plain.js", map[string]string{"Accept-Encoding": "gzip"}).Header().Get("ETag")
	br := doRequest(r, http.MethodGet, "/js/plain.js", map[string]string{"Accept-Encoding": "br"}).Header().Get("ETag")
	assert.NotEqual(t, identity, gz)
	assert.NotEqual(t, identity, br)
	assert.NotEqual(t, gz, br)
}

func TestStaticHandler_Range(t *testing.T) {
	fsys := fstest.MapFS{"plain.js": {Data: testJs}}
	r := newTestStaticRouter(fsys, "application/javascript")

	w := doRequest(r, http.MethodGet, "/js/plain.js", map[string]string{"Range": "bytes=0-9"})
	assert.Equal(t, http.StatusPartialContent, w.Code)
	assert.Equal(t, testJs[:10], w.Body.Bytes())
}

func TestStaticHandler_ReloadsChangedFiles(t *testing.T) {
	//files from a web root on disk can change while running, embedded files have no mod time
	fsys := fstest.MapFS{"plain.js": {Data: []byte("version one, version one, version one"), ModTime: time.Unix(100, 0)}}
	r := newTestStaticRouter(fsys, "application/javascript")

	w := doRequest(r, http.MethodGet, "/js/plain.js", nil)
	first := w.Header().Get("ETag")
	assert.Equal(t, "version one, version one, version one", w.Body.String())

	fsys["plain.js"] = &fstest.MapFile{Data: []byte("version two"), ModTime: time.Unix(200, 0)}
	w = doRequest(r, http.MethodGet, "/js/plain.js", nil)
	assert.Equal(t, "version two", w.Body.String())
	assert.NotEqual(t, first, w.Header().Get("ETag"))
}

func Test_isHashedAsset(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{name: "index-CftFSUta.js", want: true},
		{name: "Admin-BqGn9zLU.js.map", want: false},
		{name: "consoleWorker-C0SFFFyf.js", want: true},
		{name: "conditions_bg-CIp9Iax7.wasm", want: true},
		{name: "index-Zx5zuBk_.css", want: true},
		{name: "ext-beautify.js", want: false},
		{name: "ext-code_lens.js", want: false},
		{name: "ace/index-CftFSUta.js", want: false},
		{name: "MaterialIcons.6.4.95.woff2", want: false},
		{name: "plain.js", want: false},
		{name: "index-CftFSUt.js", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isHashedAsset(tt.name))
		})
	}
}

func Test_negotiateEncoding(t *testing.T) {
	tests := []struct {
		header string
		want   string
	}{
		{header: "", want: ""},
		{header: "identity", want: ""},
		{header: "gzip", want: "gzip"},
		{header: "x-gzip", want: "gzip"},
		{header: "gzip, deflate, br, zstd", want: "br"},
		{header: "br;q=0.5, gzip;q=0.8", want: "gzip"},
		{header: "br;q=0.8, gzip;q=0.8", want: "br"},
		{header: "gzip;q=0", want: ""},
		{header: "*", want: "br"},
		{header: "*;q=0, gzip", want: "gzip"},
		{header: "GZIP", want: "gzip"},
		{header: "br ; q=1.0", want: "br"},
		{header: "br;q=bogus, gzip", want: "gzip"},
	}
	for _, tt := range tests {
		t.Run(tt.header, func(t *testing.T) {
			assert.Equal(t, tt.want, negotiateEncoding(tt.header))
		})
	}
}

func decode(t testing.TB, encoding string, body []byte) []byte {
	var reader io.Reader
	switch encoding {
	case "gzip":
		gz, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		reader = gz
	case "br":
		reader = brotli.NewReader(bytes.NewReader(body))
	default:
		return body
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// largestBundle returns the largest js file of the embedded frontend, falling back to synthetic data if the
// frontend has not been built.
func largestBundle(b *testing.B) (string, []byte) {
	sub, err := fs.Sub(dist.ClientFiles, "js")
	if err == nil {
		var name string
		var size int64
		_ = fs.WalkDir(sub, ".", func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".js") || strings.Contains(path, "/") {
				return nil
			}
			if fi, e := d.Info(); e == nil && fi.Size() > size {
				name, size = path, fi.Size()
			}
			return nil
		})
		if name != "" {
			data, err := fs.ReadFile(sub, name)
			if err == nil {
				return name, data
			}
		}
	}
	return "index-CftFSUta.js", bytes.Repeat(testJs, 40)
}

// BenchmarkStaticJs compares the old static file serving (gin StaticFS behind the gin-contrib gzip middleware,
// compressing on every request) with the new cached handler, for the largest bundle of the frontend.
func BenchmarkStaticJs(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	name, data := largestBundle(b)
	fsys := fstest.MapFS{name: {Data: data}}

	old := gin.New()
	oldGroup := old.Group("/js")
	oldGroup.Use(ginGzip.Gzip(ginGzip.DefaultCompression))
	oldGroup.Use(func(c *gin.Context) { c.Header("Content-Type", "application/javascript") })
	oldGroup.StaticFS("", http.FS(fsys))

	cached := gin.New()
	newStaticHandler(fsys, "application/javascript").register(cached.Group("/js"))

	cases := []struct {
		name    string
		router  http.Handler
		headers map[string]string
	}{
		{name: "old/gzip", router: old, headers: map[string]string{"Accept-Encoding": "gzip"}},
		{name: "new/gzip", router: cached, headers: map[string]string{"Accept-Encoding": "gzip"}},
		{name: "new/br", router: cached, headers: map[string]string{"Accept-Encoding": "gzip, br"}},
		{name: "old/identity", router: old},
		{name: "new/identity", router: cached},
		{name: "new/revalidate-304", router: cached, headers: map[string]string{"Accept-Encoding": "gzip, br", "If-None-Match": "*"}},
	}
	for _, c := range cases {
		b.Run(c.name, func(b *testing.B) {
			var transferred int
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				w := doRequest(c.router, http.MethodGet, "/js/"+name, c.headers)
				if w.Code != http.StatusOK && w.Code != http.StatusNotModified {
					b.Fatalf("unexpected status %d", w.Code)
				}
				transferred = w.Body.Len()
			}
			b.ReportMetric(float64(transferred), "bytes/resp")
		})
	}
}

func TestServeServiceWorker(t *testing.T) {
	gin.SetMode(gin.TestMode)
	old := clientFiles
	t.Cleanup(func() { clientFiles = old })
	r := gin.New()
	r.GET("/sw.js", serveServiceWorker)

	clientFiles = fstest.MapFS{"sw.js": {Data: []byte("self.addEventListener('install', () => {})")}}
	w := doRequest(r, http.MethodGet, "/sw.js", nil)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "application/javascript", w.Header().Get("Content-Type"))
	assert.Equal(t, "no-cache", w.Header().Get("Cache-Control"))
	assert.Contains(t, w.Body.String(), "addEventListener")

	clientFiles = fstest.MapFS{}
	assert.Equal(t, http.StatusNotFound, doRequest(r, http.MethodGet, "/sw.js", nil).Code)
}
