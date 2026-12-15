package backup

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func createBackup(t *testing.T, fi *fakeInstall, out string, mod func(*CreateOptions)) *CreateResult {
	t.Helper()
	opts := DefaultCreateOptions()
	opts.ConfigPath = fi.ConfigPath
	opts.Output = out
	opts.Log = t.Logf
	if mod != nil {
		mod(&opts)
	}
	res, err := Create(opts)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	return res
}

func entryMap(m *Manifest) map[string]Entry {
	out := map[string]Entry{}
	for _, e := range m.Entries {
		out[e.Path] = e
	}
	return out
}

func TestCreateManifestContents(t *testing.T) {
	base := t.TempDir()
	fi := newFakeInstall(t, filepath.Join(base, "src"))
	out := filepath.Join(base, "out", "b.tar.gz")
	res := createBackup(t, fi, out, nil)

	st, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0600 {
		t.Fatalf("archive must be private, mode %v", st.Mode().Perm())
	}
	m := res.Manifest
	if m.FormatVersion != FormatVersion || m.SourceProduct != ProductPufferPanel || m.ConfigPath != fi.ConfigPath || m.DataRoot != fi.DataRoot {
		t.Fatalf("bad manifest header: %+v", m)
	}
	if m.Database.Format != DBFormatSQLite || m.Database.Dialect != "sqlite3" || len(m.Database.Migrations) == 0 {
		t.Fatalf("bad database info: %+v", m.Database)
	}
	entries := entryMap(m)
	for _, want := range []string{
		"config/config.json",
		"dataroot/servers/abcd1234.json",
		"dataroot/servers/abcd1234/world/region/r.0.0.mca",
		"dataroot/servers/abcd1234/emptydir",
		"dataroot/servers/abcd1234/empty.txt",
		"dataroot/binaries/java",
		"dataroot/sftp.key",
		"web/custom.css",
		"database/database.db",
	} {
		if _, ok := entries[want]; !ok {
			t.Errorf("missing entry %s", want)
		}
	}
	for _, unwanted := range []string{"dataroot/database.db", "dataroot/cache/big.zip", "dataroot/servers/abcd1234/evil-link"} {
		if _, ok := entries[unwanted]; ok {
			t.Errorf("unexpected entry %s", unwanted)
		}
	}
	if e := entries["dataroot/servers/abcd1234/props-link"]; e.Type != TypeSymlink || e.Link != "server.properties" {
		t.Errorf("symlink not recorded: %+v", e)
	}
	if e := entries["dataroot/servers/abcd1234/start.sh"]; e.Mode != 0755 || e.SHA256 == "" || !e.ModTime.Equal(fi.MTime) {
		t.Errorf("file metadata wrong: %+v", e)
	}
	found := false
	for _, n := range m.Notices {
		if strings.HasSuffix(n.Path, "evil-link") {
			found = true
		}
	}
	if !found {
		t.Errorf("escaping symlink not reported: %+v", m.Notices)
	}

	// cache included on request, servers excluded on request
	out2 := filepath.Join(base, "out", "b2.tar.gz")
	res2 := createBackup(t, fi, out2, func(o *CreateOptions) { o.IncludeCache = true; o.IncludeServers = false })
	e2 := entryMap(res2.Manifest)
	if _, ok := e2["dataroot/cache/big.zip"]; !ok {
		t.Error("cache not included")
	}
	if _, ok := e2["dataroot/servers/abcd1234.json"]; ok {
		t.Error("servers included although disabled")
	}
	if _, err := Verify(out2); err != nil {
		t.Fatal(err)
	}
}

func TestCreateRefusesOverwrite(t *testing.T) {
	base := t.TempDir()
	fi := newFakeInstall(t, filepath.Join(base, "src"))
	out := filepath.Join(base, "b.tar.gz")
	writeFile(t, out, "precious", 0644)

	opts := DefaultCreateOptions()
	opts.ConfigPath, opts.Output = fi.ConfigPath, out
	if _, err := Create(opts); !errors.Is(err, ErrOutputExists) {
		t.Fatalf("expected ErrOutputExists, got %v", err)
	}
	if readFile(t, out) != "precious" {
		t.Fatal("existing file modified")
	}
	opts.Force = true
	if _, err := Create(opts); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(out); err != nil {
		t.Fatal(err)
	}
	// no scratch files left next to the output
	ents, _ := os.ReadDir(base)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".fugu-backup-work-") {
			t.Fatalf("scratch dir left behind: %s", e.Name())
		}
	}
}

func TestVerifyDetectsCorruption(t *testing.T) {
	base := t.TempDir()
	fi := newFakeInstall(t, filepath.Join(base, "src"))
	out := filepath.Join(base, "b.tar.gz")
	createBackup(t, fi, out, nil)
	vr, err := Verify(out)
	if err != nil {
		t.Fatal(err)
	}
	if vr.Files == 0 || vr.Dirs == 0 || vr.Symlinks != 2 || len(vr.ConfigData) == 0 {
		t.Fatalf("unexpected verify stats: %+v", vr)
	}

	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	truncated := filepath.Join(base, "truncated.tar.gz")
	writeFile(t, truncated, string(data[:len(data)/2]), 0600)
	if _, err := Verify(truncated); !errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("truncated archive: expected ErrInvalidArchive, got %v", err)
	}
	notGz := filepath.Join(base, "x.tar.gz")
	writeFile(t, notGz, "hello", 0600)
	if _, err := Verify(notGz); !errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("garbage: expected ErrInvalidArchive, got %v", err)
	}
}

func TestRoundTripIntoNewRoot(t *testing.T) {
	base := t.TempDir()
	fi := newFakeInstall(t, filepath.Join(base, "src"))
	srcCounts := dbCounts(t, fi.ConfigPath)
	archive := filepath.Join(base, "b.tar.gz")
	createBackup(t, fi, archive, nil)

	dst := filepath.Join(base, "dst")
	newCfg := filepath.Join(dst, "etc", "fugu", "config.json")
	newRoot := filepath.Join(dst, "var", "lib", "fugu")
	newLogs := filepath.Join(dst, "var", "log", "fugu")
	newWeb := filepath.Join(dst, "var", "www", "fugu")

	// dry run changes nothing
	res, err := Restore(RestoreOptions{Archive: archive, TargetConfig: newCfg, DataRoot: newRoot, LogsDir: newLogs, WebDir: newWeb, DryRun: true, Log: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	if !res.DryRun || len(res.Plan.ConfigChanges) == 0 {
		t.Fatalf("bad dry-run result %+v", res.Plan)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatal("dry run created files")
	}

	res, err = Restore(RestoreOptions{Archive: archive, TargetConfig: newCfg, DataRoot: newRoot, LogsDir: newLogs, WebDir: newWeb, Log: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	if res.SafetyBackup != "" {
		t.Fatal("no safety backup expected for an empty target")
	}

	// config paths rewritten, everything else preserved
	l, err := LoadLayout(newCfg, "")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, l.DataRoot, newRoot)
	eq(t, l.SQLitePath, filepath.Join(newRoot, "database.db"))
	eq(t, l.Logs, newLogs)
	eq(t, l.WebFiles, newWeb)
	eq(t, l.Config.GetString("panel.database.url"), "file:"+filepath.Join(newRoot, "database.db")+"?cache=shared")
	eq(t, l.Config.GetString("panel.sessionKey"), fakeSessionKey)
	eq(t, l.Config.GetString("panel.token"), "PRIVATE-KEY-PEM")
	eq(t, l.Config.GetString("daemon.auth.clientSecret"), "node-secret")
	eq(t, l.Config.GetString("daemon.data.crashLimit"), "3")
	if st, _ := os.Stat(newCfg); st.Mode().Perm() != 0600 {
		t.Fatalf("config mode %v", st.Mode().Perm())
	}
	if st, err := os.Stat(newLogs); err != nil || !st.IsDir() {
		t.Fatal("logs dir not created")
	}

	// files, modes, mtimes, symlinks
	srv := filepath.Join(newRoot, "servers", "abcd1234")
	eq(t, readFile(t, filepath.Join(srv, "server.properties")), "motd=hello\n")
	eq(t, readFile(t, filepath.Join(srv, "world", "region", "r.0.0.mca")), readFile(t, filepath.Join(fi.DataRoot, "servers", "abcd1234", "world", "region", "r.0.0.mca")))
	eq(t, readFile(t, filepath.Join(newRoot, "sftp.key")), "-----BEGIN SFTP KEY-----")
	eq(t, readFile(t, filepath.Join(newWeb, "custom.css")), "body{}")
	checkMode := func(p string, want os.FileMode) {
		t.Helper()
		st, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != want {
			t.Errorf("%s mode %v want %v", p, st.Mode().Perm(), want)
		}
	}
	checkMode(filepath.Join(srv, "start.sh"), 0755)
	checkMode(filepath.Join(srv, "server.properties"), 0640)
	checkMode(filepath.Join(srv, "world", "region", "r.0.0.mca"), 0600)
	checkMode(filepath.Join(srv, "emptydir"), 0700)
	for _, p := range []string{filepath.Join(srv, "start.sh"), filepath.Join(srv, "emptydir"), filepath.Join(newRoot, "servers", "abcd1234.json")} {
		st, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if !st.ModTime().Equal(fi.MTime) {
			t.Errorf("%s mtime %v want %v", p, st.ModTime(), fi.MTime)
		}
	}
	if link, err := os.Readlink(filepath.Join(srv, "props-link")); err != nil || link != "server.properties" {
		t.Errorf("symlink not restored: %q %v", link, err)
	}
	if link, err := os.Readlink(filepath.Join(srv, "region-link")); err != nil || link != "world/region" {
		t.Errorf("dir symlink not restored: %q %v", link, err)
	}
	if _, err := os.Lstat(filepath.Join(srv, "evil-link")); !os.IsNotExist(err) {
		t.Error("escaping symlink was restored")
	}
	if _, err := os.Stat(filepath.Join(newRoot, "cache", "big.zip")); !os.IsNotExist(err) {
		t.Error("cache restored although not backed up")
	}

	// database usable, same rows
	dstCounts := dbCounts(t, newCfg)
	for k, v := range srcCounts {
		if dstCounts[k] != v {
			t.Errorf("table %s: %d rows, want %d", k, dstCounts[k], v)
		}
	}

	// source untouched
	if dbCounts(t, fi.ConfigPath)["users"] != 1 {
		t.Fatal("source database changed")
	}
}

func TestRoundTripJSONLDatabase(t *testing.T) {
	base := t.TempDir()
	fi := newFakeInstall(t, filepath.Join(base, "src"))
	srcCounts := dbCounts(t, fi.ConfigPath)
	archive := filepath.Join(base, "b.tar.gz")
	res := createBackup(t, fi, archive, func(o *CreateOptions) { o.DBFormat = DBFormatJSONL })
	if res.Manifest.Database.Format != DBFormatJSONL {
		t.Fatalf("format %s", res.Manifest.Database.Format)
	}
	if _, ok := entryMap(res.Manifest)["database/users.jsonl"]; !ok {
		t.Fatal("users.jsonl missing")
	}

	newCfg := filepath.Join(base, "dst", "config.json")
	newRoot := filepath.Join(base, "dst", "data")
	if _, err := Restore(RestoreOptions{Archive: archive, TargetConfig: newCfg, DataRoot: newRoot, Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	dstCounts := dbCounts(t, newCfg)
	for k, v := range srcCounts {
		if dstCounts[k] != v {
			t.Errorf("table %s: %d rows, want %d", k, dstCounts[k], v)
		}
	}
	if _, err := os.Stat(filepath.Join(newRoot, "database.db")); err != nil {
		t.Fatal(err)
	}
	// scratch dir removed
	ents, _ := os.ReadDir(newRoot)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".fugu-restore-db-") {
			t.Fatal("scratch dir left behind")
		}
	}
}

func TestRestoreRefusesNonEmptyTargetAndForceTakesSafetyBackup(t *testing.T) {
	base := t.TempDir()
	fi := newFakeInstall(t, filepath.Join(base, "src"))
	archive := filepath.Join(base, "archives", "b.tar.gz")
	createBackup(t, fi, archive, nil)

	newCfg := filepath.Join(base, "dst", "etc", "config.json")
	newRoot := filepath.Join(base, "dst", "data")
	writeFile(t, filepath.Join(newRoot, "precious.txt"), "do not lose me", 0644)

	_, err := Restore(RestoreOptions{Archive: archive, TargetConfig: newCfg, DataRoot: newRoot, Log: t.Logf})
	if !errors.Is(err, ErrTargetNotEmpty) {
		t.Fatalf("expected ErrTargetNotEmpty, got %v", err)
	}
	eq(t, readFile(t, filepath.Join(newRoot, "precious.txt")), "do not lose me")

	// dry run reports conflicts without failing
	res, err := Restore(RestoreOptions{Archive: archive, TargetConfig: newCfg, DataRoot: newRoot, DryRun: true})
	if err != nil || len(res.Plan.Conflicts) == 0 {
		t.Fatalf("dry run: %v %+v", err, res)
	}

	safetyDir := filepath.Join(base, "safety")
	res, err = Restore(RestoreOptions{Archive: archive, TargetConfig: newCfg, DataRoot: newRoot, Force: true, SafetyBackupDir: safetyDir, Log: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	if res.SafetyBackup == "" {
		t.Fatal("no safety backup taken")
	}
	if _, err := os.Stat(filepath.Join(newRoot, "precious.txt")); !os.IsNotExist(err) {
		t.Fatal("forced restore should replace target contents")
	}
	// relocating restores never touch paths of the source installation: unmapped
	// absolute paths (web files, logs) move under the new data root
	eq(t, readFile(t, filepath.Join(fi.Web, "custom.css")), "body{}")
	eq(t, readFile(t, filepath.Join(newRoot, "www", "custom.css")), "body{}")
	if res.Plan.Layout.Logs != filepath.Join(newRoot, "logs") {
		t.Fatalf("logs not relocated: %s", res.Plan.Layout.Logs)
	}
	// the safety backup holds the replaced data and can be restored
	vr, err := Verify(res.SafetyBackup)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range vr.Manifest.Entries {
		if strings.HasSuffix(e.Path, "/precious.txt") {
			found = true
		}
	}
	if !found {
		t.Fatalf("safety backup does not contain the replaced file: %+v", vr.Manifest.Entries)
	}
	if err := os.RemoveAll(newRoot); err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(RestoreOptions{Archive: res.SafetyBackup, Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	eq(t, readFile(t, filepath.Join(newRoot, "precious.txt")), "do not lose me")
}

func TestRestoreOverExistingInstallWithConfig(t *testing.T) {
	// restoring onto the original location (disaster recovery) after data changed
	base := t.TempDir()
	fi := newFakeInstall(t, filepath.Join(base, "src"))
	archive := filepath.Join(base, "b.tar.gz")
	createBackup(t, fi, archive, nil)
	writeFile(t, filepath.Join(fi.DataRoot, "servers", "abcd1234", "server.properties"), "motd=changed\n", 0644)
	writeFile(t, filepath.Join(fi.DataRoot, "servers", "new.json"), "{}", 0644)

	res, err := Restore(RestoreOptions{Archive: archive, Force: true, SafetyBackupDir: filepath.Join(base, "safety"), Log: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Plan.ConfigChanges) != 0 {
		t.Fatalf("restore in place must not change config: %+v", res.Plan.ConfigChanges)
	}
	eq(t, readFile(t, filepath.Join(fi.DataRoot, "servers", "abcd1234", "server.properties")), "motd=hello\n")
	if _, err := os.Stat(filepath.Join(fi.DataRoot, "servers", "new.json")); !os.IsNotExist(err) {
		t.Fatal("file created after the backup should be gone")
	}
	dbCounts(t, fi.ConfigPath)
	// safety backup is a full installation backup and verifies
	for _, p := range strings.Split(res.SafetyBackup, ", ") {
		if _, err := Verify(p); err != nil {
			t.Fatal(err)
		}
	}
}
