package restic

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBackupArgs(t *testing.T) {
	args := BackupArgs(Spec{Host: "nc1", Tags: []string{"auto", "fugu"}, Excludes: []string{"-weird", "*.log"},
		Flags: []string{"--one-file-system"}, Paths: []string{"/var/lib/fugu/servers", "/etc/fugu"}})
	assert.Equal(t, []string{"backup", "--json", "--host", "nc1", "--tag", "auto", "--tag", "fugu",
		"--exclude=-weird", "--exclude=*.log", "--one-file-system", "--", "/var/lib/fugu/servers", "/etc/fugu"}, args)
	assert.Equal(t, []string{"backup", "--json", "--"}, BackupArgs(Spec{}))
}

func TestForgetArgs(t *testing.T) {
	args := ForgetArgs(Spec{Host: "nc1", Tags: []string{"auto", "fugu"}}, Retention{KeepLast: 3, KeepDaily: 7, KeepMonthly: 6})
	assert.Equal(t, []string{"forget", "--json", "--prune", "--host", "nc1", "--tag", "auto,fugu",
		"--keep-last", "3", "--keep-daily", "7", "--keep-monthly", "6"}, args)
}

func TestEnvironment(t *testing.T) {
	base := []string{"PATH=/usr/bin", "HOME=/var/lib/fugu", "RESTIC_PASSWORD=leak", "RESTIC_REPOSITORY=other", "RCLONE_CONFIG=/root/x", "PUFFER_X=1"}
	req := &RunRequest{Spec: Spec{Repository: "rclone:box:repo"}, Password: "s3cret", Env: map[string]string{"B2_ACCOUNT_KEY": "k"}}
	env := Environment(base, req, "/tmp/rc.conf")
	assert.Contains(t, env, "PATH=/usr/bin")
	assert.Contains(t, env, "RESTIC_PASSWORD=s3cret")
	assert.Contains(t, env, "RESTIC_REPOSITORY=rclone:box:repo")
	assert.Contains(t, env, "RCLONE_CONFIG=/tmp/rc.conf")
	assert.Contains(t, env, "B2_ACCOUNT_KEY=k")
	assert.NotContains(t, env, "RESTIC_PASSWORD=leak")
	assert.NotContains(t, env, "RESTIC_REPOSITORY=other")
	assert.NotContains(t, env, "RCLONE_CONFIG=/root/x")
	for _, a := range BackupArgs(req.Spec) {
		assert.NotContains(t, a, "s3cret", "the password is never an argument")
	}
}

func TestWriteRcloneConfig(t *testing.T) {
	dir := t.TempDir()
	f, err := WriteRcloneConfig(dir, "[box]\ntype = sftp\n")
	require.NoError(t, err)
	info, err := os.Stat(f)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	data, _ := os.ReadFile(f)
	assert.Equal(t, "[box]\ntype = sftp\n", string(data))
	assert.Equal(t, dir, filepath.Dir(f))
}

func TestParseBackupLine(t *testing.T) {
	ev := ParseBackupLine(`{"message_type":"status","percent_done":0.5,"total_files":10,"files_done":5,"total_bytes":2048,"bytes_done":1024,"seconds_elapsed":3,"seconds_remaining":3}`)
	require.NotNil(t, ev.Progress)
	assert.Equal(t, 0.5, ev.Progress.PercentDone)
	assert.Equal(t, int64(1024), ev.Progress.BytesDone)
	assert.Empty(t, ev.Log)

	ev = ParseBackupLine(`{"message_type":"error","error":{"message":"permission denied"},"during":"archival","item":"/etc/shadow"}`)
	assert.Equal(t, "error (archival) /etc/shadow: permission denied", ev.Log)

	ev = ParseBackupLine(`{"message_type":"summary","files_new":2,"files_changed":1,"files_unmodified":7,"data_added":1536,"total_files_processed":10,"total_bytes_processed":4096,"total_duration":1.5,"snapshot_id":"0123456789abcdef"}`)
	require.NotNil(t, ev.Summary)
	assert.Equal(t, "0123456789abcdef", ev.Summary.SnapshotID)
	assert.Equal(t, int64(1536), ev.Summary.DataAdded)
	assert.Equal(t, "snapshot 01234567 saved: 2 new, 1 changed, 7 unmodified files, 1.5 KiB added", ev.Log)

	ev = ParseBackupLine(`{"message_type":"exit_error","code":12,"message":"wrong password or no key found"}`)
	assert.Equal(t, "fatal (exit 12): wrong password or no key found", ev.Log)

	assert.Equal(t, "Fatal: unable to open repo", ParseBackupLine("Fatal: unable to open repo").Log)
	assert.Equal(t, Event{}, ParseBackupLine(`{"message_type":"verbose_status"}`))
	assert.Equal(t, Event{}, ParseBackupLine("  "))
	assert.Equal(t, "{broken", ParseBackupLine("{broken").Log)
}

func TestParseForgetLine(t *testing.T) {
	r, ok := ParseForgetLine(`[{"tags":["auto"],"host":"nc1","keep":[{},{}],"remove":[{}]},{"keep":[{}],"remove":null}]`)
	require.True(t, ok)
	assert.Equal(t, ForgetResult{Kept: 3, Removed: 1}, r)
	_, ok = ParseForgetLine("applying policy")
	assert.False(t, ok)
}

func TestParseVersionAndMessages(t *testing.T) {
	assert.Equal(t, "0.16.4", ParseVersion("restic 0.16.4 compiled with go1.21.6 on linux/amd64\n"))
	assert.Equal(t, "1.65.0", ParseVersion("rclone v1.65.0\n- os/version: debian\n"))
	assert.Equal(t, "", ParseVersion(""))
	assert.True(t, strings.Contains(ExitMessage(12), "password"))
	assert.Equal(t, "3.0 MiB", FormatBytes(3*1024*1024))
	assert.Equal(t, "12 B", FormatBytes(12))
}
