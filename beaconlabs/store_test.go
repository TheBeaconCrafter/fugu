package beaconlabs_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/mattn/go-sqlite3"
	"github.com/pufferpanel/pufferpanel/v3/beaconlabs"
	"github.com/pufferpanel/pufferpanel/v3/beaconlabs/beaconlabstest"
)

var fixedNow = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

// stores returns a seeded store per available dialect: SQLite always, and
// MariaDB when BEACONLABS_TEST_MYSQL_DSN points at an empty database, e.g.
//
//	docker run -d --name bl-mariadb -e MARIADB_ROOT_PASSWORD=pw -e MARIADB_DATABASE=bl mariadb:11
//	BEACONLABS_TEST_MYSQL_DSN='root:pw@tcp(bl-mariadb:3306)/bl'
func stores(t *testing.T) map[string]*beaconlabs.Store {
	t.Helper()
	return storesWith(t, nil)
}

// storesWith is stores with extra rows inserted after the seed.
func storesWith(t *testing.T, extra func(db *sql.DB, now int64) error) map[string]*beaconlabs.Store {
	t.Helper()
	out := map[string]*beaconlabs.Store{}

	db, err := sql.Open("sqlite3", "file:"+filepath.Join(t.TempDir(), "bl.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err = beaconlabstest.Setup(db, "sqlite3", fixedNow.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if extra != nil {
		if err = extra(db, fixedNow.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	out["sqlite"] = beaconlabs.NewStore(db, beaconlabs.DialectSQLite).WithClock(func() time.Time { return fixedNow }, time.UTC)

	if dsn := os.Getenv("BEACONLABS_TEST_MYSQL_DSN"); dsn != "" {
		mdb, err := sql.Open("mysql", dsn)
		if err != nil {
			t.Fatal(err)
		}
		for _, table := range beaconlabs.KnownTables {
			if _, err = mdb.Exec("DROP TABLE IF EXISTS " + table); err != nil {
				t.Fatal(err)
			}
		}
		if err = beaconlabstest.Setup(mdb, "mysql", fixedNow.UnixMilli()); err != nil {
			t.Fatal(err)
		}
		if extra != nil {
			if err = extra(mdb, fixedNow.UnixMilli()); err != nil {
				t.Fatal(err)
			}
		}
		out["mariadb"] = beaconlabs.NewStore(mdb, beaconlabs.DialectMySQL).WithClock(func() time.Time { return fixedNow }, time.UTC)
	}
	t.Cleanup(func() {
		for _, s := range out {
			_ = s.Close()
		}
	})
	return out
}

func TestStore(t *testing.T) {
	for dialect, st := range stores(t) {
		t.Run(dialect, func(t *testing.T) {
			ctx := context.Background()
			all := beaconlabs.NewPage(100, 0)

			tables, err := st.Tables(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, tbl := range beaconlabs.KnownTables {
				if !tables[tbl] {
					t.Errorf("table %s not detected", tbl)
				}
			}

			t.Run("punishments", func(t *testing.T) {
				l, err := st.ListPunishments(ctx, beaconlabs.PunishmentFilter{}, all)
				if err != nil {
					t.Fatal(err)
				}
				if l.Total != 5 || len(l.Items) != 5 {
					t.Fatalf("total %d items %d", l.Total, len(l.Items))
				}
				if l.Items[0].Type != "mute" || l.Items[0].PlayerName != "Alice" {
					t.Errorf("newest first: %+v", l.Items[0])
				}
				active, err := st.ListPunishments(ctx, beaconlabs.PunishmentFilter{ActiveOnly: true}, all)
				if err != nil {
					t.Fatal(err)
				}
				// Bob's permanent ban and Alice's current mute; the expired mute is excluded
				if active.Total != 2 {
					t.Fatalf("active = %+v", active)
				}
				for _, p := range active.Items {
					if !p.Active {
						t.Errorf("effective active flag: %+v", p)
					}
					if p.Type == "ban" && (!p.Permanent || p.EndTime != nil) {
						t.Errorf("permanent ban: %+v", p)
					}
				}
				expired, _ := st.ListPunishments(ctx, beaconlabs.PunishmentFilter{Search: "caps"}, all)
				if expired.Total != 1 || expired.Items[0].Active || !expired.Items[0].StoredActive {
					t.Errorf("lazily expired row: %+v", expired)
				}
				charlie, _ := st.ListPunishments(ctx, beaconlabs.PunishmentFilter{PlayerUUID: beaconlabstest.Charlie, Type: "ban"}, all)
				want := time.Date(2025, 5, 3, 11, 36, 32, 0, time.UTC).UnixMilli()
				if charlie.Total != 1 || charlie.Items[0].EndTime == nil || *charlie.Items[0].EndTime != want {
					t.Errorf("legacy timestamp end_time: %+v", charlie.Items)
				}
				// LIKE wildcards in the search are literal
				pct, _ := st.ListPunishments(ctx, beaconlabs.PunishmentFilter{Search: "100%"}, all)
				if pct.Total != 1 {
					t.Errorf("escaped search: %d", pct.Total)
				}
				wild, _ := st.ListPunishments(ctx, beaconlabs.PunishmentFilter{Search: "%"}, all)
				if wild.Total != 1 {
					t.Errorf("%% must not match everything: %d", wild.Total)
				}
				inj, err := st.ListPunishments(ctx, beaconlabs.PunishmentFilter{Search: "' OR 1=1 --"}, all)
				if err != nil || inj.Total != 0 {
					t.Errorf("injection attempt: %+v %v", inj, err)
				}
				page, _ := st.ListPunishments(ctx, beaconlabs.PunishmentFilter{}, beaconlabs.NewPage(2, 4))
				if page.Total != 5 || len(page.Items) != 1 {
					t.Errorf("paging: %+v", page)
				}
			})

			t.Run("revoke and delete", func(t *testing.T) {
				l, _ := st.ListPunishments(ctx, beaconlabs.PunishmentFilter{Type: "mute", ActiveOnly: true}, all)
				if len(l.Items) != 1 {
					t.Fatalf("setup: %+v", l)
				}
				id := l.Items[0].ID
				if err := st.RevokePunishment(ctx, id); err != nil {
					t.Fatal(err)
				}
				p, err := st.GetPunishment(ctx, id)
				if err != nil || p.Active || p.StoredActive || p.EndTime == nil || *p.EndTime != fixedNow.UnixMilli() {
					t.Fatalf("revoked: %+v %v", p, err)
				}
				// revoking twice is fine, unknown ids are not
				if err = st.RevokePunishment(ctx, id); err != nil {
					t.Errorf("second revoke: %v", err)
				}
				if err = st.RevokePunishment(ctx, 99999); !errors.Is(err, beaconlabs.ErrNotFound) {
					t.Errorf("unknown revoke: %v", err)
				}
				kick, _ := st.ListPunishments(ctx, beaconlabs.PunishmentFilter{Type: "kick"}, all)
				if err = st.DeletePunishment(ctx, kick.Items[0].ID); err != nil {
					t.Fatal(err)
				}
				if _, err = st.GetPunishment(ctx, kick.Items[0].ID); !errors.Is(err, beaconlabs.ErrNotFound) {
					t.Errorf("deleted: %v", err)
				}
				if err = st.DeletePunishment(ctx, kick.Items[0].ID); !errors.Is(err, beaconlabs.ErrNotFound) {
					t.Errorf("delete twice: %v", err)
				}
			})

			t.Run("reports", func(t *testing.T) {
				l, err := st.ListReports(ctx, beaconlabs.ReportFilter{}, all)
				if err != nil || l.Total != 2 || l.Items[0].Status != "OPEN" {
					t.Fatalf("%+v %v", l, err)
				}
				open, _ := st.ListReports(ctx, beaconlabs.ReportFilter{Status: "RESOLVED"}, all)
				if open.Total != 1 || open.Items[0].ResolutionNote != "muted" || open.Items[0].ResolutionTime == nil {
					t.Errorf("resolved: %+v", open)
				}
				byPlayer, _ := st.ListReports(ctx, beaconlabs.ReportFilter{PlayerUUID: beaconlabstest.Alice}, all)
				if byPlayer.Total != 2 {
					t.Errorf("reporter filter: %d", byPlayer.Total)
				}
				r, err := st.GetReport(ctx, l.Items[0].ID)
				if err != nil || r.ReportedName != "Bob_99" || r.ServerName != "survival" {
					t.Errorf("get: %+v %v", r, err)
				}
				if _, err = st.GetReport(ctx, 4242); !errors.Is(err, beaconlabs.ErrNotFound) {
					t.Errorf("missing report: %v", err)
				}
				counts, _ := st.ReportCounts(ctx)
				if counts["OPEN"] != 1 || counts["RESOLVED"] != 1 || counts["REJECTED"] != 0 {
					t.Errorf("counts: %v", counts)
				}
			})

			t.Run("players", func(t *testing.T) {
				l, err := st.ListPlayers(ctx, "bob", "", all)
				if err != nil || l.Total != 1 || l.Items[0].LastProxy != "eu" {
					t.Fatalf("%+v %v", l, err)
				}
				byUUID, _ := st.ListPlayers(ctx, beaconlabstest.Alice, "", all)
				if byUUID.Total != 1 || byUUID.Items[0].TotalPlaytimeMs != 7_200_000 {
					t.Errorf("uuid search: %+v", byUUID)
				}
				top, _ := st.TopPlaytime(ctx, 1)
				if len(top) != 1 || top[0].Name != "Alice" {
					t.Errorf("top: %+v", top)
				}
				p, err := st.GetPlayer(ctx, beaconlabstest.Charlie)
				if err != nil || p.Name != "Charlie" {
					t.Errorf("profile fallback: %+v %v", p, err)
				}
				if _, err = st.GetPlayer(ctx, "99999999-9999-9999-9999-999999999999"); !errors.Is(err, beaconlabs.ErrNotFound) {
					t.Errorf("unknown player: %v", err)
				}
				uuid, err := st.ResolvePlayerName(ctx, "alice")
				if err != nil || uuid != beaconlabstest.Alice {
					t.Errorf("resolve: %s %v", uuid, err)
				}
				ips, _ := st.PlayerIPs(ctx, beaconlabstest.Alice, all)
				if ips.Total != 2 || ips.Items[0].IP != "198.51.100.7" {
					t.Errorf("ips: %+v", ips)
				}
				bobIPs, _ := st.PlayerIPs(ctx, beaconlabstest.Bob, all)
				if len(bobIPs.Items) != 1 || !bobIPs.Items[0].WasKicked {
					t.Errorf("was_kicked: %+v", bobIPs)
				}
				alts, _ := st.PlayersByIP(ctx, "198.51.100.7")
				if len(alts) != 2 {
					t.Errorf("alts: %+v", alts)
				}
				sessions, _ := st.PlayerSessions(ctx, beaconlabstest.Alice, all)
				if sessions.Total != 2 || sessions.Items[0].DurationMs != 3_600_000 {
					t.Errorf("sessions: %+v", sessions)
				}
				friends, err := st.PlayerFriends(ctx, beaconlabstest.Alice)
				if err != nil || len(friends) != 3 {
					t.Fatalf("friends: %+v %v", friends, err)
				}
				dirs := map[string]string{}
				for _, f := range friends {
					dirs[f.Name+"/"+f.Direction] = f.Status
				}
				if dirs["Bob_99/mutual"] != "accepted" || dirs["Charlie/incoming"] != "pending" || dirs["Charlie/outgoing"] != "pending" {
					t.Errorf("friend directions: %v", dirs)
				}
				settings, _ := st.PlayerSettings(ctx, beaconlabstest.Alice)
				if settings["msg"] != "friends_only" {
					t.Errorf("settings: %v", settings)
				}
			})

			t.Run("whitelist and legal", func(t *testing.T) {
				wl, err := st.ListWhitelist(ctx, "", all)
				if err != nil || wl.Total != 1 || wl.Items[0].PlayerName != "Alice" {
					t.Fatalf("%+v %v", wl, err)
				}
				legal, _ := st.LegalAcceptances(ctx, "", all)
				if legal.Total != 2 || legal.Items[0].PlayerName != "Bob_99" {
					t.Errorf("legal: %+v", legal)
				}
				n, err := st.ResetLegal(ctx, beaconlabstest.Bob)
				if err != nil || n != 1 {
					t.Errorf("reset one: %d %v", n, err)
				}
				n, err = st.ResetLegal(ctx, "")
				if err != nil || n != 1 {
					t.Errorf("reset all: %d %v", n, err)
				}
			})

			t.Run("anti-abuse", func(t *testing.T) {
				stats, err := st.AbuseStatus(ctx, 90)
				if err != nil {
					t.Fatal(err)
				}
				want := beaconlabs.AbuseStats{Total: 2, Whitelisted: 1, Blacklisted: 1, HighScore: 1, RequestsToday: 42, ForcedScreens: 1, ScreeningPass: 1}
				if stats != want {
					t.Errorf("stats %+v want %+v", stats, want)
				}
				bl, _ := st.ListAbuseIPs(ctx, beaconlabs.AbuseIPFilter{Kind: "blacklisted"}, all)
				if bl.Total != 1 || string(bl.Items[0].Data) != `{"countryCode":"DE","isp":"Example"}` {
					t.Errorf("blacklisted: %+v", bl)
				}
				wl, _ := st.ListAbuseIPs(ctx, beaconlabs.AbuseIPFilter{Kind: "whitelisted"}, all)
				if wl.Total != 1 || string(wl.Items[0].Data) != "null" {
					t.Errorf("invalid json must become null: %+v", wl)
				}
				flagged, err := st.FlaggedPlayers(ctx, 90, all)
				if err != nil || flagged.Total != 2 {
					t.Fatalf("flagged: %+v %v", flagged, err)
				}
				kicked := false
				for _, f := range flagged.Items {
					if f.Name == "Bob_99" && f.WasKicked && f.MaxScore == 95 {
						kicked = true
					}
				}
				if !kicked {
					t.Errorf("flagged items: %+v", flagged.Items)
				}
			})

			t.Run("metrics", func(t *testing.T) {
				m, err := st.Metrics(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if m.Players != 2 || m.UniqueLogins24h != 1 || m.UniqueLogins7d != 2 || m.Logins24h != 2 || m.NewPlayers7d != 1 ||
					m.Playtime7dMs != 3_600_000 || m.Playtime30dMs != 3_600_000 || m.ScreeningPass24h != 1 || m.ActiveBans != 1 || m.Whitelisted != 1 {
					t.Errorf("metrics: %+v", m)
				}
			})
		})
	}
}

func TestStoreMissingTables(t *testing.T) {
	db, err := sql.Open("sqlite3", "file:"+filepath.Join(t.TempDir(), "empty.db"))
	if err != nil {
		t.Fatal(err)
	}
	st := beaconlabs.NewStore(db, beaconlabs.DialectSQLite)
	defer st.Close()
	ctx := context.Background()
	if _, err = st.ListPunishments(ctx, beaconlabs.PunishmentFilter{}, beaconlabs.NewPage(0, 0)); !errors.Is(err, beaconlabs.ErrTableMissing) {
		t.Errorf("missing table: %v", err)
	}
	m, err := st.Metrics(ctx)
	if err != nil || m.Players != 0 {
		t.Errorf("metrics on empty db: %+v %v", m, err)
	}
	// player_stats without the later added last_proxy column
	if _, err = db.Exec("CREATE TABLE player_stats (player_uuid VARCHAR(36) PRIMARY KEY, player_name VARCHAR(16) NOT NULL, total_playtime BIGINT DEFAULT 0, first_join BIGINT, last_seen BIGINT)"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO player_stats VALUES ('11111111-1111-1111-1111-111111111111', 'Old', 5, 1, 2)"); err != nil {
		t.Fatal(err)
	}
	fresh := beaconlabs.NewStore(db, beaconlabs.DialectSQLite)
	l, err := fresh.ListPlayers(ctx, "", "name", beaconlabs.NewPage(10, 0))
	if err != nil || l.Total != 1 || l.Items[0].LastProxy != "" || l.Items[0].LastSeen == nil || *l.Items[0].LastSeen != 2000 {
		t.Errorf("old schema: %+v %v", l, err)
	}
}
