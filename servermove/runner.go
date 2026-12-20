// Package servermove moves servers between nodes (docs/features/server-move.md).
//
// A move copies a server to another node through the daemons' backup endpoints and only then switches the panel
// over to the new node. The copy on the old node is kept, stopped and "parked" (autostart, restart and scheduled
// tasks off), next to the archive the move was made from. That copy is what makes a move reversible: a rollback
// switches the panel back to it without copying anything, even when the new node is down. Moving the server back
// with its current data is an ordinary move to the old node, which replaces the parked copy there.
//
// Until the switch, a failure undoes every change: the copy on the new node is removed, the old copy gets its
// flags and tasks back and is started again when it was running. The same undo runs after a panel restart that
// interrupted a move.
package servermove

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/backup/jobs"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/servers"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"gorm.io/gorm"
)

// Runner runs moves, rollbacks and clean-ups. Moves of different servers run in parallel; one server is never
// moved twice at once.
type Runner struct {
	DB *gorm.DB
	// NodeFor returns the daemon client of a node (replaced in tests).
	NodeFor func(node *models.Node) Node
	// Nodes returns the panel's nodes (replaced in tests).
	Nodes func() ([]*models.Node, error)
	Now   func() time.Time
	// PollInterval is how often a running archive or restore is checked.
	PollInterval time.Duration
	// ArchiveTimeout bounds the wait for an archive or a restore.
	ArchiveTimeout time.Duration
	// UndoTimeout bounds undoing a failed move.
	UndoTimeout time.Duration
	// ReconcileInterval is how often copies that could not be parked are parked again (0: never).
	ReconcileInterval time.Duration
	// StopTimeout is how long a server may take to stop before it is killed.
	StopTimeout time.Duration
	// RecoverWait is how long the undo of a move interrupted by a panel restart waits for its nodes to answer,
	// RecoverRetry how often it asks.
	RecoverWait  time.Duration
	RecoverRetry time.Duration
	// LockBackups keeps backups and restores of a server from running during a move (nil: no lock).
	LockBackups func(serverId string) (release func(), ok bool)

	mu      sync.Mutex
	wg      sync.WaitGroup
	ctx     context.Context
	cancel  context.CancelFunc
	started bool
}

// New returns a runner with production defaults.
func New(db *gorm.DB) *Runner {
	ctx, cancel := context.WithCancel(context.Background())
	return &Runner{
		DB: db,
		NodeFor: func(node *models.Node) Node {
			return NewNode(&services.Node{DB: db}, node)
		},
		Nodes:             (&services.Node{DB: db}).GetAll,
		Now:               time.Now,
		PollInterval:      3 * time.Second,
		ArchiveTimeout:    12 * time.Hour,
		UndoTimeout:       15 * time.Minute,
		ReconcileInterval: 5 * time.Minute,
		StopTimeout:       3 * time.Minute,
		RecoverWait:       30 * time.Minute,
		RecoverRetry:      30 * time.Second,
		LockBackups: func(serverId string) (func(), bool) {
			return jobs.Default(db).LockServer(serverId)
		},
		ctx:    ctx,
		cancel: cancel,
	}
}

var (
	defaultRunner   *Runner
	defaultRunnerMu sync.Mutex
)

// SetDefault installs the runner used by the API and the network screen.
func SetDefault(r *Runner) {
	defaultRunnerMu.Lock()
	defer defaultRunnerMu.Unlock()
	defaultRunner = r
}

// Default returns the runner used by the API, creating one if needed.
func Default(db *gorm.DB) *Runner {
	defaultRunnerMu.Lock()
	defer defaultRunnerMu.Unlock()
	if defaultRunner == nil {
		defaultRunner = New(db)
	}
	return defaultRunner
}

// Started returns the default runner when one was installed, nil otherwise.
func Started() *Runner {
	defaultRunnerMu.Lock()
	defer defaultRunnerMu.Unlock()
	return defaultRunner
}

// StopDefault stops the default runner, if any.
func StopDefault() {
	defaultRunnerMu.Lock()
	r := defaultRunner
	defaultRunnerMu.Unlock()
	if r != nil {
		r.Stop()
	}
}

// Start undoes moves a previous panel process left running and starts parking copies that could not be parked.
func (r *Runner) Start() error {
	r.mu.Lock()
	if r.started {
		r.mu.Unlock()
		return nil
	}
	r.started = true
	r.mu.Unlock()
	if err := r.RecoverInterrupted(); err != nil {
		return err
	}
	if r.ReconcileInterval > 0 {
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			t := time.NewTicker(r.ReconcileInterval)
			defer t.Stop()
			for {
				select {
				case <-r.ctx.Done():
					return
				case <-t.C:
					r.ParkStaleCopies(r.ctx)
				}
			}
		}()
	}
	return nil
}

// Stop cancels running moves (they undo what they changed) and waits for them.
func (r *Runner) Stop() {
	r.cancel()
	r.wg.Wait()
}

// Wait waits for running moves (tests).
func (r *Runner) Wait() {
	r.wg.Wait()
}

func (r *Runner) moves() *services.ServerMoves {
	return &services.ServerMoves{DB: r.DB}
}

// node returns a node of the panel by id (0 is the local node).
func (r *Runner) node(id uint) (*models.Node, error) {
	nodes, err := r.Nodes()
	if err != nil {
		return nil, err
	}
	for _, n := range nodes {
		if n.ID == id {
			return n, nil
		}
	}
	return nil, pufferpanel.ErrNodeInvalid
}

// progress is what a move or rollback changed so far, stored with the move so it can be undone after a failure or
// a panel restart.
type progress struct {
	// SourceParked: the source copy's flags and tasks were turned off.
	SourceParked bool `json:"sourceParked,omitempty"`
	// SourceStopped: the move stopped the source copy.
	SourceStopped bool `json:"sourceStopped,omitempty"`
	// Archive is the archive made on the source node.
	Archive string `json:"archive,omitempty"`
	// TargetCreated: the move created the server on the target node.
	TargetCreated bool `json:"targetCreated,omitempty"`
	// TargetUnparked: the target copy got the flags and tasks back.
	TargetUnparked bool `json:"targetUnparked,omitempty"`
	// TargetFiles are archives the move stored on the target node.
	TargetFiles []string `json:"targetFiles,omitempty"`
	// CopiedBackups are the server's backups copied to the target node.
	CopiedBackups []string `json:"copiedBackups,omitempty"`
	// Replaced is the move whose old copy on the target node this move removed.
	Replaced uint `json:"replaced,omitempty"`
}

// run is one running move or rollback.
type moveRun struct {
	r        *Runner
	m        *models.ServerMove
	p        progress
	src, dst Node
	// flags and sched are what the copy that becomes live gets.
	flags Flags
	sched servers.SchedulerState
	// autoStart: start on the new node when the server was running.
	autoStart bool
	// release ends the moving mark and the backup lock.
	release func()
	// keepProxies skips AfterSwitch.
	keepProxies bool
	lastSave    time.Time
}

const maxLogLines = 300

func (run *moveRun) logf(format string, args ...interface{}) {
	line := run.r.Now().UTC().Format(time.RFC3339) + " " + fmt.Sprintf(format, args...)
	lines := []string{}
	if run.m.Log != "" {
		lines = strings.Split(run.m.Log, "\n")
	}
	lines = append(lines, line)
	if len(lines) > maxLogLines {
		lines = append(lines[:1], lines[len(lines)-maxLogLines+1:]...)
	}
	run.m.Log = strings.Join(lines, "\n")
	logging.Info.Printf("server move %d (%s): %s", run.m.ID, run.m.ServerID, fmt.Sprintf(format, args...))
}

func (run *moveRun) warn(format string, args ...interface{}) {
	msg := fmt.Sprintf(format, args...)
	run.m.AddWarning(msg)
	run.logf("warning: %s", msg)
}

// stage records the step the move enters, unless the move was cancelled (the panel stops).
func (run *moveRun) stage(ctx context.Context, name, format string, args ...interface{}) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("cancelled before %s: %w", name, err)
	}
	run.step(name, format, args...)
	return nil
}

// step records the step the move is in.
func (run *moveRun) step(name, format string, args ...interface{}) {
	run.m.Step = name
	run.logf(format, args...)
	run.save()
}

func (run *moveRun) save() {
	if data, err := json.Marshal(run.p); err == nil {
		run.m.Progress = string(data)
	}
	run.lastSave = run.r.Now()
	if err := run.r.moves().Save(run.m); err != nil {
		logging.Error.Printf("saving server move %d: %s", run.m.ID, err)
	}
}

func (run *moveRun) finish(err error) {
	now := run.r.Now().UTC()
	run.m.FinishedAt = &now
	if err != nil {
		run.m.Status = models.ServerMoveStatusFailed
		run.m.Error = err.Error()
		run.logf("failed: %s", err)
	} else {
		run.m.Status = models.ServerMoveStatusSuccess
	}
	run.save()
}

// launch runs fn in the background; a failure before the switch is undone, then the locks are released.
func (r *Runner) launch(run *moveRun, fn func(ctx context.Context, run *moveRun) error) {
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer run.release()
		var err error
		func() {
			defer func() {
				if rec := recover(); rec != nil {
					err = fmt.Errorf("internal error: %v", rec)
				}
			}()
			err = fn(r.ctx, run)
		}()
		if err != nil && run.m.SwitchedAt == nil {
			run.undo()
		}
		run.finish(err)
	}()
}

// lock marks the server as moving and stops backups of it from starting.
func (r *Runner) lock(serverId string) (func(), error) {
	release, ok := services.MarkServerMoving(serverId)
	if !ok {
		return nil, pufferpanel.ErrMoveRunning
	}
	// checked after the mark: whatever starts on the server later sees the mark (see Busy)
	if reason := busy(serverId); reason != "" {
		release()
		return nil, pufferpanel.ErrMoveNotPossible(reason)
	}
	if r.LockBackups != nil {
		unlock, ok := r.LockBackups(serverId)
		if !ok {
			release()
			return nil, pufferpanel.ErrBackupJobRunning
		}
		return func() { unlock(); release() }, nil
	}
	return release, nil
}

func (r *Runner) sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// waitArchive waits until a backup or restore on a Fugu daemon finished.
func (r *Runner) waitArchive(ctx context.Context, n Node, serverId, op, fileName string) (jobs.ArchiveState, error) {
	ctx, cancel := context.WithTimeout(ctx, r.ArchiveTimeout)
	defer cancel()
	missing := 0
	for {
		s, err := n.BackupState(ctx, serverId, op, fileName)
		if err != nil {
			return s, fmt.Errorf("checking the %s: %w", op, err)
		}
		switch s.State {
		case servers.BackupStateDone:
			return s, nil
		case servers.BackupStateFailed:
			if s.Error == "" {
				s.Error = "unknown error"
			}
			return s, fmt.Errorf("the %s failed on the node: %s", op, s.Error)
		case servers.BackupStateMissing:
			missing++
			if missing > 3 {
				return s, fmt.Errorf("the %s archive %s does not exist on the node", op, fileName)
			}
		}
		if err = r.sleep(ctx, r.PollInterval); err != nil {
			return s, fmt.Errorf("waiting for the %s: %w", op, err)
		}
	}
}

// flagsOf returns the flags of a definition.
func flagsOf(def *pufferpanel.Server) Flags {
	return Flags{
		AutoStart:             def.Execution.AutoStart,
		AutoRestartOnCrash:    def.Execution.AutoRestartFromCrash,
		AutoRestartOnGraceful: def.Execution.AutoRestartFromGraceful,
	}
}

// park keeps a stopped copy from starting by itself: no autostart, no restart, no scheduled task. The scheduler
// settings stay.
func park(ctx context.Context, n Node, serverId string, sched servers.SchedulerState) error {
	if err := n.SetFlags(ctx, serverId, Flags{}); err != nil {
		return fmt.Errorf("turning off autostart: %w", err)
	}
	empty := servers.SchedulerState{Tasks: map[string]pufferpanel.Task{}, Timezone: sched.Timezone,
		ConcurrentLimit: sched.ConcurrentLimit, LimitMode: sched.LimitMode}
	if err := n.SetScheduler(ctx, serverId, empty); err != nil {
		return fmt.Errorf("pausing scheduled tasks: %w", err)
	}
	return nil
}

// unpark gives a copy its flags and scheduled tasks back.
func unpark(ctx context.Context, n Node, serverId string, flags Flags, sched servers.SchedulerState) error {
	if sched.Tasks == nil {
		sched.Tasks = map[string]pufferpanel.Task{}
	}
	if err := n.SetScheduler(ctx, serverId, sched); err != nil {
		return fmt.Errorf("restoring scheduled tasks: %w", err)
	}
	if err := n.SetFlags(ctx, serverId, flags); err != nil {
		return fmt.Errorf("restoring autostart: %w", err)
	}
	return nil
}

// stored decodes the flags and tasks saved with a move.
func stored(m *models.ServerMove) (Flags, servers.SchedulerState, error) {
	var f Flags
	st := servers.SchedulerState{Tasks: map[string]pufferpanel.Task{}}
	if m.Flags == "" {
		return f, st, errors.New("the move did not record the server's flags")
	}
	if err := json.Unmarshal([]byte(m.Flags), &f); err != nil {
		return f, st, err
	}
	if m.Scheduler != "" {
		if err := json.Unmarshal([]byte(m.Scheduler), &st); err != nil {
			return f, st, err
		}
	}
	if st.Tasks == nil {
		st.Tasks = map[string]pufferpanel.Task{}
	}
	return f, st, nil
}

func (run *moveRun) remember(flags Flags, sched servers.SchedulerState) {
	run.flags, run.sched = flags, sched
	if data, err := json.Marshal(flags); err == nil {
		run.m.Flags = string(data)
	}
	if data, err := json.Marshal(sched); err == nil {
		run.m.Scheduler = string(data)
	}
}

// supports checks that a node can take part in a move. A nil error with ok false means it lacks a feature.
func supports(ctx context.Context, n Node) (ok bool, err error) {
	features, err := n.Features(ctx)
	if err != nil {
		return false, err
	}
	backups, move := false, false
	for _, f := range features {
		backups = backups || f == FeatureFuguBackups
		move = move || f == FeatureFuguMove
	}
	return backups && move, nil
}

// archiveExt returns the extension of an archive name ("x.tar.gz" -> "tar.gz").
func archiveExt(name string) string {
	for _, f := range servers.BackupFormats {
		if strings.HasSuffix(name, "."+f) {
			return f
		}
	}
	return servers.DefaultBackupFormat
}

// isNotFound reports a daemon 404 (or a missing server).
func isNotFound(err error) bool {
	return jobs.IsNotFound(err) || errors.Is(err, gorm.ErrRecordNotFound)
}

// stopServer asks a server to stop and waits up to StopTimeout for it, then kills it. It returns once the server
// no longer runs.
func (r *Runner) stopServer(ctx context.Context, n Node, id string, logf func(format string, args ...interface{})) error {
	if err := n.Stop(ctx, id); err != nil {
		return err
	}
	if r.waitStopped(ctx, n, id, r.StopTimeout) {
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	logf("the server did not stop within %s, killing it", r.StopTimeout)
	if err := n.Kill(ctx, id); err != nil {
		return fmt.Errorf("killing it: %w", err)
	}
	if !r.waitStopped(ctx, n, id, 30*time.Second) {
		if err := ctx.Err(); err != nil {
			return err
		}
		return errors.New("it still runs after it was killed")
	}
	return nil
}

// waitStopped polls until the server does not run (true) or the time is up (false).
func (r *Runner) waitStopped(ctx context.Context, n Node, id string, limit time.Duration) bool {
	deadline := time.Now().Add(limit)
	for {
		running, err := n.Running(ctx, id)
		if err == nil && !running {
			return true
		}
		if ctx.Err() != nil || !time.Now().Before(deadline) {
			return false
		}
		if r.sleep(ctx, r.PollInterval) != nil {
			return false
		}
	}
}

var (
	// Busy reports why other work on a server rules out a move right now ("" when nothing does). The network
	// screen sets it (a teardown running). Work that starts later must check services.IsServerMoving after
	// marking itself, so that one of the two always sees the other.
	Busy func(serverId string) string
	// AfterSwitch runs once the panel switched a server to another node (move or rollback), before the server
	// starts there: the network screen points the proxies at the new address. Its error is a warning of the
	// move; it never undoes the move.
	AfterSwitch func(ctx context.Context, m *models.ServerMove, logf func(format string, args ...interface{})) error
)

func busy(serverId string) string {
	if Busy == nil {
		return ""
	}
	return Busy(serverId)
}

func (r *Runner) afterSwitch(ctx context.Context, run *moveRun) {
	if AfterSwitch == nil || run.keepProxies {
		return
	}
	defer func() {
		if p := recover(); p != nil {
			run.warn("updating the proxies failed: %v", p)
		}
	}()
	if err := AfterSwitch(ctx, run.m, run.logf); err != nil {
		run.warn("updating the proxies failed: %s", err)
	}
	run.save()
}
