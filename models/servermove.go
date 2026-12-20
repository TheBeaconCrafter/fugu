package models

import (
	"time"
)

// Fugu: moving a server to another node (docs/features/server-move.md).

const (
	// ServerMoveKindMove copies a server to another node and switches the panel over to it.
	ServerMoveKindMove = "move"
	// ServerMoveKindRollback switches back to the copy an earlier move left on its old node.
	ServerMoveKindRollback = "rollback"

	ServerMoveStatusRunning = "running"
	ServerMoveStatusSuccess = "success"
	ServerMoveStatusFailed  = "failed"

	// What a move left on its source node.
	//
	// ServerMoveSourceNone: nothing (failed moves restore the source as it was).
	ServerMoveSourceNone = ""
	// ServerMoveSourceParked: the old copy is kept stopped, with autostart and scheduled tasks off, next to
	// the archive the move was made from. It can become the live server again (rollback).
	ServerMoveSourceParked = "parked"
	// ServerMoveSourceStale: the old copy could not be parked (its node was unreachable during a rollback);
	// it is parked as soon as the node answers again.
	ServerMoveSourceStale = "stale"
	// ServerMoveSourceRestored: a rollback made the old copy the live server again.
	ServerMoveSourceRestored = "restored"
	// ServerMoveSourceReplaced: a later move onto that node replaced the old copy with current data.
	ServerMoveSourceReplaced = "replaced"
	// ServerMoveSourceRemoved: the old copy and its archive were removed.
	ServerMoveSourceRemoved = "removed"
)

// ServerMove is one move (or rollback) of a server between nodes, kept as history.
type ServerMove struct {
	ID         uint   `gorm:"column:id;primaryKey;autoIncrement"`
	Kind       string `gorm:"column:kind;size:16;not null;default:'move'"`
	ServerID   string `gorm:"column:server_id;size:64;not null;index"`
	ServerName string `gorm:"column:server_name;size:100;not null;default:''"`
	UserID     *uint  `gorm:"column:user_id"`

	SourceNodeID   uint   `gorm:"column:source_node_id;not null;default:0"`
	SourceNodeName string `gorm:"column:source_node_name;size:100;not null;default:''"`
	TargetNodeID   uint   `gorm:"column:target_node_id;not null;default:0"`
	TargetNodeName string `gorm:"column:target_node_name;size:100;not null;default:''"`

	Status   string `gorm:"column:status;size:16;not null;index"`
	Step     string `gorm:"column:step;size:32;not null;default:''"`
	Error    string `gorm:"column:error;type:text"`
	Warnings string `gorm:"column:warnings;type:text"`
	Log      string `gorm:"column:log;type:text"`

	// Options: StartAfter starts the server on the new node, CopyBackups copies the server's backups.
	StartAfter  bool `gorm:"column:start_after;not null;default:false"`
	CopyBackups bool `gorm:"column:copy_backups;not null;default:true"`
	WasRunning  bool `gorm:"column:was_running;not null;default:false"`

	// ArchiveName is the archive of the server made on the source node (kept there with the old copy).
	ArchiveName   string `gorm:"column:archive_name;size:255;not null;default:''"`
	ArchiveSize   int64  `gorm:"column:archive_size;not null;default:0"`
	ArchiveSha256 string `gorm:"column:archive_sha256;size:64;not null;default:''"`
	// BytesSent is how much of the archive reached the new node.
	BytesSent     int64 `gorm:"column:bytes_sent;not null;default:0"`
	BackupsTotal  int   `gorm:"column:backups_total;not null;default:0"`
	BackupsCopied int   `gorm:"column:backups_copied;not null;default:0"`

	// SourceIP and TargetIP are the server's panel IP before and after (equal unless it was a node host).
	SourceIP string `gorm:"column:source_ip;size:255;not null;default:''"`
	TargetIP string `gorm:"column:target_ip;size:255;not null;default:''"`

	// Flags and Scheduler are the server's flags (autostart, restart) and scheduled tasks as JSON, taken
	// before the copy on the source node was parked; they are given back to the copy that becomes live.
	Flags     string `gorm:"column:flags;type:text"`
	Scheduler string `gorm:"column:scheduler;type:text"`
	// Progress is what the move changed so far (JSON), to undo it after a failure or a panel restart.
	Progress string `gorm:"column:progress;type:text"`

	// SourceState is what is left on the source node (ServerMoveSource*).
	SourceState string `gorm:"column:source_state;size:16;not null;default:'';index"`
	// SwitchedAt is when the panel switched the server to the target node: the move took effect.
	SwitchedAt *time.Time `gorm:"column:switched_at"`
	// ReversesID is the move a rollback undid; ReversedByID the rollback that undid this move.
	ReversesID   *uint `gorm:"column:reverses_id"`
	ReversedByID *uint `gorm:"column:reversed_by_id"`

	StartedAt  time.Time  `gorm:"column:started_at;not null"`
	FinishedAt *time.Time `gorm:"column:finished_at"`
}

func (*ServerMove) TableName() string {
	return "fugu_server_moves"
}

// AddWarning appends a warning message.
func (m *ServerMove) AddWarning(msg string) {
	if m.Warnings == "" {
		m.Warnings = msg
	} else {
		m.Warnings += "\n" + msg
	}
}

// ServerMoveView is the API shape of a move. The Can* fields say what the panel would allow now.
type ServerMoveView struct {
	ID             uint       `json:"id"`
	Kind           string     `json:"kind"`
	ServerID       string     `json:"serverId"`
	ServerName     string     `json:"serverName"`
	UserID         *uint      `json:"userId,omitempty"`
	SourceNodeID   uint       `json:"sourceNodeId"`
	SourceNodeName string     `json:"sourceNodeName"`
	TargetNodeID   uint       `json:"targetNodeId"`
	TargetNodeName string     `json:"targetNodeName"`
	Status         string     `json:"status"`
	Step           string     `json:"step"`
	Error          string     `json:"error,omitempty"`
	Warnings       []string   `json:"warnings"`
	Log            []string   `json:"log"`
	StartAfter     bool       `json:"startAfter"`
	CopyBackups    bool       `json:"copyBackups"`
	WasRunning     bool       `json:"wasRunning"`
	ArchiveName    string     `json:"archiveName,omitempty"`
	ArchiveSize    int64      `json:"archiveSize"`
	ArchiveSha256  string     `json:"archiveSha256,omitempty"`
	BytesSent      int64      `json:"bytesSent"`
	BackupsTotal   int        `json:"backupsTotal"`
	BackupsCopied  int        `json:"backupsCopied"`
	SourceIP       string     `json:"sourceIp,omitempty"`
	TargetIP       string     `json:"targetIp,omitempty"`
	SourceState    string     `json:"sourceState"`
	SwitchedAt     *time.Time `json:"switchedAt,omitempty"`
	ReversesID     *uint      `json:"reversesId,omitempty"`
	ReversedByID   *uint      `json:"reversedById,omitempty"`
	StartedAt      time.Time  `json:"startedAt"`
	FinishedAt     *time.Time `json:"finishedAt,omitempty"`
	DurationMs     int64      `json:"durationMs"`

	// CanRollback: the server can switch back to the copy on the source node.
	CanRollback bool `json:"canRollback"`
	// CanCleanup: the copy on the source node can be removed.
	CanCleanup bool `json:"canCleanup"`
} //@name FuguServerMove
