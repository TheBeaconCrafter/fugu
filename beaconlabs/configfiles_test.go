package beaconlabs

import (
	"strings"
	"testing"
)

const sampleConfig = `prefix: "<gold>BeaconLabs</gold> » "
übersicht: { "a": "ä" }
lobby-server: "lobby"
# Database Configuration (MariaDB/MySQL)
database:
  enabled: true # Set to true to enable database connection
  host: "db.internal"
  port: 3307
  database: "velocity_db"
  username: "velocity_user"
  password: 'it''s "secret"' # keep me
maintenance:
  enabled: false
whitelist:
  enabled: true
redis:
  enabled: true
  password: plainpw
  shared-secret: "s3cr3t" # Ä comment
  proxy-id: "eu"
legal:
  enabled: true
`

func TestRedactAndRestore(t *testing.T) {
	red, keys, err := RedactConfig("config.yml", []byte(sampleConfig))
	if err != nil {
		t.Fatal(err)
	}
	s := string(red)
	for _, secret := range []string{`it''s`, "plainpw", "s3cr3t"} {
		if strings.Contains(s, secret) {
			t.Fatalf("secret %q leaked:\n%s", secret, s)
		}
	}
	if len(keys) != 3 || keys[0] != "database.password" {
		t.Errorf("keys = %v", keys)
	}
	if !strings.Contains(s, `password: "********" # keep me`) || !strings.Contains(s, "# Database Configuration") {
		t.Errorf("formatting or comments lost:\n%s", s)
	}

	// edit something else, keep the placeholders
	edited := strings.Replace(s, "port: 3307", "port: 3308", 1)
	restored, err := RestoreSecrets("config.yml", []byte(edited), []byte(sampleConfig))
	if err != nil {
		t.Fatal(err)
	}
	db, err := ReadPluginDBConfig(restored)
	if err != nil {
		t.Fatal(err)
	}
	if db.Password != `it's "secret"` || db.Port != 3308 || db.Host != "db.internal" || !db.Enabled {
		t.Errorf("restored db config = %+v\n%s", db, restored)
	}
	if !strings.Contains(string(restored), "# keep me") {
		t.Errorf("comment lost:\n%s", restored)
	}
	parsed, err := ParseConfig("config.yml", restored)
	if err != nil {
		t.Fatal(err)
	}
	if parsed["redis"].(map[string]any)["shared-secret"] != RedactedValue {
		t.Errorf("parsed view not redacted: %v", parsed["redis"])
	}

	// a changed secret is kept as typed
	changed := strings.Replace(edited, `shared-secret: "********"`, `shared-secret: "new"`, 1)
	restored, err = RestoreSecrets("config.yml", []byte(changed), []byte(sampleConfig))
	if err != nil || !strings.Contains(string(restored), `shared-secret: "new"`) || !strings.Contains(string(restored), "plainpw") {
		t.Errorf("restore with changed secret: %v\n%s", err, restored)
	}

	// files without secrets pass through
	out, keys, err := RedactConfig("badwords.yml", []byte("badwords:\n  - x\n"))
	if err != nil || len(keys) != 0 || string(out) != "badwords:\n  - x\n" {
		t.Errorf("badwords redaction: %v %v %q", err, keys, out)
	}
}

func TestRedactRejectsBrokenYAML(t *testing.T) {
	if _, _, err := RedactConfig("config.yml", []byte("database:\n  password: [unclosed")); err == nil {
		t.Fatal("broken YAML must not be returned (could leak secrets)")
	}
}

func TestRedactAliasesMergesAndRestoreGuards(t *testing.T) {
	// 1. Secret via !!merge must be redacted
	merged := "defaults: &db\n  password: \"merge-secret\"\ndatabase:\n  <<: *db\n  host: db.internal\n"
	red, keys, err := RedactConfig("config.yml", []byte(merged))
	if err != nil {
		t.Fatalf("redact merged: %v", err)
	}
	if strings.Contains(string(red), "merge-secret") {
		t.Fatalf("merge secret leaked:\n%s", red)
	}
	if len(keys) != 1 || keys[0] != "database.password" {
		t.Fatalf("unexpected keys: %v", keys)
	}

	// 2. Anchored secret scalar fails closed rather than leaking
	aliased := "x: &pw \"alias-secret\"\ndatabase:\n  password: *pw\n"
	if out, _, err := RedactConfig("config.yml", []byte(aliased)); err == nil || strings.Contains(string(out), "alias-secret") {
		t.Fatalf("anchored secret must fail closed, got err=%v out=%s", err, out)
	}

	// 3. Flow mapping restoration with comma/brace in secret stays valid YAML (no injection)
	origFlow := "database:\n  host: db.internal\n  password: \"a, evil: true, b}c\"\n"
	editedFlow := "database: {host: db.internal, password: \"********\"}\n"
	restored, err := RestoreSecrets("config.yml", []byte(editedFlow), []byte(origFlow))
	if err != nil {
		t.Fatalf("restore flow: %v", err)
	}
	db, err := ReadPluginDBConfig(restored)
	if err != nil {
		t.Fatalf("parse restored flow: %v\n%s", err, restored)
	}
	if db.Password != "a, evil: true, b}c" {
		t.Fatalf("corrupted password: %q\n%s", db.Password, restored)
	}

	// 4. Changing database.host while keeping redacted password must be rejected
	hostChanged := strings.Replace(sampleConfig, `host: "db.internal"`, `host: "attacker.example"`, 1)
	redHostChanged, _, err := RedactConfig("config.yml", []byte(hostChanged))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreSecrets("config.yml", redHostChanged, []byte(sampleConfig)); err == nil {
		t.Fatal("changing database.host while keeping redacted password must fail")
	}
}

func TestValidateConfig(t *testing.T) {
	tests := []struct {
		name, file, content string
		ok                  bool
	}{
		{"valid config", "config.yml", sampleConfig, true},
		{"unknown file", "../../etc/passwd", "a: 1", false},
		{"not a mapping", "config.yml", "- a\n- b\n", false},
		{"syntax error", "config.yml", "a: [", false},
		{"bool as string", "config.yml", "maintenance:\n  enabled: \"yes please\"\n", false},
		{"port as string", "config.yml", "database:\n  port: abc\n", false},
		{"port out of range", "config.yml", "database:\n  port: 70000\n", false},
		{"empty file ok", "config.yml", "", true},
		{"servers ok", "servers.yml", "default-action: BLOCK\nalways-allowed:\n  - lobby\npermissions:\n  survival: beaconlabs.server.survival\n", true},
		{"servers bad action", "servers.yml", "default-action: MAYBE\n", false},
		{"servers nested permission", "servers.yml", "permissions:\n  survival:\n    - a\n", false},
		{"badwords ok", "badwords.yml", "badwords:\n  - a\n  - b\n", true},
		{"badwords map", "badwords.yml", "badwords:\n  a: b\n", false},
		{"badwords nested", "badwords.yml", "badwords:\n  - [a]\n", false},
		{"abuse ok", "abuse.yml", "abuse:\n  module-enabled: true\n  defense-mode: elevated\n  antibot:\n    min-confidence-score: 90\n", true},
		{"abuse bad mode", "abuse.yml", "abuse:\n  defense-mode: chaos\n", false},
		{"punishments ok", "punishments.yml", "messages:\n  a: b\npredefined-reasons:\n  spam:\n    type: mute\n    duration: \"10m\"\n    reason: Spam\n  harassment:\n    type: warn\n    duration: \"0\"\n", true},
		{"punishments bad type", "punishments.yml", "predefined-reasons:\n  spam:\n    type: jail\n", false},
		{"punishments bad duration", "punishments.yml", "predefined-reasons:\n  spam:\n    type: ban\n    duration: 1week\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateConfig(tt.file, []byte(tt.content))
			if (err == nil) != tt.ok {
				t.Fatalf("ok=%t err=%v", tt.ok, err)
			}
		})
	}
}

func TestReadPluginState(t *testing.T) {
	abuse := []byte("abuse:\n  module-enabled: false\n  defense-mode: ATTACK\n  antibot:\n    min-confidence-score: 75\n")
	pun := []byte("predefined-reasons:\n  Spam:\n    type: mute\n    duration: \"10m\"\n    reason: Spamming chat\n")
	st := ReadPluginState([]byte(sampleConfig), abuse, pun)
	if !st.DatabaseEnabled || st.MaintenanceEnabled || !st.WhitelistEnabled || !st.LegalEnabled || !st.RedisEnabled || st.ProxyID != "eu" || st.LobbyServer != "lobby" {
		t.Errorf("config state: %+v", st)
	}
	if st.AbuseModuleEnabled || st.DefenseMode != "attack" || st.MinConfidenceScore != 75 {
		t.Errorf("abuse state: %+v", st)
	}
	if len(st.PredefinedReasons) != 1 || st.PredefinedReasons[0] != (PredefinedReason{Key: "spam", Type: "mute", Duration: "10m", Reason: "Spamming chat"}) {
		t.Errorf("reasons: %+v", st.PredefinedReasons)
	}
	empty := ReadPluginState(nil, nil, nil)
	if empty.DefenseMode != "normal" || empty.MinConfidenceScore != 90 || empty.PredefinedReasons == nil {
		t.Errorf("defaults: %+v", empty)
	}
}

func TestBadwords(t *testing.T) {
	data, err := BuildBadwords([]string{" foo ", "bar", "FOO", ""})
	if err != nil {
		t.Fatal(err)
	}
	words, err := ReadBadwords(data)
	if err != nil || len(words) != 2 || words[0] != "foo" || words[1] != "bar" {
		t.Fatalf("words = %v, %v (%s)", words, err, data)
	}
	if err = ValidateConfig("badwords.yml", data); err != nil {
		t.Fatal(err)
	}
	if _, err = BuildBadwords([]string{"a\nb"}); err == nil {
		t.Fatal("control characters must be rejected")
	}
}
