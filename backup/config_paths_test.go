package backup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveLayoutRejectsWindowsPaths(t *testing.T) {
	for _, tt := range []struct{ key, value string }{
		{KeyDataRoot, `C:\pufferpanel\data`},
		{KeyDataRoot, `D:/pufferpanel`},
		{KeyServers, `\\fileserver\share\servers`},
		{KeyLogs, `C:\pufferpanel\logs`},
		{KeyDBURL, `file:C:\pufferpanel\database.db`},
	} {
		cfg := ConfigMap{}
		cfg.Set(tt.key, tt.value)
		if _, err := ResolveLayout(cfg, "/etc/fugu/config.json", ""); err == nil || !strings.Contains(err.Error(), "Windows") {
			t.Errorf("%s=%s: expected a Windows path error, got %v", tt.key, tt.value, err)
		}
	}
	// a relative name that merely contains a colon is fine
	cfg := ConfigMap{}
	cfg.Set(KeyServers, "srv:1")
	if _, err := ResolveLayout(cfg, "/etc/fugu/config.json", ""); err != nil {
		t.Error(err)
	}
}

func TestSQLiteURLPercentEncoding(t *testing.T) {
	p, ok := SQLiteFileFromURL("file:/var/lib/pp%20data/data%25base.db?cache=shared")
	if !ok || p != "/var/lib/pp data/data%base.db" {
		t.Fatalf("got %q %v", p, ok)
	}
	// plain paths (no file: prefix) are not URIs and are taken literally
	if p, _ := SQLiteFileFromURL("/var/lib/pp%20data/x.db?cache=shared"); p != "/var/lib/pp%20data/x.db" {
		t.Fatalf("got %q", p)
	}
	eq(t, ReplaceSQLitePath("file:/a/b.db?cache=shared", "/new dir/50%/x#1.db"), "file:/new dir/50%25/x%231.db?cache=shared")
	eq(t, ReplaceSQLitePath("/a/b.db", "/new/50%/x.db"), "/new/50%/x.db")

	// end to end: a database in a folder whose name needs escaping is backed up and restored
	base := t.TempDir()
	fi := newFakeInstall(t, filepath.Join(base, "src"))
	odd := filepath.Join(fi.DataRoot, "db 50%#dir")
	if err := os.MkdirAll(odd, 0755); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"", "-wal", "-shm"} {
		if _, err := os.Stat(fi.DBPath + s); err == nil {
			if err := os.Rename(fi.DBPath+s, filepath.Join(odd, "database.db"+s)); err != nil {
				t.Fatal(err)
			}
		}
	}
	cfg, _ := ParseConfig([]byte(readFile(t, fi.ConfigPath)))
	cfg.Set(KeyDBURL, "file:"+strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(odd, "%", "%25"), " ", "%20"), "#", "%23")+"/database.db?cache=shared")
	data, _ := cfg.Marshal()
	writeFile(t, fi.ConfigPath, string(data), 0600)
	srcCounts := dbCounts(t, fi.ConfigPath)

	archive := filepath.Join(base, "b.tar.gz")
	res := createBackup(t, fi, archive, nil)
	if res.Manifest.Database.Format != DBFormatSQLite {
		t.Fatalf("database not backed up: %+v", res.Manifest.Database)
	}
	newCfg := filepath.Join(base, "dst", "config.json")
	if _, err := Restore(RestoreOptions{Archive: archive, TargetConfig: newCfg, DataRoot: filepath.Join(base, "dst", "data"), Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	if got := dbCounts(t, newCfg)["users"]; got != srcCounts["users"] {
		t.Fatalf("users %d want %d", got, srcCounts["users"])
	}
}
