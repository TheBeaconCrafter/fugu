package network

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
)

// ErrConfigSetNotFound is returned for an unknown config set.
var ErrConfigSetNotFound = pufferpanel.CreateError("config set not found", "ErrNetworkConfigSetNotFound")

// ConfigFileSpec is one file of a config set or blueprint: key patches for a known format, a whole-file
// template (rendered per server) or raw content (written as is). Exactly one of Patches, Template and Raw is
// used, in that order.
type ConfigFileSpec struct {
	Path string `json:"path" yaml:"path"`
	// Format overrides the format guessed from the path (properties, yaml, toml, json).
	Format   string  `json:"format,omitempty" yaml:"format,omitempty"`
	Patches  []Patch `json:"patches,omitempty" yaml:"patches,omitempty"`
	Template string  `json:"template,omitempty" yaml:"template,omitempty"`
	Raw      string  `json:"raw,omitempty" yaml:"raw,omitempty"`
}

// ConfigSetSpec is the stored part of a config set.
type ConfigSetSpec struct {
	Selector Selector         `json:"selector" yaml:"selector"`
	Files    []ConfigFileSpec `json:"files" yaml:"files"`
	// Vars are the set's template variables; groups and ServerVars override them.
	Vars map[string]string `json:"vars,omitempty" yaml:"vars,omitempty"`
	// ServerVars override variables per server (key: server id, proxy name or name).
	ServerVars map[string]map[string]string `json:"serverVars,omitempty" yaml:"serverVars,omitempty"`
}

// ConfigSetView is a config set as the API returns and accepts it.
type ConfigSetView struct {
	ID          uint   `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	ConfigSetSpec
}

var objectNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`)

// ValidateConfigFiles checks file specs (paths, formats, template syntax).
func ValidateConfigFiles(files []ConfigFileSpec) error {
	seen := map[string]bool{}
	for i := range files {
		f := &files[i]
		clean, err := CleanPath(f.Path)
		if err != nil {
			return Invalid("file %d: invalid path %q", i+1, f.Path)
		}
		f.Path = clean
		if seen[clean] {
			return Invalid("file %s is listed twice", clean)
		}
		seen[clean] = true
		if f.Format != "" && !ValidFormat(f.Format) {
			return Invalid("file %s: unknown format %q (properties, yaml, toml, json)", clean, f.Format)
		}
		switch {
		case len(f.Patches) > 0:
			if f.Format == "" && FormatForPath(clean) == "" {
				return Invalid("file %s: set a format to patch it", clean)
			}
			for j, p := range f.Patches {
				switch p.Op {
				case PatchSet, PatchUnset, PatchAppend, PatchRemove:
				default:
					return Invalid("file %s patch %d: unknown op %q (set, unset, append, remove)", clean, j+1, p.Op)
				}
				if p.Path == "" {
					return Invalid("file %s patch %d: empty path", clean, j+1)
				}
				if f.formatOf() != FormatProperties {
					if _, err := parseKeyPath(p.Path); err != nil {
						return Invalid("file %s patch %d: %s", clean, j+1, err.Error())
					}
				}
				if err := checkTemplates(clean, normalizePatchValue(p.Value)); err != nil {
					return err
				}
			}
		case f.Template != "":
			if err := ParseTemplate(clean, f.Template); err != nil {
				return err
			}
		case f.Raw != "":
		default:
			return Invalid("file %s: give patches, a template or raw content", clean)
		}
		if len(f.Template) > MaxTextFile || len(f.Raw) > MaxTextFile {
			return Invalid("file %s is larger than %d bytes", clean, MaxTextFile)
		}
	}
	return nil
}

func checkTemplates(name string, v any) error {
	switch t := v.(type) {
	case string:
		if strings.Contains(t, "{{") {
			return ParseTemplate(name, t)
		}
	case []any:
		for _, x := range t {
			if err := checkTemplates(name, x); err != nil {
				return err
			}
		}
	case map[string]any:
		for _, x := range t {
			if err := checkTemplates(name, x); err != nil {
				return err
			}
		}
	}
	return nil
}

func (f *ConfigFileSpec) formatOf() string {
	if f.Format != "" {
		return f.Format
	}
	return FormatForPath(f.Path)
}

// Validate checks a config set and cleans its paths.
func (v *ConfigSetView) Validate() error {
	v.Name = strings.TrimSpace(v.Name)
	if !objectNamePattern.MatchString(v.Name) {
		return Invalid("names use letters, digits, '.', '_' and '-' (at most 100)")
	}
	if len(v.Description) > 1000 {
		return Invalid("the description is longer than 1000 characters")
	}
	if len(v.Files) == 0 {
		return Invalid("a config set needs at least one file")
	}
	return ValidateConfigFiles(v.Files)
}

func configSetView(row *models.NetworkConfigSet) (*ConfigSetView, error) {
	v := &ConfigSetView{ID: row.ID, Name: row.Name, Description: row.Description}
	if row.RawSpec != "" {
		if err := json.Unmarshal([]byte(row.RawSpec), &v.ConfigSetSpec); err != nil {
			return nil, fmt.Errorf("config set %s: %w", row.Name, err)
		}
	}
	if v.Files == nil {
		v.Files = []ConfigFileSpec{}
	}
	return v, nil
}

// ListConfigSets returns every config set, by name.
func ListConfigSets(db *gorm.DB) ([]ConfigSetView, error) {
	var rows []models.NetworkConfigSet
	if err := db.Order("name").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]ConfigSetView, 0, len(rows))
	for i := range rows {
		v, err := configSetView(&rows[i])
		if err != nil {
			return nil, err
		}
		out = append(out, *v)
	}
	return out, nil
}

// GetConfigSet returns a config set by id or name.
func GetConfigSet(db *gorm.DB, ref string) (*ConfigSetView, error) {
	var row models.NetworkConfigSet
	q := db.Where("name = ?", ref)
	if id, err := strconv.ParseUint(ref, 10, 32); err == nil {
		q = db.Where("id = ? OR name = ?", id, ref)
	}
	if err := q.First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrConfigSetNotFound
		}
		return nil, err
	}
	return configSetView(&row)
}

// SaveConfigSet creates (ID 0) or updates a config set after validating it.
func SaveConfigSet(db *gorm.DB, v *ConfigSetView) error {
	if err := v.Validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(v.ConfigSetSpec)
	if err != nil {
		return err
	}
	if len(raw) > 65536 {
		return Invalid("the config set is larger than 64 KB; store big files in a blueprint")
	}
	var dup models.NetworkConfigSet
	if err := db.Where("name = ? AND id <> ?", v.Name, v.ID).First(&dup).Error; err == nil {
		return Invalid("a config set named %s exists", v.Name)
	}
	row := models.NetworkConfigSet{ID: v.ID, Name: v.Name, Description: v.Description, RawSpec: string(raw)}
	if v.ID != 0 {
		var cur models.NetworkConfigSet
		if err := db.First(&cur, v.ID).Error; err != nil {
			return ErrConfigSetNotFound
		}
		row.CreatedAt = cur.CreatedAt
	}
	if err := db.Save(&row).Error; err != nil {
		return err
	}
	v.ID = row.ID
	return nil
}

// DeleteConfigSet removes a config set.
func DeleteConfigSet(db *gorm.DB, id uint) error {
	res := db.Delete(&models.NetworkConfigSet{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrConfigSetNotFound
	}
	return nil
}

// groupSpecs turns the inventory's groups into selector input.
func groupSpecs(inv *Inventory) map[string]GroupSpec {
	out := map[string]GroupSpec{}
	for _, g := range inv.Groups {
		out[g.Name] = GroupSpec{Servers: g.Servers, Match: g.Match, Vars: g.Vars}
	}
	return out
}

// serverVarsFor returns the server overrides that apply to a member (by id, proxy name or name).
func serverVarsFor(spec map[string]map[string]string, m *MemberView) map[string]string {
	out := map[string]string{}
	keys := make([]string, 0, len(spec))
	for k := range spec {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if k == m.ServerID || m.ProxyName != "" && strings.EqualFold(k, m.ProxyName) || strings.EqualFold(k, m.Name) {
			for vk, vv := range spec[k] {
				out[vk] = vv
			}
		}
	}
	return out
}

// FileResult is the outcome of rendering one config file for one server.
type FileResult struct {
	Path    string `json:"path"`
	Format  string `json:"format"`
	Exists  bool   `json:"exists"`
	Changed bool   `json:"changed"`
	// Before and After are redacted (secret values replaced by <secret:name>).
	Before    string `json:"before"`
	After     string `json:"after"`
	Truncated bool   `json:"truncated,omitempty"`
	Error     string `json:"error,omitempty"`

	beforeRaw []byte
	afterRaw  []byte
}

// maxConfigDiffText caps the before/after text a plan or preview carries.
const maxConfigDiffText = 256 * 1024

// RenderConfigFile computes the new content of one file on a server (without writing it).
func RenderConfigFile(ctx context.Context, env *Env, serverID string, f ConfigFileSpec, r *Renderer) FileResult {
	res := FileResult{Path: f.Path, Format: f.formatOf()}
	before, err := env.Files.ReadFile(ctx, serverID, f.Path, MaxTextFile)
	switch {
	case err == nil:
		res.Exists = true
	case IsNotFound(err):
		before = nil
	default:
		res.Error = err.Error()
		return res
	}
	res.beforeRaw = before
	after, err := renderFileContent(f, before, r)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	res.afterRaw = after
	res.Changed = !res.Exists || !bytes.Equal(before, after)
	if len(before) > maxConfigDiffText || len(after) > maxConfigDiffText || !utf8.Valid(before) || !utf8.Valid(after) {
		res.Truncated = true
	} else {
		res.Before = r.Redact(string(before))
		res.After = r.Redact(string(after))
	}
	return res
}

func renderFileContent(f ConfigFileSpec, before []byte, r *Renderer) ([]byte, error) {
	switch {
	case len(f.Patches) > 0:
		patches := make([]Patch, len(f.Patches))
		for i, p := range f.Patches {
			v, err := r.RenderValue(f.Path, normalizePatchValue(p.Value))
			if err != nil {
				return nil, err
			}
			path, err := r.Render(f.Path, p.Path)
			if err != nil {
				return nil, err
			}
			patches[i] = Patch{Op: p.Op, Path: path, Value: v}
		}
		return PatchFile(f.formatOf(), before, patches)
	case f.Template != "":
		out, err := r.Render(f.Path, f.Template)
		if err != nil {
			return nil, err
		}
		return []byte(out), nil
	}
	return []byte(f.Raw), nil
}

func hashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ServerPreview is the preview of a config set on one server.
type ServerPreview struct {
	ServerID string       `json:"serverId"`
	Name     string       `json:"name"`
	Files    []FileResult `json:"files"`
}

// ConfigPreview is POST /configsets/:id/preview.
type ConfigPreview struct {
	Servers  []ServerPreview `json:"servers"`
	Warnings []string        `json:"warnings,omitempty"`
}

// resolveConfigTargets resolves a selector against the inventory.
func resolveConfigTargets(inv *Inventory, sel Selector) ([]*MemberView, []string) {
	ids, missing := sel.Resolve(inv.Members, groupSpecs(inv))
	var warnings []string
	for _, m := range missing {
		warnings = append(warnings, "not found: "+m)
	}
	out := make([]*MemberView, 0, len(ids))
	for _, id := range ids {
		if m := inv.Member(id); m != nil {
			out = append(out, m)
		}
	}
	return out, warnings
}

// PreviewConfigSet renders a config set for its servers (or only servers, when given) without writing.
func PreviewConfigSet(ctx context.Context, env *Env, spec ConfigSetSpec, only []string) (*ConfigPreview, error) {
	inv, err := BuildInventory(ctx, env)
	if err != nil {
		return nil, err
	}
	targets, warnings := resolveConfigTargets(inv, spec.Selector)
	out := &ConfigPreview{Servers: []ServerPreview{}, Warnings: warnings}
	for _, m := range targets {
		if len(only) > 0 && !containsFold(only, m.ServerID) {
			continue
		}
		r := NewRenderer(NewTemplateData(m, inv.Groups, spec.Vars, serverVarsFor(spec.ServerVars, m)), DBSecrets(env.DB))
		sp := ServerPreview{ServerID: m.ServerID, Name: m.Name, Files: []FileResult{}}
		for _, f := range spec.Files {
			sp.Files = append(sp.Files, RenderConfigFile(ctx, env, m.ServerID, f, r))
		}
		out.Servers = append(out.Servers, sp)
	}
	return out, nil
}
