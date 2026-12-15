package beaconlabs_test

import (
	"context"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/beaconlabs"
	bt "github.com/pufferpanel/pufferpanel/v3/beaconlabs/beaconlabstest"
)

func TestParseIPInfo(t *testing.T) {
	info := beaconlabs.ParseIPInfo(bt.AbuseIPDBResponse)
	if info.CountryCode != "NL" || info.CountryName != "Netherlands" || info.ISP != "Example Hosting B.V." || info.Domain != "example-hosting.nl" ||
		info.UsageType != "Data Center/Web Hosting/Transit" || info.TotalReports != 412 || info.DistinctUsers != 96 || info.IsTor ||
		info.LastReportedAt != "2026-12-14T21:03:11+00:00" || len(info.Hostnames) != 1 {
		t.Errorf("info = %+v", info)
	}
	if len(info.Reports) != 2 || info.Reports[0].Comment != "SSH brute force" || len(info.Reports[0].Categories) != 2 || info.Reports[0].CountryCode != "DE" {
		t.Errorf("reports = %+v", info.Reports)
	}
	// a bare object (older rows, the test seed) and junk
	if flat := beaconlabs.ParseIPInfo(`{"countryCode":"DE","isp":"Example","isTor":true}`); flat.CountryCode != "DE" || flat.ISP != "Example" || !flat.IsTor {
		t.Errorf("flat = %+v", flat)
	}
	for _, junk := range []string{"", "not json", "{}", `{"data":null}`, `[1]`, `{"data":"x"}`} {
		j := beaconlabs.ParseIPInfo(junk)
		if j.CountryCode != "" || j.Hostnames == nil || j.Reports == nil {
			t.Errorf("%q = %+v", junk, j)
		}
	}
	long := `{"data":{"reports":[{"comment":"` + strings.Repeat("ä", 400) + `"}]}}`
	if c := beaconlabs.ParseIPInfo(long).Reports[0].Comment; len([]rune(c)) != 301 {
		t.Errorf("comment not shortened: %d runes", len([]rune(c)))
	}
}

func TestInsights(t *testing.T) {
	for dialect, st := range storesWith(t, bt.SeedInsights) {
		t.Run(dialect, func(t *testing.T) {
			ctx := context.Background()

			t.Run("legal names from stats", func(t *testing.T) {
				l, err := st.LegalAcceptances(ctx, "", beaconlabs.NewPage(50, 0))
				if err != nil {
					t.Fatal(err)
				}
				names := map[string]string{}
				for _, a := range l.Items {
					names[a.PlayerUUID] = a.PlayerName
				}
				if names[bt.Dave] != "Dave" || names[bt.Alice] != "Alice" {
					t.Errorf("names = %v", names)
				}
			})

			t.Run("resolve names", func(t *testing.T) {
				n, err := st.ResolveNames(ctx, []string{bt.Alice, strings.ToUpper(bt.Dave), bt.Erin, bt.Charlie, "99999999-9999-9999-9999-999999999999", "nope", "' OR 1=1"})
				if err != nil {
					t.Fatal(err)
				}
				if n[bt.Alice] != "Alice" || n[bt.Dave] != "Dave" || n[bt.Erin] != "Erin" || n[bt.Charlie] != "Charlie" || len(n) != 4 {
					t.Errorf("names = %v", n)
				}
				empty, err := st.ResolveNames(ctx, nil)
				if err != nil || len(empty) != 0 {
					t.Errorf("empty: %v %v", empty, err)
				}
			})

			t.Run("player details", func(t *testing.T) {
				d, err := st.PlayerDetails(ctx, bt.Alice)
				if err != nil {
					t.Fatal(err)
				}
				if len(d.KnownNames) != 1 || d.KnownNames[0].Name != "Alice" {
					t.Errorf("names = %+v", d.KnownNames)
				}
				s := d.Sessions
				if s.Days != 30 || s.Count != 1 || s.TotalMs != 3_600_000 || s.LongestMs != 3_600_000 || s.AverageMs != 3_600_000 || len(s.PerDayMs) != 30 || s.PerDayMs[27] != 3_600_000 || s.LastStart == nil {
					t.Errorf("sessions = %+v", s)
				}
				if d.Logins30d != 2 || d.LastLogin == nil || d.PunishmentCounts["mute"] != 2 || d.ReportsBy != 2 || d.ReportsAgainst != 0 || d.Friends != 1 {
					t.Errorf("details = %+v", d)
				}
				if d.ScreeningPasses != 1 || d.ScreeningForced {
					t.Errorf("screening = %+v", d)
				}
				bob, err := st.PlayerDetails(ctx, bt.Bob)
				if err != nil {
					t.Fatal(err)
				}
				if !bob.ScreeningForced || bob.ReportsAgainst != 1 || bob.PunishmentCounts["ban"] != 1 || bob.Sessions.Count != 0 {
					t.Errorf("bob = %+v", bob)
				}
			})

			t.Run("alts", func(t *testing.T) {
				alts, err := st.PlayerAlts(ctx, bt.Alice)
				if err != nil {
					t.Fatal(err)
				}
				byName := map[string]beaconlabs.Alt{}
				for _, a := range alts {
					byName[a.Name] = a
				}
				bob, dave := byName["Bob_99"], byName["Dave"]
				if len(alts) != 2 || !bob.Banned || len(bob.SharedIPs) != 1 || bob.SharedIPs[0] != "198.51.100.7" || bob.LastSeen == nil {
					t.Errorf("alts = %+v", alts)
				}
				if dave.Banned || len(dave.SharedIPs) != 1 || dave.SharedIPs[0] != "192.0.2.44" {
					t.Errorf("dave = %+v", dave)
				}
				none, err := st.PlayerAlts(ctx, bt.Charlie)
				if err != nil || len(none) != 0 {
					t.Errorf("charlie: %v %v", none, err)
				}
			})

			t.Run("player ips with cache info", func(t *testing.T) {
				l, err := st.PlayerIPs(ctx, bt.Alice, beaconlabs.NewPage(50, 0))
				if err != nil {
					t.Fatal(err)
				}
				byIP := map[string]beaconlabs.IPEntry{}
				for _, e := range l.Items {
					byIP[e.IP] = e
				}
				if c := byIP["192.0.2.44"].Cached; c == nil || c.ConfidenceScore != 87 || c.Info.ISP != "Example Hosting B.V." {
					t.Errorf("192.0.2.44 = %+v", c)
				}
				if c := byIP["198.51.100.7"].Cached; c == nil || !c.Blacklisted || c.Info.CountryCode != "DE" {
					t.Errorf("198.51.100.7 = %+v", c)
				}
				if c := byIP["203.0.113.5"].Cached; c == nil || !c.Whitelisted || c.Info.CountryCode != "" {
					t.Errorf("203.0.113.5 = %+v", c)
				}
			})

			t.Run("ip detail", func(t *testing.T) {
				d, err := st.IPDetail(ctx, "192.0.2.44")
				if err != nil {
					t.Fatal(err)
				}
				if d.Cached == nil || d.Cached.ConfidenceScore != 87 || d.Cached.Info.CountryName != "Netherlands" || len(d.Cached.Info.Reports) != 2 || string(d.Data) == "null" {
					t.Errorf("cached = %+v", d.Cached)
				}
				if len(d.Players) != 2 || d.Players[0].Name != "Dave" || d.Players[1].Name != "Alice" || d.Players[0].Uses != 1 || d.Players[0].LastSeen == nil {
					t.Errorf("players = %+v", d.Players)
				}
				if d.ScreeningPasses != 1 {
					t.Errorf("screening = %d", d.ScreeningPasses)
				}
				kicked, err := st.IPDetail(ctx, "198.51.100.7")
				if err != nil {
					t.Fatal(err)
				}
				for _, p := range kicked.Players {
					if p.Name == "Bob_99" && (!p.WasKicked || !p.Banned) {
						t.Errorf("bob on blocked ip = %+v", p)
					}
				}
				unknown, err := st.IPDetail(ctx, "10.9.9.9")
				if err != nil || unknown.Cached != nil || len(unknown.Players) != 0 || string(unknown.Data) != "null" {
					t.Errorf("unknown = %+v %v", unknown, err)
				}
			})

			t.Run("abuse ip list parses info", func(t *testing.T) {
				l, err := st.ListAbuseIPs(ctx, beaconlabs.AbuseIPFilter{Search: "192.0.2"}, beaconlabs.NewPage(10, 0))
				if err != nil {
					t.Fatal(err)
				}
				if len(l.Items) != 1 || l.Items[0].Info.CountryCode != "NL" || l.Items[0].Info.TotalReports != 412 {
					t.Errorf("items = %+v", l.Items)
				}
			})

			t.Run("activity", func(t *testing.T) {
				a, err := st.Activity(ctx, 30)
				if err != nil {
					t.Fatal(err)
				}
				if a.Days != 30 || len(a.Series) != 30 || len(a.LoginsByHour) != 24 {
					t.Fatalf("shape: %+v", a)
				}
				d27, d28, d29 := a.Series[27], a.Series[28], a.Series[29]
				if d27.PlaytimeMs != 7_200_000 || d27.PeakOnline != 2 || d27.Logins != 1 || d27.NewPlayers != 1 || d27.Reports != 1 {
					t.Errorf("two days ago = %+v", d27)
				}
				if d28.NewPlayers != 1 || d28.Bans != 1 || d28.Punishments != 1 {
					t.Errorf("yesterday = %+v", d28)
				}
				if d29.Logins != 2 || d29.UniquePlayers != 1 || d29.Punishments != 2 || d29.Mutes != 1 {
					t.Errorf("today = %+v", d29)
				}
				if a.Series[19].Bans != 1 || a.Series[20].Punishments != 1 || a.Series[26].Mutes != 1 || a.Series[24].Reports != 1 {
					t.Errorf("older days: %+v", a.Series[19:27])
				}
				sum := int64(0)
				for _, n := range a.LoginsByHour {
					sum += n
				}
				// fixedNow is 12:00 UTC; Alice logged in seconds before it
				if sum != 4 || a.LoginsByHour[11] != 2 {
					t.Errorf("by hour = %v", a.LoginsByHour)
				}
				if a.PeakOnline != 2 || a.PeakOnlineAt == nil {
					t.Errorf("peak = %d", a.PeakOnline)
				}
				if len(a.TopPlaytime) != 2 || a.TopPlaytime[0].PlaytimeMs != 3_600_000 || a.TopPlaytime[0].Name == "" {
					t.Errorf("top = %+v", a.TopPlaytime)
				}
				if len(a.Recent) == 0 || len(a.Recent) > 15 || a.Recent[0].Kind != "punishment" || a.Recent[0].PlayerName != "Alice" {
					t.Errorf("recent = %+v", a.Recent)
				}
				for i := 1; i < len(a.Recent); i++ {
					if *a.Recent[i].Time > *a.Recent[i-1].Time {
						t.Errorf("recent not newest first at %d", i)
					}
				}
				again, _ := st.Activity(ctx, 30)
				if again.GeneratedAt != a.GeneratedAt {
					t.Error("activity should be cached")
				}
				if odd, _ := st.Activity(ctx, 13); odd.Days != 30 {
					t.Errorf("invalid window = %d days", odd.Days)
				}
				if week, _ := st.Activity(ctx, 7); len(week.Series) != 7 || week.Series[4].PeakOnline != 2 {
					t.Errorf("week = %+v", week.Series)
				}
			})
		})
	}
}
