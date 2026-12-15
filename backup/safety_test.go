package backup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/models"
)

// TestForcedRestoreBacksUpDatabaseWithoutConfig: when config.json is missing at the target
// but the database it would use holds data, the forced restore replaces that data, so the
// safety backup must contain it.
func TestForcedRestoreBacksUpDatabaseWithoutConfig(t *testing.T) {
	base := t.TempDir()
	fi := newFakeInstall(t, filepath.Join(base, "src"))
	// keep the database outside of the data root
	otherDB := filepath.Join(base, "dbdisk", "database.db")
	if err := os.MkdirAll(filepath.Dir(otherDB), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(fi.DBPath, otherDB); err != nil {
		t.Fatal(err)
	}
	cfg, _ := ParseConfig([]byte(readFile(t, fi.ConfigPath)))
	cfg.Set(KeyDBURL, "file:"+otherDB+"?cache=shared")
	data, _ := cfg.Marshal()
	writeFile(t, fi.ConfigPath, string(data), 0600)

	archive := filepath.Join(base, "archives", "b.tar.gz")
	createBackup(t, fi, archive, func(o *CreateOptions) { o.DBFormat = DBFormatJSONL })

	// data created after the backup, then config.json is lost
	l := fi.layout(t)
	db, err := OpenDatabase(l)
	if err != nil {
		t.Fatal(err)
	}
	later := &models.User{Username: "created-later", Email: "later@example.com"}
	_ = later.SetPassword("x")
	if err := db.Create(later).Error; err != nil {
		t.Fatal(err)
	}
	CloseDatabase(db)
	if err := os.Remove(fi.ConfigPath); err != nil {
		t.Fatal(err)
	}

	safety := filepath.Join(base, "safety")
	res, err := Restore(RestoreOptions{Archive: archive, Force: true, SafetyBackupDir: safety, Log: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	if res.SafetyBackup == "" {
		t.Fatal("no safety backup taken")
	}
	var dbArchive string
	for _, p := range strings.Split(res.SafetyBackup, ", ") {
		vr, err := Verify(p)
		if err != nil {
			t.Fatal(err)
		}
		if vr.Manifest.Database.Format != DBFormatNone {
			dbArchive = p
		}
	}
	if dbArchive == "" {
		t.Fatalf("the replaced database is in none of the safety backups %s", res.SafetyBackup)
	}

	// and restoring that safety backup brings the later user back
	if err := os.Remove(fi.ConfigPath); err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(RestoreOptions{Archive: dbArchive, Force: true, SafetyBackupDir: filepath.Join(base, "safety2"), Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	db, err = OpenDatabase(l)
	if err != nil {
		t.Fatal(err)
	}
	defer CloseDatabase(db)
	var n int64
	db.Model(&models.User{}).Where("username = ?", "created-later").Count(&n)
	if n != 1 {
		t.Fatal("data created after the backup is lost")
	}
}
