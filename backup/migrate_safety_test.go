package backup

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateInterruptedRefusalKeepsUnrelatedData(t *testing.T) {
	e := newMigrateEnv(t)
	e.sys.active = false
	precious := filepath.Join(e.opts.ToRoot, "someone-elses.txt")
	writeFile(t, precious, "x", 0644)

	crash := e.opts
	crash.Log = func(format string, args ...interface{}) {
		if strings.HasPrefix(format, "verifying") {
			panic("killed")
		}
	}
	func() {
		defer func() { _ = recover() }()
		_, _ = Migrate(crash)
	}()
	if st, _ := ReadMigrationState(MigrationStatePath(e.opts.ToConfig)); st != nil {
		t.Errorf("state %q recorded for a target that was never checked", st.Status)
	}

	_, err := Migrate(e.opts)
	if !errors.Is(err, ErrTargetNotEmpty) {
		t.Fatalf("expected ErrTargetNotEmpty, got %v", err)
	}
	eq(t, readFile(t, precious), "x")
}

// TestMigrateRefusesConcurrentRun: a second migration into the same target while one is
// running would treat the first one's in-progress state as an interrupted run and clear
// the target under it.
func TestMigrateRefusesConcurrentRun(t *testing.T) {
	e := newMigrateEnv(t)
	e.sys.active = false
	unlock, err := lockMigration(e.opts.BackupDir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Migrate(e.opts)
	if err == nil || !strings.Contains(err.Error(), "another migration") {
		t.Fatalf("expected a concurrent run to be refused, got %v", err)
	}
	if countFiles(t, e.opts.ToRoot) != 0 {
		t.Fatal("refused run wrote to the target")
	}
	unlock()
	if _, err := Migrate(e.opts); err != nil {
		t.Fatalf("after the lock is released: %v", err)
	}
}
