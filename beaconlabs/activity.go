package beaconlabs

import (
	"context"
	"database/sql"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Activity is the overview's history: one row per day plus a few rankings.
type Activity struct {
	Days int `json:"days"`
	// From is local midnight of the first day (Unix ms).
	From   int64         `json:"from"`
	Series []ActivityDay `json:"series"`
	// LoginsByHour counts joins per local hour of day over the window.
	LoginsByHour []int64 `json:"loginsByHour"`
	// PeakOnline is the most players online at once, from finished sessions.
	PeakOnline   int64           `json:"peakOnline"`
	PeakOnlineAt *int64          `json:"peakOnlineAt"`
	TopPlaytime  []PlaytimeEntry `json:"topPlaytime"`
	Recent       []ActivityEvent `json:"recent"`
	// GeneratedAt is when the figures were computed (cached for a minute).
	GeneratedAt int64 `json:"generatedAt"`
}

// ActivityDay holds the counters of one local day.
type ActivityDay struct {
	Day           int64 `json:"day"`
	Logins        int64 `json:"logins"`
	UniquePlayers int64 `json:"uniquePlayers"`
	NewPlayers    int64 `json:"newPlayers"`
	PlaytimeMs    int64 `json:"playtimeMs"`
	PeakOnline    int64 `json:"peakOnline"`
	Punishments   int64 `json:"punishments"`
	Bans          int64 `json:"bans"`
	Mutes         int64 `json:"mutes"`
	Reports       int64 `json:"reports"`
}

// PlaytimeEntry is a player's playtime within the window.
type PlaytimeEntry struct {
	UUID       string `json:"uuid"`
	Name       string `json:"name"`
	PlaytimeMs int64  `json:"playtimeMs"`
	Sessions   int64  `json:"sessions"`
}

// ActivityEvent is an entry of the recent activity feed.
type ActivityEvent struct {
	// Kind is punishment, report, newPlayer or whitelist.
	Kind       string `json:"kind"`
	Time       *int64 `json:"time"`
	PlayerUUID string `json:"playerUuid"`
	PlayerName string `json:"playerName"`
	// Actor is the issuer, reporter or whoever added the whitelist entry.
	Actor string `json:"actor"`
	// Detail is the punishment type or the report status.
	Detail string `json:"detail"`
	Reason string `json:"reason"`
	// ID of the punishment or report.
	ID int64 `json:"id"`
}

// ActivityDayOptions are the windows the API accepts.
var ActivityDayOptions = []int{7, 14, 30, 90}

const (
	activityTTL       = time.Minute
	recentEvents      = 15
	maxSessionsScan   = 100_000
	activityTopPlayer = 5
)

type activityCache struct {
	mu      sync.Mutex
	entries map[int]Activity
}

// idiv is integer division in the store's dialect.
func (s *Store) idiv(expr string, n int64) string {
	if s.dialect == DialectSQLite {
		return "((" + expr + ") / " + strconv.FormatInt(n, 10) + ")"
	}
	return "((" + expr + ") DIV " + strconv.FormatInt(n, 10) + ")"
}

// Activity computes (or returns the cached) activity overview for the last
// days days. Day buckets use the store's time zone; a day after a DST switch
// is shifted by the hour of the switch, which is fine for a chart.
func (s *Store) Activity(ctx context.Context, days int) (Activity, error) {
	valid := false
	for _, d := range ActivityDayOptions {
		valid = valid || d == days
	}
	if !valid {
		days = 30
	}
	s.mu.Lock()
	if s.activity == nil {
		s.activity = &activityCache{entries: map[int]Activity{}}
	}
	cached, ok := s.activity.entries[days]
	s.mu.Unlock()
	if ok && s.now().UnixMilli()-cached.GeneratedAt < activityTTL.Milliseconds() {
		return cached, nil
	}
	a, err := s.computeActivity(ctx, days)
	if err != nil {
		return a, err
	}
	s.mu.Lock()
	s.activity.entries[days] = a
	s.mu.Unlock()
	return a, nil
}

func (s *Store) computeActivity(ctx context.Context, days int) (Activity, error) {
	now := s.now()
	first := s.dayStart(now).AddDate(0, 0, -(days - 1))
	from := first.UnixMilli()
	a := Activity{Days: days, From: from, Series: make([]ActivityDay, days), LoginsByHour: make([]int64, 24), TopPlaytime: []PlaytimeEntry{}, Recent: []ActivityEvent{}, GeneratedAt: now.UnixMilli()}
	for i := range a.Series {
		a.Series[i].Day = first.AddDate(0, 0, i).UnixMilli()
	}
	tables, err := s.Tables(ctx)
	if err != nil {
		return a, err
	}
	const day = int64(24 * time.Hour / time.Millisecond)
	bucket := func(col string) string { return s.idiv(col+" - ?", day) }
	// grouped counts per day: each query is a range on an indexed time column
	// (login_history.timestamp, player_sessions.start_time,
	// player_reports.report_time) or reads a small table (punishments)
	type grouped struct {
		table string
		query string
		apply func(d *ActivityDay, v [3]int64)
	}
	for _, g := range []grouped{
		{"login_history", "SELECT " + bucket("timestamp") + " AS b, COUNT(*), COUNT(DISTINCT player_uuid), 0 FROM login_history WHERE timestamp >= ? GROUP BY b",
			func(d *ActivityDay, v [3]int64) { d.Logins, d.UniquePlayers = v[0], v[1] }},
		{"player_sessions", "SELECT " + bucket("start_time") + " AS b, SUM(duration), 0, 0 FROM player_sessions WHERE start_time >= ? GROUP BY b",
			func(d *ActivityDay, v [3]int64) { d.PlaytimeMs = v[0] }},
		{"player_stats", "SELECT " + bucket("first_join") + " AS b, COUNT(*), 0, 0 FROM player_stats WHERE first_join >= ? GROUP BY b",
			func(d *ActivityDay, v [3]int64) { d.NewPlayers = v[0] }},
		{"player_reports", "SELECT " + bucket("report_time") + " AS b, COUNT(*), 0, 0 FROM player_reports WHERE report_time >= ? GROUP BY b",
			func(d *ActivityDay, v [3]int64) { d.Reports = v[0] }},
		{"punishments", "SELECT " + bucket("start_time") + " AS b, COUNT(*), SUM(CASE WHEN type = 'ban' THEN 1 ELSE 0 END), SUM(CASE WHEN type = 'mute' THEN 1 ELSE 0 END) FROM punishments WHERE start_time >= ? GROUP BY b",
			func(d *ActivityDay, v [3]int64) { d.Punishments, d.Bans, d.Mutes = v[0], v[1], v[2] }},
	} {
		if !tables[g.table] {
			continue
		}
		rows, err := s.db.QueryContext(ctx, g.query, from, from)
		if err != nil {
			return a, err
		}
		for rows.Next() {
			var b, v1, v2, v3 sql.NullInt64
			if err = rows.Scan(&b, &v1, &v2, &v3); err != nil {
				_ = rows.Close()
				return a, err
			}
			if b.Int64 >= 0 && b.Int64 < int64(days) {
				g.apply(&a.Series[b.Int64], [3]int64{v1.Int64, v2.Int64, v3.Int64})
			}
		}
		_ = rows.Close()
		if err = rows.Err(); err != nil {
			return a, err
		}
	}

	if tables["login_history"] {
		_, offset := now.In(s.loc).Zone()
		hour := s.idiv("timestamp + ?", int64(time.Hour/time.Millisecond))
		rows, err := s.db.QueryContext(ctx, "SELECT ("+hour+") % 24 AS h, COUNT(*) FROM login_history WHERE timestamp >= ? GROUP BY h", int64(offset)*1000, from)
		if err != nil {
			return a, err
		}
		for rows.Next() {
			var h, n sql.NullInt64
			if err = rows.Scan(&h, &n); err != nil {
				_ = rows.Close()
				return a, err
			}
			if h.Int64 >= 0 && h.Int64 < 24 {
				a.LoginsByHour[h.Int64] += n.Int64
			}
		}
		_ = rows.Close()
		if err = rows.Err(); err != nil {
			return a, err
		}
	}

	if tables["player_sessions"] {
		if err = s.peakOnline(ctx, &a, first, from, day); err != nil {
			return a, err
		}
		rows, err := s.db.QueryContext(ctx, "SELECT player_uuid, SUM(duration) AS d, COUNT(*) FROM player_sessions WHERE start_time >= ? GROUP BY player_uuid ORDER BY d DESC LIMIT ?", from, activityTopPlayer)
		if err != nil {
			return a, err
		}
		uuids := []string{}
		for rows.Next() {
			var e PlaytimeEntry
			var d, n sql.NullInt64
			if err = rows.Scan(&e.UUID, &d, &n); err != nil {
				_ = rows.Close()
				return a, err
			}
			e.PlaytimeMs, e.Sessions = d.Int64, n.Int64
			a.TopPlaytime = append(a.TopPlaytime, e)
			uuids = append(uuids, e.UUID)
		}
		_ = rows.Close()
		if err = rows.Err(); err != nil {
			return a, err
		}
		names, err := s.ResolveNames(ctx, uuids)
		if err != nil {
			return a, err
		}
		for i := range a.TopPlaytime {
			a.TopPlaytime[i].Name = names[a.TopPlaytime[i].UUID]
		}
	}

	recent, err := s.recentActivity(ctx, tables)
	if err != nil {
		return a, err
	}
	a.Recent = recent
	return a, nil
}

// peakOnline sweeps the finished sessions overlapping the window. Sessions
// are only written when a player leaves, so players online right now are
// not counted.
func (s *Store) peakOnline(ctx context.Context, a *Activity, first time.Time, from, day int64) error {
	// sessions that started up to a day before the window can still overlap it
	rows, err := s.db.QueryContext(ctx, "SELECT start_time, end_time FROM player_sessions WHERE start_time >= ? ORDER BY start_time LIMIT ?", from-day, maxSessionsScan)
	if err != nil {
		return err
	}
	type edge struct {
		at    int64
		delta int64
	}
	var edges []edge
	for rows.Next() {
		var st, et sql.NullInt64
		if err = rows.Scan(&st, &et); err != nil {
			_ = rows.Close()
			return err
		}
		start, end := NormalizeTime(st.Int64, s.loc), NormalizeTime(et.Int64, s.loc)
		if start == 0 || end <= start || end < from {
			continue
		}
		edges = append(edges, edge{start, 1}, edge{end, -1})
	}
	_ = rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	// ends before starts at the same instant: a reconnect is not two players
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].at != edges[j].at {
			return edges[i].at < edges[j].at
		}
		return edges[i].delta < edges[j].delta
	})
	cur := int64(0)
	for _, e := range edges {
		cur += e.delta
		if e.delta < 0 || e.at < from {
			continue
		}
		if i := s.dayIndex(first, e.at); i >= 0 && i < len(a.Series) && cur > a.Series[i].PeakOnline {
			a.Series[i].PeakOnline = cur
		}
		if cur > a.PeakOnline {
			at := e.at
			a.PeakOnline, a.PeakOnlineAt = cur, &at
		}
	}
	return nil
}

// recentActivity merges the newest punishments, reports, first joins and
// whitelist additions.
func (s *Store) recentActivity(ctx context.Context, tables map[string]bool) ([]ActivityEvent, error) {
	out := []ActivityEvent{}
	type source struct {
		table string
		query string
		kind  string
	}
	for _, src := range []source{
		{"punishments", "SELECT id, player_uuid, player_name, issuer_name, type, reason, start_time FROM punishments ORDER BY start_time DESC LIMIT ?", "punishment"},
		{"player_reports", "SELECT id, reported_uuid, reported_name, reporter_name, status, reason, report_time FROM player_reports ORDER BY report_time DESC LIMIT ?", "report"},
		{"player_stats", "SELECT 0, player_uuid, player_name, '', '', '', first_join FROM player_stats WHERE first_join IS NOT NULL ORDER BY first_join DESC LIMIT ?", "newPlayer"},
		{"proxy_whitelist", "SELECT id, player_uuid, player_name, added_by, '', '', added_at FROM proxy_whitelist ORDER BY added_at DESC LIMIT ?", "whitelist"},
	} {
		if !tables[src.table] {
			continue
		}
		rows, err := s.db.QueryContext(ctx, src.query, recentEvents)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			e := ActivityEvent{Kind: src.kind}
			var id, at sql.NullInt64
			var u, name, actor, detail, reason sql.NullString
			if err = rows.Scan(&id, &u, &name, &actor, &detail, &reason, &at); err != nil {
				_ = rows.Close()
				return out, err
			}
			e.ID, e.PlayerUUID, e.PlayerName, e.Actor, e.Detail, e.Reason, e.Time = id.Int64, u.String, name.String, actor.String, detail.String, reason.String, s.ts(at)
			if e.Kind == "report" && e.Detail == "" {
				e.Detail = "OPEN"
			}
			if e.Time != nil {
				out = append(out, e)
			}
		}
		_ = rows.Close()
		if err = rows.Err(); err != nil {
			return out, err
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return *out[i].Time > *out[j].Time })
	if len(out) > recentEvents {
		out = out[:recentEvents]
	}
	return out, nil
}
