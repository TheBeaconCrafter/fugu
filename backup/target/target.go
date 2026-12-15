// Package target stores backup archives on backup targets (a local folder, a WebDAV share, ...).
//
// A Target is a flat key/value store of archives. Keys are relative, slash separated paths made
// of safe segments (see CleanKey), so no target implementation ever sees "..", absolute paths or
// odd characters. New target types (S3, SFTP, ...) only need to implement Target and register a
// Factory in Types.
package target

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

// ErrNotFound is returned by Stat, Get and Delete implementations for missing objects.
var ErrNotFound = errors.New("object not found")

// ErrInvalidKey is returned for keys that are not made of safe segments.
var ErrInvalidKey = errors.New("invalid object key")

// ErrUnknownType is returned for unknown target types.
var ErrUnknownType = errors.New("unknown backup target type")

// Object describes a stored archive.
type Object struct {
	Key     string
	Size    int64
	ModTime time.Time
}

// Target is a place backup archives are stored.
type Target interface {
	// Type is the target type, e.g. "local" or "webdav".
	Type() string
	// Put stores r under key. size is the number of bytes r yields, or -1 if unknown.
	// Implementations must not leave a complete-looking object behind when r fails.
	Put(ctx context.Context, key string, r io.Reader, size int64) error
	// Get opens the object for reading and returns its size (-1 if unknown).
	Get(ctx context.Context, key string) (io.ReadCloser, int64, error)
	// Stat returns the object's metadata or ErrNotFound.
	Stat(ctx context.Context, key string) (Object, error)
	// List returns the objects (not folders) directly inside the folder prefix.
	// A missing folder yields an empty list.
	List(ctx context.Context, prefix string) ([]Object, error)
	// Delete removes the object. Deleting a missing object is not an error.
	Delete(ctx context.Context, key string) error
	// Test checks that the target is reachable and writable.
	Test(ctx context.Context) error
}

var segmentPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,200}$`)

// CleanKey validates a slash separated key (or folder prefix) and returns it without leading
// or trailing slashes. Every segment must start with an ASCII letter or digit and contain only
// letters, digits, '.', '_' and '-'; ".." is never allowed. An empty key is only valid when
// allowEmpty is set (the root folder of a target).
func CleanKey(key string, allowEmpty bool) (string, error) {
	key = strings.Trim(key, "/")
	if key == "" {
		if allowEmpty {
			return "", nil
		}
		return "", ErrInvalidKey
	}
	for _, seg := range strings.Split(key, "/") {
		if !segmentPattern.MatchString(seg) || strings.Contains(seg, "..") {
			return "", fmt.Errorf("%w: %q", ErrInvalidKey, key)
		}
	}
	return key, nil
}

// JoinKey joins key segments with '/'.
func JoinKey(parts ...string) string {
	nonEmpty := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.Trim(p, "/")
		if p != "" {
			nonEmpty = append(nonEmpty, p)
		}
	}
	return strings.Join(nonEmpty, "/")
}

// SplitKey returns the folder and the file name of a key.
func SplitKey(key string) (string, string) {
	i := strings.LastIndex(key, "/")
	if i < 0 {
		return "", key
	}
	return key[:i], key[i+1:]
}
