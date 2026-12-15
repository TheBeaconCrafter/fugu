package files

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestFileServer_ReadDirStat(t *testing.T) {
	root := t.TempDir()
	server, err := NewFileServer(root, 0, 0, false)
	require.NoError(t, err)
	t.Cleanup(func() { _ = server.Close() })

	dir := filepath.Join(root, "list")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "folder"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "file.txt"), []byte("hello"), 0644))
	mtime := time.Unix(1700000000, 0)
	require.NoError(t, os.Chtimes(filepath.Join(dir, "file.txt"), mtime, mtime))
	require.NoError(t, os.Symlink("file.txt", filepath.Join(dir, "link")))
	require.NoError(t, os.Symlink("/etc/passwd", filepath.Join(dir, "escape")))
	//opening a fifo for reading blocks until there is a writer, listing must not
	require.NoError(t, unix.Mkfifo(filepath.Join(dir, "pipe"), 0644))

	done := make(chan struct{})
	var infos []fs.FileInfo
	go func() {
		defer close(done)
		infos, err = server.(*fileServer).ReadDirStat("list")
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("ReadDirStat blocked")
	}
	require.NoError(t, err)

	byName := map[string]fs.FileInfo{}
	for _, v := range infos {
		byName[v.Name()] = v
	}
	require.Len(t, byName, 5)

	assert.True(t, byName["folder"].IsDir())
	assert.False(t, byName["file.txt"].IsDir())
	assert.Equal(t, int64(5), byName["file.txt"].Size())
	assert.Equal(t, mtime.Unix(), byName["file.txt"].ModTime().Unix())
	assert.True(t, byName["file.txt"].Mode().IsRegular())
	//symlinks are reported as symlinks, not as what they point to
	assert.NotZero(t, byName["link"].Mode()&fs.ModeSymlink)
	assert.NotZero(t, byName["escape"].Mode()&fs.ModeSymlink)
	assert.NotZero(t, byName["pipe"].Mode()&fs.ModeNamedPipe)

	//same entries and order as ReadDir
	entries, err := server.ReadDir("list")
	require.NoError(t, err)
	require.Len(t, entries, len(infos))
	for i := range entries {
		assert.Equal(t, entries[i].Name(), infos[i].Name())
		assert.Equal(t, entries[i].IsDir(), infos[i].IsDir())
	}

	_, err = server.(*fileServer).ReadDirStat("missing")
	assert.Error(t, err)

	//paths are resolved within the root, like every other call
	rootInfos, err := server.(*fileServer).ReadDirStat("../../..")
	require.NoError(t, err)
	require.Len(t, rootInfos, 1)
	assert.Equal(t, "list", rootInfos[0].Name())
}

// BenchmarkFileServerListing lists a folder with 500 files with the size and modification time of each, the way
// the file manager did (ReadDir + Stat per file) and with ReadDirStat.
func BenchmarkFileServerListing(b *testing.B) {
	root := b.TempDir()
	server, err := NewFileServer(root, 0, 0, false)
	require.NoError(b, err)
	b.Cleanup(func() { _ = server.Close() })
	require.NoError(b, os.MkdirAll(filepath.Join(root, "world", "region"), 0755))
	for i := 0; i < 500; i++ {
		require.NoError(b, os.WriteFile(filepath.Join(root, "world", "region", fmt.Sprintf("r.%d.0.mca", i)), []byte("data"), 0644))
	}

	b.Run("ReadDir+Stat", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			entries, err := server.ReadDir("world/region")
			if err != nil {
				b.Fatal(err)
			}
			for _, e := range entries {
				if _, err = server.Stat(filepath.Join("world/region", e.Name())); err != nil {
					b.Fatal(err)
				}
			}
		}
	})

	b.Run("ReadDirStat", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			infos, err := server.(*fileServer).ReadDirStat("world/region")
			if err != nil || len(infos) != 500 {
				b.Fatal(err)
			}
		}
	})
}
