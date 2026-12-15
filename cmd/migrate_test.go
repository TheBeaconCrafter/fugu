package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/backup"
	"github.com/pufferpanel/pufferpanel/v3/scripts"
)

func defaultMigrateOptions() backup.MigrateOptions {
	return backup.MigrateOptions{
		FromConfig:  backup.DefaultPufferPanelConfig,
		ToConfig:    backup.DefaultFuguConfig,
		ToRoot:      backup.DefaultFuguRoot,
		ToLogs:      backup.DefaultFuguLogs,
		ToWeb:       backup.DefaultFuguWeb,
		BackupDir:   backup.DefaultFuguBackupDir,
		ServiceName: backup.DefaultPufferPanelService,
	}
}

func TestHandoffArgs(t *testing.T) {
	base := handoffSettings{exe: "/usr/sbin/fugu", owner: "auto", healthTimeout: 90}

	t.Run("defaults", func(t *testing.T) {
		args, err := handoffArgs(defaultMigrateOptions(), base)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"bash", "-c", scripts.Migration, "/usr/share/fugu/migrate-from-pufferpanel.sh",
			"--fugu-bin", "/usr/sbin/fugu", "--from-config", "/etc/pufferpanel/config.json",
			"--backup-dir", "/var/backups/fugu", "--service", "pufferpanel", "--health-timeout", "90"}
		if !slices.Equal(args, want) {
			t.Fatalf("got %q\nwant %q", args[3:], want[3:])
		}
	})

	t.Run("all options travel as separate arguments", func(t *testing.T) {
		o := defaultMigrateOptions()
		o.FromConfig = "/srv/pp/config.json; rm -rf /"
		o.FromBaseDir = "/srv/pp"
		o.BackupDir = "/mnt/backups"
		o.ServiceName = "pufferpanel-old"
		o.IncludeCache, o.DryRun, o.Force, o.Backup = true, true, true, true
		h := base
		h.yes, h.healthURL, h.healthTimeout = true, "http://127.0.0.1:9000/api/config", 5
		args, err := handoffArgs(o, h)
		if err != nil {
			t.Fatal(err)
		}
		if args[2] != scripts.Migration {
			t.Fatal("the script text must not change with the options")
		}
		tail := strings.Join(args[4:], "\n")
		for _, want := range []string{"--from-config\n/srv/pp/config.json; rm -rf /", "--from-base-dir\n/srv/pp",
			"--backup-dir\n/mnt/backups", "--service\npufferpanel-old", "--health-timeout\n5",
			"--health-url\nhttp://127.0.0.1:9000/api/config", "--include-cache", "--dry-run", "--force", "--backup", "--yes"} {
			if !strings.Contains(tail, want) {
				t.Errorf("missing %q in %q", want, args[4:])
			}
		}
	})

	for name, change := range map[string]func(*backup.MigrateOptions, *handoffSettings){
		"to-config":       func(o *backup.MigrateOptions, _ *handoffSettings) { o.ToConfig = "/tmp/c.json" },
		"to-root":         func(o *backup.MigrateOptions, _ *handoffSettings) { o.ToRoot = "/srv/fugu" },
		"to-logs":         func(o *backup.MigrateOptions, _ *handoffSettings) { o.ToLogs = "/srv/logs" },
		"to-web":          func(o *backup.MigrateOptions, _ *handoffSettings) { o.ToWeb = "/srv/www" },
		"skip-db-upgrade": func(o *backup.MigrateOptions, _ *handoffSettings) { o.SkipDBUpgrade = true },
		"owner":           func(_ *backup.MigrateOptions, h *handoffSettings) { h.owner = "root" },
	} {
		t.Run(name+" requires --copy-only", func(t *testing.T) {
			o, h := defaultMigrateOptions(), base
			change(&o, &h)
			if _, err := handoffArgs(o, h); err == nil || !strings.Contains(err.Error(), "require --copy-only") {
				t.Fatalf("expected a --copy-only error, got %v", err)
			}
		})
	}
}

func TestMigrateFlagsDefaultToNoBackup(t *testing.T) {
	f := migrateCmd.Flags().Lookup("backup")
	if f == nil || f.DefValue != "false" {
		t.Fatalf("fugu migrate needs an opt-in --backup flag, got %+v", f)
	}
	f = rollbackCmd.Flags().Lookup("backup")
	if f == nil || f.DefValue != "false" {
		t.Fatalf("fugu rollback needs an opt-in --backup flag, got %+v", f)
	}
	if rollbackCmd.Flags().Lookup("no-backup") == nil {
		t.Fatal("fugu rollback must still accept --no-backup")
	}
	args, err := handoffArgs(defaultMigrateOptions(), handoffSettings{exe: "/usr/sbin/fugu", owner: "auto", healthTimeout: 90})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(args, "--backup") {
		t.Fatal("the handoff must not ask for a backup by default")
	}
}

func TestEmbeddedMigrationScript(t *testing.T) {
	if !strings.HasPrefix(scripts.Migration, "#!/usr/bin/env bash") {
		t.Fatal("the embedded migration script is missing or not the bash script")
	}
	// the inner copy must never recurse into another handoff
	if !strings.Contains(scripts.Migration, "COPY_ARGS=(--copy-only)") {
		t.Fatal("the script must run fugu migrate with --copy-only")
	}
}
