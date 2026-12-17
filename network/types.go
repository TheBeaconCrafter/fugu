// Package network implements Fugu's Minecraft network screen: discovery of proxies and backend servers,
// groups, blueprints, config sets, access rules, upgrades and spin-up, all run as jobs with plans.
// See docs/features/network.md.
package network

import "time"

// Roles of a member in the network.
const (
	RoleProxy      = "proxy"
	RoleBackend    = "backend"
	RoleLimbo      = "limbo"
	RoleStandalone = "standalone"
)

// Software types the network detects and can install.
const (
	SoftwareVelocity   = "velocity"
	SoftwareBungeeCord = "bungeecord"
	SoftwareWaterfall  = "waterfall"
	SoftwarePaper      = "paper"
	SoftwarePurpur     = "purpur"
	// SoftwareASP is AdvancedSlimePaper (InfernalSuite), a Paper fork that runs Paper plugins.
	SoftwareASP       = "asp"
	SoftwareFolia     = "folia"
	SoftwareSpigot    = "spigot"
	SoftwareVanilla   = "vanilla"
	SoftwareFabric    = "fabric"
	SoftwareForge     = "forge"
	SoftwareNeoForge  = "neoforge"
	SoftwareNanoLimbo = "nanolimbo"
	SoftwareUnknown   = "unknown"
)

// SoftwareFamily is the software a fork counts as in selectors and drift warnings: ASP is Paper with slime
// worlds, so "software: paper" picks ASP servers too.
func SoftwareFamily(software string) string {
	if software == SoftwareASP {
		return SoftwarePaper
	}
	return software
}

// IsProxySoftware reports whether software is a proxy.
func IsProxySoftware(software string) bool {
	switch software {
	case SoftwareVelocity, SoftwareBungeeCord, SoftwareWaterfall:
		return true
	}
	return false
}

// Detection confidence.
const (
	ConfidenceHigh   = "high"
	ConfidenceMedium = "medium"
	ConfidenceLow    = "low"
)

// Selector picks servers: the union of Servers and the members of Groups, filtered by Match when given. An empty
// selector (no servers, no groups) with a Match selects every member that matches.
type Selector struct {
	Servers []string `json:"servers,omitempty" yaml:"servers,omitempty"`
	Groups  []string `json:"groups,omitempty" yaml:"groups,omitempty"`
	Match   *Match   `json:"match,omitempty" yaml:"match,omitempty"`
}

// Match filters members. Every non-empty field must match; list fields match any of their values.
type Match struct {
	Software []string `json:"software,omitempty" yaml:"software,omitempty"`
	Role     []string `json:"role,omitempty" yaml:"role,omitempty"`
	// Node matches node names, nicknames or ids.
	Node []string `json:"node,omitempty" yaml:"node,omitempty"`
	// Name is a glob (path.Match) on the server name or proxy name, case-insensitive.
	Name string `json:"name,omitempty" yaml:"name,omitempty"`
	// Version matches the detected Minecraft (or proxy) version; any entry may match. See MatchVersion for the
	// syntax: "26.2" (26.2 and its patches), "1.21.x", "26.0+", ">=26.0", ">=1.21, <26".
	Version []string `json:"version,omitempty" yaml:"version,omitempty"`
}

// GroupSpec is the stored part of a group.
type GroupSpec struct {
	Servers []string          `json:"servers" yaml:"servers,omitempty"`
	Match   *Match            `json:"match,omitempty" yaml:"match,omitempty"`
	Vars    map[string]string `json:"vars,omitempty" yaml:"vars,omitempty"`
}

// PluginInfo describes a plugin or mod jar found on a server.
type PluginInfo struct {
	File string `json:"file"`
	// ID is the stable identity used to match a plugin across servers: the lowercased descriptor name (or mod id).
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	Platform    string   `json:"platform"`
	Authors     []string `json:"authors,omitempty"`
	Description string   `json:"description,omitempty"`
	Size        int64    `json:"size"`
	ModTime     int64    `json:"modTime"`
	// SHA256 is the hex sha256 of the jar.
	SHA256 string `json:"sha256,omitempty"`
	// Error is set when the jar could not be read; ID then falls back to the file name.
	Error string `json:"error,omitempty"`
}

// Detection is what the network found out about a server's software.
type Detection struct {
	Software string `json:"software"`
	Version  string `json:"version"`
	// Build is the software build when known (Paper build, Velocity build, Fabric loader, Forge version).
	Build string `json:"build,omitempty"`
	Jar   string `json:"jar"`
	// JarSHA256 is the hex sha256 of Jar, when it was read.
	JarSHA256  string       `json:"jarSha256,omitempty"`
	Confidence string       `json:"confidence"`
	Sources    []string     `json:"sources,omitempty"`
	Plugins    []PluginInfo `json:"plugins,omitempty"`
	Mods       []PluginInfo `json:"mods,omitempty"`
	DetectedAt time.Time    `json:"detectedAt"`
	Error      string       `json:"error,omitempty"`
}

// ProxyServerEntry is one entry of a proxy's server list.
type ProxyServerEntry struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	// ServerID is the Fugu server the address maps to, empty for external servers.
	ServerID    string   `json:"serverId,omitempty"`
	Try         bool     `json:"try"`
	TryIndex    int      `json:"tryIndex"`
	ForcedHosts []string `json:"forcedHosts,omitempty"`
	// Excluded is set when ServerID is a server excluded from the network screen.
	Excluded bool `json:"excluded,omitempty"`
}

// ProxyView is a proxy and its server list.
type ProxyView struct {
	ServerID string `json:"serverId"`
	Name     string `json:"name"`
	Software string `json:"software"`
	Version  string `json:"version"`
	// ProxyID is BeaconLabsVelocity's redis proxy-id (na, eu), if configured.
	ProxyID        string             `json:"proxyId,omitempty"`
	PublicHostname string             `json:"publicHostname,omitempty"`
	ForwardingMode string             `json:"forwardingMode,omitempty"`
	Servers        []ProxyServerEntry `json:"servers"`
	Try            []string           `json:"try"`
	BeaconLabs     *BeaconLabsInfo    `json:"beaconlabs,omitempty"`
	Running        bool               `json:"running"`
	Players        *int               `json:"players,omitempty"`
	Error          string             `json:"error,omitempty"`
}

// BeaconLabsInfo is what the network reads from BeaconLabsVelocity on a proxy.
type BeaconLabsInfo struct {
	Version     string `json:"version"`
	LobbyServer string `json:"lobbyServer,omitempty"`
	LimboServer string `json:"limboServer,omitempty"`
	// RuntimeRegister reports whether the plugin can register servers without a proxy restart (1.9.0+).
	RuntimeRegister bool `json:"runtimeRegister"`
	// GuardDefault is the server guard's default action (ALLOW or BLOCK).
	GuardDefault string `json:"guardDefault,omitempty"`
}

// MemberView is a server as the network screen shows it.
type MemberView struct {
	ServerID string `json:"serverId"`
	Name     string `json:"name"`
	Slug     string `json:"slug,omitempty"`
	NodeID   uint   `json:"nodeId"`
	NodeName string `json:"nodeName"`
	IP       string `json:"ip"`
	Port     int    `json:"port"`
	Type     string `json:"type"`

	Role      string `json:"role"`
	ProxyName string `json:"proxyName"`
	Software  string `json:"software"`
	Version   string `json:"version"`
	Jar       string `json:"jar"`
	// Confidence of the detected software/version.
	Confidence string   `json:"confidence"`
	Groups     []string `json:"groups"`
	Notes      string   `json:"notes,omitempty"`

	TemporaryUntil           *time.Time `json:"temporaryUntil,omitempty"`
	TeardownWhenEmptyMinutes int        `json:"teardownWhenEmptyMinutes,omitempty"`
	// Temporary is set for temporary servers: lifetime, empty timeout, empty counter and pause (temporary.go).
	Temporary        *TemporaryState `json:"temporary,omitempty"`
	CreatedByNetwork bool            `json:"createdByNetwork"`
	BlueprintID      *uint           `json:"blueprintId,omitempty"`
	// SpinUp are the blueprint inputs and variables the server was spun up with (to spin up another like it).
	SpinUp *SpinUpArgs `json:"spinUp,omitempty"`

	// OnProxies lists the proxies (server ids) that have this server in their server list.
	OnProxies   []string `json:"onProxies"`
	PluginCount int      `json:"pluginCount"`
	Access      string   `json:"access,omitempty"`

	Running    *bool `json:"running,omitempty"`
	Players    *int  `json:"players,omitempty"`
	MaxPlayers *int  `json:"maxPlayers,omitempty"`
}

// GroupView is a group with its resolved members.
type GroupView struct {
	Name        string            `json:"name"`
	Display     string            `json:"display"`
	Description string            `json:"description"`
	Color       string            `json:"color"`
	Servers     []string          `json:"servers"`
	Match       *Match            `json:"match,omitempty"`
	Vars        map[string]string `json:"vars,omitempty"`
	Members     []string          `json:"members"`
}

// Warning is something the overview points out.
type Warning struct {
	Kind     string   `json:"kind"`
	Message  string   `json:"message"`
	Servers  []string `json:"servers,omitempty"`
	Severity string   `json:"severity"`
}

// Overview is GET /api/network.
type Overview struct {
	Enabled   bool               `json:"enabled"`
	Proxies   []ProxyView        `json:"proxies"`
	Members   []MemberView       `json:"members"`
	Groups    []GroupView        `json:"groups"`
	Externals []ProxyServerEntry `json:"externals"`
	Warnings  []Warning          `json:"warnings"`
	Jobs      []JobView          `json:"jobs"`
	// DetectedAt is when the servers were last detected (the overview is served from a recent snapshot).
	DetectedAt *time.Time `json:"detectedAt,omitempty"`
	// Refreshing is true while a newer detection runs; ask again shortly for it.
	Refreshing bool `json:"refreshing,omitempty"`
}

// Change is one thing a plan step would change.
type Change struct {
	// Kind is file, jar, plugin, definition, proxy, access, server, command or power.
	Kind    string `json:"kind"`
	Path    string `json:"path,omitempty"`
	Summary string `json:"summary"`
	// Before and After are given for text changes up to a few hundred KB (else empty and Truncated set).
	Before    string `json:"before,omitempty"`
	After     string `json:"after,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// PlanStep is the part of a plan for one server (or a global step with an empty ServerID).
type PlanStep struct {
	ServerID string   `json:"serverId"`
	Name     string   `json:"name"`
	Changes  []Change `json:"changes"`
	Commands []string `json:"commands,omitempty"`
	Notes    []string `json:"notes,omitempty"`
	// Skip marks a step with nothing to do (already up to date).
	Skip bool `json:"skip,omitempty"`
	// Data is action-specific input the step needs at run time (not shown in the UI).
	Data map[string]any `json:"data,omitempty"`
}

// Plan is what an action would do. Hash identifies it; a job started with a plan hash is refused when a fresh
// plan differs.
type Plan struct {
	Action   string     `json:"action"`
	Hash     string     `json:"hash"`
	Steps    []PlanStep `json:"steps"`
	Warnings []string   `json:"warnings,omitempty"`
	// Sequential steps run one after another instead of in parallel.
	Sequential bool `json:"sequential,omitempty"`
}

// Job statuses.
const (
	StatusPending     = "pending"
	StatusRunning     = "running"
	StatusSuccess     = "success"
	StatusFailed      = "failed"
	StatusPartial     = "partial"
	StatusCancelled   = "cancelled"
	StatusInterrupted = "interrupted"
	StatusSkipped     = "skipped"
	StatusRolledBack  = "rolled-back"
)

// JobStepView is one step of a job.
type JobStepView struct {
	ID       uint   `json:"id"`
	ServerID string `json:"serverId"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	Message  string `json:"message"`
	Log      string `json:"log,omitempty"`
	CanUndo  bool   `json:"canUndo"`
	// RollbackAvailable is true while the step succeeded and can still be rolled back (not finalized).
	RollbackAvailable bool `json:"rollbackAvailable"`
	// RollbackFiles are the files kept for the rollback on the server (.fugu/previous/...), which finalize
	// deletes. Only in the job detail (GET /api/network/jobs/:id).
	RollbackFiles []string   `json:"rollbackFiles,omitempty"`
	StartedAt     *time.Time `json:"startedAt,omitempty"`
	FinishedAt    *time.Time `json:"finishedAt,omitempty"`
}

// JobView is a job as the API returns it.
type JobView struct {
	ID         uint       `json:"id"`
	Action     string     `json:"action"`
	Status     string     `json:"status"`
	Summary    string     `json:"summary"`
	CreatedBy  uint       `json:"createdBy"`
	CreatedAt  time.Time  `json:"createdAt"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	// FinalizedAt is when the job was confirmed ("looks good") and its rollback files deleted.
	FinalizedAt *time.Time `json:"finalizedAt,omitempty"`
	// RollbackAvailable is true while any step can still be rolled back.
	RollbackAvailable bool          `json:"rollbackAvailable"`
	Steps             []JobStepView `json:"steps,omitempty"`
	Total             int           `json:"total"`
	Done              int           `json:"done"`
	Failed            int           `json:"failed"`
}
