//go:build !linux

package servers

import (
	"errors"
	"syscall"
)

// unshareProcAttr is only supported on linux. This stub exists so the package compiles on other platforms
// for development; set security.disableUnshare (or the server's disableUnshare) to run processes there.
func unshareProcAttr(string) (int, *syscall.SysProcAttr, error) {
	return -1, nil, errors.New("unshare is only supported on linux")
}
