package beaconlabs

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
)

func testKey(t *testing.T) []byte {
	t.Helper()
	k, err := DeriveKey([]byte("test-seed"), "test")
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestSealOpen(t *testing.T) {
	key := testKey(t)
	sealed, err := Seal(key, "hunter2")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(sealed, sealPrefix) || strings.Contains(sealed, "hunter2") {
		t.Fatalf("sealed = %q", sealed)
	}
	again, _ := Seal(key, "hunter2")
	if again == sealed {
		t.Fatal("nonce must differ between seals")
	}
	plain, err := Open(key, sealed)
	if err != nil || plain != "hunter2" {
		t.Fatalf("open = %q, %v", plain, err)
	}
	other, _ := DeriveKey([]byte("other-seed"), "test")
	if _, err = Open(other, sealed); err == nil {
		t.Fatal("wrong key must fail")
	}
	if _, err = Open(key, "plain"); err == nil {
		t.Fatal("unknown format must fail")
	}
	if s, _ := Seal(key, ""); s != "" {
		t.Fatal("empty stays empty")
	}
}

func sp(s string) *string { return &s }
func ip(i int) *int       { return &i }

func TestApplyUpdate(t *testing.T) {
	key := testKey(t)
	exists := func(id string) bool { return id == "proxy01" || id == "proxy02" }
	tests := []struct {
		name  string
		u     SettingsUpdate
		ok    bool
		check func(t *testing.T, v Settings, raw string)
	}{
		{"enable with servers", SettingsUpdate{Enabled: bp(true), ReadOnly: bp(false), ProxyServers: &[]string{"proxy01", "proxy02", "proxy01"}}, true, func(t *testing.T, v Settings, _ string) {
			if !v.Enabled || v.ReadOnly || len(v.ProxyServers) != 2 {
				t.Errorf("%+v", v)
			}
		}},
		{"unknown server", SettingsUpdate{ProxyServers: &[]string{"nope"}}, false, nil},
		{"bad server id", SettingsUpdate{ProxyServers: &[]string{"a,b"}}, false, nil},
		{"plugin dir traversal", SettingsUpdate{PluginDir: sp("../../etc")}, false, nil},
		{"absolute log file", SettingsUpdate{LogFile: sp("/var/log/syslog")}, false, nil},
		{"custom paths", SettingsUpdate{PluginDir: sp("plugins/beaconlabsvelocity/"), LogFile: sp("logs/proxy.log")}, true, func(t *testing.T, v Settings, _ string) {
			if v.PluginDir != "plugins/beaconlabsvelocity" || v.LogFile != "logs/proxy.log" {
				t.Errorf("%+v", v)
			}
		}},
		{"db settings and password", SettingsUpdate{Database: &DBUpdate{Host: sp("db.internal"), Port: ip(3307), Name: sp("velocity_db"), User: sp("velocity"), TLS: sp("skip-verify"), Password: sp("pw")}}, true, func(t *testing.T, v Settings, raw string) {
			if !v.Database.PasswordSet || v.Database.Port != 3307 || v.Database.TLS != "skip-verify" || v.Database.Driver != "mysql" {
				t.Errorf("%+v", v.Database)
			}
			if raw == "pw" || !strings.HasPrefix(raw, sealPrefix) {
				t.Errorf("password stored in clear: %q", raw)
			}
			if got, _ := Open(key, raw); got != "pw" {
				t.Errorf("sealed password does not open: %q", got)
			}
		}},
		{"bad port", SettingsUpdate{Database: &DBUpdate{Port: ip(0)}}, false, nil},
		{"bad host", SettingsUpdate{Database: &DBUpdate{Host: sp("db host; drop")}}, false, nil},
		{"bad db name", SettingsUpdate{Database: &DBUpdate{Name: sp("a/b")}}, false, nil},
		{"bad tls", SettingsUpdate{Database: &DBUpdate{TLS: sp("maybe")}}, false, nil},
		{"user with newline", SettingsUpdate{Database: &DBUpdate{User: sp("a\nb")}}, false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := DefaultSettings()
			err := ApplyUpdate(s, tt.u, exists, key)
			if (err == nil) != tt.ok {
				t.Fatalf("ok=%t err=%v", tt.ok, err)
			}
			if err != nil && !errors.Is(err, ErrInvalidSettings) {
				t.Errorf("error code: %v", err)
			}
			if tt.check != nil {
				tt.check(t, ToView(s), s.DBPassword)
			}
		})
	}

	// keep and clear the password
	s := DefaultSettings()
	_ = ApplyUpdate(s, SettingsUpdate{Database: &DBUpdate{Password: sp("pw")}}, nil, key)
	before := s.DBPassword
	if err := ApplyUpdate(s, SettingsUpdate{Database: &DBUpdate{Host: sp("db.internal"), TLS: sp("true")}}, nil, key); err != nil {
		t.Fatalf("initial host set failed: %v", err)
	}
	if s.DBPassword != before {
		t.Error("omitted password must be kept on initial host set")
	}
	// Changing unrelated field keeps password
	if err := ApplyUpdate(s, SettingsUpdate{Database: &DBUpdate{Name: sp("other_db")}}, nil, key); err != nil {
		t.Fatalf("db name update failed: %v", err)
	}
	if s.DBPassword != before {
		t.Error("omitted password must be kept when changing db name")
	}
	// Redirecting configured host, port, or downgrading TLS without password must fail
	if err := ApplyUpdate(s, SettingsUpdate{Database: &DBUpdate{Host: sp("attacker.example")}}, nil, key); !errors.Is(err, ErrInvalidSettings) {
		t.Fatalf("changing host without password must fail, got %v", err)
	}
	if err := ApplyUpdate(s, SettingsUpdate{Database: &DBUpdate{Port: ip(13306)}}, nil, key); !errors.Is(err, ErrInvalidSettings) {
		t.Fatalf("changing port without password must fail, got %v", err)
	}
	if err := ApplyUpdate(s, SettingsUpdate{Database: &DBUpdate{TLS: sp("false")}}, nil, key); !errors.Is(err, ErrInvalidSettings) {
		t.Fatalf("downgrading TLS without password must fail, got %v", err)
	}
	if s.DBHost != "db.internal" || s.DBPort != 3306 || s.DBTLS != "true" {
		t.Fatalf("rejected update mutated settings: %+v", s)
	}
	// Changing host WITH password succeeds
	if err := ApplyUpdate(s, SettingsUpdate{Database: &DBUpdate{Host: sp("db2.internal"), Password: sp("newpw")}}, nil, key); err != nil {
		t.Fatalf("changing host with password failed: %v", err)
	}
	_ = ApplyUpdate(s, SettingsUpdate{Database: &DBUpdate{ClearPassword: true}}, nil, key)
	if s.DBPassword != "" || ToView(s).Database.PasswordSet {
		t.Error("clearPassword must remove the password")
	}
}

func TestResolveServerAndPaths(t *testing.T) {
	s := DefaultSettings()
	if _, err := ResolveServer(s, ""); !errors.Is(err, ErrNoProxyServer) {
		t.Errorf("no servers: %v", err)
	}
	s.ProxyServers = "a1,b2"
	if v, _ := ResolveServer(s, ""); v != "a1" {
		t.Errorf("default = %q", v)
	}
	if v, _ := ResolveServer(s, "b2"); v != "b2" {
		t.Errorf("explicit = %q", v)
	}
	if _, err := ResolveServer(s, "c3"); !errors.Is(err, ErrUnknownServer) {
		t.Errorf("unknown: %v", err)
	}
	if PluginFile(s, "config.yml") != "plugins/BeaconLabsVelocity/config.yml" {
		t.Error(PluginFile(s, "config.yml"))
	}
}

func TestMySQLDSN(t *testing.T) {
	s := DefaultSettings()
	s.DBHost, s.DBPort, s.DBName, s.DBUser, s.DBTLS = "db.internal", 3306, "velocity_db", "velocity", "true"
	dsn := MySQLDSN(s, "p@ss/word")
	if !strings.HasPrefix(dsn, "velocity:p@ss/word@tcp(db.internal:3306)/velocity_db?") || !strings.Contains(dsn, "tls=true") || !strings.Contains(dsn, "timeout=5s") {
		t.Errorf("dsn = %s", dsn)
	}
	s.DBHost = "::1"
	if !strings.Contains(MySQLDSN(s, ""), "tcp([::1]:3306)") {
		t.Errorf("ipv6 dsn = %s", MySQLDSN(s, ""))
	}
}

type fakeGW struct {
	cmds    []string
	console []byte
	epoch   int64
	sendErr error
}

func (f *fakeGW) SendCommand(_, c string) error {
	if f.sendErr != nil {
		return f.sendErr
	}
	f.cmds = append(f.cmds, c)
	f.epoch++
	return nil
}
func (f *fakeGW) Console(_ string, epoch int64) ([]byte, int64, error) {
	if epoch >= f.epoch {
		return nil, f.epoch, nil
	}
	return f.console, f.epoch, nil
}
func (f *fakeGW) ReadFile(_, _ string) ([]byte, error) { return nil, ErrNotFound }
func (f *fakeGW) ReadFileTail(_, _ string, _ int) ([]byte, bool, error) {
	return nil, false, ErrNotFound
}
func (f *fakeGW) WriteFile(_, _ string, _ []byte) error { return nil }
func (f *fakeGW) ListDir(_, _ string) ([]pufferpanel.FileDesc, error) {
	return nil, ErrNotFound
}

func TestRunCommand(t *testing.T) {
	gw := &fakeGW{console: []byte("\x1b[32m[12:00:00 INFO]: BeaconLabs » Bob has been banned\x1b[0m\n"), epoch: 10}
	res, err := RunCommand(gw, "proxy01", "ban Bob 1d", 5*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if len(gw.cmds) != 1 || gw.cmds[0] != "ban Bob 1d" {
		t.Errorf("cmds = %v", gw.cmds)
	}
	if len(res.Output) != 1 || !strings.Contains(res.Output[0], "has been banned") || res.Server != "proxy01" {
		t.Errorf("res = %+v", res)
	}
	res, err = RunCommand(gw, "proxy01", "kick Bob", 0)
	if err != nil || len(res.Output) != 0 {
		t.Errorf("no wait: %+v %v", res, err)
	}
	gw.sendErr = ErrDaemon
	if _, err = RunCommand(gw, "proxy01", "kick Bob", 0); !errors.Is(err, ErrDaemon) {
		t.Errorf("send error: %v", err)
	}
}

func TestApplyUpdateTLSRankWithoutPassword(t *testing.T) {
	key := testKey(t)
	s := DefaultSettings()
	if err := ApplyUpdate(s, SettingsUpdate{Database: &DBUpdate{Host: sp("db.internal"), TLS: sp("skip-verify"), Password: sp("pw")}}, nil, key); err != nil {
		t.Fatal(err)
	}
	// skip-verify and preferred protect the same (nothing against an active attacker)
	if err := ApplyUpdate(s, SettingsUpdate{Database: &DBUpdate{TLS: sp("preferred")}}, nil, key); err != nil {
		t.Fatalf("skip-verify -> preferred: %v", err)
	}
	if err := ApplyUpdate(s, SettingsUpdate{Database: &DBUpdate{TLS: sp("true")}}, nil, key); err != nil {
		t.Fatalf("raising TLS: %v", err)
	}
	if err := ApplyUpdate(s, SettingsUpdate{Database: &DBUpdate{TLS: sp("preferred")}}, nil, key); !errors.Is(err, ErrInvalidSettings) {
		t.Fatalf("true -> preferred without password must fail, got %v", err)
	}
}
