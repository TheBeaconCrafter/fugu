package backup

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// MovedPath is a restore target that was renamed out of the way instead of being cleared.
type MovedPath struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// replacedSuffix is appended (with a timestamp) to paths moved aside.
const replacedSuffix = ".replaced-"

// rename is os.Rename; tests replace it to simulate a cross-device target.
var rename = os.Rename

// asidePath returns a free "<p>.replaced-<stamp>[-n]" name next to p.
func asidePath(p, stamp string) string {
	dest := p + replacedSuffix + stamp
	for i := 1; ; i++ {
		if _, err := os.Lstat(dest); os.IsNotExist(err) {
			return dest
		}
		dest = fmt.Sprintf("%s%s%s-%d", p, replacedSuffix, stamp, i)
	}
}

// moveAside renames every path of wipe to "<path>.replaced-<timestamp>" on the same
// filesystem, which takes no time and no space and deletes nothing. Folders are recreated
// empty with their old mode and owner (a data root is often the service user's home). A
// folder target that is a symlink keeps the link; the folder it points to is moved.
//
// Paths that cannot be renamed (another filesystem, a mount point) are returned in failed
// and left untouched; the caller backs them up instead.
func moveAside(wipe []string, dirTargets map[string]bool, logf func(string, ...interface{})) (moved []MovedPath, failed []string, err error) {
	stamp := time.Now().UTC().Format("20060102T150405Z")
	paths := append([]string(nil), wipe...)
	// parents first: whatever lies below a moved folder moves with it
	sort.SliceStable(paths, func(i, j int) bool { return len(paths[i]) < len(paths[j]) })
	for _, w := range paths {
		if movedCovers(moved, w) {
			continue
		}
		p := w
		if dirTargets[w] {
			if fi, err := os.Lstat(w); err == nil && fi.Mode()&os.ModeSymlink != 0 {
				if real, err := filepath.EvalSymlinks(w); err == nil {
					p = real
				}
			}
		}
		fi, err := os.Lstat(p)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return moved, failed, err
		}
		dest := asidePath(p, stamp)
		if err := rename(p, dest); err != nil {
			logf("cannot move %s aside: %v", p, err)
			failed = append(failed, w)
			continue
		}
		moved = append(moved, MovedPath{From: p, To: dest})
		logf("moved %s aside to %s", p, dest)
		if fi.IsDir() {
			if err := os.Mkdir(p, fi.Mode().Perm()); err != nil {
				return moved, failed, fmt.Errorf("recreating %s: %w", p, err)
			}
			// Mkdir applies the umask
			if err := os.Chmod(p, fi.Mode().Perm()|fi.Mode()&os.ModeSticky); err != nil {
				return moved, failed, err
			}
			if uid, gid, ok := fileOwner(fi); ok && canChown() {
				if err := os.Lchown(p, uid, gid); err != nil {
					return moved, failed, err
				}
			}
		}
	}
	synced := map[string]bool{}
	for _, m := range moved {
		if dir := filepath.Dir(m.From); !synced[dir] {
			synced[dir] = true
			if err := syncDir(dir); err != nil {
				return moved, failed, err
			}
		}
	}
	return moved, failed, nil
}

// movedCovers reports whether p was moved aside, itself or with a parent folder.
func movedCovers(moved []MovedPath, p string) bool {
	for _, m := range moved {
		if _, in := within(m.From, p); in {
			return true
		}
	}
	return false
}
