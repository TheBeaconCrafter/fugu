package backup

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeSystemctl struct {
	active bool
	calls  []string
}

func (f *fakeSystemctl) run(args ...string) error {
	f.calls = append(f.calls, strings.Join(args, " "))
	switch args[0] {
	case "is-active":
		if f.active {
			return nil
		}
		return errors.New("exit status 3")
	case "stop":
		f.active = false
	}
	return nil
}

type migrateEnv struct {
	src  *fakeInstall
	dst  string
	opts MigrateOptions
	sys  *fakeSystemctl
}

func newMigrateEnv(t *testing.T) *migrateEnv {
	base := t.TempDir()
	e := &migrateEnv{src: newFakeInstall(t, filepath.Join(base, "src")), dst: filepath.Join(base, "dst"), sys: &fakeSystemctl{active: true}}
	e.opts = MigrateOptions{
		FromConfig: e.src.ConfigPath,
		ToConfig:   filepath.Join(e.dst, "etc", "fugu", "config.json"),
		ToRoot:     filepath.Join(e.dst, "var", "lib", "fugu"),
		ToLogs:     filepath.Join(e.dst, "var", "log", "fugu"),
		ToWeb:      filepath.Join(e.dst, "var", "www", "fugu"),
		BackupDir:  filepath.Join(e.dst, "var", "backups", "fugu"),
		Systemctl:  e.sys.run,
		Log:        t.Logf,
	}
	return e
}

// treeDigest hashes every non-database file of a tree (path, mode, content, link target).
func treeDigest(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.Contains(filepath.Base(p), "database.db") {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		v := fi.Mode().String()
		switch {
		case fi.Mode().IsRegular():
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			s := sha256.Sum256(b)
			v += hex.EncodeToString(s[:])
		case fi.Mode()&fs.ModeSymlink != 0:
			l, _ := os.Readlink(p)
			v += l
		}
		out[p] = v
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func countFiles(t *testing.T, dir string) int {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0
		}
		t.Fatal(err)
	}
	return len(ents)
}

func TestMigrateFakePufferPanel(t *testing.T) {
	e := newMigrateEnv(t)
	before := treeDigest(t, e.src.Base)
	srcCounts := dbCounts(t, e.src.ConfigPath)

	e.opts.StopService = true
	rep, err := Migrate(e.opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + rep.Text())
	if !rep.ServiceWasActive || !rep.ServiceStopped {
		t.Fatalf("service not stopped: %+v", rep)
	}
	if strings.Join(e.sys.calls, ";") != "is-active --quiet pufferpanel;stop pufferpanel" {
		t.Fatalf("unexpected systemctl calls %v", e.sys.calls)
	}
	if rep.Backup == "" || !strings.HasPrefix(rep.Backup, e.opts.BackupDir) {
		t.Fatalf("no backup: %q", rep.Backup)
	}
	vr, err := Verify(rep.Backup)
	if err != nil {
		t.Fatal(err)
	}
	if vr.Manifest.SourceProduct != ProductPufferPanel {
		t.Fatalf("source product %s", vr.Manifest.SourceProduct)
	}
	if !rep.DBUpgraded || rep.State.Status != MigrationComplete {
		t.Fatalf("incomplete: %+v", rep)
	}

	l, err := LoadLayout(e.opts.ToConfig, "")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, l.DataRoot, e.opts.ToRoot)
	eq(t, l.Logs, e.opts.ToLogs)
	eq(t, l.WebFiles, e.opts.ToWeb)
	eq(t, l.SQLitePath, filepath.Join(e.opts.ToRoot, "database.db"))
	eq(t, l.Config.GetString("panel.sessionKey"), fakeSessionKey)
	eq(t, readFile(t, filepath.Join(e.opts.ToRoot, "servers", "abcd1234", "server.properties")), "motd=hello\n")
	eq(t, readFile(t, filepath.Join(e.opts.ToWeb, "custom.css")), "body{}")
	eq(t, readFile(t, filepath.Join(e.opts.ToRoot, "sftp.key")), "-----BEGIN SFTP KEY-----")
	if st, err := os.Stat(e.opts.ToLogs); err != nil || !st.IsDir() {
		t.Fatal("logs folder missing")
	}
	dstCounts := dbCounts(t, e.opts.ToConfig)
	for k, v := range srcCounts {
		if dstCounts[k] != v {
			t.Errorf("table %s: %d rows want %d", k, dstCounts[k], v)
		}
	}
	// PufferPanel installation untouched
	after := treeDigest(t, e.src.Base)
	if len(before) != len(after) {
		t.Fatalf("source tree changed: %d vs %d entries", len(before), len(after))
	}
	for k, v := range before {
		if after[k] != v {
			t.Errorf("source changed: %s", k)
		}
	}
	if dbCounts(t, e.src.ConfigPath)["users"] != 1 {
		t.Fatal("source database changed")
	}
	text := rep.Text()
	for _, want := range []string{"Rollback", "systemctl enable --now pufferpanel", rep.Backup, "daemon.data.root"} {
		if !strings.Contains(text, want) {
			t.Errorf("report misses %q", want)
		}
	}

	// idempotent: a second run does nothing
	backups := countFiles(t, e.opts.BackupDir)
	e.sys.calls = nil
	rep2, err := Migrate(e.opts)
	if err != nil {
		t.Fatal(err)
	}
	if !rep2.AlreadyDone || countFiles(t, e.opts.BackupDir) != backups || len(e.sys.calls) != 0 {
		t.Fatalf("second run was not a no-op: %+v calls=%v", rep2, e.sys.calls)
	}
	if !strings.Contains(rep2.Text(), "already complete") {
		t.Error("report does not say already complete")
	}

	// --force migrates again and keeps a safety backup of the Fugu data
	writeFile(t, filepath.Join(e.opts.ToRoot, "servers", "fugu-only.json"), "{}", 0644)
	e.opts.Force = true
	rep3, err := Migrate(e.opts)
	if err != nil {
		t.Fatal(err)
	}
	if rep3.Restore == nil || rep3.Restore.SafetyBackup == "" {
		t.Fatal("forced re-migration must take a safety backup")
	}
	if _, err := os.Stat(filepath.Join(e.opts.ToRoot, "servers", "fugu-only.json")); !os.IsNotExist(err) {
		t.Fatal("forced re-migration should replace target data")
	}
}

func TestMigrateResumesPartialCopy(t *testing.T) {
	e := newMigrateEnv(t)
	e.sys.active = false
	statePath := filepath.Join(filepath.Dir(e.opts.ToConfig), MigrationStateName)
	if err := writeMigrationState(statePath, &MigrationState{Status: MigrationInProgress, Source: e.src.ConfigPath}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(e.opts.ToRoot, "servers", "half-copied.bin"), "partial", 0644)

	rep, err := Migrate(e.opts)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Resumed || rep.Restore.SafetyBackup != "" {
		t.Fatalf("expected resume without safety backup: %+v", rep)
	}
	if rep.ServiceStopped || rep.ServiceWasActive {
		t.Fatal("inactive service reported as running")
	}
	if _, err := os.Stat(filepath.Join(e.opts.ToRoot, "servers", "half-copied.bin")); !os.IsNotExist(err) {
		t.Fatal("partial file kept")
	}
	st, err := ReadMigrationState(statePath)
	if err != nil || st.Status != MigrationComplete {
		t.Fatalf("state %+v %v", st, err)
	}
	dbCounts(t, e.opts.ToConfig)
}

func TestMigrateRefusesUnrelatedTarget(t *testing.T) {
	e := newMigrateEnv(t)
	writeFile(t, filepath.Join(e.opts.ToRoot, "someone-elses.txt"), "x", 0644)
	_, err := Migrate(e.opts)
	if !errors.Is(err, ErrTargetNotEmpty) {
		t.Fatalf("expected ErrTargetNotEmpty, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(e.opts.ToConfig), MigrationStateName)); !os.IsNotExist(err) {
		t.Fatal("state file left behind after refusing")
	}
	eq(t, readFile(t, filepath.Join(e.opts.ToRoot, "someone-elses.txt")), "x")
	// refused before anything was written
	if archives, _ := filepath.Glob(filepath.Join(e.opts.BackupDir, "*.tar.gz")); len(archives) != 0 {
		t.Fatalf("no backup expected when the target is refused up front: %v", archives)
	}
}

func TestMigrateDryRun(t *testing.T) {
	e := newMigrateEnv(t)
	e.opts.DryRun = true
	e.opts.StopService = true
	rep, err := Migrate(e.opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e.dst); !os.IsNotExist(err) {
		t.Fatal("dry run created files")
	}
	if rep.ServiceStopped || strings.Contains(strings.Join(e.sys.calls, ";"), "stop") {
		t.Fatal("dry run stopped the service")
	}
	if rep.Plan == nil || len(rep.Plan.Targets) == 0 || rep.Plan.Layout.DataRoot != e.opts.ToRoot {
		t.Fatalf("no plan: %+v", rep.Plan)
	}
	if !strings.Contains(rep.Text(), "DRY RUN") {
		t.Error("report does not mention dry run")
	}
}

func TestMigrateRejectsBadInput(t *testing.T) {
	e := newMigrateEnv(t)
	tests := []struct {
		name string
		mod  func(o *MigrateOptions)
		want string
	}{
		{"missing source", func(o *MigrateOptions) { o.FromConfig = filepath.Join(e.dst, "nope.json") }, "no PufferPanel installation"},
		{"target inside source", func(o *MigrateOptions) { o.ToRoot = filepath.Join(e.src.DataRoot, "fugu") }, "inside the PufferPanel installation"},
		{"target contains source", func(o *MigrateOptions) { o.ToRoot = e.src.Base }, "contains the PufferPanel installation"},
		{"backup inside source", func(o *MigrateOptions) { o.BackupDir = filepath.Join(e.src.DataRoot, "b") }, "inside the PufferPanel installation"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := e.opts
			tt.mod(&o)
			_, err := Migrate(o)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("expected %q, got %v", tt.want, err)
			}
		})
	}
	// state from another source
	statePath := filepath.Join(filepath.Dir(e.opts.ToConfig), MigrationStateName)
	if err := writeMigrationState(statePath, &MigrationState{Status: MigrationComplete, Source: "/other/config.json"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Migrate(e.opts); err == nil || !strings.Contains(err.Error(), "/other/config.json") {
		t.Fatalf("expected source mismatch error, got %v", err)
	}
}

func TestUniqueArchivePath(t *testing.T) {
	dir := t.TempDir()
	seen := map[string]bool{}
	for i := 0; i < 3; i++ {
		p := UniqueArchivePath(dir, "x")
		if seen[p] {
			t.Fatalf("duplicate path %s", p)
		}
		seen[p] = true
		writeFile(t, p, "", 0600)
	}
}

// freshPackageInstall mimics what installing the fugu .deb leaves behind: the packaged
// config.json, an initialised (empty) database, empty folders and skeleton dotfiles.
func freshPackageInstall(t *testing.T, e *migrateEnv) {
	t.Helper()
	dbPath := filepath.Join(e.opts.ToRoot, "database.db")
	writeFile(t, e.opts.ToConfig, `{"logs":"`+e.opts.ToLogs+`","panel":{"database":{"dialect":"sqlite3","url":"file:`+dbPath+`?cache=shared"},"web":{"files":"`+e.opts.ToWeb+`"}},"daemon":{"data":{"root":"`+e.opts.ToRoot+`"}},"web":{"host":"0.0.0.0:8080"}}`, 0644)
	if err := os.MkdirAll(filepath.Join(e.opts.ToRoot, "binaries"), 0755); err != nil {
		t.Fatal(err)
	}
	l, err := LoadLayout(e.opts.ToConfig, "")
	if err != nil {
		t.Fatal(err)
	}
	db, err := OpenDatabase(l)
	if err != nil {
		t.Fatal(err)
	}
	if err := UpgradeDatabase(db, "sqlite3"); err != nil {
		t.Fatal(err)
	}
	CloseDatabase(db)
	// "fugu db upgrade" (package postinstall) leaves a copy of the database next to it
	writeFile(t, filepath.Join(e.opts.ToRoot, "database.db.0.backup"), readFile(t, filepath.Join(e.opts.ToRoot, "database.db")), 0644)
	skelDir = filepath.Join(e.dst, "skel")
	t.Cleanup(func() { skelDir = "/etc/skel" })
	writeFile(t, filepath.Join(skelDir, ".profile"), "# profile\n", 0644)
	writeFile(t, filepath.Join(e.opts.ToRoot, ".profile"), "# profile\n", 0644)
}

func TestMigrateOverFreshPackageInstall(t *testing.T) {
	e := newMigrateEnv(t)
	freshPackageInstall(t, e)

	dry := e.opts
	dry.DryRun = true
	rep, err := Migrate(dry)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.ReplacedPristine || len(rep.Warnings) > 1 {
		t.Fatalf("dry run should accept the fresh install: %+v", rep)
	}

	rep, err = Migrate(e.opts)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.ReplacedPristine || rep.Restore.SafetyBackup == "" {
		t.Fatalf("expected replacement with safety backup: %+v", rep)
	}
	eq(t, readFile(t, filepath.Join(e.opts.ToRoot, "servers", "abcd1234", "server.properties")), "motd=hello\n")
	if dbCounts(t, e.opts.ToConfig)["users"] != 1 {
		t.Fatal("users not migrated")
	}
}

func TestPristineDetection(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(t *testing.T, e *migrateEnv)
	}{
		{"config with session key", func(t *testing.T, e *migrateEnv) {
			cfg, _ := ParseConfig([]byte(readFile(t, e.opts.ToConfig)))
			cfg.Set("panel.sessionKey", "abc")
			b, _ := cfg.Marshal()
			writeFile(t, e.opts.ToConfig, string(b), 0644)
		}},
		{"extra file", func(t *testing.T, e *migrateEnv) {
			writeFile(t, filepath.Join(e.opts.ToRoot, "servers", "x.json"), "{}", 0644)
		}},
		{"unrelated backup-like file", func(t *testing.T, e *migrateEnv) {
			writeFile(t, filepath.Join(e.opts.ToRoot, "database.db.old.backup"), "x", 0644)
		}},
		{"modified skeleton file", func(t *testing.T, e *migrateEnv) {
			writeFile(t, filepath.Join(e.opts.ToRoot, ".profile"), "# mine\n", 0644)
		}},
		{"database with a user", func(t *testing.T, e *migrateEnv) {
			l, _ := LoadLayout(e.opts.ToConfig, "")
			db, err := OpenDatabase(l)
			if err != nil {
				t.Fatal(err)
			}
			defer CloseDatabase(db)
			if err := db.Exec("INSERT INTO users (username, email, password, otp_active, allow_passwordless_login) VALUES ('someone', 's@x.y', 'x', 0, 0)").Error; err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newMigrateEnv(t)
			freshPackageInstall(t, e)
			tt.mutate(t, e)
			_, err := Migrate(e.opts)
			if !errors.Is(err, ErrTargetNotEmpty) {
				t.Fatalf("expected ErrTargetNotEmpty, got %v", err)
			}
		})
	}
}

func TestMigrateAfterRollbackCopiesAgain(t *testing.T) {
	e := newMigrateEnv(t)
	if _, err := Migrate(e.opts); err != nil {
		t.Fatal(err)
	}
	statePath := MigrationStatePath(e.opts.ToConfig)
	// PufferPanel is used again after the rollback
	writeFile(t, filepath.Join(e.src.DataRoot, "servers", "after-rollback.json"), "{}", 0644)
	found, err := MarkRolledBack(statePath)
	if err != nil || !found {
		t.Fatalf("mark: %v %v", found, err)
	}
	st, _ := ReadMigrationState(statePath)
	if st.Status != MigrationRolledBack || st.RolledBackAt.IsZero() {
		t.Fatalf("state %+v", st)
	}
	rep, err := Migrate(e.opts)
	if err != nil {
		t.Fatal(err)
	}
	if rep.AlreadyDone || rep.Restore == nil || rep.Restore.SafetyBackup == "" {
		t.Fatalf("expected a fresh copy with safety backup: %+v", rep)
	}
	eq(t, readFile(t, filepath.Join(e.opts.ToRoot, "servers", "after-rollback.json")), "{}")
	st, _ = ReadMigrationState(statePath)
	if st.Status != MigrationComplete {
		t.Fatalf("state %+v", st)
	}
	if found, err := MarkRolledBack(filepath.Join(e.dst, "none.json")); found || err != nil {
		t.Fatalf("missing state: %v %v", found, err)
	}
	// an interrupted migration stays resumable
	if err := writeMigrationState(statePath, &MigrationState{Status: MigrationInProgress, Source: e.src.ConfigPath}); err != nil {
		t.Fatal(err)
	}
	if found, err := MarkRolledBack(statePath); found || err != nil {
		t.Fatalf("in-progress state must not be marked: %v %v", found, err)
	}
	if st, _ := ReadMigrationState(statePath); st.Status != MigrationInProgress {
		t.Fatalf("state changed: %+v", st)
	}
}

func TestIsSQLiteCompanion(t *testing.T) {
	tests := []struct {
		suffix            string
		side, upgradeCopy bool
	}{
		{"", true, false}, {"-wal", true, false}, {"-shm", true, false}, {"-journal", true, false},
		{".0.backup", false, true}, {".12.backup", false, true},
		{".backup", false, false}, {".x.backup", false, false}, {"-old", false, false}, {".0.backup2", false, false},
	}
	for _, tt := range tests {
		side, up := isSQLiteCompanion(tt.suffix)
		if side != tt.side || up != tt.upgradeCopy {
			t.Errorf("%q: got %v,%v want %v,%v", tt.suffix, side, up, tt.side, tt.upgradeCopy)
		}
	}
}
