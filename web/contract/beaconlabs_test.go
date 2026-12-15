package contract

import (
	"database/sql"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/beaconlabs"
	"github.com/pufferpanel/pufferpanel/v3/beaconlabs/beaconlabstest"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/web/api"
	"gorm.io/gorm"
)

// The BeaconLabs integration is Fugu-only (/api/beaconlabs). These tests pin
// its response shapes, scopes, the write-only database password and the
// read-only safety mode. The plugin database is a seeded SQLite file and the
// proxy server is a fake gateway, so nothing touches the network.

var (
	blPlayerShape = shape{
		"uuid":            "string",
		"name":            "string",
		"totalPlaytimeMs": "number",
		"firstJoin":       "number|null",
		"lastSeen":        "number|null",
		"lastProxy":       "string",
	}
	blPunishmentShape = shape{
		"id":           "number",
		"playerUuid":   "string",
		"playerName":   "string",
		"issuerUuid":   "string",
		"issuerName":   "string",
		"type":         "string",
		"reason":       "string",
		"durationMs":   "number",
		"permanent":    "bool",
		"startTime":    "number|null",
		"endTime":      "number|null",
		"active":       "bool",
		"storedActive": "bool",
	}
	blReportShape = shape{
		"id":             "number",
		"reportedUuid":   "string",
		"reportedName":   "string",
		"reporterUuid":   "string",
		"reporterName":   "string",
		"reason":         "string",
		"serverName":     "string",
		"reportTime":     "number|null",
		"status":         "string",
		"handledBy":      "string",
		"handledByName":  "string",
		"resolutionNote": "string",
		"resolutionTime": "number|null",
	}
	blSettingsShape = shape{
		"enabled":      "bool",
		"readOnly":     "bool",
		"proxyServers": "array",
		"pluginDir":    "string",
		"logFile":      "string",
		"database":     "object",
	}
	blDBSettingsShape = shape{
		"driver":      "string",
		"host":        "string",
		"port":        "number",
		"name":        "string",
		"user":        "string",
		"tls":         "string",
		"passwordSet": "bool",
	}
	blListShape = shape{"items": "array", "total": "number"}
)

const blConfigYml = `prefix: "&6BeaconLabs &8» "
database:
  enabled: true
  host: db.internal
  port: 3306
  database: beacon
  username: beacon
  password: "plugin-db-secret"
maintenance:
  enabled: false
whitelist:
  enabled: true
redis:
  enabled: false
  password: "redis-secret"
  shared-secret: ""
`

// blSetup points the integration at a seeded SQLite plugin database and a
// fake proxy gateway, and restores the defaults when the test ends.
func blSetup(t *testing.T) *beaconlabstest.FakeGateway {
	t.Helper()
	now := time.Now()
	dbFile := filepath.Join(t.TempDir(), "beaconlabs.db")
	seedDB, err := sql.Open("sqlite3", "file:"+dbFile)
	if err != nil {
		t.Fatal(err)
	}
	if err = beaconlabstest.Setup(seedDB, "sqlite3", now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	_ = seedDB.Close()

	key, err := beaconlabs.DeriveKey([]byte("contract-test-seed"), "fugu-beaconlabs-db-password")
	if err != nil {
		t.Fatal(err)
	}
	gw := beaconlabstest.NewFakeGateway()
	gw.Files[ownedServer+":plugins/BeaconLabsVelocity/config.yml"] = []byte(blConfigYml)
	gw.Files[ownedServer+":plugins/BeaconLabsVelocity/badwords.yml"] = []byte("badwords:\n  - \"badword\"\n")
	gw.ConsoleData = []byte("[12:00:00 INFO] [beaconlabsvelocity]: Player Alice was banned\n[12:00:01 INFO]: unrelated line\n")

	m := beaconlabs.DefaultManager
	m.Reset()
	m.Key = func() ([]byte, error) { return key, nil }
	m.Open = func(s *models.BeaconLabsSettings, password string) (*beaconlabs.Store, error) {
		if password != "contract-db-pw" {
			return nil, fmt.Errorf("unexpected password")
		}
		db, err := sql.Open("sqlite3", "file:"+dbFile)
		if err != nil {
			return nil, err
		}
		return beaconlabs.NewStore(db, beaconlabs.DialectSQLite), nil
	}
	oldGW := api.BeaconLabsGateway
	api.BeaconLabsGateway = func(*gorm.DB) beaconlabs.Gateway { return gw }

	t.Cleanup(func() {
		m.Reset()
		m.Key, m.Open = nil, nil
		api.BeaconLabsGateway = oldGW
		res := call(t, http.MethodPut, "/api/beaconlabs/settings", map[string]any{
			"enabled": false, "readOnly": true, "proxyServers": []string{},
			"database": map[string]any{"host": "", "name": "", "user": "", "clearPassword": true},
		}, adminUser.Token)
		if res.Code != http.StatusOK {
			t.Errorf("resetting settings: %d %s", res.Code, res.Body.String())
		}
	})
	return gw
}

func TestContractBeaconLabs(t *testing.T) {
	gw := blSetup(t)

	t.Run("RequiresScopes", func(t *testing.T) {
		for _, path := range []string{"/api/beaconlabs/status", "/api/beaconlabs/settings", "/api/beaconlabs/players", "/api/beaconlabs/logs"} {
			res := call(t, http.MethodGet, path, nil, loginOnlyUser.Token)
			if res.Code != http.StatusForbidden {
				t.Errorf("%s as login-only user: expected 403, got %d", path, res.Code)
			}
			res = call(t, http.MethodGet, path, nil, "")
			if res.Code != http.StatusUnauthorized && res.Code != http.StatusForbidden {
				t.Errorf("%s anonymous: expected 401/403, got %d", path, res.Code)
			}
		}
	})

	t.Run("DisabledByDefault", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/beaconlabs/status", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		st := expectObject(t, res)
		assertShape(t, "$", st, shape{
			"enabled":          "bool",
			"readOnly":         "bool",
			"dbConfigured":     "bool",
			"proxyServers":     "array",
			"proxyConfigured":  "bool",
			"supportedActions": "array",
		})
		if st["enabled"] != false || st["readOnly"] != true {
			t.Errorf("defaults: enabled=%v readOnly=%v", st["enabled"], st["readOnly"])
		}

		res = call(t, http.MethodGet, "/api/beaconlabs/players", nil, adminUser.Token)
		expectStatus(t, res, http.StatusConflict)
		assertErrorBody(t, res, "ErrBeaconLabsDisabled")
	})

	t.Run("SettingsPasswordIsWriteOnly", func(t *testing.T) {
		res := call(t, http.MethodPut, "/api/beaconlabs/settings", map[string]any{
			"enabled":      true,
			"proxyServers": []string{ownedServer},
			"database":     map[string]any{"host": "db.internal", "port": 3306, "name": "beacon", "user": "beacon", "password": "contract-db-pw"},
		}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		if strings.Contains(res.Body.String(), "contract-db-pw") {
			t.Fatalf("settings response leaks the password: %s", res.Body.String())
		}
		s := expectObject(t, res)
		assertShape(t, "$", s, blSettingsShape)
		db := asObject(t, "$.database", s["database"])
		assertShape(t, "$.database", db, blDBSettingsShape)
		if db["passwordSet"] != true || s["enabled"] != true || s["readOnly"] != true {
			t.Errorf("unexpected settings: %v", s)
		}

		res = call(t, http.MethodGet, "/api/beaconlabs/settings", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		if strings.Contains(res.Body.String(), "contract-db-pw") || strings.Contains(res.Body.String(), "fugu-aesgcm") {
			t.Fatalf("GET settings leaks the password: %s", res.Body.String())
		}
	})

	t.Run("SettingsValidation", func(t *testing.T) {
		for name, body := range map[string]any{
			"unknownServer": map[string]any{"proxyServers": []string{"nope0000"}},
			"badServerId":   map[string]any{"proxyServers": []string{"../x"}},
			"traversal":     map[string]any{"pluginDir": "../../etc"},
			"absoluteLog":   map[string]any{"logFile": "/var/log/syslog"},
			"badPort":       map[string]any{"database": map[string]any{"port": 70000}},
			"badHost":       map[string]any{"database": map[string]any{"host": "a b;c"}},
			"badTLS":        map[string]any{"database": map[string]any{"tls": "maybe"}},
		} {
			res := call(t, http.MethodPut, "/api/beaconlabs/settings", body, adminUser.Token)
			if res.Code != http.StatusBadRequest {
				t.Errorf("%s: expected 400, got %d (%s)", name, res.Code, res.Body.String())
			}
		}
	})

	t.Run("TestConnection", func(t *testing.T) {
		res := call(t, http.MethodPost, "/api/beaconlabs/settings/test", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		r := expectObject(t, res)
		assertShape(t, "$", r, shape{"ok": "bool", "error": "?string", "tables": "object"})
		if r["ok"] != true {
			t.Errorf("connection test failed: %v", r)
		}
	})

	t.Run("Import", func(t *testing.T) {
		res := call(t, http.MethodPost, "/api/beaconlabs/settings/import", map[string]any{"apply": false}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		if strings.Contains(res.Body.String(), "plugin-db-secret") {
			t.Fatalf("import leaks the plugin password: %s", res.Body.String())
		}
		r := expectObject(t, res)
		assertShape(t, "$", r, shape{"found": "object", "applied": "bool", "settings": "object"})
		found := asObject(t, "$.found", r["found"])
		assertShape(t, "$.found", found, shape{
			"enabled": "bool", "host": "string", "port": "number", "database": "string", "username": "string",
			"path": "?string", "warning": "?string",
		})
		if found["path"] != "plugins/BeaconLabsVelocity/config.yml" {
			t.Errorf("path = %v", found["path"])
		}

		// an unsaved folder from the form, matched without case, with emoji
		// escapes yaml.v3 alone rejects
		gw.Files[ownedServer+":plugins/beaconlabsvelocity-test/config.yml"] = []byte("motd:\n  line1: \"\\uD83D\\uDE80 Hi\"\ndatabase:\n  enabled: true\n  host: other.internal\n  database: velocity\n  username: velo\n  password: x\n")
		res = call(t, http.MethodPost, "/api/beaconlabs/settings/import", map[string]any{"pluginDir": "plugins/BeaconLabsVelocity-Test"}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		found = asObject(t, "$.found", expectObject(t, res)["found"])
		if found["host"] != "other.internal" || found["path"] != "plugins/beaconlabsvelocity-test/config.yml" {
			t.Errorf("import from form folder: %v", found)
		}

		res = call(t, http.MethodPost, "/api/beaconlabs/settings/import", map[string]any{"pluginDir": "plugins/Missing"}, adminUser.Token)
		expectStatus(t, res, http.StatusNotFound)
		if !strings.Contains(res.Body.String(), "plugins/Missing/config.yml") {
			t.Errorf("not found error should name the path: %s", res.Body.String())
		}
		res = call(t, http.MethodPost, "/api/beaconlabs/settings/import", map[string]any{"pluginDir": "../etc"}, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)
	})

	t.Run("State", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/beaconlabs/state", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		r := expectObject(t, res)
		assertShape(t, "$", r, shape{"server": "string", "pluginDir": "string", "plugin": "object", "files": "object", "database": "object"})
		if r["pluginDir"] != "plugins/BeaconLabsVelocity" {
			t.Errorf("pluginDir = %v", r["pluginDir"])
		}
		plugin := asObject(t, "$.plugin", r["plugin"])
		if plugin["whitelistEnabled"] != true || plugin["databaseEnabled"] != true {
			t.Errorf("plugin state: %v", plugin)
		}
	})

	t.Run("Metrics", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/beaconlabs/metrics", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		assertShape(t, "$", expectObject(t, res), shape{
			"players": "number", "uniqueLogins24h": "number", "uniqueLogins7d": "number", "uniqueLogins30d": "number",
			"logins24h": "number", "newPlayers7d": "number", "playtime7dMs": "number", "playtime30dMs": "number",
			"screeningPasses24h": "number", "activeBans": "number", "activeMutes": "number", "reports": "object",
			"whitelisted": "number", "legalAccepted": "number",
		})
	})

	t.Run("Players", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/beaconlabs/players?limit=1", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		l := expectObject(t, res)
		assertShape(t, "$", l, blListShape)
		items := asArray(t, "$.items", l["items"])
		if len(items) != 1 {
			t.Fatalf("limit=1 returned %d items", len(items))
		}
		assertShape(t, "$.items[0]", asObject(t, "$.items[0]", items[0]), blPlayerShape)
		assertNumber(t, "$.total", l["total"], 2)

		res = call(t, http.MethodGet, "/api/beaconlabs/players/"+beaconlabstest.Bob, nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		p := expectObject(t, res)
		assertShape(t, "$", p, shape{
			"player": "object", "activeBan": "object|null", "activeMute": "object|null",
			"punishments": "number", "reports": "number", "whitelisted": "bool", "legalAccepted": "number|null",
		})
		assertShape(t, "$.activeBan", asObject(t, "$.activeBan", p["activeBan"]), blPunishmentShape)

		res = call(t, http.MethodGet, "/api/beaconlabs/players/not-a-uuid", nil, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)

		for _, sub := range []string{"punishments", "reports", "sessions", "ips"} {
			res = call(t, http.MethodGet, "/api/beaconlabs/players/"+beaconlabstest.Alice+"/"+sub, nil, adminUser.Token)
			expectStatus(t, res, http.StatusOK)
			assertShape(t, "$", expectObject(t, res), blListShape)
		}
		res = call(t, http.MethodGet, "/api/beaconlabs/players/"+beaconlabstest.Alice+"/friends", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		for i, f := range expectArray(t, res) {
			path := fmt.Sprintf("$[%d]", i)
			assertShape(t, path, asObject(t, path, f), shape{"uuid": "string", "name": "string", "status": "string", "direction": "string", "createdAt": "number|null"})
		}
		res = call(t, http.MethodGet, "/api/beaconlabs/players/"+beaconlabstest.Alice+"/settings", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		if expectObject(t, res)["msg"] != "friends_only" {
			t.Errorf("player settings: %s", res.Body.String())
		}

		res = call(t, http.MethodGet, "/api/beaconlabs/lookup?name=alice", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		lk := expectObject(t, res)
		assertShape(t, "$", lk, shape{"name": "string", "uuid": "string"})
		if lk["uuid"] != beaconlabstest.Alice {
			t.Errorf("lookup: %v", lk)
		}
		res = call(t, http.MethodGet, "/api/beaconlabs/lookup?name=bad;name", nil, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)

		res = call(t, http.MethodGet, "/api/beaconlabs/ips/198.51.100.7/players", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		if n := len(expectArray(t, res)); n != 2 {
			t.Errorf("players by ip: expected 2, got %d", n)
		}
	})

	t.Run("Insights", func(t *testing.T) {
		alice := "/api/beaconlabs/players/" + beaconlabstest.Alice
		for _, path := range []string{alice + "/details", alice + "/alts", "/api/beaconlabs/ips/198.51.100.7", "/api/beaconlabs/activity", "/api/beaconlabs/names?uuid=" + beaconlabstest.Alice} {
			if res := call(t, http.MethodGet, path, nil, loginOnlyUser.Token); res.Code != http.StatusForbidden {
				t.Errorf("%s as login-only user: expected 403, got %d", path, res.Code)
			}
		}

		res := call(t, http.MethodGet, alice+"/details", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		d := expectObject(t, res)
		assertShape(t, "$", d, shape{
			"knownNames": "array", "sessions": "object", "logins30d": "number", "lastLogin": "number|null",
			"punishmentCounts": "object", "reportsAgainst": "number", "reportsBy": "number", "friends": "number",
			"screeningPasses": "number", "lastScreening": "number|null", "screeningForced": "bool",
		})
		assertShape(t, "$.sessions", asObject(t, "$.sessions", d["sessions"]), shape{
			"days": "number", "count": "number", "totalMs": "number", "longestMs": "number", "averageMs": "number",
			"lastStart": "number|null", "lastEnd": "number|null", "perDayMs": "array", "firstDayAt": "number",
		})
		names := asArray(t, "$.knownNames", d["knownNames"])
		if len(names) == 0 {
			t.Fatal("no known names")
		}
		assertShape(t, "$.knownNames[0]", asObject(t, "$.knownNames[0]", names[0]), shape{"name": "string", "source": "string", "lastSeen": "number|null"})

		res = call(t, http.MethodGet, alice+"/alts", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		alts := expectArray(t, res)
		if len(alts) != 1 {
			t.Fatalf("alts: %s", res.Body.String())
		}
		alt := asObject(t, "$[0]", alts[0])
		assertShape(t, "$[0]", alt, shape{"uuid": "string", "name": "string", "sharedIps": "array", "lastShared": "number|null", "lastSeen": "number|null", "banned": "bool", "muted": "bool"})
		if alt["name"] != "Bob_99" || alt["banned"] != true {
			t.Errorf("alt: %v", alt)
		}

		res = call(t, http.MethodGet, "/api/beaconlabs/ips/198.51.100.7", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		ip := expectObject(t, res)
		assertShape(t, "$", ip, shape{"ip": "string", "cached": "object|null", "data": "any", "players": "array", "screeningPasses": "number"})
		cached := asObject(t, "$.cached", ip["cached"])
		assertShape(t, "$.cached", cached, shape{"confidenceScore": "number", "whitelisted": "bool", "blacklisted": "bool", "info": "object", "lastChecked": "number|null"})
		assertShape(t, "$.cached.info", asObject(t, "$.cached.info", cached["info"]), shape{
			"countryCode": "string", "countryName": "string", "isp": "string", "domain": "string", "usageType": "string",
			"hostnames": "array", "isTor": "bool", "totalReports": "number", "distinctUsers": "number", "lastReportedAt": "string", "reports": "array",
		})
		players := asArray(t, "$.players", ip["players"])
		if len(players) != 2 {
			t.Fatalf("players on ip: %s", res.Body.String())
		}
		assertShape(t, "$.players[0]", asObject(t, "$.players[0]", players[0]), shape{
			"uuid": "string", "name": "string", "firstUsed": "number|null", "lastUsed": "number|null", "uses": "number", "wasKicked": "bool", "lastSeen": "number|null", "banned": "bool",
		})
		res = call(t, http.MethodGet, "/api/beaconlabs/ips/not-an-ip", nil, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)

		res = call(t, http.MethodGet, alice+"/ips", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		for i, e := range asArray(t, "$.items", expectObject(t, res)["items"]) {
			path := fmt.Sprintf("$.items[%d]", i)
			assertShape(t, path, asObject(t, path, e), shape{"id": "number", "ip": "string", "timestamp": "number|null", "wasKicked": "bool", "cached": "?object"})
		}

		res = call(t, http.MethodGet, "/api/beaconlabs/names?uuid="+beaconlabstest.Alice+"&uuid="+strings.ToUpper(beaconlabstest.Bob)+","+beaconlabstest.Charlie, nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		n := expectObject(t, res)
		if n[beaconlabstest.Alice] != "Alice" || n[beaconlabstest.Bob] != "Bob_99" || n[beaconlabstest.Charlie] != "Charlie" {
			t.Errorf("names: %v", n)
		}
		res = call(t, http.MethodGet, "/api/beaconlabs/names?uuid=nope", nil, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)

		res = call(t, http.MethodGet, "/api/beaconlabs/activity?days=7", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		a := expectObject(t, res)
		assertShape(t, "$", a, shape{
			"days": "number", "from": "number", "series": "array", "loginsByHour": "array", "peakOnline": "number",
			"peakOnlineAt": "number|null", "topPlaytime": "array", "recent": "array", "generatedAt": "number",
		})
		series := asArray(t, "$.series", a["series"])
		if len(series) != 7 {
			t.Fatalf("series: %d days", len(series))
		}
		assertShape(t, "$.series[0]", asObject(t, "$.series[0]", series[0]), shape{
			"day": "number", "logins": "number", "uniquePlayers": "number", "newPlayers": "number", "playtimeMs": "number",
			"peakOnline": "number", "punishments": "number", "bans": "number", "mutes": "number", "reports": "number",
		})
		recent := asArray(t, "$.recent", a["recent"])
		if len(recent) == 0 {
			t.Fatal("no recent events")
		}
		assertShape(t, "$.recent[0]", asObject(t, "$.recent[0]", recent[0]), shape{
			"kind": "string", "time": "number|null", "playerUuid": "string", "playerName": "string", "actor": "string", "detail": "string", "reason": "string", "id": "number",
		})
	})

	t.Run("Punishments", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/beaconlabs/punishments?type=ban", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		l := expectObject(t, res)
		assertShape(t, "$", l, blListShape)
		for i, p := range asArray(t, "$.items", l["items"]) {
			path := fmt.Sprintf("$.items[%d]", i)
			assertShape(t, path, asObject(t, path, p), blPunishmentShape)
		}
		res = call(t, http.MethodGet, "/api/beaconlabs/punishments?type=nuke", nil, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)

		res = call(t, http.MethodGet, "/api/beaconlabs/punishments/1", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		assertShape(t, "$", expectObject(t, res), blPunishmentShape)
		res = call(t, http.MethodGet, "/api/beaconlabs/punishments/9999", nil, adminUser.Token)
		expectStatus(t, res, http.StatusNotFound)
	})

	t.Run("Reports", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/beaconlabs/reports?status=open", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		l := expectObject(t, res)
		assertShape(t, "$", l, blListShape)
		items := asArray(t, "$.items", l["items"])
		if len(items) != 1 {
			t.Fatalf("open reports: expected 1, got %d", len(items))
		}
		assertShape(t, "$.items[0]", asObject(t, "$.items[0]", items[0]), blReportShape)
	})

	t.Run("WhitelistLegalAbusePlaytime", func(t *testing.T) {
		for path, s := range map[string]shape{
			"/api/beaconlabs/whitelist":         {"id": "number", "playerUuid": "string", "playerName": "string", "addedBy": "string", "addedAt": "number|null"},
			"/api/beaconlabs/legal":             {"playerUuid": "string", "playerName": "string", "acceptedAt": "number|null"},
			"/api/beaconlabs/antiabuse/ips":     {"ip": "string", "confidenceScore": "number", "whitelisted": "bool", "blacklisted": "bool", "data": "any", "info": "object", "lastChecked": "number|null"},
			"/api/beaconlabs/antiabuse/flagged": {"uuid": "string", "name": "string", "lastJoined": "number|null", "maxScore": "number", "wasKicked": "bool", "totalPlaytimeMs": "number"},
		} {
			res := call(t, http.MethodGet, path, nil, adminUser.Token)
			expectStatus(t, res, http.StatusOK)
			l := expectObject(t, res)
			assertShape(t, path, l, blListShape)
			items := asArray(t, path+".items", l["items"])
			if len(items) == 0 {
				t.Errorf("%s: no items", path)
			}
			for i, it := range items {
				p := fmt.Sprintf("%s.items[%d]", path, i)
				assertShape(t, p, asObject(t, p, it), s)
			}
		}

		res := call(t, http.MethodGet, "/api/beaconlabs/antiabuse", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		a := expectObject(t, res)
		assertShape(t, "$", a, shape{"stats": "object", "defenseMode": "string", "moduleEnabled": "bool", "minConfidenceScore": "number"})
		assertShape(t, "$.stats", asObject(t, "$.stats", a["stats"]), shape{
			"total": "number", "whitelisted": "number", "blacklisted": "number", "highScore": "number",
			"requestsToday": "number", "forcedScreens": "number", "screeningPasses": "number",
		})

		res = call(t, http.MethodGet, "/api/beaconlabs/playtime/top?limit=5", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		for i, p := range expectArray(t, res) {
			path := fmt.Sprintf("$[%d]", i)
			assertShape(t, path, asObject(t, path, p), blPlayerShape)
		}
	})

	t.Run("ConfigFilesRedactSecrets", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/beaconlabs/config", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		for i, f := range expectArray(t, res) {
			path := fmt.Sprintf("$[%d]", i)
			assertShape(t, path, asObject(t, path, f), shape{"name": "string", "description": "string", "reload": "string"})
		}

		res = call(t, http.MethodGet, "/api/beaconlabs/config/config.yml", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := res.Body.String()
		if strings.Contains(body, "plugin-db-secret") || strings.Contains(body, "redis-secret") {
			t.Fatalf("config.yml leaks secrets: %s", body)
		}
		cfg := expectObject(t, res)
		assertShape(t, "$", cfg, shape{"server": "string", "name": "string", "content": "string", "parsed": "object|null", "redacted": "array|null"})

		res = call(t, http.MethodGet, "/api/beaconlabs/config/..%2F..%2Fconfig.json", nil, adminUser.Token)
		if res.Code != http.StatusBadRequest && res.Code != http.StatusNotFound {
			t.Errorf("traversal attempt: expected 400/404, got %d", res.Code)
		}
		res = call(t, http.MethodGet, "/api/beaconlabs/config/other.yml", nil, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)

		res = call(t, http.MethodGet, "/api/beaconlabs/badwords", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		bw := expectObject(t, res)
		assertShape(t, "$", bw, shape{"words": "array"})
		if words := asArray(t, "$.words", bw["words"]); len(words) != 1 || words[0] != "badword" {
			t.Errorf("badwords: %v", words)
		}
	})

	t.Run("Logs", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/beaconlabs/logs", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		l := expectObject(t, res)
		assertShape(t, "$", l, shape{"server": "string", "source": "string", "epoch": "number", "truncated": "bool", "entries": "array|null"})
		entries := asArray(t, "$.entries", l["entries"])
		if len(entries) != 1 {
			t.Fatalf("expected only the plugin's log line, got %v", entries)
		}
		assertShape(t, "$.entries[0]", asObject(t, "$.entries[0]", entries[0]), shape{"time": "string", "level": "string", "logger": "string", "message": "string"})

		res = call(t, http.MethodGet, "/api/beaconlabs/logs?source=elsewhere", nil, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)
	})

	t.Run("LiveQueriesAllowedReadOnly", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/beaconlabs/live", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		for i, q := range expectArray(t, res) {
			path := fmt.Sprintf("$[%d]", i)
			assertShape(t, path, asObject(t, path, q), shape{"name": "string", "command": "string", "description": "string"})
		}

		res = call(t, http.MethodGet, "/api/beaconlabs/live/players?waitMs=100", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		assertShape(t, "$", expectObject(t, res), shape{"server": "string", "command": "string", "output": "array"})
		if got := gw.LastCommand(); got != ownedServer+":plist" {
			t.Errorf("live query sent %q", got)
		}
		gw.Commands = nil

		res = call(t, http.MethodGet, "/api/beaconlabs/live/ban", nil, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)
		res = call(t, http.MethodGet, "/api/beaconlabs/live/players", nil, loginOnlyUser.Token)
		expectStatus(t, res, http.StatusForbidden)
	})

	t.Run("ReadOnlyBlocksWrites", func(t *testing.T) {
		writes := []struct {
			method, path string
			body         any
		}{
			{http.MethodPost, "/api/beaconlabs/actions", map[string]any{"action": "kick", "player": "Alice", "reason": "test"}},
			{http.MethodPost, "/api/beaconlabs/punishments/1/revoke", nil},
			{http.MethodDelete, "/api/beaconlabs/punishments/1", nil},
			{http.MethodPost, "/api/beaconlabs/legal/reset", map[string]any{"all": true}},
			{http.MethodPut, "/api/beaconlabs/config/config.yml", map[string]any{"content": blConfigYml}},
			{http.MethodPut, "/api/beaconlabs/badwords", map[string]any{"words": []string{"x"}}},
		}
		for _, w := range writes {
			res := call(t, w.method, w.path, w.body, adminUser.Token)
			if res.Code != http.StatusForbidden {
				t.Errorf("%s %s in read-only mode: expected 403, got %d", w.method, w.path, res.Code)
			}
		}
		if len(gw.Commands) != 0 {
			t.Errorf("read-only mode sent commands: %v", gw.Commands)
		}
	})

	t.Run("Actions", func(t *testing.T) {
		res := call(t, http.MethodPut, "/api/beaconlabs/settings", map[string]any{"readOnly": false}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)

		res = call(t, http.MethodGet, "/api/beaconlabs/actions", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		if len(expectArray(t, res)) == 0 {
			t.Errorf("no actions listed")
		}

		res = call(t, http.MethodPost, "/api/beaconlabs/actions", map[string]any{"action": "ban", "player": "Alice", "duration": "7d", "reason": "griefing", "waitMs": 0}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		r := expectObject(t, res)
		assertShape(t, "$", r, shape{"server": "string", "command": "string", "output": "array"})
		if got := gw.LastCommand(); got != ownedServer+":ban Alice 7d griefing" {
			t.Errorf("sent command: %q", got)
		}

		for name, body := range map[string]any{
			"injection":     map[string]any{"action": "kick", "player": "Alice\nstop"},
			"reasonNewline": map[string]any{"action": "kick", "player": "Alice", "reason": "x\nend"},
			"unknown":       map[string]any{"action": "op"},
			"badDuration":   map[string]any{"action": "ban", "player": "Alice", "duration": "forever-ish"},
		} {
			before := len(gw.Commands)
			res = call(t, http.MethodPost, "/api/beaconlabs/actions", body, adminUser.Token)
			if res.Code != http.StatusBadRequest {
				t.Errorf("%s: expected 400, got %d", name, res.Code)
			}
			if len(gw.Commands) != before {
				t.Errorf("%s: a command was sent", name)
			}
		}
	})

	t.Run("Writes", func(t *testing.T) {
		res := call(t, http.MethodPost, "/api/beaconlabs/punishments/2/revoke", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		p := expectObject(t, res)
		assertShape(t, "$", p, blPunishmentShape)
		if p["active"] != false {
			t.Errorf("revoked punishment still active: %v", p)
		}

		edited := strings.Replace(blConfigYml, "enabled: true\n  host", "enabled: true\n  host", 1)
		edited = strings.Replace(edited, "\"plugin-db-secret\"", "\""+beaconlabs.RedactedValue+"\"", 1)
		edited = strings.Replace(edited, "maintenance:\n  enabled: false", "maintenance:\n  enabled: true", 1)
		res = call(t, http.MethodPut, "/api/beaconlabs/config/config.yml", map[string]any{"content": edited}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		stored := string(gw.Files[ownedServer+":plugins/BeaconLabsVelocity/config.yml"])
		if !strings.Contains(stored, "plugin-db-secret") || !strings.Contains(stored, "maintenance:\n  enabled: true") {
			t.Errorf("config edit did not keep the secret or apply the change:\n%s", stored)
		}

		res = call(t, http.MethodPut, "/api/beaconlabs/config/config.yml", map[string]any{"content": "database: [unclosed"}, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)

		res = call(t, http.MethodPut, "/api/beaconlabs/badwords", map[string]any{"words": []string{"foo", "bar"}}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)

		res = call(t, http.MethodPost, "/api/beaconlabs/legal/reset", map[string]any{}, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)
		res = call(t, http.MethodPost, "/api/beaconlabs/legal/reset", map[string]any{"playerUuid": beaconlabstest.Bob}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		assertShape(t, "$", expectObject(t, res), shape{"removed": "number"})

		res = call(t, http.MethodDelete, "/api/beaconlabs/punishments/5", nil, adminUser.Token)
		expectStatus(t, res, http.StatusNoContent)
		res = call(t, http.MethodGet, "/api/beaconlabs/punishments/5", nil, adminUser.Token)
		expectStatus(t, res, http.StatusNotFound)
	})
}
