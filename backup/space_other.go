//go:build !(linux || darwin)

package backup

import (
	"errors"
	"os"
)

func statDiskFree(string) (uint64, uint64, error) {
	return 0, 0, errors.ErrUnsupported
}

func allocated(os.FileInfo) (uint64, uint64, uint64, bool) { return 0, 0, 0, false }
