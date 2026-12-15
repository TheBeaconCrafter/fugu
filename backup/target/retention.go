package target

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"io"
	"regexp"
	"sort"
	"time"
)

// archiveTimeLayout is the timestamp at the start of every archive name written by Fugu.
const archiveTimeLayout = "20060102T150405Z"

var archiveNamePattern = regexp.MustCompile(`^(\d{8}T\d{6}Z)-[A-Za-z0-9_-]+\.[A-Za-z0-9.]+$`)

// ArchiveName builds the name of an archive created at t: "<UTC timestamp>-<id>.<ext>".
// Retention only ever touches objects whose name has this form.
func ArchiveName(t time.Time, id, ext string) string {
	return t.UTC().Format(archiveTimeLayout) + "-" + id + "." + ext
}

// ParseArchiveTime returns the creation time encoded in an archive name.
func ParseArchiveTime(name string) (time.Time, bool) {
	m := archiveNamePattern.FindStringSubmatch(name)
	if m == nil {
		return time.Time{}, false
	}
	t, err := time.Parse(archiveTimeLayout, m[1])
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// Retention says which archives to keep. Zero values disable a rule.
type Retention struct {
	// KeepLast keeps the newest N archives.
	KeepLast int
	// MaxAge deletes archives older than this. The newest archive is always kept, so a
	// schedule that keeps failing never ends up without any backup.
	MaxAge time.Duration
}

// Enabled reports whether any rule is set.
func (r Retention) Enabled() bool {
	return r.KeepLast > 0 || r.MaxAge > 0
}

// Expired returns the objects retention deletes, oldest first. Objects whose name does not
// follow ArchiveName are never returned.
func (r Retention) Expired(objs []Object, now time.Time) []Object {
	dated := make([]Object, 0, len(objs))
	times := make(map[string]time.Time, len(objs))
	for _, o := range objs {
		_, name := SplitKey(o.Key)
		if t, ok := ParseArchiveTime(name); ok {
			dated = append(dated, o)
			times[o.Key] = t
		}
	}
	return ExpiredBy(dated, func(o Object) time.Time { return times[o.Key] }, r, now)
}

// ExpiredBy applies retention to any list of items with a creation time and returns the items
// to delete, oldest first. The newest item is always kept.
func ExpiredBy[T any](items []T, at func(T) time.Time, r Retention, now time.Time) []T {
	if !r.Enabled() || len(items) == 0 {
		return nil
	}
	list := make([]T, len(items))
	copy(list, items)
	// newest first; ties keep their input order
	sort.SliceStable(list, func(i, j int) bool {
		return at(list[i]).After(at(list[j]))
	})
	var expired []T
	for i, item := range list {
		if i == 0 {
			continue
		}
		if r.KeepLast > 0 && i >= r.KeepLast {
			expired = append(expired, item)
			continue
		}
		if r.MaxAge > 0 && now.Sub(at(item)) > r.MaxAge {
			expired = append(expired, item)
		}
	}
	// oldest first
	for i, j := 0, len(expired)-1; i < j; i, j = i+1, j-1 {
		expired[i], expired[j] = expired[j], expired[i]
	}
	return expired
}

// Prune applies retention to the archives in prefix and returns the deleted keys.
func Prune(ctx context.Context, t Target, prefix string, r Retention, now time.Time) ([]string, error) {
	if !r.Enabled() {
		return nil, nil
	}
	objs, err := t.List(ctx, prefix)
	if err != nil {
		return nil, err
	}
	var deleted []string
	for _, o := range r.Expired(objs, now) {
		if err = t.Delete(ctx, o.Key); err != nil {
			return deleted, err
		}
		deleted = append(deleted, o.Key)
	}
	return deleted, nil
}

// ValidateTarGz reads a complete tar.gz stream and fails if it is truncated or corrupt (the
// gzip trailer carries a CRC32 of the whole content).
func ValidateTarGz(r io.Reader) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		_, err = tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if _, err = io.Copy(io.Discard, tr); err != nil {
			return err
		}
	}
	_, err = io.Copy(io.Discard, gz)
	return err
}
