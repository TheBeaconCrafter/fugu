package main

import (
	"fmt"

	"github.com/pufferpanel/pufferpanel/v3/backup"
	"github.com/spf13/cobra"
)

var migrateCmd = &cobra.Command{
	Use:   "migrate",
	Short: "Migrate an existing PufferPanel installation to Fugu",
	Long: `One-shot migration of a PufferPanel installation into Fugu's layout.

Steps:
  1. detect the installation (--from-config, default /etc/pufferpanel/config.json)
  2. optionally stop pufferpanel.service (--stop-service)
  3. always write a full backup first (--backup-dir, default /var/backups/fugu)
  4. copy config, database and all data to /etc/fugu, /var/lib/fugu, /var/log/fugu,
     /var/www/fugu, rewriting every path in config.json
  5. run the database migrations on the copy (schema stays PufferPanel compatible)

The PufferPanel installation is only read, so rolling back is: stop fugu, start
pufferpanel. Re-running after success does nothing; re-running after an interruption
resumes. External MySQL/PostgreSQL databases are shared, not copied.`,
	Args:        cobra.NoArgs,
	Run:         runMigrate,
	Annotations: map[string]string{skipConfigLoadAnnotation: "true"},
}

var migrateOpts backup.MigrateOptions
var migrateOwner string
var migrateMarkRolledBack bool

func init() {
	f := migrateCmd.Flags()
	f.StringVar(&migrateOpts.FromConfig, "from-config", backup.DefaultPufferPanelConfig, "config.json of the PufferPanel installation")
	f.StringVar(&migrateOpts.FromBaseDir, "from-base-dir", "", "directory relative paths of the PufferPanel config are resolved against (default: its directory)")
	f.StringVar(&migrateOpts.ToConfig, "to-config", backup.DefaultFuguConfig, "config.json to write for Fugu")
	f.StringVar(&migrateOpts.ToRoot, "to-root", backup.DefaultFuguRoot, "Fugu data root (daemon.data.root)")
	f.StringVar(&migrateOpts.ToLogs, "to-logs", backup.DefaultFuguLogs, "Fugu logs folder")
	f.StringVar(&migrateOpts.ToWeb, "to-web", backup.DefaultFuguWeb, "Fugu panel.web.files folder")
	f.StringVar(&migrateOpts.BackupDir, "backup-dir", backup.DefaultFuguBackupDir, "folder for the pre-migration backup")
	f.BoolVar(&migrateOpts.IncludeCache, "include-cache", false, "also copy the download cache")
	f.BoolVar(&migrateOpts.StopService, "stop-service", false, "stop the PufferPanel service before copying")
	f.StringVar(&migrateOpts.ServiceName, "service", backup.DefaultPufferPanelService, "systemd service of the PufferPanel installation")
	f.StringVar(&migrateOwner, "owner", "auto", "owner user[:group] of the migrated files; auto = fugu:fugu when running as root and the user exists, empty = keep")
	f.BoolVar(&migrateOpts.Force, "force", false, "migrate again although already done, or replace unrelated data in the target (a safety backup is taken first)")
	f.BoolVar(&migrateOpts.DryRun, "dry-run", false, "only show what would be done")
	f.BoolVar(&migrateOpts.SkipDBUpgrade, "skip-db-upgrade", false, "do not run database migrations on the copy")
	f.BoolVar(&migrateMarkRolledBack, "mark-rolled-back", false, "only record that the switch-over was undone, so the next migration copies the PufferPanel data again (used by rollback-to-pufferpanel.sh)")
}

func runMigrate(cmd *cobra.Command, args []string) {
	if migrateMarkRolledBack {
		statePath := backup.MigrationStatePath(migrateOpts.ToConfig)
		found, err := backup.MarkRolledBack(statePath)
		if err != nil {
			fail("%s", err)
		}
		if !found {
			fmt.Printf("No completed migration recorded in %s, nothing to mark\n", statePath)
			return
		}
		fmt.Printf("Marked the migration in %s as rolled back\n", statePath)
		return
	}
	opts := migrateOpts
	opts.Owner = migrateOwner
	if opts.Owner == "auto" {
		opts.Owner = defaultOwner()
	}
	opts.Log = cliLog
	rep, err := backup.Migrate(opts)
	if err != nil {
		if rep != nil && rep.Backup != "" {
			cliLog("Full backup of the PufferPanel installation: %s", rep.Backup)
		}
		if rep != nil && rep.ServiceStopped {
			cliLog("%s was stopped; start it again with: systemctl start %s", rep.ServiceName, rep.ServiceName)
		}
		fail("migration failed, the PufferPanel installation was not modified: %s", err)
	}
	fmt.Print(rep.Text())
}
