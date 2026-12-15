package backup

import (
	"archive/tar"
	"os"
	"path/filepath"
	"testing"
)

func TestRestoreLogsAndWebDirWithoutConfigKeys(t *testing.T) {
	base := t.TempDir()
	fi := newFakeInstall(t, filepath.Join(base, "src"))
	cfg, err := ParseConfig([]byte(readFile(t, fi.ConfigPath)))
	if err != nil {
		t.Fatal(err)
	}
	delete(cfg, "logs")
	delete(cfg["panel"].(map[string]interface{}), "web")
	data, _ := cfg.Marshal()
	writeFile(t, fi.ConfigPath, string(data), 0600)

	archive := filepath.Join(base, "b.tar.gz")
	createBackup(t, fi, archive, nil)
	newCfg := filepath.Join(base, "dst", "etc", "config.json")
	logs := filepath.Join(base, "dst", "log")
	web := filepath.Join(base, "dst", "www")
	if _, err := Restore(RestoreOptions{Archive: archive, TargetConfig: newCfg, DataRoot: filepath.Join(base, "dst", "data"), LogsDir: logs, WebDir: web, Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	l, err := LoadLayout(newCfg, "")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, l.Logs, logs)
	eq(t, l.WebFiles, web)
	if st, err := os.Stat(logs); err != nil || !st.IsDir() {
		t.Fatalf("logs dir not created: %v", err)
	}
}

func TestForcedRestoreKeepsSymlinkedDataRoot(t *testing.T) {
	base := t.TempDir()
	fi := newFakeInstall(t, filepath.Join(base, "src"))
	// move the data root to "another disk" and link it back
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
	writeFile(t, filepath.Join(bigDisk, "servers", "new-after-backup.json"), "{}", 0644)

	dry, err := Restore(RestoreOptions{Archive: archive, DryRun: true, Log: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range dry.Plan.Conflicts {
		found = found || c == fi.DataRoot
	}
	if !found {
		t.Fatalf("symlinked, non-empty data root not reported as conflict: %v", dry.Plan.Conflicts)
	}

	if _, err := Restore(RestoreOptions{Archive: archive, Force: true, Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(fi.DataRoot); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("data root symlink was replaced: %v %v", st.Mode(), err)
	}
	eq(t, readFile(t, filepath.Join(bigDisk, "servers", "abcd1234", "server.properties")), "motd=hello\n")
	if _, err := os.Stat(filepath.Join(bigDisk, "servers", "new-after-backup.json")); !os.IsNotExist(err) {
		t.Fatal("old data not replaced")
	}
	if dbCounts(t, fi.ConfigPath)["users"] != 1 {
		t.Fatal("database not restored")
	}
}

func TestWipeRefusesSymlinkToSystemFolder(t *testing.T) {
	link := filepath.Join(t.TempDir(), "root")
	if err := os.Symlink("/var/lib", link); err != nil {
		t.Fatal(err)
	}
	if err := checkWipeAllowed(link); err == nil {
		t.Fatal("a symlink to /var/lib must not be cleared")
	}
}

func TestGenericArchiveOnlyRestoresGenericComponents(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "target")
	archive := filepath.Join(base, "a.tar.gz")
	craftArchive(t, archive, []Component{{Name: "servers", Role: RoleServers, Kind: TypeDir, SourcePath: target}},
		[]tarEntry{{Name: "servers/x", Type: tar.TypeReg, Body: "x"}}, nil)
	res, err := Restore(RestoreOptions{Archive: archive, Log: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	if res.Plan.Targets[0].Skip == "" {
		t.Fatal("non-generic component of a generic archive not skipped")
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatal("restored a non-generic component of a generic archive")
	}
}
