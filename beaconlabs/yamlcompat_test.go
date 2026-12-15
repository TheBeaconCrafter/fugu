package beaconlabs

import (
	"os"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func pluginConfig(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("testdata/plugin-config.yml")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// customize turns the plugin's default config into what a real server has:
// emoji written as UTF-16 escapes (how many editors and the plugin's own docs
// write them), section signs, a database block and the legacy "\u00A7" codes.
func customize(t *testing.T) string {
	t.Helper()
	s := pluginConfig(t)
	r := strings.NewReplacer(
		`line1: "<gradient:#f79459:#5e4fa2><bold>BeaconLabs</bold></gradient> <gray>»</gray> <yellow>Public network</yellow>"`,
		`line1: "<gradient:#f79459:#5e4fa2><bold>BeaconLabs</bold></gradient> <gray>»</gray> <yellow>Public network \uD83D\uDE80</yellow>"`,
		`line2: "<aqua>CityBuild</aqua>"`,
		`line2: "<aqua>CityBuild \u2764\uFE0F \uD83C\uDFD9</aqua> \u00A7cHot"`,
		`legacy-prefix: "&6BeaconLabs &8» &r"`,
		`legacy-prefix: "§6BeaconLabs §8» §r \ud83d\udd25"`,
		`enabled: false # Set to true to enable database connection`,
		`enabled: true # Set to true to enable database connection`,
		`host: "localhost"
  port: 3306
  database: "velocity_db"`,
		`host: "db.internal"
  port: 3307
  database: "velocity_db"`,
		`password: "your_password"`,
		`password: "p\u00e4ss \uD83D\uDD11 \\uD83D"`,
	)
	return r.Replace(s)
}

func TestDefaultPluginConfigParses(t *testing.T) {
	cfg, err := ReadPluginDBConfig([]byte(pluginConfig(t)))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Enabled || cfg.Host != "localhost" || cfg.Port != 3306 || cfg.Database != "velocity_db" || cfg.Username != "velocity_user" || cfg.Password != "your_password" || cfg.Warning != "" {
		t.Errorf("default config: %+v", cfg)
	}
}

func TestSurrogateEscapesLikeSnakeYAML(t *testing.T) {
	content := customize(t)
	// yaml.v3 alone fails exactly like the import did in production
	var raw map[string]any
	if err := yaml.Unmarshal([]byte(content), &raw); err == nil || !strings.Contains(err.Error(), "invalid Unicode character escape code") {
		t.Fatalf("expected yaml.v3 to reject the surrogate escapes, got %v", err)
	}

	cfg, err := ReadPluginDBConfig([]byte(content))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Enabled || cfg.Host != "db.internal" || cfg.Port != 3307 || cfg.Database != "velocity_db" || cfg.Username != "velocity_user" || cfg.Warning != "" {
		t.Errorf("db config: %+v", cfg)
	}
	// "\uD83D\uDD11" is one emoji; "\\uD83D" is a literal backslash sequence
	if cfg.Password != "päss \U0001F511 \\uD83D" {
		t.Errorf("password = %q", cfg.Password)
	}

	parsed, err := ParseConfig("config.yml", []byte(content))
	if err != nil {
		t.Fatal(err)
	}
	host := parsed["motd"].(map[string]any)["hosts"].(map[string]any)["city.example.com"].(map[string]any)
	if host["line1"] != "<gradient:#f79459:#5e4fa2><bold>BeaconLabs</bold></gradient> <gray>»</gray> <yellow>Public network 🚀</yellow>" {
		t.Errorf("line1 = %q", host["line1"])
	}
	if host["line2"] != "<aqua>CityBuild ❤️ 🏙</aqua> §cHot" {
		t.Errorf("line2 = %q", host["line2"])
	}
	if parsed["legacy-prefix"] != "§6BeaconLabs §8» §r 🔥" {
		t.Errorf("legacy-prefix = %q", parsed["legacy-prefix"])
	}

	st := ReadPluginState([]byte(content), nil, nil)
	if !st.DatabaseEnabled || st.LobbyServer != "lobby" || st.ProxyID != "na" {
		t.Errorf("state: %+v", st)
	}
	if err = ValidateConfig("config.yml", []byte(content)); err != nil {
		t.Errorf("validate: %v", err)
	}
}

func TestNormalizeOnlyTouchesDoubleQuotedScalars(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"pair", `a: "x\uD83D\uDE00y"`, `a: "x\U0001F600y"`},
		{"lower case hex", `a: "\ud83d\ude00"`, `a: "\U0001F600"`},
		{"lone high", `a: "\uD83D!"`, `a: "\uFFFD!"`},
		{"lone low", `a: "\uDE00"`, `a: "\uFFFD"`},
		{"escaped backslash", `a: "\\uD83D"`, `a: "\\uD83D"`},
		{"normal escape kept", `a: "\u00A7c"`, `a: "\u00A7c"`},
		{"single quoted", `a: '\uD83D\uDE00'`, `a: '\uD83D\uDE00'`},
		{"plain", `a: x \uD83D\uDE00`, `a: x \uD83D\uDE00`},
		{"comment", `a: "b" # "\uD83D"`, `a: "b" # "\uD83D"`},
		{"quote inside plain", `a: say "\uD83D" now`, `a: say "\uD83D" now`},
		{"flow sequence", `a: ["\uD83D\uDE00", '\uD83D']`, `a: ["\U0001F600", '\uD83D']`},
		{"sequence item", "- \"\\uD83D\\uDE00\"", "- \"\\U0001F600\""},
		{"multi-line", "a: \"one\n  \\uD83D\\uDE00\"", "a: \"one\n  \\U0001F600\""},
		{"block scalar", "a: |\n  \"\\uD83D\\uDE00\"\nb: \"\\uD83D\\uDE00\"", "a: |\n  \"\\uD83D\\uDE00\"\nb: \"\\U0001F600\""},
		{"block scalar in sequence", "- t: >-\n    \"\\uD83D\"\n  u: \"\\uD83D\"", "- t: >-\n    \"\\uD83D\"\n  u: \"\\uFFFD\""},
		{"apostrophe in plain", `a: don't "\uD83D"`, `a: don't "\uD83D"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(normalizeYAML([]byte(tt.in))); got != tt.want {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestDuplicateKeysKeepLast(t *testing.T) {
	content := "database:\n  host: old\n  host: new\n  password: \"first\"\n  password: \"second\"\nmaintenance:\n  enabled: true\nmaintenance:\n  enabled: false\n"
	cfg, err := ReadPluginDBConfig([]byte(content))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "new" || cfg.Password != "second" {
		t.Errorf("cfg = %+v", cfg)
	}
	if st := ReadPluginState([]byte(content), nil, nil); st.MaintenanceEnabled {
		t.Error("the last maintenance section wins")
	}
	red, keys, err := RedactConfig("config.yml", []byte(content))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(red), "first") || strings.Contains(string(red), "second") || len(keys) != 1 {
		t.Errorf("duplicate secrets must all be redacted (%v):\n%s", keys, red)
	}
	restored, err := RestoreSecrets("config.yml", red, []byte(content))
	if err != nil || !strings.Contains(string(restored), "password: first\n  password: second\n") {
		t.Errorf("restore: %v\n%s", err, restored)
	}
}

func TestRedactAfterSurrogateOnSameLine(t *testing.T) {
	// the escape shortens the line while parsing; positions must still match the raw text
	content := "redis: {note: \"\\uD83D\\uDE00\\uD83D\\uDE00\", password: \"hunter2\", shared-secret: x}\n"
	red, _, err := RedactConfig("config.yml", []byte(content))
	if err != nil {
		t.Fatal(err)
	}
	want := "redis: {note: \"\\uD83D\\uDE00\\uD83D\\uDE00\", password: \"********\", shared-secret: \"********\"}\n"
	if string(red) != want {
		t.Errorf("got  %s\nwant %s", red, want)
	}
	restored, err := RestoreSecrets("config.yml", red, []byte(content))
	if err != nil || !strings.Contains(string(restored), `password: hunter2`) {
		t.Errorf("restore: %v %s", err, restored)
	}
}

func TestImportReadsDatabaseSectionOfBrokenFile(t *testing.T) {
	broken := pluginConfig(t) + "\nmessages:\n  bad: \"\\q unknown escape\"\n  - not: valid\n"
	cfg, err := ReadPluginDBConfig([]byte(broken))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Database != "velocity_db" || cfg.Username != "velocity_user" || cfg.Warning == "" {
		t.Errorf("cfg = %+v", cfg)
	}
	st := ReadPluginState([]byte(broken), nil, nil)
	if st.LobbyServer != "lobby" || st.LimboServer != "limbo" || st.ProxyID != "na" {
		t.Errorf("state from sections: %+v", st)
	}

	// the database section itself is broken YAML but has plain key: value lines
	scraped := "motd: [\ndatabase:\n  enabled: true\n  host: \"db\" # comment\n  port: 3310\n  database: 'velo''db'\n  username: user\n  password: \"pw \\uD83D\\uDE00\"\n  pool: {\n"
	cfg, err = ReadPluginDBConfig([]byte(scraped))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Enabled || cfg.Host != "db" || cfg.Port != 3310 || cfg.Database != "velo'db" || cfg.Username != "user" || cfg.Password != "pw 😀" {
		t.Errorf("scraped = %+v", cfg)
	}

	if _, err = ReadPluginDBConfig([]byte("motd: [\n")); err == nil {
		t.Error("a file without a database section must fail")
	}
}

func TestExtractSection(t *testing.T) {
	content := "a: 1\n# c\ndatabase:\n  host: x\n\n  # inner\n  port: 1\n\"redis\":\n  host: y\n"
	if got := string(extractSection([]byte(content), "database")); got != "database:\n  host: x\n\n  # inner\n  port: 1\n" {
		t.Errorf("database = %q", got)
	}
	if got := string(extractSection([]byte(content), "redis")); got != "\"redis\":\n  host: y\n" {
		t.Errorf("redis = %q", got)
	}
	if extractSection([]byte(content), "missing") != nil {
		t.Error("missing section")
	}
}
