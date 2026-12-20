package services

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/backup/target"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
)

func withBackupKey(t *testing.T, key string) {
	t.Helper()
	old := config.BackupSecretKey.Value()
	_ = config.BackupSecretKey.Set(key, false)
	t.Cleanup(func() { _ = config.BackupSecretKey.Set(old, false) })
}

func TestBackupSecretRoundTrip(t *testing.T) {
	withBackupKey(t, strings.Repeat("0f", 32))
	tests := []string{"", "short-password", "ünïcode ✓", strings.Repeat("x", 4096)}
	for _, plain := range tests {
		enc, err := EncryptBackupSecret(plain)
		if err != nil {
			t.Fatal(err)
		}
		if plain == "" && enc != "" {
			t.Fatal("empty secret must stay empty")
		}
		if plain != "" && (strings.Contains(enc, plain) || !strings.HasPrefix(enc, backupSecretPrefix)) {
			t.Fatalf("secret not encrypted: %q", enc)
		}
		dec, err := DecryptBackupSecret(enc)
		if err != nil || dec != plain {
			t.Fatalf("round trip failed: %q %v", dec, err)
		}
	}

	enc, _ := EncryptBackupSecret("pw")
	enc2, _ := EncryptBackupSecret("pw")
	if enc == enc2 {
		t.Fatal("nonce must differ between encryptions")
	}

	// another key cannot decrypt
	withBackupKey(t, "a passphrase instead of hex")
	if _, err := DecryptBackupSecret(enc); err != ErrBackupSecretUndecryptable {
		t.Fatalf("expected undecryptable, got %v", err)
	}
	for _, bad := range []string{"plain", "v1:!!!", "v1:" + "AAAA"} {
		if _, err := DecryptBackupSecret(bad); err != ErrBackupSecretUndecryptable {
			t.Fatalf("%q: expected undecryptable, got %v", bad, err)
		}
	}
}

func TestBackupTargetApply(t *testing.T) {
	withBackupKey(t, strings.Repeat("0f", 32))
	bt := &BackupTargets{}
	pw := "secret"
	empty := ""
	davCfg := json.RawMessage(`{"url":"https://dav.example.com/remote.php/dav","username":"u","basePath":"fugu","unknown":1}`)

	tests := []struct {
		name    string
		start   models.BackupTarget
		req     models.BackupTargetRequest
		wantErr string
		check   func(t *testing.T, m *models.BackupTarget)
	}{
		{name: "new needs name", req: models.BackupTargetRequest{Type: "local", Config: json.RawMessage(`{"path":"/srv/b"}`)}, wantErr: "name"},
		{name: "new needs type", req: models.BackupTargetRequest{Name: "x"}, wantErr: "type"},
		{name: "unknown type", req: models.BackupTargetRequest{Name: "x", Type: "s3"}, wantErr: "type"},
		{name: "relative local path", req: models.BackupTargetRequest{Name: "x", Type: "local", Config: json.RawMessage(`{"path":"rel"}`)}, wantErr: "config"},
		{name: "webdav credentials in url", req: models.BackupTargetRequest{Name: "x", Type: "webdav", Config: json.RawMessage(`{"url":"https://a:b@h/"}`)}, wantErr: "config"},
		{name: "webdav traversal base path", req: models.BackupTargetRequest{Name: "x", Type: "webdav", Config: json.RawMessage(`{"url":"https://h/","basePath":"../x"}`)}, wantErr: "config"},
		{name: "control chars in name", req: models.BackupTargetRequest{Name: "a\x00b", Type: "local", Config: json.RawMessage(`{"path":"/srv/b"}`)}, wantErr: "name"},
		{name: "password on local target", req: models.BackupTargetRequest{Name: "x", Type: "local", Config: json.RawMessage(`{"path":"/srv/b"}`), Password: &pw}, wantErr: "password"},
		{
			name: "new webdav", req: models.BackupTargetRequest{Name: " dav ", Type: "webdav", Config: davCfg, Password: &pw},
			check: func(t *testing.T, m *models.BackupTarget) {
				if m.Name != "dav" || m.Secret == "" || strings.Contains(m.Secret, pw) || strings.Contains(m.Config, "unknown") || strings.Contains(m.Config, "password") {
					t.Fatalf("unexpected target %+v", m)
				}
				v := models.FromBackupTarget(m)
				data, _ := json.Marshal(v)
				if strings.Contains(string(data), m.Secret) || !v.HasPassword {
					t.Fatalf("view leaks secret or misses hasPassword: %s", data)
				}
			},
		},
		{
			name: "update keeps password when omitted", start: models.BackupTarget{ID: 1, Name: "dav", Type: "webdav", Config: string(davCfg), Secret: "v1:keep"},
			req: models.BackupTargetRequest{Name: "renamed"},
			check: func(t *testing.T, m *models.BackupTarget) {
				if m.Secret != "v1:keep" || m.Name != "renamed" {
					t.Fatalf("unexpected %+v", m)
				}
			},
		},
		{
			name: "update clears password", start: models.BackupTarget{ID: 1, Name: "dav", Type: "webdav", Config: string(davCfg), Secret: "v1:keep"},
			req: models.BackupTargetRequest{Password: &empty},
			check: func(t *testing.T, m *models.BackupTarget) {
				if m.Secret != "" {
					t.Fatalf("password not cleared")
				}
			},
		},
		{
			name: "type cannot change", start: models.BackupTarget{ID: 1, Name: "dav", Type: "webdav", Config: string(davCfg)},
			req: models.BackupTargetRequest{Type: "local"}, wantErr: "type",
		},
		{
			name:    "changing webdav host without password rejected",
			start:   models.BackupTarget{ID: 1, Name: "dav", Type: "webdav", Config: string(davCfg), Secret: "v1:keep"},
			req:     models.BackupTargetRequest{Config: json.RawMessage(`{"url":"https://attacker.example/dav","username":"u","basePath":"fugu"}`)},
			wantErr: "password",
		},
		{
			name:    "downgrading webdav scheme without password rejected",
			start:   models.BackupTarget{ID: 1, Name: "dav", Type: "webdav", Config: string(davCfg), Secret: "v1:keep"},
			req:     models.BackupTargetRequest{Config: json.RawMessage(`{"url":"http://dav.example.com/remote.php/dav","username":"u","basePath":"fugu"}`)},
			wantErr: "password",
		},
		{
			name:    "enabling insecureSkipVerify without password rejected",
			start:   models.BackupTarget{ID: 1, Name: "dav", Type: "webdav", Config: string(davCfg), Secret: "v1:keep"},
			req:     models.BackupTargetRequest{Config: json.RawMessage(`{"url":"https://dav.example.com/remote.php/dav","username":"u","basePath":"fugu","insecureSkipVerify":true}`)},
			wantErr: "password",
		},
		{
			name:  "changing webdav basePath on same host keeps password",
			start: models.BackupTarget{ID: 1, Name: "dav", Type: "webdav", Config: string(davCfg), Secret: "v1:keep"},
			req:   models.BackupTargetRequest{Config: json.RawMessage(`{"url":"https://dav.example.com/remote.php/dav","username":"u","basePath":"other"}`)},
			check: func(t *testing.T, m *models.BackupTarget) {
				if m.Secret != "v1:keep" {
					t.Fatalf("password should be kept on same endpoint")
				}
			},
		},
		{
			name:  "changing webdav host WITH new password succeeds",
			start: models.BackupTarget{ID: 1, Name: "dav", Type: "webdav", Config: string(davCfg), Secret: "v1:keep"},
			req:   models.BackupTargetRequest{Config: json.RawMessage(`{"url":"https://new.example/dav","username":"u","basePath":"fugu"}`), Password: &pw},
			check: func(t *testing.T, m *models.BackupTarget) {
				if m.Secret == "" || m.Secret == "v1:keep" {
					t.Fatalf("expected re-encrypted secret, got %q", m.Secret)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := tt.start
			err := bt.Apply(&m, &tt.req)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(errorField(err), tt.wantErr) {
					t.Fatalf("expected error on %s, got %v", tt.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tt.check != nil {
				tt.check(t, &m)
			}
		})
	}
}

func errorField(err error) string {
	var pe *pufferpanel.Error
	if errors.As(err, &pe) {
		if f, ok := pe.Meta["field"].(string); ok {
			return f
		}
	}
	return err.Error()
}

func TestValidateBackupPolicy(t *testing.T) {
	tests := []struct {
		name string
		p    models.BackupPolicy
		ok   bool
	}{
		{"disabled empty", models.BackupPolicy{Scope: "server"}, true},
		{"enabled needs schedule", models.BackupPolicy{Scope: "server", Enabled: true}, false},
		{"cron", models.BackupPolicy{Scope: "server", Enabled: true, Schedule: "0 3 * * *"}, true},
		{"descriptor", models.BackupPolicy{Scope: "server", Enabled: true, Schedule: "@daily"}, true},
		{"bad cron", models.BackupPolicy{Scope: "server", Enabled: true, Schedule: "every day"}, false},
		{"seconds field rejected", models.BackupPolicy{Scope: "server", Enabled: true, Schedule: "0 0 3 * * *"}, false},
		{"tz in cron rejected", models.BackupPolicy{Scope: "server", Enabled: true, Schedule: "TZ=UTC 0 3 * * *"}, false},
		{"interval", models.BackupPolicy{Scope: "server", Enabled: true, IntervalMinutes: 60}, true},
		{"interval too small", models.BackupPolicy{Scope: "server", Enabled: true, IntervalMinutes: 1}, false},
		{"timezone", models.BackupPolicy{Scope: "server", Schedule: "@daily", Timezone: "Europe/Berlin"}, true},
		{"bad timezone", models.BackupPolicy{Scope: "server", Schedule: "@daily", Timezone: "Mars/Olympus"}, false},
		{"negative keep", models.BackupPolicy{Scope: "server", KeepLast: -1}, false},
		{"huge age", models.BackupPolicy{Scope: "server", MaxAgeDays: 99999}, false},
		{"newline in command", models.BackupPolicy{Scope: "server", PreCommand: "say a\nstop"}, false},
		{"format", models.BackupPolicy{Scope: "server", Format: "tar.zst"}, true},
		{"bad format", models.BackupPolicy{Scope: "server", Format: "rar"}, false},
		{"panel stop server", models.BackupPolicy{Scope: "panel", StopServer: true}, false},
		{"panel command", models.BackupPolicy{Scope: "panel", PreCommand: "x"}, false},
		{"panel ok", models.BackupPolicy{Scope: "panel", Enabled: true, Schedule: "@weekly", KeepLast: 4}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := tt.p
			err := ValidateBackupPolicy(&p)
			if tt.ok != (err == nil) {
				t.Fatalf("ok=%v, got %v", tt.ok, err)
			}
		})
	}
}

func TestNextBackupRun(t *testing.T) {
	after := time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)
	tests := []struct {
		name string
		p    models.BackupPolicy
		want time.Time
		ok   bool
	}{
		{"disabled", models.BackupPolicy{Schedule: "@daily"}, time.Time{}, false},
		{"no schedule", models.BackupPolicy{Enabled: true}, time.Time{}, false},
		{"interval", models.BackupPolicy{Enabled: true, IntervalMinutes: 90}, after.Add(90 * time.Minute), true},
		{"cron utc", models.BackupPolicy{Enabled: true, Schedule: "0 3 * * *", Timezone: "UTC"}, time.Date(2026, 12, 16, 3, 0, 0, 0, time.UTC), true},
		{"cron berlin", models.BackupPolicy{Enabled: true, Schedule: "0 3 * * *", Timezone: "Europe/Berlin"}, time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok, err := NextBackupRun(&tt.p, after)
			if err != nil || ok != tt.ok || !got.Equal(tt.want) {
				t.Fatalf("got %v %v %v, want %v %v", got, ok, err, tt.want, tt.ok)
			}
		})
	}
}

func TestBackupRetention(t *testing.T) {
	r := BackupRetention(&models.BackupPolicy{KeepLast: 3, MaxAgeDays: 2})
	if r != (target.Retention{KeepLast: 3, MaxAge: 48 * time.Hour}) {
		t.Fatalf("unexpected retention %+v", r)
	}
}
