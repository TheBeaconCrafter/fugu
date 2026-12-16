package backup

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
)

// Default locations of a packaged PufferPanel installation and of Fugu's layout.
const (
	DefaultPufferPanelConfig  = "/etc/pufferpanel/config.json"
	DefaultPufferPanelService = "pufferpanel"
	DefaultFuguConfig         = "/etc/fugu/config.json"
	DefaultFuguRoot           = "/var/lib/fugu"
	DefaultFuguLogs           = "/var/log/fugu"
	DefaultFuguWeb            = "/var/www/fugu"
	DefaultFuguBackupDir      = "/var/backups/fugu"
	MigrationStateName        = "migrated-from-pufferpanel.json"
)

// Migration state values.
const (
	MigrationInProgress = "in-progress"
	MigrationComplete   = "complete"
	// MigrationRolledBack marks a completed migration whose switch-over was undone; the
	// next run copies the (possibly changed) PufferPanel data again.
	MigrationRolledBack = "rolled-back"
)

// MigrateOptions controls Migrate.
type MigrateOptions struct {
	FromConfig string
	// FromBaseDir for relative paths of the source config (defaults to its directory).
	FromBaseDir string
	ToConfig    string
	ToRoot      string
	ToLogs      string
	ToWeb       string
	// BackupDir receives the pre-migration backup (with Backup), safety backups and the
	// migration lock.
	BackupDir string
	// Backup writes a full, verified backup of the PufferPanel installation to BackupDir
	// before copying (opt-in: it needs as much space again as the copy). Without it the
	// data is copied directly; PufferPanel's files are never modified either way.
	Backup       bool
	IncludeCache bool
	// Owner ("user[:group]") of the migrated files, "" keeps root ownership.
	Owner string
	// StopService stops ServiceName before taking the backup.
	StopService bool
	ServiceName string
	// Force re-runs a completed migration or migrates over an unrelated non-empty target
	// (the existing target is moved aside to "<path>.replaced-<timestamp>" first).
	Force         bool
	DryRun        bool
	SkipDBUpgrade bool
	// Systemctl runs systemctl with the given arguments; nil uses the real binary.
	// It returns an error for a non-zero exit status.
	Systemctl func(args ...string) error
	Log       func(format string, args ...interface{})
}

// MigrationState is persisted next to the target config so a migration can be resumed and
// re-running it is a no-op.
type MigrationState struct {
	Status      string    `json:"status"`
	Source      string    `json:"source"`
	Backup      string    `json:"backup"`
	StartedAt   time.Time `json:"startedAt"`
	CompletedAt time.Time `json:"completedAt,omitempty"`
	// RolledBackAt is set by MarkRolledBack.
	RolledBackAt time.Time `json:"rolledBackAt,omitempty"`
	// SwitchFailed marks a rollback of a switch-over that failed before Fugu served (it
	// did not start or answer): the copy was never used, so the next migration replaces
	// it like an interrupted copy instead of moving it aside.
	SwitchFailed bool   `json:"switchFailed,omitempty"`
	ToolVersion  string `json:"toolVersion"`
}

// MigrateReport describes the outcome of Migrate.
type MigrateReport struct {
	DryRun           bool
	AlreadyDone      bool
	Resumed          bool
	Source           *Layout
	ServiceName      string
	ServiceWasActive bool
	ServiceKnown     bool
	ServiceStopped   bool
	Backup           string
	Restore          *RestoreResult
	Plan             *RestorePlan
	DBUpgraded       bool
	// ReplacedPristine is set when the target only held a fresh package install.
	ReplacedPristine bool
	// Estimate is the size, free space and duration check of the copy.
	Estimate *CopyEstimate
	// ReplaceExisting is set when the target holds Fugu data that is moved aside.
	ReplaceExisting bool
	StatePath       string
	State           *MigrationState
	Warnings        []string
}

func (o *MigrateOptions) logf(format string, args ...interface{}) {
	if o.Log != nil {
		o.Log(format, args...)
	}
}

func (o *MigrateOptions) defaults() error {
	set := func(p *string, def string) error {
		if *p == "" {
			*p = def
		}
		abs, err := filepath.Abs(*p)
		if err != nil {
			return err
		}
		*p = abs
		return nil
	}
	for _, x := range []struct {
		p   *string
		def string
	}{
		{&o.FromConfig, DefaultPufferPanelConfig},
		{&o.ToConfig, DefaultFuguConfig},
		{&o.ToRoot, DefaultFuguRoot},
		{&o.ToLogs, DefaultFuguLogs},
		{&o.ToWeb, DefaultFuguWeb},
		{&o.BackupDir, DefaultFuguBackupDir},
	} {
		if err := set(x.p, x.def); err != nil {
			return err
		}
	}
	if o.ServiceName == "" {
		o.ServiceName = DefaultPufferPanelService
	}
	if o.Systemctl == nil {
		o.Systemctl = func(args ...string) error {
			return exec.Command("systemctl", args...).Run()
		}
	}
	return nil
}

// ReadMigrationState reads the state file, returning nil when it does not exist.
func ReadMigrationState(p string) (*MigrationState, error) {
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var s MigrationState
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("corrupt migration state %s: %w", p, err)
	}
	return &s, nil
}

// MarkRolledBack records that the switch-over to Fugu was undone, so that the next
// migration copies the PufferPanel data again instead of reporting "already complete".
// switchFailed says that Fugu never served (the migration script undoing a failed
// switch-over), so the unused copy may be replaced without keeping it. It returns false
// (and changes nothing) unless a completed migration is recorded; an interrupted
// migration stays resumable.
func MarkRolledBack(statePath string, switchFailed bool) (bool, error) {
	s, err := ReadMigrationState(statePath)
	if err != nil || s == nil || s.Status != MigrationComplete {
		return false, err
	}
	s.Status = MigrationRolledBack
	s.RolledBackAt = time.Now().UTC()
	s.SwitchFailed = switchFailed
	return true, writeMigrationState(statePath, s)
}

// MigrationStatePath returns the state file location for a target config path.
func MigrationStatePath(toConfig string) string {
	return filepath.Join(filepath.Dir(toConfig), MigrationStateName)
}

func writeMigrationState(p string, s *MigrationState) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0750); err != nil {
		return err
	}
	// The config folder belongs to the service user after a migration while this runs as
	// root: a fixed temp name (state.json.tmp) could be pre-created as a symlink and make
	// root overwrite any file. CreateTemp uses O_EXCL with a random name instead.
	tmp, err := os.CreateTemp(filepath.Dir(p), ".migration-state-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = tmp.Chmod(0600)
	if err == nil {
		_, err = tmp.Write(append(data, '\n'))
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		return err
	}
	return syncDir(filepath.Dir(p))
}

// sourcePaths lists every path of the source installation that must stay untouched.
func sourcePaths(l *Layout) []string {
	paths := []string{filepath.Dir(l.ConfigPath), l.DataRoot, l.Servers, l.Backups, l.Cache, l.Binaries, l.Logs, l.WebFiles}
	if l.EmailTemplates != "" {
		paths = append(paths, l.EmailTemplates)
	}
	if l.SQLitePath != "" {
		paths = append(paths, filepath.Dir(l.SQLitePath))
	}
	return paths
}

func checkSeparate(src *Layout, targets map[string]string) error {
	for _, what := range sortedKeys(targets) {
		t := targets[what]
		for _, s := range sourcePaths(src) {
			if _, in := within(s, t); in {
				return fmt.Errorf("%s %s is inside the PufferPanel installation (%s); choose a separate location", what, t, s)
			}
			if _, in := within(t, s); in {
				return fmt.Errorf("%s %s contains the PufferPanel installation path %s; choose a separate location", what, t, s)
			}
		}
	}
	return nil
}

// Migrate copies an existing PufferPanel installation into Fugu's layout. The source is
// only read (and its service optionally stopped). The data is copied directly; with
// Backup a full backup is taken first and the copy is restored from it.
func Migrate(o MigrateOptions) (*MigrateReport, error) {
	if err := o.defaults(); err != nil {
		return nil, err
	}
	rep := &MigrateReport{DryRun: o.DryRun, ServiceName: o.ServiceName}
	warn := func(format string, args ...interface{}) {
		msg := fmt.Sprintf(format, args...)
		rep.Warnings = append(rep.Warnings, msg)
		o.logf("warning: %s", msg)
	}

	if _, err := os.Stat(o.FromConfig); err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("no PufferPanel installation found: %s does not exist (use --from-config)", o.FromConfig)
		}
		return nil, err
	}
	src, err := LoadLayout(o.FromConfig, o.FromBaseDir)
	if err != nil {
		return nil, fmt.Errorf("reading PufferPanel config: %w", err)
	}
	rep.Source = src
	o.logf("found PufferPanel installation: config %s, data %s", src.ConfigPath, src.DataRoot)

	if err := checkSeparate(src, map[string]string{
		"target config": filepath.Dir(o.ToConfig), "target data root": o.ToRoot,
		"target logs": o.ToLogs, "target web folder": o.ToWeb, "backup folder": o.BackupDir,
	}); err != nil {
		return nil, err
	}

	if !o.DryRun {
		unlock, err := lockMigration(o.BackupDir)
		if err != nil {
			return nil, err
		}
		defer unlock()
	}

	rep.StatePath = MigrationStatePath(o.ToConfig)
	state, err := ReadMigrationState(rep.StatePath)
	if err != nil {
		return nil, err
	}
	rep.State = state
	if state != nil && state.Source != src.ConfigPath {
		return nil, fmt.Errorf("target was migrated from %s, not %s (see %s)", state.Source, src.ConfigPath, rep.StatePath)
	}
	if state != nil && state.Status == MigrationComplete && !o.Force {
		rep.AlreadyDone = true
		rep.Backup = state.Backup
		o.logf("already migrated on %s, nothing to do (use --force to migrate again)", state.CompletedAt.Format(time.RFC3339))
		return rep, nil
	}
	resume := state != nil && state.Status == MigrationInProgress
	rep.Resumed = resume
	// after a rollback the target holds our own earlier copy: replace it (moved aside, Fugu
	// may have been used in between)
	rolledBack := state != nil && state.Status == MigrationRolledBack
	// a copy whose switch-over failed was never used: replace it like a partial copy
	unusedCopy := rolledBack && state.SwitchFailed
	switch {
	case unusedCopy:
		o.logf("the previous copy was never put into service (its switch-over failed on %s), replacing it", state.RolledBackAt.Format(time.RFC3339))
	case rolledBack:
		o.logf("previous migration was rolled back on %s, copying the PufferPanel data again", state.RolledBackAt.Format(time.RFC3339))
	}

	restoreOpts := RestoreOptions{
		TargetConfig:       o.ToConfig,
		DataRoot:           o.ToRoot,
		LogsDir:            o.ToLogs,
		WebDir:             o.ToWeb,
		RelocateUnmapped:   true,
		Force:              o.Force || resume || rolledBack,
		SkipSafetyBackup:   (resume || unusedCopy) && !o.Force,
		MoveAside:          true,
		SafetyBackupDir:    o.BackupDir,
		SkipDatabaseImport: src.DBDialect != "sqlite3",
		Owner:              o.Owner,
		DryRun:             o.DryRun,
		Log:                o.Log,
	}
	if src.DBDialect != "sqlite3" {
		warn("PufferPanel uses an external %s database: Fugu will use the same database (the schema is compatible); with --backup its contents are included in the backup as JSON lines", src.DBDialect)
	}
	createOpts := CreateOptions{
		ConfigPath:      src.ConfigPath,
		BaseDir:         src.BaseDir,
		IncludeServers:  true,
		IncludeBackups:  true,
		IncludeBinaries: true,
		IncludeCache:    o.IncludeCache,
		SourceProduct:   ProductPufferPanel,
		Log:             o.Log,
	}

	// preview the restore (cheap, reads only the config) to detect a non-empty target
	m, err := PlanBackup(createOpts)
	if err != nil {
		return rep, err
	}
	m.ConfigPath, m.BaseDir, m.DataRoot = src.ConfigPath, src.BaseDir, src.DataRoot
	raw, err := os.ReadFile(src.ConfigPath)
	if err != nil {
		return rep, err
	}
	preview, err := BuildRestorePlan(&VerifyResult{Manifest: m, ConfigData: raw}, restoreOpts)
	if err != nil {
		return rep, err
	}
	if len(preview.Conflicts) > 0 {
		switch {
		case (resume || unusedCopy) && !o.Force:
			// our own partial or unused copy, replaced as it is
		case !restoreOpts.Force:
			if ok, reason := pristineTarget(preview, packageDatabase(o.ToConfig)); ok {
				// nothing worth keeping: replaced without a backup or a moved-aside copy
				o.logf("target only holds the defaults of a fresh Fugu package install, replacing them")
				rep.ReplacedPristine = true
				restoreOpts.Force = true
				restoreOpts.SkipSafetyBackup = true
			} else {
				o.logf("target is not a fresh Fugu install: %s", reason)
			}
		default:
			rep.ReplaceExisting = true
		}
	}

	est, err := estimateMigration(src, createOpts, preview, &o)
	if err != nil {
		return rep, err
	}
	rep.Estimate = est
	short := est.Short()
	if len(short) > 0 && rep.ReplaceExisting {
		short = append(short, "the existing Fugu data is moved aside, not deleted: remove it yourself first if you no longer need it")
	}

	if o.DryRun {
		rep.Plan = preview
		if o.Backup {
			rep.Backup = filepath.Join(o.BackupDir, "pufferpanel-pre-fugu-<timestamp>.tar.gz")
		}
		if len(preview.Conflicts) > 0 && !restoreOpts.Force {
			warn("target is not empty: %s (would need --force; it would be moved aside to <path>%s<timestamp>)", strings.Join(preview.Conflicts, ", "), replacedSuffix)
		}
		for _, sh := range short {
			warn("not enough disk space: %s", sh)
		}
		if rep.ServiceWasActive = o.serviceActive(rep); rep.ServiceWasActive && o.StopService {
			o.logf("would stop %s", o.ServiceName)
		}
		return rep, nil
	}

	// Refuse an unrelated, non-empty target before anything is written. The in-progress
	// state below turns the next run into a resume that replaces the target without
	// keeping it, so it must never exist for a target that was not cleared for use.
	if len(preview.Conflicts) > 0 && !restoreOpts.Force {
		return rep, fmt.Errorf("%w: %s\nThe Fugu target already contains data that does not come from an earlier run of this migration. Re-run with --force to replace it (it is moved aside to <path>%s<timestamp> first, nothing is deleted)",
			ErrTargetNotEmpty, strings.Join(preview.Conflicts, ", "), replacedSuffix)
	}
	if len(short) > 0 {
		return rep, fmt.Errorf("%w: %s; nothing was changed", ErrInsufficientSpace, strings.Join(short, "; "))
	}
	o.logf("copying %s (%d files and folders), estimated time %s", fmtBytes(est.Bytes), est.Files, FormatEstimate(est.Duration))

	// service handling
	rep.ServiceWasActive = o.serviceActive(rep)
	if rep.ServiceWasActive {
		if o.StopService {
			o.logf("stopping %s", o.ServiceName)
			if err := o.Systemctl("stop", o.ServiceName); err != nil {
				return rep, fmt.Errorf("stopping %s: %w", o.ServiceName, err)
			}
			rep.ServiceStopped = true
		} else {
			warn("%s is running: the database snapshot is consistent, but server files may change while they are copied (use --stop-service)", o.ServiceName)
		}
	}

	if o.Backup {
		if err := os.MkdirAll(o.BackupDir, 0700); err != nil {
			return rep, err
		}
		createOpts.Output = UniqueArchivePath(o.BackupDir, "pufferpanel-pre-fugu")
		o.logf("creating full backup %s", createOpts.Output)
		if _, err := Create(createOpts); err != nil {
			return rep, fmt.Errorf("backup failed, nothing was migrated: %w", err)
		}
		rep.Backup = createOpts.Output
	}

	started := time.Now().UTC()
	if state != nil && !state.StartedAt.IsZero() && resume {
		started = state.StartedAt
	}
	newState := &MigrationState{Status: MigrationInProgress, Source: src.ConfigPath, Backup: rep.Backup, StartedAt: started, ToolVersion: pufferpanel.Version}
	if err := writeMigrationState(rep.StatePath, newState); err != nil {
		return rep, err
	}

	var res *RestoreResult
	if o.Backup {
		restoreOpts.Archive = rep.Backup
		res, err = Restore(restoreOpts)
	} else {
		res, err = copyDirect(src, createOpts, restoreOpts, m, raw)
	}
	rep.Restore = res
	if res != nil {
		rep.Plan = res.Plan
	}
	if err != nil {
		if errors.Is(err, ErrTargetNotEmpty) {
			// nothing was written: forget the in-progress marker unless we are resuming
			if state == nil {
				_ = os.Remove(rep.StatePath)
			}
			return rep, fmt.Errorf("%w\nThe Fugu target already contains data that does not come from an earlier run of this migration. Re-run with --force to replace it (it is moved aside to <path>%s<timestamp> first, nothing is deleted)", err, replacedSuffix)
		}
		return rep, fmt.Errorf("copying data failed (re-run to resume; PufferPanel is untouched): %w", err)
	}

	if !o.SkipDBUpgrade && src.PanelEnabled && res.Plan.Layout != nil {
		l := res.Plan.Layout
		if l.DBDialect != "sqlite3" || l.SQLitePath != "" {
			o.logf("running database migrations")
			db, err := OpenDatabase(l)
			if err != nil {
				return rep, fmt.Errorf("opening migrated database: %w", err)
			}
			err = UpgradeDatabase(db, l.DBDialect)
			CloseDatabase(db)
			if err != nil {
				return rep, fmt.Errorf("database migration failed (re-run to resume; PufferPanel is untouched): %w", err)
			}
			rep.DBUpgraded = true
			if o.Owner != "" && l.SQLitePath != "" {
				if err := ChownPaths(o.Owner, l.SQLitePath, l.SQLitePath+"-wal", l.SQLitePath+"-shm"); err != nil {
					return rep, err
				}
			}
		}
	}

	// the state file may have been removed when the target was cleared
	newState.Status = MigrationComplete
	newState.CompletedAt = time.Now().UTC()
	if err := writeMigrationState(rep.StatePath, newState); err != nil {
		return rep, err
	}
	if o.Owner != "" {
		if err := ChownPaths(o.Owner, rep.StatePath); err != nil {
			return rep, err
		}
	}
	rep.State = newState
	return rep, nil
}

// serviceActive asks systemd whether the PufferPanel service runs, and records in rep
// whether systemctl is available at all.
func (o *MigrateOptions) serviceActive(rep *MigrateReport) bool {
	err := o.Systemctl("is-active", "--quiet", o.ServiceName)
	// inactive or unknown unit: systemctl ran but exited non-zero
	rep.ServiceKnown = err == nil || !errors.Is(err, exec.ErrNotFound)
	return err == nil
}

// copyDirect copies the installation straight into the target: the archive stream is
// extracted while it is produced and never written to disk, so the copy is the only
// space the migration needs. m and raw are the planned manifest and the source config.
func copyDirect(src *Layout, createOpts CreateOptions, restoreOpts RestoreOptions, m *Manifest, raw []byte) (*RestoreResult, error) {
	plan, err := BuildRestorePlan(&VerifyResult{Manifest: m, ConfigData: raw}, restoreOpts)
	if err != nil {
		return nil, err
	}
	if src.DBDialect != "sqlite3" {
		// an external database is shared, not copied
		createOpts.SkipDatabase = true
	}
	createOpts.directCopy = true
	scratchParent := restoreOpts.DataRoot
	if plan.Layout != nil {
		scratchParent = plan.Layout.DataRoot
	}
	stream := func(w io.Writer) error {
		// the database snapshot is taken on the target filesystem, inside the data root
		// that is being filled (and removed before the copy finishes)
		if err := os.MkdirAll(scratchParent, 0750); err != nil {
			return err
		}
		workDir, err := os.MkdirTemp(scratchParent, ".fugu-migrate-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(workDir)
		_, err = writeArchive(w, &createOpts, workDir, []string{workDir})
		return err
	}
	return restorePlan(restoreOpts, plan, restoreSource{stream: stream})
}

// Text renders a human-readable report including rollback instructions.
func (r *MigrateReport) Text() string {
	var b strings.Builder
	p := func(format string, args ...interface{}) { fmt.Fprintf(&b, format+"\n", args...) }
	switch {
	case r.AlreadyDone:
		p("Fugu migration: already complete, nothing to do.")
	case r.DryRun:
		p("Fugu migration: DRY RUN, nothing was changed.")
	case r.Resumed:
		p("Fugu migration: resumed and completed.")
	default:
		p("Fugu migration: completed.")
	}
	if r.Source != nil {
		p("")
		p("PufferPanel installation (left untouched):")
		p("  config:    %s", r.Source.ConfigPath)
		p("  data root: %s", r.Source.DataRoot)
		p("  logs:      %s", r.Source.Logs)
		p("  database:  %s %s", r.Source.DBDialect, firstNonEmpty(r.Source.SQLitePath, "(external)"))
		switch {
		case !r.ServiceKnown:
			p("  service:   %s (systemctl not available)", r.ServiceName)
		case r.ServiceStopped:
			p("  service:   %s.service was running and has been stopped", r.ServiceName)
		case r.ServiceWasActive:
			p("  service:   %s.service is running", r.ServiceName)
		default:
			p("  service:   %s.service is not running", r.ServiceName)
		}
	}
	if r.Plan != nil {
		p("")
		p("Fugu layout:")
		if r.Plan.ConfigPath != "" {
			p("  config:    %s", r.Plan.ConfigPath)
		}
		if r.Plan.Layout != nil {
			p("  data root: %s", r.Plan.Layout.DataRoot)
			p("  logs:      %s", r.Plan.Layout.Logs)
			p("  database:  %s %s", r.Plan.Layout.DBDialect, firstNonEmpty(r.Plan.Layout.SQLitePath, "(external, shared with PufferPanel)"))
		}
		for _, t := range r.Plan.Targets {
			if t.Skip != "" {
				p("  - %-16s skipped: %s", t.Component.Name, t.Skip)
			} else {
				p("  - %-16s %s -> %s", t.Component.Name, t.Component.SourcePath, t.Target)
			}
		}
		if len(r.Plan.ConfigChanges) > 0 {
			p("  config.json changes:")
			for _, c := range r.Plan.ConfigChanges {
				p("    %s: %q -> %q", c.Key, c.Old, c.New)
			}
		}
	}
	if r.ReplacedPristine {
		if r.DryRun {
			p("  the default files of the fresh Fugu package install would be replaced (no backup needed)")
		} else {
			p("  the default files of the fresh Fugu package install were replaced")
		}
	}
	if r.ReplaceExisting && r.DryRun {
		p("  the existing Fugu data would be moved aside to <path>%s<timestamp> (instant, nothing is deleted)", replacedSuffix)
	}
	if r.DBUpgraded {
		p("  database migrations applied")
	}
	if r.Estimate != nil && r.DryRun {
		p("")
		b.WriteString(r.Estimate.Text())
	}
	if r.Backup != "" {
		p("")
		if r.DryRun {
			p("Full backup of the PufferPanel installation (--backup): %s", r.Backup)
		} else {
			p("Full backup of the PufferPanel installation: %s", r.Backup)
		}
	} else if !r.DryRun && !r.AlreadyDone {
		p("")
		p("No backup was taken (pass --backup for one). PufferPanel's files were not modified,")
		p("so switching back with \"fugu rollback\" does not need one.")
	}
	if r.Restore != nil && len(r.Restore.MovedAside) > 0 {
		p("")
		p("The Fugu data that was replaced was moved aside, nothing was deleted:")
		var to []string
		for _, m := range r.Restore.MovedAside {
			p("  %s -> %s", m.From, m.To)
			to = append(to, m.To)
		}
		p("Delete it once you no longer need it:")
		p("  rm -rf -- %s", strings.Join(to, " "))
	}
	if r.Restore != nil && r.Restore.SafetyBackup != "" {
		p("Safety backup of the replaced Fugu data (it could not be moved aside): %s", r.Restore.SafetyBackup)
	}
	if len(r.Warnings) > 0 {
		p("")
		p("Warnings:")
		for _, w := range r.Warnings {
			p("  - %s", w)
		}
	}
	if !r.DryRun {
		p("")
		p("Next steps:")
		p("  systemctl disable --now %s   # if still enabled", r.ServiceName)
		p("  systemctl enable --now fugu")
		p("")
		p("Rollback (PufferPanel was not modified):")
		p("  systemctl disable --now fugu")
		p("  systemctl enable --now %s", r.ServiceName)
		if r.Backup != "" {
			p("  If the PufferPanel files were damaged later, restore them with:")
			p("  fugu backup restore %s --force", r.Backup)
		}
	}
	return b.String()
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

// packageDatabase returns the sqlite file the Fugu config at configPath uses (for a fresh
// package install /var/lib/fugu/database.db), or "" if there is none. The migrated config
// may keep the database somewhere else (PufferPanel installs with a relative
// "file:pufferpanel.db" end up with /etc/fugu/pufferpanel.db), and the package's own empty
// database must still count as a default file then.
func packageDatabase(configPath string) string {
	if _, err := os.Stat(configPath); err != nil {
		return ""
	}
	l, err := LoadLayout(configPath, "")
	if err != nil || l.DBDialect != "sqlite3" {
		return ""
	}
	return l.SQLitePath
}

// pristineTarget reports whether every conflicting path of plan only holds what a fresh
// install of the fugu package creates: the packaged config.json (no keys generated yet), a
// sqlite database without user data (plus the copies "db upgrade" leaves next to it),
// empty folders and copies of /etc/skel files. pkgDB is the database of the Fugu config
// being replaced, if it differs from the one in plan. reason names the first offending path.
func pristineTarget(plan *RestorePlan, pkgDB string) (ok bool, reason string) {
	l := plan.Layout
	if l == nil {
		return false, "no target layout"
	}
	dbs := []string{}
	for _, p := range []string{l.SQLitePath, pkgDB} {
		if p != "" && !slices.Contains(dbs, p) {
			dbs = append(dbs, p)
		}
	}
	for _, c := range plan.Conflicts {
		switch {
		case c == "database":
			return false, "the target database holds data"
		case c == plan.ConfigPath:
			if !pristineConfig(c) {
				return false, c + " has generated keys or node credentials"
			}
		case slices.Contains(dbs, c):
			if !pristineSQLite(c) {
				return false, c + " holds data"
			}
		default:
			if ok, reason := pristineDir(c, dbs); !ok {
				return false, reason
			}
		}
	}
	return true, ""
}

func pristineConfig(p string) bool {
	data, err := os.ReadFile(p)
	if err != nil {
		return false
	}
	cfg, err := ParseConfig(data)
	if err != nil {
		return false
	}
	for _, k := range []string{"panel.sessionKey", "panel.token", "daemon.auth.clientId", "daemon.auth.clientSecret"} {
		if cfg.GetString(k) != "" {
			return false
		}
	}
	return true
}

// pristineSQLite reports whether the sqlite file at p has no user data.
func pristineSQLite(p string) bool {
	if _, err := os.Stat(p); os.IsNotExist(err) {
		return true
	}
	db, err := openDatabaseForInspection(&Layout{DBDialect: "sqlite3", SQLitePath: p})
	if err != nil {
		return false
	}
	defer CloseDatabase(db)
	hasData, err := DatabaseHasData(db)
	return err == nil && !hasData
}

// isSQLiteCompanion reports whether name (relative to the database file name) is a sqlite
// side file ("-wal", "-shm", "-journal") or a copy made by "db upgrade" (".<n>.backup").
func isSQLiteCompanion(suffix string) (sideFile, upgradeCopy bool) {
	switch suffix {
	case "", "-wal", "-shm", "-journal":
		return true, false
	}
	if strings.HasPrefix(suffix, ".") && strings.HasSuffix(suffix, ".backup") {
		n := strings.TrimSuffix(strings.TrimPrefix(suffix, "."), ".backup")
		if n != "" && strings.Trim(n, "0123456789") == "" {
			return false, true
		}
	}
	return false, false
}

func pristineDir(dir string, dbs []string) (bool, string) {
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() {
		return false, dir + " is not a directory"
	}
	checked := map[string]bool{}
	reason := ""
	err = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if d.Type().IsRegular() {
			for _, db := range dbs {
				if !strings.HasPrefix(p, db) {
					continue
				}
				side, upgradeCopy := isSQLiteCompanion(strings.TrimPrefix(p, db))
				switch {
				case side:
					if !checked[db] {
						checked[db] = true
						if !pristineSQLite(db) {
							reason = db + " holds data"
							return filepath.SkipAll
						}
					}
					return nil
				case upgradeCopy:
					if !pristineSQLite(p) {
						reason = p + " holds data"
						return filepath.SkipAll
					}
					return nil
				}
			}
		}
		if filepath.Dir(p) == dir && d.Type().IsRegular() && sameAsSkel(p) {
			return nil
		}
		reason = p + " was not created by the fugu package"
		return filepath.SkipAll
	})
	if err != nil {
		return false, err.Error()
	}
	return reason == "", reason
}

// skelDir is where useradd takes the home directory skeleton from.
var skelDir = "/etc/skel"

func sameAsSkel(p string) bool {
	want, err := os.ReadFile(filepath.Join(skelDir, filepath.Base(p)))
	if err != nil {
		return false
	}
	got, err := os.ReadFile(p)
	return err == nil && string(got) == string(want)
}
