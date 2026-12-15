package pufferpanel

import "fmt"

// ProductName is the user-facing name of this fork.
const ProductName = "Fugu"

var (
	Hash    = "unknown"
	Version = "nightly"
	Display string
)

func init() {
	Display = FormatVersion(Version, Hash)
}

// FormatVersion builds the human-readable version string, e.g. "Fugu 3.0.0 (abc123)".
func FormatVersion(version, hash string) string {
	return fmt.Sprintf("%s %s (%s)", ProductName, version, hash)
}
