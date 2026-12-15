//go:build linux

package files

import "golang.org/x/sys/unix"

// oPath is O_PATH, which only exists on linux.
const oPath = unix.O_PATH

// openat2Beneath opens path relative to dirfd, refusing to resolve outside of dirfd.
func openat2Beneath(dirfd int, path string, flags int, mode uint32) (int, error) {
	return unix.Openat2(dirfd, path, &unix.OpenHow{
		Flags:   uint64(flags),
		Mode:    uint64(mode),
		Resolve: unix.RESOLVE_BENEATH,
	})
}

func renameat(oldDirFd int, oldPath string, newDirFd int, newPath string) error {
	return unix.Renameat2(oldDirFd, oldPath, newDirFd, newPath, 0)
}

// fstatFd stats the file referred to by fd itself (works for O_PATH descriptors).
func fstatFd(fd int, stat *unix.Stat_t) error {
	return unix.Fstatat(fd, "", stat, unix.AT_SYMLINK_NOFOLLOW|unix.AT_EMPTY_PATH)
}
