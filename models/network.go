package models

import "time"

// Fugu: tables of the Minecraft network screen (docs/features/network.md) and restic backups. All of them are
// created by the additive migration fugu-network-20261216-tables. Specs that evolve (blueprints, config sets,
// group selectors, job requests) are stored as JSON and typed in the network package.

// NetworkMember is what the network knows about a server beyond its definition. A row exists only once the user
// (or a network job) changed something; servers are otherwise discovered on the fly.
type NetworkMember struct {
	ServerID string `gorm:"column:server_id;primaryKey;size:20" json:"serverId"`
	// Role is proxy, backend, limbo or standalone; empty means detected.
	Role string `gorm:"column:role;not null;size:20;default:''" json:"role"`
	// ProxyName is the server's key in the proxies' server lists; empty means detected.
	ProxyName string `gorm:"column:proxy_name;not null;size:100;default:''" json:"proxyName"`
	// Software overrides the detected software type (paper, velocity, ...); empty means detected.
	Software string `gorm:"column:software;not null;size:30;default:''" json:"software"`
	Notes    string `gorm:"column:notes;not null;size:1000;default:''" json:"notes"`

	// TemporaryUntil is set for temporary servers: the network tears them down after this time.
	TemporaryUntil *time.Time `gorm:"column:temporary_until" json:"temporaryUntil,omitempty"`
	// TeardownWhenEmptyMinutes tears a temporary server down after it had no players for this long (0: off).
	TeardownWhenEmptyMinutes int `gorm:"column:teardown_when_empty_minutes;not null;default:0" json:"teardownWhenEmptyMinutes"`
	// BlueprintID is the blueprint the server was spun up from, if any.
	BlueprintID *uint `gorm:"column:blueprint_id" json:"blueprintId,omitempty"`
	// CreatedByNetwork marks servers the network created; only those are torn down automatically.
	CreatedByNetwork bool `gorm:"column:created_by_network;not null;default:false" json:"createdByNetwork"`

	// Excluded hides the server from the network screen: inventory, warnings, groups, selectors and actions
	// (added by fugu-network-20261216-member-excluded).
	Excluded bool `gorm:"column:excluded;not null;default:false" json:"excluded"`

	// TeardownPaused stops the automatic teardown of a temporary server while keeping its lifetime and empty
	// timeout, so it can be re-armed (added by fugu-network-20261217-temporary-finalize).
	TeardownPaused bool `gorm:"column:teardown_paused;not null;default:false" json:"teardownPaused"`
	// RawSpinUpArgs are the blueprint inputs and request variables the server was spun up with (JSON
	// {"inputs":{...},"variables":{...}}; added by fugu-network-20261216-member-spinup-args).
	RawSpinUpArgs string `gorm:"column:spin_up_args;not null;size:65536;default:''" json:"-"`

	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (NetworkMember) TableName() string { return "network_members" }

// NetworkMemberColumns are the fields added after the network tables were created, in order.
var NetworkMemberColumns = []string{"Excluded", "TeardownPaused"}

// NetworkMemberSpinUpColumns are the fields added by fugu-network-20261216-member-spinup-args.
var NetworkMemberSpinUpColumns = []string{"RawSpinUpArgs"}

// NetworkGroup is a named set of servers: explicit server ids and/or a dynamic match (JSON in Spec).
type NetworkGroup struct {
	ID          uint   `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	Name        string `gorm:"column:name;not null;size:100;uniqueIndex" json:"name"`
	Display     string `gorm:"column:display;not null;size:100;default:''" json:"display"`
	Description string `gorm:"column:description;not null;size:1000;default:''" json:"description"`
	Color       string `gorm:"column:color;not null;size:20;default:''" json:"color"`
	RawSpec     string `gorm:"column:spec;not null;size:65536" json:"-"`

	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (NetworkGroup) TableName() string { return "network_groups" }

// NetworkBlueprint is a recipe for new servers (JSON in Spec); its files are NetworkBlueprintFile rows.
type NetworkBlueprint struct {
	ID          uint   `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	Name        string `gorm:"column:name;not null;size:100;uniqueIndex" json:"name"`
	Display     string `gorm:"column:display;not null;size:100;default:''" json:"display"`
	Description string `gorm:"column:description;not null;size:1000;default:''" json:"description"`
	RawSpec     string `gorm:"column:spec;not null;size:65536" json:"-"`

	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (NetworkBlueprint) TableName() string { return "network_blueprints" }

// NetworkBlueprintFile is a file a blueprint writes into new servers. Template files are rendered with the
// server's variables first.
type NetworkBlueprintFile struct {
	ID          uint   `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	BlueprintID uint   `gorm:"column:blueprint_id;not null;index" json:"blueprintId"`
	Path        string `gorm:"column:path;not null;size:500" json:"path"`
	Content     []byte `gorm:"column:content;size:4194304" json:"-"`
	Template    bool   `gorm:"column:template;not null;default:false" json:"template"`

	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (NetworkBlueprintFile) TableName() string { return "network_blueprint_files" }

// NetworkConfigSet is a set of files (templates or key patches) applied across servers (JSON in Spec).
type NetworkConfigSet struct {
	ID          uint   `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	Name        string `gorm:"column:name;not null;size:100;uniqueIndex" json:"name"`
	Description string `gorm:"column:description;not null;size:1000;default:''" json:"description"`
	RawSpec     string `gorm:"column:spec;not null;size:65536" json:"-"`

	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (NetworkConfigSet) TableName() string { return "network_config_sets" }

// NetworkJob is one long-running network action over several servers.
type NetworkJob struct {
	ID         uint       `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	Action     string     `gorm:"column:action;not null;size:40;index" json:"action"`
	Status     string     `gorm:"column:status;not null;size:20;index" json:"status"`
	Summary    string     `gorm:"column:summary;not null;size:1000;default:''" json:"summary"`
	RawRequest string     `gorm:"column:request;not null;size:65536" json:"-"`
	CreatedBy  uint       `gorm:"column:created_by;not null;default:0" json:"createdBy"`
	CreatedAt  time.Time  `json:"createdAt"`
	StartedAt  *time.Time `gorm:"column:started_at" json:"startedAt,omitempty"`
	FinishedAt *time.Time `gorm:"column:finished_at" json:"finishedAt,omitempty"`
	// FinalizedAt is when the job was confirmed and its rollback files deleted; rollback is no longer offered
	// (added by fugu-network-20261217-temporary-finalize).
	FinalizedAt *time.Time `gorm:"column:finalized_at" json:"finalizedAt,omitempty"`
}

func (NetworkJob) TableName() string { return "network_jobs" }

// NetworkJobColumns are the fields added after the network tables were created, in order.
var NetworkJobColumns = []string{"FinalizedAt"}

// NetworkJobStep is the part of a job that works on one server (or one proxy).
type NetworkJobStep struct {
	ID       uint   `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	JobID    uint   `gorm:"column:job_id;not null;index" json:"jobId"`
	ServerID string `gorm:"column:server_id;not null;size:20;default:''" json:"serverId"`
	Name     string `gorm:"column:name;not null;size:200;default:''" json:"name"`
	Status   string `gorm:"column:status;not null;size:20" json:"status"`
	Message  string `gorm:"column:message;not null;size:2000;default:''" json:"message"`
	Log      string `gorm:"column:log;not null;size:65536;default:''" json:"log"`
	// RawUndo records what the step replaced (JSON), so the step can be rolled back.
	RawUndo    string     `gorm:"column:undo;not null;size:65536;default:''" json:"-"`
	StartedAt  *time.Time `gorm:"column:started_at" json:"startedAt,omitempty"`
	FinishedAt *time.Time `gorm:"column:finished_at" json:"finishedAt,omitempty"`
}

func (NetworkJobStep) TableName() string { return "network_job_steps" }

// NetworkPluginCache caches the parsed descriptor of a plugin or mod jar on a server, keyed by file, size and
// modification time, so jars are read once.
type NetworkPluginCache struct {
	ServerID      string    `gorm:"column:server_id;primaryKey;size:20" json:"serverId"`
	File          string    `gorm:"column:file;primaryKey;size:500" json:"file"`
	Size          int64     `gorm:"column:size;not null" json:"size"`
	ModTime       int64     `gorm:"column:mod_time;not null" json:"modTime"`
	RawDescriptor string    `gorm:"column:descriptor;not null;size:65536" json:"-"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

func (NetworkPluginCache) TableName() string { return "network_plugin_cache" }

// NetworkArtifact is a jar in the panel's artifact cache (downloaded from a catalog or uploaded).
type NetworkArtifact struct {
	SHA256        string    `gorm:"column:sha256;primaryKey;size:64" json:"sha256"`
	Kind          string    `gorm:"column:kind;not null;size:20" json:"kind"`
	Name          string    `gorm:"column:name;not null;size:200;default:''" json:"name"`
	Version       string    `gorm:"column:version;not null;size:100;default:''" json:"version"`
	Source        string    `gorm:"column:source;not null;size:40;default:''" json:"source"`
	SourceRef     string    `gorm:"column:source_ref;not null;size:1000;default:''" json:"sourceRef"`
	FileName      string    `gorm:"column:file_name;not null;size:255;default:''" json:"fileName"`
	Size          int64     `gorm:"column:size;not null;default:0" json:"size"`
	RawDescriptor string    `gorm:"column:descriptor;not null;size:65536;default:''" json:"-"`
	CreatedAt     time.Time `json:"createdAt"`
	LastUsedAt    time.Time `gorm:"column:last_used_at" json:"lastUsedAt"`
}

func (NetworkArtifact) TableName() string { return "network_artifacts" }

// NetworkSecret is a named secret for config templates ({{ secret "name" }}), stored encrypted.
type NetworkSecret struct {
	Name           string    `gorm:"column:name;primaryKey;size:100" json:"name"`
	EncryptedValue string    `gorm:"column:value;not null;size:65536" json:"-"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

func (NetworkSecret) TableName() string { return "network_secrets" }

// ResticProfile is a restic backup run by one node's daemon. Secrets are stored encrypted.
type ResticProfile struct {
	ID                    uint   `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	Name                  string `gorm:"column:name;not null;size:100" json:"name"`
	NodeID                uint   `gorm:"column:node_id;not null;default:0;index" json:"nodeId"`
	Repository            string `gorm:"column:repository;not null;size:1000" json:"repository"`
	EncryptedPassword     string `gorm:"column:password;not null;size:4096;default:''" json:"-"`
	EncryptedEnv          string `gorm:"column:env;not null;size:65536;default:''" json:"-"`
	EncryptedRcloneConfig string `gorm:"column:rclone_config;not null;size:65536;default:''" json:"-"`
	RawPaths              string `gorm:"column:paths;not null;size:65536;default:'[]'" json:"-"`
	RawExcludes           string `gorm:"column:excludes;not null;size:65536;default:'[]'" json:"-"`
	RawTags               string `gorm:"column:tags;not null;size:4096;default:'[]'" json:"-"`
	Host                  string `gorm:"column:host;not null;size:200;default:''" json:"host"`

	// Fugu 0.2 columns added by fugu-restic-20261216-profile-columns.

	// RawAllowedRoots are folders outside the node's servers folder that paths may be in (JSON list).
	RawAllowedRoots string `gorm:"column:allowed_roots;not null;size:65536;default:'[]'" json:"-"`
	// RawFlags are extra restic backup flags from an allowlist (JSON list).
	RawFlags string `gorm:"column:flags;not null;size:1024;default:'[]'" json:"-"`
	// Schedule is a cron expression (5 fields or @daily); empty means manual runs only.
	Schedule  string     `gorm:"column:schedule;not null;size:128;default:''" json:"schedule"`
	Timezone  string     `gorm:"column:timezone;not null;size:64;default:''" json:"timezone"`
	NextRunAt *time.Time `gorm:"column:next_run_at" json:"nextRunAt,omitempty"`
	// Keep* are restic forget's retention (all 0: no forget/prune).
	KeepLast    int `gorm:"column:keep_last;not null;default:0" json:"keepLast"`
	KeepDaily   int `gorm:"column:keep_daily;not null;default:0" json:"keepDaily"`
	KeepWeekly  int `gorm:"column:keep_weekly;not null;default:0" json:"keepWeekly"`
	KeepMonthly int `gorm:"column:keep_monthly;not null;default:0" json:"keepMonthly"`
	// InitRepo runs restic init when the repository does not exist yet.
	InitRepo bool `gorm:"column:init_repo;not null;default:false" json:"initRepo"`

	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (ResticProfile) TableName() string { return "restic_profiles" }

// ResticProfileColumns are the fields added after the restic tables were created, in order.
var ResticProfileColumns = []string{"RawAllowedRoots", "RawFlags", "Schedule", "Timezone", "NextRunAt", "KeepLast",
	"KeepDaily", "KeepWeekly", "KeepMonthly", "InitRepo"}

// ResticRun is one restic run of a profile, as last reported by the node.
type ResticRun struct {
	ID          uint       `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	ProfileID   uint       `gorm:"column:profile_id;not null;index" json:"profileId"`
	NodeID      uint       `gorm:"column:node_id;not null;default:0" json:"nodeId"`
	DaemonRunID string     `gorm:"column:daemon_run_id;not null;size:64;default:''" json:"daemonRunId"`
	Status      string     `gorm:"column:status;not null;size:20" json:"status"`
	RawSummary  string     `gorm:"column:summary;not null;size:65536;default:''" json:"-"`
	Error       string     `gorm:"column:error;not null;size:2000;default:''" json:"error"`
	CreatedBy   uint       `gorm:"column:created_by;not null;default:0" json:"createdBy"`
	StartedAt   time.Time  `gorm:"column:started_at" json:"startedAt"`
	FinishedAt  *time.Time `gorm:"column:finished_at" json:"finishedAt,omitempty"`

	// Fugu 0.2 columns added by fugu-restic-20261216-profile-columns.

	// Trigger is manual, schedule or job.
	Trigger    string `gorm:"column:run_trigger;not null;size:20;default:''" json:"trigger"`
	SnapshotID string `gorm:"column:snapshot_id;not null;size:64;default:''" json:"snapshotId"`
	BytesAdded int64  `gorm:"column:bytes_added;not null;default:0" json:"bytesAdded"`
	DurationMs int64  `gorm:"column:duration_ms;not null;default:0" json:"durationMs"`
	Log        string `gorm:"column:log;not null;size:65536;default:''" json:"-"`
	// NetworkJobID is the network job that started the run (action restic-backup).
	NetworkJobID *uint `gorm:"column:network_job_id" json:"networkJobId,omitempty"`
}

func (ResticRun) TableName() string { return "restic_runs" }

// ResticRunColumns are the fields added after the restic tables were created, in order.
var ResticRunColumns = []string{"Trigger", "SnapshotID", "BytesAdded", "DurationMs", "Log", "NetworkJobID"}

// NetworkModels returns the tables of the network screen and restic backups, in creation order.
func NetworkModels() []interface{} {
	return []interface{}{
		&NetworkMember{},
		&NetworkGroup{},
		&NetworkBlueprint{},
		&NetworkBlueprintFile{},
		&NetworkConfigSet{},
		&NetworkJob{},
		&NetworkJobStep{},
		&NetworkPluginCache{},
		&NetworkArtifact{},
		&NetworkSecret{},
		&ResticProfile{},
		&ResticRun{},
	}
}

// NetworkNodeAddress is an extra address (host name or IP, no port) a node is reached at from other nodes, such
// as a WireGuard or LAN address. The network screen maps proxy entries with it and writes it into the server
// lists of proxies on other nodes. Created by the migration fugu-network-20261216-node-addresses.
type NetworkNodeAddress struct {
	ID uint `gorm:"column:id;primaryKey;autoIncrement" json:"-"`
	// NodeID is the node's id (0 for the panel's local node).
	NodeID  uint   `gorm:"column:node_id;not null;default:0;uniqueIndex:idx_network_node_address" json:"nodeId"`
	Address string `gorm:"column:address;not null;size:255;uniqueIndex:idx_network_node_address" json:"address"`
	// Position keeps the order the user gave; the first address is preferred for new proxy entries.
	Position int `gorm:"column:position;not null;default:0" json:"position"`
}

func (NetworkNodeAddress) TableName() string { return "network_node_addresses" }

// NetworkPluginMapping remembers which catalog project an installed plugin comes from, per platform, so plugin
// resolution and "update" requests need no catalog choice the next time. Platform "" applies to every platform
// without its own row. Created by the migration fugu-network-20261216-plugin-mappings.
type NetworkPluginMapping struct {
	// Plugin is the lowercased descriptor id of the installed plugin (as in the plugin matrix).
	Plugin string `gorm:"column:plugin;primaryKey;size:200" json:"plugin"`
	// Platform is a plugin platform key (paper, velocity, bungeecord, fabric, ...) or "" for all.
	Platform string `gorm:"column:platform;primaryKey;size:30;default:''" json:"platform"`
	// Source is modrinth, hangar or github; ProjectID the project id, slug or owner/repo.
	Source    string `gorm:"column:source;not null;size:20" json:"source"`
	ProjectID string `gorm:"column:project_id;not null;size:200" json:"id"`
	// Asset is a GitHub asset regular expression.
	Asset      string `gorm:"column:asset;not null;size:500;default:''" json:"asset,omitempty"`
	Prerelease bool   `gorm:"column:prerelease;not null;default:false" json:"prerelease,omitempty"`
	CreatedBy  uint   `gorm:"column:created_by;not null;default:0" json:"createdBy"`

	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (NetworkPluginMapping) TableName() string { return "network_plugin_mappings" }
