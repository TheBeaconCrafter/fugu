package beaconlabs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

// Dialects supported by Store. The plugin itself only speaks MariaDB/MySQL;
// SQLite exists so the queries can be exercised in tests and local setups.
const (
	DialectMySQL  = "mysql"
	DialectSQLite = "sqlite3"
)

// Tables created by the plugin (DatabaseManager, PlayerStatsService,
// ReportService, WhitelistService).
var KnownTables = []string{
	"punishments", "player_reports", "proxy_whitelist", "player_stats", "ip_history",
	"player_sessions", "login_history", "legal_acceptance", "antibot_ip_cache",
	"antibot_api_usage", "screening_passes", "force_screen", "friends",
	"player_settings", "player_profiles",
}

// Store reads (and in a few documented cases writes) the plugin database.
// Every statement uses placeholders; caller input is never concatenated into SQL.
type Store struct {
	db       *sql.DB
	dialect  string
	loc      *time.Location
	now      func() time.Time
	mu       sync.Mutex
	tables   map[string]bool
	columns  map[string]map[string]bool
	cachedAt time.Time
	activity *activityCache
}

// NewStore wraps an open database handle.
func NewStore(db *sql.DB, dialect string) *Store {
	return &Store{db: db, dialect: dialect, loc: time.Local, now: time.Now}
}

// WithClock overrides the clock and the time zone used for legacy
// yyyyMMddHHmmss timestamps (tests, or a proxy in another time zone).
func (s *Store) WithClock(now func() time.Time, loc *time.Location) *Store {
	if now != nil {
		s.now = now
	}
	if loc != nil {
		s.loc = loc
	}
	return s
}

// Close closes the underlying handle.
func (s *Store) Close() error {
	return s.db.Close()
}

// Ping checks the connection.
func (s *Store) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

const schemaCacheTTL = 30 * time.Second

func (s *Store) loadSchema(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tables != nil && s.now().Sub(s.cachedAt) < schemaCacheTTL {
		return nil
	}

	tables := map[string]bool{}
	var q string
	if s.dialect == DialectSQLite {
		q = "SELECT name FROM sqlite_master WHERE type = 'table'"
	} else {
		q = "SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE()"
	}
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return err
	}
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			_ = rows.Close()
			return err
		}
		tables[strings.ToLower(name)] = true
	}
	_ = rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}

	columns := map[string]map[string]bool{}
	for _, t := range []string{"player_stats", "ip_history"} {
		if !tables[t] {
			continue
		}
		var cq string
		if s.dialect == DialectSQLite {
			cq = "SELECT name FROM pragma_table_info(?)"
		} else {
			cq = "SELECT column_name FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = ?"
		}
		crows, err := s.db.QueryContext(ctx, cq, t)
		if err != nil {
			return err
		}
		cols := map[string]bool{}
		for crows.Next() {
			var name string
			if err = crows.Scan(&name); err != nil {
				_ = crows.Close()
				return err
			}
			cols[strings.ToLower(name)] = true
		}
		_ = crows.Close()
		columns[t] = cols
	}

	s.tables = tables
	s.columns = columns
	s.cachedAt = s.now()
	return nil
}

// Tables reports which of the plugin's tables exist. A missing table means
// the corresponding plugin feature never initialised.
func (s *Store) Tables(ctx context.Context) (map[string]bool, error) {
	if err := s.loadSchema(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]bool{}
	for _, t := range KnownTables {
		out[t] = s.tables[t]
	}
	return out, nil
}

func (s *Store) require(ctx context.Context, tables ...string) error {
	if err := s.loadSchema(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range tables {
		if !s.tables[t] {
			return ErrTableMissing
		}
	}
	return nil
}

func (s *Store) hasColumn(table, column string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.columns[table][column]
}

func (s *Store) nowMs() int64 {
	return s.now().UnixMilli()
}

func (s *Store) ts(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	n := NormalizeTime(v.Int64, s.loc)
	if n == 0 {
		return nil
	}
	return &n
}

func str(v sql.NullString) string {
	if v.Valid {
		return v.String
	}
	return ""
}

// likePattern builds a case-insensitive "contains" pattern; "!" is the escape
// character because it is a single character in both MySQL and SQLite string
// literals (a backslash is not).
func likePattern(v string) string {
	r := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")
	return "%" + strings.ToLower(r.Replace(v)) + "%"
}

// nameExpr resolves a player UUID column to the current name: the profile
// name (written on every join by newer plugin versions), else the stats name.
// Both lookups are primary-key joins. It returns the expression and the joins
// to append to the FROM clause; alias must be unique within the query.
func nameExpr(tables map[string]bool, uuidCol, alias string) (string, string) {
	var parts []string
	joins := ""
	if tables["player_profiles"] {
		joins += " LEFT JOIN player_profiles " + alias + "p ON " + alias + "p.uuid = " + uuidCol
		parts = append(parts, "NULLIF("+alias+"p.username, '')")
	}
	if tables["player_stats"] {
		joins += " LEFT JOIN player_stats " + alias + "s ON " + alias + "s.player_uuid = " + uuidCol
		parts = append(parts, "NULLIF("+alias+"s.player_name, '')")
	}
	parts = append(parts, "''")
	return "COALESCE(" + strings.Join(parts, ", ") + ")", joins
}

// Page is a limit/offset pair, already clamped.
type Page struct {
	Limit  int
	Offset int
}

// NewPage clamps the paging parameters.
func NewPage(limit, offset int) Page {
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	if offset < 0 {
		offset = 0
	}
	return Page{Limit: limit, Offset: offset}
}

// List is a page of results with the total number of matching rows.
type List[T any] struct {
	Items []T   `json:"items"`
	Total int64 `json:"total"`
}

func (s *Store) count(ctx context.Context, q string, args ...any) (int64, error) {
	var n sql.NullInt64
	if err := s.db.QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
		return 0, err
	}
	return n.Int64, nil
}

// ---------------------------------------------------------------- punishments

// Punishment is a row of the punishments table.
type Punishment struct {
	ID         int64  `json:"id"`
	PlayerUUID string `json:"playerUuid"`
	PlayerName string `json:"playerName"`
	IssuerUUID string `json:"issuerUuid"`
	IssuerName string `json:"issuerName"`
	Type       string `json:"type"`
	Reason     string `json:"reason"`
	// DurationMs is -1 for permanent punishments (and 0 for kicks/warns without duration).
	DurationMs int64  `json:"durationMs"`
	Permanent  bool   `json:"permanent"`
	StartTime  *int64 `json:"startTime"`
	EndTime    *int64 `json:"endTime"`
	// Active is the effective state: flagged active and not yet expired.
	Active bool `json:"active"`
	// StoredActive is the raw "active" column (the plugin only lazily expires rows).
	StoredActive bool `json:"storedActive"`
}

// PunishmentFilter narrows ListPunishments.
type PunishmentFilter struct {
	Type       string
	ActiveOnly bool
	PlayerUUID string
	Search     string
}

const punishmentCols = "id, player_uuid, player_name, issuer_uuid, issuer_name, type, reason, duration, start_time, end_time, active"

func (s *Store) scanPunishment(sc interface{ Scan(...any) error }) (Punishment, error) {
	var p Punishment
	var issuerUUID, issuerName, reason sql.NullString
	var duration, start, end sql.NullInt64
	var active bool
	if err := sc.Scan(&p.ID, &p.PlayerUUID, &p.PlayerName, &issuerUUID, &issuerName, &p.Type, &reason, &duration, &start, &end, &active); err != nil {
		return p, err
	}
	p.IssuerUUID = str(issuerUUID)
	p.IssuerName = str(issuerName)
	p.Reason = str(reason)
	p.DurationMs = duration.Int64
	p.StartTime = s.ts(start)
	p.EndTime = s.ts(end)
	p.StoredActive = active
	p.Permanent = (p.Type == "ban" || p.Type == "mute") && p.DurationMs < 0
	p.Active = active && (p.EndTime == nil || *p.EndTime > s.nowMs())
	return p, nil
}

func (f PunishmentFilter) where(now int64) (string, []any) {
	var conds []string
	var args []any
	if f.Type != "" {
		conds = append(conds, "type = ?")
		args = append(args, f.Type)
	}
	if f.ActiveOnly {
		// same predicate as PunishmentService.getActiveBan
		conds = append(conds, "active = ? AND (end_time IS NULL OR end_time = 0 OR end_time > ?)")
		args = append(args, true, now)
	}
	if f.PlayerUUID != "" {
		conds = append(conds, "player_uuid = ?")
		args = append(args, f.PlayerUUID)
	}
	if f.Search != "" {
		conds = append(conds, "(LOWER(player_name) LIKE ? ESCAPE '!' OR LOWER(issuer_name) LIKE ? ESCAPE '!' OR LOWER(reason) LIKE ? ESCAPE '!')")
		p := likePattern(f.Search)
		args = append(args, p, p, p)
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

// ListPunishments returns punishments, newest first.
func (s *Store) ListPunishments(ctx context.Context, f PunishmentFilter, page Page) (List[Punishment], error) {
	out := List[Punishment]{Items: []Punishment{}}
	if err := s.require(ctx, "punishments"); err != nil {
		return out, err
	}
	where, args := f.where(s.nowMs())
	total, err := s.count(ctx, "SELECT COUNT(*) FROM punishments"+where, args...)
	if err != nil {
		return out, err
	}
	out.Total = total
	rows, err := s.db.QueryContext(ctx, "SELECT "+punishmentCols+" FROM punishments"+where+" ORDER BY start_time DESC, id DESC LIMIT ? OFFSET ?", append(args, page.Limit, page.Offset)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		p, err := s.scanPunishment(rows)
		if err != nil {
			return out, err
		}
		out.Items = append(out.Items, p)
	}
	return out, rows.Err()
}

// GetPunishment returns one punishment.
func (s *Store) GetPunishment(ctx context.Context, id int64) (*Punishment, error) {
	if err := s.require(ctx, "punishments"); err != nil {
		return nil, err
	}
	p, err := s.scanPunishment(s.db.QueryRowContext(ctx, "SELECT "+punishmentCols+" FROM punishments WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// RevokePunishment deactivates a single punishment row, the same way the
// plugin's unban/unmute does for all active rows of a type (active=false,
// end_time=now). The plugin checks bans and mutes against the database on
// every login/chat, so the change takes effect immediately. There is no
// plugin command to revoke one specific entry, hence the direct write.
func (s *Store) RevokePunishment(ctx context.Context, id int64) error {
	if err := s.require(ctx, "punishments"); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, "UPDATE punishments SET active = ?, end_time = ? WHERE id = ? AND active = ?", false, s.nowMs(), id, true)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err = s.GetPunishment(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// DeletePunishment removes a single punishment row (the plugin's /cpunish only
// removes all rows of a player).
func (s *Store) DeletePunishment(ctx context.Context, id int64) error {
	if err := s.require(ctx, "punishments"); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, "DELETE FROM punishments WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ------------------------------------------------------------------- reports

// Report is a row of player_reports.
type Report struct {
	ID             int64  `json:"id"`
	ReportedUUID   string `json:"reportedUuid"`
	ReportedName   string `json:"reportedName"`
	ReporterUUID   string `json:"reporterUuid"`
	ReporterName   string `json:"reporterName"`
	Reason         string `json:"reason"`
	ServerName     string `json:"serverName"`
	ReportTime     *int64 `json:"reportTime"`
	Status         string `json:"status"`
	HandledBy      string `json:"handledBy"`
	HandledByName  string `json:"handledByName"`
	ResolutionNote string `json:"resolutionNote"`
	ResolutionTime *int64 `json:"resolutionTime"`
}

// ReportFilter narrows ListReports.
type ReportFilter struct {
	Status     string
	PlayerUUID string
	Search     string
}

const reportCols = "id, reported_uuid, reported_name, reporter_uuid, reporter_name, reason, server_name, report_time, status, handled_by, handled_by_name, resolution_note, resolution_time"

func (s *Store) scanReport(sc interface{ Scan(...any) error }) (Report, error) {
	var r Report
	var status, handledBy, handledByName, note sql.NullString
	var reportTime, resolutionTime sql.NullInt64
	if err := sc.Scan(&r.ID, &r.ReportedUUID, &r.ReportedName, &r.ReporterUUID, &r.ReporterName, &r.Reason, &r.ServerName, &reportTime, &status, &handledBy, &handledByName, &note, &resolutionTime); err != nil {
		return r, err
	}
	r.ReportTime = s.ts(reportTime)
	r.Status = str(status)
	if r.Status == "" {
		r.Status = "OPEN"
	}
	r.HandledBy = str(handledBy)
	r.HandledByName = str(handledByName)
	r.ResolutionNote = str(note)
	r.ResolutionTime = s.ts(resolutionTime)
	return r, nil
}

// ListReports returns reports, newest first.
func (s *Store) ListReports(ctx context.Context, f ReportFilter, page Page) (List[Report], error) {
	out := List[Report]{Items: []Report{}}
	if err := s.require(ctx, "player_reports"); err != nil {
		return out, err
	}
	var conds []string
	var args []any
	if f.Status != "" {
		conds = append(conds, "status = ?")
		args = append(args, f.Status)
	}
	if f.PlayerUUID != "" {
		conds = append(conds, "(reported_uuid = ? OR reporter_uuid = ?)")
		args = append(args, f.PlayerUUID, f.PlayerUUID)
	}
	if f.Search != "" {
		conds = append(conds, "(LOWER(reported_name) LIKE ? ESCAPE '!' OR LOWER(reporter_name) LIKE ? ESCAPE '!' OR LOWER(reason) LIKE ? ESCAPE '!')")
		p := likePattern(f.Search)
		args = append(args, p, p, p)
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}
	total, err := s.count(ctx, "SELECT COUNT(*) FROM player_reports"+where, args...)
	if err != nil {
		return out, err
	}
	out.Total = total
	rows, err := s.db.QueryContext(ctx, "SELECT "+reportCols+" FROM player_reports"+where+" ORDER BY report_time DESC, id DESC LIMIT ? OFFSET ?", append(args, page.Limit, page.Offset)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		r, err := s.scanReport(rows)
		if err != nil {
			return out, err
		}
		out.Items = append(out.Items, r)
	}
	return out, rows.Err()
}

// GetReport returns one report.
func (s *Store) GetReport(ctx context.Context, id int64) (*Report, error) {
	if err := s.require(ctx, "player_reports"); err != nil {
		return nil, err
	}
	r, err := s.scanReport(s.db.QueryRowContext(ctx, "SELECT "+reportCols+" FROM player_reports WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// ReportCounts returns the number of reports per status.
func (s *Store) ReportCounts(ctx context.Context) (map[string]int64, error) {
	out := map[string]int64{}
	for _, st := range ReportStatuses {
		out[st] = 0
	}
	if err := s.require(ctx, "player_reports"); err != nil {
		return out, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT status, COUNT(*) FROM player_reports GROUP BY status")
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var st sql.NullString
		var n int64
		if err = rows.Scan(&st, &n); err != nil {
			return out, err
		}
		k := str(st)
		if k == "" {
			k = "OPEN"
		}
		out[k] += n
	}
	return out, rows.Err()
}

// ----------------------------------------------------------------- whitelist

// WhitelistEntry is a row of proxy_whitelist.
type WhitelistEntry struct {
	ID         int64  `json:"id"`
	PlayerUUID string `json:"playerUuid"`
	PlayerName string `json:"playerName"`
	AddedBy    string `json:"addedBy"`
	AddedAt    *int64 `json:"addedAt"`
}

// ListWhitelist returns all whitelist entries ordered by name.
func (s *Store) ListWhitelist(ctx context.Context, search string, page Page) (List[WhitelistEntry], error) {
	out := List[WhitelistEntry]{Items: []WhitelistEntry{}}
	if err := s.require(ctx, "proxy_whitelist"); err != nil {
		return out, err
	}
	where := ""
	var args []any
	if search != "" {
		where = " WHERE LOWER(player_name) LIKE ? ESCAPE '!'"
		args = append(args, likePattern(search))
	}
	total, err := s.count(ctx, "SELECT COUNT(*) FROM proxy_whitelist"+where, args...)
	if err != nil {
		return out, err
	}
	out.Total = total
	rows, err := s.db.QueryContext(ctx, "SELECT id, player_uuid, player_name, added_by, added_at FROM proxy_whitelist"+where+" ORDER BY player_name LIMIT ? OFFSET ?", append(args, page.Limit, page.Offset)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var e WhitelistEntry
		var addedBy sql.NullString
		var addedAt sql.NullInt64
		if err = rows.Scan(&e.ID, &e.PlayerUUID, &e.PlayerName, &addedBy, &addedAt); err != nil {
			return out, err
		}
		e.AddedBy = str(addedBy)
		e.AddedAt = s.ts(addedAt)
		out.Items = append(out.Items, e)
	}
	return out, rows.Err()
}

// ------------------------------------------------------------------- players

// Player combines player_stats with player_profiles.
type Player struct {
	UUID            string `json:"uuid"`
	Name            string `json:"name"`
	TotalPlaytimeMs int64  `json:"totalPlaytimeMs"`
	FirstJoin       *int64 `json:"firstJoin"`
	LastSeen        *int64 `json:"lastSeen"`
	LastProxy       string `json:"lastProxy"`
}

func (s *Store) playerSelect() string {
	lastProxy := "''"
	if s.hasColumn("player_stats", "last_proxy") {
		lastProxy = "last_proxy"
	}
	return "SELECT player_uuid, player_name, total_playtime, first_join, last_seen, " + lastProxy + " FROM player_stats"
}

func (s *Store) scanPlayer(sc interface{ Scan(...any) error }) (Player, error) {
	var p Player
	var total, first, last sql.NullInt64
	var proxy sql.NullString
	if err := sc.Scan(&p.UUID, &p.Name, &total, &first, &last, &proxy); err != nil {
		return p, err
	}
	p.TotalPlaytimeMs = total.Int64
	p.FirstJoin = s.ts(first)
	p.LastSeen = s.ts(last)
	p.LastProxy = str(proxy)
	return p, nil
}

// PlayerSort orders ListPlayers.
var playerSorts = map[string]string{
	"lastSeen":  "last_seen DESC",
	"playtime":  "total_playtime DESC",
	"name":      "player_name ASC",
	"firstJoin": "first_join DESC",
}

// ListPlayers searches player_stats.
func (s *Store) ListPlayers(ctx context.Context, search, sort string, page Page) (List[Player], error) {
	out := List[Player]{Items: []Player{}}
	if err := s.require(ctx, "player_stats"); err != nil {
		return out, err
	}
	where := ""
	var args []any
	if search != "" {
		if ValidUUID(search) {
			where = " WHERE player_uuid = ?"
			args = append(args, strings.ToLower(search))
		} else {
			where = " WHERE LOWER(player_name) LIKE ? ESCAPE '!'"
			args = append(args, likePattern(search))
		}
	}
	order, ok := playerSorts[sort]
	if !ok {
		order = playerSorts["lastSeen"]
	}
	total, err := s.count(ctx, "SELECT COUNT(*) FROM player_stats"+where, args...)
	if err != nil {
		return out, err
	}
	out.Total = total
	rows, err := s.db.QueryContext(ctx, s.playerSelect()+where+" ORDER BY "+order+" LIMIT ? OFFSET ?", append(args, page.Limit, page.Offset)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		p, err := s.scanPlayer(rows)
		if err != nil {
			return out, err
		}
		out.Items = append(out.Items, p)
	}
	return out, rows.Err()
}

// GetPlayer returns a player by UUID, falling back to player_profiles and the
// punishments table for players without stats.
func (s *Store) GetPlayer(ctx context.Context, uuid string) (*Player, error) {
	if err := s.loadSchema(ctx); err != nil {
		return nil, err
	}
	tables, _ := s.Tables(ctx)
	if tables["player_stats"] {
		p, err := s.scanPlayer(s.db.QueryRowContext(ctx, s.playerSelect()+" WHERE player_uuid = ?", uuid))
		if err == nil {
			return &p, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	if tables["player_profiles"] {
		var name string
		var last sql.NullInt64
		err := s.db.QueryRowContext(ctx, "SELECT username, last_seen FROM player_profiles WHERE uuid = ?", uuid).Scan(&name, &last)
		if err == nil {
			return &Player{UUID: uuid, Name: name, LastSeen: s.ts(last)}, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	if tables["punishments"] {
		var name string
		err := s.db.QueryRowContext(ctx, "SELECT player_name FROM punishments WHERE player_uuid = ? ORDER BY start_time DESC LIMIT 1", uuid).Scan(&name)
		if err == nil {
			return &Player{UUID: uuid, Name: name}, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	return nil, ErrNotFound
}

// ResolvePlayerName finds a UUID for a name (stats, profiles, punishments), case-insensitive.
func (s *Store) ResolvePlayerName(ctx context.Context, name string) (string, error) {
	tables, err := s.Tables(ctx)
	if err != nil {
		return "", err
	}
	for _, q := range []struct{ table, query string }{
		{"player_stats", "SELECT player_uuid FROM player_stats WHERE LOWER(player_name) = LOWER(?) ORDER BY last_seen DESC LIMIT 1"},
		{"player_profiles", "SELECT uuid FROM player_profiles WHERE LOWER(username) = LOWER(?) ORDER BY last_seen DESC LIMIT 1"},
		{"punishments", "SELECT player_uuid FROM punishments WHERE LOWER(player_name) = LOWER(?) ORDER BY start_time DESC LIMIT 1"},
	} {
		if !tables[q.table] {
			continue
		}
		var uuid string
		err = s.db.QueryRowContext(ctx, q.query, name).Scan(&uuid)
		if err == nil {
			return uuid, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
	}
	return "", ErrNotFound
}

// IPEntry is a row of ip_history.
type IPEntry struct {
	ID        int64  `json:"id"`
	IP        string `json:"ip"`
	Timestamp *int64 `json:"timestamp"`
	WasKicked bool   `json:"wasKicked"`
	// Cached is the anti-abuse cache entry of the IP (nil when never checked).
	Cached *IPCacheSummary `json:"cached,omitempty"`
}

// IPCacheSummary is what the anti-abuse cache knows about an IP.
type IPCacheSummary struct {
	ConfidenceScore int64  `json:"confidenceScore"`
	Whitelisted     bool   `json:"whitelisted"`
	Blacklisted     bool   `json:"blacklisted"`
	Info            IPInfo `json:"info"`
	LastChecked     *int64 `json:"lastChecked"`
}

// PlayerIPs returns a player's IP history, newest first.
func (s *Store) PlayerIPs(ctx context.Context, uuid string, page Page) (List[IPEntry], error) {
	out := List[IPEntry]{Items: []IPEntry{}}
	if err := s.require(ctx, "ip_history"); err != nil {
		return out, err
	}
	kicked := "0"
	if s.hasColumn("ip_history", "was_kicked") {
		kicked = "was_kicked"
	}
	total, err := s.count(ctx, "SELECT COUNT(*) FROM ip_history WHERE player_uuid = ?", uuid)
	if err != nil {
		return out, err
	}
	out.Total = total
	tables, _ := s.Tables(ctx)
	cacheCols, cacheJoin := "NULL, NULL, NULL, NULL, NULL", ""
	if tables["antibot_ip_cache"] {
		// primary-key lookup per row
		cacheCols, cacheJoin = "aic.confidence_score, aic.is_whitelisted, aic.is_blacklisted, aic.data_json, aic.last_checked", " LEFT JOIN antibot_ip_cache aic ON aic.ip_address = ih.ip_address"
	}
	rows, err := s.db.QueryContext(ctx, "SELECT ih.id, ih.ip_address, ih.timestamp, "+strings.ReplaceAll(kicked, "was_kicked", "ih.was_kicked")+", "+cacheCols+" FROM ip_history ih"+cacheJoin+" WHERE ih.player_uuid = ? ORDER BY ih.timestamp DESC LIMIT ? OFFSET ?", uuid, page.Limit, page.Offset)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var e IPEntry
		var t, score, checked sql.NullInt64
		var k, wl, bl sql.NullBool
		var data sql.NullString
		if err = rows.Scan(&e.ID, &e.IP, &t, &k, &score, &wl, &bl, &data, &checked); err != nil {
			return out, err
		}
		e.Timestamp = s.ts(t)
		e.WasKicked = k.Bool
		if score.Valid {
			e.Cached = &IPCacheSummary{ConfidenceScore: score.Int64, Whitelisted: wl.Bool, Blacklisted: bl.Bool, Info: ParseIPInfo(str(data)), LastChecked: s.ts(checked)}
		}
		out.Items = append(out.Items, e)
	}
	return out, rows.Err()
}

// PlayersByIP returns the players that used an IP (alt account lookup).
func (s *Store) PlayersByIP(ctx context.Context, ip string) ([]Player, error) {
	out := []Player{}
	if err := s.require(ctx, "ip_history", "player_stats"); err != nil {
		return out, err
	}
	rows, err := s.db.QueryContext(ctx, s.playerSelect()+" WHERE player_uuid IN (SELECT DISTINCT player_uuid FROM ip_history WHERE ip_address = ?) ORDER BY last_seen DESC LIMIT 200", ip)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		p, err := s.scanPlayer(rows)
		if err != nil {
			return out, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Session is a row of player_sessions.
type Session struct {
	ID         int64  `json:"id"`
	StartTime  *int64 `json:"startTime"`
	EndTime    *int64 `json:"endTime"`
	DurationMs int64  `json:"durationMs"`
}

// PlayerSessions returns a player's sessions, newest first.
func (s *Store) PlayerSessions(ctx context.Context, uuid string, page Page) (List[Session], error) {
	out := List[Session]{Items: []Session{}}
	if err := s.require(ctx, "player_sessions"); err != nil {
		return out, err
	}
	total, err := s.count(ctx, "SELECT COUNT(*) FROM player_sessions WHERE player_uuid = ?", uuid)
	if err != nil {
		return out, err
	}
	out.Total = total
	rows, err := s.db.QueryContext(ctx, "SELECT id, start_time, end_time, duration FROM player_sessions WHERE player_uuid = ? ORDER BY start_time DESC LIMIT ? OFFSET ?", uuid, page.Limit, page.Offset)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var e Session
		var st, et, d sql.NullInt64
		if err = rows.Scan(&e.ID, &st, &et, &d); err != nil {
			return out, err
		}
		e.StartTime = s.ts(st)
		e.EndTime = s.ts(et)
		e.DurationMs = d.Int64
		out.Items = append(out.Items, e)
	}
	return out, rows.Err()
}

// Friend is a friendship edge seen from one player.
type Friend struct {
	UUID      string `json:"uuid"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	Direction string `json:"direction"` // "mutual", "outgoing" (request sent) or "incoming"
	CreatedAt *int64 `json:"createdAt"`
}

// PlayerFriends lists accepted friends and pending requests of a player.
func (s *Store) PlayerFriends(ctx context.Context, uuid string) ([]Friend, error) {
	out := []Friend{}
	if err := s.require(ctx, "friends"); err != nil {
		return out, err
	}
	tables, _ := s.Tables(ctx)
	outName, outJoin := nameExpr(tables, "f.friend_uuid", "nfo")
	inName, inJoin := nameExpr(tables, "f.player_uuid", "nfi")
	rows, err := s.db.QueryContext(ctx,
		"SELECT f.friend_uuid, "+outName+", f.status, f.created_at, 'out' FROM friends f"+outJoin+" WHERE f.player_uuid = ?"+
			" UNION ALL "+
			"SELECT f.player_uuid, "+inName+", f.status, f.created_at, 'in' FROM friends f"+inJoin+" WHERE f.friend_uuid = ? AND f.status = ?",
		uuid, uuid, "pending")
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var f Friend
		var created sql.NullInt64
		var dir string
		if err = rows.Scan(&f.UUID, &f.Name, &f.Status, &created, &dir); err != nil {
			return out, err
		}
		f.CreatedAt = s.ts(created)
		switch {
		case f.Status == "accepted":
			f.Direction = "mutual"
		case dir == "out":
			f.Direction = "outgoing"
		default:
			f.Direction = "incoming"
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// PlayerSettings returns the player's /settings key-value pairs.
func (s *Store) PlayerSettings(ctx context.Context, uuid string) (map[string]string, error) {
	out := map[string]string{}
	if err := s.require(ctx, "player_settings"); err != nil {
		return out, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT setting_key, setting_value FROM player_settings WHERE uuid = ?", uuid)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err = rows.Scan(&k, &v); err != nil {
			return out, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// TopPlaytime returns players ordered by total playtime.
func (s *Store) TopPlaytime(ctx context.Context, limit int) ([]Player, error) {
	l, err := s.ListPlayers(ctx, "", "playtime", NewPage(limit, 0))
	return l.Items, err
}

// --------------------------------------------------------------------- legal

// LegalAcceptance is a row of legal_acceptance.
type LegalAcceptance struct {
	PlayerUUID string `json:"playerUuid"`
	PlayerName string `json:"playerName"`
	AcceptedAt *int64 `json:"acceptedAt"`
}

// LegalAcceptances lists who accepted the TOS/privacy policy.
func (s *Store) LegalAcceptances(ctx context.Context, uuid string, page Page) (List[LegalAcceptance], error) {
	out := List[LegalAcceptance]{Items: []LegalAcceptance{}}
	if err := s.require(ctx, "legal_acceptance"); err != nil {
		return out, err
	}
	tables, _ := s.Tables(ctx)
	where := ""
	var args []any
	if uuid != "" {
		where = " WHERE la.player_uuid = ?"
		args = append(args, uuid)
	}
	total, err := s.count(ctx, "SELECT COUNT(*) FROM legal_acceptance la"+where, args...)
	if err != nil {
		return out, err
	}
	out.Total = total
	name, join := nameExpr(tables, "la.player_uuid", "nla")
	rows, err := s.db.QueryContext(ctx, "SELECT la.player_uuid, "+name+", la.accepted_at FROM legal_acceptance la"+join+where+" ORDER BY la.accepted_at DESC LIMIT ? OFFSET ?", append(args, page.Limit, page.Offset)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var a LegalAcceptance
		var at sql.NullInt64
		if err = rows.Scan(&a.PlayerUUID, &a.PlayerName, &at); err != nil {
			return out, err
		}
		a.AcceptedAt = s.ts(at)
		out.Items = append(out.Items, a)
	}
	return out, rows.Err()
}

// ResetLegal deletes acceptances (all of them when uuid is empty), which is
// what the player-only "/legal reset confirm" does. The plugin checks the
// table on join, so affected players must accept again on their next join.
func (s *Store) ResetLegal(ctx context.Context, uuid string) (int64, error) {
	if err := s.require(ctx, "legal_acceptance"); err != nil {
		return 0, err
	}
	var res sql.Result
	var err error
	if uuid == "" {
		res, err = s.db.ExecContext(ctx, "DELETE FROM legal_acceptance")
	} else {
		res, err = s.db.ExecContext(ctx, "DELETE FROM legal_acceptance WHERE player_uuid = ?", uuid)
	}
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// ---------------------------------------------------------------- anti-abuse

// AbuseIP is a row of antibot_ip_cache.
type AbuseIP struct {
	IP              string          `json:"ip"`
	ConfidenceScore int64           `json:"confidenceScore"`
	Whitelisted     bool            `json:"whitelisted"`
	Blacklisted     bool            `json:"blacklisted"`
	Data            json.RawMessage `json:"data" swaggertype:"object"`
	// Info is Data parsed (the plugin stores the whole AbuseIPDB response).
	Info        IPInfo `json:"info"`
	LastChecked *int64 `json:"lastChecked"`
}

// AbuseIPFilter narrows ListAbuseIPs: "", "whitelisted", "blacklisted" or "flagged".
type AbuseIPFilter struct {
	Kind     string
	MinScore int64
	Search   string
}

// ListAbuseIPs lists the AbuseIPDB cache.
func (s *Store) ListAbuseIPs(ctx context.Context, f AbuseIPFilter, page Page) (List[AbuseIP], error) {
	out := List[AbuseIP]{Items: []AbuseIP{}}
	if err := s.require(ctx, "antibot_ip_cache"); err != nil {
		return out, err
	}
	var conds []string
	var args []any
	switch f.Kind {
	case "whitelisted":
		conds = append(conds, "is_whitelisted = ?")
		args = append(args, true)
	case "blacklisted":
		conds = append(conds, "is_blacklisted = ?")
		args = append(args, true)
	case "flagged":
		conds = append(conds, "(is_blacklisted = ? OR confidence_score >= ?)")
		args = append(args, true, f.MinScore)
	}
	if f.Search != "" {
		conds = append(conds, "ip_address LIKE ? ESCAPE '!'")
		args = append(args, likePattern(f.Search))
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}
	total, err := s.count(ctx, "SELECT COUNT(*) FROM antibot_ip_cache"+where, args...)
	if err != nil {
		return out, err
	}
	out.Total = total
	rows, err := s.db.QueryContext(ctx, "SELECT ip_address, confidence_score, is_whitelisted, is_blacklisted, data_json, last_checked FROM antibot_ip_cache"+where+" ORDER BY last_checked DESC LIMIT ? OFFSET ?", append(args, page.Limit, page.Offset)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var a AbuseIP
		var data sql.NullString
		var checked sql.NullInt64
		if err = rows.Scan(&a.IP, &a.ConfidenceScore, &a.Whitelisted, &a.Blacklisted, &data, &checked); err != nil {
			return out, err
		}
		a.LastChecked = s.ts(checked)
		a.Data = json.RawMessage("null")
		if d := str(data); d != "" && json.Valid([]byte(d)) {
			a.Data = json.RawMessage(d)
		}
		a.Info = ParseIPInfo(str(data))
		out.Items = append(out.Items, a)
	}
	return out, rows.Err()
}

// AbuseStats summarises the anti-abuse tables (like "/aa status" and "/aa requests").
type AbuseStats struct {
	Total         int64 `json:"total"`
	Whitelisted   int64 `json:"whitelisted"`
	Blacklisted   int64 `json:"blacklisted"`
	HighScore     int64 `json:"highScore"`
	RequestsToday int64 `json:"requestsToday"`
	ForcedScreens int64 `json:"forcedScreens"`
	ScreeningPass int64 `json:"screeningPasses"`
}

// AbuseStatus returns anti-abuse counters; minScore is abuse.yml's min-confidence-score.
func (s *Store) AbuseStatus(ctx context.Context, minScore int64) (AbuseStats, error) {
	var out AbuseStats
	tables, err := s.Tables(ctx)
	if err != nil {
		return out, err
	}
	if tables["antibot_ip_cache"] {
		var total, wl, bl, hs sql.NullInt64
		err = s.db.QueryRowContext(ctx, "SELECT COUNT(*), SUM(CASE WHEN is_whitelisted = ? THEN 1 ELSE 0 END), SUM(CASE WHEN is_blacklisted = ? THEN 1 ELSE 0 END), SUM(CASE WHEN confidence_score >= ? THEN 1 ELSE 0 END) FROM antibot_ip_cache", true, true, minScore).Scan(&total, &wl, &bl, &hs)
		if err != nil {
			return out, err
		}
		out.Total, out.Whitelisted, out.Blacklisted, out.HighScore = total.Int64, wl.Int64, bl.Int64, hs.Int64
	}
	if tables["antibot_api_usage"] {
		var n sql.NullInt64
		// usage_date is a DATE written with the database's CURRENT_DATE
		err = s.db.QueryRowContext(ctx, "SELECT request_count FROM antibot_api_usage WHERE usage_date = ?", s.now().Format("2006-01-02")).Scan(&n)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return out, err
		}
		out.RequestsToday = n.Int64
	}
	if tables["force_screen"] {
		if out.ForcedScreens, err = s.count(ctx, "SELECT COUNT(*) FROM force_screen"); err != nil {
			return out, err
		}
	}
	if tables["screening_passes"] {
		if out.ScreeningPass, err = s.count(ctx, "SELECT COUNT(*) FROM screening_passes"); err != nil {
			return out, err
		}
	}
	return out, nil
}

// FlaggedPlayer is a row of the "/aa history" view.
type FlaggedPlayer struct {
	UUID            string `json:"uuid"`
	Name            string `json:"name"`
	LastJoined      *int64 `json:"lastJoined"`
	MaxScore        int64  `json:"maxScore"`
	WasKicked       bool   `json:"wasKicked"`
	TotalPlaytimeMs int64  `json:"totalPlaytimeMs"`
}

// FlaggedPlayers lists players that joined from blacklisted or high-score IPs (/aa history).
func (s *Store) FlaggedPlayers(ctx context.Context, minScore int64, page Page) (List[FlaggedPlayer], error) {
	out := List[FlaggedPlayer]{Items: []FlaggedPlayer{}}
	if err := s.require(ctx, "player_stats", "ip_history", "antibot_ip_cache"); err != nil {
		return out, err
	}
	kicked := "0"
	if s.hasColumn("ip_history", "was_kicked") {
		kicked = "CASE WHEN ih.was_kicked THEN 1 ELSE 0 END"
	}
	const from = " FROM player_stats ps JOIN ip_history ih ON ps.player_uuid = ih.player_uuid JOIN antibot_ip_cache aic ON ih.ip_address = aic.ip_address WHERE aic.is_blacklisted = ? OR aic.confidence_score >= ?"
	total, err := s.count(ctx, "SELECT COUNT(DISTINCT ps.player_uuid)"+from, true, minScore)
	if err != nil {
		return out, err
	}
	out.Total = total
	rows, err := s.db.QueryContext(ctx, "SELECT ps.player_uuid, ps.player_name, MAX(ps.last_seen) AS last_joined, MAX(aic.confidence_score), MAX("+kicked+"), MAX(ps.total_playtime)"+from+" GROUP BY ps.player_uuid, ps.player_name ORDER BY last_joined DESC LIMIT ? OFFSET ?", true, minScore, page.Limit, page.Offset)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var f FlaggedPlayer
		var last, score, k, pt sql.NullInt64
		if err = rows.Scan(&f.UUID, &f.Name, &last, &score, &k, &pt); err != nil {
			return out, err
		}
		f.LastJoined = s.ts(last)
		f.MaxScore, f.WasKicked, f.TotalPlaytimeMs = score.Int64, k.Int64 == 1, pt.Int64
		out.Items = append(out.Items, f)
	}
	return out, rows.Err()
}

// ------------------------------------------------------------------- metrics

// Metrics mirrors /servermetrics and /pstats.
type Metrics struct {
	Players          int64            `json:"players"`
	UniqueLogins24h  int64            `json:"uniqueLogins24h"`
	UniqueLogins7d   int64            `json:"uniqueLogins7d"`
	UniqueLogins30d  int64            `json:"uniqueLogins30d"`
	Logins24h        int64            `json:"logins24h"`
	NewPlayers7d     int64            `json:"newPlayers7d"`
	Playtime7dMs     int64            `json:"playtime7dMs"`
	Playtime30dMs    int64            `json:"playtime30dMs"`
	ScreeningPass24h int64            `json:"screeningPasses24h"`
	ActiveBans       int64            `json:"activeBans"`
	ActiveMutes      int64            `json:"activeMutes"`
	Reports          map[string]int64 `json:"reports"`
	Whitelisted      int64            `json:"whitelisted"`
	LegalAccepted    int64            `json:"legalAccepted"`
}

// Metrics computes dashboard counters; missing tables yield zeros.
func (s *Store) Metrics(ctx context.Context) (Metrics, error) {
	m := Metrics{Reports: map[string]int64{}}
	tables, err := s.Tables(ctx)
	if err != nil {
		return m, err
	}
	now := s.nowMs()
	day := int64(24 * time.Hour / time.Millisecond)
	type q struct {
		table string
		dst   *int64
		query string
		args  []any
	}
	for _, v := range []q{
		{"player_stats", &m.Players, "SELECT COUNT(*) FROM player_stats", nil},
		{"player_stats", &m.NewPlayers7d, "SELECT COUNT(*) FROM player_stats WHERE first_join >= ?", []any{now - 7*day}},
		{"login_history", &m.UniqueLogins24h, "SELECT COUNT(DISTINCT player_uuid) FROM login_history WHERE timestamp >= ?", []any{now - day}},
		{"login_history", &m.UniqueLogins7d, "SELECT COUNT(DISTINCT player_uuid) FROM login_history WHERE timestamp >= ?", []any{now - 7*day}},
		{"login_history", &m.UniqueLogins30d, "SELECT COUNT(DISTINCT player_uuid) FROM login_history WHERE timestamp >= ?", []any{now - 30*day}},
		{"login_history", &m.Logins24h, "SELECT COUNT(*) FROM login_history WHERE timestamp >= ?", []any{now - day}},
		{"player_sessions", &m.Playtime7dMs, "SELECT SUM(duration) FROM player_sessions WHERE start_time >= ?", []any{now - 7*day}},
		{"player_sessions", &m.Playtime30dMs, "SELECT SUM(duration) FROM player_sessions WHERE start_time >= ?", []any{now - 30*day}},
		{"screening_passes", &m.ScreeningPass24h, "SELECT COUNT(*) FROM screening_passes WHERE timestamp >= ?", []any{now - day}},
		{"punishments", &m.ActiveBans, "SELECT COUNT(*) FROM punishments WHERE type = ? AND active = ? AND (end_time IS NULL OR end_time = 0 OR end_time > ?)", []any{"ban", true, now}},
		{"punishments", &m.ActiveMutes, "SELECT COUNT(*) FROM punishments WHERE type = ? AND active = ? AND (end_time IS NULL OR end_time = 0 OR end_time > ?)", []any{"mute", true, now}},
		{"proxy_whitelist", &m.Whitelisted, "SELECT COUNT(*) FROM proxy_whitelist", nil},
		{"legal_acceptance", &m.LegalAccepted, "SELECT COUNT(*) FROM legal_acceptance", nil},
	} {
		if !tables[v.table] {
			continue
		}
		if *v.dst, err = s.count(ctx, v.query, v.args...); err != nil {
			return m, err
		}
	}
	if tables["player_reports"] {
		if m.Reports, err = s.ReportCounts(ctx); err != nil {
			return m, err
		}
	}
	return m, nil
}
