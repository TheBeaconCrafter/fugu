package backup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	neturl "net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cast"
)

// Config keys that hold filesystem paths. These are the same keys the panel reads
// through the config package (see config/entries.go); they are duplicated here because
// the backup code must be able to look at several config files at once (source and
// target) without touching the global viper instance.
const (
	KeyLogs           = "logs"
	KeyPanelEnable    = "panel.enable"
	KeyDBDialect      = "panel.database.dialect"
	KeyDBURL          = "panel.database.url"
	KeyWebFiles       = "panel.web.files"
	KeyEmailTemplates = "panel.email.templateFolder"
	KeyDataRoot       = "daemon.data.root"
	KeyServers        = "daemon.data.servers"
	KeyCache          = "daemon.data.cache"
	KeyBinaries       = "daemon.data.binaries"
	KeyBackups        = "daemon.data.backups.folder"
	KeySftpKey        = "daemon.sftp.key"
)

// Defaults mirror config/entries.go.
var keyDefaults = map[string]string{
	KeyLogs:     "logs",
	KeyWebFiles: "www",
	KeyServers:  "servers",
	KeyCache:    "cache",
	KeyBinaries: "binaries",
	KeyBackups:  "backups",
	KeySftpKey:  "sftp.key",
}

// dataFolderKeys are resolved relative to daemon.data.root when not absolute.
var dataFolderKeys = map[string]bool{
	KeyServers:  true,
	KeyCache:    true,
	KeyBinaries: true,
	KeyBackups:  true,
	KeySftpKey:  true,
}

// ConfigMap is a parsed config.json. Keys are matched case-insensitively, like viper does.
type ConfigMap map[string]interface{}

// ParseConfig parses config.json bytes. Numbers are kept as json.Number so that
// re-encoding does not alter them.
func ParseConfig(data []byte) (ConfigMap, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return ConfigMap{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var m map[string]interface{}
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("invalid config json: %w", err)
	}
	if m == nil {
		m = map[string]interface{}{}
	}
	return m, nil
}

// Marshal encodes the config as indented JSON.
func (c ConfigMap) Marshal() ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(map[string]interface{}(c)); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func lookupFold(m map[string]interface{}, key string) (string, interface{}, bool) {
	if v, ok := m[key]; ok {
		return key, v, true
	}
	for k, v := range m {
		if strings.EqualFold(k, key) {
			return k, v, true
		}
	}
	return "", nil, false
}

// Get returns the value at a dotted key path.
func (c ConfigMap) Get(key string) (interface{}, bool) {
	var cur map[string]interface{} = c
	parts := strings.Split(key, ".")
	for i, p := range parts {
		_, v, ok := lookupFold(cur, p)
		if !ok {
			return nil, false
		}
		if i == len(parts)-1 {
			return v, true
		}
		next, ok := v.(map[string]interface{})
		if !ok {
			return nil, false
		}
		cur = next
	}
	return nil, false
}

// GetString returns the string value at key, or "" when missing.
func (c ConfigMap) GetString(key string) string {
	v, ok := c.Get(key)
	if !ok || v == nil {
		return ""
	}
	return cast.ToString(v)
}

// Has reports whether key is set in the config file.
func (c ConfigMap) Has(key string) bool {
	_, ok := c.Get(key)
	return ok
}

// Set sets the value at a dotted key path, creating intermediate objects. An existing key
// whose name differs only in case is replaced in place (keeping its spelling).
func (c ConfigMap) Set(key string, value interface{}) {
	var cur map[string]interface{} = c
	parts := strings.Split(key, ".")
	for i, p := range parts {
		existing, v, ok := lookupFold(cur, p)
		name := p
		if ok {
			name = existing
		}
		if i == len(parts)-1 {
			cur[name] = value
			return
		}
		next, isMap := v.(map[string]interface{})
		if !ok || !isMap {
			next = map[string]interface{}{}
			cur[name] = next
		}
		cur = next
	}
}

// Clone returns a deep copy.
func (c ConfigMap) Clone() ConfigMap {
	return deepCopy(map[string]interface{}(c)).(map[string]interface{})
}

func deepCopy(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		n := make(map[string]interface{}, len(t))
		for k, val := range t {
			n[k] = deepCopy(val)
		}
		return n
	case []interface{}:
		n := make([]interface{}, len(t))
		for i, val := range t {
			n[i] = deepCopy(val)
		}
		return n
	default:
		return v
	}
}

// Layout is the resolved on-disk layout of an installation described by a config file.
// All paths are absolute and cleaned.
type Layout struct {
	ConfigPath string
	// BaseDir is the directory relative non-data paths (logs, web files, sqlite file) are
	// resolved against. The packaged service runs with WorkingDirectory set to the config
	// directory, so that is the default.
	BaseDir string
	Config  ConfigMap

	PanelEnabled   bool
	DataRoot       string
	Servers        string
	Cache          string
	Binaries       string
	Backups        string
	SftpKey        string
	Logs           string
	WebFiles       string
	EmailTemplates string

	DBDialect  string
	DBURL      string
	SQLitePath string // only for sqlite3 dialect with a file database
}

// LoadLayout reads and resolves the config at configPath. baseDir may be empty, in which
// case the config's directory is used.
func LoadLayout(configPath, baseDir string) (*Layout, error) {
	abs, err := filepath.Abs(configPath)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, err
	}
	cfg, err := ParseConfig(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", abs, err)
	}
	return ResolveLayout(cfg, abs, baseDir)
}

// ResolveLayout resolves paths of an already-parsed config.
func ResolveLayout(cfg ConfigMap, configPath, baseDir string) (*Layout, error) {
	if configPath == "" {
		return nil, errors.New("config path required")
	}
	configPath = filepath.Clean(configPath)
	if baseDir == "" {
		baseDir = filepath.Dir(configPath)
	}
	baseDir = filepath.Clean(baseDir)
	if !filepath.IsAbs(baseDir) {
		return nil, fmt.Errorf("base dir must be absolute: %s", baseDir)
	}

	if err := checkNoWindowsPaths(cfg); err != nil {
		return nil, err
	}
	l := &Layout{ConfigPath: configPath, BaseDir: baseDir, Config: cfg}

	l.PanelEnabled = true
	if v, ok := cfg.Get(KeyPanelEnable); ok {
		l.PanelEnabled = cast.ToBool(v)
	}

	l.DataRoot = cfg.GetString(KeyDataRoot)
	if l.DataRoot == "" {
		// same fallback as config.LoadConfigFile
		servers := stringOr(cfg, KeyServers)
		l.DataRoot = filepath.Dir(servers)
	}
	l.DataRoot = resolveAgainst(baseDir, l.DataRoot)

	l.Servers = l.dataFolder(KeyServers)
	l.Cache = l.dataFolder(KeyCache)
	l.Binaries = l.dataFolder(KeyBinaries)
	l.Backups = l.dataFolder(KeyBackups)
	l.SftpKey = l.dataFolder(KeySftpKey)
	l.Logs = resolveAgainst(baseDir, stringOr(cfg, KeyLogs))
	l.WebFiles = resolveAgainst(baseDir, stringOr(cfg, KeyWebFiles))
	if t := cfg.GetString(KeyEmailTemplates); t != "" {
		l.EmailTemplates = resolveAgainst(baseDir, t)
	}

	l.DBDialect = cfg.GetString(KeyDBDialect)
	if l.DBDialect == "" {
		l.DBDialect = "sqlite3"
	}
	l.DBURL = cfg.GetString(KeyDBURL)
	if l.DBDialect == "sqlite3" {
		if p, ok := SQLiteFileFromURL(l.DBURL); ok {
			l.SQLitePath = resolveAgainst(baseDir, p)
		}
	}
	return l, nil
}

// pathKeys are the config keys holding a single filesystem path.
var pathKeys = []string{KeyDataRoot, KeyServers, KeyCache, KeyBinaries, KeyBackups, KeySftpKey, KeyLogs, KeyWebFiles, KeyEmailTemplates}

// isWindowsPath reports drive letter ("C:\x", "C:/x") and UNC ("\\host\share") paths.
func isWindowsPath(p string) bool {
	if strings.HasPrefix(p, `\\`) {
		return true
	}
	return len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') &&
		(p[0] >= 'a' && p[0] <= 'z' || p[0] >= 'A' && p[0] <= 'Z')
}

// checkNoWindowsPaths refuses configs written for Windows: on Linux such values are
// relative paths, so a restore would create folders named "C:\..." below the config dir.
func checkNoWindowsPaths(cfg ConfigMap) error {
	for _, k := range pathKeys {
		if v := cfg.GetString(k); isWindowsPath(v) {
			return fmt.Errorf("%s is a Windows path (%q); only Linux installations are supported, fix config.json first", k, v)
		}
	}
	if _, p, _ := splitSQLiteURL(cfg.GetString(KeyDBURL)); isWindowsPath(p) {
		return fmt.Errorf("%s points at a Windows path (%q); only Linux installations are supported, fix config.json first", KeyDBURL, p)
	}
	return nil
}

func stringOr(cfg ConfigMap, key string) string {
	if v := cfg.GetString(key); v != "" {
		return v
	}
	return keyDefaults[key]
}

func (l *Layout) dataFolder(key string) string {
	p := stringOr(l.Config, key)
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(l.DataRoot, p)
}

func resolveAgainst(base, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(base, p)
}

// SQLiteFileFromURL extracts the file path from a sqlite connection string as used by the
// panel ("file:/var/lib/pufferpanel/database.db?cache=shared"). An empty url yields the
// panel default "pufferpanel.db". ok is false for in-memory databases.
func SQLiteFileFromURL(url string) (path string, ok bool) {
	if url == "" {
		url = "file:pufferpanel.db"
	}
	prefix, p, _ := splitSQLiteURL(url)
	if p == "" || p == ":memory:" || strings.Contains(url, "mode=memory") {
		return "", false
	}
	if prefix != "" {
		// sqlite decodes %XX escapes in file: URIs
		if dec, err := neturl.PathUnescape(p); err == nil {
			p = dec
		}
	}
	return p, true
}

// splitSQLiteURL splits into prefix ("file:" or "file://" or ""), path and query (including
// "?"). For file: URIs a "#fragment" is dropped, as sqlite ignores it.
func splitSQLiteURL(url string) (prefix, path, query string) {
	rest := url
	switch {
	case strings.HasPrefix(rest, "file://"):
		prefix, rest = "file://", rest[len("file://"):]
	case strings.HasPrefix(rest, "file:"):
		prefix, rest = "file:", rest[len("file:"):]
	}
	if prefix != "" {
		if i := strings.IndexByte(rest, '#'); i >= 0 {
			rest = rest[:i]
		}
	}
	if i := strings.IndexByte(rest, '?'); i >= 0 {
		return prefix, rest[:i], rest[i:]
	}
	return prefix, rest, ""
}

// escapeSQLitePath escapes the characters that would change the meaning of a path inside
// a sqlite file: URI.
func escapeSQLitePath(p string) string {
	return strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23").Replace(p)
}

// ReplaceSQLitePath replaces the file path in a sqlite url, keeping prefix and parameters.
func ReplaceSQLitePath(url, newPath string) string {
	if url == "" {
		return "file:" + escapeSQLitePath(newPath)
	}
	prefix, _, query := splitSQLiteURL(url)
	if prefix != "" {
		newPath = escapeSQLitePath(newPath)
	}
	return prefix + newPath + query
}

// PathMapping rewrites absolute paths from one root to another.
type PathMapping struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// PathMapper applies the longest matching prefix mapping.
type PathMapper []PathMapping

// Rewrite maps p; ok is false when no mapping matched (p is returned unchanged).
func (m PathMapper) Rewrite(p string) (string, bool) {
	p = filepath.Clean(p)
	sorted := make(PathMapper, 0, len(m))
	for _, e := range m {
		if e.From == "" || e.To == "" {
			continue
		}
		sorted = append(sorted, PathMapping{From: filepath.Clean(e.From), To: filepath.Clean(e.To)})
	}
	sort.SliceStable(sorted, func(i, j int) bool { return len(sorted[i].From) > len(sorted[j].From) })
	for _, e := range sorted {
		if rel, inside := within(e.From, p); inside {
			if rel == "." {
				return e.To, true
			}
			return filepath.Join(e.To, rel), true
		}
	}
	return p, false
}

// within reports whether p is root or inside root (lexically), returning the relative path.
func within(root, p string) (string, bool) {
	root = filepath.Clean(root)
	p = filepath.Clean(p)
	if root == p {
		return ".", true
	}
	prefix := root
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	if strings.HasPrefix(p, prefix) {
		return p[len(prefix):], true
	}
	return "", false
}
