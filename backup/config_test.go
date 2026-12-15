package backup

import (
	"strings"
	"testing"
)

func TestConfigMapGetSetCaseInsensitive(t *testing.T) {
	cfg, err := ParseConfig([]byte(`{"Panel":{"Database":{"URL":"file:x.db"}},"daemon":{"data":{"crashLimit":3}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.GetString("panel.database.url"); got != "file:x.db" {
		t.Fatalf("got %q", got)
	}
	cfg.Set("panel.database.url", "file:y.db")
	cfg.Set("daemon.data.root", "/var/lib/fugu")
	out, err := cfg.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{`"URL": "file:y.db"`, `"Panel"`, `"root": "/var/lib/fugu"`, `"crashLimit": 3`} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %s in\n%s", want, s)
		}
	}
	if strings.Contains(s, `"url"`) {
		t.Fatalf("key spelling not kept:\n%s", s)
	}
	// clone is deep
	c := cfg.Clone()
	c.Set("panel.database.url", "changed")
	if cfg.GetString("panel.database.url") != "file:y.db" {
		t.Fatal("clone shares state")
	}
}

func TestParseConfigEmptyAndInvalid(t *testing.T) {
	cfg, err := ParseConfig([]byte("  \n"))
	if err != nil || len(cfg) != 0 {
		t.Fatalf("empty config: %v %v", cfg, err)
	}
	if _, err := ParseConfig([]byte("{nope")); err == nil {
		t.Fatal("expected error")
	}
}

func TestResolveLayout(t *testing.T) {
	tests := []struct {
		name   string
		json   string
		check  func(t *testing.T, l *Layout)
		config string
	}{
		{
			name:   "packaged defaults",
			config: "/etc/pufferpanel/config.json",
			json:   `{"logs":"/var/log/pufferpanel","panel":{"database":{"dialect":"sqlite3","url":"file:/var/lib/pufferpanel/database.db?cache=shared"},"web":{"files":"/var/www/pufferpanel"}},"daemon":{"data":{"root":"/var/lib/pufferpanel"}}}`,
			check: func(t *testing.T, l *Layout) {
				eq(t, l.DataRoot, "/var/lib/pufferpanel")
				eq(t, l.Servers, "/var/lib/pufferpanel/servers")
				eq(t, l.Cache, "/var/lib/pufferpanel/cache")
				eq(t, l.Binaries, "/var/lib/pufferpanel/binaries")
				eq(t, l.Backups, "/var/lib/pufferpanel/backups")
				eq(t, l.SftpKey, "/var/lib/pufferpanel/sftp.key")
				eq(t, l.Logs, "/var/log/pufferpanel")
				eq(t, l.WebFiles, "/var/www/pufferpanel")
				eq(t, l.SQLitePath, "/var/lib/pufferpanel/database.db")
				eq(t, l.DBDialect, "sqlite3")
				eq(t, l.EmailTemplates, "")
			},
		},
		{
			name:   "empty config uses relative defaults against config dir",
			config: "/opt/pp/config.json",
			json:   `{}`,
			check: func(t *testing.T, l *Layout) {
				// no root: dirname of the "servers" default, like config.LoadConfigFile
				eq(t, l.DataRoot, "/opt/pp")
				eq(t, l.Servers, "/opt/pp/servers")
				eq(t, l.Logs, "/opt/pp/logs")
				eq(t, l.WebFiles, "/opt/pp/www")
				eq(t, l.SQLitePath, "/opt/pp/pufferpanel.db")
			},
		},
		{
			name:   "absolute data folders outside root and relative root",
			config: "/srv/pp/config.json",
			json:   `{"daemon":{"data":{"root":"data","servers":"/mnt/games","cache":"c"},"sftp":{"key":"/etc/ssh/pp.key"}},"panel":{"email":{"templateFolder":"mail"}}}`,
			check: func(t *testing.T, l *Layout) {
				eq(t, l.DataRoot, "/srv/pp/data")
				eq(t, l.Servers, "/mnt/games")
				eq(t, l.Cache, "/srv/pp/data/c")
				eq(t, l.SftpKey, "/etc/ssh/pp.key")
				eq(t, l.EmailTemplates, "/srv/pp/mail")
			},
		},
		{
			name:   "external database",
			config: "/etc/pufferpanel/config.json",
			json:   `{"panel":{"database":{"dialect":"mysql","url":"user:pw@tcp(db)/pp"}}}`,
			check: func(t *testing.T, l *Layout) {
				eq(t, l.DBDialect, "mysql")
				eq(t, l.SQLitePath, "")
			},
		},
		{
			name:   "in-memory sqlite",
			config: "/etc/pufferpanel/config.json",
			json:   `{"panel":{"database":{"url":"file::memory:?cache=shared"}}}`,
			check: func(t *testing.T, l *Layout) {
				eq(t, l.SQLitePath, "")
			},
		},
		{
			name:   "panel disabled",
			config: "/etc/pufferpanel/config.json",
			json:   `{"panel":{"enable":false}}`,
			check: func(t *testing.T, l *Layout) {
				if l.PanelEnabled {
					t.Fatal("panel should be disabled")
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := ParseConfig([]byte(tt.json))
			if err != nil {
				t.Fatal(err)
			}
			l, err := ResolveLayout(cfg, tt.config, "")
			if err != nil {
				t.Fatal(err)
			}
			tt.check(t, l)
		})
	}
}

func TestSQLiteURLHelpers(t *testing.T) {
	tests := []struct {
		url, newPath, want string
	}{
		{"file:/var/lib/pufferpanel/database.db?cache=shared", "/var/lib/fugu/database.db", "file:/var/lib/fugu/database.db?cache=shared"},
		{"file:///var/lib/pufferpanel/database.db", "/var/lib/fugu/database.db", "file:///var/lib/fugu/database.db"},
		{"/var/lib/pufferpanel/database.db", "/x.db", "/x.db"},
		{"", "/x.db", "file:/x.db"},
	}
	for _, tt := range tests {
		if got := ReplaceSQLitePath(tt.url, tt.newPath); got != tt.want {
			t.Errorf("ReplaceSQLitePath(%q) = %q want %q", tt.url, got, tt.want)
		}
	}
	if p, ok := SQLiteFileFromURL("file:/a/b.db?_loc=auto"); !ok || p != "/a/b.db" {
		t.Errorf("got %q %v", p, ok)
	}
	if _, ok := SQLiteFileFromURL("file:test?mode=memory"); ok {
		t.Error("memory db reported as file")
	}
}

func TestPathMapperRewrite(t *testing.T) {
	m := PathMapper{
		{From: "/var/lib/pufferpanel", To: "/var/lib/fugu"},
		{From: "/var/lib/pufferpanel/servers", To: "/srv/games"},
		{From: "/etc/pufferpanel/", To: "/etc/fugu"},
		{From: "", To: "/ignored"},
	}
	tests := []struct {
		in, want string
		ok       bool
	}{
		{"/var/lib/pufferpanel", "/var/lib/fugu", true},
		{"/var/lib/pufferpanel/cache", "/var/lib/fugu/cache", true},
		{"/var/lib/pufferpanel/servers/x", "/srv/games/x", true},
		{"/var/lib/pufferpanel2/x", "/var/lib/pufferpanel2/x", false},
		{"/etc/pufferpanel/config.json", "/etc/fugu/config.json", true},
		{"/var/log/pufferpanel/", "/var/log/pufferpanel", false},
	}
	for _, tt := range tests {
		got, ok := m.Rewrite(tt.in)
		if got != tt.want || ok != tt.ok {
			t.Errorf("Rewrite(%q) = %q,%v want %q,%v", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}

func eq(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}
