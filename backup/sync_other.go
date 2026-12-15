//go:build !linux

package backup

import (
	"os"
	"syscall"
)

// syncFilesystem flushes written data to disk; without syncfs(2) everything is synced.
func syncFilesystem(*os.Root) error {
	syscall.Sync()
	return nil
}
