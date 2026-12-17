package network

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
)

// Blueprints are recipes for new servers. This file holds the stored spec, its CRUD and the import from an
// existing server. The spin-up action builds a server definition from LoadBlueprint.

// ErrBlueprintNotFound is returned for an unknown blueprint.
var ErrBlueprintNotFound = pufferpanel.CreateError("blueprint not found", "ErrNetworkBlueprintNotFound")

// MaxBlueprintFiles caps the number of files and MaxBlueprintBytes their total size.
const (
	MaxBlueprintFiles = 200
	MaxBlueprintBytes = 32 * 1024 * 1024
)

// BlueprintSoftware is the server software a blueprint installs.
type BlueprintSoftware struct {
	// Type is a software type (paper, purpur, velocity, fabric, vanilla, nanolimbo, ...).
	Type string `json:"type" yaml:"type"`
	// Version is the game (or proxy) version; empty or "latest" means the newest. It may be a template over the
	// inputs and vars ({{ .Inputs.paperVersion }}), rendered at spin-up.
	Version string `json:"version,omitempty" yaml:"version,omitempty"`
	// Build is a provider build number or id; empty means the newest build of Version (may be a template too).
	Build string `json:"build,omitempty" yaml:"build,omitempty"`
	// Artifact is the sha256 of a jar in the panel artifact cache, used instead of a download.
	Artifact string `json:"artifact,omitempty" yaml:"artifact,omitempty"`
}

// Plugin sources of blueprints.
const (
	PluginSourceModrinth = "modrinth"
	PluginSourceHangar   = "hangar"
	PluginSourceGitHub   = "github"
	PluginSourceURL      = "url"
	PluginSourceArtifact = "artifact"
	// PluginSourceCopy copies a jar from an existing server (From, File) at spin-up; SHA256 pins its content.
	PluginSourceCopy = "copy"
	// PluginSourceAuto names a logical plugin (ID: its key, e.g. "luckperms"); the catalog source is picked per
	// server platform from the remembered mappings and the built-in registry (plugin_registry.go).
	PluginSourceAuto = "auto"
)

// BlueprintPlugin is a plugin (or mod) a blueprint installs.
type BlueprintPlugin struct {
	Source string `json:"source" yaml:"source"`
	// ID is the catalog project id (modrinth, hangar), "owner/repo" (github), the logical plugin key (auto) or
	// the plugin id (copy).
	ID string `json:"id,omitempty" yaml:"id,omitempty"`
	// Version is a catalog version; empty or "latest" means the newest compatible one. It may be a template over
	// the inputs and vars ({{ .Inputs.luckpermsVersion }}), rendered at spin-up and per server for auto-update.
	Version string `json:"version,omitempty" yaml:"version,omitempty"`
	// Asset is a regular expression for GitHub release asset names (default: any .jar).
	Asset string `json:"asset,omitempty" yaml:"asset,omitempty"`
	// Prerelease lets "latest" and auto-update pick GitHub prereleases (catalog sources only).
	Prerelease bool `json:"prerelease,omitempty" yaml:"prerelease,omitempty"`
	// URL is a direct download (source url).
	URL string `json:"url,omitempty" yaml:"url,omitempty"`
	// SHA256 verifies the jar (url, copy) or names it in the artifact cache (artifact).
	SHA256 string `json:"sha256,omitempty" yaml:"sha256,omitempty"`
	// From is the server a copy plugin comes from and File its jar there.
	From string `json:"from,omitempty" yaml:"from,omitempty"`
	File string `json:"file,omitempty" yaml:"file,omitempty"`
	// Name is a display name.
	Name string `json:"name,omitempty" yaml:"name,omitempty"`
	// AutoUpdate tracks the newest compatible release on servers spun up from the blueprint (catalog sources
	// only; nil: the blueprint's autoUpdate.plugins default). See autoupdate.go.
	AutoUpdate *bool `json:"autoUpdate,omitempty" yaml:"autoUpdate,omitempty"`
}

// BlueprintAutoUpdate keeps the catalog plugins of servers spun up from a blueprint up to date.
type BlueprintAutoUpdate struct {
	// Enabled opts the blueprint's servers in: the network ticker runs plugin-autoupdate for them.
	Enabled bool `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	// Plugins is the default for catalog plugins that do not set autoUpdate themselves (plugins pinned to a
	// version are never tracked by default).
	Plugins bool `json:"plugins,omitempty" yaml:"plugins,omitempty"`
}

// BlueprintProxy says how new servers join the proxies.
type BlueprintProxy struct {
	// Register lists the proxies (server ids or names) the new server is added to.
	Register []string `json:"register,omitempty" yaml:"register,omitempty"`
	// NamePattern is a template for the proxy name ({{ .Name }} is the new server's name, {{ .Index }} a
	// number that makes it unique); empty means the server name.
	NamePattern string `json:"namePattern,omitempty" yaml:"namePattern,omitempty"`
	// Try adds the server to the proxies' try list.
	Try bool `json:"try,omitempty" yaml:"try,omitempty"`
	// ForcedHosts are host names forced to this server.
	ForcedHosts []string `json:"forcedHosts,omitempty" yaml:"forcedHosts,omitempty"`
}

// Access modes of new servers.
const (
	AccessOpen = "open"
	// AccessPermission ("permission") is shared with the access rules (access.go).
	BlueprintAccessAlways  = "always"
	BlueprintAccessBlocked = "blocked"
)

// BlueprintAccess is the access rule of new servers (BeaconLabs server guard + LuckPerms).
type BlueprintAccess struct {
	// Mode is open (default), permission, always or blocked.
	Mode string `json:"mode,omitempty" yaml:"mode,omitempty"`
	// Permission defaults to beaconlabs.server.<proxy name>.
	Permission string `json:"permission,omitempty" yaml:"permission,omitempty"`
	// Groups are LuckPerms groups that get the permission.
	Groups []string `json:"groups,omitempty" yaml:"groups,omitempty"`
}

// BlueprintTemporary are the defaults for temporary servers.
type BlueprintTemporary struct {
	// Enabled makes new servers temporary by default.
	Enabled bool `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	// Duration is how long a temporary server lives (Go duration, "2h").
	Duration string `json:"duration,omitempty" yaml:"duration,omitempty"`
	// TeardownWhenEmptyMinutes tears it down after being empty this long (0: off).
	TeardownWhenEmptyMinutes int `json:"teardownWhenEmptyMinutes,omitempty" yaml:"teardownWhenEmptyMinutes,omitempty"`
}

// BlueprintSpec is the stored recipe of a blueprint (models.NetworkBlueprint.RawSpec). Its files are stored
// separately (BlueprintFile).
type BlueprintSpec struct {
	Software BlueprintSoftware `json:"software" yaml:"software"`
	// Java is the Java major version (0: chosen from the game version).
	Java int `json:"java,omitempty" yaml:"java,omitempty"`
	// Memory is the heap size in MB (0: the template default).
	Memory int `json:"memory,omitempty" yaml:"memory,omitempty"`
	// Role of new servers (backend when empty).
	Role    string            `json:"role,omitempty" yaml:"role,omitempty"`
	Plugins []BlueprintPlugin `json:"plugins,omitempty" yaml:"plugins,omitempty"`
	// Config are patches (or templates) applied after the files were written, like a config set.
	Config []ConfigFileSpec `json:"config,omitempty" yaml:"config,omitempty"`
	Proxy  BlueprintProxy   `json:"proxy" yaml:"proxy,omitempty"`
	Access BlueprintAccess  `json:"access" yaml:"access,omitempty"`
	// Groups new servers join.
	Groups    []string           `json:"groups,omitempty" yaml:"groups,omitempty"`
	Temporary BlueprintTemporary `json:"temporary" yaml:"temporary,omitempty"`
	// Node is the preferred node (id or name); empty picks one.
	Node string `json:"node,omitempty" yaml:"node,omitempty"`
	// Vars are template variables of the blueprint's files and config.
	Vars map[string]string `json:"vars,omitempty" yaml:"vars,omitempty"`
	// AutoUpdate keeps the catalog plugins of servers spun up from this blueprint up to date (nil: off).
	AutoUpdate *BlueprintAutoUpdate `json:"autoUpdate,omitempty" yaml:"autoUpdate,omitempty"`
	// Inputs are typed values a spin-up request fills in ({{ .Inputs.name }}; blueprint_inputs.go).
	Inputs []BlueprintInput `json:"inputs,omitempty" yaml:"inputs,omitempty"`
}

// IsCatalogSource reports whether plugins of a source come from a catalog (modrinth, hangar, github, auto).
func IsCatalogSource(source string) bool {
	return IsPluginCatalog(source) || source == PluginSourceAuto
}

// IsPluginCatalog reports a plugin catalog with downloadable versions (modrinth, hangar, github, infernalsuite).
func IsPluginCatalog(source string) bool {
	switch source {
	case PluginSourceModrinth, PluginSourceHangar, PluginSourceGitHub, PluginSourceInfernalSuite:
		return true
	}
	return false
}

// DefaultInputs are the inputs of a spin-up request that gives none (every default).
func (s *BlueprintSpec) DefaultInputs() map[string]any {
	in, err := ResolveInputs(s.Inputs, nil)
	if err != nil {
		return map[string]any{}
	}
	return in
}

// pluginVersion is a plugin's version with templates rendered over inputs (nil: the defaults) and vars; a
// version that does not render counts as pinned ("<invalid>").
func (s *BlueprintSpec) pluginVersion(p BlueprintPlugin, inputs map[string]any, vars map[string]string) string {
	if inputs == nil {
		inputs = s.DefaultInputs()
	}
	if vars == nil {
		vars = s.Vars
	}
	v, err := renderField("plugin version", p.Version, inputs, vars)
	if err != nil {
		return "<invalid>"
	}
	return v
}

// Tracks reports whether the blueprint's servers keep a plugin on its newest compatible release (inputs: the
// defaults).
func (s *BlueprintSpec) Tracks(p BlueprintPlugin) bool {
	return s.TracksWith(p, nil, nil)
}

// TracksWith is Tracks for a server spun up with these inputs and variables. A plugin whose version renders to
// a pinned version is not tracked, and autoUpdate true on it then does nothing.
func (s *BlueprintSpec) TracksWith(p BlueprintPlugin, inputs map[string]any, vars map[string]string) bool {
	if !IsCatalogSource(p.Source) {
		return false
	}
	v := s.pluginVersion(p, inputs, vars)
	latest := v == "" || v == "latest"
	if p.AutoUpdate != nil {
		return *p.AutoUpdate && latest
	}
	return s.AutoUpdate != nil && s.AutoUpdate.Plugins && latest
}

// TrackedPlugins returns the plugins the blueprint keeps up to date (none unless autoUpdate.enabled).
func (s *BlueprintSpec) TrackedPlugins() []BlueprintPlugin {
	return s.TrackedPluginsWith(nil, nil)
}

// TrackedPluginsWith is TrackedPlugins for a server spun up with these inputs and variables.
func (s *BlueprintSpec) TrackedPluginsWith(inputs map[string]any, vars map[string]string) []BlueprintPlugin {
	if s.AutoUpdate == nil || !s.AutoUpdate.Enabled {
		return nil
	}
	var out []BlueprintPlugin
	for _, p := range s.Plugins {
		if s.TracksWith(p, inputs, vars) {
			out = append(out, p)
		}
	}
	return out
}

// mayTrack reports whether any server of the blueprint could track a plugin (with some inputs).
func (s *BlueprintSpec) mayTrack() bool {
	if s.AutoUpdate == nil || !s.AutoUpdate.Enabled {
		return false
	}
	for _, p := range s.Plugins {
		if s.Tracks(p) || (IsCatalogSource(p.Source) && strings.Contains(p.Version, "{{") && (p.AutoUpdate == nil && s.AutoUpdate.Plugins || p.AutoUpdate != nil && *p.AutoUpdate)) {
			return true
		}
	}
	return false
}

// BlueprintFile is a file the blueprint writes into new servers. Template files are rendered per server first.
type BlueprintFile struct {
	Path     string `json:"path"`
	Content  []byte `json:"-"`
	Template bool   `json:"template"`
}

// BlueprintFileView is a blueprint file in the API: text content as is, other content base64 encoded.
type BlueprintFileView struct {
	Path     string `json:"path" yaml:"path"`
	Template bool   `json:"template,omitempty" yaml:"template,omitempty"`
	Size     int    `json:"size" yaml:"-"`
	// Content is omitted in lists.
	Content *string `json:"content,omitempty" yaml:"content"`
	// Encoding is "base64" for binary content, else empty.
	Encoding string `json:"encoding,omitempty" yaml:"encoding,omitempty"`
}

// BlueprintView is a blueprint in the API. Files is nil on update requests that keep the stored files.
type BlueprintView struct {
	ID          uint                `json:"id"`
	Name        string              `json:"name"`
	Display     string              `json:"display"`
	Description string              `json:"description"`
	Spec        BlueprintSpec       `json:"spec"`
	Files       []BlueprintFileView `json:"files"`
	CreatedAt   time.Time           `json:"createdAt"`
	UpdatedAt   time.Time           `json:"updatedAt"`
}

var sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Validate checks a spec and cleans its paths.
func (s *BlueprintSpec) Validate() error {
	s.Software.Type = strings.ToLower(strings.TrimSpace(s.Software.Type))
	if s.Software.Type == "" {
		return Invalid("pick the server software")
	}
	switch s.Software.Type {
	case SoftwareVelocity, SoftwareBungeeCord, SoftwareWaterfall, SoftwarePaper, SoftwarePurpur, SoftwareFolia, SoftwareSpigot,
		SoftwareVanilla, SoftwareFabric, SoftwareForge, SoftwareNeoForge, SoftwareNanoLimbo:
	default:
		return Invalid("unknown software %q", s.Software.Type)
	}
	if s.Software.Artifact != "" && !sha256Pattern.MatchString(s.Software.Artifact) {
		return Invalid("software artifact must be a sha256")
	}
	if err := validateInputs(s.Inputs); err != nil {
		return err
	}
	for _, f := range []struct{ name, text string }{{"software version", s.Software.Version}, {"software build", s.Software.Build}} {
		if len(f.text) > 500 {
			return Invalid("%s is too long", f.name)
		}
		if strings.Contains(f.text, "{{") {
			if err := ParseTemplate(f.name, f.text); err != nil {
				return err
			}
		}
	}
	if s.Java != 0 && (s.Java < 8 || s.Java > 40) {
		return Invalid("java must be a Java major version (8 to 40)")
	}
	if s.Memory < 0 || s.Memory > 1024*1024 {
		return Invalid("memory is in MB")
	}
	switch s.Role {
	case "", RoleBackend, RoleProxy, RoleLimbo, RoleStandalone:
	default:
		return Invalid("unknown role %q", s.Role)
	}
	for i := range s.Plugins {
		p := &s.Plugins[i]
		switch p.Source {
		case PluginSourceModrinth, PluginSourceHangar, PluginSourceInfernalSuite:
			if p.ID == "" {
				return Invalid("plugin %d: give the %s project id", i+1, p.Source)
			}
			if p.Asset != "" {
				if _, err := regexp.Compile(p.Asset); err != nil {
					return Invalid("plugin %d: asset is not a regular expression: %v", i+1, err)
				}
			}
		case PluginSourceGitHub:
			if strings.Count(p.ID, "/") != 1 || !reGitHubRepo.MatchString(p.ID) {
				return Invalid("plugin %d: give the GitHub repository as owner/repo", i+1)
			}
			if p.Asset != "" {
				if _, err := regexp.Compile(p.Asset); err != nil {
					return Invalid("plugin %d: asset is not a regular expression: %v", i+1, err)
				}
			}
		case PluginSourceAuto:
			if !reLogicalKey.MatchString(p.ID) {
				return Invalid("plugin %d: give the plugin's name (like luckperms)", i+1)
			}
		case PluginSourceURL:
			if !strings.HasPrefix(p.URL, "https://") && !strings.HasPrefix(p.URL, "http://") {
				return Invalid("plugin %d: give an http(s) URL", i+1)
			}
		case PluginSourceArtifact:
			if !sha256Pattern.MatchString(p.SHA256) {
				return Invalid("plugin %d: give the artifact sha256", i+1)
			}
		case PluginSourceCopy:
			if p.From == "" || p.File == "" {
				return Invalid("plugin %d: give the server and jar to copy", i+1)
			}
			clean, err := CleanPath(p.File)
			if err != nil {
				return Invalid("plugin %d: invalid file %q", i+1, p.File)
			}
			p.File = clean
		default:
			return Invalid("plugin %d: unknown source %q (auto, modrinth, hangar, github, url, artifact, copy)", i+1, p.Source)
		}
		if strings.Contains(p.Version, "{{") {
			if !IsCatalogSource(p.Source) {
				return Invalid("plugin %d: only catalog plugins (auto, modrinth, hangar, github) take a version template", i+1)
			}
			if err := ParseTemplate(fmt.Sprintf("plugin %d version", i+1), p.Version); err != nil {
				return err
			}
		}
		if p.Prerelease && !IsCatalogSource(p.Source) {
			return Invalid("plugin %d: prerelease needs a catalog source", i+1)
		}
		if p.SHA256 != "" && !sha256Pattern.MatchString(p.SHA256) {
			return Invalid("plugin %d: sha256 must be 64 lowercase hex characters", i+1)
		}
		if p.AutoUpdate != nil && *p.AutoUpdate {
			if !IsCatalogSource(p.Source) {
				return Invalid("plugin %d: autoUpdate needs a catalog source (auto, modrinth, hangar, github)", i+1)
			}
			if p.Version != "" && p.Version != "latest" && !strings.Contains(p.Version, "{{") {
				return Invalid("plugin %d: autoUpdate tracks the newest version; clear version %q or turn autoUpdate off", i+1, p.Version)
			}
		}
	}
	if len(s.Config) > 0 {
		if err := ValidateConfigFiles(s.Config); err != nil {
			return err
		}
	}
	if s.Proxy.NamePattern != "" {
		if err := ParseTemplate("namePattern", s.Proxy.NamePattern); err != nil {
			return err
		}
	}
	switch s.Access.Mode {
	case "", AccessOpen, AccessPermission, BlueprintAccessAlways, BlueprintAccessBlocked:
	default:
		return Invalid("access mode must be open, permission, always or blocked")
	}
	if s.Temporary.Duration != "" {
		d, err := time.ParseDuration(s.Temporary.Duration)
		if err != nil || d <= 0 {
			return Invalid("temporary duration must look like 2h or 90m")
		}
	}
	if s.Temporary.TeardownWhenEmptyMinutes < 0 {
		return Invalid("teardownWhenEmptyMinutes must not be negative")
	}
	return nil
}

func validateBlueprintName(name string) error {
	if !objectNamePattern.MatchString(name) {
		return Invalid("names use letters, digits, '.', '_' and '-' (at most 100)")
	}
	return nil
}

// decodeBlueprintFiles turns API file views into stored files.
func decodeBlueprintFiles(views []BlueprintFileView) ([]BlueprintFile, error) {
	if len(views) > MaxBlueprintFiles {
		return nil, Invalid("a blueprint has at most %d files", MaxBlueprintFiles)
	}
	out := make([]BlueprintFile, 0, len(views))
	seen := map[string]bool{}
	total := 0
	for _, v := range views {
		clean, err := CleanPath(v.Path)
		if err != nil {
			return nil, Invalid("invalid file path %q", v.Path)
		}
		if seen[clean] {
			return nil, Invalid("file %s is listed twice", clean)
		}
		seen[clean] = true
		content := ""
		if v.Content != nil {
			content = *v.Content
		}
		var data []byte
		switch v.Encoding {
		case "":
			data = []byte(content)
		case "base64":
			if data, err = base64.StdEncoding.DecodeString(content); err != nil {
				return nil, Invalid("file %s: invalid base64", clean)
			}
		default:
			return nil, Invalid("file %s: unknown encoding %q", clean, v.Encoding)
		}
		if len(data) > MaxTextFile {
			return nil, Invalid("file %s is larger than %d bytes", clean, MaxTextFile)
		}
		total += len(data)
		if total > MaxBlueprintBytes {
			return nil, Invalid("the blueprint files are larger than %d MB together", MaxBlueprintBytes>>20)
		}
		if v.Template {
			if !utf8.Valid(data) {
				return nil, Invalid("file %s: a template must be text", clean)
			}
			if err := ParseTemplate(clean, string(data)); err != nil {
				return nil, err
			}
		}
		out = append(out, BlueprintFile{Path: clean, Content: data, Template: v.Template})
	}
	return out, nil
}

// fileView turns a stored file into its API form (with content when withContent).
func fileView(f *models.NetworkBlueprintFile, withContent bool) BlueprintFileView {
	v := BlueprintFileView{Path: f.Path, Template: f.Template, Size: len(f.Content)}
	if withContent {
		s := string(f.Content)
		if !utf8.Valid(f.Content) {
			s = base64.StdEncoding.EncodeToString(f.Content)
			v.Encoding = "base64"
		}
		v.Content = &s
	}
	return v
}

func blueprintView(row *models.NetworkBlueprint, files []models.NetworkBlueprintFile, withContent bool) (*BlueprintView, error) {
	v := &BlueprintView{ID: row.ID, Name: row.Name, Display: row.Display, Description: row.Description, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, Files: []BlueprintFileView{}}
	if row.RawSpec != "" {
		if err := json.Unmarshal([]byte(row.RawSpec), &v.Spec); err != nil {
			return nil, fmt.Errorf("blueprint %s: %w", row.Name, err)
		}
	}
	for i := range files {
		v.Files = append(v.Files, fileView(&files[i], withContent))
	}
	return v, nil
}

func findBlueprint(db *gorm.DB, ref string) (*models.NetworkBlueprint, error) {
	var row models.NetworkBlueprint
	q := db.Where("name = ?", ref)
	if id, err := strconv.ParseUint(ref, 10, 32); err == nil {
		q = db.Where("id = ? OR name = ?", id, ref)
	}
	if err := q.First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrBlueprintNotFound
		}
		return nil, err
	}
	return &row, nil
}

// LoadBlueprint returns a blueprint's spec and files (content included) by id. Spin-up uses it.
func LoadBlueprint(db *gorm.DB, id uint) (*BlueprintSpec, []BlueprintFile, error) {
	var row models.NetworkBlueprint
	if err := db.First(&row, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrBlueprintNotFound
		}
		return nil, nil, err
	}
	spec := &BlueprintSpec{}
	if row.RawSpec != "" {
		if err := json.Unmarshal([]byte(row.RawSpec), spec); err != nil {
			return nil, nil, fmt.Errorf("blueprint %s: %w", row.Name, err)
		}
	}
	var rows []models.NetworkBlueprintFile
	if err := db.Where("blueprint_id = ?", id).Order("path").Find(&rows).Error; err != nil {
		return nil, nil, err
	}
	files := make([]BlueprintFile, len(rows))
	for i, r := range rows {
		files[i] = BlueprintFile{Path: r.Path, Content: r.Content, Template: r.Template}
	}
	return spec, files, nil
}

// ListBlueprints returns every blueprint (files without content), by name.
func ListBlueprints(db *gorm.DB) ([]BlueprintView, error) {
	var rows []models.NetworkBlueprint
	if err := db.Order("name").Find(&rows).Error; err != nil {
		return nil, err
	}
	type fileRow struct {
		BlueprintID uint
		Path        string
		Template    bool
		Size        int
	}
	var files []fileRow
	if err := db.Model(&models.NetworkBlueprintFile{}).Select("blueprint_id, path, template, length(content) AS size").Order("path").Scan(&files).Error; err != nil {
		// SQL Server has no length(); load the content instead
		var full []models.NetworkBlueprintFile
		if err := db.Order("path").Find(&full).Error; err != nil {
			return nil, err
		}
		files = files[:0]
		for _, f := range full {
			files = append(files, fileRow{BlueprintID: f.BlueprintID, Path: f.Path, Template: f.Template, Size: len(f.Content)})
		}
	}
	byBP := map[uint][]fileRow{}
	for _, f := range files {
		byBP[f.BlueprintID] = append(byBP[f.BlueprintID], f)
	}
	out := make([]BlueprintView, 0, len(rows))
	for i := range rows {
		v, err := blueprintView(&rows[i], nil, false)
		if err != nil {
			return nil, err
		}
		for _, f := range byBP[rows[i].ID] {
			v.Files = append(v.Files, BlueprintFileView{Path: f.Path, Template: f.Template, Size: f.Size})
		}
		out = append(out, *v)
	}
	return out, nil
}

// GetBlueprint returns a blueprint by id or name, with file contents.
func GetBlueprint(db *gorm.DB, ref string) (*BlueprintView, error) {
	row, err := findBlueprint(db, ref)
	if err != nil {
		return nil, err
	}
	var files []models.NetworkBlueprintFile
	if err := db.Where("blueprint_id = ?", row.ID).Order("path").Find(&files).Error; err != nil {
		return nil, err
	}
	return blueprintView(row, files, true)
}

// SaveBlueprint creates (ID 0) or updates a blueprint. Files replace the stored files when not nil.
func SaveBlueprint(db *gorm.DB, v *BlueprintView) error {
	v.Name = strings.TrimSpace(v.Name)
	if err := validateBlueprintName(v.Name); err != nil {
		return err
	}
	if len(v.Display) > 100 || len(v.Description) > 1000 {
		return Invalid("display is at most 100 and description 1000 characters")
	}
	if err := v.Spec.Validate(); err != nil {
		return err
	}
	var files []BlueprintFile
	if v.Files != nil {
		var err error
		if files, err = decodeBlueprintFiles(v.Files); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(v.Spec)
	if err != nil {
		return err
	}
	if len(raw) > 65536 {
		return Invalid("the blueprint spec is larger than 64 KB")
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var dup models.NetworkBlueprint
		if err := tx.Where("name = ? AND id <> ?", v.Name, v.ID).First(&dup).Error; err == nil {
			return Invalid("a blueprint named %s exists", v.Name)
		}
		row := models.NetworkBlueprint{ID: v.ID, Name: v.Name, Display: v.Display, Description: v.Description, RawSpec: string(raw)}
		if v.ID != 0 {
			var cur models.NetworkBlueprint
			if err := tx.First(&cur, v.ID).Error; err != nil {
				return ErrBlueprintNotFound
			}
			row.CreatedAt = cur.CreatedAt
		}
		if err := tx.Save(&row).Error; err != nil {
			return err
		}
		v.ID = row.ID
		if v.Files == nil {
			return nil
		}
		if err := tx.Where("blueprint_id = ?", row.ID).Delete(&models.NetworkBlueprintFile{}).Error; err != nil {
			return err
		}
		for _, f := range files {
			if err := tx.Create(&models.NetworkBlueprintFile{BlueprintID: row.ID, Path: f.Path, Content: f.Content, Template: f.Template}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// DeleteBlueprint removes a blueprint and its files. Servers spun up from it keep running; their link
// to it is cleared, because SQLite may give the id to the next blueprint and they would then follow
// that blueprint's plugin auto-update.
func DeleteBlueprint(db *gorm.DB, id uint) error {
	return db.Transaction(func(tx *gorm.DB) error {
		res := tx.Delete(&models.NetworkBlueprint{}, id)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrBlueprintNotFound
		}
		if err := tx.Model(&models.NetworkMember{}).Where("blueprint_id = ?", id).Update("blueprint_id", nil).Error; err != nil {
			return err
		}
		return tx.Where("blueprint_id = ?", id).Delete(&models.NetworkBlueprintFile{}).Error
	})
}

// BlueprintImportRequest copies files and plugins of an existing server into a blueprint.
type BlueprintImportRequest struct {
	// Server is a server id, proxy name or name.
	Server string `json:"server"`
	// Files are paths on the server, stored as blueprint files (replacing files with the same path).
	Files []string `json:"files"`
	// Plugins are plugin ids (or jar file names) detected on the server, added as copy plugins.
	Plugins []string `json:"plugins"`
	// Template stores the imported files as templates.
	Template bool `json:"template,omitempty"`
}

// BlueprintImportResult says what an import did.
type BlueprintImportResult struct {
	Files    []string          `json:"files"`
	Plugins  []BlueprintPlugin `json:"plugins"`
	Warnings []string          `json:"warnings,omitempty"`
	// Blueprint is the updated blueprint.
	Blueprint *BlueprintView `json:"blueprint"`
}

// ImportBlueprint copies files and plugin references from a server into a blueprint.
func ImportBlueprint(ctx context.Context, env *Env, ref string, req BlueprintImportRequest) (*BlueprintImportResult, error) {
	row, err := findBlueprint(env.DB, ref)
	if err != nil {
		return nil, err
	}
	if req.Server == "" {
		return nil, Invalid("pick the server to import from")
	}
	if len(req.Files) == 0 && len(req.Plugins) == 0 {
		return nil, Invalid("pick files or plugins to import")
	}
	inv, err := BuildInventory(ctx, env)
	if err != nil {
		return nil, err
	}
	member := inv.Member(req.Server)
	if member == nil {
		return nil, pufferpanel.ErrServerNotFound
	}
	serverID := member.ServerID
	res := &BlueprintImportResult{Files: []string{}, Plugins: []BlueprintPlugin{}}

	var imported []models.NetworkBlueprintFile
	for _, p := range req.Files {
		clean, err := CleanPath(p)
		if err != nil {
			return nil, Invalid("invalid file path %q", p)
		}
		data, err := env.Files.ReadFile(ctx, serverID, clean, MaxTextFile)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", clean, err)
		}
		tmpl := req.Template && utf8.Valid(data)
		if tmpl {
			if err := ParseTemplate(clean, string(data)); err != nil {
				tmpl = false
				res.Warnings = append(res.Warnings, fmt.Sprintf("%s contains {{ }} that is not a valid template; stored as a plain file", clean))
			}
		}
		imported = append(imported, models.NetworkBlueprintFile{BlueprintID: row.ID, Path: clean, Content: data, Template: tmpl})
		res.Files = append(res.Files, clean)
	}

	spec := BlueprintSpec{}
	if row.RawSpec != "" {
		if err := json.Unmarshal([]byte(row.RawSpec), &spec); err != nil {
			return nil, err
		}
	}
	if len(req.Plugins) > 0 {
		det := inv.Detections[serverID]
		if det == nil {
			return nil, Invalid("no plugins were detected on %s", member.Name)
		}
		all := append(append([]PluginInfo{}, det.Plugins...), det.Mods...)
		for _, want := range req.Plugins {
			var found *PluginInfo
			for i := range all {
				if strings.EqualFold(all[i].ID, want) || all[i].File == want || path.Base(all[i].File) == want {
					found = &all[i]
					break
				}
			}
			if found == nil {
				return nil, Invalid("plugin %s is not on %s", want, member.Name)
			}
			bp, warn, err := importPlugin(ctx, env, serverID, det.Software, found)
			if err != nil {
				return nil, err
			}
			if warn != "" {
				res.Warnings = append(res.Warnings, warn)
			}
			replaced := false
			for i := range spec.Plugins {
				// the same plugin from another source (a jar copied before its GitHub source was known) is replaced too
				samePlugin := bp.Name != "" && normName(spec.Plugins[i].Name) == normName(bp.Name)
				if pluginKey(spec.Plugins[i]) == pluginKey(bp) || samePlugin || spec.Plugins[i].Source == PluginSourceCopy && strings.EqualFold(spec.Plugins[i].ID, bp.ID) {
					spec.Plugins[i] = bp
					replaced = true
				}
			}
			if !replaced {
				spec.Plugins = append(spec.Plugins, bp)
			}
			res.Plugins = append(res.Plugins, bp)
		}
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	err = env.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.NetworkBlueprint{}).Where("id = ?", row.ID).Update("spec", string(raw)).Error; err != nil {
			return err
		}
		for _, f := range imported {
			if err := tx.Where("blueprint_id = ? AND path = ?", row.ID, f.Path).Delete(&models.NetworkBlueprintFile{}).Error; err != nil {
				return err
			}
			f := f
			if err := tx.Create(&f).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(res.Files)
	if res.Blueprint, err = GetBlueprint(env.DB, strconv.FormatUint(uint64(row.ID), 10)); err != nil {
		return nil, err
	}
	return res, nil
}

func pluginKey(p BlueprintPlugin) string {
	return p.Source + "|" + strings.ToLower(p.ID) + "|" + p.SHA256
}

// importPlugin returns the blueprint entry for a plugin of a server. A plugin with a known download source (a
// remembered mapping or the built-in registry: Modrinth, Hangar, GitHub releases) is downloaded from it at
// spin-up, on latest and kept up to date, so the blueprint does not depend on the server. Otherwise the jar is
// stored in the panel artifact cache; when the cache cannot take it, the entry references the jar on the server
// ("copy", pinned by sha256).
func importPlugin(ctx context.Context, env *Env, serverID, software string, pi *PluginInfo) (BlueprintPlugin, string, error) {
	if res, err := ResolvePlugin(env.DB, PluginIdent{ID: pi.ID, Name: pi.Name, Software: software}); err != nil {
		return BlueprintPlugin{}, "", err
	} else if res.Source != nil && (res.By == ResolvedRemembered || res.By == ResolvedKnown) {
		on := true
		bp := BlueprintPlugin{Source: res.Source.Source, ID: res.Source.ID, Asset: res.Source.Asset, Prerelease: res.Source.Prerelease,
			Name: pi.Name, AutoUpdate: &on}
		return bp, "", nil
	}
	open := func() (io.ReadCloser, error) {
		r, _, err := env.Files.Open(ctx, serverID, pi.File)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", pi.File, err)
		}
		return r, nil
	}
	r, err := open()
	if err != nil {
		return BlueprintPlugin{}, "", err
	}
	art, storeErr := ArtifactsFor(env).Put(r, ArtifactMeta{Name: pi.Name, Version: pi.Version, Source: "server",
		SourceRef: serverID + ":" + pi.File, FileName: path.Base(pi.File)}, Checksums{})
	_ = r.Close()
	if storeErr == nil {
		return BlueprintPlugin{Source: PluginSourceArtifact, ID: pi.ID, Name: pi.Name, Version: pi.Version, SHA256: art.SHA256}, "", nil
	}
	if r, err = open(); err != nil {
		return BlueprintPlugin{}, "", err
	}
	defer r.Close()
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return BlueprintPlugin{}, "", fmt.Errorf("%s: %w", pi.File, err)
	}
	sha := hex.EncodeToString(h.Sum(nil))
	bp := BlueprintPlugin{Source: PluginSourceCopy, ID: pi.ID, Name: pi.Name, Version: pi.Version, From: serverID, File: pi.File, SHA256: sha}
	return bp, fmt.Sprintf("%s could not be stored in the artifact cache (%s); it is copied from %s on the server at spin-up, pinned by sha256", pi.Name, storeErr, pi.File), nil
}
