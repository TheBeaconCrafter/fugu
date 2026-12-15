//go:build !unix

package backup

import "os"

func fileOwner(os.FileInfo) (uid, gid int, ok bool) { return 0, 0, false }

func canChown() bool { return false }
