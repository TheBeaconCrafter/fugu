package backup

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// withNoFreeSpace makes every filesystem look full (except for what a restore frees).
func withNoFreeSpace(t *testing.T) {
	t.Helper()
	real := diskFree
	diskFree = func(p string) (uint64, uint64, error) {
		_, dev, err := real(p)
		return 0, dev, err
	}
	t.Cleanup(func() { diskFree = real })
}

// TestRestoreChecksFreeSpaceBeforeClearing: running out of disk halfway leaves a cleared
// target with partial data, so a restore that cannot fit refuses before changing anything.
func TestRestoreChecksFreeSpaceBeforeClearing(t *testing.T) {
	base := t.TempDir()
	fi := newFakeInstall(t, filepath.Join(base, "src"))
	archive := filepath.Join(base, "archives", "b.tar.gz")
	createBackup(t, fi, archive, nil)
	precious := filepath.Join(fi.DataRoot, "servers", "abcd1234", "server.properties")
	writeFile(t, precious, "changed after the backup", 0644)

	withNoFreeSpace(t)
	_, err := Restore(RestoreOptions{Archive: archive, Force: true, SafetyBackupDir: filepath.Join(base, "safety"), Log: t.Logf})
	if !errors.Is(err, ErrInsufficientSpace) {
		t.Fatalf("expected ErrInsufficientSpace, got %v", err)
	}
	eq(t, readFile(t, precious), "changed after the backup")
	if !strings.Contains(err.Error(), "nothing was changed") {
		t.Errorf("error should say the target is intact: %v", err)
	}
}

// TestRestoreCountsSpaceFreedByClearing: data that is replaced makes room for the restore.
func TestRestoreCountsSpaceFreedByClearing(t *testing.T) {
	base := t.TempDir()
	fi := newFakeInstall(t, filepath.Join(base, "src"))
	archive := filepath.Join(base, "archives", "b.tar.gz")
	createBackup(t, fi, archive, nil)
	// the existing installation holds more than the archive needs plus the reserve
	writeFile(t, filepath.Join(fi.DataRoot, "servers", "big.bin"), string(bytes.Repeat([]byte{7}, 48<<20)), 0644)

	withNoFreeSpace(t)
	if _, err := Restore(RestoreOptions{Archive: archive, Force: true, SafetyBackupDir: filepath.Join(base, "safety"), Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	eq(t, readFile(t, filepath.Join(fi.DataRoot, "servers", "abcd1234", "server.properties")), "motd=hello\n")
}
