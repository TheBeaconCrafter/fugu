package servers

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
)

func TestValidateBackupFileName(t *testing.T) {
	tests := []struct {
		name string
		ok   bool
	}{
		{"0b5f4a8e-2a43-4d1e-9a51-3c1b0f2b9e11.tar.gz", true},
		{"backup.tar.zst", true},
		{"backup.zip", true},
		{"backup.tar", true},
		{"", false},
		{"backup.exe", false},
		{"../backup.tar.gz", false},
		{"a/b.tar.gz", false},
		{"a\\b.tar.gz", false},
		{".hidden.tar.gz", false},
		{"x..tar.gz", false},
		{"/etc/passwd.tar.gz", false},
		{"name with space.tar.gz", false},
		{strings.Repeat("a", 300) + ".tar.gz", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateBackupFileName(tt.name)
			if tt.ok && err != nil {
				t.Fatalf("expected valid, got %v", err)
			}
			if !tt.ok && err == nil {
				t.Fatalf("expected invalid")
			}
		})
	}
}

func TestValidBackupFormat(t *testing.T) {
	for _, f := range BackupFormats {
		if !ValidBackupFormat(f) {
			t.Errorf("%s should be valid", f)
		}
	}
	for _, f := range []string{"", "rar", "tar.gz/../x", "TAR.GZ"} {
		if ValidBackupFormat(f) {
			t.Errorf("%q should be invalid", f)
		}
	}
}

func TestBackupStateRegistry(t *testing.T) {
	now := time.Date(2026, 12, 15, 3, 0, 0, 0, time.UTC)
	r := &backupStateRegistry{entries: map[string]*BackupState{}, now: func() time.Time { return now }}

	r.start("srv", BackupOpBackup, "a.tar.gz")
	s, ok := r.get("srv", BackupOpBackup, "a.tar.gz")
	if !ok || s.State != BackupStateRunning {
		t.Fatalf("expected running, got %+v", s)
	}
	if _, ok = r.get("srv", BackupOpRestore, "a.tar.gz"); ok {
		t.Fatal("restore state must be separate from backup state")
	}
	if _, ok = r.get("other", BackupOpBackup, "a.tar.gz"); ok {
		t.Fatal("state must be per server")
	}

	r.finish("srv", BackupOpBackup, "a.tar.gz", 42, "abc", nil)
	s, _ = r.get("srv", BackupOpBackup, "a.tar.gz")
	if s.State != BackupStateDone || s.Size != 42 || s.Sha256 != "abc" || s.FinishedAt == nil {
		t.Fatalf("unexpected done state %+v", s)
	}

	r.start("srv", BackupOpBackup, "b.tar.gz")
	r.finish("srv", BackupOpBackup, "b.tar.gz", 0, "", errors.New("disk full"))
	s, _ = r.get("srv", BackupOpBackup, "b.tar.gz")
	if s.State != BackupStateFailed || s.Error != "disk full" {
		t.Fatalf("unexpected failed state %+v", s)
	}

	// finished entries expire after the retention window
	now = now.Add(backupStateRetention + time.Minute)
	r.start("srv", BackupOpBackup, "c.tar.gz")
	if _, ok = r.get("srv", BackupOpBackup, "a.tar.gz"); ok {
		t.Fatal("old entry should have been pruned")
	}
	if _, ok = r.get("srv", BackupOpBackup, "c.tar.gz"); !ok {
		t.Fatal("running entry must be kept")
	}
}

func TestReceiveBackupAndState(t *testing.T) {
	dir := t.TempDir()
	_ = config.BackupsFolder.Set(dir, false)
	t.Cleanup(func() { _ = config.BackupsFolder.Set("", false) })

	p := &Server{}
	p.Identifier = "recvtest"

	content := "archive bytes"
	n, sha, err := p.ReceiveBackup("x.tar.gz", strings.NewReader(content))
	if err != nil {
		t.Fatalf("receive: %s", err)
	}
	want := sha256.Sum256([]byte(content))
	if n != int64(len(content)) || sha != hex.EncodeToString(want[:]) {
		t.Fatalf("unexpected size/hash %d %s", n, sha)
	}
	data, err := os.ReadFile(filepath.Join(dir, "recvtest", "x.tar.gz"))
	if err != nil || string(data) != content {
		t.Fatalf("file not stored: %v %q", err, data)
	}
	if _, err = os.Stat(filepath.Join(dir, "recvtest", "x.tar.gz.partial")); !os.IsNotExist(err) {
		t.Fatal("partial file left behind")
	}

	if _, _, err = p.ReceiveBackup("x.tar.gz", strings.NewReader("other")); !errors.Is(err, pufferpanel.ErrFileExists) {
		t.Fatalf("expected ErrFileExists, got %v", err)
	}
	if _, _, err = p.ReceiveBackup("../escape.tar.gz", strings.NewReader("x")); !errors.Is(err, ErrInvalidBackupFileName) {
		t.Fatalf("expected invalid name, got %v", err)
	}

	s, err := p.GetBackupState(BackupOpBackup, "x.tar.gz")
	if err != nil || s.State != BackupStateDone || s.Size != int64(len(content)) {
		t.Fatalf("unexpected state %+v %v", s, err)
	}
	s, err = p.GetBackupState(BackupOpBackup, "missing.tar.gz")
	if err != nil || s.State != BackupStateMissing {
		t.Fatalf("expected missing, got %+v %v", s, err)
	}
	if _, err = p.GetBackupState(BackupOpBackup, "../x.tar.gz"); err == nil {
		t.Fatal("expected error for invalid name")
	}
}

func TestDeleteBackupBlocksPathTraversal(t *testing.T) {
	dir := t.TempDir()
	_ = config.BackupsFolder.Set(dir, false)
	t.Cleanup(func() { _ = config.BackupsFolder.Set("", false) })

	victim := &Server{}
	victim.Identifier = "srv-victim"
	_, _, err := victim.ReceiveBackup("keep.tar.gz", strings.NewReader("important"))
	if err != nil {
		t.Fatalf("seed victim backup: %v", err)
	}

	attacker := &Server{}
	attacker.Identifier = "srv-attacker"
	if err := attacker.DeleteBackup("../srv-victim/keep.tar.gz"); !errors.Is(err, ErrInvalidBackupFileName) {
		t.Fatalf("expected ErrInvalidBackupFileName, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "srv-victim", "keep.tar.gz")); err != nil {
		t.Fatalf("victim backup should not have been deleted: %v", err)
	}

	// Valid deletion on own server still works
	if err := victim.DeleteBackup("keep.tar.gz"); err != nil {
		t.Fatalf("delete own backup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "srv-victim", "keep.tar.gz")); !os.IsNotExist(err) {
		t.Fatalf("own backup should have been deleted")
	}
}
