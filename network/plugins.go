package network

import (
	"archive/zip"
	"context"
	"encoding/json"
	"path"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"go.yaml.in/yaml/v3"
	"gorm.io/gorm/clause"
)

// Plugin platforms (PluginInfo.Platform).
const (
	PlatformBukkit   = "bukkit"
	PlatformPaper    = "paper"
	PlatformBungee   = "bungee"
	PlatformVelocity = "velocity"
	PlatformFabric   = "fabric"
	PlatformQuilt    = "quilt"
	PlatformForge    = "forge"
	PlatformNeoForge = "neoforge"
)

// parseDescriptors reads every plugin/mod descriptor a jar has. A jar may carry several (one plugin for Paper
// and Velocity); the first one is the primary.
func parseDescriptors(zr *zip.Reader) []PluginInfo {
	var out []PluginInfo
	implVersion := ""
	if data, ok := readJarEntry(zr, "META-INF/MANIFEST.MF"); ok {
		implVersion = parseManifest(data)["Implementation-Version"]
	}
	yamlPlugin := func(name, platform string) {
		data, ok := readJarEntry(zr, name)
		if !ok {
			return
		}
		var d struct {
			Name        string   `yaml:"name"`
			Version     any      `yaml:"version"`
			Author      string   `yaml:"author"`
			Authors     []string `yaml:"authors"`
			Description string   `yaml:"description"`
		}
		if yaml.Unmarshal(data, &d) != nil || d.Name == "" {
			return
		}
		authors := d.Authors
		if d.Author != "" {
			authors = append([]string{d.Author}, authors...)
		}
		out = append(out, PluginInfo{ID: strings.ToLower(d.Name), Name: d.Name, Version: anyString(d.Version), Platform: platform,
			Authors: authors, Description: d.Description})
	}
	yamlPlugin("paper-plugin.yml", PlatformPaper)
	if len(out) == 0 {
		yamlPlugin("plugin.yml", PlatformBukkit)
	}
	yamlPlugin("bungee.yml", PlatformBungee)

	if data, ok := readJarEntry(zr, "velocity-plugin.json"); ok {
		var d struct {
			ID          string   `json:"id"`
			Name        string   `json:"name"`
			Version     string   `json:"version"`
			Authors     []string `json:"authors"`
			Description string   `json:"description"`
		}
		if json.Unmarshal(data, &d) == nil && d.ID != "" {
			out = append(out, PluginInfo{ID: strings.ToLower(d.ID), Name: firstNonEmpty(d.Name, d.ID), Version: d.Version,
				Platform: PlatformVelocity, Authors: d.Authors, Description: d.Description})
		}
	}
	if data, ok := readJarEntry(zr, "fabric.mod.json"); ok {
		var d struct {
			ID          string            `json:"id"`
			Name        string            `json:"name"`
			Version     string            `json:"version"`
			Authors     []json.RawMessage `json:"authors"`
			Description string            `json:"description"`
		}
		if json.Unmarshal(data, &d) == nil && d.ID != "" {
			out = append(out, PluginInfo{ID: strings.ToLower(d.ID), Name: firstNonEmpty(d.Name, d.ID), Version: d.Version,
				Platform: PlatformFabric, Authors: fabricAuthors(d.Authors), Description: d.Description})
		}
	}
	if data, ok := readJarEntry(zr, "quilt.mod.json"); ok {
		var d struct {
			Loader struct {
				ID       string `json:"id"`
				Version  string `json:"version"`
				Metadata struct {
					Name        string `json:"name"`
					Description string `json:"description"`
				} `json:"metadata"`
			} `json:"quilt_loader"`
		}
		if json.Unmarshal(data, &d) == nil && d.Loader.ID != "" {
			out = append(out, PluginInfo{ID: strings.ToLower(d.Loader.ID), Name: firstNonEmpty(d.Loader.Metadata.Name, d.Loader.ID),
				Version: d.Loader.Version, Platform: PlatformQuilt, Description: d.Loader.Metadata.Description})
		}
	}
	for _, f := range []struct{ name, platform string }{{"META-INF/neoforge.mods.toml", PlatformNeoForge}, {"META-INF/mods.toml", PlatformForge}} {
		data, ok := readJarEntry(zr, f.name)
		if !ok {
			continue
		}
		var d struct {
			Mods []struct {
				ModID       string `toml:"modId"`
				Version     string `toml:"version"`
				DisplayName string `toml:"displayName"`
				Authors     any    `toml:"authors"`
				Description string `toml:"description"`
			} `toml:"mods"`
		}
		if toml.Unmarshal(data, &d) != nil || len(d.Mods) == 0 || d.Mods[0].ModID == "" {
			continue
		}
		m := d.Mods[0]
		version := m.Version
		if strings.Contains(version, "${") {
			version = implVersion
		}
		var authors []string
		if a := anyString(m.Authors); a != "" {
			authors = []string{a}
		}
		out = append(out, PluginInfo{ID: strings.ToLower(m.ModID), Name: firstNonEmpty(m.DisplayName, m.ModID), Version: version,
			Platform: f.platform, Authors: authors, Description: strings.TrimSpace(m.Description)})
		break
	}
	return out
}

func fabricAuthors(raw []json.RawMessage) []string {
	var out []string
	for _, r := range raw {
		var s string
		if json.Unmarshal(r, &s) == nil {
			out = append(out, s)
			continue
		}
		var o struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(r, &o) == nil && o.Name != "" {
			out = append(out, o.Name)
		}
	}
	return out
}

func anyString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case []any:
		parts := make([]string, 0, len(t))
		for _, x := range t {
			parts = append(parts, anyString(x))
		}
		return strings.Join(parts, ", ")
	default:
		data, _ := json.Marshal(t)
		return strings.Trim(string(data), `"`)
	}
}

// pluginFromJarInfo turns an inspected jar into the PluginInfo of a file (fallback: the file name).
func pluginFromJarInfo(file string, size, modTime int64, info *JarInfo, err error) PluginInfo {
	p := PluginInfo{File: file, Size: size, ModTime: modTime}
	if err != nil {
		p.Error = err.Error()
	}
	if info != nil {
		p.SHA256 = info.SHA256
	}
	if info != nil && len(info.Plugins) > 0 {
		d := info.Plugins[0]
		p.ID, p.Name, p.Version, p.Platform, p.Authors, p.Description = d.ID, d.Name, d.Version, d.Platform, d.Authors, d.Description
		if strings.Contains(p.Version, "${") {
			// an unfilled build placeholder (ViaRewind's velocity-plugin.json): another descriptor or the manifest
			// knows the version
			p.Version = ""
			for _, o := range info.Plugins[1:] {
				if o.Version != "" && !strings.Contains(o.Version, "${") {
					p.Version = o.Version
					break
				}
			}
			if p.Version == "" && !strings.Contains(info.ImplVersion, "${") {
				p.Version = info.ImplVersion
			}
		}
		return p
	}
	base := strings.TrimSuffix(path.Base(file), ".jar")
	p.ID = strings.ToLower(base)
	p.Name = base
	if p.Error == "" {
		p.Error = "no plugin or mod descriptor in the jar"
	}
	return p
}

// pluginCacheRows is the network_plugin_cache of one server by file, read with one query (nil: read per file).
type pluginCacheRows map[string]models.NetworkPluginCache

// loadPluginCache reads every cached jar descriptor of a server at once, so a detection does not query the
// database once per plugin.
func loadPluginCache(env *Env, serverID string) pluginCacheRows {
	if env.DB == nil {
		return nil
	}
	var rows []models.NetworkPluginCache
	if err := env.DB.Where("server_id = ?", serverID).Find(&rows).Error; err != nil {
		return nil
	}
	out := make(pluginCacheRows, len(rows))
	for _, r := range rows {
		out[r.File] = r
	}
	return out
}

// cachedJarInfoFrom returns the inspected jar of a server file, from network_plugin_cache when size and
// modification time match, else by reading the jar (and caching it). cache holds the server's rows read
// beforehand (nil: query the row).
func cachedJarInfoFrom(ctx context.Context, env *Env, cache pluginCacheRows, serverID, file string, size, modTime int64) (*JarInfo, error) {
	var row models.NetworkPluginCache
	found := false
	if cache != nil {
		row, found = cache[file]
	} else if env.DB != nil {
		found = env.DB.Where("server_id = ? AND file = ?", serverID, file).Limit(1).Find(&row).Error == nil && row.File != ""
	}
	if found && row.Size == size && row.ModTime == modTime {
		info := &JarInfo{}
		// rows cached before jars were hashed are read once more
		if json.Unmarshal([]byte(row.RawDescriptor), info) == nil && info.SHA256 != "" {
			return info, nil
		}
	}
	jar, err := openServerJar(ctx, env, serverID, file)
	if err != nil {
		return nil, err
	}
	defer jar.Close()
	info := inspectJar(jar.Reader)
	info.SHA256 = jar.SHA256
	if env.DB != nil {
		raw, _ := json.Marshal(info)
		row := models.NetworkPluginCache{ServerID: serverID, File: file, Size: size, ModTime: modTime, RawDescriptor: string(raw), UpdatedAt: env.now()}
		if err := env.DB.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error; err != nil {
			env.logf("network: caching %s of %s: %v", file, serverID, err)
		}
	}
	return info, nil
}

// ListPlugins reads the plugin or mod jars of a server folder (plugins or mods). Disabled jars
// (*.jar.disabled) are left out. A missing folder is no error.
func ListPlugins(ctx context.Context, env *Env, serverID, dir string) ([]PluginInfo, error) {
	return listPlugins(ctx, env, loadPluginCache(env, serverID), serverID, dir)
}

func listPlugins(ctx context.Context, env *Env, cache pluginCacheRows, serverID, dir string) ([]PluginInfo, error) {
	entries, err := env.Files.List(ctx, serverID, dir)
	if IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := []PluginInfo{}
	for _, e := range entries {
		if !e.File || !strings.HasSuffix(strings.ToLower(e.Name), ".jar") {
			continue
		}
		file := dir + "/" + e.Name
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		info, err := cachedJarInfoFrom(ctx, env, cache, serverID, file, e.Size, e.Modified)
		out = append(out, pluginFromJarInfo(file, e.Size, e.Modified, info, err))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// FindPlugin returns the installed plugin or mod with an id (case-insensitive), or nil.
func FindPlugin(d *Detection, id string) *PluginInfo {
	if d == nil {
		return nil
	}
	for _, list := range [][]PluginInfo{d.Plugins, d.Mods} {
		for i := range list {
			if strings.EqualFold(list[i].ID, id) {
				return &list[i]
			}
		}
	}
	return nil
}
