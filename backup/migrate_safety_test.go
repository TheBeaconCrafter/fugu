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
