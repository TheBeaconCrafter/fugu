package daemon

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/files"
	"github.com/pufferpanel/pufferpanel/v3/servers"
)

// newMoveFixture creates a server folder with:
//
//	a.txt, b.txt, dir/c.txt, dir/sub/d.txt, other/
func newMoveFixture(t *testing.T) (string, files.FileServer) {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"dir/sub", "other"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"a.txt", "b.txt", "dir/c.txt", "dir/sub/d.txt"} {
		if err := os.WriteFile(filepath.Join(root, f), []byte(f), 0644); err != nil {
			t.Fatal(err)
		}
	}
	fsys, err := files.NewFileServer(root, os.Getuid(), os.Getgid(), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fsys.Close() })
	return root, fsys
}

func exists(root, rel string) bool {
	_, err := os.Lstat(filepath.Join(root, rel))
	return err == nil
}

func TestPostFileMove(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name       string
		path       string
		body       string
		wantStatus int
		present    []string
		absent     []string
		content    map[string]string
	}{
		{name: "move file into folder", path: "/a.txt", body: `{"action":"move","to":"other/a.txt"}`, wantStatus: 204, present: []string{"other/a.txt"}, absent: []string{"a.txt"}},
		{name: "rename file", path: "/a.txt", body: `{"action":"move","to":"renamed.txt"}`, wantStatus: 204, present: []string{"renamed.txt"}, absent: []string{"a.txt"}},
		{name: "leading slash in target", path: "/a.txt", body: `{"action":"move","to":"/other/a.txt"}`, wantStatus: 204, present: []string{"other/a.txt"}},
		{name: "move folder", path: "/dir", body: `{"action":"move","to":"other/dir"}`, wantStatus: 204, present: []string{"other/dir/c.txt", "other/dir/sub/d.txt"}, absent: []string{"dir"}},
		{name: "move nested file to root", path: "/dir/sub/d.txt", body: `{"action":"move","to":"d.txt"}`, wantStatus: 204, present: []string{"d.txt"}, absent: []string{"dir/sub/d.txt"}},
		{name: "creates missing parents", path: "/a.txt", body: `{"action":"move","to":"new/deep/a.txt"}`, wantStatus: 204, present: []string{"new/deep/a.txt"}},
		{name: "target exists", path: "/a.txt", body: `{"action":"move","to":"b.txt"}`, wantStatus: 409, present: []string{"a.txt", "b.txt"}, content: map[string]string{"b.txt": "b.txt"}},
		{name: "target exists with overwrite", path: "/a.txt", body: `{"action":"move","to":"b.txt","overwrite":true}`, wantStatus: 204, absent: []string{"a.txt"}, content: map[string]string{"b.txt": "a.txt"}},
		{name: "folder into itself", path: "/dir", body: `{"action":"move","to":"dir/sub/dir"}`, wantStatus: 400, present: []string{"dir/c.txt"}},
		{name: "same path", path: "/dir", body: `{"action":"move","to":"dir/"}`, wantStatus: 400, present: []string{"dir/c.txt"}},
		{name: "prefix sibling is not a descendant", path: "/dir", body: `{"action":"move","to":"dir2"}`, wantStatus: 204, present: []string{"dir2/c.txt"}},
		{name: "traversal in target", path: "/a.txt", body: `{"action":"move","to":"../a.txt"}`, wantStatus: 400, present: []string{"a.txt"}},
		{name: "hidden traversal in target", path: "/a.txt", body: `{"action":"move","to":"other/../../escape.txt"}`, wantStatus: 400, present: []string{"a.txt"}},
		{name: "backslash traversal in target", path: "/a.txt", body: `{"action":"move","to":"..\\escape.txt"}`, wantStatus: 400, present: []string{"a.txt"}},
		{name: "traversal in source", path: "/../outside", body: `{"action":"move","to":"x"}`, wantStatus: 400},
		{name: "root as source", path: "/", body: `{"action":"move","to":"x"}`, wantStatus: 400},
		{name: "root as target", path: "/a.txt", body: `{"action":"move","to":"/"}`, wantStatus: 400, present: []string{"a.txt"}},
		{name: "empty target", path: "/a.txt", body: `{"action":"move","to":""}`, wantStatus: 400, present: []string{"a.txt"}},
		{name: "missing source", path: "/nope.txt", body: `{"action":"move","to":"x.txt"}`, wantStatus: 404, absent: []string{"x.txt"}},
		{name: "parent is a file", path: "/a.txt", body: `{"action":"move","to":"b.txt/a.txt"}`, wantStatus: 409, present: []string{"a.txt"}},
		{name: "unknown action", path: "/a.txt", body: `{"action":"copy","to":"x.txt"}`, wantStatus: 400, present: []string{"a.txt"}},
		{name: "invalid json", path: "/a.txt", body: `nope`, wantStatus: 400, present: []string{"a.txt"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, fsys := newMoveFixture(t)
			server := &servers.Server{}
			server.SetFileServer(fsys)

			r := gin.New()
			r.POST("/server/:serverId/file/*filename", func(c *gin.Context) {
				c.Set("program", server)
			}, postFile)

			req := httptest.NewRequest(http.MethodPost, "/server/test/file"+tt.path, strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			if w.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tt.wantStatus, w.Body.String())
			}
			for _, p := range tt.present {
				if !exists(root, p) {
					t.Errorf("%s should exist", p)
				}
			}
			for _, p := range tt.absent {
				if exists(root, p) {
					t.Errorf("%s should not exist", p)
				}
			}
			for p, want := range tt.content {
				got, err := os.ReadFile(filepath.Join(root, p))
				if err != nil || string(got) != want {
					t.Errorf("%s = %q (%v), want %q", p, got, err, want)
				}
			}
			if exists(filepath.Dir(root), "escape.txt") || exists(filepath.Dir(root), "outside") {
				t.Errorf("file escaped the server root")
			}
		})
	}
}

func TestCleanServerPath(t *testing.T) {
	tests := []struct {
		in   string
		want string
		ok   bool
	}{
		{"a.txt", "a.txt", true},
		{"/a/b/", "a/b", true},
		{"./a//b", "a/b", true},
		{"", "", false},
		{"/", "", false},
		{".", "", false},
		{"..", "", false},
		{"a/../b", "", false},
		{"a\\..\\b", "", false},
		{"a\x00b", "", false},
		{"..hidden", "..hidden", true},
		{"a\\b", "a\\b", true},
	}
	for _, tt := range tests {
		got, ok := cleanServerPath(tt.in)
		if got != tt.want || ok != tt.ok {
			t.Errorf("cleanServerPath(%q) = %q, %v; want %q, %v", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}
