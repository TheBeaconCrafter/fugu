// Package backup implements Fugu's full-installation backup archives (config, database,
// server definitions and data, keys) and the PufferPanel -> Fugu migration built on them.
//
// Archive format (version 1): a gzip-compressed tar stream.
//
//	FUGU-BACKUP              marker, always the first entry, contains "fugu-backup <version>\n"
//	<component>/...          one top-level folder per component (config, dataroot, servers, ...)
//	manifest.json            always the last entry; lists every other entry with its sha256
//
// The manifest is written last so the archive can be produced in a single streaming pass.
// Readers therefore always do a verification pass before extracting anything.
package backup

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
)

const (
	FormatVersion = 1
	MarkerName    = "FUGU-BACKUP"
	ManifestName  = "manifest.json"
	markerPrefix  = "fugu-backup "

	ProductPufferPanel = "pufferpanel"
	ProductFugu        = "fugu"
)

// Component roles.
const (
	RoleConfig     = "config"
	RoleDataRoot   = "dataroot"
	RoleServers    = "servers"
	RoleBackups    = "backups"
	RoleCache      = "cache"
	RoleBinaries   = "binaries"
	RoleSftpKey    = "sftpkey"
	RoleWeb        = "web"
	RoleEmail      = "email"
	RoleDBSQLite   = "database-sqlite"
	RoleDBJSONL    = "database-jsonl"
	RoleGenericDir = "path"
)

// Entry types.
const (
	TypeFile    = "file"
	TypeDir     = "dir"
	TypeSymlink = "symlink"
)

// Database formats.
const (
	DBFormatNone   = "none"
	DBFormatSQLite = "sqlite"
	DBFormatJSONL  = "jsonl"
)

// Component is a top-level folder of the archive mapped to one path of the installation.
type Component struct {
	Name string `json:"name"` // folder name inside the archive
	Role string `json:"role"`
	// Kind is "dir" or "file". For "file" components the archive holds exactly one entry,
	// <name>/<basename of source>.
	Kind       string `json:"kind"`
	SourcePath string `json:"sourcePath"`
}

// Entry describes one archive member (other than marker and manifest).
type Entry struct {
	Path    string    `json:"path"`
	Type    string    `json:"type"`
	Mode    uint32    `json:"mode"`
	Size    int64     `json:"size,omitempty"`
	SHA256  string    `json:"sha256,omitempty"`
	Link    string    `json:"link,omitempty"`
	ModTime time.Time `json:"mtime"`
}

// DatabaseInfo describes how the database was captured.
type DatabaseInfo struct {
	Dialect    string   `json:"dialect"`
	Format     string   `json:"format"` // none, sqlite or jsonl
	Tables     []string `json:"tables,omitempty"`
	Migrations []string `json:"migrations,omitempty"`
	Note       string   `json:"note,omitempty"`
}

// Notice is a non-fatal event recorded while creating the archive (skipped special files,
// symlinks that would escape, files that changed while being read, ...).
type Notice struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Manifest is stored as manifest.json at the end of every archive.
type Manifest struct {
	FormatVersion int          `json:"formatVersion"`
	CreatedAt     time.Time    `json:"createdAt"`
	SourceProduct string       `json:"sourceProduct"`
	SourceVersion string       `json:"sourceVersion"`
	ToolVersion   string       `json:"toolVersion"`
	Hostname      string       `json:"hostname,omitempty"`
	ConfigPath    string       `json:"configPath,omitempty"`
	BaseDir       string       `json:"baseDir,omitempty"`
	DataRoot      string       `json:"dataRoot,omitempty"`
	Logs          string       `json:"logs,omitempty"`
	Database      DatabaseInfo `json:"database"`
	Options       ManifestOpts `json:"options"`
	Components    []Component  `json:"components"`
	Entries       []Entry      `json:"entries"`
	Notices       []Notice     `json:"notices,omitempty"`
}

// ManifestOpts records which optional parts were included.
type ManifestOpts struct {
	IncludeServers  bool `json:"includeServers"`
	IncludeBackups  bool `json:"includeBackups"`
	IncludeCache    bool `json:"includeCache"`
	IncludeBinaries bool `json:"includeBinaries"`
}

// Component returns the component with the given archive name.
func (m *Manifest) Component(name string) (Component, bool) {
	for _, c := range m.Components {
		if c.Name == name {
			return c, true
		}
	}
	return Component{}, false
}

// ComponentByRole returns the first component with the given role.
func (m *Manifest) ComponentByRole(role string) (Component, bool) {
	for _, c := range m.Components {
		if c.Role == role {
			return c, true
		}
	}
	return Component{}, false
}

// ErrUnsafePath is returned for archive members that could escape the restore target.
var ErrUnsafePath = errors.New("unsafe path in archive")

// ValidateEntryName checks an archive member name: relative, clean, no "..", no NUL.
// It returns the name with a single trailing slash (directory marker) removed.
func ValidateEntryName(name string) (string, error) {
	n := strings.TrimSuffix(name, "/")
	switch {
	case n == "", n == ".":
		return "", fmt.Errorf("%w: empty name %q", ErrUnsafePath, name)
	case strings.ContainsRune(n, 0):
		return "", fmt.Errorf("%w: NUL in %q", ErrUnsafePath, name)
	case strings.HasPrefix(n, "/"), strings.HasPrefix(n, "\\"), len(n) > 1 && n[1] == ':':
		return "", fmt.Errorf("%w: absolute path %q", ErrUnsafePath, name)
	case strings.Contains(n, "\\"):
		return "", fmt.Errorf("%w: backslash in %q", ErrUnsafePath, name)
	}
	for _, seg := range strings.Split(n, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: parent reference in %q", ErrUnsafePath, name)
		}
	}
	if path.Clean(n) != n {
		return "", fmt.Errorf("%w: non-canonical path %q", ErrUnsafePath, name)
	}
	return n, nil
}

// splitComponent returns the component name and the path inside it ("" for the root).
func splitComponent(name string) (string, string) {
	if i := strings.IndexByte(name, '/'); i >= 0 {
		return name[:i], name[i+1:]
	}
	return name, ""
}

// ValidateSymlink checks that a symlink located at rel (path inside a component, using
// forward slashes) with target link stays inside the component root.
func ValidateSymlink(rel, link string) error {
	if link == "" {
		return fmt.Errorf("%w: empty symlink target at %q", ErrUnsafePath, rel)
	}
	if strings.ContainsRune(link, 0) {
		return fmt.Errorf("%w: NUL in symlink target at %q", ErrUnsafePath, rel)
	}
	if path.IsAbs(link) || strings.HasPrefix(link, "\\") {
		return fmt.Errorf("%w: absolute symlink %q -> %q", ErrUnsafePath, rel, link)
	}
	resolved := path.Join(path.Dir(rel), link)
	if resolved == ".." || strings.HasPrefix(resolved, "../") {
		return fmt.Errorf("%w: symlink escapes target %q -> %q", ErrUnsafePath, rel, link)
	}
	return nil
}
