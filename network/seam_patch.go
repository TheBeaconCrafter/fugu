package network

// File formats PatchFile understands.
const (
	FormatProperties = "properties"
	FormatYAML       = "yaml"
	FormatTOML       = "toml"
	FormatJSON       = "json"
)

// Patch operations.
const (
	PatchSet    = "set"
	PatchUnset  = "unset"
	PatchAppend = "append"
	PatchRemove = "remove"
)

// Patch changes one key of a config file. Path is a dotted key path ("proxies.velocity.secret"; a literal dot
// in a key is written "\."); for properties files it is the whole key. Append and Remove work on lists.
type Patch struct {
	Op    string `json:"op" yaml:"op"`
	Path  string `json:"path" yaml:"path"`
	Value any    `json:"value,omitempty" yaml:"value,omitempty"`
}

// PatchFile applies patches to a config file of a format and returns the new content. It keeps comments,
// key order and formatting of everything it does not change, so a diff shows only the patched keys.
//
// Seam: the config part (configengine.go) replaces this file with the real engine. Other parts call PatchFile
// and replace the variable in their tests.
var PatchFile = func(format string, data []byte, patches []Patch) ([]byte, error) {
	return nil, ErrNotImplemented
}

// FormatForPath guesses a config file's format from its name ("" when unknown).
//
// Seam: replaced together with PatchFile.
var FormatForPath = func(path string) string {
	return ""
}
