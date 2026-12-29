package pufferpanel

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/files"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func Test_parseDispositionHeader(t *testing.T) {
	tests := []struct {
		name string
		args string
		want string
	}{
		{
			name: "simple",
			args: "attachment; filename=\"example.zip\"",
			want: "example.zip",
		},
		{
			name: "simple with just filename",
			args: "filename=\"example.zip\"",
			want: "example.zip",
		},
		{
			name: "nothing",
			args: "",
			want: "",
		},
		{
			name: "empty",
			args: "filename=",
			want: "",
		},
		{
			name: "no value",
			args: "attachment; filename",
			want: "",
		},
		{
			name: "semicolon in name",
			args: "attachment; filename=\"a;b.zip\"",
			want: "a;b.zip",
		},
		{
			name: "encoded",
			args: "Attachment; FileName*=UTF-8''my%20pack.zip",
			want: "my pack.zip",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equalf(t, tt.want, parseDispositionHeader(tt.args), "parseDispositionHeader(%v)", tt.args)
		})
	}
}

func TestDownloadFile(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/files/plain.jar", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("new")) })
	mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/files/plain.jar", http.StatusFound)
	})
	mux.HandleFunc("/named", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="../../sub/evil.jar"`)
		_, _ = w.Write([]byte("new"))
	})
	mux.HandleFunc("/bad-header.jar", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Disposition", "attachment; filename")
		_, _ = w.Write([]byte("new"))
	})
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("new")) })
	server := httptest.NewServer(mux)
	defer server.Close()

	tests := []struct {
		name     string
		path     string
		fileName string
		want     string
		wantErr  bool
	}{
		{name: "name from url", path: "/files/plain.jar?x=1", want: "plain.jar"},
		{name: "name after redirect", path: "/redirect", want: "plain.jar"},
		{name: "header can not pick a folder", path: "/named", want: "evil.jar"},
		{name: "broken header", path: "/bad-header.jar", want: "bad-header.jar"},
		{name: "given name", path: "/files/plain.jar", fileName: "server.jar", want: "server.jar"},
		{name: "no name", path: "/", wantErr: true},
		{name: "error status", path: "/missing.jar", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			//an existing file must survive a failed download
			require.NoError(t, os.WriteFile(filepath.Join(dir, "missing.jar"), []byte("old"), 0644))
			fs, err := files.NewFileServer(dir, os.Getuid(), os.Getgid(), false)
			require.NoError(t, err)
			defer fs.Close()
			env := &Environment{ConsoleBuffer: CreateCache(), ConsoleTracker: CreateTracker()}

			err = DownloadFile(server.URL+tt.path, fs, tt.fileName, env)

			old, readErr := os.ReadFile(filepath.Join(dir, "missing.jar"))
			require.NoError(t, readErr)
			assert.Equal(t, "old", string(old))
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			got, err := os.ReadFile(filepath.Join(dir, tt.want))
			require.NoError(t, err)
			assert.Equal(t, "new", string(got))
		})
	}
}

func TestDownloadFile_NoTotalTimeout(t *testing.T) {
	assert.Zero(t, fileClient.Timeout, "large downloads take longer than any fixed total timeout")
}

func TestDownloadFile_SymlinkCanNotEscape(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("new")) }))
	defer server.Close()

	outside := filepath.Join(t.TempDir(), "outside")
	require.NoError(t, os.WriteFile(outside, []byte("old"), 0644))
	dir := t.TempDir()
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "a.jar")))
	fs, err := files.NewFileServer(dir, os.Getuid(), os.Getgid(), false)
	require.NoError(t, err)
	defer fs.Close()
	env := &Environment{ConsoleBuffer: CreateCache(), ConsoleTracker: CreateTracker()}

	assert.Error(t, DownloadFile(server.URL+"/a.jar", fs, "", env))
	got, err := os.ReadFile(outside)
	require.NoError(t, err)
	assert.Equal(t, "old", string(got))
}
