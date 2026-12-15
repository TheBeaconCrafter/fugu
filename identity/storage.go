package identity

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/pufferpanel/pufferpanel/v3/config"
)

// Images stores sanitized images below a root folder:
//
//	<root>/servers/<server dir>/<kind>-<sha256 prefix>.<ext>
//
// Every file access goes through an os.Root, so a crafted name can never
// leave the folder, and only names produced by Save are accepted back.
type Images struct {
	Root string
}

// DefaultImages stores images in panel.data.images.
func DefaultImages() *Images {
	return &Images{Root: config.PanelImagesFolder.Value()}
}

var storedNamePattern = regexp.MustCompile(`^(banner|icon)-[0-9a-f]{16}\.(png|jpg|gif|webp)$`)
var safeIdPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

var ErrImageNotFound = errors.New("image not found")

// ValidStoredName reports whether name looks like a file name Save produced.
func ValidStoredName(name string) bool {
	return storedNamePattern.MatchString(name)
}

// StoredNameExt returns the extension of a stored file name.
func StoredNameExt(name string) string {
	return name[strings.LastIndexByte(name, '.')+1:]
}

// StoredNameVersion returns the content hash part of a stored file name, used
// as cache buster and ETag.
func StoredNameVersion(name string) string {
	dash := strings.IndexByte(name, '-')
	dot := strings.LastIndexByte(name, '.')
	if dash < 0 || dot < dash {
		return ""
	}
	return name[dash+1 : dot]
}

// serverDir maps a server identifier to its folder name. Identifiers are
// normally short hex strings and are used as is; anything else (the API
// allows arbitrary identifiers on create) is hashed.
func serverDir(serverId string) string {
	if safeIdPattern.MatchString(serverId) {
		return serverId
	}
	sum := sha256.Sum256([]byte(serverId))
	return "x" + hex.EncodeToString(sum[:16])
}

func (s *Images) open() (*os.Root, error) {
	if err := os.MkdirAll(s.Root, 0750); err != nil {
		return nil, err
	}
	return os.OpenRoot(s.Root)
}

// Save writes sanitized image data and returns the stored file name.
func (s *Images) Save(serverId string, kind ImageKind, ext string, data []byte) (string, error) {
	if _, ok := imageLimits[kind]; !ok {
		return "", ErrImageKindInvalid
	}
	if _, ok := ContentTypes[ext]; !ok {
		return "", ErrImageType
	}
	sum := sha256.Sum256(data)
	name := string(kind) + "-" + hex.EncodeToString(sum[:8]) + "." + ext

	root, err := s.open()
	if err != nil {
		return "", err
	}
	defer root.Close()

	dir := filepath.Join("servers", serverDir(serverId))
	if err = root.MkdirAll(dir, 0750); err != nil {
		return "", err
	}

	target := filepath.Join(dir, name)
	tmp := target + ".tmp"
	file, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0640)
	if err != nil {
		return "", err
	}
	_, err = file.Write(data)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = root.Rename(tmp, target)
	}
	if err != nil {
		_ = root.Remove(tmp)
		return "", err
	}
	return name, nil
}

// Open opens a stored image. The caller closes the file.
func (s *Images) Open(serverId, name string) (*os.File, error) {
	if !ValidStoredName(name) {
		return nil, ErrImageNotFound
	}
	root, err := os.OpenRoot(s.Root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, ErrImageNotFound
		}
		return nil, err
	}
	defer root.Close()
	file, err := root.Open(filepath.Join("servers", serverDir(serverId), name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrImageNotFound
	}
	return file, err
}

// Remove deletes a stored image. Unknown names and missing files are ignored.
func (s *Images) Remove(serverId, name string) error {
	if !ValidStoredName(name) {
		return nil
	}
	root, err := os.OpenRoot(s.Root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	defer root.Close()
	err = root.Remove(filepath.Join("servers", serverDir(serverId), name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// RemoveServer deletes every stored image of a server.
func (s *Images) RemoveServer(serverId string) error {
	root, err := os.OpenRoot(s.Root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	defer root.Close()
	return root.RemoveAll(filepath.Join("servers", serverDir(serverId)))
}
