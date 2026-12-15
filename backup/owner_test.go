package backup

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func statOwner(t *testing.T, p string) (int, int) {
	t.Helper()
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	st := fi.Sys().(*syscall.Stat_t)
	return int(st.Uid), int(st.Gid)
}

func requireRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root (run the tests in the golang container)")
	}
}

func TestRestoreOwnerDoesNotChownUnrelatedFiles(t *testing.T) {
	requireRoot(t)
	base := t.TempDir()
	fi := newFakeInstall(t, filepath.Join(base, "src"))
	archive := filepath.Join(base, "b.tar.gz")
	createBackup(t, fi, archive, nil)

	shared := filepath.Join(base, "shared-etc")
	sibling := filepath.Join(shared, "other", "secret")
	writeFile(t, sibling, "x", 0600)
	logs := filepath.Join(base, "shared-log")
	otherLog := filepath.Join(logs, "syslog")
	writeFile(t, otherLog, "x", 0600)

	newRoot := filepath.Join(base, "root")
	_, err := Restore(RestoreOptions{
		Archive: archive, TargetConfig: filepath.Join(shared, "config.json"), DataRoot: newRoot,
		LogsDir: logs, Owner: "4321:4322", Log: t.Logf,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(shared, "config.json"), filepath.Join(newRoot, "servers", "abcd1234", "server.properties"), filepath.Join(newRoot, "database.db")} {
		if uid, gid := statOwner(t, p); uid != 4321 || gid != 4322 {
			t.Errorf("%s owned by %d:%d, want 4321:4322", p, uid, gid)
		}
	}
	for _, p := range []string{shared, sibling, filepath.Dir(sibling), logs, otherLog} {
		if uid, gid := statOwner(t, p); uid != 0 || gid != 0 {
			t.Errorf("unrelated %s was chowned to %d:%d", p, uid, gid)
		}
	}
}

func TestRestorePreservesArchivedOwnership(t *testing.T) {
	requireRoot(t)
	base := t.TempDir()
	fi := newFakeInstall(t, filepath.Join(base, "src"))
	err := filepath.Walk(fi.Base, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		return os.Lchown(p, 1500, 1501)
	})
	if err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(base, "b.tar.gz")
	createBackup(t, fi, archive, nil)

	newCfg := filepath.Join(base, "dst", "etc", "config.json")
	newRoot := filepath.Join(base, "dst", "data")
	if _, err := Restore(RestoreOptions{Archive: archive, TargetConfig: newCfg, DataRoot: newRoot, Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		newCfg,
		newRoot,
		filepath.Join(newRoot, "servers"),
		filepath.Join(newRoot, "servers", "abcd1234", "start.sh"),
		filepath.Join(newRoot, "servers", "abcd1234", "props-link"),
		filepath.Join(newRoot, "sftp.key"),
		filepath.Join(newRoot, "database.db"), // a snapshot written by root, must get the source db's owner
	} {
		if uid, gid := statOwner(t, p); uid != 1500 || gid != 1501 {
			t.Errorf("%s owned by %d:%d, want 1500:1501", p, uid, gid)
		}
	}

	// an explicit owner wins over the archived one
	dst2 := filepath.Join(base, "dst2")
	if _, err := Restore(RestoreOptions{Archive: archive, TargetConfig: filepath.Join(dst2, "config.json"), DataRoot: filepath.Join(dst2, "data"), Owner: "1600:1601", Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	if uid, gid := statOwner(t, filepath.Join(dst2, "data", "servers", "abcd1234", "start.sh")); uid != 1600 || gid != 1601 {
		t.Errorf("explicit owner ignored: %d:%d", uid, gid)
	}
}

// TestRestoreOwnerFollowsSymlinkedDataRoot: --owner reaches the files of a data root that
// is a symlink to another disk.
func TestRestoreOwnerFollowsSymlinkedDataRoot(t *testing.T) {
	requireRoot(t)
	base := t.TempDir()
	fi := newFakeInstall(t, filepath.Join(base, "src"))
	bigDisk := filepath.Join(base, "bigdisk", "pufferpanel")
	if err := os.MkdirAll(filepath.Dir(bigDisk), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(fi.DataRoot, bigDisk); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(bigDisk, fi.DataRoot); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(base, "archives", "b.tar.gz")
	createBackup(t, fi, archive, nil)
	if _, err := Restore(RestoreOptions{Archive: archive, Force: true, Owner: "4400:4401", Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{bigDisk, filepath.Join(bigDisk, "servers", "abcd1234", "start.sh"), filepath.Join(bigDisk, "database.db")} {
		if uid, gid := statOwner(t, p); uid != 4400 || gid != 4401 {
			t.Errorf("%s owned by %d:%d, want 4400:4401", p, uid, gid)
		}
	}
}
