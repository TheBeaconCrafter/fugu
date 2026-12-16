package restic

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// RunRequest is the body of POST /daemon/restic/runs. Secrets (Password, RcloneConfig, Env) are passed to restic
// through its environment and a 0600 temp file; they are never put on the command line, logged or echoed.
type RunRequest struct {
	Spec
	Password     string            `json:"password"`
	RcloneConfig string            `json:"rcloneConfig,omitempty"`
	Env          map[string]string `json:"env,omitempty"`
	// Init runs "restic init" first when the repository does not exist yet.
	Init bool `json:"init,omitempty"`
	// Forget runs "restic forget --prune" with this retention after a successful backup.
	Forget *Retention `json:"forget,omitempty"`
	// Label is shown in the daemon's run list (the profile name).
	Label string `json:"label,omitempty"`
}

// BackupArgs builds the arguments of "restic backup". Paths come last, after "--", so nothing in them is read as
// a flag; excludes use the --exclude=value form for the same reason.
func BackupArgs(s Spec) []string {
	args := []string{"backup", "--json"}
	if s.Host != "" {
		args = append(args, "--host", s.Host)
	}
	for _, t := range s.Tags {
		args = append(args, "--tag", t)
	}
	for _, e := range s.Excludes {
		args = append(args, "--exclude="+e)
	}
	args = append(args, s.Flags...)
	args = append(args, "--")
	return append(args, s.Paths...)
}

// ForgetArgs builds "restic forget --prune" limited to the profile's host and tags, so snapshots of other
// machines in a shared repository are never touched.
func ForgetArgs(s Spec, r Retention) []string {
	args := []string{"forget", "--json", "--prune"}
	if s.Host != "" {
		args = append(args, "--host", s.Host)
	}
	if len(s.Tags) > 0 {
		// one --tag with a comma list: snapshots having all of them
		args = append(args, "--tag", strings.Join(s.Tags, ","))
	}
	add := func(flag string, n int) {
		if n > 0 {
			args = append(args, flag, strconv.Itoa(n))
		}
	}
	add("--keep-last", r.KeepLast)
	add("--keep-daily", r.KeepDaily)
	add("--keep-weekly", r.KeepWeekly)
	add("--keep-monthly", r.KeepMonthly)
	return args
}

// Environment builds restic's environment: the inherited one without RESTIC_* and RCLONE_CONFIG (so nothing on
// the node overrides the profile), the profile's extra variables, and the repository and password.
func Environment(base []string, req *RunRequest, rcloneConfigFile string) []string {
	env := make([]string, 0, len(base)+len(req.Env)+3)
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "RESTIC_") || k == "RCLONE_CONFIG" {
			continue
		}
		env = append(env, kv)
	}
	for k, v := range req.Env {
		env = append(env, k+"="+v)
	}
	env = append(env, "RESTIC_REPOSITORY="+req.Repository, "RESTIC_PASSWORD="+req.Password)
	if rcloneConfigFile != "" {
		env = append(env, "RCLONE_CONFIG="+rcloneConfigFile)
	}
	return env
}

// WriteRcloneConfig writes the config to a new 0600 temp file in dir and returns its path.
func WriteRcloneConfig(dir, content string) (string, error) {
	f, err := os.CreateTemp(dir, "fugu-rclone-*.conf")
	if err != nil {
		return "", err
	}
	name := f.Name()
	if err = f.Chmod(0o600); err == nil {
		_, err = f.WriteString(content)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

// Progress is restic's latest "status" message.
type Progress struct {
	PercentDone      float64 `json:"percentDone"`
	TotalFiles       int64   `json:"totalFiles"`
	FilesDone        int64   `json:"filesDone"`
	TotalBytes       int64   `json:"totalBytes"`
	BytesDone        int64   `json:"bytesDone"`
	SecondsElapsed   int64   `json:"secondsElapsed"`
	SecondsRemaining int64   `json:"secondsRemaining"`
	ErrorCount       int64   `json:"errorCount"`
}

// Summary is restic backup's "summary" message.
type Summary struct {
	SnapshotID          string  `json:"snapshotId"`
	FilesNew            int64   `json:"filesNew"`
	FilesChanged        int64   `json:"filesChanged"`
	FilesUnmodified     int64   `json:"filesUnmodified"`
	DirsNew             int64   `json:"dirsNew"`
	DirsChanged         int64   `json:"dirsChanged"`
	DataAdded           int64   `json:"dataAdded"`
	DataAddedPacked     int64   `json:"dataAddedPacked"`
	TotalFilesProcessed int64   `json:"totalFilesProcessed"`
	TotalBytesProcessed int64   `json:"totalBytesProcessed"`
	TotalDuration       float64 `json:"totalDuration"`
}

// rawMessage covers the fields of the backup --json messages Fugu reads.
type rawMessage struct {
	Type string `json:"message_type"`
	// status
	PercentDone      float64 `json:"percent_done"`
	TotalFiles       int64   `json:"total_files"`
	FilesDone        int64   `json:"files_done"`
	TotalBytes       int64   `json:"total_bytes"`
	BytesDone        int64   `json:"bytes_done"`
	SecondsElapsed   int64   `json:"seconds_elapsed"`
	SecondsRemaining int64   `json:"seconds_remaining"`
	ErrorCount       int64   `json:"error_count"`
	// error
	Error  json.RawMessage `json:"error"`
	During string          `json:"during"`
	Item   string          `json:"item"`
	// exit_error
	Code    int    `json:"code"`
	Message string `json:"message"`
	// summary
	FilesNew            int64   `json:"files_new"`
	FilesChanged        int64   `json:"files_changed"`
	FilesUnmodified     int64   `json:"files_unmodified"`
	DirsNew             int64   `json:"dirs_new"`
	DirsChanged         int64   `json:"dirs_changed"`
	DataAdded           int64   `json:"data_added"`
	DataAddedPacked     int64   `json:"data_added_packed"`
	TotalFilesProcessed int64   `json:"total_files_processed"`
	TotalBytesProcessed int64   `json:"total_bytes_processed"`
	TotalDuration       float64 `json:"total_duration"`
	SnapshotID          string  `json:"snapshot_id"`
}

// Event is one parsed line of restic's output.
type Event struct {
	Progress *Progress
	Summary  *Summary
	// Log is a line for the run log ("" for none).
	Log string
}

// ParseBackupLine parses one stdout line of "restic backup --json". Lines that are not JSON are logged as they
// are (restic prints some warnings as text).
func ParseBackupLine(line string) Event {
	line = strings.TrimSpace(line)
	if line == "" {
		return Event{}
	}
	if !strings.HasPrefix(line, "{") {
		return Event{Log: line}
	}
	var m rawMessage
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		return Event{Log: line}
	}
	switch m.Type {
	case "status":
		return Event{Progress: &Progress{PercentDone: m.PercentDone, TotalFiles: m.TotalFiles, FilesDone: m.FilesDone,
			TotalBytes: m.TotalBytes, BytesDone: m.BytesDone, SecondsElapsed: m.SecondsElapsed,
			SecondsRemaining: m.SecondsRemaining, ErrorCount: m.ErrorCount}}
	case "verbose_status":
		return Event{}
	case "error":
		msg := errorText(m.Error)
		if m.Item != "" {
			return Event{Log: fmt.Sprintf("error (%s) %s: %s", m.During, m.Item, msg)}
		}
		return Event{Log: "error: " + msg}
	case "exit_error":
		return Event{Log: fmt.Sprintf("fatal (exit %d): %s", m.Code, m.Message)}
	case "summary":
		s := &Summary{SnapshotID: m.SnapshotID, FilesNew: m.FilesNew, FilesChanged: m.FilesChanged,
			FilesUnmodified: m.FilesUnmodified, DirsNew: m.DirsNew, DirsChanged: m.DirsChanged, DataAdded: m.DataAdded,
			DataAddedPacked: m.DataAddedPacked, TotalFilesProcessed: m.TotalFilesProcessed,
			TotalBytesProcessed: m.TotalBytesProcessed, TotalDuration: m.TotalDuration}
		return Event{Summary: s, Log: fmt.Sprintf("snapshot %s saved: %d new, %d changed, %d unmodified files, %s added",
			shortID(s.SnapshotID), s.FilesNew, s.FilesChanged, s.FilesUnmodified, FormatBytes(s.DataAdded))}
	}
	return Event{}
}

func errorText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "unknown error"
	}
	var obj struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Message != "" {
		return obj.Message
	}
	var s string
	if json.Unmarshal(raw, &s) == nil && s != "" {
		return s
	}
	return string(raw)
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// ForgetResult counts what "restic forget --json" kept and removed.
type ForgetResult struct {
	Kept    int `json:"kept"`
	Removed int `json:"removed"`
}

// ParseForgetLine reads the JSON array "restic forget --json" prints; ok is false for other lines.
func ParseForgetLine(line string) (ForgetResult, bool) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "[") {
		return ForgetResult{}, false
	}
	var groups []struct {
		Keep   []json.RawMessage `json:"keep"`
		Remove []json.RawMessage `json:"remove"`
	}
	if err := json.Unmarshal([]byte(line), &groups); err != nil {
		return ForgetResult{}, false
	}
	var r ForgetResult
	for _, g := range groups {
		r.Kept += len(g.Keep)
		r.Removed += len(g.Remove)
	}
	return r, true
}

// ExitMessage explains restic's exit codes.
func ExitMessage(code int) string {
	switch code {
	case 1:
		return "restic failed"
	case 3:
		return "some files could not be read; the snapshot was saved without them"
	case 10:
		return "the repository does not exist (enable \"initialize the repository\" in the profile to create it)"
	case 11:
		return "the repository is locked by another restic process"
	case 12:
		return "wrong repository password"
	case 130:
		return "restic was interrupted"
	}
	return fmt.Sprintf("restic exited with code %d", code)
}

// FormatBytes prints a byte count with a binary unit.
func FormatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// scanLines calls fn for each line of r (lines up to 1 MiB; longer ones are cut).
func scanLines(r io.Reader, fn func(string)) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		fn(sc.Text())
	}
}

// ParseVersion reads "restic 0.16.4 compiled with ..." or "rclone v1.65.0" and returns the version.
func ParseVersion(output string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(output), "\n")
	fields := strings.Fields(first)
	if len(fields) >= 2 {
		return strings.TrimPrefix(fields[1], "v")
	}
	return ""
}
