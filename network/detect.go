package network

import (
	"context"
	"encoding/json"
	"io"
	"path"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/conditions"
	"github.com/spf13/cast"
)

// Detection decides a server's software from, strongest first: the jar the run command starts (its manifest,
// bundled version.json and paperclip versions list), marker files, version_history.json, the start of
// logs/latest.log, jar file names and last the template's version variable. Templates' version variables are
// often stale because jars get swapped by hand, so whatever the jar says wins.

// CommandInfo is what a server definition's run command says.
type CommandInfo struct {
	// Jar is the jar after -jar, with variables resolved ("" when none).
	Jar string
	// JarVariable is the variable the jar name comes from (-jar ${serverjar}), if any.
	JarVariable string
	// Software and Version come from a Forge/NeoForge @libraries argument file.
	Software string
	Version  string
}

var (
	reJarArg   = regexp.MustCompile(`-jar\s+("[^"]+"|'[^']+'|\S+)`)
	reVarRef   = regexp.MustCompile(`\$\{([A-Za-z0-9_.-]+)\}`)
	reForgeLib = regexp.MustCompile(`libraries/net/(minecraftforge/forge|neoforged/neoforge|neoforged/forge)/([^/\s]+)/`)
	reJarName  = regexp.MustCompile(`(?i)^(paper|purpur|folia|velocity|waterfall|spigot|bungeecord|fabric-server-mc|forge|neoforge|nanolimbo|asp-server|aspaper|minecraft_server|server)[-_.]?(.*?)\.jar$`)
	reLogLines = []struct {
		re       *regexp.Regexp
		software string
	}{
		{regexp.MustCompile(`Booting up Velocity ([^\s.]+\.[^\s]+)`), SoftwareVelocity},
		{regexp.MustCompile(`This server is running (Paper|Purpur|Folia|Pufferfish|CraftBukkit) version ([^\s]+)(?: \(MC: ([^)]+)\))?`), ""},
		{regexp.MustCompile(`Starting minecraft server version ([^\s]+)`), ""},
	}
)

// commandLine is one run command of a definition and its condition ("" when unconditional).
type commandLine struct {
	If   string
	Line string
}

func commandLines(def *pufferpanel.Server) []commandLine {
	if def == nil {
		return nil
	}
	switch c := def.Execution.Command.(type) {
	case string:
		return []commandLine{{Line: c}}
	case []string:
		out := make([]commandLine, 0, len(c))
		for _, l := range c {
			out = append(out, commandLine{Line: l})
		}
		return out
	case []any:
		var out []commandLine
		for _, x := range c {
			switch v := x.(type) {
			case string:
				out = append(out, commandLine{Line: v})
			case map[string]any:
				out = append(out, commandLine{If: cast.ToString(v["if"]), Line: cast.ToString(v["command"])})
			}
		}
		return out
	case []pufferpanel.Command:
		out := make([]commandLine, 0, len(c))
		for _, x := range c {
			out = append(out, commandLine{If: x.If, Line: x.Command})
		}
		return out
	}
	return nil
}

// CommandStrings returns every run command line of a definition (string or list of commands), ignoring
// their conditions.
func CommandStrings(def *pufferpanel.Server) []string {
	var out []string
	for _, l := range commandLines(def) {
		out = append(out, l.Line)
	}
	return out
}

// ActiveCommand returns the run command the daemon would start: the first line whose condition holds, the
// way servers.Server.RunCondition evaluates it (variables, env, os, arch, file_exists). exists answers
// file_exists for paths relative to the server root. It returns "" when no line applies.
func ActiveCommand(def *pufferpanel.Server, exists func(path string) bool) string {
	lines := commandLines(def)
	if len(lines) == 0 {
		return ""
	}
	data := map[string]interface{}{
		conditions.VariableEnv:  def.Environment.Type,
		conditions.VariableOs:   "linux",
		conditions.VariableArch: runtime.GOARCH,
	}
	if data[conditions.VariableEnv] == "" || data[conditions.VariableEnv] == "standard" || data[conditions.VariableEnv] == "tty" {
		data[conditions.VariableEnv] = "host"
	}
	for k, v := range def.Variables {
		data[k] = v.Value
	}
	fns := []cel.EnvOption{
		cel.Function("file_exists", cel.Overload("file_exists_string_bool", []*cel.Type{cel.StringType}, cel.BoolType,
			cel.UnaryBinding(func(v ref.Val) ref.Val {
				p, _ := v.Value().(string)
				return types.Bool(exists != nil && exists(p))
			}))),
		cel.Function("in_path", cel.Overload("in_path_string_bool", []*cel.Type{cel.StringType}, cel.BoolType,
			cel.UnaryBinding(func(ref.Val) ref.Val { return types.Bool(true) }))),
		cel.Function("is_server_running", cel.Overload("is_server_running_bool", []*cel.Type{}, cel.BoolType,
			cel.FunctionBinding(func(...ref.Val) ref.Val { return types.Bool(false) }))),
	}
	for _, l := range lines {
		if strings.TrimSpace(l.If) == "" {
			return l.Line
		}
		if ok, err := conditions.ResolveIf(l.If, data, fns); err == nil && ok {
			return l.Line
		}
	}
	return ""
}

// ParseCommand reads the jar (and Forge library version) from a definition's run command. Without a file
// check every line is considered; Detect uses ParseActiveCommand.
func ParseCommand(def *pufferpanel.Server) CommandInfo {
	return parseCommandLines(def, CommandStrings(def))
}

// ParseActiveCommand is ParseCommand for the line ActiveCommand picks. Definitions with conditional commands
// where no line applies give an empty CommandInfo.
func ParseActiveCommand(def *pufferpanel.Server, exists func(path string) bool) CommandInfo {
	lines := commandLines(def)
	conditional := false
	for _, l := range lines {
		conditional = conditional || strings.TrimSpace(l.If) != ""
	}
	if !conditional {
		return ParseCommand(def)
	}
	active := ActiveCommand(def, exists)
	if active == "" {
		return CommandInfo{}
	}
	return parseCommandLines(def, []string{active})
}

func parseCommandLines(def *pufferpanel.Server, lines []string) CommandInfo {
	var info CommandInfo
	for _, line := range lines {
		if m := reForgeLib.FindStringSubmatch(line); m != nil && info.Software == "" {
			info.Software = SoftwareForge
			if strings.HasPrefix(m[1], "neoforged/neoforge") {
				info.Software = SoftwareNeoForge
			}
			info.Version = resolveVars(m[2], def)
		}
		if m := reJarArg.FindStringSubmatch(line); m != nil && info.Jar == "" {
			token := strings.Trim(m[1], `"'`)
			if v := reVarRef.FindStringSubmatch(token); v != nil && v[0] == token {
				info.JarVariable = v[1]
			}
			info.Jar = strings.TrimPrefix(resolveVars(token, def), "./")
		}
	}
	return info
}

func resolveVars(s string, def *pufferpanel.Server) string {
	return reVarRef.ReplaceAllStringFunc(s, func(ref string) string {
		name := reVarRef.FindStringSubmatch(ref)[1]
		if v, ok := def.Variables[name]; ok {
			return cast.ToString(v.Value)
		}
		return ref
	})
}

// templateVersion returns the definition's version variable ("" when none).
func templateVersion(def *pufferpanel.Server) (string, string) {
	if def == nil {
		return "", ""
	}
	for _, name := range []string{"version", "mcversion", "mc_version", "minecraft_version"} {
		if v, ok := def.Variables[name]; ok {
			if s := strings.TrimSpace(cast.ToString(v.Value)); s != "" && !strings.EqualFold(s, "latest") {
				return name, s
			}
		}
	}
	return "", ""
}

// templateSoftware guesses software from the template's display name ("" when nothing matches).
func templateSoftware(def *pufferpanel.Server) string {
	if def == nil {
		return ""
	}
	name := strings.ToLower(def.Display + " " + def.Type.Type)
	if strings.Contains(name, "advancedslimepaper") || strings.Contains(name, "aspaper") {
		return SoftwareASP
	}
	for _, s := range []string{SoftwareVelocity, SoftwareWaterfall, SoftwareBungeeCord, SoftwareNanoLimbo, SoftwareFolia, SoftwarePurpur,
		SoftwarePaper, SoftwareNeoForge, SoftwareForge, SoftwareFabric, SoftwareSpigot} {
		if strings.Contains(name, s) {
			return s
		}
	}
	return ""
}

// templateLauncher is the software the definition's modlauncher variable names ("" when none or unknown).
func templateLauncher(def *pufferpanel.Server) string {
	if def == nil {
		return ""
	}
	v, ok := def.Variables["modlauncher"]
	if !ok {
		return ""
	}
	switch s := strings.ToLower(strings.TrimSpace(cast.ToString(v.Value))); s {
	case SoftwarePaper, SoftwarePurpur, SoftwareFolia, SoftwareSpigot, SoftwareFabric, SoftwareForge, SoftwareNeoForge:
		return s
	}
	return ""
}

// paperConfig reports whether a server folder has Paper's config/paper-global.yml.
func paperConfig(ctx context.Context, env *Env, serverID string) bool {
	_, err := env.Files.Stat(ctx, serverID, "config/paper-global.yml")
	return err == nil
}

// jarNameSoftware reads software and version from a jar file name (paper-1.21.4-232.jar).
func jarNameSoftware(name string) (software, version, build string) {
	base := path.Base(name)
	lower := strings.ToLower(base)
	switch {
	case lower == "fabric-server-launch.jar" || strings.HasPrefix(lower, "fabric-server-mc"):
		software = SoftwareFabric
	case strings.HasPrefix(lower, "nanolimbo"):
		software = SoftwareNanoLimbo
	case strings.HasPrefix(lower, "bungeecord"):
		software = SoftwareBungeeCord
	case strings.HasPrefix(lower, "asp-server") || strings.HasPrefix(lower, "aspaper"):
		software = SoftwareASP
	case strings.HasPrefix(lower, "minecraft_server"):
		software = SoftwareVanilla
	}
	m := reJarName.FindStringSubmatch(base)
	if m == nil {
		return software, "", ""
	}
	if software == "" {
		switch strings.ToLower(m[1]) {
		case "paper", "purpur", "folia", "velocity", "waterfall", "spigot", "forge", "neoforge":
			software = strings.ToLower(m[1])
		}
	}
	rest := m[2]
	if v := reMCVersion.FindString(rest); v != "" && software != SoftwareVelocity {
		version = v
		if after := strings.TrimPrefix(rest[strings.Index(rest, v)+len(v):], "-"); after != "" && isDigits(after) {
			build = after
		}
	} else if software == SoftwareVelocity && rest != "" {
		version, build = splitVelocityFileVersion(rest)
	}
	return software, version, build
}

// splitVelocityFileVersion splits "3.4.0-SNAPSHOT-500" into version and build.
func splitVelocityFileVersion(s string) (string, string) {
	if i := strings.LastIndex(s, "-"); i > 0 && isDigits(s[i+1:]) {
		return s[:i], s[i+1:]
	}
	return s, ""
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

var reMCInParens = regexp.MustCompile(`\(MC: ([^)]+)\)`)
var reGitBuild = regexp.MustCompile(`git-[A-Za-z]+-(\d+)`)

// parseVersionHistory reads Paper/Purpur's version_history.json currentVersion
// ("git-Paper-232 (MC: 1.21.4)" or "1.21.4-232-main@abc (2025-01-01T00:00:00Z)").
func parseVersionHistory(data []byte) (version, build string) {
	var v struct {
		Current string `json:"currentVersion"`
	}
	if json.Unmarshal(data, &v) != nil || v.Current == "" {
		return "", ""
	}
	if m := reMCInParens.FindStringSubmatch(v.Current); m != nil {
		version = m[1]
		if b := reGitBuild.FindStringSubmatch(v.Current); b != nil {
			build = b[1]
		}
		return version, build
	}
	head, _, _ := strings.Cut(v.Current, " ")
	parts := strings.Split(head, "-")
	version = parts[0]
	if len(parts) > 1 && isDigits(parts[1]) {
		build = parts[1]
	}
	return version, build
}

// parseLatestLog reads the start of logs/latest.log for the software and version.
func parseLatestLog(data []byte) (software, version string) {
	text := string(data)
	if m := reLogLines[0].re.FindStringSubmatch(text); m != nil {
		return SoftwareVelocity, m[1]
	}
	if m := reLogLines[1].re.FindStringSubmatch(text); m != nil {
		software = strings.ToLower(m[1])
		if software == "pufferfish" {
			software = SoftwarePaper
		} else if software == "craftbukkit" {
			software = SoftwareSpigot
		}
		if m[3] != "" {
			return software, m[3]
		}
		return software, reMCVersion.FindString(m[2])
	}
	if m := reLogLines[2].re.FindStringSubmatch(text); m != nil {
		return "", m[1]
	}
	return "", ""
}

// candidate jars in the server root, best first, when the run command names none.
var rootJarPatterns = []string{"server.jar", "fabric-server-launch.jar", "velocity*.jar", "paper*.jar", "purpur*.jar", "folia*.jar",
	"asp-server*.jar", "waterfall*.jar", "BungeeCord*.jar", "NanoLimbo*.jar", "spigot*.jar", "forge-*.jar", "minecraft_server*.jar"}

// detection cache: GET /api/network is polled, jar inspection is cached in the database anyway, but listing
// folders on every node each time is not needed.
var (
	detectMu    sync.Mutex
	detectCache = map[string]cachedDetection{}
	// DetectionTTL is how long a detection is reused.
	DetectionTTL = 20 * time.Second
)

type cachedDetection struct {
	d  *Detection
	at time.Time
}

// InvalidateDetection drops cached detections (all when no id is given). Jobs that change software or
// plugins call it.
func InvalidateDetection(serverIDs ...string) {
	InvalidateInventory()
	invalidateStatus(serverIDs...)
	detectMu.Lock()
	defer detectMu.Unlock()
	if len(serverIDs) == 0 {
		detectCache = map[string]cachedDetection{}
		return
	}
	for _, id := range serverIDs {
		delete(detectCache, id)
	}
}

// Detect detects a server's software, reusing a recent detection.
func Detect(ctx context.Context, env *Env, serverID string) *Detection {
	detectMu.Lock()
	c, ok := detectCache[serverID]
	detectMu.Unlock()
	if ok && time.Since(c.at) < DetectionTTL {
		return c.d
	}
	d := DetectServer(ctx, env, serverID)
	if d.Error == "" {
		detectMu.Lock()
		detectCache[serverID] = cachedDetection{d: d, at: time.Now()}
		detectMu.Unlock()
	}
	return d
}

// DetectServer detects a server's software, version, jar and plugins without the cache.
func DetectServer(ctx context.Context, env *Env, serverID string) *Detection {
	d := &Detection{Software: SoftwareUnknown, Confidence: ConfidenceLow, DetectedAt: env.now()}
	def, err := env.Servers.Definition(ctx, serverID)
	if err != nil {
		d.Error = "reading the server definition: " + err.Error()
		def = nil
	}
	entries, err := env.Files.List(ctx, serverID, "")
	if err != nil && !IsNotFound(err) {
		if d.Error == "" {
			d.Error = "listing the server folder: " + err.Error()
		}
		return d
	}
	// the plugins and mods folders are listed while the software is detected; the jar descriptors cached in the
	// database are read with one query
	cache := loadPluginCache(env, serverID)
	type listing struct {
		list []PluginInfo
		err  error
	}
	pluginsCh, modsCh := make(chan listing, 1), make(chan listing, 1)
	go func() { l, err := listPlugins(ctx, env, cache, serverID, "plugins"); pluginsCh <- listing{l, err} }()
	go func() { l, err := listPlugins(ctx, env, cache, serverID, "mods"); modsCh <- listing{l, err} }()
	plugins, mods := func() listing { return <-pluginsCh }, func() listing { return <-modsCh }
	root := map[string]pufferpanel.FileDesc{}
	for _, e := range entries {
		root[e.Name] = e
	}
	has := func(name string) bool { _, ok := root[name]; return ok }

	setSoftware := func(software, source string) {
		if software != "" && (d.Software == SoftwareUnknown || d.Software == "") {
			d.Software = software
			d.Sources = append(d.Sources, source)
		}
	}
	versionSource := ""
	setVersion := func(version, build, source string) {
		if version != "" && d.Version == "" {
			d.Version = version
			versionSource = source
			if d.Build == "" {
				d.Build = build
			}
			d.Sources = append(d.Sources, source)
		}
	}
	jarStrong := false

	// 1. the run command
	exists := func(p string) bool {
		p = strings.TrimPrefix(path.Clean("/"+p), "/")
		if !strings.Contains(p, "/") {
			return has(p)
		}
		_, err := env.Files.Stat(ctx, serverID, p)
		return err == nil
	}
	cmd := ParseActiveCommand(def, exists)
	d.Jar = cmd.Jar
	if cmd.Software != "" {
		setSoftware(cmd.Software, "command:@libraries")
		mc, loader, _ := strings.Cut(cmd.Version, "-")
		if loader != "" && cmd.Software == SoftwareForge {
			setVersion(mc, loader, "command:@libraries")
		} else {
			setVersion(cmd.Version, "", "command:@libraries")
		}
		jarStrong = true
	}
	// a command whose jar is missing (the template's unconditional fallback) says nothing: try run.sh
	if d.Jar != "" && cmd.Software == "" && !exists(d.Jar) && has("run.sh") {
		d.Sources = append(d.Sources, "command jar missing: "+d.Jar)
		d.Jar = ""
	}
	if d.Jar == "" && cmd.Software == "" && has("run.sh") {
		if data, err := env.Files.ReadFile(ctx, serverID, "run.sh", 64*1024); err == nil {
			script := &pufferpanel.Server{Execution: pufferpanel.Execution{Command: string(data)}}
			if def != nil {
				script.Variables = def.Variables
			}
			sc := ParseCommand(script)
			if sc.Software != "" {
				setSoftware(sc.Software, "run.sh")
				mc, loader, _ := strings.Cut(sc.Version, "-")
				if loader != "" && sc.Software == SoftwareForge {
					setVersion(mc, loader, "run.sh")
				} else {
					setVersion(sc.Version, "", "run.sh")
				}
				jarStrong = true
			}
			d.Jar = sc.Jar
		}
	}
	if d.Jar == "" && cmd.Software == "" {
		names := make([]string, 0, len(root))
		for n, e := range root {
			if e.File {
				names = append(names, n)
			}
		}
		sort.Strings(names)
	pick:
		for _, pattern := range rootJarPatterns {
			for _, n := range names {
				if ok, _ := path.Match(strings.ToLower(pattern), strings.ToLower(n)); ok {
					d.Jar = n
					break pick
				}
			}
		}
	}

	// 2. the jar itself
	if d.Jar != "" {
		var entry *pufferpanel.FileDesc
		if !strings.Contains(d.Jar, "/") {
			if e, ok := root[d.Jar]; ok {
				entry = &e
			}
		} else if e, err := env.Files.Stat(ctx, serverID, d.Jar); err == nil {
			entry = e
		}
		if entry == nil {
			d.Sources = append(d.Sources, "jar missing: "+d.Jar)
		} else {
			info, err := cachedJarInfoFrom(ctx, env, cache, serverID, d.Jar, entry.Size, entry.Modified)
			if err != nil {
				d.Sources = append(d.Sources, "jar unreadable: "+err.Error())
			} else if info.Software != "" {
				d.JarSHA256 = info.SHA256
				setSoftware(info.Software, "jar:"+d.Jar)
				setVersion(info.Version, info.Build, "jar:"+d.Jar)
				jarStrong = info.Version != ""
				if info.Software == SoftwareFabric && info.Version == "" {
					// the launcher starts the vanilla jar named in fabric-server-launcher.properties
					serverJar := "server.jar"
					if data, err := env.Files.ReadFile(ctx, serverID, "fabric-server-launcher.properties", 64*1024); err == nil {
						serverJar = firstNonEmpty(parseProperties(data)["serverJar"], serverJar)
					}
					if e, ok := root[serverJar]; ok {
						if vi, err := cachedJarInfoFrom(ctx, env, cache, serverID, serverJar, e.Size, e.Modified); err == nil && vi.MinecraftVersion != "" {
							setVersion(vi.MinecraftVersion, "", "jar:"+serverJar)
							jarStrong = true
						}
					}
				}
			}
			s, v, b := jarNameSoftware(d.Jar)
			setSoftware(s, "jar name")
			setVersion(v, b, "jar name")
		}
	}

	// 3. marker files
	switch {
	case has("velocity.toml"):
		setSoftware(SoftwareVelocity, "velocity.toml")
	case has("waterfall.yml"):
		setSoftware(SoftwareWaterfall, "waterfall.yml")
	case has("config.yml") && has("modules.yml"):
		setSoftware(SoftwareBungeeCord, "config.yml+modules.yml")
	case has("settings.yml") && strings.HasPrefix(strings.ToLower(d.Jar), "nanolimbo"):
		setSoftware(SoftwareNanoLimbo, "settings.yml")
	case has("purpur.yml"):
		setSoftware(SoftwarePurpur, "purpur.yml")
	}
	// the launcher the template installed (the Minecraft: Java Edition template's modlauncher variable) is
	// surer than the files below: Paper keeps NeoForged's remapping tools in libraries/net/neoforged
	if d.Software == SoftwareUnknown {
		setSoftware(templateLauncher(def), "template variable modlauncher")
	}
	if d.Software == SoftwareUnknown && has("libraries") {
		// the loader's own folder, not libraries/net/neoforged or libraries/net/minecraftforge alone: Paper puts
		// NeoForged and Forge tools there too
		if _, err := env.Files.Stat(ctx, serverID, "libraries/net/neoforged/neoforge"); err == nil {
			setSoftware(SoftwareNeoForge, "libraries/net/neoforged/neoforge")
		} else if _, err := env.Files.Stat(ctx, serverID, "libraries/net/minecraftforge/forge"); err == nil {
			setSoftware(SoftwareForge, "libraries/net/minecraftforge/forge")
		}
	}
	if d.Software == SoftwareUnknown {
		switch {
		case has(".fabric") || has("fabric-server-launcher.properties"):
			setSoftware(SoftwareFabric, "fabric files")
		case has("config") && has("version_history.json"):
			setSoftware(SoftwarePaper, "version_history.json")
		case has("config") && has("spigot.yml") && paperConfig(ctx, env, serverID):
			// Paper 1.19+ keeps its settings in config/ and no version_history.json in the root
			setSoftware(SoftwarePaper, "config/paper-global.yml")
		case has("spigot.yml"):
			setSoftware(SoftwareSpigot, "spigot.yml")
		case has("config.yml") && d.Software == SoftwareUnknown:
			if data, err := env.Files.ReadFile(ctx, serverID, "config.yml", MaxTextFile); err == nil && strings.Contains(string(data), "listeners:") {
				setSoftware(SoftwareBungeeCord, "config.yml listeners")
			}
		}
	}

	// 4. version files
	if has("version_history.json") {
		if data, err := env.Files.ReadFile(ctx, serverID, "version_history.json", 64*1024); err == nil {
			v, b := parseVersionHistory(data)
			if d.Version == "" {
				setVersion(v, b, "version_history.json")
			} else if v == d.Version && d.Build == "" {
				d.Build = b
			}
		}
	}
	if has("version.json") && d.Version == "" {
		if data, err := env.Files.ReadFile(ctx, serverID, "version.json", 64*1024); err == nil {
			var v struct {
				ID      string `json:"id"`
				Name    string `json:"name"`
				Current string `json:"currentVersion"`
			}
			if json.Unmarshal(data, &v) == nil {
				if v.Current != "" {
					ver, b := parseVersionHistory(data)
					setVersion(ver, b, "version.json")
				} else {
					setVersion(firstNonEmpty(v.ID, v.Name), "", "version.json")
				}
			}
		}
	}
	if d.Version == "" || d.Software == SoftwareUnknown {
		if r, _, err := env.Files.Open(ctx, serverID, "logs/latest.log"); err == nil {
			data, _ := io.ReadAll(io.LimitReader(r, 64*1024))
			_ = r.Close()
			s, v := parseLatestLog(data)
			setSoftware(s, "logs/latest.log")
			setVersion(v, "", "logs/latest.log")
		}
	}

	// 5. the template
	if d.Software == SoftwareUnknown {
		setSoftware(templateSoftware(def), "template")
	}
	if name, v := templateVersion(def); v != "" && d.Version == "" {
		setVersion(v, "", "template variable "+name)
	}
	if d.Software == SoftwareUnknown && has("server.properties") {
		setSoftware(SoftwareVanilla, "server.properties")
	}

	switch {
	case d.Software != SoftwareUnknown && jarStrong:
		d.Confidence = ConfidenceHigh
	case d.Software != SoftwareUnknown && d.Version != "" && !strings.HasPrefix(versionSource, "template"):
		d.Confidence = ConfidenceMedium
	default:
		d.Confidence = ConfidenceLow
	}

	// 6. plugins and mods (listed in the background since step 1)
	if p := plugins(); p.err == nil {
		d.Plugins = p.list
	} else {
		d.Error = "listing plugins: " + p.err.Error()
	}
	if m := mods(); m.err == nil {
		d.Mods = m.list
	} else if d.Error == "" {
		d.Error = "listing mods: " + m.err.Error()
	}
	return d
}
