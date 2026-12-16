package network

import "testing"

func TestConsoleText(t *testing.T) {
	for in, want := range map[string]string{
		// real Velocity 4.4.1 output around a BeaconLabsVelocity reply
		"\x1b[?2026h[13:45:52 INFO] [beaconlabsvelocity]: BeaconLabs servers: registered a -> 127.0.0.1:1": "[13:45:52 INFO] [beaconlabsvelocity]: BeaconLabs servers: registered a -> 127.0.0.1:1",
		"\x1b[?2026h\x1b[?1h\x1b=\x1b[?2004h>....\x1b[K[13:46:09 INFO] x: y\r":                             "[13:46:09 INFO] x: y",
		"\x1b[?2026l\x1b[?1h\x1b=\x1b[?2004h>....":                                                         "",
		">....\x1b[?2026l": "",
		"plain line":       "plain line",
		"\x1b[33;1m[12:00:00 WARN]: careful\x1b[m": "[12:00:00 WARN]: careful",
	} {
		if got := consoleText(in); got != want {
			t.Errorf("consoleText(%q) = %q, want %q", in, got, want)
		}
	}
}
