package restic

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const exampleScript = `#!/bin/bash
SERVER_NAME="nc1"
REMOTE="rclone:hetzner_box:main-repo"
PASS_FILE="/root/.restic_pw"
BACKUP_FOLDERS=(
  "/var/lib/pufferpanel/servers"
  "/etc/pufferpanel"
)
export RESTIC_PASSWORD_FILE=$PASS_FILE
restic -r $REMOTE backup "${BACKUP_FOLDERS[@]}" --tag auto --host $SERVER_NAME
`

func notesText(notes []Note) string {
	var b strings.Builder
	for _, n := range notes {
		b.WriteString(n.Level + ": " + n.Message + "\n")
	}
	return b.String()
}

func TestParseScriptExample(t *testing.T) {
	res := ParseScript(exampleScript)
	d := res.Profile
	assert.Equal(t, "rclone:hetzner_box:main-repo", d.Repository)
	assert.Equal(t, "nc1", d.Host)
	assert.Equal(t, "nc1", d.Name)
	assert.Equal(t, []string{"auto"}, d.Tags)
	assert.Equal(t, []string{"/var/lib/pufferpanel/servers", "/etc/pufferpanel"}, d.Paths)
	assert.Equal(t, []string{"/etc/pufferpanel"}, d.AllowedRoots)
	assert.Empty(t, d.Password)
	notes := notesText(res.Notes)
	assert.Contains(t, notes, "/root/.restic_pw")
	assert.Contains(t, notes, "paste the password")
	assert.Contains(t, notes, "/etc/pufferpanel is outside the servers folder")
	assert.NotContains(t, notes, "no restic backup command")

	// the draft is a valid spec
	_, err := Spec{Repository: d.Repository, Host: d.Host, Paths: d.Paths, AllowedRoots: d.AllowedRoots, Tags: d.Tags, Flags: d.Flags}.Normalize()
	assert.NoError(t, err)
}

func TestParseScriptVariants(t *testing.T) {
	script := `#!/usr/bin/env bash
set -euo pipefail
# comment with restic backup /nope
export RESTIC_REPOSITORY='s3:s3.eu-central-1.amazonaws.com/bucket/fugu'   # trailing comment
export AWS_ACCESS_KEY_ID=AKIA123 AWS_SECRET_ACCESS_KEY="abc def"
export RESTIC_PASSWORD="hunter2"
EXCLUDES="--exclude=*.log"
DIRS=(/srv/a)
DIRS+=("/srv/b c")
/usr/bin/restic backup \
  --one-file-system --exclude-caches --compression max \
  -e '*.tmp' $EXCLUDES --exclude-file /etc/excl \
  --tag auto,daily --host=web1 -o s3.storage-class=STANDARD \
  "${DIRS[@]}" relative/path
restic forget --prune --keep-last 3 --keep-daily 7 -w 4 --keep-monthly=6 --keep-yearly 2
restic check; rclone sync /a /b
echo done
`
	res := ParseScript(script)
	d := res.Profile
	notes := notesText(res.Notes)
	assert.Equal(t, "s3:s3.eu-central-1.amazonaws.com/bucket/fugu", d.Repository)
	assert.Equal(t, "hunter2", d.Password)
	assert.Equal(t, map[string]string{"AWS_ACCESS_KEY_ID": "AKIA123", "AWS_SECRET_ACCESS_KEY": "abc def"}, d.Env)
	assert.Equal(t, "web1", d.Host)
	assert.Equal(t, []string{"auto", "daily"}, d.Tags)
	assert.Equal(t, []string{"*.tmp", "*.log"}, d.Excludes)
	assert.Equal(t, []string{"--compression=max", "--exclude-caches", "--one-file-system"}, d.Flags)
	assert.Equal(t, []string{"/srv/a", "/srv/b c"}, d.Paths)
	assert.Equal(t, Retention{KeepLast: 3, KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 6}, d.Retention)
	assert.Contains(t, notes, "plain text")
	assert.Contains(t, notes, "--exclude-file /etc/excl is not supported")
	assert.Contains(t, notes, "-o s3.storage-class=STANDARD cannot be set")
	assert.Contains(t, notes, "--keep-yearly 2 cannot be set")
	assert.Contains(t, notes, `path "relative/path" was skipped`)
	assert.Contains(t, notes, "restic check is not imported")
	assert.Contains(t, notes, "ignored: rclone sync /a /b")
	assert.NotContains(t, notes, "/nope")
	assert.NotContains(t, notes, "ignored: echo")
}

func TestParseScriptNothing(t *testing.T) {
	res := ParseScript("echo hello\nrm -rf / # never run\n")
	notes := notesText(res.Notes)
	assert.Contains(t, notes, "no restic backup command found")
	assert.Contains(t, notes, "no repository found")
	assert.Contains(t, notes, "ignored: rm -rf /")
	assert.Equal(t, "imported", res.Profile.Name)
	require.NotNil(t, res.Profile.Paths)
}

func TestParseScriptUnknownVariablesAndInit(t *testing.T) {
	res := ParseScript(`export RCLONE_CONFIG=/root/.config/rclone/rclone.conf
restic -r "$REPO" init
restic --repo rclone:x:y --password-command "pass show restic" backup /var/lib/fugu/servers
`)
	notes := notesText(res.Notes)
	assert.Contains(t, notes, "$REPO is not set")
	assert.Contains(t, notes, "rclone.conf")
	assert.Contains(t, notes, "--password-command")
	assert.True(t, res.Profile.InitRepo)
	assert.Equal(t, "rclone:x:y", res.Profile.Repository)
	assert.Equal(t, []string{"/var/lib/fugu/servers"}, res.Profile.Paths)
	assert.Empty(t, res.Profile.AllowedRoots)
}
