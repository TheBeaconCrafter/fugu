package beaconlabs

import (
	"path"
	"strings"
	"sync"
	"time"
)

// PluginID is the plugin's Velocity id. Velocity keeps a plugin's data in
// plugins/<id>, so the real folder is plugins/beaconlabsvelocity, while
// DefaultPluginDir (kept for compatibility with stored settings) uses the
// display name.
const PluginID = "beaconlabsvelocity"

// ResolvePluginDir finds the plugin folder on the proxy server. Linux file
// names are case-sensitive, but people (and Fugu's own default) write the
// folder as "BeaconLabsVelocity" while Velocity creates "beaconlabsvelocity".
// The parent folder is listed and the configured name matched without case:
//
//   - an exact match wins, except that for the default name the folder
//     Velocity really uses (the plugin id) is preferred when both exist
//   - otherwise the first case-insensitive match is used
//   - when nothing matches (or listing fails) the configured path is kept
//
// Results are cached per server for a minute.
func ResolvePluginDir(gw Gateway, server, dir string) string {
	dir = strings.TrimSuffix(strings.TrimSpace(dir), "/")
	if dir == "" {
		dir = DefaultPluginDir
	}
	key := server + "\x00" + dir
	if v, ok := pluginDirs.get(key); ok {
		return v
	}
	resolved := resolvePluginDir(gw, server, dir)
	pluginDirs.put(key, resolved)
	return resolved
}

func resolvePluginDir(gw Gateway, server, dir string) string {
	parent, base := path.Split(dir)
	parent = strings.TrimSuffix(parent, "/")
	if parent == "" {
		parent = "."
	}
	entries, err := gw.ListDir(server, parent)
	if err != nil {
		return dir
	}
	join := func(name string) string {
		if parent == "." {
			return name
		}
		return parent + "/" + name
	}
	exact, byID, first := false, false, ""
	for _, e := range entries {
		if e.File || !strings.EqualFold(e.Name, base) {
			continue
		}
		switch {
		case e.Name == base:
			exact = true
		case e.Name == PluginID:
			byID = true
		}
		if first == "" {
			first = e.Name
		}
	}
	isDefault := strings.EqualFold(base, PluginID)
	switch {
	case isDefault && byID && strings.EqualFold(dir, DefaultPluginDir):
		return join(PluginID)
	case exact:
		return dir
	case first != "":
		return join(first)
	}
	return dir
}

// ResolvedPluginFile is PluginFile inside the resolved plugin folder.
func ResolvedPluginFile(gw Gateway, server, dir, name string) string {
	return ResolvePluginDir(gw, server, dir) + "/" + name
}

type dirCache struct {
	mu      sync.Mutex
	entries map[string]dirCacheEntry
}

type dirCacheEntry struct {
	value string
	at    time.Time
}

const pluginDirTTL = time.Minute

var pluginDirs = &dirCache{entries: map[string]dirCacheEntry{}}

func (c *dirCache) get(key string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || time.Since(e.at) > pluginDirTTL {
		return "", false
	}
	return e.value, true
}

func (c *dirCache) put(key, value string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) > 256 {
		c.entries = map[string]dirCacheEntry{}
	}
	c.entries[key] = dirCacheEntry{value, time.Now()}
}

// ResetPluginDirCache forgets resolved folders (settings changed, tests).
func ResetPluginDirCache() {
	pluginDirs.mu.Lock()
	defer pluginDirs.mu.Unlock()
	pluginDirs.entries = map[string]dirCacheEntry{}
}
