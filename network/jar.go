package network

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
)

// Jar files are read through the daemon file API, which streams whole files. Small jars are kept in memory,
// bigger ones are spooled to a temporary file so a 60 MB server jar never sits in memory; jars above
// MaxJarRead are not read at all.
var (
	// MaxJarRead is the largest jar the network downloads from a server to inspect it.
	MaxJarRead int64 = 128 << 20
	// jarMemoryLimit is the largest jar inspected in memory; bigger ones go to a temporary file.
	jarMemoryLimit int64 = 16 << 20
)

// ErrJarTooLarge is returned for jars above MaxJarRead.
var ErrJarTooLarge = errors.New("jar is too large to inspect")

// openedJar is a jar ready for reading. Close removes its temporary file.
type openedJar struct {
	*zip.Reader
	// SHA256 is the hex sha256 of the whole jar (set for jars read from a server).
	SHA256 string
	closer func()
}

func (j *openedJar) Close() {
	if j != nil && j.closer != nil {
		j.closer()
	}
}

// openJarStream reads a jar from r (size bytes, -1 when unknown) into memory or a temporary file.
func openJarStream(r io.Reader, size int64) (*openedJar, error) {
	if size > MaxJarRead {
		return nil, ErrJarTooLarge
	}
	if size >= 0 && size <= jarMemoryLimit {
		data, err := io.ReadAll(io.LimitReader(r, jarMemoryLimit+1))
		if err != nil {
			return nil, err
		}
		if int64(len(data)) <= jarMemoryLimit {
			zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				return nil, err
			}
			sum := sha256.Sum256(data)
			return &openedJar{Reader: zr, SHA256: hex.EncodeToString(sum[:])}, nil
		}
		// the size was wrong: spool the rest
		r = io.MultiReader(bytes.NewReader(data), r)
	}
	tmp, err := os.CreateTemp("", "fugu-jar-*.jar")
	if err != nil {
		return nil, err
	}
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(r, MaxJarRead+1))
	if err != nil {
		cleanup()
		return nil, err
	}
	if n > MaxJarRead {
		cleanup()
		return nil, ErrJarTooLarge
	}
	zr, err := zip.NewReader(tmp, n)
	if err != nil {
		cleanup()
		return nil, err
	}
	return &openedJar{Reader: zr, SHA256: hex.EncodeToString(h.Sum(nil)), closer: cleanup}, nil
}

// openServerJar streams a jar from a server.
func openServerJar(ctx context.Context, env *Env, serverID, p string) (*openedJar, error) {
	r, size, err := env.Files.Open(ctx, serverID, p)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return openJarStream(r, size)
}

// openLocalJar opens a jar on the panel's disk (artifact cache).
func openLocalJar(p string) (*openedJar, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	zr, err := zip.NewReader(f, st.Size())
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return &openedJar{Reader: zr, closer: func() { _ = f.Close() }}, nil
}

// maxJarEntry caps the size of a descriptor read from a jar.
const maxJarEntry = 1 << 20

func readJarEntry(zr *zip.Reader, name string) ([]byte, bool) {
	for _, f := range zr.File {
		if f.Name == name {
			rc, err := f.Open()
			if err != nil {
				return nil, false
			}
			data, err := io.ReadAll(io.LimitReader(rc, maxJarEntry))
			_ = rc.Close()
			if err != nil {
				return nil, false
			}
			return data, true
		}
	}
	return nil, false
}

// parseManifest reads META-INF/MANIFEST.MF main attributes (continuation lines joined).
func parseManifest(data []byte) map[string]string {
	out := map[string]string{}
	var key string
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), maxJarEntry)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if line == "" {
			// end of the main section
			if len(out) > 0 {
				break
			}
			continue
		}
		if strings.HasPrefix(line, " ") && key != "" {
			out[key] += line[1:]
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(k)
		out[key] = strings.TrimSpace(v)
	}
	return out
}

// JarInfo is what a jar says about itself: server software (manifest, bundled version.json, paperclip
// versions list) or a plugin/mod descriptor.
type JarInfo struct {
	MainClass        string `json:"mainClass,omitempty"`
	ImplTitle        string `json:"implTitle,omitempty"`
	ImplVersion      string `json:"implVersion,omitempty"`
	ImplVendor       string `json:"implVendor,omitempty"`
	MinecraftVersion string `json:"minecraftVersion,omitempty"`
	// Bundled lists the names in a paperclip/bundler versions.list (paper-1.21.4.jar, ...).
	Bundled []string `json:"bundled,omitempty"`
	// Installer holds install.properties of a Fabric server launcher (game-version, loader-version).
	Installer map[string]string `json:"installer,omitempty"`
	// Software and Version are derived from the fields above ("" when the jar is not server software).
	Software string `json:"software,omitempty"`
	Version  string `json:"version,omitempty"`
	Build    string `json:"build,omitempty"`
	// Plugins are the plugin/mod descriptors found in the jar (usually one).
	Plugins []PluginInfo `json:"plugins,omitempty"`
	// SHA256 is the hex sha256 of the jar file. Builds without a comparable version (ASP, plugins versioned by
	// commit) are matched by it.
	SHA256 string `json:"sha256,omitempty"`
}

var (
	reBuildSuffix = regexp.MustCompile(`(?i)(?:-b|\(b|build[ -]?|-)(\d+)\)?$`)
	reMCVersion   = regexp.MustCompile(`\b(1\.\d+(?:\.\d+)?|2\d\.\d+(?:\.\d+)?)\b`)
)

// inspectJar reads a jar's manifest, version files and descriptors.
func inspectJar(zr *zip.Reader) *JarInfo {
	info := &JarInfo{}
	if data, ok := readJarEntry(zr, "META-INF/MANIFEST.MF"); ok {
		m := parseManifest(data)
		info.MainClass = m["Main-Class"]
		info.ImplTitle = m["Implementation-Title"]
		info.ImplVersion = m["Implementation-Version"]
		info.ImplVendor = m["Implementation-Vendor"]
	}
	if data, ok := readJarEntry(zr, "version.json"); ok {
		var v struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if json.Unmarshal(data, &v) == nil {
			info.MinecraftVersion = firstNonEmpty(v.ID, v.Name)
		}
	}
	if data, ok := readJarEntry(zr, "META-INF/versions.list"); ok {
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Split(strings.TrimSpace(line), "\t")
			if len(fields) >= 3 {
				info.Bundled = append(info.Bundled, fields[2])
			}
		}
	}
	if data, ok := readJarEntry(zr, "install.properties"); ok {
		info.Installer = parseProperties(data)
	}
	info.Plugins = parseDescriptors(zr)
	classifyJar(info)
	return info
}

// classifyJar derives Software and Version from what inspectJar found.
func classifyJar(info *JarInfo) {
	main := info.MainClass
	title := strings.ToLower(info.ImplTitle + " " + info.ImplVendor)
	bundledVersion := func(prefixes ...string) (string, string) {
		for _, b := range info.Bundled {
			name := strings.ToLower(strings.TrimSuffix(b, ".jar"))
			name = strings.TrimPrefix(name, "versions/")
			if i := strings.LastIndex(name, "/"); i >= 0 {
				name = name[i+1:]
			}
			for _, p := range prefixes {
				if strings.HasPrefix(name, p+"-") {
					return p, strings.TrimPrefix(name, p+"-")
				}
			}
		}
		return "", ""
	}
	switch {
	case strings.HasPrefix(main, "com.velocitypowered.") || strings.Contains(title, "velocity"):
		info.Software = SoftwareVelocity
		info.Version, info.Build = splitProxyVersion(info.ImplVersion)
	case strings.HasPrefix(main, "net.md_5.bungee.") || strings.Contains(title, "bungee") || strings.Contains(title, "waterfall"):
		info.Software = SoftwareBungeeCord
		if strings.Contains(title, "waterfall") || strings.Contains(strings.ToLower(info.ImplVersion), "waterfall") {
			info.Software = SoftwareWaterfall
		}
		info.Version, info.Build = splitBungeeVersion(info.ImplVersion)
	case strings.HasPrefix(main, "ua.nanit.limbo."):
		info.Software = SoftwareNanoLimbo
		info.Version = info.ImplVersion
	case strings.HasPrefix(main, "net.fabricmc."):
		info.Software = SoftwareFabric
		info.Version = firstNonEmpty(info.Installer["game-version"], info.MinecraftVersion)
		info.Build = info.Installer["loader-version"]
	case strings.HasPrefix(main, "net.minecraftforge.") || strings.HasPrefix(main, "cpw.mods."):
		info.Software = SoftwareForge
		info.Version = info.MinecraftVersion
	case strings.HasPrefix(main, "net.neoforged."):
		info.Software = SoftwareNeoForge
		info.Version = info.MinecraftVersion
	default:
		if p, v := bundledVersion("folia", "purpur", "aspaper", "asp-server", "asp", "paper", "pufferfish", "leaf", "spigot"); p != "" {
			switch p {
			case "folia":
				info.Software = SoftwareFolia
			case "purpur":
				info.Software = SoftwarePurpur
			case "aspaper", "asp-server", "asp":
				info.Software = SoftwareASP
			case "spigot":
				info.Software = SoftwareSpigot
			default:
				// paper and its forks without their own downloads (Pufferfish, Leaf) run Paper plugins and take
				// Paper upgrades
				info.Software = SoftwarePaper
			}
			if m := reMCVersion.FindString(v); m != "" {
				info.Version = m
			} else {
				info.Version = v
			}
			if info.MinecraftVersion != "" {
				info.Version = info.MinecraftVersion
			}
			return
		}
		switch {
		case strings.HasPrefix(main, "io.papermc.paperclip") || strings.Contains(title, "paper"):
			info.Software = SoftwarePaper
		case strings.Contains(title, "purpur"):
			info.Software = SoftwarePurpur
		case strings.Contains(title, "folia"):
			info.Software = SoftwareFolia
		case strings.HasPrefix(main, "org.bukkit.craftbukkit") || strings.Contains(title, "craftbukkit") || strings.Contains(title, "spigot"):
			info.Software = SoftwareSpigot
		case main == "net.minecraft.bundler.Main" || main == "net.minecraft.server.Main" || main == "net.minecraft.server.MinecraftServer":
			info.Software = SoftwareVanilla
		default:
			return
		}
		info.Version = info.MinecraftVersion
		if info.Version == "" {
			info.Version = reMCVersion.FindString(info.ImplVersion)
		}
	}
}

// splitProxyVersion turns "3.4.0-SNAPSHOT (git-abc-b500)" into ("3.4.0-SNAPSHOT", "500").
func splitProxyVersion(v string) (string, string) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", ""
	}
	version, rest, _ := strings.Cut(v, " ")
	build := ""
	if m := reBuildSuffix.FindStringSubmatch(strings.TrimSpace(rest)); m != nil {
		build = m[1]
	}
	return version, build
}

// splitBungeeVersion parses "git:Waterfall-Bootstrap:1.21-R0.1-SNAPSHOT:a1b2c3:582".
func splitBungeeVersion(v string) (string, string) {
	parts := strings.Split(v, ":")
	if len(parts) >= 5 {
		return strings.TrimSuffix(parts[2], "-R0.1-SNAPSHOT"), parts[len(parts)-1]
	}
	if m := reMCVersion.FindString(v); m != "" {
		return m, ""
	}
	return v, ""
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// parseProperties parses a Java properties file (key=value or key: value, # and ! comments).
func parseProperties(data []byte) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == '!' {
			continue
		}
		i := strings.IndexAny(line, "=:")
		if i < 0 {
			continue
		}
		out[strings.TrimSpace(line[:i])] = strings.TrimSpace(line[i+1:])
	}
	return out
}
