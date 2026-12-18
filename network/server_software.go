package network

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
)

// The server Software tab (docs/features/server-software.md): one server's software and plugins or mods, for
// its owner. It reuses the software-upgrade, plugin-update, plugin-install and plugin-remove actions and the
// job runner with a scoped Env (server_scope.go), and works while the network screen is disabled.

// Reasons a server is not eligible (ServerSoftwareStatus.Reason).
const (
	SoftwareReasonNotMinecraft = "not-minecraft"
	SoftwareReasonUnsupported  = "unsupported"
	SoftwareReasonUnreachable  = "unreachable"
)

// Reasons the software itself cannot be updated (ServerSoftwareUpdate.Reason).
const (
	SoftwareUpdateInstaller   = "installer"
	SoftwareUpdateBuildTools  = "buildtools"
	SoftwareUpdateUnavailable = "unavailable"
	SoftwareUpdateUnknown     = "unknown-version"
)

// Kinds of a Software tab request.
const (
	SoftwareKindSoftware = "software"
	SoftwareKindPlugins  = "plugins"
	SoftwareKindInstall  = "install"
	SoftwareKindRemove   = "remove"
)

var (
	// ErrSoftwareUnsupported is returned for servers whose software the Software tab does not handle.
	ErrSoftwareUnsupported = pufferpanel.CreateError("this server's software is not supported here", "ErrServerSoftwareUnsupported")
	// ErrSoftwareBusy is returned while another change of the server runs.
	ErrSoftwareBusy = pufferpanel.CreateError("another change of this server is still running", "ErrServerSoftwareBusy")
)

// softwareActions are the actions the Software tab starts, lists and undoes.
var softwareActions = []string{"software-upgrade", ActionPluginUpdate, "plugin-install", "plugin-remove"}

// SoftwareSupported reports whether the Software tab handles a server software.
func SoftwareSupported(software string) bool {
	switch software {
	case SoftwarePaper, SoftwarePurpur, SoftwareASP, SoftwareFolia, SoftwareSpigot, SoftwareVelocity, SoftwareBungeeCord, SoftwareWaterfall,
		SoftwareFabric, SoftwareForge, SoftwareNeoForge:
		return true
	}
	return false
}

// softwareUpdateReason is why a supported software cannot be updated from the catalog ("" when it can).
func softwareUpdateReason(software string) string {
	switch software {
	case SoftwarePaper, SoftwarePurpur, SoftwareASP, SoftwareFolia, SoftwareVelocity, SoftwareWaterfall, SoftwareFabric:
		return ""
	case SoftwareForge, SoftwareNeoForge:
		return SoftwareUpdateInstaller
	case SoftwareSpigot:
		return SoftwareUpdateBuildTools
	}
	return SoftwareUpdateUnavailable
}

// AddonKind is what a software calls its add-ons: mods for mod loaders, else plugins.
func AddonKind(software string) string {
	switch software {
	case SoftwareFabric, SoftwareForge, SoftwareNeoForge:
		return "mods"
	}
	return "plugins"
}

// MinecraftLine is the release line of a version: its first two numbers ("1.21.4" -> "1.21", "26.1.2" ->
// "26.1", "3.4.0-SNAPSHOT" -> "3.4").
func MinecraftLine(v string) string {
	n := VersionNumber(v)
	parts := strings.Split(n, ".")
	if len(parts) >= 2 {
		return parts[0] + "." + parts[1]
	}
	return n
}

// ServerSoftwareStatus says whether a server gets the Software tab. It is cheap: the server type decides for
// non-Minecraft servers, and the answer is cached for a while.
type ServerSoftwareStatus struct {
	Eligible bool   `json:"eligible"`
	Reason   string `json:"reason,omitempty"`
	Software string `json:"software,omitempty"`
	Version  string `json:"version,omitempty"`
	// Addons is plugins or mods.
	Addons string `json:"addons,omitempty"`
}

// StatusTTL is how long an eligibility answer is reused.
var StatusTTL = 10 * time.Minute

// StatusTimeout bounds the detection behind an eligibility answer.
var StatusTimeout = 8 * time.Second

var (
	statusMu    sync.Mutex
	statusCache = map[string]cachedStatus{}
)

type cachedStatus struct {
	s  ServerSoftwareStatus
	at time.Time
}

func invalidateStatus(serverIDs ...string) {
	statusMu.Lock()
	defer statusMu.Unlock()
	if len(serverIDs) == 0 {
		statusCache = map[string]cachedStatus{}
		return
	}
	for _, id := range serverIDs {
		delete(statusCache, id)
	}
}

func statusOf(software, version string) ServerSoftwareStatus {
	st := ServerSoftwareStatus{Software: software, Version: version}
	if !SoftwareSupported(software) {
		st.Reason = SoftwareReasonUnsupported
		return st
	}
	st.Eligible = true
	st.Addons = AddonKind(software)
	return st
}

// SoftwareStatus answers whether a server gets the Software tab.
func SoftwareStatus(ctx context.Context, env *Env, s *models.Server) (ServerSoftwareStatus, error) {
	row, err := memberRow(env.DB, s.Identifier)
	if err != nil {
		return ServerSoftwareStatus{}, err
	}
	override := ""
	if row != nil {
		override = row.Software
	}
	if override == "" && !IsMinecraftType(s.Type) {
		return ServerSoftwareStatus{Reason: SoftwareReasonNotMinecraft}, nil
	}
	statusMu.Lock()
	c, ok := statusCache[s.Identifier]
	statusMu.Unlock()
	if ok && env.now().Sub(c.at) < StatusTTL {
		return c.s, nil
	}
	ctx, cancel := context.WithTimeout(ctx, StatusTimeout)
	defer cancel()
	u := &unreachable{nodeOf: map[string]uint{s.Identifier: NodeIDOf(s)}, down: map[uint]error{}}
	tenv := &Env{DB: env.DB, Files: &timeoutFiles{Files: env.Files, u: u}, Servers: &timeoutServers{Servers: env.Servers, u: u}, Now: env.Now}
	d := Detect(ctx, tenv, s.Identifier)
	if d.Error != "" {
		// the daemon was slow or starting: the network inventory's last look at this server still says
		// what it runs, so the Software tab does not vanish on the first page load
		if last := lastDetection(s.Identifier); last != nil && last.Error == "" {
			d = last
		}
	}
	software := firstNonEmpty(override, d.Software)
	if d.Error != "" && (software == "" || software == SoftwareUnknown) {
		// not cached: the node may be back soon
		return ServerSoftwareStatus{Reason: SoftwareReasonUnreachable}, nil
	}
	st := statusOf(software, d.Version)
	statusMu.Lock()
	statusCache[s.Identifier] = cachedStatus{s: st, at: env.now()}
	statusMu.Unlock()
	return st, nil
}

// SoftwareBuildOption is one installable build.
type SoftwareBuildOption struct {
	Version string     `json:"version"`
	Build   string     `json:"build,omitempty"`
	Channel string     `json:"channel,omitempty"`
	Time    *time.Time `json:"time,omitempty"`
}

// SoftwareVersionOption is one installable version.
type SoftwareVersionOption struct {
	Version string `json:"version"`
	Line    string `json:"line"`
	Stable  bool   `json:"stable"`
}

// ServerSoftwareUpdate is what the server software can be updated to.
type ServerSoftwareUpdate struct {
	// Supported is false when the software cannot be updated here; Reason then says why (installer,
	// buildtools, unavailable, unknown-version).
	Supported bool   `json:"supported"`
	Reason    string `json:"reason,omitempty"`
	// Line is the installed release line ("1.21", "26.1").
	Line string `json:"line,omitempty"`
	// Latest is the newest build of the newest stable version of the installed line (the default update).
	Latest *SoftwareBuildOption `json:"latest,omitempty"`
	// Available is true when Latest is newer than what is installed.
	Available bool `json:"available"`
	// Versions are the versions of the installed line, newest first.
	Versions []SoftwareVersionOption `json:"versions"`
	// Newer are the newest stable versions of newer lines (one per line, newest first): a bigger change.
	Newer []SoftwareVersionOption `json:"newer"`
	Error string                  `json:"error,omitempty"`
	// InstalledBuild is the build the installed jar was matched to by its sha256 (software whose jar does not
	// name its build, like ASP).
	InstalledBuild string `json:"installedBuild,omitempty"`
	// Switch lists the compatible software the server can switch to on its Minecraft version (Paper, Purpur,
	// ASP: they run the same plugins).
	Switch []SoftwareSwitchOption `json:"switch"`
}

// SoftwareSwitchOption is a compatible software and the build a switch installs.
type SoftwareSwitchOption struct {
	Software string `json:"software"`
	Name     string `json:"name"`
	Version  string `json:"version"`
	Build    string `json:"build,omitempty"`
	Channel  string `json:"channel,omitempty"`
}

// switchFamily is software that runs the same plugins and worlds, so a server can move between them.
var switchFamily = []string{SoftwarePaper, SoftwarePurpur, SoftwareASP}

// SoftwareSwitchable reports whether a server on software from can switch to software to. Spigot servers can
// move to the family (Paper runs Spigot plugins and worlds) but not back: Spigot is built with BuildTools.
func SoftwareSwitchable(from, to string) bool {
	return from != to && containsString(switchFamily, to) && (containsString(switchFamily, from) || from == SoftwareSpigot)
}

// canSwitch reports whether a server on software can switch to another software here.
func canSwitch(software string) bool {
	return containsString(switchFamily, software) || software == SoftwareSpigot
}

// SoftwareSwitchOptions lists the software a server can switch to with the build each installs for its
// Minecraft version (software without a build for it is left out).
func SoftwareSwitchOptions(ctx context.Context, env *Env, software, version string) []SoftwareSwitchOption {
	out := []SoftwareSwitchOption{}
	if VersionNumber(version) == "" {
		return out
	}
	// the builds of the other software are looked up at the same time
	builds := make([]*CatalogBuild, len(switchFamily))
	forEachParallel(len(switchFamily), len(switchFamily), func(i int) {
		if to := switchFamily[i]; SoftwareSwitchable(software, to) {
			if b, err := CatalogFor(env).ResolveBuild(ctx, to, version, "latest"); err == nil {
				builds[i] = b
			}
		}
	})
	for i, to := range switchFamily {
		if b := builds[i]; b != nil {
			out = append(out, SoftwareSwitchOption{Software: to, Name: SoftwareDisplayName(to), Version: b.Version, Build: b.Build, Channel: b.Channel})
		}
	}
	return out
}

// MaxNewerLines caps ServerSoftwareUpdate.Newer.
const MaxNewerLines = 6

// SoftwareUpdateFor looks up what a software can be updated to.
func SoftwareUpdateFor(ctx context.Context, env *Env, software, version, build string) ServerSoftwareUpdate {
	return SoftwareUpdateForJar(ctx, env, software, version, build, "")
}

func newSoftwareUpdate() ServerSoftwareUpdate {
	return ServerSoftwareUpdate{Versions: []SoftwareVersionOption{}, Newer: []SoftwareVersionOption{}, Switch: []SoftwareSwitchOption{}}
}

// SoftwareUpdateForJar is SoftwareUpdateFor with the sha256 of the installed jar: a jar that is the latest build
// is current whatever its build reads, and builds without a number (ASP) are matched by it.
func SoftwareUpdateForJar(ctx context.Context, env *Env, software, version, build, jarSHA256 string) ServerSoftwareUpdate {
	out := newSoftwareUpdate()
	if r := softwareUpdateReason(software); r != "" {
		out.Reason = r
		return out
	}
	if VersionNumber(version) == "" {
		out.Reason = SoftwareUpdateUnknown
		return out
	}
	out.Supported = true
	out.Line = MinecraftLine(version)
	versions, err := CatalogFor(env).Versions(ctx, software)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	seenLines := map[string]bool{}
	var stableInLine []string
	for i := range versions {
		v := &versions[i]
		line := MinecraftLine(v.Version)
		if line == out.Line {
			out.Versions = append(out.Versions, SoftwareVersionOption{Version: v.Version, Line: line, Stable: v.Stable})
			if v.Stable {
				stableInLine = append(stableInLine, v.Version)
			}
			continue
		}
		if v.Stable && compareVersions(line, out.Line) > 0 && !seenLines[line] && len(out.Newer) < MaxNewerLines {
			seenLines[line] = true
			out.Newer = append(out.Newer, SoftwareVersionOption{Version: v.Version, Line: line, Stable: true})
		}
	}
	if len(out.Versions) == 0 {
		return out
	}
	// the newest stable build of the line's newest stable versions; a line with only alpha or beta builds (a new
	// Minecraft version, Velocity snapshots) falls back to the newest build of its newest version
	var b *CatalogBuild
	for i, v := range stableInLine {
		if i >= StableLookback {
			break
		}
		builds, err := CatalogFor(env).Builds(ctx, software, v)
		if err != nil {
			out.Error = err.Error()
			return out
		}
		if sb := newestStableBuild(builds); sb != nil {
			b = sb
			break
		}
	}
	if b == nil {
		newest := out.Versions[0].Version
		if len(stableInLine) > 0 {
			newest = stableInLine[0]
		}
		builds, err := CatalogFor(env).Builds(ctx, software, newest)
		if err != nil {
			out.Error = err.Error()
			return out
		}
		if len(builds) == 0 {
			return out
		}
		b = &builds[0]
	}
	out.Latest = &SoftwareBuildOption{Version: b.Version, Build: b.Build, Channel: b.Channel, Time: b.Time}
	sha := strings.ToLower(jarSHA256)
	installed := installedBuild(ctx, env, software, version, sha)
	if installed != nil {
		out.InstalledBuild = installed.Build
	}
	switch c := compareVersions(b.Version, version); {
	case c > 0:
		out.Available = true
	case c < 0:
	case sha != "" && strings.EqualFold(b.SHA256, sha):
		// the installed jar is the latest build
	case software == SoftwareASP:
		// ASP builds have no number: newer by date, or any build when the installed jar is not in the list
		out.Available = sha != "" && b.SHA256 != "" && (installed == nil || (installed.Time != nil && b.Time != nil && b.Time.After(*installed.Time)))
	case build != "" && b.Build != "":
		out.Available = compareVersions(b.Build, build) > 0
	}
	return out
}

// installedBuild finds the build of a software whose jar does not name its build (ASP) by the jar's sha256 (nil:
// not found, or the software names its builds).
func installedBuild(ctx context.Context, env *Env, software, version, sha string) *CatalogBuild {
	if software != SoftwareASP || sha == "" || version == "" {
		return nil
	}
	builds, err := CatalogFor(env).Builds(ctx, software, version)
	if err != nil {
		return nil
	}
	for i := range builds {
		if strings.EqualFold(builds[i].SHA256, sha) {
			return &builds[i]
		}
	}
	return nil
}

// ServerPluginView is one installed plugin or mod in the Software tab.
type ServerPluginView struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	File    string `json:"file"`
	Version string `json:"version"`
	// Status is update, held (only a major update is newer), current, unknown, unresolved, none or error, as in
	// GET /api/network/plugins/updates.
	Status  string            `json:"status"`
	Latest  *CandidateVersion `json:"latest,omitempty"`
	Target  *CandidateVersion `json:"target,omitempty"`
	Major   bool              `json:"major"`
	Message string            `json:"message,omitempty"`
	Source  *PluginRef        `json:"source,omitempty"`
	// Known is set for plugins of the built-in registry.
	Known bool `json:"known"`
}

// ServerSoftwareView is GET /api/servers/:id/software.
type ServerSoftwareView struct {
	ServerSoftwareStatus
	ServerID   string     `json:"serverId"`
	Name       string     `json:"name"`
	Build      string     `json:"build,omitempty"`
	Jar        string     `json:"jar,omitempty"`
	Confidence string     `json:"confidence,omitempty"`
	Running    bool       `json:"running"`
	Players    *int       `json:"players,omitempty"`
	DetectedAt *time.Time `json:"detectedAt,omitempty"`

	Update  ServerSoftwareUpdate `json:"update"`
	Plugins []ServerPluginView   `json:"plugins"`
	// Updates counts plugins with an update, Held those with only a major update.
	Updates  int       `json:"updates"`
	Held     int       `json:"held"`
	Jobs     []JobView `json:"jobs"`
	Warnings []string  `json:"warnings"`
	// Busy is set while a change of the server runs.
	Busy      bool      `json:"busy"`
	CheckedAt time.Time `json:"checkedAt"`
}

// BuildServerSoftwareView detects a server and looks up its software and plugin updates. search lets unknown
// plugins be matched by an exact-name catalog search.
func BuildServerSoftwareView(ctx context.Context, env *Env, serverID string, search bool) (*ServerSoftwareView, error) {
	env = ScopedEnv(env, serverID)
	inv, err := BuildServerInventory(ctx, env, serverID)
	if err != nil {
		return nil, err
	}
	m := &inv.Members[0]
	d := inv.Detections[serverID]
	v := &ServerSoftwareView{ServerSoftwareStatus: statusOf(m.Software, m.Version), ServerID: serverID, Name: m.Name, Build: buildOf(d),
		Jar: m.Jar, Confidence: m.Confidence, Running: m.Running != nil && *m.Running, Players: m.Players,
		Plugins: []ServerPluginView{}, Jobs: []JobView{}, Warnings: []string{}, CheckedAt: env.now().UTC(),
		Update: newSoftwareUpdate()}
	if d != nil && !d.DetectedAt.IsZero() {
		t := d.DetectedAt
		v.DetectedAt = &t
	}
	if d != nil && d.Error != "" {
		v.Warnings = append(v.Warnings, d.Error)
		if m.Software == SoftwareUnknown {
			v.Eligible, v.Reason = false, SoftwareReasonUnreachable
		}
	}
	statusMu.Lock()
	if v.Reason != SoftwareReasonUnreachable {
		statusCache[serverID] = cachedStatus{s: v.ServerSoftwareStatus, at: env.now()}
	}
	statusMu.Unlock()
	if !v.Eligible {
		return v, nil
	}
	if v.Busy, err = SoftwareBusy(env.DB, serverID); err != nil {
		return nil, err
	}
	if v.Jobs, err = ServerJobs(env.DB, serverID, 10); err != nil {
		return nil, err
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		jarSHA := ""
		if d != nil {
			jarSHA = d.JarSHA256
		}
		// the switch options do not depend on the update: both are looked up at the same time
		var switchTo []SoftwareSwitchOption
		switchDone := make(chan struct{})
		go func() {
			defer close(switchDone)
			if canSwitch(m.Software) && VersionNumber(m.Version) != "" {
				switchTo = SoftwareSwitchOptions(ctx, env, m.Software, m.Version)
			}
		}()
		v.Update = SoftwareUpdateForJar(ctx, env, m.Software, m.Version, v.Build, jarSHA)
		<-switchDone
		if v.Build == "" {
			v.Build = v.Update.InstalledBuild
		}
		if v.Update.Supported || m.Software == SoftwareSpigot {
			// Spigot itself can't be updated here, but it can move to Paper, Purpur or ASP
			v.Update.Switch = switchTo
		}
	}()
	updates, err := ListPluginUpdates(ctx, env, inv, PluginUpdatesOptions{Servers: []string{serverID}, Search: search})
	wg.Wait()
	if err != nil {
		return nil, err
	}
	v.Warnings = append(v.Warnings, updates.Warnings...)
	listed := map[string]bool{}
	for _, it := range updates.Items {
		p := ServerPluginView{ID: it.Plugin, Name: it.Name, File: it.File, Version: it.Installed, Status: it.Status, Latest: it.Latest,
			Target: it.Target, Major: it.Major, Message: it.Message, Source: it.Source, Known: it.Logical != ""}
		if p.Source != nil && confidenceRank(it.Confidence) < confidenceRank(ConfidenceMedium) {
			// plugin-update never uses a low-confidence search match
			p.Status, p.Latest, p.Target, p.Major, p.Source = UpdateUnresolved, nil, nil, false, nil
			p.Message = "no certain download source"
		}
		listed[it.File] = true
		v.Plugins = append(v.Plugins, p)
	}
	if d != nil {
		for _, list := range [][]PluginInfo{d.Plugins, d.Mods} {
			for _, p := range list {
				if !listed[p.File] && p.Error != "" {
					v.Plugins = append(v.Plugins, ServerPluginView{ID: p.ID, Name: firstNonEmpty(p.Name, p.File), File: p.File,
						Version: p.Version, Status: UpdateError, Message: p.Error})
				}
			}
		}
	}
	sort.SliceStable(v.Plugins, func(i, j int) bool {
		return strings.ToLower(v.Plugins[i].Name) < strings.ToLower(v.Plugins[j].Name)
	})
	for _, p := range v.Plugins {
		switch p.Status {
		case UpdateAvailable:
			v.Updates++
		case UpdateHeld:
			v.Held++
		}
	}
	return v, nil
}

// ServerSoftwareRequest is a change in the Software tab. The server comes from the route: a request cannot
// name another server.
type ServerSoftwareRequest struct {
	// Kind is software, plugins, install or remove.
	Kind string `json:"kind"`
	// Version and Build pick the software (default: the newest build of the newest stable version of the
	// installed line). A version of a newer line needs NewMinecraft; older versions are refused.
	Version string `json:"version,omitempty"`
	// Software switches to a compatible software (paper, purpur, asp; default: the installed one), on the
	// installed Minecraft version unless Version says otherwise.
	Software     string `json:"software,omitempty"`
	Build        string `json:"build,omitempty"`
	NewMinecraft bool   `json:"newMinecraft,omitempty"`
	// Plugins (ids or names) or All are updated; AllowMajor lets them cross a major version.
	Plugins    []string `json:"plugins,omitempty"`
	All        bool     `json:"all,omitempty"`
	AllowMajor bool     `json:"allowMajor,omitempty"`
	// Plugin is installed (registry key or name) or removed (id); Source installs a catalog project instead.
	Plugin string     `json:"plugin,omitempty"`
	Source *PluginRef `json:"source,omitempty"`
	// Backup backs the server up right before the change.
	Backup bool `json:"backup,omitempty"`
	// Restart is now (stop, change, start again when it ran) or next (default: the change applies at the next
	// restart).
	Restart string `json:"restart,omitempty"`
	// PlanHash (apply) refuses the change when a fresh plan differs from the reviewed one.
	PlanHash string `json:"planHash,omitempty"`
}

// Restart choices of a ServerSoftwareRequest.
const (
	SoftwareRestartNow  = "now"
	SoftwareRestartNext = "next"
)

func (r ServerSoftwareRequest) restartOptions() (RestartOptions, error) {
	switch r.Restart {
	case "", SoftwareRestartNext:
		return RestartOptions{Restart: RestartNone}, nil
	case SoftwareRestartNow:
		return RestartOptions{Restart: RestartRestart}, nil
	}
	return RestartOptions{}, Invalid("restart must be now or next")
}

// SoftwareActionRequest turns a Software tab request into a network action and its request, with the selector
// forced to the server.
func SoftwareActionRequest(ctx context.Context, env *Env, serverID string, req ServerSoftwareRequest, inv *Inventory) (string, json.RawMessage, error) {
	ro, err := req.restartOptions()
	if err != nil {
		return "", nil, err
	}
	sel := Selector{Servers: []string{serverID}}
	var action string
	var body any
	switch req.Kind {
	case SoftwareKindSoftware:
		m := inv.Member(serverID)
		if m == nil {
			return "", nil, ErrNotFound
		}
		to := strings.ToLower(strings.TrimSpace(req.Software))
		switching := to != "" && to != m.Software
		if r := softwareUpdateReason(m.Software); r != "" && !(switching && canSwitch(m.Software)) {
			return "", nil, ErrSoftwareUnsupported
		}
		target := m.Software
		var version, build string
		if switching {
			if !SoftwareSwitchable(m.Software, to) {
				return "", nil, Invalid("%s can't be switched to %s here; Paper, Purpur and ASP can be switched between, and Spigot can move to them", SoftwareDisplayName(m.Software), to)
			}
			target = to
			if version, build, err = switchTarget(ctx, env, to, m.Version, req); err != nil {
				return "", nil, err
			}
		} else if version, build, err = softwareTarget(ctx, env, m.Software, m.Version, req); err != nil {
			return "", nil, err
		}
		action = "software-upgrade"
		body = SoftwareUpgradeRequest{Selector: sel, Target: SoftwareTarget{Type: target, Version: version, Build: build}, Backup: req.Backup,
			RestartOptions: ro}
	case SoftwareKindPlugins:
		if !req.All && len(req.Plugins) == 0 {
			return "", nil, Invalid("name the plugins to update, or all")
		}
		action = ActionPluginUpdate
		body = PluginUpdateRequest{Selector: &sel, Plugins: req.Plugins, All: req.All, AllowMajor: req.AllowMajor, Search: true,
			RestartOptions: ro, Backup: req.Backup}
	case SoftwareKindInstall:
		pr := PluginRequest{Selector: sel, Plugin: req.Plugin, RestartOptions: ro, Backup: req.Backup}
		if req.Source != nil {
			switch req.Source.Source {
			case "modrinth", "hangar", "github":
			default:
				return "", nil, Invalid("source must be modrinth, hangar or github")
			}
			if req.Source.ID == "" {
				return "", nil, Invalid("source.id is required")
			}
			pr.Source = &PluginSource{Type: req.Source.Source, ID: req.Source.ID, Asset: req.Source.Asset}
			if m := inv.Member(serverID); m != nil {
				pr.Source.Platform = queryPlatform(m.Software)
				if !IsProxySoftware(m.Software) {
					pr.Source.MC = m.Version
				}
			}
		} else if strings.TrimSpace(req.Plugin) == "" {
			return "", nil, Invalid("give the plugin to install")
		}
		action, body = "plugin-install", pr
	case SoftwareKindRemove:
		if strings.TrimSpace(req.Plugin) == "" {
			return "", nil, Invalid("give the plugin to remove")
		}
		action, body = "plugin-remove", PluginRequest{Selector: sel, Plugin: req.Plugin, RestartOptions: ro, Backup: req.Backup}
	default:
		return "", nil, Invalid("kind must be software, plugins, install or remove")
	}
	raw, err := json.Marshal(body)
	return action, raw, err
}

// softwareTarget picks the version and build of a software request.
func softwareTarget(ctx context.Context, env *Env, software, current string, req ServerSoftwareRequest) (string, string, error) {
	version := strings.TrimSpace(req.Version)
	if version == "" || version == "latest" {
		u := SoftwareUpdateFor(ctx, env, software, current, "")
		if u.Error != "" {
			return "", "", fmt.Errorf("%s", u.Error)
		}
		if u.Latest == nil {
			return "", "", ErrCatalogNotFound
		}
		build := u.Latest.Build
		if req.Build != "" {
			build = req.Build
		}
		return u.Latest.Version, build, nil
	}
	if current != "" {
		line, cur := MinecraftLine(version), MinecraftLine(current)
		if compareVersions(version, current) < 0 {
			return "", "", Invalid("%s is older than the installed %s; going back is not supported", version, current)
		}
		if line != cur && !req.NewMinecraft {
			return "", "", Invalid("%s is a newer Minecraft version than %s; confirm it with newMinecraft", version, current)
		}
	}
	return version, req.Build, nil
}

// switchTarget picks the version and build of a switch: the installed Minecraft version (worlds stay on it) or
// a newer one, and the newest build of the target software for it.
func switchTarget(ctx context.Context, env *Env, to, current string, req ServerSoftwareRequest) (string, string, error) {
	version := firstNonEmpty(req.Version, current)
	if version == "" || version == "latest" {
		return "", "", Invalid("the installed Minecraft version is unknown; pick the version to switch to")
	}
	if current != "" && compareVersions(version, current) < 0 {
		return "", "", Invalid("%s is older than the installed %s; going back is not supported", version, current)
	}
	if current != "" && MinecraftLine(version) != MinecraftLine(current) && !req.NewMinecraft {
		return "", "", Invalid("%s is a newer Minecraft version than %s; confirm it with newMinecraft", version, current)
	}
	b, err := CatalogFor(env).ResolveBuild(ctx, to, version, firstNonEmpty(req.Build, "latest"))
	if err != nil {
		if errors.Is(err, ErrCatalogNotFound) || isCatalogNotFound(err) {
			return "", "", Invalid("%s has no build for Minecraft %s yet", SoftwareDisplayName(to), version)
		}
		return "", "", err
	}
	return b.Version, b.Build, nil
}

// PlanForServer plans a Software tab request.
func PlanForServer(ctx context.Context, env *Env, serverID string, req ServerSoftwareRequest) (*Plan, *Inventory, json.RawMessage, error) {
	env = ScopedEnv(env, serverID)
	inv, err := BuildServerInventory(ctx, env, serverID)
	if err != nil {
		return nil, nil, nil, err
	}
	if m := inv.Member(serverID); m == nil || !SoftwareSupported(m.Software) {
		return nil, nil, nil, ErrSoftwareUnsupported
	}
	action, raw, err := SoftwareActionRequest(ctx, env, serverID, req, inv)
	if err != nil {
		return nil, nil, nil, err
	}
	plan, err := PlanFor(ctx, env, action, raw)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, s := range plan.Steps {
		if s.ServerID != serverID {
			return nil, nil, nil, ErrOutOfScope
		}
	}
	return plan, inv, raw, nil
}

// SoftwarePlanItem is one change of a Software tab plan in plain terms.
type SoftwarePlanItem struct {
	// Change is software, update, install or remove.
	Change string `json:"change"`
	Name   string `json:"name"`
	From   string `json:"from,omitempty"`
	To     string `json:"to,omitempty"`
	// NextRestart is set when the change waits for the next restart (Paper's update folder).
	NextRestart bool   `json:"nextRestart,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

// ServerSoftwarePlan is the answer of POST /api/servers/:id/software/plan.
type ServerSoftwarePlan struct {
	Kind    string             `json:"kind"`
	Action  string             `json:"action"`
	Hash    string             `json:"hash"`
	Items   []SoftwarePlanItem `json:"items"`
	Skipped []SoftwarePlanItem `json:"skipped"`
	// Nothing is set when the plan changes nothing.
	Nothing  bool     `json:"nothing"`
	Warnings []string `json:"warnings"`
	Notes    []string `json:"notes"`
	Backup   bool     `json:"backup"`
	Restart  string   `json:"restart"`
	Running  bool     `json:"running"`
	// Summary is the plan in one line (the job's summary).
	Summary string `json:"summary"`
}

// DescribeServerPlan turns a plan of the Software tab into plain items.
func DescribeServerPlan(plan *Plan, inv *Inventory, serverID string, req ServerSoftwareRequest) *ServerSoftwarePlan {
	out := &ServerSoftwarePlan{Kind: req.Kind, Action: plan.Action, Hash: plan.Hash, Items: []SoftwarePlanItem{}, Skipped: []SoftwarePlanItem{},
		Warnings: append([]string{}, plan.Warnings...), Notes: []string{}, Backup: req.Backup, Restart: firstNonEmpty(req.Restart, SoftwareRestartNext)}
	m := inv.Member(serverID)
	d := inv.Detections[serverID]
	if m != nil && m.Running != nil {
		out.Running = *m.Running
	}
	if m != nil && req.Software != "" {
		// the switch was asked for: the plan's "switches from" warning says nothing new
		kept := out.Warnings[:0]
		for _, w := range out.Warnings {
			if !strings.HasPrefix(w, m.Name+" switches from ") {
				kept = append(kept, w)
			}
		}
		out.Warnings = kept
	}
	for _, s := range plan.Steps {
		if s.Skip {
			out.Notes = append(out.Notes, s.Notes...)
		}
		switch plan.Action {
		case "software-upgrade":
			if s.Skip {
				continue
			}
			from := ""
			if m != nil {
				build := buildOf(d)
				if build == "" && d != nil && m.Software == SoftwareASP {
					// the plan step resolved it from the jar's sha256
					build = dataString(s, "fromBuild")
				}
				from = strings.TrimSpace(m.Version + " " + buildLabel(build))
				if m.Software != dataString(s, "type") {
					from = SoftwareDisplayName(m.Software) + " " + from
				}
			}
			to := strings.TrimSpace(dataString(s, "version") + " " + buildLabel(dataString(s, "build")))
			if m != nil && m.Software != dataString(s, "type") {
				to = SoftwareDisplayName(dataString(s, "type")) + " " + to
			}
			out.Items = append(out.Items, SoftwarePlanItem{Change: SoftwareKindSoftware, Name: dataString(s, "type"), From: from, To: to})
		case ActionPluginUpdate:
			for _, it := range autoUpdateItems(s) {
				switch it.Status {
				case AutoUpdateUpdate:
					out.Items = append(out.Items, SoftwarePlanItem{Change: "update", Name: it.Plugin, From: it.From, To: it.To,
						NextRestart: it.Mode == AutoUpdateModeFolder})
				case AutoUpdateCurrent:
				default:
					out.Skipped = append(out.Skipped, SoftwarePlanItem{Change: "update", Name: it.Plugin, From: it.From, To: it.To,
						Reason: firstNonEmpty(it.Message, it.Status)})
				}
			}
		default:
			if s.Skip {
				continue
			}
			change := strings.TrimPrefix(plan.Action, "plugin-")
			out.Items = append(out.Items, SoftwarePlanItem{Change: change, Name: dataString(s, "name"), From: dataString(s, "from"), To: dataString(s, "to")})
		}
	}
	out.Nothing = len(out.Items) == 0
	out.Summary = softwareSummary(out)
	return out
}

// softwareNames are the display names of the supported software (job summaries).
var softwareNames = map[string]string{
	SoftwarePaper: "Paper", SoftwarePurpur: "Purpur", SoftwareASP: "ASP", SoftwareFolia: "Folia", SoftwareSpigot: "Spigot",
	SoftwareVelocity: "Velocity", SoftwareBungeeCord: "BungeeCord", SoftwareWaterfall: "Waterfall",
	SoftwareFabric: "Fabric", SoftwareForge: "Forge", SoftwareNeoForge: "NeoForge",
}

// SoftwareDisplayName is the name of a software as people write it ("neoforge" -> "NeoForge").
func SoftwareDisplayName(software string) string {
	if n, ok := softwareNames[software]; ok {
		return n
	}
	return software
}

func buildLabel(b string) string {
	if b == "" {
		return ""
	}
	return "build " + b
}

// softwareSummary is the job summary of a Software tab change.
func softwareSummary(p *ServerSoftwarePlan) string {
	if len(p.Items) == 0 {
		return "Software: nothing to change"
	}
	parts := make([]string, 0, len(p.Items))
	for _, it := range p.Items {
		switch it.Change {
		case SoftwareKindSoftware:
			parts = append(parts, fmt.Sprintf("update %s to %s", SoftwareDisplayName(it.Name), it.To))
		case "update", "upgrade":
			parts = append(parts, fmt.Sprintf("update %s to %s", it.Name, it.To))
		case "install":
			parts = append(parts, fmt.Sprintf("install %s %s", it.Name, it.To))
		case "remove":
			parts = append(parts, "remove "+it.Name)
		}
	}
	s := strings.Join(parts, ", ")
	return "Software: " + truncate(s, 900)
}

// SoftwareBusy reports whether a step of a job runs (or waits) on the server.
func SoftwareBusy(db *gorm.DB, serverID string) (bool, error) {
	var n int64
	err := db.Model(&models.NetworkJobStep{}).Where("server_id = ? AND status IN ?", serverID, []string{StatusPending, StatusRunning}).Count(&n).Error
	return n > 0, err
}

// ServerJobs lists the newest Software tab jobs of a server: jobs of the software and plugin actions whose every
// step is on this server.
func ServerJobs(db *gorm.DB, serverID string, limit int) ([]JobView, error) {
	var ids []uint
	if err := db.Model(&models.NetworkJobStep{}).Where("server_id = ?", serverID).Distinct().Order("job_id DESC").
		Limit(limit*4).Pluck("job_id", &ids).Error; err != nil {
		return nil, err
	}
	out := []JobView{}
	if len(ids) == 0 {
		return out, nil
	}
	var jobs []models.NetworkJob
	if err := db.Where("id IN ? AND action IN ?", ids, softwareActions).Order("id DESC").Find(&jobs).Error; err != nil {
		return nil, err
	}
	if len(jobs) == 0 {
		return out, nil
	}
	jobIDs := make([]uint, len(jobs))
	for i := range jobs {
		jobIDs[i] = jobs[i].ID
	}
	var steps []models.NetworkJobStep
	if err := db.Omit("log").Where("job_id IN ?", jobIDs).Order("id").Find(&steps).Error; err != nil {
		return nil, err
	}
	byJob := map[uint][]models.NetworkJobStep{}
	for _, s := range steps {
		byJob[s.JobID] = append(byJob[s.JobID], s)
	}
	for i := range jobs {
		if !onlyOn(byJob[jobs[i].ID], serverID) {
			continue
		}
		out = append(out, jobView(&jobs[i], byJob[jobs[i].ID], false))
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func onlyOn(steps []models.NetworkJobStep, serverID string) bool {
	if len(steps) == 0 {
		return false
	}
	for _, s := range steps {
		if s.ServerID != serverID {
			return false
		}
	}
	return true
}

// CheckServerJob returns ErrJobNotFound unless the job is a Software tab job of the server (a software or plugin
// action whose every step is on it).
func CheckServerJob(db *gorm.DB, jobID uint, serverID string) error {
	var job models.NetworkJob
	if err := db.Select("id", "action").First(&job, jobID).Error; err != nil {
		return ErrJobNotFound
	}
	if !containsString(softwareActions, job.Action) {
		return ErrJobNotFound
	}
	var steps []models.NetworkJobStep
	if err := db.Select("id", "job_id", "server_id").Where("job_id = ?", jobID).Find(&steps).Error; err != nil {
		return err
	}
	if !onlyOn(steps, serverID) {
		return ErrJobNotFound
	}
	return nil
}

// SoftwareSearchResult is one plugin or mod that can be installed.
type SoftwareSearchResult struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Author      string `json:"author,omitempty"`
	Downloads   int64  `json:"downloads,omitempty"`
	IconURL     string `json:"iconUrl,omitempty"`
	// Plugin is the registry key to install a known plugin with; Source the catalog project otherwise.
	Plugin string     `json:"plugin,omitempty"`
	Source *PluginRef `json:"source,omitempty"`
	// Installed is set when the server already has it.
	Installed bool `json:"installed"`
}

// SearchServerPlugins finds plugins or mods for a server: the built-in registry first, then Modrinth and Hangar.
func SearchServerPlugins(ctx context.Context, env *Env, inv *Inventory, serverID, query string, limit int) ([]SoftwareSearchResult, []string) {
	out := []SoftwareSearchResult{}
	var warnings []string
	m := inv.Member(serverID)
	if m == nil {
		return out, warnings
	}
	d := inv.Detections[serverID]
	installed := func(name string, ids ...string) bool {
		if d == nil {
			return false
		}
		for _, list := range [][]PluginInfo{d.Plugins, d.Mods} {
			for _, p := range list {
				if normName(p.Name) == normName(name) || containsString(ids, p.ID) {
					return true
				}
			}
		}
		return false
	}
	q := normName(query)
	if q == "" {
		return out, warnings
	}
	seen := map[string]bool{}
	for _, l := range KnownPlugins() {
		if v, _ := l.Variant(m.Software); v == nil {
			continue
		}
		if !strings.Contains(normName(l.Name), q) && !strings.Contains(normName(l.Key), q) {
			continue
		}
		seen[normName(l.Name)] = true
		out = append(out, SoftwareSearchResult{Name: l.Name, Description: l.Notes, Plugin: l.Key, Installed: installed(l.Name, l.IDs...)})
	}
	mc := m.Version
	if IsProxySoftware(m.Software) {
		mc = ""
	}
	for _, source := range []string{"modrinth", "hangar"} {
		if source == "hangar" && AddonKind(m.Software) == "mods" {
			continue
		}
		hits, err := CatalogFor(env).SearchPlugins(ctx, source, PluginQuery{Query: query, Platform: queryPlatform(m.Software), MC: mc, Limit: limit})
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", source, err))
			continue
		}
		for _, h := range hits {
			key := normName(h.Name)
			if seen[key] {
				continue
			}
			seen[key] = true
			id := firstNonEmpty(h.Slug, h.ID)
			out = append(out, SoftwareSearchResult{Name: h.Name, Description: h.Description, Author: h.Author, Downloads: h.Downloads,
				IconURL: h.IconURL, Source: &PluginRef{Source: source, ID: id}, Installed: installed(h.Name)})
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, warnings
}
