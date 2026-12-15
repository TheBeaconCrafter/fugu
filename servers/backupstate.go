package servers

import (
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Fugu: daemon-side bookkeeping for server backups and restores, so the panel can tell when an
// asynchronous backup or restore has finished (GET /daemon/server/:id/backup/status). Upstream
// daemons do not have this; the panel falls back to polling the archive size there.

const (
	BackupStateRunning = "running"
	BackupStateDone    = "done"
	BackupStateFailed  = "failed"
	BackupStateMissing = "missing"

	BackupOpBackup  = "backup"
	BackupOpRestore = "restore"
)

// DefaultBackupFormat is the archive format upstream daemons always use.
const DefaultBackupFormat = "tar.gz"

// BackupFormats lists the archive formats a Fugu daemon can write (archiver picks the
// format from the file extension).
var BackupFormats = []string{"tar.gz", "tar.zst", "tar.xz", "tar.bz2", "zip", "tar"}

// ErrInvalidBackupFormat is returned for an unknown archive format.
var ErrInvalidBackupFormat = errors.New("invalid backup format")

// ErrInvalidBackupFileName is returned for backup file names that are not a plain file name.
var ErrInvalidBackupFileName = errors.New("invalid backup file name")

var backupFileNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,200}$`)

// ValidBackupFormat reports whether format is one of BackupFormats.
func ValidBackupFormat(format string) bool {
	for _, v := range BackupFormats {
		if v == format {
			return true
		}
	}
	return false
}

// ValidateBackupFileName accepts plain archive file names only: no path separators, no "..",
// and an extension from BackupFormats.
func ValidateBackupFileName(name string) error {
	if !backupFileNamePattern.MatchString(name) || strings.Contains(name, "..") {
		return ErrInvalidBackupFileName
	}
	for _, v := range BackupFormats {
		if strings.HasSuffix(name, "."+v) {
			return nil
		}
	}
	return ErrInvalidBackupFileName
}

// BackupState is what the status endpoint reports for one backup or restore.
type BackupState struct {
	Operation  string     `json:"operation"`
	FileName   string     `json:"fileName"`
	State      string     `json:"state"`
	Size       int64      `json:"size"`
	Sha256     string     `json:"sha256,omitempty"`
	Error      string     `json:"error,omitempty"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
} //@name FuguBackupState

type backupStateRegistry struct {
	mu      sync.Mutex
	entries map[string]*BackupState
	now     func() time.Time
}

// backupStateRetention is how long finished entries are kept in memory.
const backupStateRetention = 24 * time.Hour

var backupStates = &backupStateRegistry{entries: map[string]*BackupState{}, now: time.Now}

func backupStateKey(serverId, op, fileName string) string {
	return serverId + "\x00" + op + "\x00" + fileName
}

func (r *backupStateRegistry) start(serverId, op, fileName string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.prune()
	now := r.now()
	r.entries[backupStateKey(serverId, op, fileName)] = &BackupState{
		Operation: op,
		FileName:  fileName,
		State:     BackupStateRunning,
		StartedAt: &now,
	}
}

func (r *backupStateRegistry) finish(serverId, op, fileName string, size int64, sha string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := backupStateKey(serverId, op, fileName)
	e, ok := r.entries[key]
	if !ok {
		e = &BackupState{Operation: op, FileName: fileName}
		r.entries[key] = e
	}
	now := r.now()
	e.FinishedAt = &now
	e.Size = size
	e.Sha256 = sha
	if err != nil {
		e.State = BackupStateFailed
		e.Error = err.Error()
	} else {
		e.State = BackupStateDone
	}
}

func (r *backupStateRegistry) get(serverId, op, fileName string) (BackupState, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[backupStateKey(serverId, op, fileName)]
	if !ok {
		return BackupState{}, false
	}
	return *e, true
}

// prune drops finished entries older than backupStateRetention. Callers hold mu.
func (r *backupStateRegistry) prune() {
	cutoff := r.now().Add(-backupStateRetention)
	for k, v := range r.entries {
		if v.FinishedAt != nil && v.FinishedAt.Before(cutoff) {
			delete(r.entries, k)
		}
	}
}
