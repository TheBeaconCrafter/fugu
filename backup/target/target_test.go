package target

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/webdav"
)

func TestCleanKey(t *testing.T) {
	tests := []struct {
		in         string
		allowEmpty bool
		want       string
		ok         bool
	}{
		{"servers/abc/20261215T030000Z-1.tar.gz", false, "servers/abc/20261215T030000Z-1.tar.gz", true},
		{"/servers/abc/", false, "servers/abc", true},
		{"", true, "", true},
		{"", false, "", false},
		{"../etc/passwd", false, "", false},
		{"a/../b", false, "", false},
		{"a/./b", false, "", false},
		{"a//b", false, "", false},
		{"a/.hidden", false, "", false},
		{"a\\b", false, "", false},
		{"a/b c", false, "", false},
		{"a/x..y", false, "", false},
		{"ä", false, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := CleanKey(tt.in, tt.allowEmpty)
			if tt.ok != (err == nil) {
				t.Fatalf("CleanKey(%q) err=%v, want ok=%v", tt.in, err, tt.ok)
			}
			if tt.ok && got != tt.want {
				t.Fatalf("CleanKey(%q)=%q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestArchiveName(t *testing.T) {
	ts := time.Date(2026, 12, 15, 3, 4, 5, 0, time.UTC)
	name := ArchiveName(ts, "j42", "tar.gz")
	if name != "20261215T030405Z-j42.tar.gz" {
		t.Fatalf("unexpected name %s", name)
	}
	got, ok := ParseArchiveTime(name)
	if !ok || !got.Equal(ts) {
		t.Fatalf("parse: %v %v", got, ok)
	}
	for _, bad := range []string{"backup.tar.gz", "20261215T030405Z.tar.gz", "x20261215T030405Z-a.tar.gz", "20261399T030405Z-a.tar.gz"} {
		if _, ok := ParseArchiveTime(bad); ok {
			t.Errorf("%s should not parse", bad)
		}
	}
}

func TestRetentionExpired(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	obj := func(daysAgo int) Object {
		return Object{Key: "p/" + ArchiveName(now.Add(-time.Duration(daysAgo)*24*time.Hour), "id", "tar.gz")}
	}
	objs := []Object{obj(0), obj(3), obj(1), obj(10), obj(2), {Key: "p/manual-backup.tar.gz"}}

	keys := func(list []Object) []string {
		r := []string{}
		for _, o := range list {
			r = append(r, o.Key)
		}
		return r
	}

	tests := []struct {
		name string
		r    Retention
		want []Object
	}{
		{"disabled", Retention{}, nil},
		{"keep last 3", Retention{KeepLast: 3}, []Object{obj(10), obj(3)}},
		{"keep last 10", Retention{KeepLast: 10}, nil},
		{"max age 2.5 days", Retention{MaxAge: 60 * time.Hour}, []Object{obj(10), obj(3)}},
		{"both", Retention{KeepLast: 2, MaxAge: 5 * 24 * time.Hour}, []Object{obj(10), obj(3), obj(2)}},
		{"keep last 1", Retention{KeepLast: 1}, []Object{obj(10), obj(3), obj(2), obj(1)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := keys(tt.r.Expired(objs, now))
			want := keys(tt.want)
			if strings.Join(got, ",") != strings.Join(want, ",") {
				t.Fatalf("got %v, want %v", got, want)
			}
		})
	}

	t.Run("newest kept even when too old", func(t *testing.T) {
		got := Retention{MaxAge: time.Hour}.Expired([]Object{obj(30), obj(20)}, now)
		if len(got) != 1 || got[0].Key != obj(30).Key {
			t.Fatalf("got %v", keys(got))
		}
	})
}

// targetFactories returns every target implementation, backed by a temp dir or a real WebDAV
// server (golang.org/x/net/webdav) with basic auth.
func targetFactories(t *testing.T) map[string]func(t *testing.T) Target {
	return map[string]func(t *testing.T) Target{
		TypeLocal: func(t *testing.T) Target {
			l, err := NewLocal(LocalConfig{Path: filepath.Join(t.TempDir(), "store")})
			if err != nil {
				t.Fatal(err)
			}
			return l
		},
		TypeWebDAV: func(t *testing.T) Target {
			srv := newWebDAVServer(t, "fugu", "s3cret")
			w, err := NewWebDAV(WebDAVConfig{URL: srv.URL + "/dav", Username: "fugu", Password: "s3cret", BasePath: "backups/fugu"})
			if err != nil {
				t.Fatal(err)
			}
			return w
		},
	}
}

func newWebDAVServer(t *testing.T, user, pass string) *httptest.Server {
	t.Helper()
	dir := t.TempDir()
	h := &webdav.Handler{Prefix: "/dav", FileSystem: webdav.Dir(dir), LockSystem: webdav.NewMemLS()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != user || p != pass {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	// the share root must exist, everything below is created by the target
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return srv
}

func TestTargets(t *testing.T) {
	ctx := context.Background()
	for typ, factory := range targetFactories(t) {
		t.Run(typ, func(t *testing.T) {
			tg := factory(t)
			if tg.Type() != typ {
				t.Fatalf("type %s", tg.Type())
			}
			if err := tg.Test(ctx); err != nil {
				t.Fatalf("test: %s", err)
			}

			objs, err := tg.List(ctx, "servers/none")
			if err != nil || len(objs) != 0 {
				t.Fatalf("list missing folder: %v %v", objs, err)
			}

			data := bytes.Repeat([]byte("fugu-backup "), 10000)
			key := "servers/abc/" + ArchiveName(time.Now(), "1", "tar.gz")
			if err = tg.Put(ctx, key, bytes.NewReader(data), int64(len(data))); err != nil {
				t.Fatalf("put: %s", err)
			}
			key2 := "servers/abc/" + ArchiveName(time.Now().Add(time.Hour), "2", "tar.gz")
			// unknown size: chunked upload
			if err = tg.Put(ctx, key2, io.NopCloser(bytes.NewReader([]byte("small"))), -1); err != nil {
				t.Fatalf("put unknown size: %s", err)
			}

			obj, err := tg.Stat(ctx, key)
			if err != nil || obj.Size != int64(len(data)) {
				t.Fatalf("stat: %+v %v", obj, err)
			}
			if _, err = tg.Stat(ctx, "servers/abc/missing.tar.gz"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("expected ErrNotFound, got %v", err)
			}

			r, _, err := tg.Get(ctx, key)
			if err != nil {
				t.Fatalf("get: %s", err)
			}
			got, _ := io.ReadAll(r)
			_ = r.Close()
			if !bytes.Equal(got, data) {
				t.Fatal("content mismatch")
			}
			if _, _, err = tg.Get(ctx, "servers/abc/missing.tar.gz"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("expected ErrNotFound, got %v", err)
			}

			objs, err = tg.List(ctx, "servers/abc")
			if err != nil {
				t.Fatalf("list: %s", err)
			}
			names := []string{}
			for _, o := range objs {
				names = append(names, o.Key)
			}
			sort.Strings(names)
			if len(names) != 2 || names[0] != key || names[1] != key2 {
				t.Fatalf("list: %v", names)
			}
			// folders are not listed
			objs, err = tg.List(ctx, "servers")
			if err != nil || len(objs) != 0 {
				t.Fatalf("list parent: %v %v", objs, err)
			}

			if err = tg.Delete(ctx, key); err != nil {
				t.Fatalf("delete: %s", err)
			}
			if err = tg.Delete(ctx, key); err != nil {
				t.Fatalf("delete missing: %s", err)
			}
			if _, err = tg.Stat(ctx, key); !errors.Is(err, ErrNotFound) {
				t.Fatalf("expected deleted, got %v", err)
			}

			for _, bad := range []string{"../x.tar.gz", "..", "a/../../b", "a/./b"} {
				if err = tg.Put(ctx, bad, strings.NewReader("x"), 1); !errors.Is(err, ErrInvalidKey) {
					t.Errorf("put %q: expected ErrInvalidKey, got %v", bad, err)
				}
				if _, _, err = tg.Get(ctx, bad); !errors.Is(err, ErrInvalidKey) {
					t.Errorf("get %q: expected ErrInvalidKey, got %v", bad, err)
				}
				if err = tg.Delete(ctx, bad); !errors.Is(err, ErrInvalidKey) {
					t.Errorf("delete %q: expected ErrInvalidKey, got %v", bad, err)
				}
			}
		})
	}
}

func TestLocalSymlinkEscape(t *testing.T) {
	base := t.TempDir()
	store := filepath.Join(base, "store")
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(store, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.tar.gz"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(store, "link")); err != nil {
		t.Fatal(err)
	}
	l, _ := NewLocal(LocalConfig{Path: store})
	ctx := context.Background()
	if _, _, err := l.Get(ctx, "link/secret.tar.gz"); err == nil {
		t.Fatal("read through symlink escaped the target folder")
	}
	if err := l.Put(ctx, "link/new.tar.gz", strings.NewReader("x"), 1); err == nil {
		t.Fatal("write through symlink escaped the target folder")
	}
	if _, err := os.Stat(filepath.Join(outside, "new.tar.gz")); err == nil {
		t.Fatal("file written outside of the target folder")
	}
}

func TestLocalConfigValidate(t *testing.T) {
	for _, tt := range []struct {
		path string
		ok   bool
	}{{"/var/backups/fugu", true}, {"", false}, {"relative/dir", false}, {"/", false}} {
		if err := (LocalConfig{Path: tt.path}).Validate(); (err == nil) != tt.ok {
			t.Errorf("%q: err=%v", tt.path, err)
		}
	}
}

func TestWebDAVConfigValidate(t *testing.T) {
	for _, tt := range []struct {
		cfg WebDAVConfig
		ok  bool
	}{
		{WebDAVConfig{URL: "https://cloud.example.com/remote.php/dav/files/me"}, true},
		{WebDAVConfig{URL: "http://nas.local:8080", BasePath: "fugu/backups"}, true},
		{WebDAVConfig{URL: ""}, false},
		{WebDAVConfig{URL: "ftp://x"}, false},
		{WebDAVConfig{URL: "https://user:pw@x"}, false},
		{WebDAVConfig{URL: "https://x/?a=b"}, false},
		{WebDAVConfig{URL: "https://x", BasePath: "../up"}, false},
		{WebDAVConfig{URL: "/just/a/path"}, false},
	} {
		if err := tt.cfg.Validate(); (err == nil) != tt.ok {
			t.Errorf("%+v: err=%v", tt.cfg, err)
		}
	}
}

func TestWebDAVWrongPassword(t *testing.T) {
	srv := newWebDAVServer(t, "fugu", "s3cret")
	w, _ := NewWebDAV(WebDAVConfig{URL: srv.URL + "/dav", Username: "fugu", Password: "wrong"})
	err := w.Test(context.Background())
	var se *StatusError
	if !errors.As(err, &se) || se.Status != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %v", err)
	}
}

func TestNormalize(t *testing.T) {
	out, err := Normalize(TypeWebDAV, json.RawMessage(`{"url":"https://x/dav","username":"u","password":"leak","basePath":"b","extra":1}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "leak") || strings.Contains(string(out), "extra") {
		t.Fatalf("normalized config keeps secrets or unknown fields: %s", out)
	}
	if _, err = Normalize("s3", nil); !errors.Is(err, ErrUnknownType) {
		t.Fatalf("expected ErrUnknownType, got %v", err)
	}
	if _, err = Normalize(TypeLocal, json.RawMessage(`{"path":"rel"}`)); err == nil {
		t.Fatal("expected validation error")
	}
	if _, err = New(TypeLocal, json.RawMessage(`{"path":"/tmp/x"}`), ""); err != nil {
		t.Fatal(err)
	}
}

// flakyTarget fails the first n Puts after consuming part of the stream.
type flakyTarget struct {
	Target
	failures int32
	corrupt  bool
}

func (f *flakyTarget) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	if atomic.AddInt32(&f.failures, -1) >= 0 {
		_, _ = io.CopyN(io.Discard, r, 10)
		return errors.New("connection reset")
	}
	if f.corrupt {
		data, _ := io.ReadAll(r)
		data[0] ^= 0xff
		return f.Target.Put(ctx, key, bytes.NewReader(data), int64(len(data)))
	}
	return f.Target.Put(ctx, key, r, size)
}

func bytesSource(data []byte) Source {
	return func(ctx context.Context) (io.ReadCloser, int64, error) {
		return io.NopCloser(bytes.NewReader(data)), int64(len(data)), nil
	}
}

func TestUpload(t *testing.T) {
	ctx := context.Background()
	data := bytes.Repeat([]byte("x"), 100000)
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])

	for typ, factory := range targetFactories(t) {
		t.Run(typ, func(t *testing.T) {
			tg := factory(t)
			res, err := Upload(ctx, tg, "a/one.tar.gz", bytesSource(data), UploadOptions{ExpectedSha256: sha, VerifyChecksum: true})
			if err != nil {
				t.Fatal(err)
			}
			if res.Size != int64(len(data)) || res.Sha256 != sha || res.Attempts != 1 || !res.ChecksumVerified {
				t.Fatalf("unexpected result %+v", res)
			}

			retries := 0
			flaky := &flakyTarget{Target: tg, failures: 2}
			res, err = Upload(ctx, flaky, "a/two.tar.gz", bytesSource(data), UploadOptions{Backoff: time.Millisecond, OnRetry: func(int, error) { retries++ }})
			if err != nil || res.Attempts != 3 || retries != 2 {
				t.Fatalf("retry: %+v %v retries=%d", res, err, retries)
			}

			flaky = &flakyTarget{Target: tg, failures: 5}
			_, err = Upload(ctx, flaky, "a/three.tar.gz", bytesSource(data), UploadOptions{Attempts: 2, Backoff: time.Millisecond})
			if err == nil {
				t.Fatal("expected failure")
			}
			if _, err = tg.Stat(ctx, "a/three.tar.gz"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("failed upload left an object behind: %v", err)
			}

			// corrupted on the way: checksum verification catches it
			corrupt := &flakyTarget{Target: tg, corrupt: true}
			_, err = Upload(ctx, corrupt, "a/four.tar.gz", bytesSource(data), UploadOptions{Attempts: 1, VerifyChecksum: true})
			if !errors.Is(err, ErrVerifyFailed) {
				t.Fatalf("expected ErrVerifyFailed, got %v", err)
			}
			if _, err = tg.Stat(ctx, "a/four.tar.gz"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("corrupt upload left an object behind: %v", err)
			}

			// the source does not match the checksum the daemon reported
			_, err = Upload(ctx, tg, "a/five.tar.gz", bytesSource(data), UploadOptions{Attempts: 1, ExpectedSha256: strings.Repeat("0", 64)})
			if !errors.Is(err, ErrVerifyFailed) {
				t.Fatalf("expected ErrVerifyFailed, got %v", err)
			}
		})
	}
}

func makeTarGz(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	content := bytes.Repeat([]byte("world "), 5000)
	_ = tw.WriteHeader(&tar.Header{Name: "srv/hello.txt", Mode: 0644, Size: int64(len(content))})
	_, _ = tw.Write(content)
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func TestValidateTarGz(t *testing.T) {
	good := makeTarGz(t)
	if err := ValidateTarGz(bytes.NewReader(good)); err != nil {
		t.Fatalf("valid archive rejected: %s", err)
	}
	if err := ValidateTarGz(bytes.NewReader(good[:len(good)/2])); err == nil {
		t.Fatal("truncated archive accepted")
	}
	if err := ValidateTarGz(strings.NewReader("not gzip")); err == nil {
		t.Fatal("garbage accepted")
	}

	l, _ := NewLocal(LocalConfig{Path: t.TempDir()})
	ctx := context.Background()
	if _, err := Upload(ctx, l, "ok.tar.gz", bytesSource(good), UploadOptions{Validate: ValidateTarGz}); err != nil {
		t.Fatalf("upload with validation: %s", err)
	}
	_, err := Upload(ctx, l, "bad.tar.gz", bytesSource(good[:len(good)-20]), UploadOptions{Attempts: 1, Validate: ValidateTarGz})
	if err == nil {
		t.Fatal("truncated archive uploaded")
	}
	if _, err = l.Stat(ctx, "bad.tar.gz"); !errors.Is(err, ErrNotFound) {
		t.Fatal("invalid archive left behind")
	}
}

func TestPrune(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	for typ, factory := range targetFactories(t) {
		t.Run(typ, func(t *testing.T) {
			tg := factory(t)
			for i := 0; i < 5; i++ {
				key := "servers/x/" + ArchiveName(now.Add(-time.Duration(i)*time.Hour), "j", "tar.gz")
				if err := tg.Put(ctx, key, strings.NewReader("x"), 1); err != nil {
					t.Fatal(err)
				}
			}
			if err := tg.Put(ctx, "servers/x/keep-me.tar.gz", strings.NewReader("x"), 1); err != nil {
				t.Fatal(err)
			}
			deleted, err := Prune(ctx, tg, "servers/x", Retention{KeepLast: 2}, now)
			if err != nil || len(deleted) != 3 {
				t.Fatalf("prune: %v %v", deleted, err)
			}
			objs, _ := tg.List(ctx, "servers/x")
			if len(objs) != 3 {
				t.Fatalf("expected 3 objects left (2 newest + foreign file), got %d", len(objs))
			}
		})
	}
}

func TestWebDAVRedirectDowngradeAndMetadataBlocked(t *testing.T) {
	// Metadata / link-local IPs are refused by rejectMetadataIP
	for _, addr := range []string{"169.254.169.254:80", "[fe80::1]:443", "[fd00:ec2::254]:80", "100.100.100.200:80", "0.0.0.0:80"} {
		if err := rejectMetadataIP("tcp4", addr, nil); err == nil {
			t.Errorf("expected %s to be blocked", addr)
		}
	}
	for _, addr := range []string{"127.0.0.1:8080", "[::1]:8080", "192.168.1.50:443"} {
		if err := rejectMetadataIP("tcp4", addr, nil); err != nil {
			t.Errorf("expected %s to be allowed, got %v", addr, err)
		}
	}

	// HTTPS -> HTTP downgrade redirect on same host must not be followed
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://"+r.Host+"/leaked", http.StatusFound)
	}))
	defer tlsSrv.Close()
	w, err := NewWebDAV(WebDAVConfig{URL: tlsSrv.URL, Username: "u", Password: "secret", InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, tlsSrv.URL, nil)
	resp, err := w.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("expected redirect not followed (302), got %d", resp.StatusCode)
	}
}
