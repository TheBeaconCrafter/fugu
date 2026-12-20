// Package jobs runs Fugu's scheduled and manual backups: server backups (through the daemon
// that hosts the server, uploaded to a backup target), server restores and panel database +
// config backups. Every run is recorded as a models.BackupJob.
//
// Daemons without the Fugu backup extensions (upstream PufferPanel daemons) are supported with
// reduced features: the server must be stopped for a backup, completion is detected by watching
// the archive size and validating the archive while it is uploaded, archives are always kept on
// the daemon, and restores from a remote target are not possible.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/backup"
	"github.com/pufferpanel/pufferpanel/v3/backup/target"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/servers"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/spf13/viper"
	"gorm.io/gorm"
)

// Runner schedules and runs backup jobs.
type Runner struct {
	DB *gorm.DB
	// NodeClient returns the client for a node (replaced in tests).
	NodeClient func(node *models.Node) NodeClient
	Now        func() time.Time
	// Tick is how often due schedules are checked.
	Tick time.Duration
	// PollInterval is how often a running archive or restore is checked.
	PollInterval time.Duration
	// ArchiveTimeout bounds the wait for an archive or restore.
	ArchiveTimeout time.Duration
	// StableChecks is how many unchanged size polls mark an archive of an upstream daemon as done.
	StableChecks int
	// Upload holds the retry settings for uploads.
	Upload target.UploadOptions
	// PanelBackup writes a panel backup archive to output (replaced in tests).
	PanelBackup func(ctx context.Context, output string, exclude []string) error

	mu      sync.Mutex
	active  map[string]bool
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
		NodeClient: func(node *models.Node) NodeClient {
			return NewNodeClient(&services.Node{DB: db}, node)
		},
		Now:            time.Now,
		Tick:           30 * time.Second,
		PollInterval:   5 * time.Second,
		ArchiveTimeout: 12 * time.Hour,
		StableChecks:   3,
		Upload:         target.UploadOptions{Attempts: 3, Backoff: 10 * time.Second},
		PanelBackup:    createPanelBackup,
		active:         map[string]bool{},
		ctx:            ctx,
		cancel:         cancel,
	}
}

var (
	defaultRunner   *Runner
	defaultRunnerMu sync.Mutex
)

// SetDefault installs the runner used by the API.
func SetDefault(r *Runner) {
	defaultRunnerMu.Lock()
	defer defaultRunnerMu.Unlock()
	defaultRunner = r
}

// Default returns the runner used by the API, creating one (without scheduler) if needed.
func Default(db *gorm.DB) *Runner {
	defaultRunnerMu.Lock()
	defer defaultRunnerMu.Unlock()
	if defaultRunner == nil {
		defaultRunner = New(db)
	}
	return defaultRunner
}

// Start marks interrupted jobs as failed, schedules enabled policies and starts the scheduler.
func (r *Runner) Start() error {
	jobs := &services.BackupJobs{DB: r.DB}
	if err := jobs.FailInterrupted(r.Now().UTC()); err != nil {
		return err
	}
	if err := r.ScheduleUnscheduled(); err != nil {
		return err
	}
	r.mu.Lock()
	if r.started {
		r.mu.Unlock()
		return nil
	}
	r.started = true
	r.mu.Unlock()

	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		t := time.NewTicker(r.Tick)
		defer t.Stop()
		for {
			select {
			case <-r.ctx.Done():
				return
			case <-t.C:
				r.RunDue()
			}
		}
	}()
	return nil
}

// StopDefault stops the runner installed with SetDefault, if any.
func StopDefault() {
	defaultRunnerMu.Lock()
	r := defaultRunner
	defaultRunnerMu.Unlock()
	if r != nil {
		r.Stop()
	}
}

// Stop cancels running jobs and waits for them.
func (r *Runner) Stop() {
	r.cancel()
	r.wg.Wait()
}

// Wait blocks until no job is running (for tests).
func (r *Runner) Wait() {
	for {
		r.mu.Lock()
		n := len(r.active)
		r.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// ScheduleUnscheduled computes the next run of enabled policies that have none.
func (r *Runner) ScheduleUnscheduled() error {
	ps := &services.BackupPolicies{DB: r.DB}
	list, err := ps.Unscheduled()
	if err != nil {
		return err
	}
	for _, p := range list {
		next, ok, err := services.NextBackupRun(p, r.Now())
		if err != nil || !ok {
			continue
		}
		p.NextRunAt = &next
		if err = ps.Save(p); err != nil {
			return err
		}
	}
	return nil
}

// RunDue starts the jobs of all due policies.
func (r *Runner) RunDue() {
	ps := &services.BackupPolicies{DB: r.DB}
	now := r.Now()
	due, err := ps.Due(now.UTC())
	if err != nil {
		logging.Error.Printf("backup scheduler: %s", err)
		return
	}
	for _, p := range due {
		next, ok, err := services.NextBackupRun(p, now)
		if err != nil || !ok {
			p.NextRunAt = nil
		} else {
			p.NextRunAt = &next
		}
		if err = ps.Save(p); err != nil {
			logging.Error.Printf("backup scheduler: %s", err)
			continue
		}
		switch p.Scope {
		case models.BackupPolicyScopePanel:
			_, err = r.TriggerPanelBackup(models.BackupJobTriggerSchedule, nil)
		case models.BackupPolicyScopeServer:
			_, err = r.TriggerServerBackup(p.ServerID, models.BackupJobTriggerSchedule, nil)
		}
		if err != nil {
			logging.Error.Printf("backup scheduler: %s backup %s: %s", p.Scope, p.ServerID, err)
		}
	}
}

func (r *Runner) acquire(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active[key] {
		return false
	}
	r.active[key] = true
	return true
}

func (r *Runner) release(key string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.active, key)
}

// LockServer keeps backups and restores of a server from starting while the server is moved to another node
// (docs/features/server-move.md). ok is false while one of them runs; release ends the lock.
func (r *Runner) LockServer(serverId string) (release func(), ok bool) {
	key := serverKey(serverId)
	if !r.acquire(key) {
		return func() {}, false
	}
	var once sync.Once
	return func() { once.Do(func() { r.release(key) }) }, true
}

// IsActive reports whether a job holds the given key ("server:<id>" or "panel").
func (r *Runner) IsActive(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.active[key]
}

func serverKey(id string) string { return "server:" + id }

const panelKey = "panel"

// jobRun carries the state of one running job.
type jobRun struct {
	r    *Runner
	job  *models.BackupJob
	jobs *services.BackupJobs
}

func (r *Runner) newJob(kind, trigger, serverId string, userId *uint, policy *models.BackupPolicy) (*jobRun, error) {
	job := &models.BackupJob{
		Kind:      kind,
		Trigger:   trigger,
		ServerID:  serverId,
		UserID:    userId,
		Status:    models.BackupJobStatusRunning,
		StartedAt: r.Now().UTC(),
	}
	if policy != nil && policy.ID != 0 {
		id := policy.ID
		job.PolicyID = &id
	}
	jobs := &services.BackupJobs{DB: r.DB}
	if err := jobs.Create(job); err != nil {
		return nil, err
	}
	return &jobRun{r: r, job: job, jobs: jobs}, nil
}

func (j *jobRun) save() {
	if err := j.jobs.Save(j.job); err != nil {
		logging.Error.Printf("saving backup job %d: %s", j.job.ID, err)
	}
}

func (j *jobRun) finish(err error) {
	now := j.r.Now().UTC()
	j.job.FinishedAt = &now
	j.job.DurationMs = now.Sub(j.job.StartedAt).Milliseconds()
	if err != nil {
		j.job.Status = models.BackupJobStatusFailed
		j.job.Error = err.Error()
		logging.Error.Printf("backup job %d (%s %s) failed: %s", j.job.ID, j.job.Kind, j.job.ServerID, err)
	} else {
		j.job.Status = models.BackupJobStatusSuccess
	}
	j.save()
}

func (j *jobRun) warn(format string, args ...interface{}) {
	j.job.AddWarning(fmt.Sprintf(format, args...))
}

// setTarget records the target on the job.
func (j *jobRun) setTarget(t *models.BackupTarget) {
	if t.ID != 0 {
		id := t.ID
		j.job.TargetID = &id
	}
	j.job.TargetName = t.Name
	j.job.TargetType = t.Type
}

func (r *Runner) launch(key string, run *jobRun, fn func(ctx context.Context, run *jobRun) error) {
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer r.release(key)
		var err error
		func() {
			defer func() {
				if rec := recover(); rec != nil {
					err = fmt.Errorf("internal error: %v", rec)
				}
			}()
			err = fn(r.ctx, run)
		}()
		run.finish(err)
	}()
}

// TriggerServerBackup starts a backup of a server with its policy settings.
func (r *Runner) TriggerServerBackup(serverId, trigger string, userId *uint) (*models.BackupJob, error) {
	key := serverKey(serverId)
	if !r.acquire(key) {
		return nil, pufferpanel.ErrBackupJobRunning
	}
	policy, err := (&services.BackupPolicies{DB: r.DB}).Get(models.BackupPolicyScopeServer, serverId)
	if err != nil {
		r.release(key)
		return nil, err
	}
	run, err := r.newJob(models.BackupJobKindServerBackup, trigger, serverId, userId, policy)
	if err != nil {
		r.release(key)
		return nil, err
	}
	if policy.ID != 0 {
		now := run.job.StartedAt
		policy.LastRunAt = &now
		_ = (&services.BackupPolicies{DB: r.DB}).Save(policy)
	}
	job := *run.job
	r.launch(key, run, func(ctx context.Context, run *jobRun) error {
		return r.runServerBackup(ctx, run, policy)
	})
	return &job, nil
}

// TriggerPanelBackup starts a backup of the panel database and config.
func (r *Runner) TriggerPanelBackup(trigger string, userId *uint) (*models.BackupJob, error) {
	if !r.acquire(panelKey) {
		return nil, pufferpanel.ErrBackupJobRunning
	}
	policy, err := (&services.BackupPolicies{DB: r.DB}).Get(models.BackupPolicyScopePanel, "")
	if err != nil {
		r.release(panelKey)
		return nil, err
	}
	run, err := r.newJob(models.BackupJobKindPanelBackup, trigger, "", userId, policy)
	if err != nil {
		r.release(panelKey)
		return nil, err
	}
	if policy.ID != 0 {
		now := run.job.StartedAt
		policy.LastRunAt = &now
		_ = (&services.BackupPolicies{DB: r.DB}).Save(policy)
	}
	job := *run.job
	r.launch(panelKey, run, func(ctx context.Context, run *jobRun) error {
		return r.runPanelBackup(ctx, run, policy)
	})
	return &job, nil
}

// RestoreOptions controls a restore.
type RestoreOptions struct {
	// StopServer stops a running server before the restore and starts it again afterwards.
	StopServer bool
}

// TriggerServerRestore restores the archive of a finished server backup job.
func (r *Runner) TriggerServerRestore(serverId string, sourceJobId uint, opts RestoreOptions, userId *uint) (*models.BackupJob, error) {
	jobs := &services.BackupJobs{DB: r.DB}
	source, err := jobs.Get(sourceJobId)
	if err != nil {
		return nil, err
	}
	if source.ServerID != serverId || source.Kind != models.BackupJobKindServerBackup {
		return nil, gorm.ErrRecordNotFound
	}
	if !models.FromBackupJob(source).Restorable {
		return nil, pufferpanel.ErrBackupNotAvailable
	}
	key := serverKey(serverId)
	if !r.acquire(key) {
		return nil, pufferpanel.ErrBackupJobRunning
	}
	run, err := r.newJob(models.BackupJobKindServerRestore, models.BackupJobTriggerManual, serverId, userId, nil)
	if err != nil {
		r.release(key)
		return nil, err
	}
	sid := source.ID
	run.job.SourceJobID = &sid
	run.job.Size = source.Size
	run.job.Sha256 = source.Sha256
	run.job.TargetID = source.TargetID
	run.job.TargetName = source.TargetName
	run.job.TargetType = source.TargetType
	run.job.RemoteKey = source.RemoteKey
	run.save()
	job := *run.job
	r.launch(key, run, func(ctx context.Context, run *jobRun) error {
		return r.runServerRestore(ctx, run, source, opts)
	})
	return &job, nil
}

func (r *Runner) loadServer(serverId string) (*models.Server, NodeClient, error) {
	server, err := (&services.Server{DB: r.DB}).Get(serverId)
	if err != nil {
		return nil, nil, err
	}
	if server == nil {
		return nil, nil, errors.New("server not found")
	}
	return server, r.NodeClient(&server.Node), nil
}

// loadTarget opens the policy's target. nil (with no error) means no target.
func (r *Runner) loadTarget(id *uint) (*models.BackupTarget, target.Target, error) {
	if id == nil {
		return nil, nil, nil
	}
	ts := &services.BackupTargets{DB: r.DB}
	t, err := ts.Get(*id)
	if err != nil {
		return nil, nil, fmt.Errorf("backup target %d: %w", *id, err)
	}
	impl, err := ts.Open(t)
	if err != nil {
		return nil, nil, fmt.Errorf("backup target %q: %w", t.Name, err)
	}
	return t, impl, nil
}

// archiveExt returns the extension of an archive file name ("x.tar.gz" -> "tar.gz").
func archiveExt(name string) string {
	_, base := target.SplitKey(name)
	if i := strings.Index(base, "."); i >= 0 {
		return base[i+1:]
	}
	return "tar.gz"
}

func (r *Runner) sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func (r *Runner) runServerBackup(ctx context.Context, run *jobRun, policy *models.BackupPolicy) error {
	serverId := run.job.ServerID
	_, client, err := r.loadServer(serverId)
	if err != nil {
		return err
	}
	tModel, tgt, err := r.loadTarget(policy.TargetID)
	if err != nil {
		return err
	}
	if tModel != nil {
		run.setTarget(tModel)
		run.save()
	}

	fugu := client.FuguBackups(ctx)
	if !fugu && policy.Format != "" && policy.Format != servers.DefaultBackupFormat {
		run.warn("the node does not support the %s format, a tar.gz archive is created", policy.Format)
	}

	running, err := client.Status(ctx, serverId)
	if err != nil {
		return fmt.Errorf("getting server status: %w", err)
	}

	if running && policy.PreCommand != "" {
		if err = client.SendCommand(ctx, serverId, policy.PreCommand); err != nil {
			run.warn("pre-backup command failed: %s", err)
		} else if policy.CommandDelaySeconds > 0 {
			if err = r.sleep(ctx, time.Duration(policy.CommandDelaySeconds)*time.Second); err != nil {
				return err
			}
		}
	}

	stopped := false
	live := false
	if running {
		switch {
		case policy.StopServer:
			if err = client.Stop(ctx, serverId); err != nil {
				return fmt.Errorf("stopping server: %w", err)
			}
			stopped = true
		case fugu:
			live = true
		default:
			return errors.New("the server is running and its node cannot back up running servers: enable \"stop server during backup\" or update the node to Fugu")
		}
	}

	restart := func() {
		if !stopped {
			return
		}
		stopped = false
		if err := client.Start(context.WithoutCancel(ctx), serverId); err != nil {
			run.warn("starting the server again failed: %s", err)
		}
	}
	defer restart()

	format := ""
	if fugu {
		format = policy.Format
	}
	fileName, err := client.CreateBackup(ctx, serverId, format, live)
	if err != nil {
		return fmt.Errorf("starting backup: %w", err)
	}
	run.job.FileName = fileName

	name := "Scheduled backup"
	if run.job.Trigger == models.BackupJobTriggerManual {
		name = "Backup"
	}
	name = fmt.Sprintf("%s %s", name, run.job.StartedAt.Format("2006-01-02 15:04 UTC"))
	record := &models.Backup{Name: name, FileName: fileName, ServerID: serverId}
	bs := &services.Backup{DB: r.DB}
	if err = bs.Create(record); err != nil {
		return err
	}
	rid := record.ID
	run.job.LocalBackupID = &rid
	if run.job.Trigger == models.BackupJobTriggerManual && run.job.UserID != nil {
		// per-user backup limits count the backups a user started (docs/features/server-access.md)
		if err := (&services.ServerLimits{DB: r.DB}).RecordBackupOwner(record, *run.job.UserID); err != nil {
			run.warn("recording who started the backup failed: %s", err)
		}
	}
	run.save()

	state, err := r.waitForArchive(ctx, client, fugu, serverId, servers.BackupOpBackup, fileName)
	if live && policy.PostCommand != "" {
		if cerr := client.SendCommand(context.WithoutCancel(ctx), serverId, policy.PostCommand); cerr != nil {
			run.warn("post-backup command failed: %s", cerr)
		}
	}
	restart()
	if err != nil {
		return err
	}
	run.job.Size = state.Size
	run.job.Sha256 = state.Sha256
	if !fugu {
		run.warn("the node cannot report when a backup is finished; completion was detected from the archive size")
	}
	run.save()

	now := r.Now()
	if tgt != nil {
		key := target.JoinKey("servers", serverId, target.ArchiveName(run.job.StartedAt, strconv.FormatUint(uint64(run.job.ID), 10), archiveExt(fileName)))
		opts := r.Upload
		opts.ExpectedSha256 = state.Sha256
		opts.VerifyChecksum = tModel.VerifyChecksum
		opts.OnRetry = func(attempt int, err error) {
			logging.Info.Printf("backup job %d: upload attempt %d after error: %s", run.job.ID, attempt, err)
		}
		if !fugu && strings.HasSuffix(fileName, ".tar.gz") {
			opts.Validate = target.ValidateTarGz
		}
		res, err := target.Upload(ctx, tgt, key, func(ctx context.Context) (io.ReadCloser, int64, error) {
			return client.OpenBackup(ctx, serverId, fileName)
		}, opts)
		if err != nil {
			return fmt.Errorf("uploading to %s: %w", tModel.Name, err)
		}
		run.job.RemoteKey = key
		run.job.Size = res.Size
		run.job.Sha256 = res.Sha256
		run.job.Verified = true
		if res.Attempts > 1 {
			run.warn("upload needed %d attempts", res.Attempts)
		}
		run.save()

		if !policy.KeepLocal {
			if fugu {
				if err = client.DeleteBackup(ctx, serverId, fileName); err != nil {
					run.warn("removing the archive from the node failed: %s", err)
				} else {
					_ = bs.Delete(rid)
					run.job.LocalBackupID = nil
				}
			} else {
				run.warn("the archive is kept on the node: restoring from the backup target needs a Fugu node")
			}
		}

		deleted, err := target.Prune(ctx, tgt, target.JoinKey("servers", serverId), services.BackupRetention(policy), now)
		if err != nil {
			run.warn("applying retention on %s failed: %s", tModel.Name, err)
		}
		if err = run.jobs.MarkPruned(tModel.ID, deleted); err != nil {
			run.warn("recording retention failed: %s", err)
		}
	} else if fugu || state.Size > 0 {
		run.job.Verified = state.Sha256 != ""
	}
	run.save()

	r.pruneLocal(ctx, run, client, policy, now)
	return nil
}

// pruneLocal applies the retention policy to the archives scheduled backups left on the daemon.
// Backups created through the upstream API are never touched.
func (r *Runner) pruneLocal(ctx context.Context, run *jobRun, client NodeClient, policy *models.BackupPolicy, now time.Time) {
	retention := services.BackupRetention(policy)
	if !retention.Enabled() {
		return
	}
	stored, err := run.jobs.LocalArtifacts(run.job.ServerID)
	if err != nil {
		run.warn("applying retention on the node failed: %s", err)
		return
	}
	// the running job is not marked successful yet but counts as the newest archive
	list := make([]*models.BackupJob, 0, len(stored)+1)
	if run.job.LocalBackupID != nil {
		list = append(list, run.job)
	}
	for _, j := range stored {
		if j.ID != run.job.ID {
			list = append(list, j)
		}
	}
	bs := &services.Backup{DB: r.DB}
	for _, old := range target.ExpiredBy(list, func(j *models.BackupJob) time.Time { return j.StartedAt }, retention, now) {
		if old.ID == run.job.ID || old.LocalBackupID == nil {
			continue
		}
		record, err := bs.Get(old.ServerID, *old.LocalBackupID)
		if err == nil && record != nil {
			if err = client.DeleteBackup(ctx, old.ServerID, record.FileName); err != nil {
				run.warn("removing old archive %s from the node failed: %s", record.FileName, err)
				continue
			}
			_ = bs.Delete(record.ID)
		}
		old.LocalBackupID = nil
		if old.RemoteKey == "" {
			old.Pruned = true
		}
		if err = run.jobs.Save(old); err != nil {
			run.warn("recording retention failed: %s", err)
		}
	}
}

// waitForArchive waits until a backup (or restore) is finished.
func (r *Runner) waitForArchive(ctx context.Context, client NodeClient, fugu bool, serverId, op, fileName string) (ArchiveState, error) {
	ctx, cancel := context.WithTimeout(ctx, r.ArchiveTimeout)
	defer cancel()

	if fugu {
		missing := 0
		for {
			s, err := client.BackupState(ctx, serverId, op, fileName)
			if err != nil {
				return s, fmt.Errorf("checking %s state: %w", op, err)
			}
			switch s.State {
			case servers.BackupStateDone:
				return s, nil
			case servers.BackupStateFailed:
				if s.Error == "" {
					s.Error = "unknown error"
				}
				return s, fmt.Errorf("%s failed on the node: %s", op, s.Error)
			case servers.BackupStateMissing:
				missing++
				if missing > 3 {
					return s, fmt.Errorf("%s archive %s does not exist on the node", op, fileName)
				}
			}
			if err = r.sleep(ctx, r.PollInterval); err != nil {
				return s, fmt.Errorf("waiting for %s: %w", op, err)
			}
		}
	}

	if op != servers.BackupOpBackup {
		return ArchiveState{}, nil
	}
	// upstream daemon: the archive is done once its size stops changing
	var last int64 = -1
	stable := 0
	for {
		if err := r.sleep(ctx, r.PollInterval); err != nil {
			return ArchiveState{}, fmt.Errorf("waiting for backup: %w", err)
		}
		rc, size, err := client.OpenBackup(ctx, serverId, fileName)
		if err == nil {
			_ = rc.Close()
			if size > 0 && size == last {
				stable++
				if stable >= r.StableChecks {
					return ArchiveState{State: servers.BackupStateDone, Size: size}, nil
				}
			} else {
				stable = 0
			}
			last = size
		}
	}
}

func (r *Runner) runServerRestore(ctx context.Context, run *jobRun, source *models.BackupJob, opts RestoreOptions) error {
	serverId := run.job.ServerID
	_, client, err := r.loadServer(serverId)
	if err != nil {
		return err
	}
	fugu := client.FuguBackups(ctx)
	bs := &services.Backup{DB: r.DB}

	fileName := ""
	if source.LocalBackupID != nil {
		record, err := bs.Get(serverId, *source.LocalBackupID)
		if err == nil && record != nil {
			fileName = record.FileName
			if fugu {
				s, err := client.BackupState(ctx, serverId, servers.BackupOpBackup, fileName)
				if err != nil || s.State != servers.BackupStateDone {
					fileName = ""
				}
			}
		}
	}

	uploaded := false
	if fileName == "" {
		if source.RemoteKey == "" || source.Pruned {
			return pufferpanel.ErrBackupNotAvailable
		}
		if !fugu {
			return pufferpanel.ErrBackupFeatureUnsupported("restoring from a backup target")
		}
		tModel, tgt, err := r.loadTarget(source.TargetID)
		if err != nil {
			return err
		}
		if tgt == nil {
			return pufferpanel.ErrBackupNotAvailable
		}
		fileName = fmt.Sprintf("restore-%d-%s.%s", run.job.ID, r.Now().UTC().Format("20060102T150405Z"), archiveExt(source.RemoteKey))
		rc, size, err := tgt.Get(ctx, source.RemoteKey)
		if err != nil {
			return fmt.Errorf("downloading from %s: %w", tModel.Name, err)
		}
		err = client.UploadBackup(ctx, serverId, fileName, rc, size)
		_ = rc.Close()
		if err != nil {
			return fmt.Errorf("sending the archive to the node: %w", err)
		}
		uploaded = true
	}
	run.job.FileName = fileName
	run.save()

	running, err := client.Status(ctx, serverId)
	if err != nil {
		return fmt.Errorf("getting server status: %w", err)
	}
	stopped := false
	if running {
		if !opts.StopServer {
			return pufferpanel.ErrServerRunning
		}
		if err = client.Stop(ctx, serverId); err != nil {
			return fmt.Errorf("stopping server: %w", err)
		}
		stopped = true
	}

	if err = client.Restore(ctx, serverId, fileName); err != nil {
		return fmt.Errorf("starting restore: %w", err)
	}

	if !fugu {
		run.warn("the node cannot report when a restore is finished; check the server console")
		if stopped {
			run.warn("the server was stopped for the restore and is not started automatically on this node")
		}
		return nil
	}

	_, err = r.waitForArchive(ctx, client, fugu, serverId, servers.BackupOpRestore, fileName)
	if uploaded {
		if derr := client.DeleteBackup(context.WithoutCancel(ctx), serverId, fileName); derr != nil {
			run.warn("removing the downloaded archive from the node failed: %s", derr)
		}
	}
	if err != nil {
		return err
	}
	if stopped {
		if err = client.Start(context.WithoutCancel(ctx), serverId); err != nil {
			run.warn("starting the server again failed: %s", err)
		}
	}
	return nil
}

func (r *Runner) runPanelBackup(ctx context.Context, run *jobRun, policy *models.BackupPolicy) error {
	tModel, tgt, err := r.loadTarget(policy.TargetID)
	if err != nil {
		return err
	}
	if tModel == nil {
		tModel = services.DefaultPanelTarget()
		tgt, err = (&services.BackupTargets{DB: r.DB}).Open(tModel)
		if err != nil {
			return err
		}
	}
	run.setTarget(tModel)
	run.save()

	workRoot := config.PanelBackupsFolder.Value()
	if err = os.MkdirAll(workRoot, 0700); err != nil {
		return err
	}
	work, err := os.MkdirTemp(workRoot, ".work-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	id, _ := uuid.NewV4()
	output := filepath.Join(work, id.String()+".tar.gz")
	exclude := []string{workRoot}
	if targets, err := (&services.BackupTargets{DB: r.DB}).List(); err == nil {
		for _, t := range targets {
			if t.Type == target.TypeLocal {
				if l, err := localTargetPath(t); err == nil {
					exclude = append(exclude, l)
				}
			}
		}
	}
	if err = r.PanelBackup(ctx, output, exclude); err != nil {
		return fmt.Errorf("creating panel backup: %w", err)
	}

	key := target.JoinKey("panel", target.ArchiveName(run.job.StartedAt, strconv.FormatUint(uint64(run.job.ID), 10), "tar.gz"))
	opts := r.Upload
	opts.VerifyChecksum = tModel.VerifyChecksum
	res, err := target.Upload(ctx, tgt, key, func(ctx context.Context) (io.ReadCloser, int64, error) {
		f, err := os.Open(output)
		if err != nil {
			return nil, 0, err
		}
		fi, err := f.Stat()
		if err != nil {
			_ = f.Close()
			return nil, 0, err
		}
		return f, fi.Size(), nil
	}, opts)
	if err != nil {
		return fmt.Errorf("uploading to %s: %w", tModel.Name, err)
	}
	run.job.FileName = filepath.Base(key)
	run.job.RemoteKey = key
	run.job.Size = res.Size
	run.job.Sha256 = res.Sha256
	run.job.Verified = true
	run.save()

	deleted, err := target.Prune(ctx, tgt, "panel", services.BackupRetention(policy), r.Now())
	if err != nil {
		run.warn("applying retention on %s failed: %s", tModel.Name, err)
	}
	if tModel.ID != 0 {
		err = run.jobs.MarkPruned(tModel.ID, deleted)
	} else {
		err = run.jobs.MarkPrunedDefault(deleted)
	}
	if err != nil {
		run.warn("recording retention failed: %s", err)
	}
	return nil
}

func localTargetPath(t *models.BackupTarget) (string, error) {
	var cfg target.LocalConfig
	if err := json.Unmarshal([]byte(t.Config), &cfg); err != nil {
		return "", err
	}
	return cfg.Path, nil
}

// createPanelBackup writes a backup of config.json, the database and the SFTP host key with the
// backup package (the same format as "fugu backup create").
func createPanelBackup(ctx context.Context, output string, exclude []string) error {
	configPath := viper.ConfigFileUsed()
	if configPath == "" {
		configPath = config.LocateConfigFile()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return createPanelBackupFrom(configPath, output, exclude)
}

func createPanelBackupFrom(configPath, output string, exclude []string) error {
	opts := backup.CreateOptions{
		ConfigPath:   configPath,
		Output:       output,
		ExcludePaths: exclude,
		Log: func(format string, args ...interface{}) {
			logging.Debug.Printf("panel backup: "+format, args...)
		},
	}
	_, err := backup.Create(opts)
	return err
}

// OpenPanelBackup opens the archive of a finished panel backup job for download.
func OpenPanelBackup(ctx context.Context, db *gorm.DB, job *models.BackupJob) (io.ReadCloser, int64, error) {
	if job.Kind != models.BackupJobKindPanelBackup || job.Status != models.BackupJobStatusSuccess || job.RemoteKey == "" || job.Pruned {
		return nil, 0, pufferpanel.ErrBackupNotAvailable
	}
	ts := &services.BackupTargets{DB: db}
	var tModel *models.BackupTarget
	var err error
	if job.TargetID == nil {
		tModel = services.DefaultPanelTarget()
	} else if tModel, err = ts.Get(*job.TargetID); err != nil {
		return nil, 0, err
	}
	tgt, err := ts.Open(tModel)
	if err != nil {
		return nil, 0, err
	}
	rc, size, err := tgt.Get(ctx, job.RemoteKey)
	if errors.Is(err, target.ErrNotFound) {
		return nil, 0, pufferpanel.ErrBackupNotAvailable
	}
	return rc, size, err
}
