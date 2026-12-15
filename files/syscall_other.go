//go:build !linux

package files

// This file only exists so that the package compiles (and can be vetted and
// partially tested) on non-linux development machines. The daemon only
// supports linux; openat2 is never available here.

import "golang.org/x/sys/unix"

const oPath = 0

func openat2Beneath(int, string, int, uint32) (int, error) {
	return -1, unix.ENOSYS
}

func renameat(oldDirFd int, oldPath string, newDirFd int, newPath string) error {
	return unix.Renameat(oldDirFd, oldPath, newDirFd, newPath)
}

func fstatFd(fd int, stat *unix.Stat_t) error {
	return unix.Fstat(fd, stat)
}
