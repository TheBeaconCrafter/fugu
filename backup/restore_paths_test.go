package backup

import (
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
