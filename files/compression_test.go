package files

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompressAndExtractRoundTrip(t *testing.T) {
	for _, ext := range []string{".tar.gz", ".zip", ".tar", ".tar.zst"} {
		t.Run(ext, func(t *testing.T) {
			srcDir := t.TempDir()
			dstDir := t.TempDir()
			backupDir := t.TempDir()

			require.NoError(t, os.MkdirAll(filepath.Join(srcDir, "sub"), 0755))
			require.NoError(t, os.WriteFile(filepath.Join(srcDir, "hello.txt"), []byte("hello world"), 0644))
			require.NoError(t, os.WriteFile(filepath.Join(srcDir, "sub", "nested.txt"), []byte("nested data"), 0644))

			srcFS, err := NewFileServer(srcDir, -1, -1, false)
			require.NoError(t, err)
			defer srcFS.Close()

			backupFS, err := NewFileServer(backupDir, -1, -1, false)
			require.NoError(t, err)
			defer backupFS.Close()

			dstFS, err := NewFileServer(dstDir, -1, -1, false)
			require.NoError(t, err)
			defer dstFS.Close()

			archiveName := "test" + ext
			// Full server backup style ("." -> single root folder)
			require.NoError(t, Compress(srcFS, backupFS, archiveName, []string{"."}))

			// Extract with skipRoot=true into dstFS
			require.NoError(t, Extract(backupFS, archiveName, dstFS, "/", "*", true, nil))

			got, err := os.ReadFile(filepath.Join(dstDir, "hello.txt"))
			require.NoError(t, err)
			assert.Equal(t, "hello world", string(got))

			got, err = os.ReadFile(filepath.Join(dstDir, "sub", "nested.txt"))
			require.NoError(t, err)
			assert.Equal(t, "nested data", string(got))

			// Archive specific items into the same FileServer
			require.NoError(t, Compress(srcFS, srcFS, "partial"+ext, []string{"hello.txt", "sub"}))
			partDir := t.TempDir()
			partFS, err := NewFileServer(partDir, -1, -1, false)
			require.NoError(t, err)
			defer partFS.Close()
			require.NoError(t, Extract(srcFS, "partial"+ext, partFS, "/", "*", false, nil))

			got, err = os.ReadFile(filepath.Join(partDir, "hello.txt"))
			require.NoError(t, err)
			assert.Equal(t, "hello world", string(got))
			got, err = os.ReadFile(filepath.Join(partDir, "sub", "nested.txt"))
			require.NoError(t, err)
			assert.Equal(t, "nested data", string(got))
		})
	}
}

func TestCompressNestedFoldersAndExistingTarget(t *testing.T) {
	for _, ext := range []string{".tar.gz", ".zip"} {
		t.Run(ext, func(t *testing.T) {
			srcDir := t.TempDir()
			deep := filepath.Join(srcDir, "world", "region one", "ünï #%?")
			require.NoError(t, os.MkdirAll(deep, 0755))
			require.NoError(t, os.WriteFile(filepath.Join(deep, "r.0.0.mca"), []byte("chunk"), 0644))
			require.NoError(t, os.MkdirAll(filepath.Join(srcDir, "world", "empty"), 0755))

			srcFS, err := NewFileServer(srcDir, -1, -1, false)
			require.NoError(t, err)
			defer srcFS.Close()

			require.NoError(t, Compress(srcFS, srcFS, "out/world"+ext, []string{"world"}))

			// an existing target is never overwritten (upstream refused as well) and stays intact
			require.NoError(t, os.WriteFile(filepath.Join(srcDir, "keep"+ext), []byte("mine"), 0644))
			require.Error(t, Compress(srcFS, srcFS, "keep"+ext, []string{"world"}))
			got, err := os.ReadFile(filepath.Join(srcDir, "keep"+ext))
			require.NoError(t, err)
			assert.Equal(t, "mine", string(got))

			dstDir := t.TempDir()
			dstFS, err := NewFileServer(dstDir, -1, -1, false)
			require.NoError(t, err)
			defer dstFS.Close()
			require.NoError(t, Extract(srcFS, "out/world"+ext, dstFS, "restored", "*", false, nil))

			got, err = os.ReadFile(filepath.Join(dstDir, "restored", "world", "region one", "ünï #%?", "r.0.0.mca"))
			require.NoError(t, err)
			assert.Equal(t, "chunk", string(got))
			fi, err := os.Stat(filepath.Join(dstDir, "restored", "world", "empty"))
			require.NoError(t, err)
			assert.True(t, fi.IsDir())
		})
	}
}

func TestCompressBlocksSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	srvDir := filepath.Join(root, "srv")
	outsideDir := filepath.Join(root, "outside")
	require.NoError(t, os.MkdirAll(filepath.Join(srvDir, "sub"), 0755))
	require.NoError(t, os.MkdirAll(outsideDir, 0755))

	secretPath := filepath.Join(outsideDir, "secret.txt")
	require.NoError(t, os.WriteFile(secretPath, []byte("TOP_SECRET"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(srvDir, "sub", "ok.txt"), []byte("ok"), 0644))

	// Symlink pointing outside server root (directory and file symlinks)
	require.NoError(t, os.Symlink(outsideDir, filepath.Join(srvDir, "escape_dir")))
	require.NoError(t, os.Symlink(secretPath, filepath.Join(srvDir, "escape_file")))
	require.NoError(t, os.Symlink(secretPath, filepath.Join(srvDir, "sub", "nested_escape")))

	fs, err := NewFileServer(srvDir, -1, -1, false)
	require.NoError(t, err)
	defer fs.Close()

	// 1. Archiving through an escaping directory symlink must fail
	err = Compress(fs, fs, "leak1.tar.gz", []string{"escape_dir/secret.txt"})
	require.Error(t, err)
	assert.NoFileExists(t, filepath.Join(srvDir, "leak1.tar.gz"))

	// 2. Archiving an escaping file symlink directly must fail
	err = Compress(fs, fs, "leak2.tar.gz", []string{"escape_file"})
	require.Error(t, err)

	// 3. Archiving to a target inside an escaping symlink must fail and not overwrite outside
	err = Compress(fs, fs, "escape_dir/pwn.tar.gz", []string{"sub/ok.txt"})
	require.Error(t, err)
	assert.NoFileExists(t, filepath.Join(outsideDir, "pwn.tar.gz"))

	// 4. Archiving to a symlink pointing at an outside file must not overwrite it
	err = Compress(fs, fs, "escape_file", []string{"sub/ok.txt"})
	require.Error(t, err)
	secretNow, err := os.ReadFile(secretPath)
	require.NoError(t, err)
	assert.Equal(t, "TOP_SECRET", string(secretNow))

	// 5. Archiving a directory containing a nested escaping symlink must skip the symlink and not leak secret
	require.NoError(t, Compress(fs, fs, "clean.tar.gz", []string{"sub"}))
	raw, err := os.ReadFile(filepath.Join(srvDir, "clean.tar.gz"))
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "TOP_SECRET")
	// Double-check decompressed entries
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	require.NoError(t, err)
	defer gz.Close()
	tr := tar.NewReader(gz)
	var names []string
	for {
		hdr, err := tr.Next()
		if err != nil {
			break
		}
		names = append(names, hdr.Name)
		assert.NotContains(t, hdr.Name, "nested_escape")
	}
	assert.Contains(t, names, "sub/ok.txt")

	// 6. Parent traversal in source or target rejected
	assert.ErrorIs(t, Compress(fs, fs, "../outside.tar.gz", []string{"sub/ok.txt"}), ErrInvalidAccess)
	assert.ErrorIs(t, Compress(fs, fs, "ok.tar.gz", []string{"../outside/secret.txt"}), ErrInvalidAccess)
}

func TestExtractBlocksSymlinkAndZipSlip(t *testing.T) {
	root := t.TempDir()
	srvDir := filepath.Join(root, "srv")
	outsideDir := filepath.Join(root, "outside")
	require.NoError(t, os.MkdirAll(filepath.Join(srvDir, "sub"), 0755))
	require.NoError(t, os.MkdirAll(outsideDir, 0755))

	// Create an archive outside the server root and symlink to it from inside srvDir
	outsideTar := filepath.Join(outsideDir, "outside.tar.gz")
	writeTarGz(t, outsideTar, map[string]string{"leaked.txt": "FROM_OUTSIDE"}, 0644)
	require.NoError(t, os.Symlink(outsideTar, filepath.Join(srvDir, "link.tar.gz")))
	require.NoError(t, os.Symlink(outsideDir, filepath.Join(srvDir, "linkdir")))

	fs, err := NewFileServer(srvDir, -1, -1, false)
	require.NoError(t, err)
	defer fs.Close()

	// Extracting through symlinked file or symlinked directory must fail
	assert.Error(t, Extract(fs, "link.tar.gz", fs, "/", "*", false, nil))
	assert.Error(t, Extract(fs, "linkdir/outside.tar.gz", fs, "/", "*", false, nil))
	assert.NoFileExists(t, filepath.Join(srvDir, "leaked.txt"))

	// Extracting an archive with ../ zip slip into a subdirectory must fail and not write outside sub
	slipTar := filepath.Join(srvDir, "slip.tar.gz")
	writeTarGz(t, slipTar, map[string]string{"../escaped.txt": "pwned"}, 0644)
	err = Extract(fs, "slip.tar.gz", fs, "sub", "*", false, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), ErrInvalidAccess.Error())
	assert.NoFileExists(t, filepath.Join(srvDir, "escaped.txt"))

	// Extracting a setuid file must strip setuid/setgid bits
	suidTar := filepath.Join(srvDir, "suid.tar.gz")
	writeTarGz(t, suidTar, map[string]string{"bin": "data"}, 04755)
	require.NoError(t, Extract(fs, "suid.tar.gz", fs, "sub", "*", false, nil))
	fi, err := os.Stat(filepath.Join(srvDir, "sub", "bin"))
	require.NoError(t, err)
	assert.Zero(t, fi.Mode()&(os.ModeSetuid|os.ModeSetgid))
}

func writeTarGz(t *testing.T, dest string, files map[string]string, mode int64) {
	t.Helper()
	f, err := os.Create(dest)
	require.NoError(t, err)
	defer f.Close()
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)
	for name, body := range files {
		require.NoError(t, tw.WriteHeader(&tar.Header{
			Name:     name,
			Mode:     mode,
			Size:     int64(len(body)),
			Typeflag: tar.TypeReg,
		}))
		_, err = tw.Write([]byte(body))
		require.NoError(t, err)
	}
	require.NoError(t, tw.Close())
	require.NoError(t, gw.Close())
}
