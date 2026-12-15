package beaconlabs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
)

// Read-only views built from the plugin tables: names for UUIDs, the
// expanded player profile, alt accounts, one IP and the activity overview.
//
// The plugin indexes few columns (ip_history.player_uuid, login_history and
// player_sessions by time, the report columns, primary keys), so every
// query here either hits one of those indexes, is bounded by a time window
// on an indexed column, or reads a table that stays small (punishments,
// reports, ip_history keeps 10 rows per player). The activity overview is
// cached for a minute.

// ---------------------------------------------------------------- IP info

// IPInfo is the useful part of an AbuseIPDB "check" response, which the
// plugin stores verbatim in antibot_ip_cache.data_json ({"data": {...}}).
type IPInfo struct {
	CountryCode    string     `json:"countryCode"`
	CountryName    string     `json:"countryName"`
	ISP            string     `json:"isp"`
	Domain         string     `json:"domain"`
	UsageType      string     `json:"usageType"`
	Hostnames      []string   `json:"hostnames"`
	IsTor          bool       `json:"isTor"`
	TotalReports   int64      `json:"totalReports"`
	DistinctUsers  int64      `json:"distinctUsers"`
	LastReportedAt string     `json:"lastReportedAt"`
	Reports        []IPReport `json:"reports"`
}

// IPReport is one of the latest AbuseIPDB reports of an IP (verbose check).
type IPReport struct {
	ReportedAt  string  `json:"reportedAt"`
	Comment     string  `json:"comment"`
	Categories  []int64 `json:"categories"`
	CountryCode string  `json:"countryCode"`
}

const maxIPReports = 5

// ParseIPInfo reads data_json. Both the stored response ({"data": {...}})
// and a bare object are accepted; anything else yields an empty IPInfo.
func ParseIPInfo(raw string) IPInfo {
	out := IPInfo{Hostnames: []string{}, Reports: []IPReport{}}
	raw = strings.TrimSpace(raw)
	if raw == "" || raw[0] != '{' {
		return out
	}
	var root map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &root) != nil {
		return out
	}
	if inner, ok := root["data"]; ok && len(inner) > 0 && inner[0] == '{' {
		root = map[string]json.RawMessage{}
		if json.Unmarshal(inner, &root) != nil {
			return out
		}
	}
	var d struct {
		CountryCode    *string  `json:"countryCode"`
		CountryName    *string  `json:"countryName"`
		ISP            *string  `json:"isp"`
		Domain         *string  `json:"domain"`
		UsageType      *string  `json:"usageType"`
		Hostnames      []string `json:"hostnames"`
		IsTor          *bool    `json:"isTor"`
		TotalReports   *int64   `json:"totalReports"`
		DistinctUsers  *int64   `json:"numDistinctUsers"`
		LastReportedAt *string  `json:"lastReportedAt"`
		Reports        []struct {
			ReportedAt          string  `json:"reportedAt"`
			Comment             string  `json:"comment"`
			Categories          []int64 `json:"categories"`
			ReporterCountryCode string  `json:"reporterCountryCode"`
		} `json:"reports"`
	}
	flat, _ := json.Marshal(root)
	_ = json.Unmarshal(flat, &d)
	get := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	out.CountryCode, out.CountryName, out.ISP = get(d.CountryCode), get(d.CountryName), get(d.ISP)
	out.Domain, out.UsageType, out.LastReportedAt = get(d.Domain), get(d.UsageType), get(d.LastReportedAt)
	if d.Hostnames != nil {
		out.Hostnames = d.Hostnames
	}
	if d.IsTor != nil {
		out.IsTor = *d.IsTor
	}
	if d.TotalReports != nil {
		out.TotalReports = *d.TotalReports
	}
	if d.DistinctUsers != nil {
		out.DistinctUsers = *d.DistinctUsers
	}
	for i, r := range d.Reports {
		if i == maxIPReports {
			break
		}
		comment := r.Comment
		if len([]rune(comment)) > 300 {
			comment = string([]rune(comment)[:300]) + "…"
		}
		cats := r.Categories
		if cats == nil {
			cats = []int64{}
		}
		out.Reports = append(out.Reports, IPReport{ReportedAt: r.ReportedAt, Comment: comment, Categories: cats, CountryCode: r.ReporterCountryCode})
	}
	return out
}

// ------------------------------------------------------------------ names

// MaxNameLookups caps one ResolveNames call.
const MaxNameLookups = 100

// ResolveNames maps UUIDs to the latest known name: profiles, stats, then
// the names stored with punishments, reports and the whitelist. Unknown
// UUIDs are left out.
func (s *Store) ResolveNames(ctx context.Context, uuids []string) (map[string]string, error) {
	out := map[string]string{}
	want := []string{}
	seen := map[string]bool{}
	for _, u := range uuids {
		u = strings.ToLower(strings.TrimSpace(u))
		if ValidUUID(u) && !seen[u] && len(want) < MaxNameLookups {
			seen[u] = true
			want = append(want, u)
		}
	}
	if len(want) == 0 {
		return out, nil
	}
	tables, err := s.Tables(ctx)
	if err != nil {
		return out, err
	}
	sources := []struct{ table, query string }{
		{"player_profiles", "SELECT uuid, username FROM player_profiles WHERE uuid IN (%s)"},
		{"player_stats", "SELECT player_uuid, player_name FROM player_stats WHERE player_uuid IN (%s)"},
		{"proxy_whitelist", "SELECT player_uuid, player_name FROM proxy_whitelist WHERE player_uuid IN (%s)"},
		{"punishments", "SELECT player_uuid, player_name FROM punishments WHERE player_uuid IN (%s) ORDER BY start_time"},
		{"punishments", "SELECT issuer_uuid, issuer_name FROM punishments WHERE issuer_uuid IN (%s) ORDER BY start_time"},
		{"player_reports", "SELECT reported_uuid, reported_name FROM player_reports WHERE reported_uuid IN (%s) ORDER BY report_time"},
		{"player_reports", "SELECT reporter_uuid, reporter_name FROM player_reports WHERE reporter_uuid IN (%s) ORDER BY report_time"},
	}
	for _, src := range sources {
		missing := []any{}
		for _, u := range want {
			if out[u] == "" {
				missing = append(missing, u)
			}
		}
		if len(missing) == 0 {
			break
		}
		if !tables[src.table] {
			continue
		}
		q := strings.Replace(src.query, "%s", placeholders(len(missing)), 1)
		rows, err := s.db.QueryContext(ctx, q, missing...)
		if err != nil {
			return out, err
		}
		found := map[string]string{}
		for rows.Next() {
			var u string
			var n sql.NullString
			if err = rows.Scan(&u, &n); err != nil {
				_ = rows.Close()
				return out, err
			}
			if n.String != "" {
				// rows are oldest first, so the newest name wins
				found[strings.ToLower(u)] = n.String
			}
		}
		_ = rows.Close()
		if err = rows.Err(); err != nil {
			return out, err
		}
		for u, n := range found {
			if out[u] == "" {
				out[u] = n
			}
		}
	}
	return out, nil
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

// --------------------------------------------------------- player details

// PlayerDetails is everything the plugin keeps about a player besides the
// lists that have their own endpoints.
type PlayerDetails struct {
	// KnownNames are the distinct names the player appears under, newest first.
	KnownNames []KnownName `json:"knownNames"`
	// Sessions summarises the last 30 days of play sessions.
	Sessions SessionSummary `json:"sessions"`
	// Logins30d counts joins in the last 30 days (login_history).
	Logins30d int64 `json:"logins30d"`
	// LastLogin is the newest join in login_history within the last 30 days.
	LastLogin *int64 `json:"lastLogin"`
	// PunishmentCounts counts all punishments by type (ban, mute, kick, warn).
	PunishmentCounts map[string]int64 `json:"punishmentCounts"`
	ReportsAgainst   int64            `json:"reportsAgainst"`
	ReportsBy        int64            `json:"reportsBy"`
	Friends          int64            `json:"friends"`
	// Screening: passed the anti-bot screening (and when last), or forced to screen on next join.
	ScreeningPasses int64  `json:"screeningPasses"`
	LastScreening   *int64 `json:"lastScreening"`
	ScreeningForced bool   `json:"screeningForced"`
}

// KnownName is a name with the table it was seen in and when.
type KnownName struct {
	Name     string `json:"name"`
	Source   string `json:"source"`
	LastSeen *int64 `json:"lastSeen"`
}

// SessionSummary covers the last Days days.
type SessionSummary struct {
	Days       int     `json:"days"`
	Count      int64   `json:"count"`
	TotalMs    int64   `json:"totalMs"`
	LongestMs  int64   `json:"longestMs"`
	AverageMs  int64   `json:"averageMs"`
	LastStart  *int64  `json:"lastStart"`
	LastEnd    *int64  `json:"lastEnd"`
	PerDayMs   []int64 `json:"perDayMs"`
	FirstDayAt int64   `json:"firstDayAt"`
}

const detailDays = 30

// dayStart is local midnight of t.
func (s *Store) dayStart(t time.Time) time.Time {
	t = t.In(s.loc)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, s.loc)
}

// dayIndex maps a timestamp to its day in a window starting at first.
func (s *Store) dayIndex(first time.Time, ms int64) int {
	d := s.dayStart(time.UnixMilli(ms))
	// count calendar days, robust against 23/25 hour DST days
	return int(d.Sub(first).Hours()/24 + 0.5)
}

// PlayerDetails gathers the per-player figures. Missing tables leave zeros.
func (s *Store) PlayerDetails(ctx context.Context, uuid string) (PlayerDetails, error) {
	out := PlayerDetails{KnownNames: []KnownName{}, PunishmentCounts: map[string]int64{}, Sessions: SessionSummary{Days: detailDays, PerDayMs: make([]int64, detailDays)}}
	tables, err := s.Tables(ctx)
	if err != nil {
		return out, err
	}
	now := s.now()
	first := s.dayStart(now).AddDate(0, 0, -(detailDays - 1))
	since := first.UnixMilli()
	out.Sessions.FirstDayAt = since

	// names
	names := map[string]KnownName{}
	addName := func(name, source string, at *int64) {
		if name == "" {
			return
		}
		k := name
		cur, ok := names[k]
		if !ok || (at != nil && (cur.LastSeen == nil || *at > *cur.LastSeen)) {
			names[k] = KnownName{Name: name, Source: source, LastSeen: at}
		}
	}
	nameQueries := []struct{ table, source, query string }{
		{"player_profiles", "profile", "SELECT username, last_seen FROM player_profiles WHERE uuid = ?"},
		{"player_stats", "stats", "SELECT player_name, last_seen FROM player_stats WHERE player_uuid = ?"},
		{"punishments", "punishment", "SELECT player_name, MAX(start_time) FROM punishments WHERE player_uuid = ? GROUP BY player_name"},
		{"player_reports", "report", "SELECT reported_name, MAX(report_time) FROM player_reports WHERE reported_uuid = ? GROUP BY reported_name"},
		{"player_reports", "report", "SELECT reporter_name, MAX(report_time) FROM player_reports WHERE reporter_uuid = ? GROUP BY reporter_name"},
		{"proxy_whitelist", "whitelist", "SELECT player_name, added_at FROM proxy_whitelist WHERE player_uuid = ?"},
	}
	for _, q := range nameQueries {
		if !tables[q.table] {
			continue
		}
		rows, err := s.db.QueryContext(ctx, q.query, uuid)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var n sql.NullString
			var at sql.NullInt64
			if err = rows.Scan(&n, &at); err != nil {
				_ = rows.Close()
				return out, err
			}
			addName(n.String, q.source, s.ts(at))
		}
		_ = rows.Close()
		if err = rows.Err(); err != nil {
			return out, err
		}
	}
	for _, n := range names {
		out.KnownNames = append(out.KnownNames, n)
	}
	sort.Slice(out.KnownNames, func(i, j int) bool {
		a, b := out.KnownNames[i].LastSeen, out.KnownNames[j].LastSeen
		if (a == nil) != (b == nil) {
			return a != nil
		}
		if a != nil && *a != *b {
			return *a > *b
		}
		return out.KnownNames[i].Name < out.KnownNames[j].Name
	})

	// sessions in the window: range on the start_time index
	if tables["player_sessions"] {
		rows, err := s.db.QueryContext(ctx, "SELECT start_time, end_time, duration FROM player_sessions WHERE start_time >= ? AND player_uuid = ? ORDER BY start_time", since, uuid)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var st, et, d sql.NullInt64
			if err = rows.Scan(&st, &et, &d); err != nil {
				_ = rows.Close()
				return out, err
			}
			out.Sessions.Count++
			out.Sessions.TotalMs += d.Int64
			if d.Int64 > out.Sessions.LongestMs {
				out.Sessions.LongestMs = d.Int64
			}
			out.Sessions.LastStart, out.Sessions.LastEnd = s.ts(st), s.ts(et)
			if i := s.dayIndex(first, st.Int64); i >= 0 && i < detailDays {
				out.Sessions.PerDayMs[i] += d.Int64
			}
		}
		_ = rows.Close()
		if err = rows.Err(); err != nil {
			return out, err
		}
		if out.Sessions.Count > 0 {
			out.Sessions.AverageMs = out.Sessions.TotalMs / out.Sessions.Count
		}
	}
	if tables["login_history"] {
		var n, last sql.NullInt64
		if err = s.db.QueryRowContext(ctx, "SELECT COUNT(*), MAX(timestamp) FROM login_history WHERE timestamp >= ? AND player_uuid = ?", since, uuid).Scan(&n, &last); err != nil {
			return out, err
		}
		out.Logins30d, out.LastLogin = n.Int64, s.ts(last)
	}
	if tables["punishments"] {
		rows, err := s.db.QueryContext(ctx, "SELECT type, COUNT(*) FROM punishments WHERE player_uuid = ? GROUP BY type", uuid)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var t string
			var n int64
			if err = rows.Scan(&t, &n); err != nil {
				_ = rows.Close()
				return out, err
			}
			out.PunishmentCounts[strings.ToLower(t)] += n
		}
		_ = rows.Close()
		if err = rows.Err(); err != nil {
			return out, err
		}
	}
	type counter struct {
		table string
		dst   *int64
		query string
	}
	for _, c := range []counter{
		{"player_reports", &out.ReportsAgainst, "SELECT COUNT(*) FROM player_reports WHERE reported_uuid = ?"},
		{"player_reports", &out.ReportsBy, "SELECT COUNT(*) FROM player_reports WHERE reporter_uuid = ?"},
		{"friends", &out.Friends, "SELECT COUNT(*) FROM friends WHERE player_uuid = ? AND status = 'accepted'"},
	} {
		if !tables[c.table] {
			continue
		}
		if *c.dst, err = s.count(ctx, c.query, uuid); err != nil {
			return out, err
		}
	}
	if tables["screening_passes"] {
		var n, last sql.NullInt64
		// (player_uuid, ip_address) index
		if err = s.db.QueryRowContext(ctx, "SELECT COUNT(*), MAX(timestamp) FROM screening_passes WHERE player_uuid = ?", uuid).Scan(&n, &last); err != nil {
			return out, err
		}
		out.ScreeningPasses, out.LastScreening = n.Int64, s.ts(last)
	}
	if tables["force_screen"] {
		var n int64
		if n, err = s.count(ctx, "SELECT COUNT(*) FROM force_screen WHERE player_uuid = ?", uuid); err != nil {
			return out, err
		}
		out.ScreeningForced = n > 0
	}
	return out, nil
}

// ------------------------------------------------------------------- alts

// Alt is another account that used one of the player's IPs.
type Alt struct {
	UUID      string   `json:"uuid"`
	Name      string   `json:"name"`
	SharedIPs []string `json:"sharedIps"`
	// LastShared is the newest ip_history row of the alt on a shared IP.
	LastShared *int64 `json:"lastShared"`
	LastSeen   *int64 `json:"lastSeen"`
	Banned     bool   `json:"banned"`
	Muted      bool   `json:"muted"`
}

// PlayerAlts lists accounts that share an IP with the player, like the
// plugin's "players with same IP" in /info. ip_history keeps the last 10
// IPs per player, so the IN list is small.
func (s *Store) PlayerAlts(ctx context.Context, uuid string) ([]Alt, error) {
	out := []Alt{}
	if err := s.require(ctx, "ip_history"); err != nil {
		return out, err
	}
	tables, _ := s.Tables(ctx)
	rows, err := s.db.QueryContext(ctx, "SELECT player_uuid, ip_address, MAX(timestamp) FROM ip_history WHERE ip_address IN (SELECT ip_address FROM ip_history WHERE player_uuid = ?) AND player_uuid <> ? GROUP BY player_uuid, ip_address", uuid, uuid)
	if err != nil {
		return out, err
	}
	byUUID := map[string]*Alt{}
	order := []string{}
	for rows.Next() {
		var u, ip string
		var at sql.NullInt64
		if err = rows.Scan(&u, &ip, &at); err != nil {
			_ = rows.Close()
			return out, err
		}
		a, ok := byUUID[u]
		if !ok {
			a = &Alt{UUID: u, SharedIPs: []string{}}
			byUUID[u] = a
			order = append(order, u)
		}
		a.SharedIPs = append(a.SharedIPs, ip)
		if t := s.ts(at); t != nil && (a.LastShared == nil || *t > *a.LastShared) {
			a.LastShared = t
		}
	}
	_ = rows.Close()
	if err = rows.Err(); err != nil {
		return out, err
	}
	if len(order) == 0 {
		return out, nil
	}
	// names are resolved in one batch, so at most MaxNameLookups accounts
	if len(order) > MaxNameLookups {
		order = order[:MaxNameLookups]
	}
	args := make([]any, len(order))
	for i, u := range order {
		args[i] = u
	}
	names, err := s.ResolveNames(ctx, order)
	if err != nil {
		return out, err
	}
	if tables["player_stats"] {
		rows, err := s.db.QueryContext(ctx, "SELECT player_uuid, last_seen FROM player_stats WHERE player_uuid IN ("+placeholders(len(args))+")", args...)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var u string
			var last sql.NullInt64
			if err = rows.Scan(&u, &last); err != nil {
				_ = rows.Close()
				return out, err
			}
			if a := byUUID[u]; a != nil {
				a.LastSeen = s.ts(last)
			}
		}
		_ = rows.Close()
	}
	if tables["punishments"] {
		q := "SELECT player_uuid, type FROM punishments WHERE player_uuid IN (" + placeholders(len(args)) + ") AND type IN ('ban', 'mute') AND active = ? AND (end_time IS NULL OR end_time = 0 OR end_time > ?)"
		rows, err := s.db.QueryContext(ctx, q, append(args, true, s.nowMs())...)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var u, t string
			if err = rows.Scan(&u, &t); err != nil {
				_ = rows.Close()
				return out, err
			}
			if a := byUUID[u]; a != nil {
				if t == "ban" {
					a.Banned = true
				} else {
					a.Muted = true
				}
			}
		}
		_ = rows.Close()
	}
	for _, u := range order {
		a := byUUID[u]
		a.Name = names[u]
		sort.Strings(a.SharedIPs)
		out = append(out, *a)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].LastShared, out[j].LastShared
		if (a == nil) != (b == nil) {
			return a != nil
		}
		return a != nil && *a > *b
	})
	return out, nil
}

// ------------------------------------------------------------- one IP

// IPPlayer is a player seen on an IP.
type IPPlayer struct {
	UUID      string `json:"uuid"`
	Name      string `json:"name"`
	FirstUsed *int64 `json:"firstUsed"`
	LastUsed  *int64 `json:"lastUsed"`
	Uses      int64  `json:"uses"`
	WasKicked bool   `json:"wasKicked"`
	LastSeen  *int64 `json:"lastSeen"`
	Banned    bool   `json:"banned"`
}

// IPDetail is everything known about one IP.
type IPDetail struct {
	IP     string          `json:"ip"`
	Cached *IPCacheSummary `json:"cached"`
	// Data is the raw stored AbuseIPDB response.
	Data            json.RawMessage `json:"data" swaggertype:"object"`
	Players         []IPPlayer      `json:"players"`
	ScreeningPasses int64           `json:"screeningPasses"`
}

// IPDetail looks an IP up in the anti-abuse cache and ip_history.
func (s *Store) IPDetail(ctx context.Context, ip string) (IPDetail, error) {
	out := IPDetail{IP: ip, Players: []IPPlayer{}, Data: json.RawMessage("null")}
	tables, err := s.Tables(ctx)
	if err != nil {
		return out, err
	}
	if tables["antibot_ip_cache"] {
		var score, checked sql.NullInt64
		var wl, bl sql.NullBool
		var data sql.NullString
		err = s.db.QueryRowContext(ctx, "SELECT confidence_score, is_whitelisted, is_blacklisted, data_json, last_checked FROM antibot_ip_cache WHERE ip_address = ?", ip).Scan(&score, &wl, &bl, &data, &checked)
		switch {
		case err == nil:
			out.Cached = &IPCacheSummary{ConfidenceScore: score.Int64, Whitelisted: wl.Bool, Blacklisted: bl.Bool, Info: ParseIPInfo(data.String), LastChecked: s.ts(checked)}
			if json.Valid([]byte(data.String)) && strings.TrimSpace(data.String) != "" {
				out.Data = json.RawMessage(data.String)
			}
		case !errors.Is(err, sql.ErrNoRows):
			return out, err
		}
	}
	if tables["ip_history"] {
		kicked := "0"
		if s.hasColumn("ip_history", "was_kicked") {
			kicked = "CASE WHEN was_kicked THEN 1 ELSE 0 END"
		}
		rows, err := s.db.QueryContext(ctx, "SELECT player_uuid, MIN(timestamp), MAX(timestamp), COUNT(*), MAX("+kicked+") FROM ip_history WHERE ip_address = ? GROUP BY player_uuid ORDER BY MAX(timestamp) DESC LIMIT 200", ip)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var p IPPlayer
			var firstAt, lastAt, k sql.NullInt64
			if err = rows.Scan(&p.UUID, &firstAt, &lastAt, &p.Uses, &k); err != nil {
				_ = rows.Close()
				return out, err
			}
			p.FirstUsed, p.LastUsed, p.WasKicked = s.ts(firstAt), s.ts(lastAt), k.Int64 == 1
			out.Players = append(out.Players, p)
		}
		_ = rows.Close()
		if err = rows.Err(); err != nil {
			return out, err
		}
	}
	if len(out.Players) > 0 {
		uuids := make([]string, len(out.Players))
		args := make([]any, len(out.Players))
		for i, p := range out.Players {
			uuids[i], args[i] = p.UUID, p.UUID
		}
		names, err := s.ResolveNames(ctx, uuids)
		if err != nil {
			return out, err
		}
		lastSeen := map[string]*int64{}
		banned := map[string]bool{}
		if tables["player_stats"] {
			rows, err := s.db.QueryContext(ctx, "SELECT player_uuid, last_seen FROM player_stats WHERE player_uuid IN ("+placeholders(len(args))+")", args...)
			if err != nil {
				return out, err
			}
			for rows.Next() {
				var u string
				var last sql.NullInt64
				if rows.Scan(&u, &last) == nil {
					lastSeen[u] = s.ts(last)
				}
			}
			_ = rows.Close()
		}
		if tables["punishments"] {
			rows, err := s.db.QueryContext(ctx, "SELECT DISTINCT player_uuid FROM punishments WHERE player_uuid IN ("+placeholders(len(args))+") AND type = 'ban' AND active = ? AND (end_time IS NULL OR end_time = 0 OR end_time > ?)", append(args, true, s.nowMs())...)
			if err != nil {
				return out, err
			}
			for rows.Next() {
				var u string
				if rows.Scan(&u) == nil {
					banned[u] = true
				}
			}
			_ = rows.Close()
		}
		for i := range out.Players {
			p := &out.Players[i]
			p.Name, p.LastSeen, p.Banned = names[strings.ToLower(p.UUID)], lastSeen[p.UUID], banned[p.UUID]
		}
	}
	if tables["screening_passes"] {
		// no index on ip_address alone; the table only grows with screenings
		if out.ScreeningPasses, err = s.count(ctx, "SELECT COUNT(*) FROM screening_passes WHERE ip_address = ?", ip); err != nil {
			return out, err
		}
	}
	return out, nil
}
