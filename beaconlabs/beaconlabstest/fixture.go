// Package beaconlabstest holds test fixtures for the BeaconLabs integration:
// the plugin's database schema (verbatim MariaDB DDL and a SQLite
// translation), seed data and a fake proxy gateway.
package beaconlabstest

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/beaconlabs"
)

var _ beaconlabs.Gateway = (*FakeGateway)(nil)

// MariaDBSchema is the DDL the plugin executes (DatabaseManager,
// PlayerStatsService, ReportService, WhitelistService), copied verbatim.
var MariaDBSchema = []string{
	"CREATE TABLE IF NOT EXISTS punishments (id BIGINT AUTO_INCREMENT PRIMARY KEY, player_uuid VARCHAR(36) NOT NULL, player_name VARCHAR(16) NOT NULL, issuer_uuid VARCHAR(36), issuer_name VARCHAR(16), type VARCHAR(10) NOT NULL, reason VARCHAR(255), duration BIGINT, start_time BIGINT NOT NULL, end_time BIGINT, active BOOLEAN NOT NULL)",
	"CREATE TABLE IF NOT EXISTS legal_acceptance (player_uuid VARCHAR(36) PRIMARY KEY, accepted_at BIGINT NOT NULL)",
	"CREATE TABLE IF NOT EXISTS antibot_ip_cache (ip_address VARCHAR(45) PRIMARY KEY, confidence_score INT NOT NULL, is_whitelisted BOOLEAN NOT NULL DEFAULT FALSE, is_blacklisted BOOLEAN NOT NULL DEFAULT FALSE, data_json TEXT, last_checked BIGINT NOT NULL)",
	"CREATE TABLE IF NOT EXISTS antibot_api_usage (usage_date DATE PRIMARY KEY, request_count INT DEFAULT 0)",
	"CREATE TABLE IF NOT EXISTS player_sessions (id BIGINT AUTO_INCREMENT PRIMARY KEY, player_uuid VARCHAR(36) NOT NULL, start_time BIGINT NOT NULL, end_time BIGINT NOT NULL, duration BIGINT NOT NULL, INDEX (start_time))",
	"CREATE TABLE IF NOT EXISTS screening_passes (id BIGINT AUTO_INCREMENT PRIMARY KEY, player_uuid VARCHAR(36) NOT NULL, ip_address VARCHAR(45) NOT NULL, timestamp BIGINT NOT NULL, INDEX (player_uuid, ip_address))",
	"CREATE TABLE IF NOT EXISTS force_screen (player_uuid VARCHAR(36) PRIMARY KEY)",
	"CREATE TABLE IF NOT EXISTS login_history (id BIGINT AUTO_INCREMENT PRIMARY KEY, player_uuid VARCHAR(36) NOT NULL, timestamp BIGINT NOT NULL, INDEX (timestamp))",
	"CREATE TABLE IF NOT EXISTS friends (id BIGINT AUTO_INCREMENT PRIMARY KEY, player_uuid VARCHAR(36) NOT NULL, friend_uuid VARCHAR(36) NOT NULL, status ENUM('pending', 'accepted') NOT NULL, created_at BIGINT NOT NULL, UNIQUE KEY unique_friendship (player_uuid, friend_uuid))",
	"CREATE TABLE IF NOT EXISTS player_settings (uuid VARCHAR(36) NOT NULL, setting_key VARCHAR(64) NOT NULL, setting_value TEXT NOT NULL, PRIMARY KEY (uuid, setting_key))",
	"CREATE TABLE IF NOT EXISTS player_profiles (uuid VARCHAR(36) PRIMARY KEY, username VARCHAR(16) NOT NULL, last_seen BIGINT NOT NULL, INDEX (username))",
	"CREATE TABLE IF NOT EXISTS player_stats (player_uuid VARCHAR(36) NOT NULL PRIMARY KEY, player_name VARCHAR(16) NOT NULL, total_playtime BIGINT DEFAULT 0, first_join BIGINT, last_seen BIGINT, last_proxy VARCHAR(64))",
	"CREATE TABLE IF NOT EXISTS ip_history (id BIGINT AUTO_INCREMENT PRIMARY KEY, player_uuid VARCHAR(36) NOT NULL, ip_address VARCHAR(45) NOT NULL, timestamp BIGINT NOT NULL, INDEX (player_uuid))",
	"ALTER TABLE ip_history ADD COLUMN IF NOT EXISTS was_kicked BOOLEAN DEFAULT FALSE",
	"CREATE TABLE IF NOT EXISTS player_reports (id INT AUTO_INCREMENT PRIMARY KEY, reported_uuid VARCHAR(36) NOT NULL, reported_name VARCHAR(16) NOT NULL, reporter_uuid VARCHAR(36) NOT NULL, reporter_name VARCHAR(16) NOT NULL, reason VARCHAR(255) NOT NULL, server_name VARCHAR(50) NOT NULL, report_time BIGINT NOT NULL, status ENUM('OPEN', 'IN_PROGRESS', 'RESOLVED', 'REJECTED') DEFAULT 'OPEN', handled_by VARCHAR(36), handled_by_name VARCHAR(16), resolution_note VARCHAR(255), resolution_time BIGINT, INDEX idx_reported_name (reported_name), INDEX idx_reporter_name (reporter_name), INDEX idx_status (status), INDEX idx_report_time (report_time))",
	"CREATE TABLE IF NOT EXISTS proxy_whitelist (id INT AUTO_INCREMENT PRIMARY KEY, player_uuid VARCHAR(36) NOT NULL, player_name VARCHAR(16) NOT NULL, added_by VARCHAR(36), added_at BIGINT NOT NULL, UNIQUE KEY unique_name (player_name(16)))",
}

var (
	indexRe = []string{", INDEX (start_time)", ", INDEX (player_uuid, ip_address)", ", INDEX (timestamp)", ", INDEX (username)", ", INDEX (player_uuid)",
		", INDEX idx_reported_name (reported_name), INDEX idx_reporter_name (reporter_name), INDEX idx_status (status), INDEX idx_report_time (report_time)"}
)

// SQLiteSchema translates MariaDBSchema into SQLite (AUTO_INCREMENT, ENUM,
// inline indexes and the ADD COLUMN IF NOT EXISTS clause).
func SQLiteSchema() []string {
	out := []string{}
	for _, s := range MariaDBSchema {
		if strings.HasPrefix(s, "ALTER TABLE ip_history") {
			s = "ALTER TABLE ip_history ADD COLUMN was_kicked BOOLEAN DEFAULT FALSE"
		}
		s = strings.ReplaceAll(s, "BIGINT AUTO_INCREMENT PRIMARY KEY", "INTEGER PRIMARY KEY AUTOINCREMENT")
		s = strings.ReplaceAll(s, "INT AUTO_INCREMENT PRIMARY KEY", "INTEGER PRIMARY KEY AUTOINCREMENT")
		s = strings.ReplaceAll(s, "ENUM('pending', 'accepted')", "VARCHAR(16)")
		s = strings.ReplaceAll(s, "ENUM('OPEN', 'IN_PROGRESS', 'RESOLVED', 'REJECTED')", "VARCHAR(16)")
		s = strings.ReplaceAll(s, "UNIQUE KEY unique_friendship (player_uuid, friend_uuid)", "UNIQUE (player_uuid, friend_uuid)")
		s = strings.ReplaceAll(s, "UNIQUE KEY unique_name (player_name(16))", "UNIQUE (player_name)")
		for _, idx := range indexRe {
			s = strings.ReplaceAll(s, idx, "")
		}
		out = append(out, s)
	}
	return out
}

// Fixed identities used by the seed.
const (
	Alice   = "11111111-1111-1111-1111-111111111111"
	Bob     = "22222222-2222-2222-2222-222222222222"
	Charlie = "33333333-3333-3333-3333-333333333333"
)

// Seed inserts a small, deterministic data set. now is Unix milliseconds.
func Seed(db *sql.DB, now int64) error {
	day := int64(86_400_000)
	stmts := []struct {
		q    string
		args []any
	}{
		{"INSERT INTO player_stats (player_uuid, player_name, total_playtime, first_join, last_seen, last_proxy) VALUES (?, ?, ?, ?, ?, ?)", []any{Alice, "Alice", 7_200_000, now - 30*day, now - 1000, "na"}},
		{"INSERT INTO player_stats (player_uuid, player_name, total_playtime, first_join, last_seen, last_proxy) VALUES (?, ?, ?, ?, ?, ?)", []any{Bob, "Bob_99", 3_600_000, now - 2*day, now - day, "eu"}},
		{"INSERT INTO player_profiles (uuid, username, last_seen) VALUES (?, ?, ?)", []any{Alice, "Alice", now - 1000}},
		{"INSERT INTO player_profiles (uuid, username, last_seen) VALUES (?, ?, ?)", []any{Bob, "Bob_99", now - day}},
		{"INSERT INTO player_profiles (uuid, username, last_seen) VALUES (?, ?, ?)", []any{Charlie, "Charlie", now - 5*day}},
		// active permanent ban of Bob
		{"INSERT INTO punishments (player_uuid, player_name, issuer_uuid, issuer_name, type, reason, duration, start_time, end_time, active) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)", []any{Bob, "Bob_99", "CONSOLE", "Console", "ban", "Griefing", -1, now - day, nil, true}},
		// active timed mute of Alice
		{"INSERT INTO punishments (player_uuid, player_name, issuer_uuid, issuer_name, type, reason, duration, start_time, end_time, active) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)", []any{Alice, "Alice", Bob, "Bob_99", "mute", "Spam_100%", 600_000, now - 60_000, now + 540_000, true}},
		// expired mute of Alice still flagged active (the plugin expires lazily)
		{"INSERT INTO punishments (player_uuid, player_name, issuer_uuid, issuer_name, type, reason, duration, start_time, end_time, active) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)", []any{Alice, "Alice", "CONSOLE", "Console", "mute", "Caps", 60_000, now - 3*day, now - 3*day + 60_000, true}},
		// unbanned ban of Charlie: end_time written as a java.sql.Timestamp number
		{"INSERT INTO punishments (player_uuid, player_name, issuer_uuid, issuer_name, type, reason, duration, start_time, end_time, active) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)", []any{Charlie, "Charlie", "CONSOLE", "Console", "ban", "Hacks", -1, now - 10*day, int64(20250503113632), false}},
		{"INSERT INTO punishments (player_uuid, player_name, issuer_uuid, issuer_name, type, reason, duration, start_time, end_time, active) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)", []any{Charlie, "Charlie", "CONSOLE", "Console", "kick", "AFK", 0, now - 9*day, nil, false}},
		{"INSERT INTO player_reports (reported_uuid, reported_name, reporter_uuid, reporter_name, reason, server_name, report_time, status) VALUES (?, ?, ?, ?, ?, ?, ?, ?)", []any{Bob, "Bob_99", Alice, "Alice", "fly hacking", "survival", now - 2*day, "OPEN"}},
		{"INSERT INTO player_reports (reported_uuid, reported_name, reporter_uuid, reporter_name, reason, server_name, report_time, status, handled_by, handled_by_name, resolution_note, resolution_time) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)", []any{Charlie, "Charlie", Alice, "Alice", "spam", "lobby", now - 5*day, "RESOLVED", "console", "Console", "muted", now - 4*day}},
		{"INSERT INTO proxy_whitelist (player_uuid, player_name, added_by, added_at) VALUES (?, ?, ?, ?)", []any{Alice, "Alice", "Console", now - 7*day}},
		{"INSERT INTO ip_history (player_uuid, ip_address, timestamp, was_kicked) VALUES (?, ?, ?, ?)", []any{Alice, "203.0.113.5", now - 2*day, false}},
		{"INSERT INTO ip_history (player_uuid, ip_address, timestamp, was_kicked) VALUES (?, ?, ?, ?)", []any{Alice, "198.51.100.7", now - day, false}},
		{"INSERT INTO ip_history (player_uuid, ip_address, timestamp, was_kicked) VALUES (?, ?, ?, ?)", []any{Bob, "198.51.100.7", now - day, true}},
		{"INSERT INTO player_sessions (player_uuid, start_time, end_time, duration) VALUES (?, ?, ?, ?)", []any{Alice, now - 2*day, now - 2*day + 3_600_000, 3_600_000}},
		{"INSERT INTO player_sessions (player_uuid, start_time, end_time, duration) VALUES (?, ?, ?, ?)", []any{Alice, now - 40*day, now - 40*day + 1_000, 1_000}},
		{"INSERT INTO login_history (player_uuid, timestamp) VALUES (?, ?)", []any{Alice, now - 1000}},
		{"INSERT INTO login_history (player_uuid, timestamp) VALUES (?, ?)", []any{Alice, now - 2000}},
		{"INSERT INTO login_history (player_uuid, timestamp) VALUES (?, ?)", []any{Bob, now - 3*day}},
		{"INSERT INTO legal_acceptance (player_uuid, accepted_at) VALUES (?, ?)", []any{Alice, now - 7*day}},
		{"INSERT INTO legal_acceptance (player_uuid, accepted_at) VALUES (?, ?)", []any{Bob, now - 2*day}},
		{"INSERT INTO antibot_ip_cache (ip_address, confidence_score, is_whitelisted, is_blacklisted, data_json, last_checked) VALUES (?, ?, ?, ?, ?, ?)", []any{"198.51.100.7", 95, false, true, `{"countryCode":"DE","isp":"Example"}`, now - day}},
		{"INSERT INTO antibot_ip_cache (ip_address, confidence_score, is_whitelisted, is_blacklisted, data_json, last_checked) VALUES (?, ?, ?, ?, ?, ?)", []any{"203.0.113.5", 0, true, false, "not json", now - 2*day}},
		{"INSERT INTO antibot_api_usage (usage_date, request_count) VALUES (?, ?)", []any{"2026-12-15", 42}},
		{"INSERT INTO screening_passes (player_uuid, ip_address, timestamp) VALUES (?, ?, ?)", []any{Alice, "203.0.113.5", now - 1000}},
		{"INSERT INTO force_screen (player_uuid) VALUES (?)", []any{Bob}},
		{"INSERT INTO friends (player_uuid, friend_uuid, status, created_at) VALUES (?, ?, ?, ?)", []any{Alice, Bob, "accepted", now - day}},
		{"INSERT INTO friends (player_uuid, friend_uuid, status, created_at) VALUES (?, ?, ?, ?)", []any{Bob, Alice, "accepted", now - day}},
		{"INSERT INTO friends (player_uuid, friend_uuid, status, created_at) VALUES (?, ?, ?, ?)", []any{Charlie, Alice, "pending", now - 1000}},
		{"INSERT INTO friends (player_uuid, friend_uuid, status, created_at) VALUES (?, ?, ?, ?)", []any{Alice, Charlie, "pending", now - 500}},
		{"INSERT INTO player_settings (uuid, setting_key, setting_value) VALUES (?, ?, ?)", []any{Alice, "msg", "friends_only"}},
	}
	for _, s := range stmts {
		if _, err := db.Exec(s.q, s.args...); err != nil {
			return fmt.Errorf("%s: %w", s.q, err)
		}
	}
	return nil
}

// More identities used by SeedInsights.
const (
	// Dave has stats but no profile row (older plugin versions).
	Dave = "44444444-4444-4444-4444-444444444444"
	// Erin only appears as the issuer of a punishment.
	Erin = "55555555-5555-5555-5555-555555555555"
)

// AbuseIPDBResponse is a verbose AbuseIPDB "check" answer as the plugin
// stores it in antibot_ip_cache.data_json.
const AbuseIPDBResponse = `{"data":{"ipAddress":"192.0.2.44","isPublic":true,"ipVersion":4,"isWhitelisted":false,"abuseConfidenceScore":87,"countryCode":"NL","countryName":"Netherlands","usageType":"Data Center/Web Hosting/Transit","isp":"Example Hosting B.V.","domain":"example-hosting.nl","hostnames":["vps-44.example-hosting.nl"],"isTor":false,"totalReports":412,"numDistinctUsers":96,"lastReportedAt":"2026-12-14T21:03:11+00:00","reports":[{"reportedAt":"2026-12-14T21:03:11+00:00","comment":"SSH brute force","categories":[18,22],"reporterId":1,"reporterCountryCode":"DE","reporterCountryName":"Germany"},{"reportedAt":"2026-12-13T08:00:00+00:00","comment":"Port scan","categories":[14],"reporterId":2,"reporterCountryCode":"US","reporterCountryName":"United States"}]}}`

// SeedInsights adds rows on top of Seed for the profile, alt, IP and
// activity views: Dave (stats only) shares an IP with Alice, plays at the
// same time as her, and that IP has a full AbuseIPDB answer cached.
func SeedInsights(db *sql.DB, now int64) error {
	day := int64(86_400_000)
	stmts := []struct {
		q    string
		args []any
	}{
		{"INSERT INTO player_stats (player_uuid, player_name, total_playtime, first_join, last_seen, last_proxy) VALUES (?, ?, ?, ?, ?, ?)", []any{Dave, "Dave", 5_400_000, now - day, now - 3_600_000, "na"}},
		{"INSERT INTO legal_acceptance (player_uuid, accepted_at) VALUES (?, ?)", []any{Dave, now - day}},
		{"INSERT INTO punishments (player_uuid, player_name, issuer_uuid, issuer_name, type, reason, duration, start_time, end_time, active) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)", []any{Dave, "Dave", Erin, "Erin", "warn", "Spawn camping", 0, now - 3_600_000, nil, false}},
		{"INSERT INTO ip_history (player_uuid, ip_address, timestamp, was_kicked) VALUES (?, ?, ?, ?)", []any{Dave, "192.0.2.44", now - day, false}},
		{"INSERT INTO ip_history (player_uuid, ip_address, timestamp, was_kicked) VALUES (?, ?, ?, ?)", []any{Alice, "192.0.2.44", now - 3*day, false}},
		{"INSERT INTO antibot_ip_cache (ip_address, confidence_score, is_whitelisted, is_blacklisted, data_json, last_checked) VALUES (?, ?, ?, ?, ?, ?)", []any{"192.0.2.44", 87, false, false, AbuseIPDBResponse, now - day}},
		// overlaps Alice's session two days ago: two players online at once
		{"INSERT INTO player_sessions (player_uuid, start_time, end_time, duration) VALUES (?, ?, ?, ?)", []any{Dave, now - 2*day + 1_800_000, now - 2*day + 5_400_000, 3_600_000}},
		{"INSERT INTO login_history (player_uuid, timestamp) VALUES (?, ?)", []any{Dave, now - 2*day + 1_800_000}},
		{"INSERT INTO screening_passes (player_uuid, ip_address, timestamp) VALUES (?, ?, ?)", []any{Dave, "192.0.2.44", now - day}},
	}
	for _, s := range stmts {
		if _, err := db.Exec(s.q, s.args...); err != nil {
			return fmt.Errorf("%s: %w", s.q, err)
		}
	}
	return nil
}

// Setup creates the schema (sqlite or mariadb) and seeds it.
func Setup(db *sql.DB, dialect string, now int64) error {
	schema := MariaDBSchema
	if dialect == "sqlite3" {
		schema = SQLiteSchema()
	}
	for _, s := range schema {
		if _, err := db.Exec(s); err != nil {
			return fmt.Errorf("%s: %w", s, err)
		}
	}
	return Seed(db, now)
}

// FakeGateway records commands and serves files and console output from memory.
type FakeGateway struct {
	mu          sync.Mutex
	Files       map[string][]byte // key: serverID + ":" + path
	Commands    []string          // serverID + ":" + command
	ConsoleData []byte
	Epoch       int64
	// CommandErr is returned by SendCommand when set.
	CommandErr error
}

// NewFakeGateway returns an empty fake.
func NewFakeGateway() *FakeGateway {
	return &FakeGateway{Files: map[string][]byte{}, Epoch: 1000}
}

func (f *FakeGateway) SendCommand(serverID, command string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.CommandErr != nil {
		return f.CommandErr
	}
	f.Commands = append(f.Commands, serverID+":"+command)
	return nil
}

func (f *FakeGateway) Console(serverID string, epoch int64) ([]byte, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if epoch >= f.Epoch {
		return []byte{}, f.Epoch, nil
	}
	return append([]byte{}, f.ConsoleData...), f.Epoch, nil
}

func (f *FakeGateway) ReadFile(serverID, file string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.Files[serverID+":"+file]
	if !ok {
		return nil, beaconlabs.ErrNotFound
	}
	return append([]byte{}, d...), nil
}

func (f *FakeGateway) ReadFileTail(serverID, file string, max int) ([]byte, bool, error) {
	d, err := f.ReadFile(serverID, file)
	if err != nil {
		return nil, false, err
	}
	if len(d) > max {
		return d[len(d)-max:], true, nil
	}
	return d, false, nil
}

func (f *FakeGateway) WriteFile(serverID, file string, data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Files[serverID+":"+file] = append([]byte{}, data...)
	return nil
}

// ListDir lists the files and folders below dir derived from Files.
func (f *FakeGateway) ListDir(serverID, dir string) ([]pufferpanel.FileDesc, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	prefix := serverID + ":"
	if dir != "" && dir != "." {
		prefix += strings.TrimSuffix(dir, "/") + "/"
	}
	seen := map[string]bool{}
	out := []pufferpanel.FileDesc{}
	for k := range f.Files {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		rest := k[len(prefix):]
		name, _, nested := strings.Cut(rest, "/")
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, pufferpanel.FileDesc{Name: name, File: !nested})
	}
	if len(out) == 0 {
		return nil, beaconlabs.ErrNotFound
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// LastCommand returns the most recent command (or "").
func (f *FakeGateway) LastCommand() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.Commands) == 0 {
		return ""
	}
	return f.Commands[len(f.Commands)-1]
}
