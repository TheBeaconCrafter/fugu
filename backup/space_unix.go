//go:build linux || darwin

package backup

import (
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// statDiskFree returns the bytes available to unprivileged users and the device id of the
// filesystem that holds p, or would hold it (the nearest existing parent is used).
func statDiskFree(p string) (free uint64, dev uint64, err error) {
	p = filepath.Clean(p)
	for {
		var st unix.Stat_t
		if err = unix.Stat(p, &st); err == nil {
			var fs unix.Statfs_t
			if err = unix.Statfs(p, &fs); err != nil {
				return 0, 0, err
			}
			return uint64(fs.Bavail) * uint64(fs.Bsize), uint64(st.Dev), nil
		}
		if !os.IsNotExist(err) {
			return 0, 0, err
		}
		parent := filepath.Dir(p)
		if parent == p {
			return 0, 0, err
		}
		p = parent
	}
}

// allocated returns the device of fi, the bytes allocated for it and its link count.
func allocated(fi os.FileInfo) (dev uint64, bytes uint64, links uint64, ok bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, 0, false
	}
	return uint64(st.Dev), uint64(st.Blocks) * 512, uint64(st.Nlink), true
}
