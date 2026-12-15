package identity

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImagesSaveOpenRemove(t *testing.T) {
	root := filepath.Join(t.TempDir(), "images")
	images := &Images{Root: root}

	name, err := images.Save("abcd1234", ImageBanner, "png", []byte("data"))
	require.NoError(t, err)
	assert.True(t, ValidStoredName(name), name)
	assert.Equal(t, "png", StoredNameExt(name))
	assert.Len(t, StoredNameVersion(name), 16)
	assert.FileExists(t, filepath.Join(root, "servers", "abcd1234", name))

	//same content, same name
	again, err := images.Save("abcd1234", ImageBanner, "png", []byte("data"))
	require.NoError(t, err)
	assert.Equal(t, name, again)

	file, err := images.Open("abcd1234", name)
	require.NoError(t, err)
	content, err := io.ReadAll(file)
	_ = file.Close()
	require.NoError(t, err)
	assert.Equal(t, "data", string(content))

	_, err = images.Open("otherid1", name)
	assert.ErrorIs(t, err, ErrImageNotFound)

	require.NoError(t, images.Remove("abcd1234", name))
	_, err = images.Open("abcd1234", name)
	assert.ErrorIs(t, err, ErrImageNotFound)
	//removing again is fine
	assert.NoError(t, images.Remove("abcd1234", name))

	_, err = images.Save("abcd1234", ImageIcon, "gif", []byte("x"))
	require.NoError(t, err)
	require.NoError(t, images.RemoveServer("abcd1234"))
	assert.NoDirExists(t, filepath.Join(root, "servers", "abcd1234"))
}

func TestImagesRefuseBadInput(t *testing.T) {
	root := t.TempDir()
	images := &Images{Root: filepath.Join(root, "images")}

	_, err := images.Save("abcd1234", ImageBanner, "svg", []byte("<svg/>"))
	assert.ErrorIs(t, err, ErrImageType)
	_, err = images.Save("abcd1234", ImageKind("../x"), "png", []byte("x"))
	assert.ErrorIs(t, err, ErrImageKindInvalid)

	//a secret next to the images folder must never be reachable
	require.NoError(t, os.WriteFile(filepath.Join(root, "secret.png"), []byte("secret"), 0600))
	for _, name := range []string{"../secret.png", "../../secret.png", "banner-0123456789abcdef.svg", "/etc/passwd", "banner-0123456789abcdef.png/../../x"} {
		_, err = images.Open("abcd1234", name)
		assert.ErrorIs(t, err, ErrImageNotFound, name)
		assert.NoError(t, images.Remove("abcd1234", name), name)
	}
	assert.FileExists(t, filepath.Join(root, "secret.png"))
}

func TestImagesUnsafeServerIds(t *testing.T) {
	root := t.TempDir()
	images := &Images{Root: filepath.Join(root, "images")}

	for _, id := range []string{"../..", "..", "a/b", "/abs", "with space", ""} {
		t.Run(id, func(t *testing.T) {
			name, err := images.Save(id, ImageIcon, "png", []byte(id+"x"))
			require.NoError(t, err)
			file, err := images.Open(id, name)
			require.NoError(t, err)
			_ = file.Close()
			dir := serverDir(id)
			assert.Regexp(t, `^x[0-9a-f]{32}$`, dir)
			assert.FileExists(t, filepath.Join(root, "images", "servers", dir, name))
			assert.NoError(t, images.RemoveServer(id))
		})
	}
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "nothing may be written outside the images folder")
}

func TestStoredNames(t *testing.T) {
	tests := []struct {
		name  string
		valid bool
	}{
		{"banner-0123456789abcdef.png", true},
		{"icon-0123456789abcdef.webp", true},
		{"icon-0123456789abcdef.jpg", true},
		{"icon-0123456789abcdef.gif", true},
		{"icon-0123456789abcdef.svg", false},
		{"avatar-0123456789abcdef.png", false},
		{"icon-0123456789ABCDEF.png", false},
		{"icon-0123.png", false},
		{"../icon-0123456789abcdef.png", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.valid, ValidStoredName(tt.name))
		})
	}
}

func TestOpenWithoutRoot(t *testing.T) {
	images := &Images{Root: filepath.Join(t.TempDir(), "missing")}
	_, err := images.Open("abcd1234", "banner-0123456789abcdef.png")
	assert.ErrorIs(t, err, ErrImageNotFound)
	assert.NoError(t, images.Remove("abcd1234", "banner-0123456789abcdef.png"))
	assert.NoError(t, images.RemoveServer("abcd1234"))
}
