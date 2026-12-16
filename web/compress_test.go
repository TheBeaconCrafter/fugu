package web

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// serverList builds a JSON body shaped like GET /api/servers with n servers.
func serverList(n int) map[string]any {
	servers := make([]map[string]any, n)
	for i := range servers {
		servers[i] = map[string]any{
			"id": fmt.Sprintf("%08x", i*2654435761), "name": fmt.Sprintf("Server %d", i),
			"node": map[string]any{"id": 0, "name": "LocalNode", "publicHost": "localhost", "publicPort": 8080,
				"sftpPort": 5657, "isLocal": true, "nickname": "", "displayName": "LocalNode"},
			"ip": "0.0.0.0", "port": 25565 + i, "type": "minecraft-java", "canGetStatus": true,
		}
	}
	return map[string]any{"servers": servers, "paging": map[string]any{"page": 1, "pageSize": n, "total": n}}
}

func compressRouter() http.Handler {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	big := serverList(50)
	r.GET("/api/servers", func(c *gin.Context) { c.JSON(http.StatusOK, big) })
	r.GET("/api/small", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })
	r.GET("/api/text", func(c *gin.Context) { c.String(http.StatusOK, strings.Repeat("a", 5000)) })
	r.GET("/api/created", func(c *gin.Context) { c.JSON(http.StatusCreated, big) })
	r.GET("/api/empty", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	r.GET("/api/encoded", func(c *gin.Context) {
		c.Header("Content-Encoding", "gzip")
		c.Data(http.StatusOK, "application/json", []byte(strings.Repeat("x", 5000)))
	})
	r.GET("/daemon/server/x/file/", func(c *gin.Context) { c.JSON(http.StatusOK, big) })
	r.GET("/api/stream", func(c *gin.Context) {
		c.Header("Content-Type", "application/json")
		_, _ = c.Writer.Write([]byte(`{"a":`))
		c.Writer.Flush()
		_, _ = c.Writer.Write([]byte(`1}`))
	})
	upgrader := websocket.Upgrader{}
	r.GET("/api/socket", func(c *gin.Context) {
		conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.WriteMessage(websocket.TextMessage, []byte("hello"))
	})
	return CompressResponses(r)
}

func get(t *testing.T, h http.Handler, method, path, acceptEncoding string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if acceptEncoding != "" {
		req.Header.Set("Accept-Encoding", acceptEncoding)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func gunzip(t *testing.T, b []byte) []byte {
	t.Helper()
	r, err := gzip.NewReader(bytes.NewReader(b))
	require.NoError(t, err)
	out, err := io.ReadAll(r)
	require.NoError(t, err)
	return out
}

func TestCompressResponses_JSON(t *testing.T) {
	h := compressRouter()
	plain := get(t, h, http.MethodGet, "/api/servers", "")
	assert.Empty(t, plain.Header().Get("Content-Encoding"))

	for _, ae := range []string{"gzip", "gzip, deflate, br, zstd", "br;q=1.0, gzip;q=0.8"} {
		w := get(t, h, http.MethodGet, "/api/servers", ae)
		assert.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, "gzip", w.Header().Get("Content-Encoding"), ae)
		assert.Contains(t, w.Header().Values("Vary"), "Accept-Encoding")
		assert.Empty(t, w.Header().Get("Content-Length"))
		assert.Equal(t, "application/json; charset=utf-8", w.Header().Get("Content-Type"))
		assert.Equal(t, plain.Body.String(), string(gunzip(t, w.Body.Bytes())))
		assert.Less(t, w.Body.Len()*4, plain.Body.Len(), "a server list compresses well")
	}

	w := get(t, h, http.MethodGet, "/api/created", "gzip")
	assert.Equal(t, http.StatusCreated, w.Code)
	assert.Equal(t, "gzip", w.Header().Get("Content-Encoding"))
}

func TestCompressResponses_LeavesOthersAlone(t *testing.T) {
	h := compressRouter()
	for _, tc := range []struct {
		name, method, path, ae string
		code                   int
	}{
		{"no accept-encoding", http.MethodGet, "/api/servers", "", 200},
		{"gzip refused", http.MethodGet, "/api/servers", "gzip;q=0, br", 200},
		{"small body", http.MethodGet, "/api/small", "gzip", 200},
		{"not json", http.MethodGet, "/api/text", "gzip", 200},
		{"no content", http.MethodGet, "/api/empty", "gzip", 204},
		{"daemon route", http.MethodGet, "/daemon/server/x/file/", "gzip", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := get(t, h, tc.method, tc.path, tc.ae)
			assert.Equal(t, tc.code, w.Code)
			assert.Empty(t, w.Header().Get("Content-Encoding"))
			if tc.code == 200 {
				assert.NotEmpty(t, w.Body.String())
				if strings.Contains(tc.path, "small") {
					assert.JSONEq(t, `{"ok":true}`, w.Body.String())
				}
			}
		})
	}

	// already encoded by the handler: passed through as it is
	w := get(t, h, http.MethodGet, "/api/encoded", "gzip")
	assert.Equal(t, "gzip", w.Header().Get("Content-Encoding"))
	assert.Equal(t, strings.Repeat("x", 5000), w.Body.String())

	// HEAD is never compressed
	w = get(t, h, http.MethodHead, "/api/servers", "gzip")
	assert.Empty(t, w.Header().Get("Content-Encoding"))
}

func TestCompressResponses_FlushAndWebsocket(t *testing.T) {
	srv := httptest.NewServer(compressRouter())
	defer srv.Close()

	// net/http's client asks for gzip and decodes it transparently
	res, err := http.Get(srv.URL + "/api/stream")
	require.NoError(t, err)
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	assert.JSONEq(t, `{"a":1}`, string(body))

	res, err = http.Get(srv.URL + "/api/servers")
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.NewDecoder(res.Body).Decode(&decoded))
	_ = res.Body.Close()
	assert.True(t, res.Uncompressed, "the response was gzip on the wire")
	assert.Len(t, decoded["servers"], 50)

	header := http.Header{}
	header.Set("Accept-Encoding", "gzip")
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/socket", header)
	require.NoError(t, err)
	defer conn.Close()
	_, msg, err := conn.ReadMessage()
	require.NoError(t, err)
	assert.Equal(t, "hello", string(msg))
}

func TestAcceptsGzip(t *testing.T) {
	for header, want := range map[string]bool{
		"":                      false,
		"gzip":                  true,
		"GZIP":                  true,
		"deflate, gzip;q=0.5":   true,
		"gzip;q=0":              false,
		"gzip; q=0.000":         false,
		"br, zstd":              false,
		"x-gzip":                false,
		"identity, gzip ;q=1.0": true,
	} {
		assert.Equal(t, want, acceptsGzip(header), header)
	}
}

// BenchmarkCompressResponses: a 100-server list through gin with and without the wrapper.
func BenchmarkCompressResponses(b *testing.B) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	list := serverList(100)
	r.GET("/api/servers", func(c *gin.Context) { c.JSON(http.StatusOK, list) })
	for _, bc := range []struct {
		name string
		h    http.Handler
	}{{"identity", r}, {"gzip", CompressResponses(r)}} {
		b.Run(bc.name, func(b *testing.B) {
			var size int
			for i := 0; i < b.N; i++ {
				req := httptest.NewRequest(http.MethodGet, "/api/servers", nil)
				req.Header.Set("Accept-Encoding", "gzip, br")
				w := httptest.NewRecorder()
				bc.h.ServeHTTP(w, req)
				size = w.Body.Len()
			}
			b.ReportMetric(float64(size), "bytes/resp")
		})
	}
}
