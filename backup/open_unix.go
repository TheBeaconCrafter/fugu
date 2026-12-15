//go:build unix

package backup

import (
	"errors"
	"os"
	"syscall"
)

// openNoFollowFlags makes opening a source file fail instead of following a symlink that
// replaced the file after it was walked, and never block on a named pipe that did.
const openNoFollowFlags = syscall.O_NOFOLLOW | syscall.O_NONBLOCK

// isSymlinkLoop reports whether err is the error O_NOFOLLOW returns for a symlink.
func isSymlinkLoop(err error) bool {
	if pe, ok := err.(*os.PathError); ok {
		return errors.Is(pe.Err, syscall.ELOOP) || errors.Is(pe.Err, syscall.EMLINK)
	}
	return false
}
