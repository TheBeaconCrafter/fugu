package database

import (
	"bytes"
	"log"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// upgradeLog runs the schema upgrade on a fresh sqlite database and returns what the
// gorm logger printed.
func upgradeLog(t *testing.T, wrap func(logger.Interface) logger.Interface) string {
	t.Helper()
	if err := config.DatabaseDialect.Set("sqlite3", false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = config.DatabaseDialect.Set("", false) })
	var buf bytes.Buffer
	l := logger.New(log.New(&buf, "\n", 0), logger.Config{LogLevel: logger.Silent})
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "db.sqlite")+"?_foreign_keys=1"),
		&gorm.Config{Logger: wrap(l), DisableForeignKeyConstraintWhenMigrating: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			_ = s.Close()
		}
	})
	if err := Upgrade(db, false); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestFixedLevelKeepsUpgradeQuiet(t *testing.T) {
	// the sqlite driver logs its index queries through db.Debug(), which raises a plain
	// silent logger to Info: make sure the test would notice the noise
	noisy := upgradeLog(t, func(l logger.Interface) logger.Interface { return l })
	if !strings.Contains(noisy, "PRAGMA_index_list") {
		t.Skip("the sqlite driver no longer logs through Debug(); nothing to guard against")
	}
	if quiet := upgradeLog(t, FixedLevel); quiet != "" {
		t.Fatalf("expected no SQL output, got:\n%.500s", quiet)
	}
}

func TestFixedLevel(t *testing.T) {
	if FixedLevel(nil) != nil {
		t.Fatal("nil logger must stay nil")
	}
	f := FixedLevel(logger.Default.LogMode(logger.Silent))
	if FixedLevel(f) != f {
		t.Fatal("wrapping twice must not nest")
	}
	if f.LogMode(logger.Info) != f {
		t.Fatal("LogMode must not change a fixed-level logger")
	}
}
