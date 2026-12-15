//go:build unix

package backup

import (
	"os"
	"syscall"
)

// fileOwner returns the numeric owner of fi.
func fileOwner(fi os.FileInfo) (uid, gid int, ok bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return int(st.Uid), int(st.Gid), true
}

// canChown reports whether this process may give files away to other users.
func canChown() bool {
	return os.Geteuid() == 0
}
