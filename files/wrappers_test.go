package files

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"golang.org/x/sys/unix"
)

func Test_fileModeFromStat(t *testing.T) {
	tests := []struct {
		name string
		mode uint32
		want os.FileMode
	}{
		{name: "regular file", mode: unix.S_IFREG | 0644, want: 0644},
		{name: "directory", mode: unix.S_IFDIR | 0755, want: os.ModeDir | 0755},
		{name: "symlink", mode: unix.S_IFLNK | 0777, want: os.ModeSymlink | 0777},
		{name: "fifo", mode: unix.S_IFIFO | 0600, want: os.ModeNamedPipe | 0600},
		{name: "socket", mode: unix.S_IFSOCK | 0700, want: os.ModeSocket | 0700},
		{name: "block device", mode: unix.S_IFBLK | 0660, want: os.ModeDevice | 0660},
		{name: "char device", mode: unix.S_IFCHR | 0666, want: os.ModeDevice | os.ModeCharDevice | 0666},
		{name: "setuid setgid sticky", mode: unix.S_IFREG | unix.S_ISUID | unix.S_ISGID | unix.S_ISVTX | 0755, want: os.ModeSetuid | os.ModeSetgid | os.ModeSticky | 0755},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, fileModeFromStat(tt.mode))
		})
	}
}

func Test_fileServer_Lstat_Mode(t *testing.T) {
	root := t.TempDir()
	if !assert.NoError(t, os.Mkdir(filepath.Join(root, "dir"), 0755)) {
		return
	}
	if !assert.NoError(t, os.WriteFile(filepath.Join(root, "file"), []byte("hello"), 0644)) {
		return
	}

	server, err := NewFileServer(root, os.Getuid(), os.Getgid(), false)
	if !assert.NoError(t, err) {
		return
	}
	defer server.Close()

	fi, err := server.Lstat("dir")
	if assert.NoError(t, err) {
		assert.True(t, fi.IsDir(), "directory should report IsDir")
		assert.Equal(t, os.FileMode(0755), fi.Mode().Perm())
	}

	fi, err = server.Lstat("file")
	if assert.NoError(t, err) {
		assert.False(t, fi.IsDir())
		assert.True(t, fi.Mode().IsRegular())
		assert.Equal(t, int64(5), fi.Size())
	}
}
