package beaconlabs

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func bp(b bool) *bool { return &b }

func TestBuildCommand(t *testing.T) {
	tests := []struct {
		name    string
		action  Action
		want    string
		wantErr error
	}{
		{"ban timed", Action{Action: ActionBan, Player: "Alice", Duration: "7d", Reason: "Griefing spawn"}, "ban Alice 7d Griefing spawn", nil},
		{"ban permanent alias", Action{Action: ActionBan, Player: "Alice", Duration: "perma"}, "ban Alice permanent", nil},
		{"ban month", Action{Action: ActionBan, Player: "Alice", Duration: "1mo"}, "ban Alice 1mo", nil},
		{"ban bad duration would be permanent in plugin", Action{Action: ActionBan, Player: "Alice", Duration: "7days"}, "", ErrInvalidDuration},
		{"ban empty duration", Action{Action: ActionBan, Player: "Alice"}, "", ErrInvalidDuration},
		{"ban zero duration", Action{Action: ActionBan, Player: "Alice", Duration: "0m"}, "", ErrInvalidDuration},
		{"ban newline injection", Action{Action: ActionBan, Player: "Alice", Duration: "1h", Reason: "x\nshutdown"}, "", ErrInvalidText},
		{"ban player with space", Action{Action: ActionBan, Player: "Alice end", Duration: "1h"}, "", ErrInvalidPlayer},
		{"mute bedrock player", Action{Action: ActionMute, Player: ".Steve_1", Duration: "10m"}, "mute .Steve_1 10m", nil},
		{"kick no reason", Action{Action: ActionKick, Player: "Bob"}, "kick Bob", nil},
		{"kick reason too long", Action{Action: ActionKick, Player: "Bob", Reason: strings.Repeat("a", 256)}, "", ErrInvalidText},
		{"warn", Action{Action: ActionWarn, Player: "Bob", ReasonKey: "Spam"}, "warn Bob spam", nil},
		{"warn bad key", Action{Action: ActionWarn, Player: "Bob", ReasonKey: "spam me"}, "", ErrInvalidReason},
		{"unban", Action{Action: ActionUnban, Player: "Bob"}, "unban Bob", nil},
		{"unmute", Action{Action: ActionUnmute, Player: "Bob"}, "unmute Bob", nil},
		{"clear", Action{Action: ActionClearPunishments, Player: "Bob"}, "cpunish Bob", nil},
		{"report status", Action{Action: ActionReportStatus, ReportID: 12, Status: "resolved", Reason: "banned"}, "reports status 12 RESOLVED banned", nil},
		{"report status invalid", Action{Action: ActionReportStatus, ReportID: 12, Status: "DONE"}, "", ErrInvalidStatus},
		{"report status no id", Action{Action: ActionReportStatus, Status: "OPEN"}, "", ErrNotFound},
		{"whitelist add", Action{Action: ActionWhitelistAdd, Player: "Bob"}, "proxywhitelist add Bob", nil},
		{"whitelist remove", Action{Action: ActionWhitelistRemove, Player: "Bob"}, "proxywhitelist remove Bob", nil},
		{"whitelist on", Action{Action: ActionWhitelistToggle, Enabled: bp(true)}, "proxywhitelist on", nil},
		{"whitelist missing flag", Action{Action: ActionWhitelistToggle}, "", ErrInvalidSettings},
		{"maintenance off", Action{Action: ActionMaintenance, Enabled: bp(false)}, "maintenance off", nil},
		{"feather debug", Action{Action: ActionFeatherDebug, Enabled: bp(true)}, "featherdebug on", nil},
		{"broadcast", Action{Action: ActionBroadcast, Reason: "&aRestart in 5 minutes"}, "broadcast &aRestart in 5 minutes", nil},
		{"broadcast empty", Action{Action: ActionBroadcast}, "", ErrInvalidText},
		{"send all", Action{Action: ActionSend, Player: "*", Server: "lobby"}, "send * lobby", nil},
		{"send bad server", Action{Action: ActionSend, Player: "Bob", Server: "lobby;stop"}, "", ErrInvalidServer},
		{"proxy transfer", Action{Action: ActionProxyTransfer, Player: "Bob", Server: "eu"}, "proxies send Bob eu", nil},
		{"serverguard reload", Action{Action: ActionServerGuardReload}, "serverguard reload", nil},
		{"velocity reload", Action{Action: ActionReloadProxy}, "velocity reload", nil},
		{"aa whitelist ip", Action{Action: ActionAntiAbuseWhitelist, IP: "203.0.113.5"}, "aa whitelist 203.0.113.5 true", nil},
		{"aa blacklist remove player", Action{Action: ActionAntiAbuseBlacklist, Player: "Bob", Enabled: bp(false)}, "aa blacklist Bob false", nil},
		{"aa ipv6 unsupported", Action{Action: ActionAntiAbuseBlacklist, IP: "2001:db8::1"}, "", ErrInvalidIP},
		{"aa mode", Action{Action: ActionAntiAbuseMode, Mode: "Attack"}, "aa mode attack", nil},
		{"aa mode invalid", Action{Action: ActionAntiAbuseMode, Mode: "panic"}, "", ErrInvalidMode},
		{"screen clean ip", Action{Action: ActionScreenClean, IP: "198.51.100.7"}, "screen clean 198.51.100.7", nil},
		{"screen force", Action{Action: ActionScreenForce, Player: "Bob"}, "screen force Bob", nil},
		{"unknown", Action{Action: "op"}, "", ErrUnknownAction},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := BuildCommand(tt.action)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("want error %v, got %v (%q)", tt.wantErr, err, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error %v", err)
			}
			if got != tt.want {
				t.Fatalf("want %q, got %q", tt.want, got)
			}
		})
	}
}

func TestEveryActionIsBuildable(t *testing.T) {
	for _, a := range Actions {
		_, err := BuildCommand(Action{Action: a})
		if errors.Is(err, ErrUnknownAction) {
			t.Errorf("action %s is listed but not implemented", a)
		}
	}
}

func TestValidators(t *testing.T) {
	names := map[string]bool{"Alice": true, "a": true, "Bob_99": true, ".bedrock": true, "*geyser": true, "toolongname_12345": false, "bad-name": false, "": false, "a b": false, "ä": false}
	for n, want := range names {
		if got := ValidPlayerName(n); got != want {
			t.Errorf("ValidPlayerName(%q) = %t", n, got)
		}
	}
	uuids := map[string]bool{"11111111-1111-1111-1111-111111111111": true, "1111111111111111111111111111111": false, "11111111-1111-1111-1111-11111111111g": false, "../etc/passwd": false}
	for u, want := range uuids {
		if got := ValidUUID(u); got != want {
			t.Errorf("ValidUUID(%q) = %t", u, got)
		}
	}
	for in, want := range map[string]string{"10M": "10m", " 2h ": "2h", "P": "permanent", "500ms": "500ms", "30s": "30s", "1y": "1y"} {
		got, err := NormalizeDuration(in)
		if err != nil || got != want {
			t.Errorf("NormalizeDuration(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "-1d", "1w", "d", "1.5h", "01h", "9999999999d"} {
		if _, err := NormalizeDuration(in); err == nil {
			t.Errorf("NormalizeDuration(%q) should fail", in)
		}
	}
	for in, ok := range map[string]bool{"hello": true, "tab\there": false, "line sep": false, "": true} {
		_, err := CleanText(in, false)
		if (err == nil) != ok {
			t.Errorf("CleanText(%q) err=%v", in, err)
		}
	}
	if !ValidIPv4("1.2.3.4") || ValidIPv4("1.2.3") || ValidIPv4("::1") || !ValidIP("::1") {
		t.Error("IP validation")
	}
}

func TestNormalizeTime(t *testing.T) {
	loc := time.UTC
	tests := []struct {
		in   int64
		want int64
	}{
		{0, 0},
		{-1, 0},
		{1_700_000_000_000, 1_700_000_000_000},
		{1_700_000_000, 1_700_000_000_000},
		{20250503113632, time.Date(2025, 5, 3, 11, 36, 32, 0, time.UTC).UnixMilli()},
	}
	for _, tt := range tests {
		if got := NormalizeTime(tt.in, loc); got != tt.want {
			t.Errorf("NormalizeTime(%d) = %d, want %d", tt.in, got, tt.want)
		}
	}
}

func TestLiveQueries(t *testing.T) {
	seen := map[string]bool{}
	for _, q := range LiveQueries {
		if seen[q.Name] {
			t.Errorf("duplicate live query %s", q.Name)
		}
		seen[q.Name] = true
		got, ok := FindLiveQuery(q.Name)
		if !ok || got.Command != q.Command {
			t.Errorf("FindLiveQuery(%q) = %v, %v", q.Name, got, ok)
		}
		if strings.ContainsAny(q.Command, "\r\n") {
			t.Errorf("live query %s has a multi-line command", q.Name)
		}
	}
	for _, name := range []string{"", "ban", "plist", "../x", "players "} {
		if _, ok := FindLiveQuery(name); ok {
			t.Errorf("FindLiveQuery(%q) should fail", name)
		}
	}
}
