package target

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// TypeLocal stores archives in a folder on the panel host.
const TypeLocal = "local"

// LocalConfig configures a local target.
type LocalConfig struct {
	// Path is the absolute folder archives are written to. It is created if missing.
	Path string `json:"path"`
}

// Validate checks the config.
func (c LocalConfig) Validate() error {
	if c.Path == "" {
		return errors.New("path is required")
	}
	if !filepath.IsAbs(c.Path) {
		return errors.New("path must be absolute")
	}
	if filepath.Clean(c.Path) == "/" {
		return errors.New("path must not be the file system root")
	}
	return nil
}

// Local is a Target backed by a folder. All access goes through an os.Root, so neither keys nor
// symlinks inside the folder can reach files outside of it.
type Local struct {
	dir string
}

// NewLocal returns a local target for cfg.
func NewLocal(cfg LocalConfig) (*Local, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Local{dir: filepath.Clean(cfg.Path)}, nil
}

func (l *Local) Type() string { return TypeLocal }

func (l *Local) open() (*os.Root, error) {
	if err := os.MkdirAll(l.dir, 0700); err != nil {
		return nil, err
	}
	return os.OpenRoot(l.dir)
}

func osPath(key string) string {
	return filepath.FromSlash(key)
}

func randomSuffix() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (l *Local) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	key, err := CleanKey(key, false)
	if err != nil {
		return err
	}
	root, err := l.open()
	if err != nil {
		return err
	}
	defer root.Close()

	dir, name := SplitKey(key)
	if dir != "" {
		if err = root.MkdirAll(osPath(dir), 0700); err != nil {
			return err
		}
	}
	partial := osPath(JoinKey(dir, "."+name+".partial-"+randomSuffix()))
	f, err := root.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, &ctxReader{ctx: ctx, r: r})
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && size >= 0 && n != size {
		err = fmt.Errorf("short write: got %d of %d bytes", n, size)
	}
	if err != nil {
		_ = root.Remove(partial)
		return err
	}
	if err = root.Rename(partial, osPath(key)); err != nil {
		_ = root.Remove(partial)
		return err
	}
	return nil
}

func (l *Local) Get(_ context.Context, key string) (io.ReadCloser, int64, error) {
	key, err := CleanKey(key, false)
	if err != nil {
		return nil, 0, err
	}
	root, err := l.open()
	if err != nil {
		return nil, 0, err
	}
	defer root.Close()
	f, err := root.Open(osPath(key))
	if err != nil {
		return nil, 0, mapNotExist(err)
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, err
	}
	if !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, 0, ErrNotFound
	}
	return f, fi.Size(), nil
}

func (l *Local) Stat(_ context.Context, key string) (Object, error) {
	key, err := CleanKey(key, false)
	if err != nil {
		return Object{}, err
	}
	root, err := l.open()
	if err != nil {
		return Object{}, err
	}
	defer root.Close()
	fi, err := root.Lstat(osPath(key))
	if err != nil {
		return Object{}, mapNotExist(err)
	}
	if !fi.Mode().IsRegular() {
		return Object{}, ErrNotFound
	}
	return Object{Key: key, Size: fi.Size(), ModTime: fi.ModTime()}, nil
}

func (l *Local) List(_ context.Context, prefix string) ([]Object, error) {
	prefix, err := CleanKey(prefix, true)
	if err != nil {
		return nil, err
	}
	root, err := l.open()
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dirName := "."
	if prefix != "" {
		dirName = osPath(prefix)
	}
	d, err := root.Open(dirName)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return []Object{}, nil
		}
		return nil, err
	}
	defer d.Close()
	entries, err := d.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	result := make([]Object, 0, len(entries))
	for _, e := range entries {
		if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		result = append(result, Object{Key: JoinKey(prefix, e.Name()), Size: info.Size(), ModTime: info.ModTime()})
	}
	return result, nil
}

func (l *Local) Delete(_ context.Context, key string) error {
	key, err := CleanKey(key, false)
	if err != nil {
		return err
	}
	root, err := l.open()
	if err != nil {
		return err
	}
	defer root.Close()
	err = root.Remove(osPath(key))
	if err != nil && errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func (l *Local) Test(ctx context.Context) error {
	key := ".fugu-probe-" + randomSuffix()
	root, err := l.open()
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := root.OpenFile(key, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write([]byte("fugu"))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if rerr := root.Remove(key); err == nil {
		err = rerr
	}
	return err
}

func mapNotExist(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNotFound
	}
	return err
}

// ctxReader stops a copy when ctx is cancelled.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
