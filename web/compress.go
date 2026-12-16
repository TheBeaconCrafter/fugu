package web

import (
	"bufio"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"

	"github.com/klauspost/compress/gzip"
)

// Fugu: gzip for the JSON the panel API returns. Responses are only compressed when the client asked for it
// (Accept-Encoding), the body is JSON and at least compressMinSize bytes, and nothing upstream already set a
// Content-Encoding. Only panel routes are compressed: daemon responses (/daemon) stay as they are, because panels
// (this one and upstream PufferPanel) forward the browser's headers to daemons and read some of the answers
// themselves. Server lists, settings, templates and file listings shrink by 5-15x.

const compressMinSize = 1024

var compressedPrefixes = []string{"/api/", "/auth/", "/oauth2/"}

var gzipWriters = sync.Pool{New: func() any {
	w, _ := gzip.NewWriterLevel(nil, gzip.DefaultCompression)
	return w
}}

// CompressResponses wraps the panel's handler with response compression.
func CompressResponses(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !shouldCompress(r) {
			next.ServeHTTP(w, r)
			return
		}
		cw := &compressWriter{ResponseWriter: w}
		defer cw.finish()
		next.ServeHTTP(cw, r)
	})
}

func shouldCompress(r *http.Request) bool {
	if r.Method == http.MethodHead || !acceptsGzip(r.Header.Get("Accept-Encoding")) {
		return false
	}
	if strings.EqualFold(r.Header.Get("Connection"), "upgrade") || r.Header.Get("Upgrade") != "" {
		return false
	}
	for _, p := range compressedPrefixes {
		if strings.HasPrefix(r.URL.Path, p) {
			return true
		}
	}
	return false
}

func acceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
			continue
		}
		params = strings.ReplaceAll(params, " ", "")
		return params != "q=0" && params != "q=0.0" && params != "q=0.00" && params != "q=0.000"
	}
	return false
}

// compressWriter holds back the status and the first compressMinSize bytes until it knows whether to compress.
type compressWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool // WriteHeader was called by the handler
	decided     bool // the status has been sent downstream
	compress    bool
	buf         []byte
	gz          *gzip.Writer
	hijacked    bool
}

func (w *compressWriter) WriteHeader(code int) {
	if w.decided || w.wroteHeader {
		return
	}
	if code >= 100 && code < 200 && code != http.StatusSwitchingProtocols {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	w.status = code
	w.wroteHeader = true
}

func (w *compressWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.decided {
		if w.compress {
			return w.gz.Write(b)
		}
		return w.ResponseWriter.Write(b)
	}
	if !w.eligible() {
		w.decide(false)
		return w.ResponseWriter.Write(b)
	}
	w.buf = append(w.buf, b...)
	if len(w.buf) >= compressMinSize {
		if err := w.decide(true); err != nil {
			return 0, err
		}
	}
	return len(b), nil
}

// eligible reports whether the response, as far as its headers go, may be compressed.
func (w *compressWriter) eligible() bool {
	switch w.status {
	case http.StatusNoContent, http.StatusNotModified, http.StatusSwitchingProtocols, http.StatusPartialContent:
		return false
	}
	h := w.Header()
	if h.Get("Content-Encoding") != "" || h.Get("Content-Range") != "" {
		return false
	}
	ct := strings.ToLower(h.Get("Content-Type"))
	return strings.HasPrefix(ct, "application/json")
}

// decide sends the status (and the held back bytes), compressing them when compress is set.
func (w *compressWriter) decide(compress bool) error {
	w.decided = true
	w.compress = compress
	h := w.Header()
	if compress {
		h.Del("Content-Length")
		h.Set("Content-Encoding", "gzip")
		h.Add("Vary", "Accept-Encoding")
	}
	status := w.status
	if status == 0 {
		status = http.StatusOK
	}
	w.ResponseWriter.WriteHeader(status)
	buf := w.buf
	w.buf = nil
	if compress {
		w.gz = gzipWriters.Get().(*gzip.Writer)
		w.gz.Reset(w.ResponseWriter)
		_, err := w.gz.Write(buf)
		return err
	}
	if len(buf) > 0 {
		_, err := w.ResponseWriter.Write(buf)
		return err
	}
	return nil
}

func (w *compressWriter) finish() {
	if w.hijacked {
		return
	}
	if !w.decided {
		if !w.wroteHeader && len(w.buf) == 0 {
			// nothing written: let the server send its default response
			return
		}
		_ = w.decide(false)
	}
	if w.gz != nil {
		_ = w.gz.Close()
		w.gz.Reset(nil)
		gzipWriters.Put(w.gz)
		w.gz = nil
	}
}

// Flush sends what is buffered so far (streaming responses keep working).
func (w *compressWriter) Flush() {
	if w.hijacked {
		return
	}
	if !w.decided {
		if !w.wroteHeader {
			w.WriteHeader(http.StatusOK)
		}
		_ = w.decide(len(w.buf) > 0 && w.eligible())
	}
	if w.gz != nil {
		_ = w.gz.Flush()
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *compressWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("response writer does not support hijacking")
	}
	if w.decided {
		return nil, nil, errors.New("response already started")
	}
	w.hijacked = true
	return h.Hijack()
}

// Unwrap lets http.ResponseController reach the connection.
func (w *compressWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
