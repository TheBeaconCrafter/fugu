package backup

import (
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
