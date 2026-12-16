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

var rollbackCmd = &cobra.Command{
	Use:   "rollback",
	Short: "Switch back from Fugu to the original PufferPanel installation",
	Long: `Switch a machine migrated with "fugu migrate" back to PufferPanel using systemd.
After confirmation, stop Fugu and check that it shut down cleanly, disable
Fugu, then enable and start PufferPanel and wait until it answers. If
PufferPanel does not come up, or the rollback is interrupted, Fugu is
started again as it was.

Nothing is deleted: Fugu's files stay where they are, so no backup is taken
by default. --backup writes a verified backup of Fugu to --backup-dir first.
Changes made in Fugu are not carried back to PufferPanel. Run "fugu migrate"
to switch to Fugu again, which copies PufferPanel's current data (the Fugu
data is then moved aside, not deleted).`,
	Args:        cobra.NoArgs,
	Run:         runRollback,
	Annotations: map[string]string{skipConfigLoadAnnotation: "true"},
}

type rollbackSettings struct {
	dryRun, yes, backup, force bool
	backupDir, service         string
	ppConfig, fuguConfig       string
	healthURL                  string
	healthTimeout              uint
}

var rollbackOpts rollbackSettings

func init() {
	f := rollbackCmd.Flags()
	f.BoolVar(&rollbackOpts.dryRun, "dry-run", false, "run all checks and show what would happen, change nothing")
	f.BoolVarP(&rollbackOpts.yes, "yes", "y", false, "do not ask for confirmation")
	f.BoolVar(&rollbackOpts.backup, "backup", false, "write a verified backup of Fugu before switching (Fugu's files stay on disk anyway)")
	f.Bool("no-backup", true, "no backup of Fugu (the default; kept for compatibility)")
	_ = f.MarkHidden("no-backup")
	f.BoolVar(&rollbackOpts.force, "force", false, "switch even if Fugu did not shut down cleanly")
	f.StringVar(&rollbackOpts.backupDir, "backup-dir", backup.DefaultFuguBackupDir, "folder for the --backup archive of Fugu")
	f.StringVar(&rollbackOpts.service, "service", backup.DefaultPufferPanelService, "systemd service of the PufferPanel installation")
	f.StringVar(&rollbackOpts.ppConfig, "pufferpanel-config", backup.DefaultPufferPanelConfig, "config.json of the PufferPanel installation")
	f.StringVar(&rollbackOpts.fuguConfig, "fugu-config", backup.DefaultFuguConfig, "config.json of Fugu")
	f.StringVar(&rollbackOpts.healthURL, "health-url", "", "override the health check URL (default: PufferPanel's web.host + /api/config)")
	f.UintVar(&rollbackOpts.healthTimeout, "health-timeout", 90, "seconds to wait for PufferPanel to respond")
}

// rollbackArgs builds the argv for running the embedded rollback script with
// bash. User input only travels as separate arguments, never inside the script text.
func rollbackArgs(exe string, r rollbackSettings) []string {
	args := []string{"bash", "-c", scripts.Rollback, "/usr/share/fugu/rollback-to-pufferpanel.sh",
		"--fugu-bin", exe, "--backup-dir", r.backupDir, "--service", r.service,
		"--pufferpanel-config", r.ppConfig, "--fugu-config", r.fuguConfig,
		"--health-timeout", strconv.FormatUint(uint64(r.healthTimeout), 10)}
	if r.healthURL != "" {
		args = append(args, "--health-url", r.healthURL)
	}
	if r.dryRun {
		args = append(args, "--dry-run")
	}
	if r.yes {
		args = append(args, "--yes")
	}
	if r.backup {
		args = append(args, "--backup")
	}
	if r.force {
		args = append(args, "--force")
	}
	return args
}

// runRollback replaces the CLI process with the rollback script, so that
// signals reach the script's revert trap directly.
func runRollback(cmd *cobra.Command, args []string) {
	requireRoot(cmd)
	if noBackup, err := cmd.Flags().GetBool("no-backup"); err == nil && cmd.Flags().Changed("no-backup") && noBackup {
		rollbackOpts.backup = false
	}
	exe, err := os.Executable()
	if err != nil {
		fail("cannot switch services: %s", err)
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		fail("cannot switch services: bash not found: %s", err)
	}
	err = syscall.Exec(bash, rollbackArgs(exe, rollbackOpts), os.Environ())
	fail("cannot switch services: %s", fmt.Sprint(err))
}
