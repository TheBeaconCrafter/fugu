package panel

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/restic"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/robfig/cron/v3"
	"gorm.io/gorm"
)

// Errors of the panel API.
var (
	ErrProfileNotFound = pufferpanel.CreateError("restic profile not found", "ErrResticProfileNotFound")
	ErrNodeNotFound    = pufferpanel.CreateError("node not found", "ErrResticNodeNotFound")
	ErrProfileBusy     = pufferpanel.CreateError("a run of this profile is still running", "ErrResticProfileBusy")
	ErrSecret          = pufferpanel.CreateError("a stored restic secret cannot be decrypted (was panel.backups.secretKey changed?), enter it again", "ErrResticSecret")
)

// Triggers of a run.
const (
	TriggerManual   = "manual"
	TriggerSchedule = "schedule"
	TriggerJob      = "job"
)

const maxRunLog = 60 * 1024

var cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// ProfileView is a profile as the API returns it. Secrets are write-only: only whether they are set.
type ProfileView struct {
	ID              uint       `json:"id"`
	Name            string     `json:"name"`
	NodeID          uint       `json:"nodeId"`
	NodeName        string     `json:"nodeName"`
	Repository      string     `json:"repository"`
	HasPassword     bool       `json:"hasPassword"`
	HasRcloneConfig bool       `json:"hasRcloneConfig"`
	EnvKeys         []string   `json:"envKeys"`
	Host            string     `json:"host"`
	Tags            []string   `json:"tags"`
	Paths           []string   `json:"paths"`
	AllowedRoots    []string   `json:"allowedRoots"`
	Excludes        []string   `json:"excludes"`
	Flags           []string   `json:"flags"`
	Schedule        string     `json:"schedule"`
	Timezone        string     `json:"timezone"`
	NextRunAt       *time.Time `json:"nextRunAt,omitempty"`
	KeepLast        int        `json:"keepLast"`
	KeepDaily       int        `json:"keepDaily"`
	KeepWeekly      int        `json:"keepWeekly"`
	KeepMonthly     int        `json:"keepMonthly"`
	InitRepo        bool       `json:"initRepo"`
	// Warnings point out settings to double-check (paths outside the servers folder).
	Warnings  []string  `json:"warnings"`
	LastRun   *RunView  `json:"lastRun,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ProfileRequest creates or changes a profile. On PUT, Password, RcloneConfig and Env left out (null) keep their
// stored value; "" (or {}) clears RcloneConfig and Env. The password cannot be cleared.
type ProfileRequest struct {
	Name         string             `json:"name"`
	NodeID       uint               `json:"nodeId"`
	Repository   string             `json:"repository"`
	Password     *string            `json:"password,omitempty"`
	RcloneConfig *string            `json:"rcloneConfig,omitempty"`
	Env          *map[string]string `json:"env,omitempty"`
	Host         string             `json:"host"`
	Tags         []string           `json:"tags"`
	Paths        []string           `json:"paths"`
	AllowedRoots []string           `json:"allowedRoots"`
	Excludes     []string           `json:"excludes"`
	Flags        []string           `json:"flags"`
	Schedule     string             `json:"schedule"`
	Timezone     string             `json:"timezone"`
	KeepLast     int                `json:"keepLast"`
	KeepDaily    int                `json:"keepDaily"`
	KeepWeekly   int                `json:"keepWeekly"`
	KeepMonthly  int                `json:"keepMonthly"`
	InitRepo     bool               `json:"initRepo"`
}

// RunView is a run as the API returns it.
type RunView struct {
	ID           uint                 `json:"id"`
	ProfileID    uint                 `json:"profileId"`
	ProfileName  string               `json:"profileName"`
	NodeID       uint                 `json:"nodeId"`
	DaemonRunID  string               `json:"daemonRunId"`
	Status       string               `json:"status"`
	Trigger      string               `json:"trigger"`
	SnapshotID   string               `json:"snapshotId"`
	BytesAdded   int64                `json:"bytesAdded"`
	DurationMs   int64                `json:"durationMs"`
	Error        string               `json:"error"`
	CreatedBy    uint                 `json:"createdBy"`
	NetworkJobID *uint                `json:"networkJobId,omitempty"`
	StartedAt    time.Time            `json:"startedAt"`
	FinishedAt   *time.Time           `json:"finishedAt,omitempty"`
	Phase        string               `json:"phase,omitempty"`
	Progress     *restic.Progress     `json:"progress,omitempty"`
	Summary      *restic.Summary      `json:"summary,omitempty"`
	Forget       *restic.ForgetResult `json:"forget,omitempty"`
	// Log is only in GET /api/restic/runs/:id.
	Log []string `json:"log,omitempty"`
}

// runDetails is what restic_runs.summary stores.
type runDetails struct {
	Phase    string               `json:"phase,omitempty"`
	Progress *restic.Progress     `json:"progress,omitempty"`
	Summary  *restic.Summary      `json:"summary,omitempty"`
	Forget   *restic.ForgetResult `json:"forget,omitempty"`
}

// CapabilitiesView is GET /api/restic/capabilities/:nodeId.
type CapabilitiesView struct {
	NodeID uint `json:"nodeId"`
	// Supported is false for upstream PufferPanel daemons (no fugu-restic feature); Message says why.
	Supported bool                 `json:"supported"`
	Message   string               `json:"message,omitempty"`
	Restic    *restic.Capabilities `json:"capabilities,omitempty"`
}

// Service manages profiles and runs.
type Service struct {
	DB           *gorm.DB
	Nodes        NodeAPI
	Now          func() time.Time
	PollInterval time.Duration
	// Tick is how often the schedule is checked.
	Tick time.Duration

	mu      sync.Mutex
	pollers map[uint]chan struct{}
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	started bool
}

// New returns a service with production defaults.
func New(db *gorm.DB) *Service {
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{DB: db, Nodes: &DaemonAPI{DB: db}, Now: time.Now, PollInterval: 2 * time.Second, Tick: 30 * time.Second,
		pollers: map[uint]chan struct{}{}, ctx: ctx, cancel: cancel}
}

var (
	defaultMu  sync.Mutex
	defaultSvc *Service
)

// SetDefault installs the service the API uses (startup and tests).
func SetDefault(s *Service) {
	defaultMu.Lock()
	defer defaultMu.Unlock()
	defaultSvc = s
}

// Default returns the service the API uses, creating one (without scheduler) if needed.
func Default(db *gorm.DB) *Service {
	defaultMu.Lock()
	defer defaultMu.Unlock()
	if defaultSvc == nil {
		defaultSvc = New(db)
	}
	return defaultSvc
}

// StopDefault stops the default service's scheduler and pollers (shutdown). Runs keep going on the nodes and are
// picked up again at the next start.
func StopDefault() {
	defaultMu.Lock()
	s := defaultSvc
	defaultMu.Unlock()
	if s != nil {
		s.Stop()
	}
}

// Stop ends the scheduler and pollers.
func (s *Service) Stop() {
	s.cancel()
	s.wg.Wait()
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func decodeList(raw string) []string {
	var l []string
	_ = json.Unmarshal([]byte(raw), &l)
	if l == nil {
		l = []string{}
	}
	return l
}

func encodeList(l []string) string {
	if l == nil {
		l = []string{}
	}
	data, _ := json.Marshal(l)
	return string(data)
}

// spec returns the restic part of a stored profile.
func spec(p *models.ResticProfile) restic.Spec {
	return restic.Spec{Repository: p.Repository, Host: p.Host, Paths: decodeList(p.RawPaths),
		AllowedRoots: decodeList(p.RawAllowedRoots), Excludes: decodeList(p.RawExcludes), Tags: decodeList(p.RawTags),
		Flags: decodeList(p.RawFlags)}
}

func retention(p *models.ResticProfile) restic.Retention {
	return restic.Retention{KeepLast: p.KeepLast, KeepDaily: p.KeepDaily, KeepWeekly: p.KeepWeekly, KeepMonthly: p.KeepMonthly}
}

func (s *Service) nodeName(id uint) string {
	var n models.Node
	if s.DB.Select("id", "name").First(&n, id).Error != nil {
		return ""
	}
	return n.Name
}

func (s *Service) view(p *models.ResticProfile) ProfileView {
	sp := spec(p)
	v := ProfileView{ID: p.ID, Name: p.Name, NodeID: p.NodeID, NodeName: s.nodeName(p.NodeID), Repository: p.Repository,
		HasPassword: p.EncryptedPassword != "", HasRcloneConfig: p.EncryptedRcloneConfig != "", EnvKeys: []string{},
		Host: p.Host, Tags: sp.Tags, Paths: sp.Paths, AllowedRoots: sp.AllowedRoots, Excludes: sp.Excludes, Flags: sp.Flags,
		Schedule: p.Schedule, Timezone: p.Timezone, NextRunAt: p.NextRunAt, KeepLast: p.KeepLast, KeepDaily: p.KeepDaily,
		KeepWeekly: p.KeepWeekly, KeepMonthly: p.KeepMonthly, InitRepo: p.InitRepo, Warnings: warnings(sp),
		CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt}
	if env, err := decryptEnv(p.EncryptedEnv); err == nil {
		for k := range env {
			v.EnvKeys = append(v.EnvKeys, k)
		}
		sort.Strings(v.EnvKeys)
	}
	var last models.ResticRun
	if s.DB.Where("profile_id = ?", p.ID).Order("id DESC").Limit(1).Find(&last).Error == nil && last.ID != 0 {
		rv := runView(&last, p.Name, false)
		v.LastRun = &rv
	}
	return v
}

func warnings(sp restic.Spec) []string {
	w := []string{}
	for _, p := range sp.OutsideDefault() {
		w = append(w, p+" is outside the node's servers folder (allowed by the profile's allowed roots)")
	}
	if len(sp.Paths) == 0 {
		w = append(w, "no paths: the node's servers folder is backed up")
	}
	return w
}

func decryptEnv(enc string) (map[string]string, error) {
	plain, err := services.DecryptBackupSecret(enc)
	if err != nil {
		return nil, err
	}
	env := map[string]string{}
	if plain != "" {
		if err = json.Unmarshal([]byte(plain), &env); err != nil {
			return nil, err
		}
	}
	return env, nil
}

// ListProfiles returns every profile, by name.
func (s *Service) ListProfiles() ([]ProfileView, error) {
	var list []models.ResticProfile
	if err := s.DB.Order("name, id").Find(&list).Error; err != nil {
		return nil, err
	}
	out := make([]ProfileView, 0, len(list))
	for i := range list {
		out = append(out, s.view(&list[i]))
	}
	return out, nil
}

func (s *Service) load(id uint) (*models.ResticProfile, error) {
	var p models.ResticProfile
	err := s.DB.First(&p, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrProfileNotFound
	}
	return &p, err
}

// GetProfile returns one profile.
func (s *Service) GetProfile(id uint) (*ProfileView, error) {
	p, err := s.load(id)
	if err != nil {
		return nil, err
	}
	v := s.view(p)
	return &v, nil
}

// apply validates req and writes it into p (create when p.ID is 0).
func (s *Service) apply(p *models.ResticProfile, req *ProfileRequest) error {
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 100 {
		return restic.Invalid("name is required (at most 100 characters)")
	}
	if req.NodeID == 0 {
		return restic.Invalid("nodeId is required")
	}
	var node models.Node
	if err := s.DB.Select("id").First(&node, req.NodeID).Error; err != nil {
		return restic.Invalid("node %d does not exist", req.NodeID)
	}
	sp, err := restic.Spec{Repository: req.Repository, Host: req.Host, Paths: req.Paths, AllowedRoots: req.AllowedRoots,
		Excludes: req.Excludes, Tags: req.Tags, Flags: req.Flags}.Normalize()
	if err != nil {
		return err
	}
	ret := restic.Retention{KeepLast: req.KeepLast, KeepDaily: req.KeepDaily, KeepWeekly: req.KeepWeekly, KeepMonthly: req.KeepMonthly}
	if err = restic.ValidateRetention(ret); err != nil {
		return err
	}
	schedule := strings.TrimSpace(req.Schedule)
	tz := strings.TrimSpace(req.Timezone)
	if schedule != "" {
		if _, err = cronParser.Parse(schedule); err != nil {
			return restic.Invalid("schedule %q is not a valid cron expression: %s", schedule, err.Error())
		}
	}
	if tz != "" {
		if _, err = time.LoadLocation(tz); err != nil {
			return restic.Invalid("unknown timezone %q", tz)
		}
	}

	if req.Password != nil {
		if *req.Password == "" {
			return restic.Invalid("the repository password cannot be empty")
		}
		if p.EncryptedPassword, err = services.EncryptBackupSecret(*req.Password); err != nil {
			return err
		}
	} else if p.ID == 0 || p.EncryptedPassword == "" {
		return restic.Invalid("the repository password is required")
	}
	if req.RcloneConfig != nil {
		if len(*req.RcloneConfig) > 60*1024 {
			return restic.Invalid("the rclone config is larger than 60 KB")
		}
		if p.EncryptedRcloneConfig, err = services.EncryptBackupSecret(*req.RcloneConfig); err != nil {
			return err
		}
	}
	if req.Env != nil {
		env := *req.Env
		if err = restic.ValidateEnv(env); err != nil {
			return err
		}
		p.EncryptedEnv = ""
		if len(env) > 0 {
			data, _ := json.Marshal(env)
			if p.EncryptedEnv, err = services.EncryptBackupSecret(string(data)); err != nil {
				return err
			}
		}
	}

	p.Name = name
	p.NodeID = req.NodeID
	p.Repository = sp.Repository
	p.Host = sp.Host
	p.RawPaths = encodeList(sp.Paths)
	p.RawAllowedRoots = encodeList(sp.AllowedRoots)
	p.RawExcludes = encodeList(sp.Excludes)
	p.RawTags = encodeList(sp.Tags)
	p.RawFlags = encodeList(sp.Flags)
	p.KeepLast, p.KeepDaily, p.KeepWeekly, p.KeepMonthly = ret.KeepLast, ret.KeepDaily, ret.KeepWeekly, ret.KeepMonthly
	p.InitRepo = req.InitRepo
	if p.Schedule != schedule || p.Timezone != tz || p.ID == 0 {
		p.Schedule, p.Timezone = schedule, tz
		p.NextRunAt = s.nextRun(p, s.now())
	}
	return nil
}

func (s *Service) nextRun(p *models.ResticProfile, after time.Time) *time.Time {
	if p.Schedule == "" {
		return nil
	}
	sched, err := cronParser.Parse(p.Schedule)
	if err != nil {
		return nil
	}
	loc := time.Local
	if p.Timezone != "" {
		if l, err := time.LoadLocation(p.Timezone); err == nil {
			loc = l
		}
	}
	next := sched.Next(after.In(loc))
	if next.IsZero() {
		return nil
	}
	next = next.UTC()
	return &next
}

// CreateProfile stores a new profile.
func (s *Service) CreateProfile(req *ProfileRequest) (*ProfileView, error) {
	p := &models.ResticProfile{}
	if err := s.apply(p, req); err != nil {
		return nil, err
	}
	if err := s.DB.Create(p).Error; err != nil {
		return nil, err
	}
	v := s.view(p)
	return &v, nil
}

// UpdateProfile changes a profile.
func (s *Service) UpdateProfile(id uint, req *ProfileRequest) (*ProfileView, error) {
	p, err := s.load(id)
	if err != nil {
		return nil, err
	}
	if err = s.apply(p, req); err != nil {
		return nil, err
	}
	// Save writes every column, so cleared secrets and zero values are stored too
	if err = s.DB.Save(p).Error; err != nil {
		return nil, err
	}
	v := s.view(p)
	return &v, nil
}

// DeleteProfile deletes a profile and its run history. Refused while a run is active.
func (s *Service) DeleteProfile(id uint) error {
	if _, err := s.load(id); err != nil {
		return err
	}
	var n int64
	s.DB.Model(&models.ResticRun{}).Where("profile_id = ? AND status = ?", id, restic.StatusRunning).Count(&n)
	if n > 0 {
		return ErrProfileBusy
	}
	return s.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("profile_id = ?", id).Delete(&models.ResticRun{}).Error; err != nil {
			return err
		}
		return tx.Delete(&models.ResticProfile{}, id).Error
	})
}

func (s *Service) node(id uint) (*models.Node, error) {
	n, err := (&services.Node{DB: s.DB}).Get(id)
	if err != nil || n == nil {
		return nil, ErrNodeNotFound
	}
	return n, nil
}

// Capabilities asks a node whether restic and rclone are installed. Upstream daemons answer supported: false.
func (s *Service) Capabilities(ctx context.Context, nodeID uint) (*CapabilitiesView, error) {
	n, err := s.node(nodeID)
	if err != nil {
		return nil, err
	}
	ok, err := s.Nodes.Supports(ctx, n)
	if err != nil {
		return nil, err
	}
	if !ok {
		return &CapabilitiesView{NodeID: nodeID, Supported: false, Message: restic.ErrNodeUnsupported.Message}, nil
	}
	c, err := s.Nodes.Capabilities(ctx, n)
	if err != nil {
		return nil, err
	}
	return &CapabilitiesView{NodeID: nodeID, Supported: true, Restic: &c}, nil
}

// runRequest builds the daemon request of a profile, secrets decrypted.
func runRequest(p *models.ResticProfile) (*restic.RunRequest, error) {
	pw, err := services.DecryptBackupSecret(p.EncryptedPassword)
	if err != nil {
		return nil, ErrSecret
	}
	rc, err := services.DecryptBackupSecret(p.EncryptedRcloneConfig)
	if err != nil {
		return nil, ErrSecret
	}
	env, err := decryptEnv(p.EncryptedEnv)
	if err != nil {
		return nil, ErrSecret
	}
	req := &restic.RunRequest{Spec: spec(p), Password: pw, RcloneConfig: rc, Env: env, Init: p.InitRepo, Label: p.Name}
	if r := retention(p); !r.IsZero() {
		req.Forget = &r
	}
	return req, nil
}

// Run starts a run of a profile on its node and polls it in the background. The returned run is "running".
func (s *Service) Run(ctx context.Context, profileID uint, trigger string, userID uint, jobID *uint) (*RunView, error) {
	p, err := s.load(profileID)
	if err != nil {
		return nil, err
	}
	var busy int64
	s.DB.Model(&models.ResticRun{}).Where("profile_id = ? AND status = ?", p.ID, restic.StatusRunning).Count(&busy)
	if busy > 0 {
		return nil, ErrProfileBusy
	}
	n, err := s.node(p.NodeID)
	if err != nil {
		return nil, err
	}
	ok, err := s.Nodes.Supports(ctx, n)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, restic.ErrNodeUnsupported
	}
	req, err := runRequest(p)
	if err != nil {
		return nil, err
	}
	st, err := s.Nodes.Start(ctx, n, req)
	if err != nil {
		return nil, err
	}
	run := &models.ResticRun{ProfileID: p.ID, NodeID: p.NodeID, DaemonRunID: st.ID, Status: restic.StatusRunning,
		CreatedBy: userID, StartedAt: s.now().UTC(), Trigger: trigger, NetworkJobID: jobID}
	if err = s.DB.Create(run).Error; err != nil {
		return nil, err
	}
	s.saveStatus(run, st)
	s.poll(run.ID)
	v := runView(run, p.Name, false)
	return &v, nil
}

// saveStatus copies a daemon status into the run row (and saves it).
func (s *Service) saveStatus(run *models.ResticRun, st restic.RunStatus) {
	run.Status = st.Status
	if run.Status == "" {
		run.Status = restic.StatusRunning
	}
	run.Error = truncate(st.Error, 2000)
	run.DurationMs = st.DurationMs
	if st.Summary != nil {
		run.SnapshotID = st.Summary.SnapshotID
		run.BytesAdded = st.Summary.DataAdded
	}
	if st.FinishedAt != nil {
		f := *st.FinishedAt
		run.FinishedAt = &f
	}
	details := runDetails{Phase: st.Phase, Progress: st.Progress, Summary: st.Summary, Forget: st.Forget}
	if data, err := json.Marshal(details); err == nil {
		run.RawSummary = string(data)
	}
	if st.Log != nil {
		log := strings.Join(st.Log, "\n")
		if len(log) > maxRunLog {
			log = log[len(log)-maxRunLog:]
		}
		run.Log = log
	}
	if err := s.DB.Save(run).Error; err != nil {
		logging.Error.Printf("restic: saving run %d: %s", run.ID, err)
	}
}

func truncate(v string, n int) string {
	if len(v) <= n {
		return v
	}
	return v[:n]
}

// poll follows a running run on its node until it finished.
func (s *Service) poll(runID uint) {
	s.mu.Lock()
	if _, ok := s.pollers[runID]; ok {
		s.mu.Unlock()
		return
	}
	done := make(chan struct{})
	s.pollers[runID] = done
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			s.mu.Lock()
			delete(s.pollers, runID)
			s.mu.Unlock()
			close(done)
		}()
		misses := 0
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-time.After(s.PollInterval):
			}
			var run models.ResticRun
			if err := s.DB.First(&run, runID).Error; err != nil {
				return
			}
			if run.Status != restic.StatusRunning {
				return
			}
			n, err := s.node(run.NodeID)
			if err != nil {
				s.fail(&run, "the node of this run was deleted")
				return
			}
			ctx, cancel := context.WithTimeout(s.ctx, 30*time.Second)
			st, err := s.Nodes.Get(ctx, n, run.DaemonRunID)
			cancel()
			if err != nil {
				var perr *pufferpanel.Error
				if errors.As(err, &perr) && perr.Code == restic.ErrRunNotFound.Code {
					s.fail(&run, "the node does not know this run any more (the daemon restarted while it ran)")
					return
				}
				// node unreachable for a while: keep trying for about 10 minutes
				misses++
				if misses*int(s.PollInterval/time.Millisecond) > 10*60*1000 {
					s.fail(&run, "lost contact with the node: "+err.Error())
					return
				}
				continue
			}
			misses = 0
			s.saveStatus(&run, st)
			if st.Status != restic.StatusRunning {
				return
			}
		}
	}()
}

func (s *Service) fail(run *models.ResticRun, msg string) {
	now := s.now().UTC()
	run.Status = restic.StatusFailed
	run.Error = msg
	run.FinishedAt = &now
	run.DurationMs = now.Sub(run.StartedAt).Milliseconds()
	s.DB.Save(run)
}

// Resume polls runs left running by a previous panel process (startup).
func (s *Service) Resume() {
	var runs []models.ResticRun
	if err := s.DB.Where("status = ?", restic.StatusRunning).Find(&runs).Error; err != nil {
		logging.Error.Printf("restic: %s", err)
		return
	}
	for _, r := range runs {
		s.poll(r.ID)
	}
}

// WaitRun blocks until a run finished (or ctx ends) and returns it.
func (s *Service) WaitRun(ctx context.Context, runID uint) (*RunView, error) {
	for {
		v, err := s.GetRun(runID, false)
		if err != nil {
			return nil, err
		}
		if v.Status != restic.StatusRunning {
			return v, nil
		}
		s.mu.Lock()
		done, ok := s.pollers[runID]
		s.mu.Unlock()
		if !ok {
			s.poll(runID)
			continue
		}
		select {
		case <-done:
		case <-ctx.Done():
			return v, ctx.Err()
		case <-s.ctx.Done():
			return v, s.ctx.Err()
		}
	}
}

// CancelRun asks the node to stop a running run.
func (s *Service) CancelRun(ctx context.Context, runID uint) (*RunView, error) {
	var run models.ResticRun
	if err := s.DB.First(&run, runID).Error; err != nil {
		return nil, restic.ErrRunNotFound
	}
	if run.Status != restic.StatusRunning {
		return nil, restic.ErrNotRunning
	}
	n, err := s.node(run.NodeID)
	if err != nil {
		return nil, err
	}
	if err = s.Nodes.Cancel(ctx, n, run.DaemonRunID); err != nil {
		var perr *pufferpanel.Error
		if errors.As(err, &perr) && (perr.Code == restic.ErrRunNotFound.Code || perr.Code == restic.ErrNotRunning.Code) {
			s.fail(&run, "cancelled")
			run.Status = restic.StatusCancelled
			s.DB.Save(&run)
		} else {
			return nil, err
		}
	}
	return s.GetRun(runID, false)
}

func runView(r *models.ResticRun, profileName string, withLog bool) RunView {
	v := RunView{ID: r.ID, ProfileID: r.ProfileID, ProfileName: profileName, NodeID: r.NodeID, DaemonRunID: r.DaemonRunID,
		Status: r.Status, Trigger: r.Trigger, SnapshotID: r.SnapshotID, BytesAdded: r.BytesAdded, DurationMs: r.DurationMs,
		Error: r.Error, CreatedBy: r.CreatedBy, NetworkJobID: r.NetworkJobID, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt}
	var d runDetails
	if r.RawSummary != "" && json.Unmarshal([]byte(r.RawSummary), &d) == nil {
		v.Phase, v.Progress, v.Summary, v.Forget = d.Phase, d.Progress, d.Summary, d.Forget
	}
	if withLog {
		v.Log = []string{}
		if r.Log != "" {
			v.Log = strings.Split(r.Log, "\n")
		}
	}
	return v
}

func (s *Service) profileNames() map[uint]string {
	var list []models.ResticProfile
	s.DB.Select("id", "name").Find(&list)
	m := map[uint]string{}
	for _, p := range list {
		m[p.ID] = p.Name
	}
	return m
}

// ListRuns returns the newest runs (of one profile when profileID is not 0), without logs.
func (s *Service) ListRuns(profileID uint, limit int) ([]RunView, error) {
	q := s.DB.Omit("log").Order("id DESC").Limit(limit)
	if profileID != 0 {
		q = q.Where("profile_id = ?", profileID)
	}
	var runs []models.ResticRun
	if err := q.Find(&runs).Error; err != nil {
		return nil, err
	}
	names := s.profileNames()
	out := make([]RunView, 0, len(runs))
	for i := range runs {
		out = append(out, runView(&runs[i], names[runs[i].ProfileID], false))
	}
	return out, nil
}

// GetRun returns one run, with its log when withLog.
func (s *Service) GetRun(id uint, withLog bool) (*RunView, error) {
	var run models.ResticRun
	if err := s.DB.First(&run, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, restic.ErrRunNotFound
		}
		return nil, err
	}
	v := runView(&run, s.profileNames()[run.ProfileID], withLog)
	return &v, nil
}

// StartScheduler runs due profiles every Tick until Stop.
func (s *Service) StartScheduler() {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.mu.Unlock()
	s.Resume()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		t := time.NewTicker(s.Tick)
		defer t.Stop()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-t.C:
				s.RunDue()
			}
		}
	}()
}

// RunDue starts the runs of profiles whose next scheduled run is due, and schedules their next one.
func (s *Service) RunDue() {
	now := s.now().UTC()
	var due []models.ResticProfile
	if err := s.DB.Where("schedule <> '' AND next_run_at IS NOT NULL AND next_run_at <= ?", now).Find(&due).Error; err != nil {
		logging.Error.Printf("restic scheduler: %s", err)
		return
	}
	for i := range due {
		p := &due[i]
		p.NextRunAt = s.nextRun(p, now)
		if err := s.DB.Model(p).Update("next_run_at", p.NextRunAt).Error; err != nil {
			logging.Error.Printf("restic scheduler: %s", err)
			continue
		}
		ctx, cancel := context.WithTimeout(s.ctx, time.Minute)
		_, err := s.Run(ctx, p.ID, TriggerSchedule, 0, nil)
		cancel()
		if err != nil {
			logging.Error.Printf("restic scheduler: profile %q: %s", p.Name, err)
			s.recordFailure(p, TriggerSchedule, err)
		}
	}
}

// recordFailure stores a run that could not start, so the history shows it.
func (s *Service) recordFailure(p *models.ResticProfile, trigger string, cause error) {
	now := s.now().UTC()
	s.DB.Create(&models.ResticRun{ProfileID: p.ID, NodeID: p.NodeID, Status: restic.StatusFailed, Error: truncate(cause.Error(), 2000),
		StartedAt: now, FinishedAt: &now, Trigger: trigger})
}
