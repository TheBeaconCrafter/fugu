//go:build linux

package backup

import (
	"os"

	"golang.org/x/sys/unix"
)

// syncFilesystem flushes the filesystem holding root to disk (syncfs(2)), without
// touching the other filesystems of the machine.
func syncFilesystem(root *os.Root) error {
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	defer d.Close()
	return unix.Syncfs(int(d.Fd()))
}
