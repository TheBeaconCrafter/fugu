package backup

import (
	"bufio"
	"os"
	"path/filepath"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/models"
)

// exportWithConcurrentWrite creates a JSON lines backup of fi while another connection
// adds a user in the middle of the export, and returns the number of exported users.
func exportWithConcurrentWrite(t *testing.T, fi *fakeInstall, out string) int {
	t.Helper()
	l := fi.layout(t)
	writer, err := OpenDatabase(l)
	if err != nil {
		t.Fatal(err)
	}
	defer CloseDatabase(writer)
	inserted := false
	beforeExportTable = func(table string) {
		// the first table has been read by now, the users table not yet
		if table == "clients" && !inserted {
			inserted = true
			u := &models.User{Username: "racing-user", Email: "race@example.com"}
			_ = u.SetPassword("x")
			if err := writer.Create(u).Error; err != nil {
				t.Errorf("concurrent insert: %v", err)
			}
		}
	}
	defer func() { beforeExportTable = func(string) {} }()
	createBackup(t, fi, out, func(o *CreateOptions) { o.DBFormat = DBFormatJSONL })
	if !inserted {
		t.Fatal("hook never ran")
	}
	dir := t.TempDir()
	if err := extractComponentTo(out, "database", dir); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(filepath.Join(dir, "users.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	n := 0
	for sc := bufio.NewScanner(f); sc.Scan(); {
		n++
	}
	return n
}

// TestJSONLExportIsOneSnapshot: all tables of a JSON lines export come from the same
// moment, even while the panel keeps writing.
func TestJSONLExportIsOneSnapshot(t *testing.T) {
	base := t.TempDir()
	fi := newFakeInstall(t, filepath.Join(base, "src"))
	if n := exportWithConcurrentWrite(t, fi, filepath.Join(base, "b.tar.gz")); n != 1 {
		t.Fatalf("users.jsonl has %d rows: tables were exported from different moments", n)
	}
}
