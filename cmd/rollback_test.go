package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/scripts"
)

func TestRollbackArgs(t *testing.T) {
	base := rollbackSettings{backupDir: "/var/backups/fugu", service: "pufferpanel",
		ppConfig: "/etc/pufferpanel/config.json", fuguConfig: "/etc/fugu/config.json", healthTimeout: 90}

	t.Run("defaults", func(t *testing.T) {
		got := rollbackArgs("/usr/sbin/fugu", base)
		want := []string{"bash", "-c", scripts.Rollback, "/usr/share/fugu/rollback-to-pufferpanel.sh",
			"--fugu-bin", "/usr/sbin/fugu", "--backup-dir", "/var/backups/fugu", "--service", "pufferpanel",
			"--pufferpanel-config", "/etc/pufferpanel/config.json", "--fugu-config", "/etc/fugu/config.json",
			"--health-timeout", "90"}
		if !slices.Equal(got, want) {
			t.Fatalf("got %q\nwant %q", got[3:], want[3:])
		}
	})

	t.Run("all options travel as separate arguments", func(t *testing.T) {
		r := base
		r.ppConfig = "/srv/pp/config.json; rm -rf /"
		r.healthURL = "http://127.0.0.1:9000/api/config"
		r.healthTimeout = 5
		r.dryRun, r.yes, r.backup, r.force = true, true, true, true
		args := rollbackArgs("/opt/fugu", r)
		if args[2] != scripts.Rollback {
			t.Fatal("the script text must not change with the options")
		}
		tail := strings.Join(args[4:], "\n")
		for _, want := range []string{"--fugu-bin\n/opt/fugu", "--pufferpanel-config\n/srv/pp/config.json; rm -rf /",
			"--health-url\nhttp://127.0.0.1:9000/api/config", "--health-timeout\n5",
			"--dry-run", "--yes", "--backup", "--force"} {
			if !strings.Contains(tail, want) {
				t.Errorf("missing %q in %q", want, args[4:])
			}
		}
	})

	t.Run("no backup unless asked", func(t *testing.T) {
		if slices.Contains(rollbackArgs("/usr/sbin/fugu", base), "--backup") {
			t.Fatal("rollback must not back up Fugu by default")
		}
		if !strings.Contains(scripts.Rollback, "BACKUP=0") {
			t.Fatal("the rollback script must not back up by default")
		}
	})

	t.Run("embedded script is the packaged one", func(t *testing.T) {
		if !strings.Contains(scripts.Rollback, "fugu-before-rollback-") || !strings.HasPrefix(scripts.Rollback, "#!/usr/bin/env bash") {
			t.Fatal("scripts.Rollback does not look like rollback-to-pufferpanel.sh")
		}
	})
}
