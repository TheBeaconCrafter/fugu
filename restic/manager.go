package restic

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Run statuses (daemon and panel).
const (
	StatusRunning   = "running"
	StatusSuccess   = "success"
	StatusWarning   = "warning"
	StatusFailed    = "failed"
	StatusCancelled = "cancelled"
)

// Run phases.
const (
	PhaseInit   = "init"
	PhaseBackup = "backup"
	PhaseForget = "forget"
	PhaseDone   = "done"
)

// RunStatus is a run as GET /daemon/restic/runs/:id reports it. It never contains secrets.
type RunStatus struct {
	ID         string     `json:"id"`
	Label      string     `json:"label,omitempty"`
	Repository string     `json:"repository"`
	Status     string     `json:"status"`
	Phase      string     `json:"phase"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	DurationMs int64      `json:"durationMs"`
	// Progress is the latest backup progress.
	Progress *Progress `json:"progress,omitempty"`
	// Summary is set after the backup finished.
	Summary  *Summary      `json:"summary,omitempty"`
	Forget   *ForgetResult `json:"forget,omitempty"`
	ExitCode int           `json:"exitCode"`
	Error    string        `json:"error,omitempty"`
	// Log is the run log (only in GET /daemon/restic/runs/:id).
	Log []string `json:"log,omitempty"`
}

// Capabilities is GET /daemon/restic/capabilities.
type Capabilities struct {
	Restic        Tool   `json:"restic"`
	Rclone        Tool   `json:"rclone"`
	ServersFolder string `json:"serversFolder"`
	// User is the system user restic runs as (the daemon's user).
	User string `json:"user"`
}

// Tool is a program found (or not) on the node.
type Tool struct {
	Found   bool   `json:"found"`
	Path    string `json:"path,omitempty"`
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`
}

const (
	maxLogLines = 1000
	maxLogLine  = 2000
	keepRuns    = 20
)

// Manager runs restic on the daemon, one run per repository at a time, and keeps the last runs in memory.
type Manager struct {
	// ResticBinary and RcloneBinary are looked up on PATH (tests use fakes).
	ResticBinary  string
	RcloneBinary  string
	ServersFolder func() string
	// TempDir holds rclone config files while a run uses them ("" = os.TempDir()).
	TempDir string
	// Environ is the inherited environment (default os.Environ).
	Environ func() []string
	// CancelGrace is how long restic gets after SIGINT before it is killed.
	CancelGrace time.Duration

	mu   sync.Mutex
	runs map[string]*run
	wg   sync.WaitGroup
}

type run struct {
	mu      sync.Mutex
	status  RunStatus
	log     []string
	secrets []string
	cancel  context.CancelFunc
	done    chan struct{}
}

// NewManager creates a manager with the default binaries.
func NewManager(serversFolder func() string) *Manager {
	return &Manager{ResticBinary: "restic", RcloneBinary: "rclone", ServersFolder: serversFolder, CancelGrace: 30 * time.Second}
}

func (m *Manager) environ() []string {
	if m.Environ != nil {
		return m.Environ()
	}
	return os.Environ()
}

func (r *run) logf(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.appendLocked(line)
}

func (r *run) appendLocked(line string) {
	for _, s := range r.secrets {
		if s != "" {
			line = strings.ReplaceAll(line, s, "***")
		}
	}
	if len(line) > maxLogLine {
		line = line[:maxLogLine] + "…"
	}
	line = time.Now().UTC().Format("15:04:05") + " " + line
	if len(r.log) >= maxLogLines {
		r.log = append(r.log[1:], line)
		return
	}
	r.log = append(r.log, line)
}

func (r *run) snapshot(withLog bool) RunStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.status
	if s.FinishedAt == nil {
		s.DurationMs = time.Since(s.StartedAt).Milliseconds()
	}
	if s.Progress != nil {
		p := *s.Progress
		s.Progress = &p
	}
	if withLog {
		s.Log = append([]string{}, r.log...)
	} else {
		s.Log = nil
	}
	return s
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Start validates the request and starts a run in the background.
func (m *Manager) Start(req RunRequest) (RunStatus, error) {
	spec, err := req.Spec.Normalize()
	if err != nil {
		return RunStatus{}, err
	}
	if err = ValidateEnv(req.Env); err != nil {
		return RunStatus{}, err
	}
	if req.Password == "" {
		return RunStatus{}, Invalid("the repository password is required")
	}
	folder := ""
	if m.ServersFolder != nil {
		folder = m.ServersFolder()
	}
	if folder, err = CleanAbs(folder, "servers folder"); err != nil {
		return RunStatus{}, err
	}
	if len(spec.Paths) == 0 {
		spec.Paths = []string{folder}
	}
	if err = spec.CheckPaths(folder); err != nil {
		return RunStatus{}, err
	}
	if req.Forget != nil {
		if err = ValidateRetention(*req.Forget); err != nil {
			return RunStatus{}, err
		}
	}
	req.Spec = spec
	bin, err := exec.LookPath(m.ResticBinary)
	if err != nil {
		return RunStatus{}, ErrResticMissing
	}

	m.mu.Lock()
	if m.runs == nil {
		m.runs = map[string]*run{}
	}
	for _, r := range m.runs {
		r.mu.Lock()
		busy := r.status.Status == StatusRunning && r.status.Repository == spec.Repository
		r.mu.Unlock()
		if busy {
			m.mu.Unlock()
			return RunStatus{}, ErrRunning
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &run{
		status:  RunStatus{ID: newID(), Label: req.Label, Repository: spec.Repository, Status: StatusRunning, Phase: PhaseBackup, StartedAt: time.Now().UTC()},
		secrets: secretsOf(&req),
		cancel:  cancel,
		done:    make(chan struct{}),
	}
	m.runs[r.status.ID] = r
	m.pruneLocked()
	m.mu.Unlock()

	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer close(r.done)
		defer cancel()
		m.execute(ctx, bin, &req, r)
	}()
	return r.snapshot(false), nil
}

func secretsOf(req *RunRequest) []string {
	s := []string{req.Password}
	for _, v := range req.Env {
		if len(v) >= 4 {
			s = append(s, v)
		}
	}
	return s
}

// pruneLocked forgets the oldest finished runs beyond keepRuns.
func (m *Manager) pruneLocked() {
	if len(m.runs) <= keepRuns {
		return
	}
	type entry struct {
		id string
		at time.Time
	}
	var finished []entry
	for id, r := range m.runs {
		r.mu.Lock()
		if r.status.Status != StatusRunning {
			finished = append(finished, entry{id, r.status.StartedAt})
		}
		r.mu.Unlock()
	}
	sort.Slice(finished, func(i, j int) bool { return finished[i].at.Before(finished[j].at) })
	for i := 0; i < len(m.runs)-keepRuns && i < len(finished); i++ {
		delete(m.runs, finished[i].id)
	}
}

func (m *Manager) finish(r *run, status string, exitCode int, errMsg string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now().UTC()
	r.status.Status = status
	r.status.Phase = PhaseDone
	r.status.ExitCode = exitCode
	r.status.Error = errMsg
	r.status.FinishedAt = &now
	r.status.DurationMs = now.Sub(r.status.StartedAt).Milliseconds()
	if errMsg != "" {
		r.appendLocked(status + ": " + errMsg)
	} else {
		r.appendLocked(status)
	}
}

func (m *Manager) execute(ctx context.Context, bin string, req *RunRequest, r *run) {
	cfgFile := ""
	if req.RcloneConfig != "" {
		f, err := WriteRcloneConfig(m.TempDir, req.RcloneConfig)
		if err != nil {
			m.finish(r, StatusFailed, 0, "writing the rclone config: "+err.Error())
			return
		}
		cfgFile = f
		defer os.Remove(f)
	}
	env := Environment(m.environ(), req, cfgFile)

	if req.Init {
		r.mu.Lock()
		r.status.Phase = PhaseInit
		r.mu.Unlock()
		code, out, err := m.exec(ctx, bin, env, []string{"cat", "config"}, nil, r, false)
		if err != nil && ctx.Err() == nil {
			if code == 10 || strings.Contains(out, "does not exist") || strings.Contains(out, "Is there a repository at the following location?") {
				r.logf("the repository does not exist, initializing it")
				code, _, err = m.exec(ctx, bin, env, []string{"init"}, nil, r, true)
				if err != nil {
					m.failed(ctx, r, code, "restic init: "+errText(code, err))
					return
				}
			} else {
				m.failed(ctx, r, code, "checking the repository: "+errText(code, err))
				return
			}
		}
	}

	r.mu.Lock()
	r.status.Phase = PhaseBackup
	r.mu.Unlock()
	r.logf("restic %s", strings.Join(BackupArgs(req.Spec), " "))
	code, _, err := m.exec(ctx, bin, env, BackupArgs(req.Spec), func(line string) {
		ev := ParseBackupLine(line)
		r.mu.Lock()
		if ev.Progress != nil {
			r.status.Progress = ev.Progress
		}
		if ev.Summary != nil {
			r.status.Summary = ev.Summary
		}
		if ev.Log != "" {
			r.appendLocked(ev.Log)
		}
		r.mu.Unlock()
	}, r, true)
	warning := ""
	if err != nil {
		if code == 3 {
			warning = ExitMessage(3)
		} else {
			m.failed(ctx, r, code, errText(code, err))
			return
		}
	}

	if req.Forget != nil && !req.Forget.IsZero() {
		r.mu.Lock()
		r.status.Phase = PhaseForget
		r.mu.Unlock()
		args := ForgetArgs(req.Spec, *req.Forget)
		r.logf("restic %s", strings.Join(args, " "))
		fcode, _, ferr := m.exec(ctx, bin, env, args, func(line string) {
			if res, ok := ParseForgetLine(line); ok {
				r.mu.Lock()
				r.status.Forget = &res
				r.appendLocked(fmt.Sprintf("forget: kept %d, removed %d snapshot(s)", res.Kept, res.Removed))
				r.mu.Unlock()
				return
			}
			if s := strings.TrimSpace(line); s != "" {
				r.logf("%s", s)
			}
		}, r, true)
		if ferr != nil {
			if ctx.Err() != nil {
				m.finish(r, StatusCancelled, fcode, "cancelled")
				return
			}
			msg := "the backup succeeded, but forget/prune failed: " + errText(fcode, ferr)
			if warning != "" {
				msg = warning + "; " + msg
			}
			m.finish(r, StatusWarning, fcode, msg)
			return
		}
	}
	if warning != "" {
		m.finish(r, StatusWarning, 3, warning)
		return
	}
	m.finish(r, StatusSuccess, 0, "")
}

func (m *Manager) failed(ctx context.Context, r *run, code int, msg string) {
	if ctx.Err() != nil {
		m.finish(r, StatusCancelled, code, "cancelled")
		return
	}
	m.finish(r, StatusFailed, code, msg)
}

func errText(code int, err error) string {
	if code > 0 {
		return ExitMessage(code)
	}
	return err.Error()
}

// exec runs restic with args. Stdout lines go to onStdout (nil: collected and returned). Stderr is logged when
// logStderr is set and returned either way. The exit code is 0 or the process's code (-1 when it did not start).
func (m *Manager) exec(ctx context.Context, bin string, env, args []string, onStdout func(string), r *run, logStderr bool) (int, string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	cmd.Dir = os.TempDir()
	cmd.Cancel = func() error {
		// restic removes its lock on SIGINT
		return cmd.Process.Signal(syscall.SIGINT)
	}
	cmd.WaitDelay = m.CancelGrace
	if cmd.WaitDelay <= 0 {
		cmd.WaitDelay = 30 * time.Second
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return -1, "", err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return -1, "", err
	}
	if err = cmd.Start(); err != nil {
		return -1, "", err
	}
	var collected bytes.Buffer
	var cmu sync.Mutex
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		scanLines(stdout, func(line string) {
			if onStdout != nil {
				onStdout(line)
				return
			}
			cmu.Lock()
			if collected.Len() < 64*1024 {
				collected.WriteString(line + "\n")
			}
			cmu.Unlock()
		})
	}()
	go func() {
		defer wg.Done()
		scanLines(stderr, func(line string) {
			cmu.Lock()
			if collected.Len() < 64*1024 {
				collected.WriteString(line + "\n")
			}
			cmu.Unlock()
			if logStderr && strings.TrimSpace(line) != "" {
				r.logf("%s", line)
			}
		})
	}()
	wg.Wait()
	err = cmd.Wait()
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
		if code < 0 {
			code = 130
		}
	} else if err != nil {
		code = -1
	}
	return code, collected.String(), err
}

// Get returns a run, with its log when withLog.
func (m *Manager) Get(id string, withLog bool) (RunStatus, error) {
	m.mu.Lock()
	r, ok := m.runs[id]
	m.mu.Unlock()
	if !ok {
		return RunStatus{}, ErrRunNotFound
	}
	return r.snapshot(withLog), nil
}

// List returns the runs, newest first, without logs.
func (m *Manager) List() []RunStatus {
	m.mu.Lock()
	list := make([]RunStatus, 0, len(m.runs))
	for _, r := range m.runs {
		list = append(list, r.snapshot(false))
	}
	m.mu.Unlock()
	sort.Slice(list, func(i, j int) bool { return list[i].StartedAt.After(list[j].StartedAt) })
	return list
}

// Cancel stops a running run (restic gets SIGINT, then is killed after CancelGrace).
func (m *Manager) Cancel(id string) (RunStatus, error) {
	m.mu.Lock()
	r, ok := m.runs[id]
	m.mu.Unlock()
	if !ok {
		return RunStatus{}, ErrRunNotFound
	}
	if r.snapshot(false).Status != StatusRunning {
		return RunStatus{}, ErrNotRunning
	}
	r.logf("cancel requested")
	r.cancel()
	return r.snapshot(false), nil
}

// Wait blocks until the run finished or ctx ends (tests).
func (m *Manager) Wait(ctx context.Context, id string) (RunStatus, error) {
	m.mu.Lock()
	r, ok := m.runs[id]
	m.mu.Unlock()
	if !ok {
		return RunStatus{}, ErrRunNotFound
	}
	select {
	case <-r.done:
	case <-ctx.Done():
		return r.snapshot(true), ctx.Err()
	}
	return r.snapshot(true), nil
}

// Stop cancels every run and waits for them (shutdown).
func (m *Manager) Stop() {
	m.mu.Lock()
	for _, r := range m.runs {
		r.cancel()
	}
	m.mu.Unlock()
	m.wg.Wait()
}

// Capabilities reports whether restic and rclone are installed and their versions.
func (m *Manager) Capabilities(ctx context.Context) Capabilities {
	c := Capabilities{Restic: m.tool(ctx, m.ResticBinary), Rclone: m.tool(ctx, m.RcloneBinary)}
	if m.ServersFolder != nil {
		c.ServersFolder = m.ServersFolder()
	}
	if u := os.Getenv("USER"); u != "" {
		c.User = u
	} else {
		c.User = fmt.Sprintf("uid %d", os.Getuid())
	}
	return c
}

func (m *Manager) tool(ctx context.Context, name string) Tool {
	p, err := exec.LookPath(name)
	if err != nil {
		return Tool{Found: false, Error: name + " not found on PATH"}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, p, "version")
	cmd.Env = Environment(m.environ(), &RunRequest{}, "")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	if err = cmd.Run(); err != nil {
		return Tool{Found: true, Path: p, Error: "could not run " + name + " version: " + err.Error()}
	}
	return Tool{Found: true, Path: p, Version: ParseVersion(out.String())}
}
