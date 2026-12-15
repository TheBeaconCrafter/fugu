package backup

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func dirListing(t *testing.T, d string) []string {
	t.Helper()
	ents, err := os.ReadDir(d)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

// toRollbackJournal switches a sqlite file to the rollback journal, the mode a database
// has before the panel first opened it.
func toRollbackJournal(t *testing.T, p string) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+p), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("PRAGMA journal_mode=DELETE").Error; err != nil {
		t.Fatal(err)
	}
	s, _ := db.DB()
	_ = s.Close()
}

func sqliteHeaderByte18(t *testing.T, p string) byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b[18] // 1 = rollback journal, 2 = WAL
}

// TestDryRunLeavesTargetDatabaseUntouched: looking at the target database (is it empty?)
// must not modify it: no journal mode switch, and no -wal/-shm files left behind that,
// created by root, would lock the panel service out of its database.
func TestDryRunLeavesTargetDatabaseUntouched(t *testing.T) {
	t.Run("migrate over fresh package install", func(t *testing.T) {
		e := newMigrateEnv(t)
		freshPackageInstall(t, e)
		dbPath := filepath.Join(e.opts.ToRoot, "database.db")
		toRollbackJournal(t, dbPath)
		before := dirListing(t, e.opts.ToRoot)
		dry := e.opts
		dry.DryRun = true
		if _, err := Migrate(dry); err != nil {
			t.Fatal(err)
		}
		if b := sqliteHeaderByte18(t, dbPath); b != 1 {
			t.Errorf("dry run switched the target database to WAL (header byte %d)", b)
		}
		if after := dirListing(t, e.opts.ToRoot); len(after) != len(before) {
			t.Errorf("dry run left files behind: %v -> %v", before, after)
		}
	})
	t.Run("restore jsonl into existing sqlite", func(t *testing.T) {
		base := t.TempDir()
		fi := newFakeInstall(t, filepath.Join(base, "src"))
		archive := filepath.Join(base, "b.tar.gz")
		createBackup(t, fi, archive, func(o *CreateOptions) { o.DBFormat = DBFormatJSONL })
		toRollbackJournal(t, fi.DBPath)
		before := dirListing(t, fi.DataRoot)
		if _, err := Restore(RestoreOptions{Archive: archive, DryRun: true, Log: t.Logf}); err != nil {
			t.Fatal(err)
		}
		if b := sqliteHeaderByte18(t, fi.DBPath); b != 1 {
			t.Errorf("dry run switched the target database to WAL (header byte %d)", b)
		}
		if after := dirListing(t, fi.DataRoot); len(after) != len(before) {
			t.Errorf("dry run left files behind: %v -> %v", before, after)
		}
	})
}
