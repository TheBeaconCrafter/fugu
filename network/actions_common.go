package network

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"
)

// Shared parts of the software and plugin actions: restart policies, backups under .fugu/previous and undo.

// Restart policies.
const (
	RestartNone      = "none"
	RestartRestart   = "restart"
	RestartWhenEmpty = "when-empty"
)

var (
	// ArtifactsFor returns the artifact store actions use (tests replace it).
	ArtifactsFor = func(env *Env) *ArtifactStore { return DefaultArtifactStore(env.DB) }
	// CatalogFor returns the catalog actions use (tests replace it).
	CatalogFor = func(env *Env) *Catalog { return DefaultCatalog() }

	// StopTimeout is how long a step waits for a server to stop before killing it.
	StopTimeout = 2 * time.Minute
	// PowerPoll is how often a step checks whether a server stopped or emptied.
	PowerPoll = 2 * time.Second
	// DefaultWhenEmptyTimeout is how long when-empty waits for the last player to leave.
	DefaultWhenEmptyTimeout = time.Hour
)

// PreviousFolder holds what network steps replaced, per run: .fugu/previous/<timestamp>/<original path>.
const PreviousFolder = ".fugu/previous"

// RestartOptions is the restart part of upgrade requests.
type RestartOptions struct {
	// Restart is none (default), restart or when-empty.
	Restart string `json:"restart,omitempty"`
	// WhenEmptyTimeoutMinutes bounds the wait for when-empty (default 60, max 1440); the server restarts after it.
	WhenEmptyTimeoutMinutes int `json:"whenEmptyTimeoutMinutes,omitempty"`
}

func (o RestartOptions) validate() error {
	switch o.Restart {
	case "", RestartNone, RestartRestart, RestartWhenEmpty:
	default:
		return Invalid("restart must be none, restart or when-empty")
	}
	if o.WhenEmptyTimeoutMinutes < 0 || o.WhenEmptyTimeoutMinutes > 1440 {
		return Invalid("whenEmptyTimeoutMinutes must be between 0 and 1440")
	}
	return nil
}

func (o RestartOptions) policy() string {
	if o.Restart == "" {
		return RestartNone
	}
	return o.Restart
}

func (o RestartOptions) whenEmptyTimeout() time.Duration {
	if o.WhenEmptyTimeoutMinutes > 0 {
		return time.Duration(o.WhenEmptyTimeoutMinutes) * time.Minute
	}
	return DefaultWhenEmptyTimeout
}

// runningNote is what a plan says about a running server's files being replaced.
func runningNote(running bool, policy string) (string, *Change) {
	if !running {
		return "", nil
	}
	switch policy {
	case RestartRestart:
		return "The server is running: it is stopped before its files are replaced and started again afterwards.",
			&Change{Kind: "power", Summary: "stop, replace, start"}
	case RestartWhenEmpty:
		return "The server is running: the step waits until no player is online, then stops it, replaces the files and starts it again.",
			&Change{Kind: "power", Summary: "wait until empty, stop, replace, start"}
	}
	return "The server is running: its files are replaced while it runs and the change takes effect on its next restart.", nil
}

// stopForReplace stops a running server according to the policy. It returns whether the server was running.
func stopForReplace(ctx context.Context, env *Env, run *StepRun, serverID string, opts RestartOptions) (bool, error) {
	running, err := env.Servers.Running(ctx, serverID)
	if err != nil {
		return false, fmt.Errorf("checking whether the server runs: %w", err)
	}
	if !running {
		run.Logf("server is stopped")
		return false, nil
	}
	switch opts.policy() {
	case RestartNone:
		run.Logf("server is running; replacing files anyway (restart policy none: takes effect on the next restart)")
		return true, nil
	case RestartWhenEmpty:
		if err := waitEmpty(ctx, env, run, serverID, opts.whenEmptyTimeout()); err != nil {
			return true, err
		}
	}
	return true, stopServer(ctx, env, run, serverID)
}

func waitEmpty(ctx context.Context, env *Env, run *StepRun, serverID string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	logged := false
	for {
		q, err := env.Servers.Query(ctx, serverID)
		if err == nil && (!q.Online || q.Players == 0) {
			run.Logf("no players online")
			return nil
		}
		if time.Now().After(deadline) {
			run.Logf("still %d player(s) online after %s; restarting anyway", q.Players, timeout)
			return nil
		}
		if !logged {
			run.Logf("waiting until the server is empty (%d online, at most %s)", q.Players, timeout)
			logged = true
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(PowerPoll):
		}
	}
}

func stopServer(ctx context.Context, env *Env, run *StepRun, serverID string) error {
	run.Logf("stopping the server")
	if err := env.Servers.Power(ctx, serverID, "stop"); err != nil {
		return fmt.Errorf("stopping the server: %w", err)
	}
	deadline := time.Now().Add(StopTimeout)
	for {
		running, err := env.Servers.Running(ctx, serverID)
		if err == nil && !running {
			run.Logf("server stopped")
			return nil
		}
		if time.Now().After(deadline) {
			run.Logf("server did not stop within %s; killing it", StopTimeout)
			if err := env.Servers.Power(ctx, serverID, "kill"); err != nil {
				return fmt.Errorf("killing the server: %w", err)
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(PowerPoll):
		}
	}
}

// startAfterReplace starts the server again when it was running and the policy stopped it.
func startAfterReplace(ctx context.Context, env *Env, run *StepRun, serverID string, wasRunning bool, policy string) error {
	if !wasRunning || policy == RestartNone {
		return nil
	}
	run.Logf("starting the server")
	if err := env.Servers.Power(ctx, serverID, "start"); err != nil {
		return fmt.Errorf("starting the server: %w", err)
	}
	return nil
}

// fileUndo records how to roll a replacement back.
type fileUndo struct {
	ServerID string `json:"serverId"`
	// Moves are backups: From (under .fugu/previous) goes back to To.
	Moves []fileMove `json:"moves,omitempty"`
	// Created files are deleted on undo (unless a move restores them).
	Created []string `json:"created,omitempty"`
	// Vars are definition variables and their previous values.
	Vars   map[string]any `json:"vars,omitempty"`
	Policy string         `json:"policy"`
}

type fileMove struct {
	From string `json:"from"`
	To   string `json:"to"`
}

func backupPath(stamp, p string) string {
	return path.Join(PreviousFolder, stamp, p)
}

func runStamp(env *Env) string {
	return env.now().UTC().Format("20060102-150405")
}

// undoFiles rolls a fileUndo back: stops the server per policy, deletes created files, restores backups and
// variables, starts it again.
func undoFiles(ctx context.Context, env *Env, run *StepRun, raw json.RawMessage) error {
	var u fileUndo
	if err := json.Unmarshal(raw, &u); err != nil {
		return fmt.Errorf("reading undo data: %w", err)
	}
	opts := RestartOptions{Restart: u.Policy}
	if opts.policy() == RestartWhenEmpty {
		// a rollback does not wait for players
		opts.Restart = RestartRestart
	}
	wasRunning, err := stopForReplace(ctx, env, run, u.ServerID, opts)
	if err != nil {
		return err
	}
	for _, m := range u.Moves {
		if _, err := env.Files.Stat(ctx, u.ServerID, m.From); err != nil {
			return fmt.Errorf("the backup %s is gone: %w", m.From, err)
		}
	}
	restored := map[string]bool{}
	for _, m := range u.Moves {
		restored[m.To] = true
	}
	for _, c := range u.Created {
		if restored[c] {
			continue
		}
		if err := env.Files.Delete(ctx, u.ServerID, c); err != nil && !IsNotFound(err) {
			return fmt.Errorf("deleting %s: %w", c, err)
		}
		run.Logf("deleted %s", c)
	}
	for _, m := range u.Moves {
		// a move over a created file of the same name overwrites it
		if err := env.Files.Move(ctx, u.ServerID, m.From, m.To); err != nil {
			return fmt.Errorf("restoring %s: %w", m.To, err)
		}
		run.Logf("restored %s from %s", m.To, m.From)
	}
	if len(u.Vars) > 0 {
		if err := env.Servers.SetVariables(ctx, u.ServerID, u.Vars); err != nil {
			return fmt.Errorf("restoring variables: %w", err)
		}
		run.Logf("restored variables %s", strings.Join(sortedMapKeys(u.Vars), ", "))
	}
	InvalidateDetection(u.ServerID)
	return startAfterReplace(ctx, env, run, u.ServerID, wasRunning, opts.policy())
}

var reUnsafeFileChars = regexp.MustCompile(`[^A-Za-z0-9._+-]+`)

// safeJarName builds a file name like LuckPerms-5.4.145.jar.
func safeJarName(name, version string) string {
	base := reUnsafeFileChars.ReplaceAllString(strings.TrimSpace(name), "-")
	if v := reUnsafeFileChars.ReplaceAllString(strings.TrimSpace(version), "-"); v != "" {
		base += "-" + v
	}
	base = strings.Trim(base, "-.")
	if base == "" {
		base = "plugin"
	}
	return base + ".jar"
}

// planTargets resolves a selector over a fresh inventory.
func planTargets(ctx context.Context, env *Env, sel Selector) (*Inventory, []string, error) {
	if err := sel.Match.Validate(); err != nil {
		return nil, nil, err
	}
	inv, err := inventoryFor(ctx, env)
	if err != nil {
		return nil, nil, err
	}
	ids, missing := sel.Resolve(inv.Members, inv.GroupSpecs)
	if len(missing) > 0 {
		return nil, nil, Invalid("unknown servers or groups: %s", strings.Join(missing, ", "))
	}
	if len(ids) == 0 {
		return nil, nil, Invalid("the selection matches no server")
	}
	if err := checkScope(env, ids); err != nil {
		return nil, nil, err
	}
	return inv, ids, nil
}

// copyArtifact streams an artifact to a server file.
func copyArtifact(ctx context.Context, env *Env, store *ArtifactStore, sha, serverID, dest string) error {
	f, size, err := store.Open(sha)
	if err != nil {
		return err
	}
	defer f.Close()
	return env.Files.WriteFile(ctx, serverID, dest, f, size)
}

func dataString(step PlanStep, key string) string {
	if step.Data == nil {
		return ""
	}
	s, _ := step.Data[key].(string)
	return s
}
