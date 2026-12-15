package files

import (
	"io/fs"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

type FileInfo struct {
	fs.FileInfo

	name    string
	size    int64
	mode    os.FileMode
	modTime time.Time
}

func NewFileInfo(name string, o *unix.Stat_t) fs.FileInfo {
	fi := &FileInfo{}

	fi.name = name
	fi.size = o.Size
	fi.mode = fileModeFromStat(uint32(o.Mode))
	fi.modTime = time.Unix(o.Mtim.Sec, o.Mtim.Nsec)

	return fi
}

// fileModeFromStat converts a raw st_mode into an os.FileMode, the same way the os package does.
// Casting st_mode directly is wrong: the S_IF* type bits do not line up with the os.Mode* bits, which made
// IsDir() always return false.
func fileModeFromStat(mode uint32) os.FileMode {
	fm := os.FileMode(mode & 0777)
	switch mode & unix.S_IFMT {
	case unix.S_IFBLK:
		fm |= os.ModeDevice
	case unix.S_IFCHR:
		fm |= os.ModeDevice | os.ModeCharDevice
	case unix.S_IFDIR:
		fm |= os.ModeDir
	case unix.S_IFIFO:
		fm |= os.ModeNamedPipe
	case unix.S_IFLNK:
		fm |= os.ModeSymlink
	case unix.S_IFSOCK:
		fm |= os.ModeSocket
	}
	if mode&unix.S_ISGID != 0 {
		fm |= os.ModeSetgid
	}
	if mode&unix.S_ISUID != 0 {
		fm |= os.ModeSetuid
	}
	if mode&unix.S_ISVTX != 0 {
		fm |= os.ModeSticky
	}
	return fm
}

func (fi *FileInfo) Name() string {
	return fi.name
}
func (fi *FileInfo) Size() int64 {
	return fi.size
}
func (fi *FileInfo) Mode() os.FileMode {
	return fi.mode
}
func (fi *FileInfo) ModTime() time.Time {
	return fi.modTime
}
func (fi *FileInfo) IsDir() bool {
	return fi.Mode().IsDir()
}
func (fi *FileInfo) Sys() any {
	return nil
}
