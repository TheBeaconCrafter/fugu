package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/user"
	"strings"

	"github.com/pufferpanel/pufferpanel/v3/backup"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/spf13/cobra"
)

// skipConfigLoadAnnotation marks commands that must not load (and possibly rewrite) the
// panel config through the global loader: they read config files themselves.
const skipConfigLoadAnnotation = "fugu/skipConfigLoad"

var backupCmd = &cobra.Command{
	Use:   "backup",
	Short: "Create, verify and restore full backups (config, database, servers, keys)",
}

var backupCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a full backup archive (.tar.gz) of this installation",
	Long: `Creates a single .tar.gz archive containing config.json (including the session and
token signing keys), a consistent snapshot of the database, the server definitions and
server data, the SFTP host key and optional folders. A manifest.json with a sha256 for
every entry is stored in the archive. The archive is written with mode 0600 because it
contains secrets.

The global --config flag selects the installation; without it FUGU_CONFIG, PUFFER_CONFIG,
/etc/fugu/config.json, /etc/pufferpanel/config.json and ./config.json are tried.`,
	Args:        cobra.NoArgs,
	Run:         runBackupCreate,
	Annotations: map[string]string{skipConfigLoadAnnotation: "true"},
}

var backupVerifyCmd = &cobra.Command{
	Use:         "verify <file>",
	Short:       "Check the manifest and every checksum of a backup archive",
	Args:        cobra.ExactArgs(1),
	Run:         runBackupVerify,
	Annotations: map[string]string{skipConfigLoadAnnotation: "true"},
}

var backupRestoreCmd = &cobra.Command{
	Use:   "restore <file>",
	Short: "Restore a backup archive, optionally into a different location",
	Long: `Verifies the archive, then restores config.json, the database and all data.

By default everything goes back to where it came from. With --target-config and/or
--data-root the installation is relocated and every path in config.json is rewritten
(e.g. /var/lib/pufferpanel -> /var/lib/fugu); absolute paths outside the old data root
and config folder are moved under the new data root unless --logs-dir/--web-dir are given.

A non-empty target is never overwritten without --force. With --force a safety backup
of the existing data is written first (next to the archive, or to --safety-dir). Nothing
is cleared unless the restored data fits on the target disks.

Running as root, files get back the owners recorded in the archive; --owner instead
chowns what the restore wrote (never system folders or unrelated files next to it).

Stop the panel service before restoring over an existing installation.`,
	Args:        cobra.ExactArgs(1),
	Run:         runBackupRestore,
	Annotations: map[string]string{skipConfigLoadAnnotation: "true"},
}

var (
	backupOutput          string
	backupForce           bool
	backupBaseDir         string
	backupIncludeServers  bool
	backupIncludeBackups  bool
	backupIncludeCache    bool
	backupIncludeBinaries bool
	backupDBFormat        string
	backupSourceVersion   string
	backupJSON            bool

	restoreTargetConfig string
	restoreDataRoot     string
	restoreLogsDir      string
	restoreWebDir       string
	restoreBaseDir      string
	restoreForce        bool
	restoreDryRun       bool
	restoreSafetyDir    string
	restoreOwner        string
	restoreSkipDB       bool
)

func init() {
	backupCmd.AddCommand(backupCreateCmd, backupVerifyCmd, backupRestoreCmd)

	f := backupCreateCmd.Flags()
	f.StringVarP(&backupOutput, "output", "o", "", "archive to write (default ./fugu-backup-<timestamp>.tar.gz)")
	f.BoolVar(&backupForce, "force", false, "overwrite the output file if it exists")
	f.StringVar(&backupBaseDir, "base-dir", "", "directory relative paths in config.json are resolved against (default: the config's directory, like the packaged service)")
	f.BoolVar(&backupIncludeServers, "include-servers", true, "include server definitions and server data")
	f.BoolVar(&backupIncludeBackups, "include-backups", true, "include the panel's server backups folder")
	f.BoolVar(&backupIncludeCache, "include-cache", false, "include the download cache")
	f.BoolVar(&backupIncludeBinaries, "include-binaries", true, "include downloaded binaries (java, depotdownloader, ...)")
	f.StringVar(&backupDBFormat, "db-format", "", "database format: sqlite (raw consistent snapshot, sqlite only) or jsonl (portable rows); default sqlite for sqlite3, jsonl otherwise")
	f.StringVar(&backupSourceVersion, "source-version", "", "version of the installation being backed up, recorded in the manifest")
	f.BoolVar(&backupJSON, "json", false, "print the manifest as JSON")

	backupVerifyCmd.Flags().BoolVar(&backupJSON, "json", false, "print the manifest as JSON")

	r := backupRestoreCmd.Flags()
	r.StringVar(&restoreTargetConfig, "target-config", "", "where to write config.json (default: its original location)")
	r.StringVar(&restoreDataRoot, "data-root", "", "new daemon.data.root (default: the original data root)")
	r.StringVar(&restoreLogsDir, "logs-dir", "", "new logs folder")
	r.StringVar(&restoreWebDir, "web-dir", "", "new panel.web.files folder")
	r.StringVar(&restoreBaseDir, "base-dir", "", "directory relative config paths are resolved against (default: target config directory)")
	r.BoolVar(&restoreForce, "force", false, "replace a non-empty target (a safety backup is taken first)")
	r.BoolVar(&restoreDryRun, "dry-run", false, "only show what would be restored")
	r.StringVar(&restoreSafetyDir, "safety-dir", "", "folder for the automatic safety backup (default: the archive's folder)")
	r.StringVar(&restoreOwner, "owner", "", "chown restored files to user[:group] (default: as root, the owners recorded in the archive)")
	r.BoolVar(&restoreSkipDB, "skip-db-import", false, "do not import a JSON lines database export into the configured external database")
}

// resolveConfigPath finds the config file of the installation to work on.
func resolveConfigPath(explicit string) string {
	if explicit != "" {
		return explicit
	}
	return config.LocateConfigFile()
}

func cliLog(format string, args ...interface{}) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
}

func fail(format string, args ...interface{}) {
	fmt.Fprintf(os.Stderr, "Error: "+format+"\n", args...)
	os.Exit(1)
}

func printJSON(v interface{}) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func runBackupCreate(cmd *cobra.Command, args []string) {
	cfg := resolveConfigPath(configFile)
	out := backupOutput
	if out == "" {
		out = backup.UniqueArchivePath(".", "fugu-backup")
	}
	opts := backup.CreateOptions{
		ConfigPath:      cfg,
		BaseDir:         backupBaseDir,
		Output:          out,
		Force:           backupForce,
		IncludeServers:  backupIncludeServers,
		IncludeBackups:  backupIncludeBackups,
		IncludeCache:    backupIncludeCache,
		IncludeBinaries: backupIncludeBinaries,
		DBFormat:        backupDBFormat,
		SourceVersion:   backupSourceVersion,
		Log:             cliLog,
	}
	res, err := backup.Create(opts)
	if err != nil {
		fail("%s", err)
	}
	if backupJSON {
		printJSON(res.Manifest)
		return
	}
	m := res.Manifest
	fmt.Printf("Backup written to %s (%s)\n", res.Output, humanBytes(res.Size))
	fmt.Printf("  source:   %s %s, config %s\n", m.SourceProduct, m.SourceVersion, m.ConfigPath)
	fmt.Printf("  database: %s (%s)%s\n", m.Database.Dialect, m.Database.Format, noteSuffix(m.Database.Note))
	fmt.Printf("  entries:  %d\n", len(m.Entries))
	if len(m.Notices) > 0 {
		fmt.Printf("  %d notice(s), see manifest.json:\n", len(m.Notices))
		for i, n := range m.Notices {
			if i == 10 {
				fmt.Printf("    ...\n")
				break
			}
			fmt.Printf("    %s: %s\n", n.Path, n.Reason)
		}
	}
}

func runBackupVerify(cmd *cobra.Command, args []string) {
	vr, err := backup.Verify(args[0])
	if err != nil {
		fail("%s", err)
	}
	if backupJSON {
		printJSON(vr.Manifest)
		return
	}
	m := vr.Manifest
	fmt.Printf("OK: %s\n", args[0])
	fmt.Printf("  format:   %d, created %s by %s\n", m.FormatVersion, m.CreatedAt.Format("2006-01-02 15:04:05 MST"), m.ToolVersion)
	fmt.Printf("  source:   %s %s on %s, config %s\n", m.SourceProduct, m.SourceVersion, m.Hostname, m.ConfigPath)
	fmt.Printf("  database: %s (%s)%s\n", m.Database.Dialect, m.Database.Format, noteSuffix(m.Database.Note))
	fmt.Printf("  contents: %d files (%s), %d dirs, %d symlinks, all checksums match\n", vr.Files, humanBytes(vr.Bytes), vr.Dirs, vr.Symlinks)
	for _, c := range m.Components {
		fmt.Printf("    %-10s %s\n", c.Name, c.SourcePath)
	}
}

func runBackupRestore(cmd *cobra.Command, args []string) {
	opts := backup.RestoreOptions{
		Archive:            args[0],
		TargetConfig:       restoreTargetConfig,
		DataRoot:           restoreDataRoot,
		LogsDir:            restoreLogsDir,
		WebDir:             restoreWebDir,
		BaseDir:            restoreBaseDir,
		Force:              restoreForce,
		DryRun:             restoreDryRun,
		SafetyBackupDir:    restoreSafetyDir,
		Owner:              restoreOwner,
		SkipDatabaseImport: restoreSkipDB,
		Log:                cliLog,
	}
	res, err := backup.Restore(opts)
	if res != nil && res.Plan != nil {
		printRestorePlan(res)
	}
	if err != nil {
		fail("%s", err)
	}
	if res.DryRun {
		if len(res.Plan.Conflicts) > 0 && !restoreForce {
			fmt.Println("\nDry run: the target is not empty, a real restore needs --force.")
		} else {
			fmt.Println("\nDry run: nothing was changed.")
		}
		return
	}
	fmt.Println("\nRestore complete.")
}

func printRestorePlan(res *backup.RestoreResult) {
	p := res.Plan
	m := p.Manifest
	fmt.Printf("Archive from %s %s, created %s\n", m.SourceProduct, m.SourceVersion, m.CreatedAt.Format("2006-01-02 15:04:05 MST"))
	if p.ConfigPath != "" {
		fmt.Printf("  config.json -> %s\n", p.ConfigPath)
	}
	for _, t := range p.Targets {
		if t.Component.Role == backup.RoleConfig {
			continue
		}
		if t.Skip != "" {
			fmt.Printf("  %-10s skipped: %s\n", t.Component.Name, t.Skip)
		} else {
			fmt.Printf("  %-10s -> %s\n", t.Component.Name, t.Target)
		}
	}
	if len(p.ConfigChanges) > 0 {
		fmt.Println("  config.json changes:")
		for _, c := range p.ConfigChanges {
			fmt.Printf("    %s: %q -> %q\n", c.Key, c.Old, c.New)
		}
	}
	if p.DatabaseNote != "" {
		fmt.Printf("  note: %s\n", p.DatabaseNote)
	}
	if len(p.Conflicts) > 0 {
		fmt.Printf("  not empty (replaced only with --force): %s\n", strings.Join(p.Conflicts, ", "))
	}
	if res.SafetyBackup != "" {
		fmt.Printf("  safety backup of replaced data: %s\n", res.SafetyBackup)
	}
}

func noteSuffix(note string) string {
	if note == "" {
		return ""
	}
	return ", " + note
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// defaultOwner returns "fugu:fugu" when running as root and that user exists.
func defaultOwner() string {
	if os.Geteuid() != 0 {
		return ""
	}
	if _, err := user.Lookup("fugu"); err != nil {
		return ""
	}
	if _, err := user.LookupGroup("fugu"); err != nil {
		return "fugu"
	}
	return "fugu:fugu"
}
