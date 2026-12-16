package target

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// TypeWebDAV stores archives on a WebDAV share (Nextcloud, ownCloud, Apache mod_dav, rclone, ...).
const TypeWebDAV = "webdav"

// WebDAVConfig configures a WebDAV target. Password is a secret: it is stored encrypted by the
// panel and never returned by the API.
type WebDAVConfig struct {
	URL      string `json:"url"`
	Username string `json:"username"`
	Password string `json:"-"`
	// BasePath is a folder below URL that archives are stored in.
	BasePath string `json:"basePath"`
	// InsecureSkipVerify disables TLS certificate verification (self-signed certificates).
	InsecureSkipVerify bool `json:"insecureSkipVerify"`
}

// Validate checks the config.
func (c WebDAVConfig) Validate() error {
	u, err := url.Parse(c.URL)
	if err != nil || c.URL == "" {
		return errors.New("url is not valid")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("url must use http or https")
	}
	if u.Host == "" {
		return errors.New("url must have a host")
	}
	if u.User != nil {
		return errors.New("url must not contain credentials, use username and password")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return errors.New("url must not have a query or fragment")
	}
	if _, err := CleanKey(c.BasePath, true); err != nil {
		return errors.New("basePath must be a relative folder made of letters, digits, '.', '_' and '-'")
	}
	return nil
}

// WebDAV is a Target using a minimal WebDAV client (PUT, GET, DELETE, MKCOL, PROPFIND).
type WebDAV struct {
	cfg    WebDAVConfig
	base   *url.URL
	prefix string
	client *http.Client
}

// NewWebDAV returns a WebDAV target for cfg.
func NewWebDAV(cfg WebDAVConfig) (*WebDAV, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	base, _ := url.Parse(cfg.URL)
	base.Path = strings.TrimSuffix(base.Path, "/")
	base.RawPath = ""
	prefix, _ := CleanKey(cfg.BasePath, true)

	dialer := &net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
		Control:   rejectMetadataIP,
	}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   30 * time.Second,
		ResponseHeaderTimeout: 10 * time.Minute,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConns:          4,
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: cfg.InsecureSkipVerify, MinVersion: tls.VersionTLS12}, //nolint:gosec // opt-in per target
	}
	return &WebDAV{
		cfg:    cfg,
		base:   base,
		prefix: prefix,
		client: &http.Client{
			Transport: transport,
			// never follow redirects with credentials to another host or downgrade https to http
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) > 0 {
					if !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
						return http.ErrUseLastResponse
					}
					if strings.EqualFold(via[0].URL.Scheme, "https") && !strings.EqualFold(req.URL.Scheme, "https") {
						return http.ErrUseLastResponse
					}
				}
				if len(via) >= 5 {
					return http.ErrUseLastResponse
				}
				return nil
			},
		},
	}, nil
}

// rejectMetadataIP blocks dialing cloud metadata and link-local addresses (e.g. 169.254.169.254,
// fe80::/10, fd00:ec2::254) while still allowing loopback and LAN addresses for self-hosted WebDAV.
func rejectMetadataIP(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return nil
	}
	addr = addr.Unmap()
	if addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsUnspecified() ||
		addr == netip.MustParseAddr("fd00:ec2::254") || addr == netip.MustParseAddr("100.100.100.200") {
		return fmt.Errorf("refusing to connect to blocked address %s", addr)
	}
	return nil
}

func (w *WebDAV) Type() string { return TypeWebDAV }

// fullKey prepends the base path.
func (w *WebDAV) fullKey(key string) string {
	return JoinKey(w.prefix, key)
}

// urlFor returns the URL of a full key; collections get a trailing slash.
func (w *WebDAV) urlFor(fullKey string, collection bool) string {
	u := *w.base
	segments := []string{}
	if fullKey != "" {
		segments = strings.Split(fullKey, "/")
	}
	escaped := make([]string, len(segments))
	for i, s := range segments {
		escaped[i] = url.PathEscape(s)
	}
	p := strings.TrimSuffix(w.base.EscapedPath(), "/") + "/" + strings.Join(escaped, "/")
	if collection && !strings.HasSuffix(p, "/") {
		p += "/"
	}
	if !collection {
		p = strings.TrimSuffix(p, "/")
	}
	u.RawPath = p
	u.Path, _ = url.PathUnescape(p)
	return u.String()
}

func (w *WebDAV) request(ctx context.Context, method, target string, body io.Reader, size int64, headers map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	if body != nil && size >= 0 {
		req.ContentLength = size
		if size == 0 {
			req.Body = http.NoBody
		}
	}
	if w.cfg.Username != "" || w.cfg.Password != "" {
		req.SetBasicAuth(w.cfg.Username, w.cfg.Password)
	}
	req.Header.Set("User-Agent", "fugu-backup")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return w.client.Do(req)
}

// StatusError is returned for unexpected HTTP status codes.
type StatusError struct {
	Method string
	Status int
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("webdav %s: unexpected status %d %s", e.Method, e.Status, http.StatusText(e.Status))
}

func drain(res *http.Response) {
	if res != nil && res.Body != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64*1024))
		_ = res.Body.Close()
	}
}

// mkcolAll creates every collection of fullDir (a full key) that does not exist yet.
func (w *WebDAV) mkcolAll(ctx context.Context, fullDir string) error {
	if fullDir == "" {
		return nil
	}
	segments := strings.Split(fullDir, "/")
	for i := range segments {
		dir := strings.Join(segments[:i+1], "/")
		res, err := w.request(ctx, "MKCOL", w.urlFor(dir, true), nil, -1, nil)
		if err != nil {
			return err
		}
		drain(res)
		switch res.StatusCode {
		case http.StatusCreated, http.StatusOK, http.StatusNoContent:
		case http.StatusMethodNotAllowed: // already exists
		default:
			return &StatusError{Method: "MKCOL", Status: res.StatusCode}
		}
	}
	return nil
}

func (w *WebDAV) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	key, err := CleanKey(key, false)
	if err != nil {
		return err
	}
	full := w.fullKey(key)
	dir, _ := SplitKey(full)
	if err = w.mkcolAll(ctx, dir); err != nil {
		return err
	}
	res, err := w.request(ctx, http.MethodPut, w.urlFor(full, false), r, size, map[string]string{"Content-Type": "application/octet-stream"})
	if err != nil {
		// do not leave a truncated object that looks like a backup
		_ = w.Delete(context.WithoutCancel(ctx), key)
		return err
	}
	drain(res)
	switch res.StatusCode {
	case http.StatusOK, http.StatusCreated, http.StatusNoContent:
		return nil
	default:
		return &StatusError{Method: "PUT", Status: res.StatusCode}
	}
}

func (w *WebDAV) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	key, err := CleanKey(key, false)
	if err != nil {
		return nil, 0, err
	}
	res, err := w.request(ctx, http.MethodGet, w.urlFor(w.fullKey(key), false), nil, -1, nil)
	if err != nil {
		return nil, 0, err
	}
	switch res.StatusCode {
	case http.StatusOK:
		return res.Body, res.ContentLength, nil
	case http.StatusNotFound:
		drain(res)
		return nil, 0, ErrNotFound
	default:
		drain(res)
		return nil, 0, &StatusError{Method: "GET", Status: res.StatusCode}
	}
}

func (w *WebDAV) Delete(ctx context.Context, key string) error {
	key, err := CleanKey(key, false)
	if err != nil {
		return err
	}
	res, err := w.request(ctx, http.MethodDelete, w.urlFor(w.fullKey(key), false), nil, -1, nil)
	if err != nil {
		return err
	}
	drain(res)
	switch res.StatusCode {
	case http.StatusOK, http.StatusNoContent, http.StatusAccepted, http.StatusNotFound:
		return nil
	default:
		return &StatusError{Method: "DELETE", Status: res.StatusCode}
	}
}

const propfindBody = `<?xml version="1.0" encoding="utf-8"?>
<d:propfind xmlns:d="DAV:"><d:prop><d:resourcetype/><d:getcontentlength/><d:getlastmodified/></d:prop></d:propfind>`

type multistatus struct {
	Responses []davResponse `xml:"response"`
}

type davResponse struct {
	Href     string        `xml:"href"`
	Propstat []davPropstat `xml:"propstat"`
}

type davPropstat struct {
	Status string  `xml:"status"`
	Prop   davProp `xml:"prop"`
}

type davProp struct {
	ResourceType struct {
		Collection *struct{} `xml:"collection"`
	} `xml:"resourcetype"`
	ContentLength string `xml:"getcontentlength"`
	LastModified  string `xml:"getlastmodified"`
}

type davEntry struct {
	href       string
	collection bool
	size       int64
	modTime    time.Time
}

// maxPropfindResponse bounds the PROPFIND response we parse.
const maxPropfindResponse = 32 << 20

func (w *WebDAV) propfind(ctx context.Context, fullKey string, collection bool, depth string) ([]davEntry, error) {
	res, err := w.request(ctx, "PROPFIND", w.urlFor(fullKey, collection), bytes.NewReader([]byte(propfindBody)), int64(len(propfindBody)),
		map[string]string{"Depth": depth, "Content-Type": "application/xml; charset=utf-8"})
	if err != nil {
		return nil, err
	}
	defer drain(res)
	switch res.StatusCode {
	case http.StatusMultiStatus, http.StatusOK:
	case http.StatusNotFound:
		return nil, ErrNotFound
	default:
		return nil, &StatusError{Method: "PROPFIND", Status: res.StatusCode}
	}
	var ms multistatus
	if err = xml.NewDecoder(io.LimitReader(res.Body, maxPropfindResponse)).Decode(&ms); err != nil {
		return nil, fmt.Errorf("webdav PROPFIND: %w", err)
	}
	entries := make([]davEntry, 0, len(ms.Responses))
	for _, r := range ms.Responses {
		e := davEntry{href: r.Href, size: -1}
		for _, ps := range r.Propstat {
			if ps.Status != "" && !strings.Contains(ps.Status, " 200") {
				continue
			}
			if ps.Prop.ResourceType.Collection != nil {
				e.collection = true
			}
			if ps.Prop.ContentLength != "" {
				if n, err := strconv.ParseInt(strings.TrimSpace(ps.Prop.ContentLength), 10, 64); err == nil {
					e.size = n
				}
			}
			if ps.Prop.LastModified != "" {
				if t, err := http.ParseTime(strings.TrimSpace(ps.Prop.LastModified)); err == nil {
					e.modTime = t
				}
			}
		}
		entries = append(entries, e)
	}
	return entries, nil
}

func hrefName(href string) string {
	if u, err := url.Parse(href); err == nil {
		href = u.Path
	}
	href = strings.TrimSuffix(href, "/")
	if i := strings.LastIndex(href, "/"); i >= 0 {
		href = href[i+1:]
	}
	return href
}

func (w *WebDAV) Stat(ctx context.Context, key string) (Object, error) {
	key, err := CleanKey(key, false)
	if err != nil {
		return Object{}, err
	}
	entries, err := w.propfind(ctx, w.fullKey(key), false, "0")
	if err != nil {
		return Object{}, err
	}
	if len(entries) == 0 || entries[0].collection {
		return Object{}, ErrNotFound
	}
	return Object{Key: key, Size: entries[0].size, ModTime: entries[0].modTime}, nil
}

func (w *WebDAV) List(ctx context.Context, prefix string) ([]Object, error) {
	prefix, err := CleanKey(prefix, true)
	if err != nil {
		return nil, err
	}
	full := w.fullKey(prefix)
	entries, err := w.propfind(ctx, full, true, "1")
	if errors.Is(err, ErrNotFound) {
		return []Object{}, nil
	}
	if err != nil {
		return nil, err
	}
	_, self := SplitKey(full)
	result := make([]Object, 0, len(entries))
	for i, e := range entries {
		if e.collection {
			continue
		}
		name := hrefName(e.href)
		// the first entry is the collection itself; some servers omit resourcetype for it
		if i == 0 && name == self {
			continue
		}
		if _, err := CleanKey(name, false); err != nil || strings.HasPrefix(name, ".") {
			continue
		}
		result = append(result, Object{Key: JoinKey(prefix, name), Size: e.size, ModTime: e.modTime})
	}
	return result, nil
}

func (w *WebDAV) Test(ctx context.Context) error {
	if err := w.mkcolAll(ctx, w.prefix); err != nil {
		return err
	}
	key := "fugu-probe-" + randomSuffix()
	data := []byte("fugu")
	if err := w.Put(ctx, key, bytes.NewReader(data), int64(len(data))); err != nil {
		return err
	}
	obj, err := w.Stat(ctx, key)
	if err == nil && obj.Size >= 0 && obj.Size != int64(len(data)) {
		err = fmt.Errorf("webdav: probe file has size %d, expected %d", obj.Size, len(data))
	}
	if derr := w.Delete(ctx, key); err == nil {
		err = derr
	}
	return err
}
