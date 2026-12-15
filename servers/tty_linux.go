//go:build linux

package servers

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// unshareProcAttr opens (and keeps open) the temporary root directory so it can be locked, and returns the
// process attributes needed to run the server in its own user/mount namespaces.
func unshareProcAttr(dir string) (int, *syscall.SysProcAttr, error) {
	fd, err := unix.Openat2(0, dir, &unix.OpenHow{
		Flags: unix.O_DIRECTORY | unix.O_RDONLY,
		Mode:  0,
	})
	if err != nil {
		return fd, nil, err
	}
	return fd, &syscall.SysProcAttr{
		Setctty: true,
		Setsid:  true,
		Unshareflags: syscall.CLONE_NEWUSER |
			syscall.CLONE_NEWNS |
			syscall.CLONE_FILES |
			syscall.CLONE_NEWCGROUP |
			syscall.CLONE_NEWIPC |
			syscall.CLONE_NEWUTS,
		Credential: &syscall.Credential{Uid: 0, Gid: 0, NoSetGroups: true},
		UidMappings: []syscall.SysProcIDMap{
			{
				ContainerID: 0,
				HostID:      os.Getuid(),
				Size:        1,
			},
		},
		GidMappings: []syscall.SysProcIDMap{
			{
				ContainerID: 0,
				HostID:      os.Getgid(),
				Size:        1,
			},
		},
	}, nil
}
