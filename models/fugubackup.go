package models

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
)

// Fugu: scheduled backups. These tables are new (fugu_* prefix) and created by the
// "fugu-backups-20261215-tables" migration; upstream tables are untouched.

const (
	BackupPolicyScopeServer = "server"
	BackupPolicyScopePanel  = "panel"

	BackupJobKindServerBackup  = "server-backup"
	BackupJobKindServerRestore = "server-restore"
	BackupJobKindPanelBackup   = "panel-backup"

	BackupJobTriggerManual   = "manual"
	BackupJobTriggerSchedule = "schedule"

	BackupJobStatusRunning = "running"
	BackupJobStatusSuccess = "success"
	BackupJobStatusFailed  = "failed"
)

// BackupTarget is a place archives are uploaded to (see backup/target).
type BackupTarget struct {
	ID   uint   `gorm:"column:id;primaryKey;autoIncrement"`
	Name string `gorm:"column:name;size:100;not null"`
	Type string `gorm:"column:type;size:32;not null"`
	// Config is the normalized, non-secret JSON config of the target type.
	Config string `gorm:"column:config;type:text;not null"`
	// Secret is the encrypted secret (e.g. the WebDAV password), never returned by the API.
	Secret string `gorm:"column:secret;type:text"`
	// VerifyChecksum downloads every upload again and compares its sha256.
	VerifyChecksum bool `gorm:"column:verify_checksum;not null;default:false"`

	CreatedAt time.Time
	UpdatedAt time.Time
}

func (*BackupTarget) TableName() string {
	return "fugu_backup_targets"
}

// BackupPolicy is the backup schedule and retention of one server, or of the panel itself.
type BackupPolicy struct {
	ID       uint   `gorm:"column:id;primaryKey;autoIncrement"`
	Scope    string `gorm:"column:scope;size:16;not null;uniqueIndex:idx_fugu_backup_policies_scope"`
	ServerID string `gorm:"column:server_id;size:64;not null;default:'';uniqueIndex:idx_fugu_backup_policies_scope"`

	Enabled bool `gorm:"column:enabled;not null;default:false"`
	// Schedule is a cron expression (5 fields or a descriptor like @daily); IntervalMinutes is
	// used instead when Schedule is empty.
	Schedule        string `gorm:"column:schedule;size:128;not null;default:''"`
	IntervalMinutes int    `gorm:"column:interval_minutes;not null;default:0"`
	Timezone        string `gorm:"column:timezone;size:64;not null;default:''"`

	KeepLast   int `gorm:"column:keep_last;not null;default:0"`
	MaxAgeDays int `gorm:"column:max_age_days;not null;default:0"`

	PreCommand          string `gorm:"column:pre_command;size:1024;not null;default:''"`
	PostCommand         string `gorm:"column:post_command;size:1024;not null;default:''"`
	CommandDelaySeconds int    `gorm:"column:command_delay_seconds;not null;default:0"`
	StopServer          bool   `gorm:"column:stop_server;not null;default:false"`
	Format              string `gorm:"column:format;size:16;not null;default:''"`

	TargetID *uint `gorm:"column:target_id"`
	// KeepLocal has no column default on purpose: gorm would replace an explicit false with it.
	KeepLocal bool `gorm:"column:keep_local;not null"`

	LastRunAt *time.Time `gorm:"column:last_run_at"`
	NextRunAt *time.Time `gorm:"column:next_run_at;index"`

	CreatedAt time.Time
	UpdatedAt time.Time
}

func (*BackupPolicy) TableName() string {
	return "fugu_backup_policies"
}

// BackupJob is one run of a backup or restore, kept as history.
type BackupJob struct {
	ID       uint   `gorm:"column:id;primaryKey;autoIncrement"`
	Kind     string `gorm:"column:kind;size:32;not null;index"`
	Trigger  string `gorm:"column:trigger_type;size:16;not null"`
	ServerID string `gorm:"column:server_id;size:64;not null;default:'';index"`
	PolicyID *uint  `gorm:"column:policy_id"`
	UserID   *uint  `gorm:"column:user_id"`

	TargetID   *uint  `gorm:"column:target_id"`
	TargetName string `gorm:"column:target_name;size:100;not null;default:''"`
	TargetType string `gorm:"column:target_type;size:32;not null;default:''"`

	Status   string `gorm:"column:status;size:16;not null;index"`
	Error    string `gorm:"column:error;type:text"`
	Warnings string `gorm:"column:warnings;type:text"`

	// FileName is the archive name on the daemon, LocalBackupID the matching upstream backups row.
	FileName      string `gorm:"column:file_name;size:255;not null;default:''"`
	LocalBackupID *uint  `gorm:"column:local_backup_id"`
	// RemoteKey is the object key on the target; Pruned is set once retention deleted it.
	RemoteKey string `gorm:"column:remote_key;size:512;not null;default:''"`
	Pruned    bool   `gorm:"column:pruned;not null;default:false"`
	Size      int64  `gorm:"column:size;not null;default:0"`
	Sha256    string `gorm:"column:sha256;size:64;not null;default:''"`
	Verified  bool   `gorm:"column:verified;not null;default:false"`
	// SourceJobID is the backup job a restore job restored.
	SourceJobID *uint `gorm:"column:source_job_id"`

	StartedAt  time.Time  `gorm:"column:started_at;not null"`
	FinishedAt *time.Time `gorm:"column:finished_at"`
	DurationMs int64      `gorm:"column:duration_ms;not null;default:0"`
}

func (*BackupJob) TableName() string {
	return "fugu_backup_jobs"
}

// AddWarning appends a warning message.
func (j *BackupJob) AddWarning(msg string) {
	if j.Warnings == "" {
		j.Warnings = msg
	} else {
		j.Warnings += "\n" + msg
	}
}

// BackupTargetView is the API shape of a target. Secrets are never included, only HasPassword.
type BackupTargetView struct {
	ID             uint            `json:"id"`
	Name           string          `json:"name"`
	Type           string          `json:"type"`
	Config         json.RawMessage `json:"config" swaggertype:"object"`
	HasPassword    bool            `json:"hasPassword"`
	VerifyChecksum bool            `json:"verifyChecksum"`
	CreatedAt      time.Time       `json:"createdAt"`
	UpdatedAt      time.Time       `json:"updatedAt"`
} //@name FuguBackupTarget

// BackupTargetSummary is the target shape shown to server users choosing a target.
type BackupTargetSummary struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
} //@name FuguBackupTargetSummary

// BackupTargetRequest creates or updates a target. Password is write-only: omit it (or send
// null) to keep the stored one, send "" to clear it.
type BackupTargetRequest struct {
	Name           string          `json:"name"`
	Type           string          `json:"type"`
	Config         json.RawMessage `json:"config" swaggertype:"object"`
	Password       *string         `json:"password,omitempty"`
	VerifyChecksum *bool           `json:"verifyChecksum,omitempty"`
} //@name FuguBackupTargetRequest

func FromBackupTarget(t *BackupTarget) *BackupTargetView {
	cfg := json.RawMessage(t.Config)
	if len(cfg) == 0 || !json.Valid(cfg) {
		cfg = json.RawMessage("{}")
	}
	return &BackupTargetView{
		ID:             t.ID,
		Name:           t.Name,
		Type:           t.Type,
		Config:         cfg,
		HasPassword:    t.Secret != "",
		VerifyChecksum: t.VerifyChecksum,
		CreatedAt:      t.CreatedAt,
		UpdatedAt:      t.UpdatedAt,
	}
}

// BackupPolicyView is the API shape of a policy (also used as request body).
type BackupPolicyView struct {
	Scope               string     `json:"scope"`
	ServerID            string     `json:"serverId,omitempty"`
	Enabled             bool       `json:"enabled"`
	Schedule            string     `json:"schedule"`
	IntervalMinutes     int        `json:"intervalMinutes"`
	Timezone            string     `json:"timezone"`
	KeepLast            int        `json:"keepLast"`
	MaxAgeDays          int        `json:"maxAgeDays"`
	PreCommand          string     `json:"preCommand"`
	PostCommand         string     `json:"postCommand"`
	CommandDelaySeconds int        `json:"commandDelaySeconds"`
	StopServer          bool       `json:"stopServer"`
	Format              string     `json:"format"`
	TargetID            *uint      `json:"targetId"`
	KeepLocal           bool       `json:"keepLocal"`
	LastRunAt           *time.Time `json:"lastRunAt"`
	NextRunAt           *time.Time `json:"nextRunAt"`
} //@name FuguBackupPolicy

func FromBackupPolicy(p *BackupPolicy) *BackupPolicyView {
	return &BackupPolicyView{
		Scope:               p.Scope,
		ServerID:            p.ServerID,
		Enabled:             p.Enabled,
		Schedule:            p.Schedule,
		IntervalMinutes:     p.IntervalMinutes,
		Timezone:            p.Timezone,
		KeepLast:            p.KeepLast,
		MaxAgeDays:          p.MaxAgeDays,
		PreCommand:          p.PreCommand,
		PostCommand:         p.PostCommand,
		CommandDelaySeconds: p.CommandDelaySeconds,
		StopServer:          p.StopServer,
		Format:              p.Format,
		TargetID:            p.TargetID,
		KeepLocal:           p.KeepLocal,
		LastRunAt:           p.LastRunAt,
		NextRunAt:           p.NextRunAt,
	}
}

// BackupJobView is the API shape of a job.
type BackupJobView struct {
	ID            uint       `json:"id"`
	Kind          string     `json:"kind"`
	Trigger       string     `json:"trigger"`
	ServerID      string     `json:"serverId,omitempty"`
	Status        string     `json:"status"`
	Error         string     `json:"error,omitempty"`
	Warnings      []string   `json:"warnings"`
	TargetID      *uint      `json:"targetId"`
	TargetName    string     `json:"targetName"`
	TargetType    string     `json:"targetType"`
	FileName      string     `json:"fileName"`
	LocalBackupID *uint      `json:"localBackupId"`
	RemoteKey     string     `json:"remoteKey"`
	Pruned        bool       `json:"pruned"`
	Size          int64      `json:"size"`
	Sha256        string     `json:"sha256"`
	Verified      bool       `json:"verified"`
	SourceJobID   *uint      `json:"sourceJobId"`
	UserID        *uint      `json:"userId"`
	StartedAt     time.Time  `json:"startedAt"`
	FinishedAt    *time.Time `json:"finishedAt"`
	DurationMs    int64      `json:"durationMs"`
	// Restorable / Downloadable tell the UI which actions make sense for this job.
	Restorable   bool `json:"restorable"`
	Downloadable bool `json:"downloadable"`
} //@name FuguBackupJob

func FromBackupJob(j *BackupJob) *BackupJobView {
	warnings := []string{}
	if j.Warnings != "" {
		warnings = strings.Split(j.Warnings, "\n")
	}
	hasArtifact := j.Status == BackupJobStatusSuccess && (j.LocalBackupID != nil || (j.RemoteKey != "" && !j.Pruned))
	return &BackupJobView{
		ID:            j.ID,
		Kind:          j.Kind,
		Trigger:       j.Trigger,
		ServerID:      j.ServerID,
		Status:        j.Status,
		Error:         j.Error,
		Warnings:      warnings,
		TargetID:      j.TargetID,
		TargetName:    j.TargetName,
		TargetType:    j.TargetType,
		FileName:      j.FileName,
		LocalBackupID: j.LocalBackupID,
		RemoteKey:     j.RemoteKey,
		Pruned:        j.Pruned,
		Size:          j.Size,
		Sha256:        j.Sha256,
		Verified:      j.Verified,
		SourceJobID:   j.SourceJobID,
		UserID:        j.UserID,
		StartedAt:     j.StartedAt,
		FinishedAt:    j.FinishedAt,
		DurationMs:    j.DurationMs,
		Restorable:    j.Kind == BackupJobKindServerBackup && hasArtifact,
		Downloadable:  j.Kind == BackupJobKindPanelBackup && j.Status == BackupJobStatusSuccess && j.RemoteKey != "" && !j.Pruned,
	}
}

// BackupJobList is a page of jobs.
type BackupJobList struct {
	Jobs   []*BackupJobView    `json:"jobs"`
	Paging *pufferpanel.Paging `json:"paging"`
} //@name FuguBackupJobList
