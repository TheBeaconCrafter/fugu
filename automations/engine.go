package automations

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/gofrs/uuid/v5"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"gorm.io/gorm"
)

// Options configures an engine. Nil collaborators get the defaults that talk to the database and daemons.
type Options struct {
	DB          *gorm.DB
	Controller  ServerController
	Backups     BackupProvider
	Permissions PermissionChecker
	Resolver    TargetResolver
	Clock       Clock

	// MaxConcurrentRuns limits runs executing at the same time; further runs wait in "queued". 0 means 4.
	MaxConcurrentRuns int
	// RunRetention is how many runs are kept per automation, older ones are deleted. 0 keeps everything.
	RunRetention int
	// StatusPollInterval is how often server states are polled for server events. 0 disables the poller.
	StatusPollInterval time.Duration
	// StartupEventDelay delays the panel.startup triggers, so local servers and nodes are reachable first.
	StartupEventDelay time.Duration
}

// Engine schedules and executes automations.
type Engine struct {
	db        *gorm.DB
	ctrl      ServerController
	backups   BackupProvider
	perms     PermissionChecker
	resolver  TargetResolver
	clock     Clock
	retention int
	poll      time.Duration
	startup   time.Duration

	sem chan struct{}

	mu           sync.Mutex
	active       map[string]*activeRun
	byAutomation map[uint]map[string]bool
	stopped      bool
	started      bool

	writeMu sync.Mutex
	wg      sync.WaitGroup

	rootCtx    context.Context
	rootCancel context.CancelCauseFunc

	cron gocron.Scheduler

	stateMu     sync.Mutex
	serverState map[string]bool
}

type activeRun struct {
	run    *models.AutomationRun
	cancel context.CancelCauseFunc
	done   chan struct{}
}

// runState is an executing run.
type runState struct {
	run        *models.AutomationRun
	automation *models.Automation
	targets    []*targetState
	vars       map[string]string
	chain      []uint
	owners     []uint
	ctx        context.Context
	cancel     context.CancelCauseFunc
}

type targetState struct {
	target *Target
	denied string
	steps  []*models.AutomationRunStep
	failed bool
}

// RunRequest describes why and how a run starts.
type RunRequest struct {
	// Trigger is "manual", "cron", "event:<name>" or "automation".
	Trigger string
	// TriggeredBy is the user starting a manual run. Their server permissions are checked in addition to the owner's.
	TriggeredBy *uint
	// Variables override the automation's variables for this run.
	Variables map[string]string
	// Servers restricts the run to these servers out of the automation's targets.
	Servers []string

	// targets replaces target resolution (events and nested runs).
	targets []*Target
	parent  *runState
}

func NewEngine(o Options) *Engine {
	if o.Clock == nil {
		o.Clock = RealClock()
	}
	if o.Controller == nil {
		o.Controller = &NodeController{DB: o.DB}
	}
	if o.Backups == nil {
		o.Backups = &NodeBackupProvider{DB: o.DB}
	}
	if o.Permissions == nil {
		o.Permissions = &DBPermissions{DB: o.DB}
	}
	if o.Resolver == nil {
		o.Resolver = &DBResolver{DB: o.DB}
	}
	if o.MaxConcurrentRuns <= 0 {
		o.MaxConcurrentRuns = 4
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	return &Engine{
		db:           o.DB,
		ctrl:         o.Controller,
		backups:      o.Backups,
		perms:        o.Permissions,
		resolver:     o.Resolver,
		clock:        o.Clock,
		retention:    o.RunRetention,
		poll:         o.StatusPollInterval,
		startup:      o.StartupEventDelay,
		sem:          make(chan struct{}, o.MaxConcurrentRuns),
		active:       map[string]*activeRun{},
		byAutomation: map[uint]map[string]bool{},
		rootCtx:      ctx,
		rootCancel:   cancel,
		serverState:  map[string]bool{},
	}
}

var defaultEngine atomic.Pointer[Engine]

// Default returns the engine of the running panel, nil if automations are disabled or not started.
func Default() *Engine {
	return defaultEngine.Load()
}

// SetDefault sets the engine returned by Default.
func SetDefault(e *Engine) {
	defaultEngine.Store(e)
}

// Start recovers from a previous shutdown (runs still marked active are set to interrupted), schedules cron
// triggers, starts the status poller and fires panel.startup triggers.
func (e *Engine) Start() error {
	e.mu.Lock()
	if e.started {
		e.mu.Unlock()
		return nil
	}
	e.started = true
	e.mu.Unlock()

	if err := e.MarkInterrupted(); err != nil {
		return err
	}

	s, err := gocron.NewScheduler()
	if err != nil {
		return err
	}
	e.cron = s

	var list []*models.Automation
	if err = e.db.Order("id").Find(&list).Error; err != nil {
		return err
	}
	for _, a := range list {
		if err = e.schedule(a); err != nil {
			logging.Error.Printf("automation %d: cannot schedule: %s", a.ID, err)
		}
	}
	e.cron.Start()

	if e.poll > 0 {
		e.wg.Add(1)
		go e.pollLoop()
	}

	var startup []*models.Automation
	for _, a := range list {
		if a.Enabled && hasEvent(a, EventPanelStartup) {
			startup = append(startup, a)
		}
	}
	if len(startup) == 0 {
		return nil
	}
	if e.startup <= 0 {
		e.fireStartup(startup)
		return nil
	}
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		if e.clock.Sleep(e.rootCtx, e.startup) != nil {
			return
		}
		e.fireStartup(startup)
	}()
	return nil
}

func (e *Engine) fireStartup(list []*models.Automation) {
	for _, a := range list {
		if _, err := e.Trigger(a, RunRequest{Trigger: "event:" + EventPanelStartup}); err != nil {
			logging.Error.Printf("automation %d: startup trigger failed: %s", a.ID, err)
		}
	}
}

// Stop cancels every active run (they end as interrupted) and stops scheduling.
func (e *Engine) Stop() {
	e.mu.Lock()
	if e.stopped {
		e.mu.Unlock()
		return
	}
	e.stopped = true
	e.mu.Unlock()

	if e.cron != nil {
		_ = e.cron.Shutdown()
	}
	e.rootCancel(errShutdown)

	done := make(chan struct{})
	go func() {
		e.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		logging.Error.Printf("automations did not stop within 10s")
	}
}

// MarkInterrupted sets runs and steps left queued or running (by a previous panel process) to interrupted.
func (e *Engine) MarkInterrupted() error {
	e.writeMu.Lock()
	defer e.writeMu.Unlock()

	now := e.clock.Now()
	var runs []*models.AutomationRun
	if err := e.db.Where("status IN ?", []string{models.AutomationStatusQueued, models.AutomationStatusRunning}).Find(&runs).Error; err != nil {
		return err
	}
	for _, r := range runs {
		e.mu.Lock()
		_, live := e.active[r.ID]
		e.mu.Unlock()
		if live {
			continue
		}
		if err := e.db.Model(&models.AutomationRunStep{}).
			Where("run_id = ? AND status IN ?", r.ID, []string{models.AutomationStatusPending, models.AutomationStatusRunning}).
			Updates(map[string]interface{}{"status": models.AutomationStatusInterrupted, "finished_at": now}).Error; err != nil {
			return err
		}
		if err := e.db.Model(&models.AutomationRun{}).Where("id = ?", r.ID).
			Updates(map[string]interface{}{"status": models.AutomationStatusInterrupted, "finished_at": now, "error": "interrupted by panel restart"}).Error; err != nil {
			return err
		}
	}
	return nil
}

func hasEvent(a *models.Automation, event string) bool {
	for _, t := range a.Triggers {
		if t.Type == TriggerEvent && t.Event == event {
			return true
		}
	}
	return false
}

func cronTag(id uint) string {
	return "automation-" + strconv.FormatUint(uint64(id), 10)
}

func (e *Engine) schedule(a *models.Automation) error {
	if e.cron == nil {
		return nil
	}
	e.cron.RemoveByTags(cronTag(a.ID))
	if !a.Enabled {
		return nil
	}
	for _, t := range a.Triggers {
		if t.Type != TriggerCron {
			continue
		}
		spec := t.Cron
		if t.Timezone != "" {
			spec = "CRON_TZ=" + t.Timezone + " " + spec
		}
		_, err := e.cron.NewJob(gocron.CronJob(spec, false), gocron.NewTask(e.fireCron, a.ID), gocron.WithTags(cronTag(a.ID)))
		if err != nil {
			return err
		}
	}
	return nil
}

// ScheduledJobs returns how many cron jobs are registered for an automation.
func (e *Engine) ScheduledJobs(id uint) int {
	if e.cron == nil {
		return 0
	}
	count := 0
	for _, j := range e.cron.Jobs() {
		for _, t := range j.Tags() {
			if t == cronTag(id) {
				count++
			}
		}
	}
	return count
}

func (e *Engine) fireCron(id uint) {
	a, err := e.load(id)
	if err != nil {
		logging.Error.Printf("automation %d: cannot load for cron trigger: %s", id, err)
		return
	}
	if !a.Enabled {
		return
	}
	if _, err = e.Trigger(a, RunRequest{Trigger: TriggerCron}); err != nil {
		logging.Info.Printf("automation %d: cron trigger skipped: %s", id, err)
	}
}

func (e *Engine) load(id uint) (*models.Automation, error) {
	a := &models.Automation{}
	err := e.db.First(a, id).Error
	return a, err
}

// Reload reschedules an automation after it was created or changed.
func (e *Engine) Reload(id uint) error {
	a, err := e.load(id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		e.Remove(id)
		return nil
	} else if err != nil {
		return err
	}
	return e.schedule(a)
}

// Remove unschedules an automation and cancels its active runs.
func (e *Engine) Remove(id uint) {
	if e.cron != nil {
		e.cron.RemoveByTags(cronTag(id))
	}
	e.mu.Lock()
	var runs []*activeRun
	for runId := range e.byAutomation[id] {
		if ar, ok := e.active[runId]; ok {
			runs = append(runs, ar)
		}
	}
	e.mu.Unlock()
	for _, ar := range runs {
		ar.cancel(errCancelled)
		<-ar.done
	}
}

// IsRunning reports if an automation has a queued or running run.
func (e *Engine) IsRunning(id uint) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.byAutomation[id]) > 0
}

// NextRun returns the next cron fire time of an automation.
func (e *Engine) NextRun(a *models.Automation) *time.Time {
	return NextRun(a, e.clock.Now())
}

// Cancel cancels a queued or running run.
func (e *Engine) Cancel(runId string) error {
	e.mu.Lock()
	ar, ok := e.active[runId]
	e.mu.Unlock()
	if !ok {
		return ErrRunNotActive
	}
	ar.cancel(errCancelled)
	return nil
}

// Wait blocks until a run is no longer active or ctx is done.
func (e *Engine) Wait(ctx context.Context, runId string) error {
	e.mu.Lock()
	ar, ok := e.active[runId]
	e.mu.Unlock()
	if !ok {
		return nil
	}
	select {
	case <-ar.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Trigger starts a run of an automation. It returns a copy of the run record as it was queued; execution
// happens in the background. ErrAutomationRunning is returned when the automation is already active and does not allow
// overlapping runs.
func (e *Engine) Trigger(a *models.Automation, req RunRequest) (*models.AutomationRun, error) {
	st, ar, err := e.begin(a, req, e.rootCtx, true)
	if err != nil {
		return nil, err
	}
	//the run record keeps changing in the background, callers get the state it was queued with
	queued := *st.run
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		defer e.end(st, ar)

		select {
		case e.sem <- struct{}{}:
		case <-st.ctx.Done():
			return
		}
		defer func() { <-e.sem }()
		e.execute(st)
	}()
	return &queued, nil
}

// begin registers and records a new run.
func (e *Engine) begin(a *models.Automation, req RunRequest, parent context.Context, checkOverlap bool) (*runState, *activeRun, error) {
	if req.Trigger == "" {
		req.Trigger = "manual"
	}
	id, err := uuid.NewV4()
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithCancelCause(parent)
	run := &models.AutomationRun{
		ID:             id.String(),
		AutomationID:   a.ID,
		AutomationName: a.Name,
		Trigger:        req.Trigger,
		TriggeredBy:    req.TriggeredBy,
		Status:         models.AutomationStatusQueued,
		CreatedAt:      e.clock.Now(),
	}
	if req.parent != nil {
		parentId := req.parent.run.ID
		run.ParentRunID = &parentId
	}
	ar := &activeRun{run: run, cancel: cancel, done: make(chan struct{})}

	e.mu.Lock()
	if e.stopped {
		e.mu.Unlock()
		cancel(errShutdown)
		return nil, nil, ErrEngineUnavailable
	}
	if checkOverlap && !a.Options.AllowOverlap && len(e.byAutomation[a.ID]) > 0 {
		e.mu.Unlock()
		cancel(errCancelled)
		return nil, nil, ErrAutomationRunning
	}
	e.active[run.ID] = ar
	if e.byAutomation[a.ID] == nil {
		e.byAutomation[a.ID] = map[string]bool{}
	}
	e.byAutomation[a.ID][run.ID] = true
	e.mu.Unlock()

	st := &runState{run: run, automation: a, ctx: ctx, cancel: cancel}
	if req.parent != nil {
		st.chain = append(append([]uint{}, req.parent.chain...), a.ID)
		st.owners = appendUniqueUint(req.parent.owners, a.OwnerID)
	} else {
		st.chain = []uint{a.ID}
		st.owners = []uint{a.OwnerID}
	}
	if req.TriggeredBy != nil {
		st.owners = appendUniqueUint(st.owners, *req.TriggeredBy)
	}
	st.vars = mergeVariables(a.Variables, req.Variables, map[string]string{
		"automation.id":   strconv.FormatUint(uint64(a.ID), 10),
		"automation.name": a.Name,
		"run.id":          run.ID,
		"run.trigger":     req.Trigger,
	})

	if err = e.prepare(st, req); err != nil {
		e.unregister(run.ID, a.ID)
		close(ar.done)
		cancel(errCancelled)
		return nil, nil, err
	}
	return st, ar, nil
}

func (e *Engine) unregister(runId string, automationId uint) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.active, runId)
	if m := e.byAutomation[automationId]; m != nil {
		delete(m, runId)
		if len(m) == 0 {
			delete(e.byAutomation, automationId)
		}
	}
}

// prepare resolves targets, checks permissions and stores the run with a pending record per step and target.
func (e *Engine) prepare(st *runState, req RunRequest) error {
	a := st.automation
	targets := req.targets
	if targets == nil {
		var err error
		targets, err = e.resolver.Resolve(a.Targets)
		if err != nil {
			return err
		}
		if len(req.Servers) > 0 {
			wanted := map[string]bool{}
			for _, s := range req.Servers {
				wanted[s] = true
			}
			filtered := make([]*Target, 0, len(targets))
			for _, t := range targets {
				if wanted[t.ID] {
					filtered = append(filtered, t)
				}
			}
			targets = filtered
		}
	}

	users := st.owners
	required := RequiredScopes(a.Steps)

	for _, t := range targets {
		ts := &targetState{target: t}
		visible, missing, err := e.checkTarget(users, t.ID, required)
		if err != nil {
			return err
		}
		if !visible {
			//servers a user cannot even see are left out silently, so their names never show up in a run
			continue
		}
		if missing != nil {
			ts.denied = "permission denied: missing " + missing.Value
		}
		for i, s := range a.Steps {
			rec := &models.AutomationRunStep{
				RunID:      st.run.ID,
				ServerID:   t.ID,
				ServerName: t.Name,
				StepIndex:  i,
				StepType:   s.Type,
				StepName:   s.Name,
				Status:     models.AutomationStatusPending,
			}
			if ts.denied != "" {
				rec.Status = models.AutomationStatusSkipped
				rec.Error = ts.denied
			}
			ts.steps = append(ts.steps, rec)
		}
		st.targets = append(st.targets, ts)
	}

	e.writeMu.Lock()
	defer e.writeMu.Unlock()
	return e.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(st.run).Error; err != nil {
			return err
		}
		for _, ts := range st.targets {
			if len(ts.steps) == 0 {
				continue
			}
			if err := tx.Create(ts.steps).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// checkTarget checks every user against a server. visible is false when a user may not view the server at all;
// missing is the first missing scope otherwise.
func (e *Engine) checkTarget(users []uint, serverId string, required []*scopes.Scope) (visible bool, missing *scopes.Scope, err error) {
	for _, u := range users {
		ok, err := e.perms.HasServerScope(u, serverId, scopes.ScopeServerView)
		if err != nil {
			return false, nil, err
		}
		if !ok {
			return false, nil, nil
		}
	}
	for _, u := range users {
		for _, s := range required {
			ok, err := e.perms.HasServerScope(u, serverId, s)
			if err != nil {
				return false, nil, err
			}
			if !ok {
				return true, s, nil
			}
		}
	}
	return true, nil, nil
}

// end finalizes a run, stores its final state and releases it.
func (e *Engine) end(st *runState, ar *activeRun) {
	defer close(ar.done)
	defer e.unregister(st.run.ID, st.automation.ID)

	now := e.clock.Now()
	cause := context.Cause(st.ctx)
	pendingStatus := models.AutomationStatusCancelled
	pendingError := ""

	switch {
	case errors.Is(cause, errShutdown):
		st.run.Status = models.AutomationStatusInterrupted
		st.run.Error = errShutdown.Error()
		pendingStatus = models.AutomationStatusInterrupted
	case errors.Is(cause, errAbortRun):
		st.run.Status = models.AutomationStatusFailed
		st.run.Error = errAbortRun.Error()
		pendingStatus = models.AutomationStatusSkipped
		pendingError = errAbortRun.Error()
	case cause != nil:
		//cancelled by a user, by a parent run or by the timeout of the step running this nested run
		st.run.Status = models.AutomationStatusCancelled
		st.run.Error = "cancelled"
		if !errors.Is(cause, errCancelled) {
			st.run.Error = "cancelled: " + cause.Error()
		}
	default:
		st.run.Status = models.AutomationStatusSucceeded
		for _, ts := range st.targets {
			if !ts.failed || st.run.Status == models.AutomationStatusFailed {
				continue
			}
			st.run.Status = models.AutomationStatusFailed
			st.run.Error = "one or more servers failed"
			for _, rec := range ts.steps {
				if rec.Status == models.AutomationStatusFailed && !rec.Continued {
					st.run.Error = truncate(fmt.Sprintf("%s: step %d failed: %s", ts.target.Name, rec.StepIndex+1, rec.Error), 1000)
					break
				}
			}
		}
		if len(st.targets) > 0 {
			allDenied := true
			for _, ts := range st.targets {
				if ts.denied == "" {
					allDenied = false
				}
			}
			if allDenied {
				st.run.Status = models.AutomationStatusFailed
				st.run.Error = "permission denied on every target server"
			}
		}
	}
	st.run.FinishedAt = &now

	e.writeMu.Lock()
	for _, ts := range st.targets {
		for _, rec := range ts.steps {
			if rec.Status == models.AutomationStatusPending || rec.Status == models.AutomationStatusRunning {
				rec.Status = pendingStatus
				if pendingError != "" && rec.Error == "" {
					rec.Error = pendingError
				}
				if rec.StartedAt != nil {
					rec.FinishedAt = &now
				}
				if err := e.db.Save(rec).Error; err != nil {
					logging.Error.Printf("automation run %s: cannot save step: %s", st.run.ID, err)
				}
			}
		}
	}
	if err := e.db.Save(st.run).Error; err != nil {
		logging.Error.Printf("automation run %s: cannot save: %s", st.run.ID, err)
	}
	e.writeMu.Unlock()

	if st.run.ParentRunID == nil {
		e.prune(st.automation.ID)
	}
}

// prune deletes the oldest finished runs of an automation beyond the retention limit.
func (e *Engine) prune(automationId uint) {
	if e.retention <= 0 {
		return
	}
	var old []*models.AutomationRun
	err := e.db.Select("id").Where("automation_id = ? AND parent_run_id IS NULL", automationId).
		Order("created_at desc").Offset(e.retention).Limit(1000).Find(&old).Error
	if err != nil {
		logging.Error.Printf("automation %d: cannot prune runs: %s", automationId, err)
		return
	}
	ids := make([]string, 0, len(old))
	e.mu.Lock()
	for _, r := range old {
		if _, live := e.active[r.ID]; !live {
			ids = append(ids, r.ID)
		}
	}
	e.mu.Unlock()
	if len(ids) == 0 {
		return
	}
	if err = DeleteRuns(e.db, ids, &e.writeMu); err != nil {
		logging.Error.Printf("automation %d: cannot prune runs: %s", automationId, err)
	}
}

// DeleteRuns deletes runs, their nested runs and their step records.
func DeleteRuns(db *gorm.DB, ids []string, lock *sync.Mutex) error {
	if lock != nil {
		lock.Lock()
		defer lock.Unlock()
	}
	for len(ids) > 0 {
		var children []string
		if err := db.Model(&models.AutomationRun{}).Where("parent_run_id IN ?", ids).Pluck("id", &children).Error; err != nil {
			return err
		}
		if err := db.Where("run_id IN ?", ids).Delete(&models.AutomationRunStep{}).Error; err != nil {
			return err
		}
		if err := db.Where("id IN ?", ids).Delete(&models.AutomationRun{}).Error; err != nil {
			return err
		}
		ids = children
	}
	return nil
}

// DeleteAutomationRuns deletes every run of an automation; the engine must have removed it first.
func DeleteAutomationRuns(db *gorm.DB, automationId uint) error {
	var ids []string
	if err := db.Model(&models.AutomationRun{}).Where("automation_id = ?", automationId).Pluck("id", &ids).Error; err != nil {
		return err
	}
	if e := Default(); e != nil {
		return DeleteRuns(db, ids, &e.writeMu)
	}
	return DeleteRuns(db, ids, nil)
}

func (e *Engine) saveStep(rec *models.AutomationRunStep) {
	e.writeMu.Lock()
	defer e.writeMu.Unlock()
	if err := e.db.Save(rec).Error; err != nil {
		logging.Error.Printf("automation run %s: cannot save step: %s", rec.RunID, err)
	}
}

func (e *Engine) saveRun(run *models.AutomationRun) {
	e.writeMu.Lock()
	defer e.writeMu.Unlock()
	if err := e.db.Save(run).Error; err != nil {
		logging.Error.Printf("automation run %s: cannot save: %s", run.ID, err)
	}
}

// runNested runs another automation inline, as part of a step, and waits for it.
func (e *Engine) runNested(sc *StepContext, id uint, currentTarget bool) error {
	for _, c := range sc.run.chain {
		if c == id {
			return fmt.Errorf("automation %d is already part of this run (cycle)", id)
		}
	}
	if len(sc.run.chain) >= maxNestingDepth {
		return fmt.Errorf("automations are nested more than %d levels deep", maxNestingDepth)
	}
	child, err := e.load(id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("automation %d does not exist", id)
	} else if err != nil {
		return err
	}

	req := RunRequest{Trigger: "automation", TriggeredBy: sc.run.run.TriggeredBy, parent: sc.run}
	if currentTarget {
		req.targets = []*Target{sc.Target}
	}
	st, ar, err := e.begin(child, req, sc.Ctx, false)
	if err != nil {
		return err
	}
	sc.Logf("started automation %q (run %s)", child.Name, st.run.ID)
	e.execute(st)
	e.end(st, ar)
	sc.Logf("automation %q finished: %s", child.Name, st.run.Status)
	if st.run.Status != models.AutomationStatusSucceeded {
		if sc.Ctx.Err() != nil {
			return context.Cause(sc.Ctx)
		}
		return fmt.Errorf("automation %q %s: %s", child.Name, st.run.Status, st.run.Error)
	}
	return nil
}

func appendUniqueUint(list []uint, v uint) []uint {
	out := append([]uint{}, list...)
	for _, existing := range out {
		if existing == v {
			return out
		}
	}
	return append(out, v)
}

func truncate(s string, max int) string {
	if len(s) > max {
		return s[:max]
	}
	return s
}
