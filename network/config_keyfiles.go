package network

import (
	"bytes"
	"context"
	"path"
	"sort"
	"strings"
	"unicode/utf8"
)

// Key files: the config files the network screen knows and offers a simple editor for.

// EditorField is one field of a key file's simple editor.
type EditorField struct {
	// Key is the patch path of the value.
	Key   string `json:"key"`
	Label string `json:"label"`
	// Type is string, text, int, bool, enum, list (of strings) or map (string to string or list).
	Type    string   `json:"type"`
	Options []string `json:"options,omitempty"`
	// Exclude lists keys of a map field that are other fields (velocity.toml servers.try).
	Exclude []string `json:"exclude,omitempty"`
	// Secret marks values the UI should mask.
	Secret bool   `json:"secret,omitempty"`
	Help   string `json:"help,omitempty"`
	// Value is the current value (nil when the key is missing).
	Value any `json:"value"`
}

// KeyFileDef describes a known key file.
type KeyFileDef struct {
	Path   string        `json:"path"`
	Label  string        `json:"label"`
	Format string        `json:"format"`
	Fields []EditorField `json:"fields"`
}

func f(key, label, typ string, options ...string) EditorField {
	return EditorField{Key: key, Label: label, Type: typ, Options: options}
}

var keyFileDefs = []KeyFileDef{
	{Path: "server.properties", Label: "Server properties", Format: FormatProperties, Fields: []EditorField{
		f("motd", "MOTD", "string"),
		f("max-players", "Max players", "int"),
		f("online-mode", "Online mode", "bool"),
		f("white-list", "Whitelist", "bool"),
		f("enforce-whitelist", "Enforce whitelist", "bool"),
		f("difficulty", "Difficulty", "enum", "peaceful", "easy", "normal", "hard"),
		f("gamemode", "Game mode", "enum", "survival", "creative", "adventure", "spectator"),
		f("hardcore", "Hardcore", "bool"),
		f("pvp", "PvP", "bool"),
		f("allow-flight", "Allow flight", "bool"),
		f("view-distance", "View distance", "int"),
		f("simulation-distance", "Simulation distance", "int"),
		f("spawn-protection", "Spawn protection", "int"),
		f("level-name", "World name", "string"),
		f("level-seed", "World seed", "string"),
		f("server-ip", "Server IP", "string"),
		f("server-port", "Server port", "int"),
	}},
	{Path: "eula.txt", Label: "EULA", Format: FormatProperties, Fields: []EditorField{
		{Key: "eula", Label: "Accept the Minecraft EULA", Type: "bool", Help: "https://aka.ms/MinecraftEULA"},
	}},
	{Path: "bukkit.yml", Label: "Bukkit", Format: FormatYAML, Fields: []EditorField{
		f("settings.allow-end", "Allow the End", "bool"),
		f("settings.connection-throttle", "Connection throttle (ms)", "int"),
		f("settings.shutdown-message", "Shutdown message", "string"),
		f("spawn-limits.monsters", "Monster spawn limit", "int"),
		f("spawn-limits.animals", "Animal spawn limit", "int"),
	}},
	{Path: "spigot.yml", Label: "Spigot", Format: FormatYAML, Fields: []EditorField{
		{Key: "settings.bungeecord", Label: "BungeeCord forwarding", Type: "bool", Help: "on for BungeeCord/Waterfall legacy forwarding; off for Velocity modern forwarding"},
		f("settings.restart-on-crash", "Restart on crash", "bool"),
		f("settings.timeout-time", "Watchdog timeout (s)", "int"),
	}},
	{Path: "config/paper-global.yml", Label: "Paper (global)", Format: FormatYAML, Fields: []EditorField{
		f("proxies.velocity.enabled", "Velocity modern forwarding", "bool"),
		f("proxies.velocity.online-mode", "Velocity online mode", "bool"),
		{Key: "proxies.velocity.secret", Label: "Velocity forwarding secret", Type: "string", Secret: true},
		f("proxies.bungee-cord.online-mode", "BungeeCord online mode", "bool"),
	}},
	{Path: "config/paper-world-defaults.yml", Label: "Paper (world defaults)", Format: FormatYAML, Fields: []EditorField{
		f("anticheat.anti-xray.enabled", "Anti-Xray", "bool"),
		f("chunks.auto-save-interval", "Auto-save interval", "string"),
	}},
	{Path: "velocity.toml", Label: "Velocity", Format: FormatTOML, Fields: []EditorField{
		f("motd", "MOTD", "string"),
		f("show-max-players", "Shown max players", "int"),
		f("online-mode", "Online mode", "bool"),
		f("bind", "Bind address", "string"),
		f("player-info-forwarding-mode", "Forwarding mode", "enum", "none", "legacy", "bungeeguard", "modern"),
		f("forwarding-secret-file", "Forwarding secret file", "string"),
		{Key: "servers", Label: "Servers", Type: "map", Exclude: []string{"try"}},
		f("servers.try", "Try order", "list"),
		f("forced-hosts", "Forced hosts", "map"),
	}},
	{Path: "config.yml", Label: "BungeeCord", Format: FormatYAML, Fields: []EditorField{
		f("ip_forward", "IP forwarding", "bool"),
		f("online_mode", "Online mode", "bool"),
		f("listeners[0].motd", "MOTD", "string"),
		f("listeners[0].max_players", "Max players", "int"),
		f("listeners[0].host", "Bind address", "string"),
		f("listeners[0].priorities", "Try order", "list"),
		f("servers", "Servers", "map"),
	}},
	{Path: "plugins/beaconlabsvelocity/servers.yml", Label: "BeaconLabs server guard", Format: FormatYAML, Fields: []EditorField{
		f("default-action", "Default action", "enum", "ALLOW", "BLOCK"),
		f("always-allowed", "Always allowed", "list"),
		f("permissions", "Permissions", "map"),
	}},
	{Path: "plugins/beaconlabsvelocity/config.yml", Label: "BeaconLabs", Format: FormatYAML, Fields: []EditorField{
		f("lobby-server", "Lobby server", "string"),
		f("limbo-server", "Limbo server", "string"),
		f("redis.proxy-id", "Proxy id", "string"),
	}},
	{Path: "plugins/LuckPerms/config.yml", Label: "LuckPerms", Format: FormatYAML, Fields: []EditorField{
		f("server", "Server name", "string"),
		f("storage-method", "Storage", "enum", "h2", "sqlite", "mysql", "mariadb", "postgresql", "mongodb", "yaml", "json"),
		f("messaging-service", "Messaging service", "enum", "auto", "sql", "pluginmsg", "redis", "rabbitmq", "nats", "none"),
	}},
	{Path: "settings.yml", Label: "NanoLimbo", Format: FormatYAML, Fields: []EditorField{
		f("bind.ip", "Bind IP", "string"),
		f("bind.port", "Port", "int"),
		f("maxPlayers", "Max players", "int"),
		f("infoForwarding.type", "Forwarding", "enum", "NONE", "LEGACY", "MODERN", "BUNGEE_GUARD"),
		{Key: "infoForwarding.secret", Label: "Forwarding secret", Type: "string", Secret: true},
	}},
}

// beaconLabsDir holds BeaconLabsVelocity's YAML files; every *.yml there is a key file.
const beaconLabsDir = "plugins/beaconlabsvelocity"

// KeyFileDefFor returns the definition of a known key file (nil when unknown).
func KeyFileDefFor(p string) *KeyFileDef {
	for i := range keyFileDefs {
		if keyFileDefs[i].Path == p {
			return &keyFileDefs[i]
		}
	}
	if path.Dir(p) == beaconLabsDir && strings.HasSuffix(p, ".yml") {
		return &KeyFileDef{Path: p, Label: "BeaconLabs " + strings.TrimSuffix(path.Base(p), ".yml"), Format: FormatYAML, Fields: []EditorField{}}
	}
	return nil
}

// KeyFileEntry is a key file found on a server.
type KeyFileEntry struct {
	Path     string `json:"path"`
	Label    string `json:"label"`
	Format   string `json:"format"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
	Fields   int    `json:"fields"`
}

// ListKeyFiles lists the known key files that exist on a server.
func ListKeyFiles(ctx context.Context, env *Env, serverID string) ([]KeyFileEntry, error) {
	out := []KeyFileEntry{}
	dirs := map[string][]string{}
	for _, d := range keyFileDefs {
		dirs[path.Dir(d.Path)] = append(dirs[path.Dir(d.Path)], d.Path)
	}
	dirNames := make([]string, 0, len(dirs))
	for d := range dirs {
		dirNames = append(dirNames, d)
	}
	sort.Strings(dirNames)
	seen := map[string]bool{}
	for _, dir := range dirNames {
		listDir := dir
		if dir == "." {
			listDir = ""
		}
		entries, err := env.Files.List(ctx, serverID, listDir)
		if err != nil {
			if IsNotFound(err) {
				continue
			}
			if dir == "." {
				return nil, err
			}
			continue
		}
		for _, e := range entries {
			if !e.File {
				continue
			}
			p := path.Join(dir, e.Name)
			def := KeyFileDefFor(p)
			if def == nil || seen[p] {
				continue
			}
			seen[p] = true
			out = append(out, KeyFileEntry{Path: p, Label: def.Label, Format: def.Format, Size: e.Size, Modified: e.Modified, Fields: len(def.Fields)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// KeyFileView is GET /files/:serverId.
type KeyFileView struct {
	Path   string `json:"path"`
	Format string `json:"format"`
	Exists bool   `json:"exists"`
	Raw    string `json:"raw"`
	// Tree is the parsed file (null when the format is unknown or the file does not parse).
	Tree   any           `json:"tree"`
	Editor []EditorField `json:"editor"`
	// Error is set when the file does not parse.
	Error string `json:"error,omitempty"`
	// Backup is where a write kept the previous version.
	Backup string `json:"backup,omitempty"`
}

// ReadKeyFile reads and parses a file of a server for the editor. A missing file gives an empty view.
func ReadKeyFile(ctx context.Context, env *Env, serverID, p string) (*KeyFileView, error) {
	clean, err := CleanPath(p)
	if err != nil {
		return nil, err
	}
	data, err := env.Files.ReadFile(ctx, serverID, clean, MaxTextFile)
	exists := true
	if IsNotFound(err) {
		data, exists, err = nil, false, nil
	}
	if err != nil {
		return nil, err
	}
	return keyFileView(clean, data, exists), nil
}

func keyFileView(p string, data []byte, exists bool) *KeyFileView {
	v := &KeyFileView{Path: p, Format: FormatForPath(p), Exists: exists, Raw: string(data), Editor: []EditorField{}}
	def := KeyFileDefFor(p)
	if def != nil {
		v.Format = def.Format
	}
	if !utf8.Valid(data) {
		v.Raw = ""
		v.Error = "the file is not text"
		return v
	}
	if v.Format == "" {
		return v
	}
	tree, err := DecodeConfig(v.Format, data)
	if err != nil {
		v.Error = err.Error()
		return v
	}
	v.Tree = tree
	if def != nil {
		for _, fd := range def.Fields {
			field := fd
			kp := keyPath{{Key: fd.Key}}
			if v.Format != FormatProperties {
				kp, _ = parseKeyPath(fd.Key)
			}
			if val, ok := getPath(tree, kp); ok {
				if m, isMap := val.(map[string]any); isMap && len(fd.Exclude) > 0 {
					cp := map[string]any{}
					for k, x := range m {
						if !containsFold(fd.Exclude, k) {
							cp[k] = x
						}
					}
					val = cp
				}
				field.Value = val
			}
			v.Editor = append(v.Editor, field)
		}
	}
	return v
}

// KeyFileWrite is PUT /files/:serverId: the whole content (Raw) or patches.
type KeyFileWrite struct {
	Raw     *string `json:"raw,omitempty"`
	Patches []Patch `json:"patches,omitempty"`
	// Format overrides the format guessed from the path for patches.
	Format string `json:"format,omitempty"`
}

// WriteKeyFile writes a file of a server (raw content or patches) and keeps the replaced version under
// .fugu/previous/. Raw content of a known format must parse.
func WriteKeyFile(ctx context.Context, env *Env, serverID, p string, w KeyFileWrite) (*KeyFileView, error) {
	clean, err := CleanPath(p)
	if err != nil {
		return nil, err
	}
	format := w.Format
	if format == "" {
		if def := KeyFileDefFor(clean); def != nil {
			format = def.Format
		} else {
			format = FormatForPath(clean)
		}
	}
	if format != "" && !ValidFormat(format) {
		return nil, Invalid("unknown format %q", format)
	}
	before, err := env.Files.ReadFile(ctx, serverID, clean, MaxTextFile)
	exists := err == nil
	if err != nil && !IsNotFound(err) {
		return nil, err
	}
	var after []byte
	switch {
	case w.Raw != nil && len(w.Patches) > 0:
		return nil, Invalid("give raw or patches, not both")
	case w.Raw != nil:
		after = []byte(*w.Raw)
		if len(after) > MaxTextFile {
			return nil, ErrFileTooLarge
		}
		if format != "" {
			if _, err := DecodeConfig(format, after); err != nil {
				return nil, err
			}
		}
	case len(w.Patches) > 0:
		if format == "" {
			return nil, Invalid("unknown format of %s: set format to patch it", clean)
		}
		if after, err = PatchFile(format, before, w.Patches); err != nil {
			return nil, Invalid("%s", err.Error())
		}
	default:
		return nil, Invalid("give raw or patches")
	}
	view := keyFileView(clean, after, true)
	if exists && bytes.Equal(before, after) {
		return view, nil
	}
	if exists {
		view.Backup = path.Join(PreviousDir, env.now().UTC().Format("20060102-150405.000000000"), clean)
		if err := env.Files.WriteFile(ctx, serverID, view.Backup, bytes.NewReader(before), int64(len(before))); err != nil {
			return nil, err
		}
	}
	if err := env.Files.WriteFile(ctx, serverID, clean, bytes.NewReader(after), int64(len(after))); err != nil {
		return nil, err
	}
	return view, nil
}
