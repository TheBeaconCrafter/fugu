package backup

import (
	"fmt"
	neturl "net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// External database tests run only when a server is available:
//
//	FUGU_TEST_POSTGRES_URL=postgres://postgres:pw@host:5432/postgres?sslmode=disable
//	FUGU_TEST_MYSQL_URL=root:pw@tcp(host:3306)/
//
// Each test creates (and drops) its own database on that server.

type externalServer struct {
	dialect string
	env     string
}

var externalServers = []externalServer{{"postgresql", "FUGU_TEST_POSTGRES_URL"}, {"mysql", "FUGU_TEST_MYSQL_URL"}}

// freshExternalDB creates an empty database and returns the panel url for it.
func freshExternalDB(t *testing.T, s externalServer) string {
	t.Helper()
	admin := os.Getenv(s.env)
	if admin == "" {
		t.Skipf("%s not set", s.env)
	}
	name := fmt.Sprintf("fugu_test_%d", time.Now().UnixNano())
	var dialector gorm.Dialector
	var dbURL string
	switch s.dialect {
	case "postgresql":
		dialector = postgres.Open(admin)
		u, err := neturl.Parse(admin)
		if err != nil {
			t.Fatal(err)
		}
		u.Path = "/" + name
		dbURL = u.String()
	case "mysql":
		dialector = mysql.Open(admin)
		dbURL = strings.TrimSuffix(admin, "/") + "/" + name
	}
	db, err := gorm.Open(dialector, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s.dialect == "postgresql" {
			_ = db.Exec("DROP DATABASE " + name + " WITH (FORCE)").Error
		} else {
			_ = db.Exec("DROP DATABASE " + name).Error
		}
		CloseDatabase(db)
	})
	return dbURL
}

func dropAllTables(t *testing.T, l *Layout) {
	t.Helper()
	db, err := OpenDatabase(l)
	if err != nil {
		t.Fatal(err)
	}
	defer CloseDatabase(db)
	if l.DBDialect == "postgresql" {
		if err := db.Exec("DROP SCHEMA public CASCADE; CREATE SCHEMA public").Error; err != nil {
			t.Fatal(err)
		}
		return
	}
	tables, err := db.Migrator().GetTables()
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("SET FOREIGN_KEY_CHECKS=0").Error; err != nil {
		t.Fatal(err)
	}
	for _, tbl := range tables {
		if err := db.Migrator().DropTable(tbl); err != nil {
			t.Fatal(err)
		}
	}
}

// TestJSONLRoundTripExternalDatabases backs up an installation using PostgreSQL / MySQL
// and restores it into an empty database (insert order) and over the existing data with
// --force (delete order); both have real foreign keys on these dialects.
func TestJSONLRoundTripExternalDatabases(t *testing.T) {
	for _, s := range externalServers {
		t.Run(s.dialect, func(t *testing.T) {
			dbURL := freshExternalDB(t, s)
			base := t.TempDir()
			fi := newFakeInstall(t, filepath.Join(base, "src"))
			cfg, err := ParseConfig([]byte(readFile(t, fi.ConfigPath)))
			if err != nil {
				t.Fatal(err)
			}
			cfg.Set(KeyDBDialect, s.dialect)
			cfg.Set(KeyDBURL, dbURL)
			data, _ := cfg.Marshal()
			writeFile(t, fi.ConfigPath, string(data), 0600)
			fi.createDatabase(t)
			// a backup row references a server, the client references a user
			l := fi.layout(t)
			db, err := OpenDatabase(l)
			if err != nil {
				t.Fatal(err)
			}
			if err := db.Exec("INSERT INTO backups (name, server_id, file_name, created_at) VALUES ('b1', 'abcd1234', 'b1.tar.gz', ?)", time.Now()).Error; err != nil {
				t.Fatal(err)
			}
			CloseDatabase(db)
			want := dbCounts(t, fi.ConfigPath)

			archive := filepath.Join(base, "archives", "b.tar.gz")
			res := createBackup(t, fi, archive, nil)
			if res.Manifest.Database.Format != DBFormatJSONL {
				t.Fatalf("format %s", res.Manifest.Database.Format)
			}

			check := func() {
				t.Helper()
				got := dbCounts(t, fi.ConfigPath)
				for k, v := range want {
					if got[k] != v {
						t.Errorf("table %s: %d rows, want %d", k, got[k], v)
					}
				}
				db, err := OpenDatabase(l)
				if err != nil {
					t.Fatal(err)
				}
				defer CloseDatabase(db)
				var n int64
				db.Table("backups").Count(&n)
				if n != 1 {
					t.Errorf("backups: %d rows", n)
				}
			}

			// the export is one snapshot (checked before the database is dropped below)
			if n := exportWithConcurrentWrite(t, fi, filepath.Join(base, "snap.tar.gz")); n != 1 {
				t.Errorf("users.jsonl has %d rows: tables were exported from different moments", n)
			}

			// into an empty database
			dropAllTables(t, l)
			dst := filepath.Join(base, "dst")
			if _, err := Restore(RestoreOptions{Archive: archive, TargetConfig: filepath.Join(dst, "config.json"), DataRoot: filepath.Join(dst, "data"), Log: t.Logf}); err != nil {
				t.Fatal(err)
			}
			check()

			// over the existing data
			dst2 := filepath.Join(base, "dst2")
			r, err := Restore(RestoreOptions{Archive: archive, TargetConfig: filepath.Join(dst2, "config.json"), DataRoot: filepath.Join(dst2, "data"), Force: true, SafetyBackupDir: filepath.Join(base, "safety"), Log: t.Logf})
			if err != nil {
				t.Fatal(err)
			}
			if r.SafetyBackup == "" {
				t.Fatal("no safety backup of the existing database")
			}
			check()
		})
	}
}
