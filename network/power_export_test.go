package network

import (
	"testing"
	"time"
)

// FastTimings shortens console, poll and wait timings for a test.
func FastTimings(t *testing.T) {
	prev := []time.Duration{consoleWait, consoleReplyTimeout, pollInterval, queryTimeout, StopTimeout, PowerPoll, killWait}
	consoleWait, consoleReplyTimeout, pollInterval = 20*time.Millisecond, 300*time.Millisecond, time.Millisecond
	queryTimeout, StopTimeout, PowerPoll = 300*time.Millisecond, 100*time.Millisecond, time.Millisecond
	killWait = 300 * time.Millisecond
	t.Cleanup(func() {
		consoleWait, consoleReplyTimeout, pollInterval = prev[0], prev[1], prev[2]
		queryTimeout, StopTimeout, PowerPoll = prev[3], prev[4], prev[5]
		killWait = prev[6]
	})
}
