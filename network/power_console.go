package network

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Console and power helpers shared by access, spin-up, teardown and power actions.

// Timing knobs, shortened by tests.
var (
	// consoleWait is how long a command's console output is collected when no success line is expected.
	consoleWait = 3 * time.Second
	// consoleReplyTimeout is how long a command waits for an expected reply line.
	consoleReplyTimeout = 15 * time.Second
	// pollInterval is the console, status and query poll interval.
	pollInterval = 500 * time.Millisecond
	// queryTimeout is how long a started server may take until its query answers.
	queryTimeout = 5 * time.Minute
	// stopTimeout is how long a stop may take before the server is killed.
	stopTimeout = 90 * time.Second
	// emptyPollInterval is how often "when empty" waits ask for the player count.
	emptyPollInterval = 15 * time.Second
	// sleep waits, replaceable in tests.
	sleep = func(ctx context.Context, d time.Duration) error {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			return nil
		}
	}
)

// consoleErrorLine matches console lines that mean a command failed.
var consoleErrorLine = regexp.MustCompile(`(?i)(unknown command|unknown or incomplete command|\berror\b|exception|not enough arguments|invalid usage)`)

// CommandResult is what a console command printed.
type CommandResult struct {
	Command string
	Output  string
}

// runCommand sends a console command and collects the output printed after it. With want set, it waits (up to
// consoleReplyTimeout) for a line containing want and fails on a line containing fail or an error line; without
// want it collects for consoleWait and fails on error lines.
func runCommand(ctx context.Context, env *Env, serverID, command, want, fail string) (CommandResult, error) {
	res := CommandResult{Command: command}
	_, epoch, err := env.Servers.Console(ctx, serverID, 0)
	if err != nil {
		return res, fmt.Errorf("reading the console of %s: %w", serverID, err)
	}
	if err = env.Servers.SendCommand(ctx, serverID, command); err != nil {
		return res, fmt.Errorf("sending %q: %w", command, err)
	}
	wait := consoleWait
	if want != "" {
		wait = consoleReplyTimeout
	}
	deadline := time.Now().Add(wait)
	var out strings.Builder
	for {
		data, next, err := env.Servers.Console(ctx, serverID, epoch)
		if err != nil {
			return res, fmt.Errorf("reading the console of %s: %w", serverID, err)
		}
		epoch = next
		out.Write(data)
		res.Output = out.String()
		for _, line := range strings.Split(res.Output, "\n") {
			switch {
			case fail != "" && strings.Contains(line, fail):
				return res, fmt.Errorf("%q failed: %s", command, strings.TrimSpace(line))
			case want != "" && strings.Contains(line, want):
				return res, nil
			case consoleErrorLine.MatchString(line) && (want == "" || !strings.Contains(line, want)):
				return res, fmt.Errorf("%q failed: %s", command, strings.TrimSpace(line))
			}
		}
		if time.Now().After(deadline) {
			if want != "" {
				return res, fmt.Errorf("no reply to %q within %s (expected %q)", command, wait, want)
			}
			return res, nil
		}
		if err := sleep(ctx, pollInterval); err != nil {
			return res, err
		}
	}
}

// waitQuery waits until a server's query answers.
func waitQuery(ctx context.Context, env *Env, serverID string, timeout time.Duration) (QueryResult, error) {
	deadline := time.Now().Add(timeout)
	for {
		q, err := env.Servers.Query(ctx, serverID)
		if err == nil && q.Online {
			return q, nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return q, fmt.Errorf("the server did not answer within %s: %w", timeout, err)
			}
			return q, fmt.Errorf("the server did not answer within %s", timeout)
		}
		if err := sleep(ctx, pollInterval); err != nil {
			return q, err
		}
	}
}

// stopServer stops a server and waits until it stopped, killing it after stopTimeout.
func stopServer(ctx context.Context, env *Env, serverID string, logf func(string, ...any)) error {
	running, err := env.Servers.Running(ctx, serverID)
	if err != nil {
		return err
	}
	if !running {
		return nil
	}
	if err = env.Servers.Power(ctx, serverID, "stop"); err != nil {
		return err
	}
	deadline := time.Now().Add(stopTimeout)
	for {
		running, err = env.Servers.Running(ctx, serverID)
		if err == nil && !running {
			return nil
		}
		if time.Now().After(deadline) {
			logf("still running after %s, killing it", stopTimeout)
			return env.Servers.Power(ctx, serverID, "kill")
		}
		if err := sleep(ctx, pollInterval); err != nil {
			return err
		}
	}
}

// waitEmpty waits until a server's query reports no players (or it stops answering), at most timeout.
func waitEmpty(ctx context.Context, env *Env, serverID string, timeout time.Duration, logf func(string, ...any)) error {
	deadline := time.Now().Add(timeout)
	for {
		q, err := env.Servers.Query(ctx, serverID)
		if err == nil && (!q.Online || q.Players == 0) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("still %d player(s) online after %s", q.Players, timeout)
		}
		logf("%d player(s) online, waiting", q.Players)
		if err := sleep(ctx, emptyPollInterval); err != nil {
			return err
		}
	}
}

var (
	fileLocksMu sync.Mutex
	fileLocks   = map[string]*sync.Mutex{}
)

// lockFile serialises read-modify-write of one file of one server across steps and jobs (two spin-ups editing
// the same proxy's velocity.toml). Call the returned func to unlock.
func lockFile(serverID, path string) func() {
	key := serverID + "\x00" + path
	fileLocksMu.Lock()
	l, ok := fileLocks[key]
	if !ok {
		l = &sync.Mutex{}
		fileLocks[key] = l
	}
	fileLocksMu.Unlock()
	l.Lock()
	return l.Unlock
}

// timed logs how long a step took.
func timed(run *StepRun) func() {
	start := time.Now()
	return func() {
		run.Logf("took %s", time.Since(start).Round(10*time.Millisecond))
	}
}
