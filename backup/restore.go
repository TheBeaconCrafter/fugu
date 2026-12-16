package backup

import (
	"archive/tar"
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"gorm.io/gorm"
)

// ErrTargetNotEmpty is returned when a restore target holds data and Force is not set.
var ErrTargetNotEmpty = errors.New("restore target is not empty")

// RestoreOptions controls Restore.
type RestoreOptions struct {
	Archive string
	// TargetConfig is where config.json is written; defaults to the archived config path.
	TargetConfig string
	// DataRoot is the new daemon.data.root; defaults to the archived data root.
	DataRoot string
	// LogsDir / WebDir optionally move the logs folder / web files folder.
	LogsDir string
	WebDir  string
	// BaseDir for relative paths in the restored config; defaults to the target config dir.
	BaseDir string
	// ExtraMappings are additional absolute path prefix rewrites.
	ExtraMappings PathMapper
	// RelocateUnmapped moves absolute paths that no mapping covers under the new data root,
	// so that nothing is ever written into the source installation. It is implied whenever
	// the restore relocates the installation (different config path or data root);
	// restoring in place keeps every path.
	RelocateUnmapped bool

	Force  bool
	DryRun bool
	// SafetyBackupDir receives the automatic backup taken before a forced restore
	// replaces existing data. Defaults to the directory of the archive.
	SafetyBackupDir string
	// SkipSafetyBackup disables the automatic safety backup (internal use: migrate resuming
	// its own partial copy, or replacing the defaults of a fresh package install).
	SkipSafetyBackup bool
	// MoveAside renames paths that would be replaced to "<path>.replaced-<timestamp>"
	// instead of archiving and clearing them: instant, needs no space and deletes nothing.
	// A path that cannot be renamed (another filesystem) gets a safety backup instead.
	MoveAside bool
	// SkipDatabaseImport leaves an external (jsonl) database untouched.
	SkipDatabaseImport bool
	// Owner, "user" or "user:group", chowns everything restored.
	Owner string

	Log func(format string, args ...interface{})

	// preserveOwner applies the owners recorded in the archive (set by Restore when it
	// runs as root and no Owner is given).
	preserveOwner bool
}

func (o *RestoreOptions) logf(format string, args ...interface{}) {
	if o.Log != nil {
		o.Log(format, args...)
	}
}

// RestoreTarget maps an archive component to its destination.
type RestoreTarget struct {
	Component Component `json:"component"`
	Target    string    `json:"target"`
	// Skip explains why a component is not extracted ("" when it is).
	Skip string `json:"skip,omitempty"`
}

// ConfigChange is one rewritten config key.
type ConfigChange struct {
	Key string `json:"key"`
	Old string `json:"old"`
	New string `json:"new"`
}

// RestorePlan describes what Restore does (or would do with DryRun).
type RestorePlan struct {
	Manifest      *Manifest       `json:"manifest"`
	ConfigPath    string          `json:"configPath,omitempty"`
	Config        ConfigMap       `json:"-"`
	ConfigChanges []ConfigChange  `json:"configChanges,omitempty"`
	Mappings      PathMapper      `json:"mappings,omitempty"`
	Targets       []RestoreTarget `json:"targets"`
	Layout        *Layout         `json:"-"`
	LogsDir       string          `json:"logsDir,omitempty"`
	DatabaseNote  string          `json:"databaseNote,omitempty"`
	Conflicts     []string        `json:"conflicts,omitempty"`
	importDB      bool
	// configOwner is the archived owner of config.json (set during extraction)
	configOwner *owner
}

// owner is a numeric uid/gid pair.
type owner struct{ uid, gid int }

// RestoreResult is returned by Restore.
type RestoreResult struct {
	Plan         *RestorePlan
	SafetyBackup string
	// MovedAside lists the paths renamed out of the way (MoveAside).
	MovedAside []MovedPath
	Warnings   []string
	DryRun     bool
}

// Restore verifies the archive and restores it into the target layout.
func Restore(opts RestoreOptions) (*RestoreResult, error) {
	if opts.Archive == "" {
		return nil, errors.New("archive path required")
	}
	archive, err := filepath.Abs(opts.Archive)
	if err != nil {
		return nil, err
	}
	opts.logf("verifying %s", archive)
	vr, err := Verify(archive)
	if err != nil {
		return nil, err
	}
	plan, err := BuildRestorePlan(vr, opts)
	if err != nil {
		return nil, err
	}
	return restorePlan(opts, plan, restoreSource{archive: archive})
}

// restorePlan carries out plan, extracting the entries src supplies.
func restorePlan(opts RestoreOptions, plan *RestorePlan, src restoreSource) (*RestoreResult, error) {
	res := &RestoreResult{Plan: plan, DryRun: opts.DryRun}
	warn := func(format string, args ...interface{}) {
		msg := fmt.Sprintf(format, args...)
		res.Warnings = append(res.Warnings, msg)
		opts.logf("warning: %s", msg)
	}

	if len(plan.Conflicts) > 0 && !opts.Force {
		if opts.DryRun {
			return res, nil
		}
		return res, fmt.Errorf("%w (use --force to replace, a safety backup is taken first): %s", ErrTargetNotEmpty, strings.Join(plan.Conflicts, ", "))
	}
	if opts.DryRun {
		return res, nil
	}

	// folders around the restored data that this restore creates (and may therefore chown)
	var configDir string
	if plan.ConfigPath != "" {
		configDir = filepath.Dir(plan.ConfigPath)
	}
	var dataRoot string
	if plan.Layout != nil {
		dataRoot = plan.Layout.DataRoot
	}
	created := missingPaths(configDir, plan.LogsDir, dataRoot)
	opts.preserveOwner = opts.Owner == "" && canChown()

	// paths we are about to wipe
	var wipe []string
	for _, c := range plan.Conflicts {
		if c != "database" {
			wipe = append(wipe, c)
		}
	}
	for _, w := range wipe {
		if err := checkWipeAllowed(w); err != nil {
			return res, err
		}
		if _, inside := within(w, src.archive); src.archive != "" && inside {
			return res, fmt.Errorf("archive %s is inside restore target %s which would be replaced; move it first", src.archive, w)
		}
	}
	dirTargets := map[string]bool{}
	for _, t := range plan.Targets {
		if t.Component.Kind == TypeDir {
			dirTargets[t.Target] = true
		}
	}
	safetyDir := func() (string, error) {
		dir := opts.SafetyBackupDir
		if dir == "" {
			if src.archive == "" {
				return "", errors.New("no folder for the safety backup")
			}
			dir = filepath.Dir(src.archive)
		}
		dir, err := filepath.Abs(dir)
		if err != nil {
			return "", err
		}
		for _, w := range wipe {
			if _, inside := within(w, dir); inside {
				return "", fmt.Errorf("safety backup directory %s is inside restore target %s; choose another with --safety-dir", dir, w)
			}
		}
		return dir, nil
	}

	if len(plan.Conflicts) > 0 && opts.MoveAside && !opts.SkipSafetyBackup {
		// moving frees nothing: check the space first, so a refusal changes nothing
		if err := checkFreeSpace(plan, nil, dirTargets, opts.logf); err != nil {
			return res, err
		}
		moved, failed, err := moveAside(wipe, dirTargets, opts.logf)
		res.MovedAside = moved
		if err != nil {
			return res, err
		}
		dbConflict := false
		for _, c := range plan.Conflicts {
			dbConflict = dbConflict || c == "database"
		}
		dbMoved := plan.Layout != nil && plan.Layout.SQLitePath != "" && movedCovers(moved, plan.Layout.SQLitePath)
		if len(failed) > 0 || (dbConflict && !dbMoved) {
			dir, err := safetyDir()
			if err != nil {
				return res, err
			}
			var written []string
			out := UniqueArchivePath(dir, "fugu-safety")
			if len(failed) > 0 {
				opts.logf("cannot rename %s on its filesystem, writing a safety backup to %s instead", strings.Join(failed, ", "), out)
				if _, err := Create(CreateOptions{Output: out, Paths: failed, Log: opts.Log}); err != nil {
					return res, fmt.Errorf("safety backup failed, %s was not changed: %w", strings.Join(failed, ", "), err)
				}
				written = append(written, out)
			}
			if dbConflict && !dbMoved {
				out3 := strings.TrimSuffix(out, ".tar.gz") + "-database.tar.gz"
				opts.logf("target database holds data, writing a safety backup to %s", out3)
				if err := safetyBackupDatabase(plan, dir, out3, opts.Log); err != nil {
					return res, fmt.Errorf("safety backup of the database failed: %w", err)
				}
				written = append(written, out3)
			}
			res.SafetyBackup = strings.Join(written, ", ")
		}
		wipe = failed
	} else if len(plan.Conflicts) > 0 && !opts.SkipSafetyBackup {
		dir, err := safetyDir()
		if err != nil {
			return res, err
		}
		out := UniqueArchivePath(dir, "fugu-safety")
		opts.logf("target not empty, writing safety backup to %s", out)
		sopts := CreateOptions{Output: out, IncludeServers: true, IncludeBackups: true, IncludeCache: true, IncludeBinaries: true, Log: opts.Log}
		var written []string
		// the database the import replaces is the one of the restored config
		dbConflict := false
		for _, c := range plan.Conflicts {
			dbConflict = dbConflict || c == "database"
		}
		dbCovered := false
		if _, err := os.Stat(plan.ConfigPath); plan.ConfigPath != "" && err == nil {
			sopts.ConfigPath = plan.ConfigPath
			sopts.BaseDir = plan.Layout.BaseDir
			// the existing data may be laid out differently than the plan: archive the
			// conflicting paths too in case they are not referenced by the old config
			if _, err := Create(sopts); err != nil {
				return res, fmt.Errorf("safety backup failed, nothing was changed: %w", err)
			}
			written = append(written, out)
			if extra := pathsNotCoveredBy(plan.ConfigPath, plan.Layout.BaseDir, wipe); len(extra) > 0 {
				out2 := strings.TrimSuffix(out, ".tar.gz") + "-paths.tar.gz"
				if _, err := Create(CreateOptions{Output: out2, Paths: extra, Log: opts.Log}); err != nil {
					return res, fmt.Errorf("safety backup failed, nothing was changed: %w", err)
				}
				written = append(written, out2)
			}
			if old, err := LoadLayout(plan.ConfigPath, plan.Layout.BaseDir); err == nil && sameDatabase(old, plan.Layout) {
				dbCovered = true
			}
		} else if len(wipe) > 0 {
			sopts.Paths = wipe
			if _, err := Create(sopts); err != nil {
				return res, fmt.Errorf("safety backup failed, nothing was changed: %w", err)
			}
			written = append(written, out)
		}
		if dbConflict && !dbCovered {
			out3 := strings.TrimSuffix(out, ".tar.gz") + "-database.tar.gz"
			if err := safetyBackupDatabase(plan, dir, out3, opts.Log); err != nil {
				return res, fmt.Errorf("safety backup of the database failed, nothing was changed: %w", err)
			}
			written = append(written, out3)
		}
		res.SafetyBackup = strings.Join(written, ", ")
		if err := checkFreeSpace(plan, wipe, dirTargets, opts.logf); err != nil {
			return res, err
		}
	} else if err := checkFreeSpace(plan, wipe, dirTargets, opts.logf); err != nil {
		return res, err
	}
	for _, w := range wipe {
		opts.logf("clearing %s", w)
		if err := clearPath(w, dirTargets[w]); err != nil {
			return res, err
		}
	}

	if err := extract(src, plan, &opts, warn); err != nil {
		return res, err
	}

	// write the rewritten config
	if plan.ConfigPath != "" && plan.Config != nil {
		if err := writeConfig(plan.ConfigPath, plan.Config); err != nil {
			return res, err
		}
		if plan.LogsDir != "" {
			if err := os.MkdirAll(plan.LogsDir, 0750); err != nil {
				return res, err
			}
		}
	}

	if plan.importDB {
		if src.archive == "" {
			return res, errors.New("importing a database export needs an archive")
		}
		if err := importDatabase(src.archive, plan, &opts); err != nil {
			return res, fmt.Errorf("database import failed: %w", err)
		}
	}

	if opts.Owner != "" {
		if err := chownTargets(plan, opts.Owner, created); err != nil {
			return res, err
		}
	} else if opts.preserveOwner {
		if err := chownGenerated(plan, created); err != nil {
			return res, err
		}
	}
	return res, nil
}

// missingPaths returns the subset of paths that do not exist yet.
func missingPaths(paths ...string) map[string]bool {
	out := map[string]bool{}
	for _, p := range paths {
		if p == "" {
			continue
		}
		if _, err := os.Lstat(p); os.IsNotExist(err) {
			out[p] = true
		}
	}
	return out
}

// sameDatabase reports whether two layouts use the same database.
func sameDatabase(a, b *Layout) bool {
	if a.DBDialect != b.DBDialect {
		return false
	}
	if a.DBDialect == "sqlite3" {
		return a.SQLitePath == b.SQLitePath
	}
	return a.DBURL == b.DBURL
}

// safetyBackupDatabase archives the database the restore is about to replace, together
// with the config that points at it (recorded at the restore's config path), so that
// restoring the safety backup in place brings the database back.
func safetyBackupDatabase(plan *RestorePlan, dir, out string, log func(string, ...interface{})) error {
	data, err := plan.Config.Marshal()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".fugu-safety-config-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	_, err = Create(CreateOptions{
		ConfigPath: tmp.Name(), BaseDir: plan.Layout.BaseDir, Output: out,
		databaseOnly: true, recordConfigPath: plan.ConfigPath, Log: log,
	})
	return err
}

// BuildRestorePlan computes targets, config rewrites and conflicts without changing anything.
func BuildRestorePlan(vr *VerifyResult, opts RestoreOptions) (*RestorePlan, error) {
	m := vr.Manifest
	plan := &RestorePlan{Manifest: m}
	mapper := append(PathMapper{}, opts.ExtraMappings...)

	cfgComp, hasConfig := m.ComponentByRole(RoleConfig)
	if !hasConfig {
		// generic path archive (e.g. a safety backup): restore every component to its
		// (optionally remapped) original location
		plan.Mappings = mapper
		for _, c := range m.Components {
			if c.Role != RoleGenericDir {
				// only "path" components carry a validated absolute source path
				plan.Targets = append(plan.Targets, RestoreTarget{Component: c, Skip: "role " + c.Role + " has no target in an archive without config.json"})
				continue
			}
			t, _ := mapper.Rewrite(c.SourcePath)
			plan.Targets = append(plan.Targets, RestoreTarget{Component: c, Target: t})
		}
		if err := checkTargets(plan.Targets); err != nil {
			return nil, err
		}
		plan.Conflicts = findConflicts(plan.Targets)
		return plan, nil
	}
	if vr.ConfigData == nil {
		return nil, invalid("config component %s has no data", cfgComp.Name)
	}
	oldCfg, err := ParseConfig(vr.ConfigData)
	if err != nil {
		return nil, err
	}
	oldConfigPath := m.ConfigPath
	if oldConfigPath == "" {
		oldConfigPath = cfgComp.SourcePath
	}
	oldL, err := ResolveLayout(oldCfg, oldConfigPath, m.BaseDir)
	if err != nil {
		return nil, err
	}

	newConfigPath := oldConfigPath
	if opts.TargetConfig != "" {
		if newConfigPath, err = filepath.Abs(opts.TargetConfig); err != nil {
			return nil, err
		}
	}
	newBase := opts.BaseDir
	if newBase == "" {
		if oldL.BaseDir == filepath.Dir(oldL.ConfigPath) {
			newBase = filepath.Dir(newConfigPath)
		} else {
			newBase = oldL.BaseDir
		}
	}
	if newBase, err = filepath.Abs(newBase); err != nil {
		return nil, err
	}
	newRoot := oldL.DataRoot
	if opts.DataRoot != "" {
		if newRoot, err = filepath.Abs(opts.DataRoot); err != nil {
			return nil, err
		}
	}

	mapper = append(mapper,
		PathMapping{From: oldL.DataRoot, To: newRoot},
		PathMapping{From: filepath.Dir(oldL.ConfigPath), To: filepath.Dir(newConfigPath)},
	)
	if oldL.BaseDir != filepath.Dir(oldL.ConfigPath) {
		mapper = append(mapper, PathMapping{From: oldL.BaseDir, To: newBase})
	}
	// explicitly requested locations, applied even when config.json relies on defaults
	explicit := map[string]string{}
	if opts.LogsDir != "" {
		abs, err := filepath.Abs(opts.LogsDir)
		if err != nil {
			return nil, err
		}
		mapper = append(mapper, PathMapping{From: oldL.Logs, To: abs})
		explicit[KeyLogs] = abs
	}
	if opts.WebDir != "" {
		abs, err := filepath.Abs(opts.WebDir)
		if err != nil {
			return nil, err
		}
		mapper = append(mapper, PathMapping{From: oldL.WebFiles, To: abs})
		explicit[KeyWebFiles] = abs
	}
	plan.Mappings = mapper
	relocateUnmapped := opts.RelocateUnmapped || newRoot != oldL.DataRoot || newConfigPath != oldL.ConfigPath

	newCfg := oldCfg.Clone()
	setPath := func(key, newValue string) {
		old := oldCfg.GetString(key)
		if old != newValue {
			newCfg.Set(key, newValue)
			plan.ConfigChanges = append(plan.ConfigChanges, ConfigChange{Key: key, Old: old, New: newValue})
		}
	}
	setPath(KeyDataRoot, newRoot)

	relocate := map[string]string{
		KeyServers: "servers", KeyBackups: "backups", KeyCache: "cache", KeyBinaries: "binaries",
		KeySftpKey: "sftp.key", KeyWebFiles: "www", KeyEmailTemplates: "email-templates", KeyLogs: "logs",
	}
	oldPaths := map[string]string{
		KeyServers: oldL.Servers, KeyBackups: oldL.Backups, KeyCache: oldL.Cache, KeyBinaries: oldL.Binaries,
		KeySftpKey: oldL.SftpKey, KeyWebFiles: oldL.WebFiles, KeyEmailTemplates: oldL.EmailTemplates, KeyLogs: oldL.Logs,
	}
	for _, key := range sortedKeys(oldPaths) {
		if v, ok := explicit[key]; ok {
			setPath(key, v)
			continue
		}
		raw := oldCfg.GetString(key)
		if raw == "" || !filepath.IsAbs(raw) {
			continue // relative (or default) values follow the new root / base dir automatically
		}
		if _, insideRoot := within(oldL.DataRoot, oldPaths[key]); insideRoot && dataFolderKeys[key] {
			// absolute path inside the old data root
			nv, _ := mapper.Rewrite(oldPaths[key])
			setPath(key, nv)
			continue
		}
		nv, ok := mapper.Rewrite(oldPaths[key])
		if !ok && relocateUnmapped {
			nv = filepath.Join(newRoot, relocate[key])
		}
		setPath(key, nv)
	}
	if oldL.SQLitePath != "" {
		_, p, _ := splitSQLiteURL(oldL.DBURL)
		if filepath.IsAbs(p) {
			nv, ok := mapper.Rewrite(oldL.SQLitePath)
			if !ok && relocateUnmapped {
				nv = filepath.Join(newRoot, filepath.Base(oldL.SQLitePath))
			}
			if nv != oldL.SQLitePath {
				setPath(KeyDBURL, ReplaceSQLitePath(oldL.DBURL, nv))
			}
		}
	}

	newL, err := ResolveLayout(newCfg, newConfigPath, newBase)
	if err != nil {
		return nil, err
	}
	plan.Layout = newL
	plan.Config = newCfg
	plan.ConfigPath = newConfigPath
	plan.LogsDir = newL.Logs

	for _, c := range m.Components {
		t := RestoreTarget{Component: c}
		switch c.Role {
		case RoleConfig:
			t.Target = newConfigPath
		case RoleDataRoot:
			t.Target = newL.DataRoot
		case RoleServers:
			t.Target = newL.Servers
		case RoleBackups:
			t.Target = newL.Backups
		case RoleCache:
			t.Target = newL.Cache
		case RoleBinaries:
			t.Target = newL.Binaries
		case RoleSftpKey:
			t.Target = newL.SftpKey
		case RoleWeb:
			t.Target = newL.WebFiles
		case RoleEmail:
			t.Target = newL.EmailTemplates
			if t.Target == "" {
				t.Skip = "email template folder not configured"
			}
		case RoleDBSQLite:
			if newL.DBDialect != "sqlite3" || newL.SQLitePath == "" {
				return nil, fmt.Errorf("archive contains a sqlite database but the target config uses %s", newL.DBDialect)
			}
			t.Target = newL.SQLitePath
		case RoleDBJSONL:
			t.Target = "(imported into " + newL.DBDialect + " database)"
			if opts.SkipDatabaseImport {
				t.Skip = "database import skipped on request"
				plan.DatabaseNote = "database left untouched (import skipped); the config still points at " + newL.DBDialect
			} else {
				plan.importDB = true
			}
		case RoleGenericDir:
			t.Target, _ = mapper.Rewrite(c.SourcePath)
		default:
			t.Skip = "unknown component role " + c.Role
		}
		plan.Targets = append(plan.Targets, t)
	}
	if err := checkTargets(plan.Targets); err != nil {
		return nil, err
	}
	plan.Conflicts = findConflicts(plan.Targets)

	if plan.importDB {
		hasData, err := targetDatabaseHasData(newL)
		if err != nil {
			return nil, fmt.Errorf("checking target database: %w", err)
		}
		if hasData {
			plan.Conflicts = append(plan.Conflicts, "database")
		}
	}
	return plan, nil
}

// checkTargets refuses to extract a directory component straight into a system folder
// such as /, /etc or /var/lib (a backup's folders always live below those).
func checkTargets(targets []RestoreTarget) error {
	for _, t := range targets {
		if t.Skip != "" || t.Component.Role == RoleDBJSONL {
			continue
		}
		if !filepath.IsAbs(t.Target) {
			return fmt.Errorf("restore target %q of %s is not absolute", t.Target, t.Component.Name)
		}
		if t.Component.Kind == TypeDir && protectedPaths[filepath.Clean(t.Target)] {
			return fmt.Errorf("refusing to restore %s into system folder %s", t.Component.Name, t.Target)
		}
	}
	return nil
}

func targetDatabaseHasData(l *Layout) (bool, error) {
	if l.DBDialect == "sqlite3" {
		if l.SQLitePath == "" {
			return false, nil
		}
		if _, err := os.Stat(l.SQLitePath); os.IsNotExist(err) {
			return false, nil
		}
	}
	db, err := openDatabaseForInspection(l)
	if err != nil {
		return false, err
	}
	defer CloseDatabase(db)
	return DatabaseHasData(db)
}

func findConflicts(targets []RestoreTarget) []string {
	var out []string
	seen := map[string]bool{}
	for _, t := range targets {
		if t.Skip != "" || t.Component.Role == RoleDBJSONL || t.Target == "" {
			continue
		}
		if seen[t.Target] {
			continue
		}
		seen[t.Target] = true
		fi, err := os.Lstat(t.Target)
		if err != nil {
			continue
		}
		if fi.Mode()&os.ModeSymlink != 0 && t.Component.Kind == TypeDir {
			// a folder that is a symlink (e.g. a data root on another disk) is restored
			// into, so what matters is the folder it points to
			if st, err := os.Stat(t.Target); err == nil && st.IsDir() {
				fi = st
			}
		}
		if !fi.IsDir() {
			out = append(out, t.Target)
			continue
		}
		entries, err := os.ReadDir(t.Target)
		if err != nil || len(entries) > 0 {
			out = append(out, t.Target)
		}
	}
	return out
}

func pathsNotCoveredBy(configPath, baseDir string, paths []string) []string {
	l, err := LoadLayout(configPath, baseDir)
	if err != nil {
		return paths
	}
	covered := []string{l.ConfigPath, l.DataRoot, l.Servers, l.Backups, l.Cache, l.Binaries, l.SftpKey, l.WebFiles}
	if l.EmailTemplates != "" {
		covered = append(covered, l.EmailTemplates)
	}
	if l.SQLitePath != "" {
		covered = append(covered, l.SQLitePath)
	}
	var out []string
	for _, p := range paths {
		ok := false
		for _, c := range covered {
			if _, in := within(c, p); in {
				ok = true
				break
			}
		}
		if !ok {
			out = append(out, p)
		}
	}
	return out
}

var protectedPaths = map[string]bool{
	"/": true, "/bin": true, "/boot": true, "/dev": true, "/etc": true, "/home": true, "/lib": true,
	"/lib64": true, "/opt": true, "/proc": true, "/root": true, "/run": true, "/sbin": true, "/srv": true,
	"/sys": true, "/tmp": true, "/usr": true, "/var": true, "/var/lib": true, "/var/log": true,
	"/var/www": true, "/usr/local": true, "/mnt": true, "/media": true,
}

// UniqueArchivePath returns <dir>/<prefix>-<UTC timestamp>.tar.gz, adding a counter when
// such a file already exists.
func UniqueArchivePath(dir, prefix string) string {
	stamp := time.Now().UTC().Format("20060102T150405Z")
	p := filepath.Join(dir, fmt.Sprintf("%s-%s.tar.gz", prefix, stamp))
	for i := 1; ; i++ {
		if _, err := os.Lstat(p); os.IsNotExist(err) {
			return p
		}
		p = filepath.Join(dir, fmt.Sprintf("%s-%s-%d.tar.gz", prefix, stamp, i))
	}
}

func checkWipeAllowed(p string) error {
	p = filepath.Clean(p)
	if !filepath.IsAbs(p) || protectedPaths[p] {
		return fmt.Errorf("refusing to replace contents of %s", p)
	}
	// clearPath empties the folder a symlink points to, so check that one as well
	if real, err := filepath.EvalSymlinks(p); err == nil && protectedPaths[filepath.Clean(real)] {
		return fmt.Errorf("refusing to replace contents of %s (a link to %s)", p, real)
	}
	return nil
}

// clearPath removes a file, or the contents of a directory (keeping the directory itself).
// A symlink to a directory is kept and the directory it points to is emptied, so a data
// root living on another disk stays there.
func clearPath(p string, followDirLink bool) error {
	fi, err := os.Lstat(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 && followDirLink {
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			fi = st
		}
	}
	if !fi.IsDir() {
		return os.Remove(p)
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(p, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

func writeConfig(p string, cfg ConfigMap) error {
	data, err := cfg.Marshal()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".config-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		return err
	}
	return syncDir(filepath.Dir(p))
}

// syncDir makes a rename or file creation in dir durable.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	if err := d.Sync(); err != nil && !errors.Is(err, os.ErrInvalid) {
		return err
	}
	return nil
}

type pendingDir struct {
	root  *os.Root
	rel   string
	full  string
	mode  os.FileMode
	mtime time.Time
}

type createdLink struct {
	full, link, compRoot string
}

// fileMode converts archived permission bits. setuid/setgid are never restored.
func fileMode(m int64) os.FileMode {
	mode := os.FileMode(m) & os.ModePerm
	if m&01000 != 0 {
		mode |= os.ModeSticky
	}
	return mode
}

// restoreSource supplies the tar entries Restore extracts: a verified archive file, or a
// stream produced while it is read (a direct copy that never writes an archive to disk).
type restoreSource struct {
	// archive is the verified archive; empty for a stream.
	archive string
	// stream writes an uncompressed archive (marker first) to w.
	stream func(w io.Writer) error
}

// errStreamClosed stops a stream producer when the reader gives up early.
var errStreamClosed = errors.New("copy stream closed")

// open returns a tar reader positioned after the marker, and a close function that
// waits for a stream producer and returns its error.
func (s restoreSource) open() (*tar.Reader, func() error, error) {
	if s.stream == nil {
		a, err := openArchive(s.archive)
		if err != nil {
			return nil, nil, err
		}
		if err := a.readMarker(); err != nil {
			_ = a.Close()
			return nil, nil, err
		}
		return a.tr, a.Close, nil
	}
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		bw := bufio.NewWriterSize(pw, 1<<20)
		err := s.stream(bw)
		if err == nil {
			err = bw.Flush()
		}
		_ = pw.CloseWithError(err)
		done <- err
	}()
	closeFn := func() error {
		_ = pr.CloseWithError(errStreamClosed)
		if err := <-done; err != nil && !errors.Is(err, errStreamClosed) {
			return err
		}
		return nil
	}
	tr := tar.NewReader(bufio.NewReaderSize(pr, 1<<20))
	if err := readMarker(tr); err != nil {
		if perr := closeFn(); perr != nil {
			return nil, nil, perr
		}
		return nil, nil, err
	}
	return tr, closeFn, nil
}

func extract(src restoreSource, plan *RestorePlan, opts *RestoreOptions, warn func(string, ...interface{})) error {
	// a stream is produced by this process from the source installation while it is read:
	// there is no manifest to check the entries against (the safety checks on names,
	// symlinks and link targets still apply)
	trusted := src.stream != nil
	targets := map[string]RestoreTarget{}
	for _, t := range plan.Targets {
		targets[t.Component.Name] = t
	}
	expected := map[string]Entry{}
	for _, e := range plan.Manifest.Entries {
		expected[e.Path] = e
	}

	tr, closeSrc, err := src.open()
	if err != nil {
		return err
	}
	defer func() {
		if closeSrc != nil {
			_ = closeSrc()
		}
	}()

	roots := map[string]*os.Root{}
	defer func() {
		for _, r := range roots {
			_ = r.Close()
		}
	}()
	openRoot := func(dir string) (*os.Root, error) {
		if r, ok := roots[dir]; ok {
			return r, nil
		}
		if err := os.MkdirAll(dir, 0750); err != nil {
			return nil, err
		}
		r, err := os.OpenRoot(dir)
		if err != nil {
			return nil, err
		}
		roots[dir] = r
		return r, nil
	}

	var dirs []pendingDir
	var links []createdLink
	owners := map[string]int{}
	lookupID := func(kind, name string, fallback int) int {
		if name == "" {
			return fallback
		}
		key := kind + ":" + name
		if id, ok := owners[key]; ok {
			return id
		}
		id := fallback
		if kind == "u" {
			if u, err := user.Lookup(name); err == nil {
				if n, err := strconv.Atoi(u.Uid); err == nil {
					id = n
				}
			}
		} else if g, err := user.LookupGroup(name); err == nil {
			if n, err := strconv.Atoi(g.Gid); err == nil {
				id = n
			}
		}
		owners[key] = id
		return id
	}
	// archived owner of an entry: by name when that user exists here, else by number (like tar)
	entryOwner := func(hdr *tar.Header) owner {
		return owner{uid: lookupID("u", hdr.Uname, hdr.Uid), gid: lookupID("g", hdr.Gname, hdr.Gid)}
	}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			err = closeSrc()
			closeSrc = nil
			if err != nil {
				return fmt.Errorf("reading the source: %w", err)
			}
			break
		}
		if err != nil {
			return fmt.Errorf("reading archive: %w", err)
		}
		if hdr.Name == ManifestName {
			continue
		}
		name, err := ValidateEntryName(hdr.Name)
		if err != nil {
			return err
		}
		exp, ok := expected[name]
		if !ok && !trusted {
			return invalid("entry %s not in manifest (archive changed since verification?)", name)
		}
		compName, rel := splitComponent(name)
		t, ok := targets[compName]
		if !ok {
			return invalid("entry %s belongs to unknown component", name)
		}
		if t.Component.Role == RoleConfig && t.Skip == "" && hdr.Typeflag == tar.TypeReg {
			o := entryOwner(hdr)
			plan.configOwner = &o
		}
		if t.Skip != "" || t.Component.Role == RoleConfig || t.Component.Role == RoleDBJSONL {
			continue
		}

		var root *os.Root
		var relPath string
		var compRoot string
		if t.Component.Kind == TypeFile {
			compRoot = filepath.Dir(t.Target)
			root, err = openRoot(compRoot)
			relPath = filepath.Base(t.Target)
		} else {
			compRoot = t.Target
			root, err = openRoot(compRoot)
			relPath = filepath.FromSlash(rel)
			if rel == "" {
				relPath = "."
			}
		}
		if err != nil {
			return err
		}
		full := filepath.Join(compRoot, relPath)

		typ, err := entryType(hdr)
		if err != nil {
			return err
		}
		if !trusted && typ != exp.Type {
			return invalid("entry %s type changed since verification", name)
		}
		if t.Component.Kind == TypeFile && typ != TypeFile {
			return invalid("file component %s cannot contain %s entry %s", t.Component.Name, typ, name)
		}
		switch typ {
		case TypeDir:
			if relPath != "." {
				if err := root.MkdirAll(relPath, 0700); err != nil {
					return err
				}
			}
			dirs = append(dirs, pendingDir{root: root, rel: relPath, full: full, mode: fileMode(hdr.Mode), mtime: hdr.ModTime})
			if opts.preserveOwner {
				o := entryOwner(hdr)
				if err := root.Lchown(relPath, o.uid, o.gid); err != nil {
					return err
				}
			}
		case TypeFile:
			if d := filepath.Dir(relPath); d != "." {
				if err := root.MkdirAll(d, 0750); err != nil {
					return err
				}
			}
			if fi, err := root.Lstat(relPath); err == nil {
				if fi.IsDir() {
					return fmt.Errorf("cannot restore file %s: a directory exists there", full)
				}
				if err := root.Remove(relPath); err != nil {
					return err
				}
			}
			if t.Component.Role == RoleDBSQLite {
				// a stale write-ahead log next to the restored file would be replayed
				// into it by sqlite and corrupt it
				for _, suffix := range []string{"-wal", "-shm", "-journal"} {
					if _, err := root.Lstat(relPath + suffix); err == nil {
						if err := root.Remove(relPath + suffix); err != nil {
							return err
						}
					}
				}
			}
			mode := fileMode(hdr.Mode)
			f, err := root.OpenFile(relPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				return err
			}
			h := sha256.New()
			var w io.Writer = f
			if !trusted {
				w = io.MultiWriter(f, h)
			}
			n, err := io.Copy(w, tr)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return fmt.Errorf("writing %s: %w", full, err)
			}
			if !trusted && (n != exp.Size || !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), exp.SHA256)) {
				return invalid("checksum mismatch while extracting %s (archive changed since verification?)", name)
			}
			if err := root.Chmod(relPath, mode); err != nil {
				return err
			}
			if err := root.Chtimes(relPath, hdr.ModTime, hdr.ModTime); err != nil {
				return err
			}
			if opts.preserveOwner {
				o := entryOwner(hdr)
				if err := root.Lchown(relPath, o.uid, o.gid); err != nil {
					return err
				}
				// chown clears setuid/setgid, but those are never restored anyway; the
				// sticky bit and permissions survive
			}
		case TypeSymlink:
			if !trusted && hdr.Linkname != exp.Link {
				return invalid("symlink %s changed since verification", name)
			}
			if err := ValidateSymlink(rel, hdr.Linkname); err != nil {
				return err
			}
			if d := filepath.Dir(relPath); d != "." {
				if err := root.MkdirAll(d, 0750); err != nil {
					return err
				}
			}
			if _, err := root.Lstat(relPath); err == nil {
				if err := root.Remove(relPath); err != nil {
					return err
				}
			}
			if err := root.Symlink(filepath.FromSlash(hdr.Linkname), relPath); err != nil {
				return err
			}
			links = append(links, createdLink{full: full, link: hdr.Linkname, compRoot: compRoot})
			if opts.preserveOwner {
				o := entryOwner(hdr)
				if err := root.Lchown(relPath, o.uid, o.gid); err != nil {
					return err
				}
			}
		}
	}

	// everything extracted must be on disk before config.json pointing at it is written
	for _, r := range roots {
		if err := syncFilesystem(r); err != nil {
			return fmt.Errorf("flushing restored data to disk: %w", err)
		}
	}

	// symlink chains can escape even when every single link stays inside lexically;
	// check what the created links actually resolve to
	for _, l := range links {
		if err := checkLinkInside(l); err != nil {
			_ = os.Remove(l.full)
			return err
		}
	}

	// apply directory modes and mtimes deepest first, after their contents were written
	sort.SliceStable(dirs, func(i, j int) bool { return len(dirs[i].full) > len(dirs[j].full) })
	for _, d := range dirs {
		if err := d.root.Chmod(d.rel, d.mode); err != nil {
			return err
		}
		if err := d.root.Chtimes(d.rel, d.mtime, d.mtime); err != nil {
			warn("could not set mtime of %s: %v", d.full, err)
		}
	}
	return nil
}

func checkLinkInside(l createdLink) error {
	rootReal, err := filepath.EvalSymlinks(l.compRoot)
	if err != nil {
		return err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(l.full))
	if err != nil {
		return err
	}
	if _, ok := within(rootReal, parent); !ok {
		return fmt.Errorf("%w: symlink %s parent resolves outside of %s", ErrUnsafePath, l.full, l.compRoot)
	}
	if filepath.IsAbs(l.link) || strings.HasPrefix(l.link, "\\") {
		return fmt.Errorf("%w: absolute symlink %s -> %s", ErrUnsafePath, l.full, l.link)
	}

	// Walk the link target component-by-component, expanding intermediate symlinks on disk
	// even when the final target does not exist (dangling link chains).
	const maxSymlinkHops = 40
	cur := parent
	queue := strings.Split(filepath.ToSlash(l.link), "/")
	hops := 0
	for len(queue) > 0 {
		seg := queue[0]
		queue = queue[1:]
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			if cur == rootReal {
				return fmt.Errorf("%w: symlink %s resolves outside of %s", ErrUnsafePath, l.full, l.compRoot)
			}
			cur = filepath.Dir(cur)
			if _, ok := within(rootReal, cur); !ok {
				return fmt.Errorf("%w: symlink %s resolves outside of %s", ErrUnsafePath, l.full, l.compRoot)
			}
			continue
		}
		next := filepath.Join(cur, seg)
		fi, lerr := os.Lstat(next)
		if lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
			hops++
			if hops > maxSymlinkHops {
				return fmt.Errorf("%w: symlink loop at %s", ErrUnsafePath, l.full)
			}
			target, rerr := os.Readlink(next)
			if rerr != nil {
				return rerr
			}
			if filepath.IsAbs(target) || strings.HasPrefix(target, "\\") {
				return fmt.Errorf("%w: symlink %s resolves through absolute link %s", ErrUnsafePath, l.full, target)
			}
			parts := strings.Split(filepath.ToSlash(target), "/")
			queue = append(parts, queue...)
			continue
		}
		cur = next
	}
	if _, ok := within(rootReal, cur); !ok {
		return fmt.Errorf("%w: symlink %s resolves outside of %s", ErrUnsafePath, l.full, l.compRoot)
	}
	return nil
}

// importDatabase extracts the jsonl export to a scratch dir and loads it into the target DB.
func importDatabase(archive string, plan *RestorePlan, opts *RestoreOptions) error {
	comp, ok := plan.Manifest.ComponentByRole(RoleDBJSONL)
	if !ok {
		return nil
	}
	scratchParent := plan.Layout.DataRoot
	if err := os.MkdirAll(scratchParent, 0750); err != nil {
		return err
	}
	scratch, err := os.MkdirTemp(scratchParent, ".fugu-restore-db-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	if err := extractComponentTo(archive, comp.Name, scratch); err != nil {
		return err
	}

	l := plan.Layout
	if l.DBDialect == "sqlite3" && l.SQLitePath != "" {
		if err := os.MkdirAll(filepath.Dir(l.SQLitePath), 0750); err != nil {
			return err
		}
	}
	db, err := OpenDatabase(l)
	if err != nil {
		return err
	}
	defer CloseDatabase(db)
	opts.logf("creating schema in target %s database", l.DBDialect)
	if err := UpgradeDatabase(db, l.DBDialect); err != nil {
		return err
	}
	if err := ImportJSONL(db, scratch, opts.Log); err != nil {
		return err
	}
	// apply migrations newer than the archive
	return UpgradeDatabase(db, l.DBDialect)
}

// UpgradeDatabase runs the regular schema migrations (database.Upgrade) on db. The
// migration code consults the global config for the dialect, so it is set first.
func UpgradeDatabase(db *gorm.DB, dialect string) error {
	if config.DatabaseDialect.Value() != dialect {
		if err := config.DatabaseDialect.Set(dialect, false); err != nil {
			return err
		}
	}
	return database.Upgrade(db, false)
}

func extractComponentTo(archive, compName, dir string) error {
	a, err := openArchive(archive)
	if err != nil {
		return err
	}
	defer a.Close()
	if err := a.readMarker(); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for {
		hdr, err := a.tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if hdr.Name == ManifestName {
			continue
		}
		name, err := ValidateEntryName(hdr.Name)
		if err != nil {
			return err
		}
		c, rel := splitComponent(name)
		if c != compName || rel == "" || hdr.Typeflag != tar.TypeReg || strings.Contains(rel, "/") {
			continue
		}
		f, err := root.OpenFile(path.Base(rel), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, a.tr)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
}

// ParseOwner resolves "user" or "user:group" to numeric ids.
func ParseOwner(owner string) (int, int, error) {
	userName, groupName, hasGroup := strings.Cut(owner, ":")
	u, err := user.Lookup(userName)
	if err != nil {
		if id, perr := strconv.Atoi(userName); perr == nil {
			u = &user.User{Uid: strconv.Itoa(id), Gid: strconv.Itoa(id)}
		} else {
			return 0, 0, err
		}
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return 0, 0, err
	}
	gid, err := strconv.Atoi(u.Gid)
	if err != nil {
		return 0, 0, err
	}
	if hasGroup && groupName != "" {
		g, err := user.LookupGroup(groupName)
		if err != nil {
			id, perr := strconv.Atoi(groupName)
			if perr != nil {
				return 0, 0, err
			}
			gid = id
		} else if gid, err = strconv.Atoi(g.Gid); err != nil {
			return 0, 0, err
		}
	}
	return uid, gid, nil
}

// chownTargets gives everything the restore wrote to owner. Restored components are
// chowned recursively (they were empty or cleared before); the config file and database
// files individually; the folders around them (config, logs, data root) only when this
// restore created them, so that e.g. --target-config /etc/config.json never hands /etc
// to the service user. System folders are never chowned.
func chownTargets(plan *RestorePlan, ownerSpec string, created map[string]bool) error {
	uid, gid, err := ParseOwner(ownerSpec)
	if err != nil {
		return fmt.Errorf("resolving owner %q: %w", ownerSpec, err)
	}
	var recursive, single []string
	for _, t := range plan.Targets {
		if t.Skip == "" && t.Component.Role != RoleDBJSONL && t.Target != "" {
			p := t.Target
			if t.Component.Kind == TypeDir {
				// restored into the folder a symlinked target points at (WalkDir would
				// stop at the link)
				if real, err := filepath.EvalSymlinks(p); err == nil {
					p = real
				}
			}
			recursive = append(recursive, p)
		}
	}
	single = append(single, generatedFiles(plan)...)
	for p := range created {
		single = append(single, p)
	}
	if err := chownPaths(uid, gid, recursive); err != nil {
		return err
	}
	return chownSingle(uid, gid, single)
}

// generatedFiles lists files the restore writes itself rather than extracts.
func generatedFiles(plan *RestorePlan) []string {
	var out []string
	if plan.ConfigPath != "" {
		out = append(out, plan.ConfigPath)
	}
	if plan.Layout != nil && plan.Layout.SQLitePath != "" {
		for _, s := range []string{"", "-wal", "-shm"} {
			out = append(out, plan.Layout.SQLitePath+s)
		}
	}
	return out
}

// chownGenerated is used when archived owners are applied: files and folders the restore
// generated itself get the archived owner of config.json (the config) or of the restored
// data root (database import, created config/logs folders), which is the service user.
func chownGenerated(plan *RestorePlan, created map[string]bool) error {
	var svc *owner
	if plan.Layout != nil {
		// a data root only created (by MkdirAll) during this restore says nothing
		trustworthy := plan.hasDataRootComponent() || !created[plan.Layout.DataRoot]
		if fi, err := os.Lstat(plan.Layout.DataRoot); err == nil && trustworthy {
			if uid, gid, ok := fileOwner(fi); ok {
				svc = &owner{uid, gid}
			}
		}
	}
	if plan.configOwner != nil && plan.ConfigPath != "" {
		if err := chownSingle(plan.configOwner.uid, plan.configOwner.gid, []string{plan.ConfigPath}); err != nil {
			return err
		}
	}
	if svc == nil {
		return nil
	}
	var single []string
	if plan.importDB && plan.Layout.SQLitePath != "" {
		for _, s := range []string{"", "-wal", "-shm"} {
			single = append(single, plan.Layout.SQLitePath+s)
		}
	}
	for p := range created {
		if p != plan.Layout.DataRoot {
			single = append(single, p)
		}
	}
	return chownSingle(svc.uid, svc.gid, single)
}

func (p *RestorePlan) hasDataRootComponent() bool {
	for _, t := range p.Targets {
		if t.Component.Role == RoleDataRoot && t.Skip == "" {
			return true
		}
	}
	return false
}

// chownSingle chowns each existing path itself (not recursively), skipping system folders.
func chownSingle(uid, gid int, paths []string) error {
	for _, p := range paths {
		if protectedPaths[filepath.Clean(p)] {
			continue
		}
		if _, err := os.Lstat(p); err != nil {
			continue
		}
		if err := os.Lchown(p, uid, gid); err != nil {
			return err
		}
	}
	return nil
}

// ChownPaths recursively chowns the given paths (missing ones are ignored) to owner,
// "user" or "user:group". Symlinks are not followed.
func ChownPaths(owner string, paths ...string) error {
	uid, gid, err := ParseOwner(owner)
	if err != nil {
		return fmt.Errorf("resolving owner %q: %w", owner, err)
	}
	return chownPaths(uid, gid, paths)
}

func chownPaths(uid, gid int, paths []string) error {
	for _, p := range paths {
		if protectedPaths[filepath.Clean(p)] {
			return fmt.Errorf("refusing to recursively chown system folder %s", p)
		}
		if _, err := os.Lstat(p); err != nil {
			continue
		}
		err := filepath.WalkDir(p, func(full string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			return os.Lchown(full, uid, gid)
		})
		if err != nil {
			return err
		}
	}
	return nil
}
