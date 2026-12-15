//go:build !linux

package utils

import "github.com/pufferpanel/pufferpanel/v3/logging"

// testOpenat2 reports whether the running kernel supports openat2(2).
// openat2 is a Linux-only syscall, so on every other platform this is always
// false. It exists so that cross-platform packages compile (and can be vetted)
// on non-Linux development machines; the daemon itself still refuses to start
// without openat2 unless the override is set.
func testOpenat2() bool {
	logging.Info.Printf("openat2 is only available on linux")
	useOpenat2 = false
	return useOpenat2
}
