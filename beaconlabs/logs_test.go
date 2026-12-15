package beaconlabs

import (
	"bytes"
	"strings"
	"testing"
)

const sampleLog = "\x1b[0m[12:00:00 INFO]: Booting up Velocity 3.4.0...\r\n" +
	"[12:00:01 INFO] [beaconlabsvelocity]: Successfully connected to the database (db:3306/velocity_db)\n" +
	"[12:00:02 INFO] [luckperms]: Loading configuration...\n" +
	"[12:00:03 WARN] [beaconlabsvelocity]: Database is not connected. Report system will be disabled.\n" +
	"[12:00:04 ERROR] [BeaconLabsVelocity]: Failed to record punishment\n" +
	"java.sql.SQLException: boom\n" +
	"\tat org.bcnlab.beaconLabsVelocity.service.PunishmentService.punish(PunishmentService.java:170)\n" +
	"[12:00:05 INFO]: Console issued command\n" +
	"\tat not.ours\n" +
	"> [12:00:06 INFO] [beaconlabsvelocity]: \x1b[33mMaintenance mode is enabled\x1b[0m\n" +
	"[12:00:07 INFO] [beaconlabsvelocity]: BeaconLabsVelocity is initialized!\n"

func TestParsePluginLogs(t *testing.T) {
	all := ParsePluginLogs(sampleLog, LogFilter{})
	if len(all) != 5 {
		t.Fatalf("want 5 entries, got %d: %+v", len(all), all)
	}
	if all[0].Time != "12:00:01" || all[0].Level != "INFO" || !strings.HasPrefix(all[0].Message, "Successfully connected") {
		t.Errorf("first entry: %+v", all[0])
	}
	if all[2].Level != "ERROR" || !strings.Contains(all[2].Message, "\tat org.bcnlab") {
		t.Errorf("stack trace not attached: %+v", all[2])
	}
	if strings.Contains(all[2].Message, "not.ours") {
		t.Error("continuation of a foreign record attached to plugin record")
	}
	if all[3].Message != "Maintenance mode is enabled" {
		t.Errorf("ANSI / prompt not stripped: %q", all[3].Message)
	}

	tests := []struct {
		name string
		f    LogFilter
		want int
	}{
		{"warn and up", LogFilter{MinLevel: "warn"}, 2},
		{"error", LogFilter{MinLevel: "ERROR"}, 1},
		{"search", LogFilter{Search: "MAINTENANCE"}, 1},
		{"limit keeps newest", LogFilter{Limit: 2}, 2},
		{"bad level ignored", LogFilter{MinLevel: "loud"}, 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParsePluginLogs(sampleLog, tt.f)
			if len(got) != tt.want {
				t.Fatalf("want %d, got %d: %+v", tt.want, len(got), got)
			}
		})
	}
	if l := ParsePluginLogs(sampleLog, LogFilter{Limit: 1}); l[0].Message != "BeaconLabsVelocity is initialized!" {
		t.Errorf("limit should keep newest, got %+v", l)
	}
}

func TestCleanConsole(t *testing.T) {
	got := CleanConsole("\x1b[32m> hello\x1b[0m\r\n\n  \nworld\n")
	if len(got) != 2 || got[0] != "hello" || got[1] != "world" {
		t.Fatalf("got %q", got)
	}
}

func TestTailReader(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789"), 20000)
	got, truncated, err := TailReader(bytes.NewReader(data), 15)
	if err != nil || !truncated || string(got) != "567890123456789" {
		t.Fatalf("got %q %t %v", got, truncated, err)
	}
	got, truncated, err = TailReader(strings.NewReader("short"), 100)
	if err != nil || truncated || string(got) != "short" {
		t.Fatalf("got %q %t %v", got, truncated, err)
	}
}

func TestCleanRelativePath(t *testing.T) {
	ok := map[string]string{"plugins/BeaconLabsVelocity": "plugins/BeaconLabsVelocity", "logs/latest.log": "logs/latest.log", "a//b/./c": "a/b/c"}
	for in, want := range ok {
		got, err := CleanRelativePath(in)
		if err != nil || got != want {
			t.Errorf("CleanRelativePath(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "/etc/passwd", "../x", "a/../../x", "a/..", "a\\b", "a?b=1", "a\x00b", "a\nb", ".", "a%2e%2e"} {
		if _, err := CleanRelativePath(in); err == nil {
			t.Errorf("CleanRelativePath(%q) should fail", in)
		}
	}
	p, err := filePath("plugins/Beacon Labs/config.yml")
	if err != nil || p != "/file/plugins/Beacon%20Labs/config.yml" {
		t.Errorf("filePath = %q, %v", p, err)
	}
}
