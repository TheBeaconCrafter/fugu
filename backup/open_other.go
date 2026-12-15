//go:build !unix

package backup

const openNoFollowFlags = 0

func isSymlinkLoop(error) bool { return false }
