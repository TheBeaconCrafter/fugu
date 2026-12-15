//go:build unix

package backup

import (
	"archive/tar"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestOpenSourceRefusesSwappedFiles covers a file that was a regular file while walking and
// was replaced (by a game server running as the service user) before it was opened.
func TestOpenSourceRefusesSwappedFiles(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "secret")
	writeFile(t, secret, "root only", 0600)

	regular := filepath.Join(dir, "regular")
	writeFile(t, regular, "data", 0644)
	f, err := openSource(regular)
	if err != nil {
		t.Fatalf("regular file refused: %v", err)
	}
	_ = f.Close()

	link := filepath.Join(dir, "link")
	if err := os.Symlink(secret, link); err != nil {
		t.Fatal(err)
	}
	if f, err := openSource(link); !errors.Is(err, errNotRegular) {
		if f != nil {
			_ = f.Close()
		}
		t.Fatalf("symlink must be refused with errNotRegular, got %v", err)
	}

	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0644); err != nil {
		t.Skipf("mkfifo not supported: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		f, err := openSource(fifo)
		if f != nil {
			_ = f.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, errNotRegular) {
			t.Fatalf("fifo must be refused with errNotRegular, got %v", err)
		}
	case <-time.After(5 * time.Second):
		// unblock the stuck open so the test binary can exit
		if w, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = w.Close()
		}
		t.Fatal("opening a fifo blocked")
	}
}

// TestWriteFileSkipsFileSwappedForSymlink replays the race deterministically: the walk saw
// a regular file, by the time it is read it is a symlink to a file only root can read.
func TestWriteFileSkipsFileSwappedForSymlink(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "shadow")
	writeFile(t, secret, "root:$6$secret", 0600)
	victim := filepath.Join(dir, "server.properties")
	writeFile(t, victim, "motd=hi", 0644)
	walked, err := os.Lstat(victim)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(victim); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, victim); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	m := &Manifest{}
	w := &archiveWriter{tw: tw, m: m, opts: &CreateOptions{}}
	if err := w.writeFile(victim, "servers/server.properties", walked); err != nil {
		t.Fatalf("writeFile: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if len(m.Entries) != 0 {
		t.Fatalf("swapped file was archived: %+v", m.Entries)
	}
	if strings.Contains(buf.String(), "secret") {
		t.Fatal("content of the symlink target ended up in the archive")
	}
	if len(m.Notices) != 1 || m.Notices[0].Path != victim {
		t.Fatalf("expected one notice for %s, got %+v", victim, m.Notices)
	}
}

// TestWriteMigrationStateIgnoresPlantedTempSymlink: the state file lives in the config
// folder, which belongs to the service user, but is written by root. A symlink planted at
// the old fixed temp name must not redirect the write.
func TestWriteMigrationStateIgnoresPlantedTempSymlink(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	writeFile(t, victim, "untouched", 0644)
	statePath := filepath.Join(dir, "etc", MigrationStateName)
	if err := os.MkdirAll(filepath.Dir(statePath), 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, statePath+".tmp"); err != nil {
		t.Fatal(err)
	}

	if err := writeMigrationState(statePath, &MigrationState{Status: MigrationComplete, Source: "/etc/pufferpanel/config.json"}); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, victim); got != "untouched" {
		t.Fatalf("symlink target was overwritten: %q", got)
	}
	st, err := os.Lstat(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Mode().IsRegular() || st.Mode().Perm() != 0600 {
		t.Fatalf("state file must be a regular 0600 file, got %v", st.Mode())
	}
	s, err := ReadMigrationState(statePath)
	if err != nil || s == nil || s.Status != MigrationComplete {
		t.Fatalf("state not written: %+v %v", s, err)
	}
	entries, err := os.ReadDir(filepath.Dir(statePath))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".migration-state-") {
			t.Fatalf("temp file left behind: %s", e.Name())
		}
	}
}
