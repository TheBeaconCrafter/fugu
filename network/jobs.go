package network

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
)

type gormDB = gorm.DB

// Action is one kind of network job (software-upgrade, config-apply, spinup, ...).
type Action interface {
	// Name is the action's API name.
	Name() string
	// Plan computes what a request would do, without changing anything.
	Plan(ctx context.Context, env *Env, req json.RawMessage) (*Plan, error)
	// RunStep executes one step of a plan. undo describes how to roll the step back (nil: it cannot be).
	RunStep(ctx context.Context, env *Env, run *StepRun) (undo json.RawMessage, err error)
	// UndoStep rolls a finished step back with the undo data RunStep returned.
	UndoStep(ctx context.Context, env *Env, run *StepRun, undo json.RawMessage) error
}

// StepRun is the context of one running step.
type StepRun struct {
	JobID   uint
	Step    PlanStep
	Request json.RawMessage
	// Logf appends a line to the step's log.
	Logf func(format string, args ...any)
}

var (
	ErrUnknownAction = pufferpanel.CreateError("unknown network action", "ErrNetworkUnknownAction")
	ErrPlanChanged   = pufferpanel.CreateError("the servers changed since the plan was made, review the new plan", "ErrNetworkPlanChanged")
	ErrJobNotFound   = pufferpanel.CreateError("job not found", "ErrNetworkJobNotFound")
	ErrJobNotRunning = pufferpanel.CreateError("the job is not running", "ErrNetworkJobNotRunning")
	ErrJobRunning    = pufferpanel.CreateError("the job is still running", "ErrNetworkJobRunning")
	ErrNothingToUndo = pufferpanel.CreateError("no step of this job can be rolled back", "ErrNetworkNothingToUndo")
)

var (
	actionsMu sync.RWMutex
	actions   = map[string]Action{}
)

// RegisterAction makes an action available to plans and jobs. Registering a name twice replaces it.
func RegisterAction(a Action) {
	actionsMu.Lock()
	defer actionsMu.Unlock()
	actions[a.Name()] = a
}

// LookupAction returns a registered action.
func LookupAction(name string) (Action, error) {
	actionsMu.RLock()
	defer actionsMu.RUnlock()
	a, ok := actions[name]
	if !ok {
		return nil, ErrUnknownAction
	}
	return a, nil
}

// ActionNames lists the registered actions, sorted.
func ActionNames() []string {
	actionsMu.RLock()
	defer actionsMu.RUnlock()
	names := make([]string, 0, len(actions))
	for n := range actions {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// PlanFor computes the plan of a request with the registered action and sets its hash.
func PlanFor(ctx context.Context, env *Env, action string, req json.RawMessage) (*Plan, error) {
	a, err := LookupAction(action)
	if err != nil {
		return nil, err
	}
	plan, err := a.Plan(ctx, env, req)
	if err != nil {
		return nil, err
	}
	plan.Action = action
	plan.Hash = HashPlan(plan)
	return plan, nil
}

// HashPlan identifies a plan by its action and steps.
func HashPlan(p *Plan) string {
	data, _ := json.Marshal(struct {
		Action     string     `json:"a"`
		Steps      []PlanStep `json:"s"`
		Sequential bool       `json:"q"`
	}{p.Action, p.Steps, p.Sequential})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:16])
}

// maxStepLog caps a step's stored log.
const maxStepLog = 60 * 1024

// Runner runs jobs in the background, at most Concurrency steps of a job at a time, and never two steps on the
// same server at once.
type Runner struct {
	Env         *Env
	Concurrency func() int

	mu      sync.Mutex
	running map[uint]context.CancelFunc
	locks   map[string]*sync.Mutex
	wg      sync.WaitGroup
	// autoUpdateChecked is when RunAutoUpdate last ran on this runner (autoupdate.go).
	autoUpdateChecked time.Time
}

// NewRunner creates a runner. Call MarkInterrupted once at startup.
func NewRunner(env *Env, concurrency func() int) *Runner {
	return &Runner{Env: env, Concurrency: concurrency, running: map[uint]context.CancelFunc{}, locks: map[string]*sync.Mutex{}}
}

// MarkInterrupted marks jobs and steps left running by a previous process as interrupted.
func (r *Runner) MarkInterrupted() error {
	now := r.Env.now()
	db := r.Env.DB
	if err := db.Model(&models.NetworkJobStep{}).Where("status IN ?", []string{StatusPending, StatusRunning}).
		Updates(map[string]any{"status": StatusInterrupted, "finished_at": now, "message": "the panel stopped while the step ran"}).Error; err != nil {
		return err
	}
	return db.Model(&models.NetworkJob{}).Where("status IN ?", []string{StatusPending, StatusRunning}).
		Updates(map[string]any{"status": StatusInterrupted, "finished_at": now}).Error
}

// jobRequest is what a job stores: the request and the plan it runs.
type jobRequest struct {
	Request json.RawMessage `json:"request"`
	Plan    *Plan           `json:"plan"`
}

// Start plans the request again, refuses it when planHash is given and differs, and runs the plan as a job.
func (r *Runner) Start(ctx context.Context, action string, req json.RawMessage, planHash string, userID uint, summary string) (*models.NetworkJob, error) {
	plan, err := PlanFor(ctx, r.Env, action, req)
	if err != nil {
		return nil, err
	}
	if planHash != "" && plan.Hash != planHash {
		return nil, ErrPlanChanged
	}
	return r.StartPlan(plan, req, userID, summary)
}

// StartPlan runs an already computed plan as a job.
func (r *Runner) StartPlan(plan *Plan, req json.RawMessage, userID uint, summary string) (*models.NetworkJob, error) {
	a, err := LookupAction(plan.Action)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(jobRequest{Request: req, Plan: plan})
	if err != nil {
		return nil, err
	}
	if summary == "" {
		summary = defaultSummary(plan)
	}
	job := &models.NetworkJob{Action: plan.Action, Status: StatusPending, Summary: truncate(summary, 1000), RawRequest: string(raw), CreatedBy: userID}
	steps := make([]*models.NetworkJobStep, len(plan.Steps))
	err = r.Env.DB.Transaction(func(tx *gormDB) error {
		if err := tx.Create(job).Error; err != nil {
			return err
		}
		for i, s := range plan.Steps {
			status := StatusPending
			msg := ""
			if s.Skip {
				status = StatusSkipped
				msg = "nothing to do"
			}
			steps[i] = &models.NetworkJobStep{JobID: job.ID, ServerID: s.ServerID, Name: truncate(s.Name, 200), Status: status, Message: msg}
			if err := tx.Create(steps[i]).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(context.Background())
	r.mu.Lock()
	r.running[job.ID] = cancel
	r.mu.Unlock()
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer func() {
			r.mu.Lock()
			delete(r.running, job.ID)
			r.mu.Unlock()
			cancel()
		}()
		r.run(ctx, a, job, plan, req, steps)
	}()
	return job, nil
}

func defaultSummary(p *Plan) string {
	n := 0
	for _, s := range p.Steps {
		if !s.Skip {
			n++
		}
	}
	return fmt.Sprintf("%s on %d server(s)", p.Action, n)
}

func (r *Runner) run(ctx context.Context, a Action, job *models.NetworkJob, plan *Plan, req json.RawMessage, steps []*models.NetworkJobStep) {
	db := r.Env.DB
	started := r.Env.now()
	db.Model(job).Updates(map[string]any{"status": StatusRunning, "started_at": started})

	limit := 1
	if !plan.Sequential && r.Concurrency != nil {
		limit = r.Concurrency()
	}
	if limit < 1 {
		limit = 1
	}
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for i := range plan.Steps {
		if plan.Steps[i].Skip {
			continue
		}
		if ctx.Err() != nil {
			break
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			r.runStep(ctx, a, job.ID, plan.Steps[i], req, steps[i])
		}(i)
		if plan.Sequential {
			wg.Wait()
			// a failed step stops a sequential job
			var cur models.NetworkJobStep
			if db.First(&cur, steps[i].ID).Error == nil && cur.Status == StatusFailed {
				break
			}
		}
	}
	wg.Wait()

	// steps that never started
	cancelled := ctx.Err() != nil
	leftover := StatusSkipped
	leftoverMsg := "not run because an earlier step failed"
	if cancelled {
		leftover = StatusCancelled
		leftoverMsg = "cancelled"
	}
	db.Model(&models.NetworkJobStep{}).Where("job_id = ? AND status = ?", job.ID, StatusPending).
		Updates(map[string]any{"status": leftover, "message": leftoverMsg})

	var all []models.NetworkJobStep
	db.Where("job_id = ?", job.ID).Find(&all)
	db.Model(job).Updates(map[string]any{"status": jobStatus(all, cancelled), "finished_at": r.Env.now()})
}

// jobStatus derives a finished job's status from its steps.
func jobStatus(steps []models.NetworkJobStep, cancelled bool) string {
	ok, failed := 0, 0
	for _, s := range steps {
		switch s.Status {
		case StatusSuccess:
			ok++
		case StatusFailed, StatusInterrupted:
			failed++
		}
	}
	switch {
	case cancelled:
		return StatusCancelled
	case failed == 0:
		return StatusSuccess
	case ok == 0:
		return StatusFailed
	default:
		return StatusPartial
	}
}

func (r *Runner) serverLock(serverID string) *sync.Mutex {
	r.mu.Lock()
	defer r.mu.Unlock()
	l, ok := r.locks[serverID]
	if !ok {
		l = &sync.Mutex{}
		r.locks[serverID] = l
	}
	return l
}

func (r *Runner) runStep(ctx context.Context, a Action, jobID uint, step PlanStep, req json.RawMessage, row *models.NetworkJobStep) {
	db := r.Env.DB
	if step.ServerID != "" {
		l := r.serverLock(step.ServerID)
		l.Lock()
		defer l.Unlock()
	}
	if ctx.Err() != nil {
		return
	}
	now := r.Env.now()
	db.Model(row).Updates(map[string]any{"status": StatusRunning, "started_at": now})

	log := &stepLog{}
	run := &StepRun{JobID: jobID, Step: step, Request: req, Logf: log.printf}
	undo, err := safeRun(func() (json.RawMessage, error) { return a.RunStep(ctx, r.Env, run) })
	// a step may have started, stopped, created or changed servers
	InvalidateInventory()

	updates := map[string]any{"finished_at": r.Env.now(), "log": log.String()}
	var skip *SkipStep
	switch {
	case errors.As(err, &skip):
		updates["status"] = StatusSkipped
		updates["message"] = truncate(skip.Reason, 2000)
	case err != nil && ctx.Err() != nil:
		updates["status"] = StatusCancelled
		updates["message"] = truncate("cancelled: "+err.Error(), 2000)
	case err != nil:
		updates["status"] = StatusFailed
		updates["message"] = truncate(err.Error(), 2000)
	default:
		updates["status"] = StatusSuccess
	}
	if len(undo) > 0 {
		updates["undo"] = string(undo)
	}
	db.Model(row).Updates(updates)
}

// safeRun turns a panic in an action into a step error instead of crashing the panel.
func safeRun(f func() (json.RawMessage, error)) (undo json.RawMessage, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("internal error: %v", p)
		}
	}()
	return f()
}

// Cancel stops a running job: steps not started are cancelled, running steps see their context cancelled.
func (r *Runner) Cancel(jobID uint) error {
	r.mu.Lock()
	cancel, ok := r.running[jobID]
	r.mu.Unlock()
	if !ok {
		return ErrJobNotRunning
	}
	cancel()
	return nil
}

// Running reports whether a job is running in this process.
func (r *Runner) Running(jobID uint) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.running[jobID]
	return ok
}

// Stop cancels every running job and waits until they ended (shutdown). Their unfinished steps are recorded
// as cancelled.
func (r *Runner) Stop() {
	r.mu.Lock()
	for _, cancel := range r.running {
		cancel()
	}
	r.mu.Unlock()
	r.wg.Wait()
}

// Wait blocks until every job started by the runner finished (tests).
func (r *Runner) Wait() {
	r.wg.Wait()
}

// Rollback undoes the successful steps of a finished job (all of them, or stepIDs), newest first, one at a time.
// It returns once the rollback finished; failures are recorded on the steps.
func (r *Runner) Rollback(ctx context.Context, jobID uint, stepIDs []uint) (*JobView, error) {
	if r.Running(jobID) {
		return nil, ErrJobRunning
	}
	db := r.Env.DB
	var job models.NetworkJob
	if err := db.First(&job, jobID).Error; err != nil {
		return nil, ErrJobNotFound
	}
	a, err := LookupAction(job.Action)
	if err != nil {
		return nil, err
	}
	var jr jobRequest
	_ = json.Unmarshal([]byte(job.RawRequest), &jr)

	q := db.Where("job_id = ? AND status = ? AND undo <> ''", jobID, StatusSuccess)
	if len(stepIDs) > 0 {
		q = q.Where("id IN ?", stepIDs)
	}
	var steps []models.NetworkJobStep
	if err := q.Order("id DESC").Find(&steps).Error; err != nil {
		return nil, err
	}
	if len(steps) == 0 {
		return nil, ErrNothingToUndo
	}
	for _, row := range steps {
		step := PlanStep{ServerID: row.ServerID, Name: row.Name}
		if jr.Plan != nil {
			for _, s := range jr.Plan.Steps {
				if s.ServerID == row.ServerID && s.Name == row.Name {
					step = s
					break
				}
			}
		}
		log := &stepLog{}
		log.WriteString(row.Log)
		log.printf("--- rollback")
		run := &StepRun{JobID: jobID, Step: step, Request: jr.Request, Logf: log.printf}
		_, err := safeRun(func() (json.RawMessage, error) {
			return nil, a.UndoStep(ctx, r.Env, run, json.RawMessage(row.RawUndo))
		})
		updates := map[string]any{"log": log.String()}
		if err != nil {
			updates["message"] = truncate("rollback failed: "+err.Error(), 2000)
		} else {
			updates["status"] = StatusRolledBack
			updates["message"] = "rolled back"
			updates["undo"] = ""
		}
		db.Model(&models.NetworkJobStep{}).Where("id = ?", row.ID).Updates(updates)
	}
	InvalidateInventory()
	return r.View(jobID, true)
}

// View returns a job with its steps (logs only when withLogs).
func (r *Runner) View(jobID uint, withLogs bool) (*JobView, error) {
	db := r.Env.DB
	var job models.NetworkJob
	if err := db.First(&job, jobID).Error; err != nil {
		return nil, ErrJobNotFound
	}
	var steps []models.NetworkJobStep
	if err := db.Where("job_id = ?", jobID).Order("id").Find(&steps).Error; err != nil {
		return nil, err
	}
	v := jobView(&job, steps, withLogs)
	return &v, nil
}

// List returns the newest jobs (without step logs).
func (r *Runner) List(limit int, onlyActive bool) ([]JobView, error) {
	db := r.Env.DB
	var jobs []models.NetworkJob
	q := db.Order("id DESC").Limit(limit)
	if onlyActive {
		q = q.Where("status IN ?", []string{StatusPending, StatusRunning})
	}
	if err := q.Find(&jobs).Error; err != nil {
		return nil, err
	}
	if len(jobs) == 0 {
		return []JobView{}, nil
	}
	ids := make([]uint, len(jobs))
	for i, j := range jobs {
		ids[i] = j.ID
	}
	var steps []models.NetworkJobStep
	if err := db.Omit("log").Where("job_id IN ?", ids).Order("id").Find(&steps).Error; err != nil {
		return nil, err
	}
	byJob := map[uint][]models.NetworkJobStep{}
	for _, s := range steps {
		byJob[s.JobID] = append(byJob[s.JobID], s)
	}
	out := make([]JobView, len(jobs))
	for i := range jobs {
		out[i] = jobView(&jobs[i], byJob[jobs[i].ID], false)
	}
	return out, nil
}

func jobView(job *models.NetworkJob, steps []models.NetworkJobStep, withLogs bool) JobView {
	v := JobView{ID: job.ID, Action: job.Action, Status: job.Status, Summary: job.Summary, CreatedBy: job.CreatedBy,
		CreatedAt: job.CreatedAt, StartedAt: job.StartedAt, FinishedAt: job.FinishedAt, FinalizedAt: job.FinalizedAt,
		Steps: make([]JobStepView, 0, len(steps))}
	for _, s := range steps {
		sv := JobStepView{ID: s.ID, ServerID: s.ServerID, Name: s.Name, Status: s.Status, Message: s.Message,
			CanUndo: s.RawUndo != "", RollbackAvailable: s.RawUndo != "" && s.Status == StatusSuccess,
			StartedAt: s.StartedAt, FinishedAt: s.FinishedAt}
		if withLogs {
			sv.Log = s.Log
			sv.RollbackFiles = rollbackFiles(s.RawUndo)
		}
		if sv.RollbackAvailable && job.Status != StatusPending && job.Status != StatusRunning {
			v.RollbackAvailable = true
		}
		v.Steps = append(v.Steps, sv)
		if s.Status == StatusSkipped {
			continue
		}
		v.Total++
		switch s.Status {
		case StatusSuccess, StatusRolledBack:
			v.Done++
		case StatusFailed, StatusInterrupted, StatusCancelled:
			v.Done++
			if s.Status != StatusCancelled {
				v.Failed++
			}
		}
	}
	return v
}

// stepLog collects a step's log lines with timestamps, capped at maxStepLog.
type stepLog struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *stepLog) printf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	line := time.Now().UTC().Format("15:04:05") + " " + fmt.Sprintf(format, args...) + "\n"
	if l.b.Len()+len(line) > maxStepLog {
		return
	}
	l.b.WriteString(line)
}

func (l *stepLog) WriteString(s string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(s) > maxStepLog {
		s = s[len(s)-maxStepLog:]
	}
	l.b.WriteString(s)
	if s != "" && !strings.HasSuffix(s, "\n") {
		l.b.WriteString("\n")
	}
}

func (l *stepLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	// keep valid UTF-8 by cutting at a rune boundary
	for n > 0 && n < len(s) && (s[n]&0xC0) == 0x80 {
		n--
	}
	return s[:n]
}
