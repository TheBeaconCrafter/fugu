package main

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"

	"github.com/pufferpanel/pufferpanel/v3/backup"
	"github.com/pufferpanel/pufferpanel/v3/scripts"
	"github.com/spf13/cobra"
)

var migrateCmd = &cobra.Command{
	Use:   "migrate",
	Short: "Migrate an existing PufferPanel installation to Fugu",
	Long: `Migrate a packaged PufferPanel installation using systemd.
Before asking for confirmation, show the size of the data, the free and the
needed disk space and an estimate of how long the copy (and so the downtime)
takes; refuse when the disk is too small. Then stop PufferPanel, copy its
configuration and data straight into Fugu's layout, and enable and start
Fugu. If startup or the health check fails, restore the prior service state.
PufferPanel's files are never modified, so no backup is needed to go back;
--backup writes a full, verified backup to --backup-dir first (it needs as
much space again). External databases remain shared.

Fresh package defaults in the Fugu target are replaced. Real Fugu data (for
example after "fugu rollback") is moved aside to <path>.replaced-<timestamp>,
never deleted.

Use --dry-run for preflight, --yes for unattended handoff, or --copy-only
for offline migration without switching services. Custom target layouts
and skipping database upgrades require --copy-only.

To switch back to PufferPanel later, run "fugu rollback".`,
	Args:        cobra.NoArgs,
	Run:         runMigrate,
	Annotations: map[string]string{skipConfigLoadAnnotation: "true"},
}

var migrateOpts backup.MigrateOptions
var migrateOwner string
var migrateMarkRolledBack, migrateSwitchFailed bool
var copyOnly, migrateYes bool
var healthURL string
var healthTimeout uint

func init() {
	f := migrateCmd.Flags()
	f.StringVar(&migrateOpts.FromConfig, "from-config", backup.DefaultPufferPanelConfig, "config.json of the PufferPanel installation")
	f.StringVar(&migrateOpts.FromBaseDir, "from-base-dir", "", "directory relative paths of the PufferPanel config are resolved against (default: its directory)")
	f.StringVar(&migrateOpts.ToConfig, "to-config", backup.DefaultFuguConfig, "config.json to write for Fugu")
	f.StringVar(&migrateOpts.ToRoot, "to-root", backup.DefaultFuguRoot, "Fugu data root (daemon.data.root)")
	f.StringVar(&migrateOpts.ToLogs, "to-logs", backup.DefaultFuguLogs, "Fugu logs folder")
	f.StringVar(&migrateOpts.ToWeb, "to-web", backup.DefaultFuguWeb, "Fugu panel.web.files folder")
	f.StringVar(&migrateOpts.BackupDir, "backup-dir", backup.DefaultFuguBackupDir, "folder for the --backup archive (and safety backups)")
	f.BoolVar(&migrateOpts.Backup, "backup", false, "write a full, verified backup of PufferPanel before copying (needs as much space again)")
	f.BoolVar(&migrateOpts.IncludeCache, "include-cache", false, "also copy the download cache")
	f.BoolVar(&copyOnly, "copy-only", false, "copy without switching services")
	f.BoolVarP(&migrateYes, "yes", "y", false, "confirm the systemd handoff without prompting")
	f.StringVar(&healthURL, "health-url", "", "override the health check URL (default: web.host + /api/config)")
	f.UintVar(&healthTimeout, "health-timeout", 90, "seconds to wait for Fugu to respond")
	f.BoolVar(&migrateOpts.StopService, "stop-service", false, "also stop PufferPanel in --copy-only mode (automatic during handoff)")
	f.StringVar(&migrateOpts.ServiceName, "service", backup.DefaultPufferPanelService, "systemd service of the PufferPanel installation")
	f.StringVar(&migrateOwner, "owner", "auto", "owner user[:group] of the migrated files; auto = fugu:fugu when running as root and the user exists, empty = keep")
	f.BoolVar(&migrateOpts.Force, "force", false, "migrate again although already done, or replace unrelated data in the target (it is moved aside to <path>.replaced-<timestamp> first)")
	f.BoolVar(&migrateOpts.DryRun, "dry-run", false, "only show what would be done")
	f.BoolVar(&migrateOpts.SkipDBUpgrade, "skip-db-upgrade", false, "do not run database migrations on the copy")
	f.BoolVar(&migrateMarkRolledBack, "mark-rolled-back", false, "only record that the switch-over was undone, so the next migration copies the PufferPanel data again (used by fugu rollback)")
	f.BoolVar(&migrateSwitchFailed, "switch-failed", false, "with --mark-rolled-back: Fugu never served, the next migration replaces the unused copy instead of moving it aside (used by the migration script)")
	_ = f.MarkHidden("switch-failed")
}

func runMigrate(cmd *cobra.Command, args []string) {
	if migrateMarkRolledBack {
		statePath := backup.MigrationStatePath(migrateOpts.ToConfig)
		found, err := backup.MarkRolledBack(statePath, migrateSwitchFailed)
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
	if !copyOnly {
		requireRoot(cmd)
		if cmd.Flags().Changed("stop-service") && !migrateOpts.StopService {
			fail("use --copy-only to migrate without stopping PufferPanel")
		}
		if err := handoff(migrateOpts); err != nil {
			fail("cannot switch services: %s", err)
		}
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
		if rep != nil && rep.Restore != nil {
			for _, m := range rep.Restore.MovedAside {
				cliLog("The replaced Fugu data %s was moved aside to %s", m.From, m.To)
			}
		}
		if rep != nil && rep.ServiceStopped {
			cliLog("%s was stopped; start it again with: systemctl start %s", rep.ServiceName, rep.ServiceName)
		}
		fail("migration failed, the PufferPanel installation was not modified: %s", err)
	}
	fmt.Print(rep.Text())
}

// handoffSettings are the CLI flags of the systemd handoff that are not part
// of backup.MigrateOptions.
type handoffSettings struct {
	exe           string
	owner         string
	yes           bool
	healthURL     string
	healthTimeout uint
}

// handoffArgs builds the argv for running the embedded migration script with
// bash. The script runs the copy itself through `<exe> migrate --copy-only`.
// User input only travels as separate arguments, never inside the script text.
func handoffArgs(o backup.MigrateOptions, h handoffSettings) ([]string, error) {
	if o.ToConfig != backup.DefaultFuguConfig || o.ToRoot != backup.DefaultFuguRoot ||
		o.ToLogs != backup.DefaultFuguLogs || o.ToWeb != backup.DefaultFuguWeb ||
		o.SkipDBUpgrade || h.owner != "auto" {
		return nil, fmt.Errorf("custom targets, --owner and --skip-db-upgrade require --copy-only")
	}
	args := []string{"bash", "-c", scripts.Migration, "/usr/share/fugu/migrate-from-pufferpanel.sh",
		"--fugu-bin", h.exe, "--from-config", o.FromConfig, "--backup-dir", o.BackupDir,
		"--service", o.ServiceName, "--health-timeout", strconv.FormatUint(uint64(h.healthTimeout), 10)}
	if o.FromBaseDir != "" {
		args = append(args, "--from-base-dir", o.FromBaseDir)
	}
	if h.healthURL != "" {
		args = append(args, "--health-url", h.healthURL)
	}
	if o.IncludeCache {
		args = append(args, "--include-cache")
	}
	if o.DryRun {
		args = append(args, "--dry-run")
	}
	if o.Force {
		args = append(args, "--force")
	}
	if o.Backup {
		args = append(args, "--backup")
	}
	if h.yes {
		args = append(args, "--yes")
	}
	return args, nil
}

// handoff replaces the CLI process with the migration script, so that
// signals reach the script's rollback traps directly.
func handoff(o backup.MigrateOptions) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	args, err := handoffArgs(o, handoffSettings{exe: exe, owner: migrateOwner, yes: migrateYes,
		healthURL: healthURL, healthTimeout: healthTimeout})
	if err != nil {
		return err
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		return fmt.Errorf("bash not found: %w", err)
	}
	return syscall.Exec(bash, args, os.Environ())
}
