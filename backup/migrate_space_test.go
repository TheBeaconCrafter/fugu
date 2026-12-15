package backup

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestMigrateRefusesWithoutSpace(t *testing.T) {
	e := newMigrateEnv(t)
	e.opts.StopService = true
	withNoFreeSpace(t)
	_, err := Migrate(e.opts)
	if !errors.Is(err, ErrInsufficientSpace) {
		t.Fatalf("expected ErrInsufficientSpace, got %v", err)
	}
	if strings.Contains(strings.Join(e.sys.calls, ";"), "stop") {
		t.Fatalf("service stopped although the copy cannot fit: %v", e.sys.calls)
	}
	if _, err := os.Stat(e.opts.ToRoot); !os.IsNotExist(err) {
		t.Fatal("refused migration wrote to the target")
	}
	if _, err := os.Stat(MigrationStatePath(e.opts.ToConfig)); !os.IsNotExist(err) {
		t.Fatal("refused migration left a state file")
	}
}

func TestMigrateDryRunShowsEstimate(t *testing.T) {
	e := newMigrateEnv(t)
	e.opts.DryRun = true
	rep, err := Migrate(e.opts)
	if err != nil {
		t.Fatal(err)
	}
	text := rep.Text()
	t.Log("\n" + text)
	for _, want := range []string{"Disk space and time:", "data to copy:", "space needed:", "free", "backup:         none",
		"estimated time:", "an estimate, assuming 50 MiB/s and 1000 files/s", "free space:     enough"} {
		if !strings.Contains(text, want) {
			t.Errorf("dry run report misses %q:\n%s", want, text)
		}
	}
	if rep.Backup != "" || strings.Contains(text, "pufferpanel-pre-fugu") {
		t.Errorf("dry run announces a backup without --backup:\n%s", text)
	}

	e.opts.Backup = true
	rep, err = Migrate(e.opts)
	if err != nil {
		t.Fatal(err)
	}
	if text := rep.Text(); !strings.Contains(text, "copy + backup") || !strings.Contains(text, "pufferpanel-pre-fugu-<timestamp>.tar.gz") {
		t.Errorf("dry run with --backup does not count the backup:\n%s", text)
	}

	withNoFreeSpace(t)
	e.opts.Backup = false
	rep, err = Migrate(e.opts)
	if err != nil {
		t.Fatalf("a dry run reports a shortage, it does not fail: %v", err)
	}
	if text := rep.Text(); !strings.Contains(text, "NOT ENOUGH DISK SPACE") {
		t.Errorf("dry run does not report the shortage:\n%s", text)
	}
	if _, err := os.Stat(e.dst); !os.IsNotExist(err) {
		t.Fatal("dry run created files")
	}
}

// TestMigrateMoveAsideFallsBackToSafetyBackup: a target that cannot be renamed (another
// filesystem, a mount point) is archived instead, and the report says so.
func TestMigrateMoveAsideFallsBackToSafetyBackup(t *testing.T) {
	e := newMigrateEnv(t)
	if _, err := Migrate(e.opts); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(e.opts.ToRoot, "servers", "fugu-only.json"), "{}", 0644)
	if _, err := MarkRolledBack(MigrationStatePath(e.opts.ToConfig), false); err != nil {
		t.Fatal(err)
	}
	rename = func(from, to string) error {
		if from == e.opts.ToRoot {
			return &os.LinkError{Op: "rename", Old: from, New: to, Err: syscall.EXDEV}
		}
		return os.Rename(from, to)
	}
	t.Cleanup(func() { rename = os.Rename })

	rep, err := Migrate(e.opts)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Restore.SafetyBackup == "" {
		t.Fatal("no safety backup for the path that could not be moved")
	}
	vr, err := Verify(rep.Restore.SafetyBackup)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, en := range vr.Manifest.Entries {
		found = found || strings.HasSuffix(en.Path, "servers/fugu-only.json")
	}
	if !found {
		t.Fatal("safety backup misses the replaced data")
	}
	movedTo(t, rep, e.opts.ToConfig)
	for _, m := range rep.Restore.MovedAside {
		if m.From == e.opts.ToRoot {
			t.Fatal("data root reported as moved")
		}
	}
	if _, err := os.Stat(filepath.Join(e.opts.ToRoot, "servers", "fugu-only.json")); !os.IsNotExist(err) {
		t.Fatal("old data left in the target")
	}
	if !strings.Contains(rep.Text(), "could not be moved aside") {
		t.Errorf("report does not explain the safety backup:\n%s", rep.Text())
	}
}

func TestMoveAside(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "lib", "fugu")
	writeFile(t, filepath.Join(root, "servers", "a.json"), "{}", 0644)
	if err := os.Chmod(root, 0751); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(root, "database.db")
	writeFile(t, db, "db", 0600)
	cfg := filepath.Join(base, "etc", "config.json")
	writeFile(t, cfg, "{}", 0600)
	// a data root that is a link to another folder keeps the link
	real := filepath.Join(base, "disk2", "web")
	writeFile(t, filepath.Join(real, "x.css"), "x", 0644)
	link := filepath.Join(base, "web")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}

	moved, failed, err := moveAside([]string{db, cfg, root, link}, map[string]bool{root: true, link: true}, t.Logf)
	if err != nil || len(failed) != 0 {
		t.Fatalf("%v %v", failed, err)
	}
	if len(moved) != 3 {
		t.Fatalf("expected the database to move with its folder: %+v", moved)
	}
	byFrom := map[string]string{}
	for _, m := range moved {
		byFrom[m.From] = m.To
	}
	eq(t, readFile(t, filepath.Join(byFrom[root], "servers", "a.json")), "{}")
	eq(t, readFile(t, filepath.Join(byFrom[root], "database.db")), "db")
	eq(t, readFile(t, byFrom[cfg]), "{}")
	eq(t, readFile(t, filepath.Join(byFrom[real], "x.css")), "x")
	if fi, err := os.Stat(root); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0751 || countFiles(t, root) != 0 {
		t.Fatalf("data root not recreated empty with its mode: %v %v", fi, err)
	}
	if target, err := os.Readlink(link); err != nil || target != real || countFiles(t, real) != 0 {
		t.Fatalf("link not kept or its folder not emptied: %q %v", target, err)
	}
	if _, err := os.Stat(cfg); !os.IsNotExist(err) {
		t.Fatal("config file still there")
	}

	// a second run on the same second does not clash
	writeFile(t, cfg, "{2}", 0600)
	moved2, _, err := moveAside([]string{cfg}, nil, t.Logf)
	if err != nil || len(moved2) != 1 || moved2[0].To == byFrom[cfg] {
		t.Fatalf("%+v %v", moved2, err)
	}
}

func TestFormatEstimate(t *testing.T) {
	tests := []struct {
		d    time.Duration
		want string
	}{
		{10 * time.Second, "less than a minute"},
		{61 * time.Second, "about 2 minutes"},
		{time.Minute, "about 1 minute"},
		{59*time.Minute + 30*time.Second, "about 1 hour"},
		{2 * time.Hour, "about 2 hours"},
		{90 * time.Minute, "about 1 h 30 min"},
	}
	for _, tt := range tests {
		if got := FormatEstimate(tt.d); got != tt.want {
			t.Errorf("%v: got %q want %q", tt.d, got, tt.want)
		}
	}
	// 41.4 GiB in 200k files: about 14 min copy + 3.3 min files
	d := estimateDuration(uint64(414*(1<<30)/10), 200000, false)
	if d < 17*time.Minute || d > 18*time.Minute {
		t.Errorf("estimate %v", d)
	}
	if b := estimateDuration(uint64(414*(1<<30)/10), 200000, true); b <= d {
		t.Error("a backup must add time")
	}
}

func TestMeasureTree(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a"), strings.Repeat("x", 5000), 0644)
	writeFile(t, filepath.Join(root, "skip", "big"), strings.Repeat("x", 100000), 0644)
	writeFile(t, filepath.Join(root, "sub", "b"), "x", 0644)
	if err := os.Symlink("a", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	bytes, files := measureTree(root, map[string]bool{"skip": true})
	// root + sub folders, a (2 blocks), b (1 block), the link
	if want := uint64(2*blockSize + 3*blockSize); bytes != want || files != 5 {
		t.Fatalf("got %d bytes, %d files; want %d, 5", bytes, files, want)
	}
	if h := headroom(1 << 40); h != (1<<40)/50 {
		t.Errorf("headroom %d", h)
	}
	if h := headroom(1 << 20); h != minHeadroom {
		t.Errorf("headroom %d", h)
	}
}

// TestMigrateReplacesUnusedCopy: after a failed switch-over (Fugu never served) the copy
// is ours and unused, so a retry replaces it instead of keeping a second full copy.
func TestMigrateReplacesUnusedCopy(t *testing.T) {
	e := newMigrateEnv(t)
	if _, err := Migrate(e.opts); err != nil {
		t.Fatal(err)
	}
	statePath := MigrationStatePath(e.opts.ToConfig)
	if found, err := MarkRolledBack(statePath, true); !found || err != nil {
		t.Fatalf("mark: %v %v", found, err)
	}
	if st, _ := ReadMigrationState(statePath); !st.SwitchFailed || st.Status != MigrationRolledBack {
		t.Fatalf("state %+v", st)
	}
	writeFile(t, filepath.Join(e.opts.ToRoot, "servers", "leftover.json"), "{}", 0644)
	rep, err := Migrate(e.opts)
	if err != nil {
		t.Fatal(err)
	}
	if rep.ReplaceExisting || len(rep.Restore.MovedAside) != 0 || rep.Restore.SafetyBackup != "" {
		t.Fatalf("the unused copy must be replaced, not kept: %+v %+v", rep, rep.Restore)
	}
	if m, _ := filepath.Glob(filepath.Join(filepath.Dir(e.opts.ToRoot), "*.replaced-*")); len(m) != 0 {
		t.Fatalf("moved aside: %v", m)
	}
	if _, err := os.Stat(filepath.Join(e.opts.ToRoot, "servers", "leftover.json")); !os.IsNotExist(err) {
		t.Fatal("leftover of the unused copy kept in the target")
	}
	if st, _ := ReadMigrationState(statePath); st.Status != MigrationComplete || st.SwitchFailed {
		t.Fatalf("state %+v", st)
	}

	// a rollback by the user (Fugu was used) keeps the data
	if _, err := MarkRolledBack(statePath, false); err != nil {
		t.Fatal(err)
	}
	rep, err = Migrate(e.opts)
	if err != nil {
		t.Fatal(err)
	}
	movedTo(t, rep, e.opts.ToRoot)
}
