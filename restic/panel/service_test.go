package panel

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/pufferpanel/pufferpanel/v3/restic"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeNodes struct {
	mu        sync.Mutex
	supported bool
	started   []*restic.RunRequest
	statuses  map[string]restic.RunStatus
	cancelled []string
}

func (f *fakeNodes) Supports(context.Context, *models.Node) (bool, error) { return f.supported, nil }

func (f *fakeNodes) Start(_ context.Context, _ *models.Node, req *restic.RunRequest) (restic.RunStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started = append(f.started, req)
	id := "d" + string(rune('0'+len(f.started)))
	st := restic.RunStatus{ID: id, Status: restic.StatusRunning, Phase: restic.PhaseBackup, StartedAt: time.Now()}
	f.statuses[id] = st
	return st, nil
}

func (f *fakeNodes) Get(_ context.Context, _ *models.Node, id string) (restic.RunStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := f.statuses[id]
	if !ok {
		return st, restic.ErrRunNotFound
	}
	return st, nil
}

func (f *fakeNodes) Cancel(_ context.Context, _ *models.Node, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancelled = append(f.cancelled, id)
	st := f.statuses[id]
	st.Status = restic.StatusCancelled
	f.statuses[id] = st
	return nil
}

func (f *fakeNodes) Capabilities(context.Context, *models.Node) (restic.Capabilities, error) {
	return restic.Capabilities{Restic: restic.Tool{Found: true, Version: "0.16.4"}, ServersFolder: "/var/lib/fugu/servers"}, nil
}

func (f *fakeNodes) finish(id string, st restic.RunStatus) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st.ID = id
	f.statuses[id] = st
}

func newService(t *testing.T) (*Service, *fakeNodes) {
	old := config.BackupSecretKey.Value()
	_ = config.BackupSecretKey.Set(strings.Repeat("ab", 32), false)
	t.Cleanup(func() { _ = config.BackupSecretKey.Set(old, false) })
	db := networktest.NewDB(t, &models.Node{})
	require.NoError(t, db.Create(&models.Node{Name: "nc1", PublicHost: "nc1.example.com", PrivateHost: "127.0.0.1", PublicPort: 8080, PrivatePort: 8080, SFTPPort: 5657, Secret: "s"}).Error)
	nodes := &fakeNodes{supported: true, statuses: map[string]restic.RunStatus{}}
	s := New(db)
	s.Nodes = nodes
	s.PollInterval = 10 * time.Millisecond
	t.Cleanup(s.Stop)
	return s, nodes
}

func str(s string) *string { return &s }

func validRequest() *ProfileRequest {
	env := map[string]string{"B2_ACCOUNT_KEY": "b2secret"}
	return &ProfileRequest{Name: "main", NodeID: 1, Repository: "rclone:hetzner_box:main-repo", Password: str("pw-secret"),
		RcloneConfig: str("[hetzner_box]\ntype = sftp"), Env: &env, Host: "nc1", Tags: []string{"auto"},
		Paths: []string{"/var/lib/fugu/servers", "/etc/fugu"}, AllowedRoots: []string{"/etc/fugu"},
		Flags: []string{"--exclude-caches"}, KeepDaily: 7}
}

func TestProfileCRUD(t *testing.T) {
	s, _ := newService(t)
	v, err := s.CreateProfile(validRequest())
	require.NoError(t, err)
	assert.True(t, v.HasPassword)
	assert.True(t, v.HasRcloneConfig)
	assert.Equal(t, []string{"B2_ACCOUNT_KEY"}, v.EnvKeys)
	assert.Equal(t, "nc1", v.NodeName)
	assert.Equal(t, []string{"/etc/fugu"}, v.AllowedRoots)
	require.Len(t, v.Warnings, 1)
	assert.Contains(t, v.Warnings[0], "/etc/fugu is outside")

	// secrets are encrypted at rest and never in the view
	var row models.ResticProfile
	require.NoError(t, s.DB.First(&row, v.ID).Error)
	assert.True(t, strings.HasPrefix(row.EncryptedPassword, "v1:"))
	assert.NotContains(t, row.EncryptedPassword+row.EncryptedEnv+row.EncryptedRcloneConfig, "secret")
	data, _ := json.Marshal(v)
	assert.NotContains(t, string(data), "pw-secret")
	assert.NotContains(t, string(data), "b2secret")
	assert.NotContains(t, string(data), "hetzner_box]")

	// PUT without secrets keeps them; "" clears the rclone config
	upd := validRequest()
	upd.Password, upd.Env = nil, nil
	upd.RcloneConfig = str("")
	upd.Schedule = "@daily"
	v2, err := s.UpdateProfile(v.ID, upd)
	require.NoError(t, err)
	assert.True(t, v2.HasPassword)
	assert.False(t, v2.HasRcloneConfig)
	assert.Equal(t, []string{"B2_ACCOUNT_KEY"}, v2.EnvKeys)
	require.NotNil(t, v2.NextRunAt)
	req, err := s.loadRequest(v.ID)
	require.NoError(t, err)
	assert.Equal(t, "pw-secret", req.Password)
	assert.Equal(t, map[string]string{"B2_ACCOUNT_KEY": "b2secret"}, req.Env)
	assert.Equal(t, &restic.Retention{KeepDaily: 7}, req.Forget)

	list, err := s.ListProfiles()
	require.NoError(t, err)
	assert.Len(t, list, 1)
	require.NoError(t, s.DeleteProfile(v.ID))
	_, err = s.GetProfile(v.ID)
	assert.ErrorIs(t, err, ErrProfileNotFound)
}

func (s *Service) loadRequest(id uint) (*restic.RunRequest, error) {
	p, err := s.load(id)
	if err != nil {
		return nil, err
	}
	return runRequest(p)
}

func TestProfileValidation(t *testing.T) {
	s, _ := newService(t)
	cases := map[string]func(r *ProfileRequest){
		"no name":        func(r *ProfileRequest) { r.Name = " " },
		"no node":        func(r *ProfileRequest) { r.NodeID = 0 },
		"unknown node":   func(r *ProfileRequest) { r.NodeID = 99 },
		"no password":    func(r *ProfileRequest) { r.Password = nil },
		"empty password": func(r *ProfileRequest) { r.Password = str("") },
		"bad path":       func(r *ProfileRequest) { r.Paths = []string{"../etc"} },
		"bad flag":       func(r *ProfileRequest) { r.Flags = []string{"--password-command=x"} },
		"bad schedule":   func(r *ProfileRequest) { r.Schedule = "every day" },
		"bad timezone":   func(r *ProfileRequest) { r.Timezone = "Mars/Base" },
		"bad env":        func(r *ProfileRequest) { r.Env = &map[string]string{"RESTIC_PASSWORD": "x"} },
		"bad keep":       func(r *ProfileRequest) { r.KeepLast = -2 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			r := validRequest()
			mutate(r)
			_, err := s.CreateProfile(r)
			require.Error(t, err)
			assert.True(t, isInvalid(err), err.Error())
		})
	}
}

func isInvalid(err error) bool {
	var pe *pufferpanel.Error
	return errors.As(err, &pe) && pe.Code == restic.ErrInvalid.Code
}

func TestRunLifecycle(t *testing.T) {
	s, nodes := newService(t)
	v, err := s.CreateProfile(validRequest())
	require.NoError(t, err)

	run, err := s.Run(context.Background(), v.ID, TriggerManual, 7, nil)
	require.NoError(t, err)
	assert.Equal(t, restic.StatusRunning, run.Status)
	assert.Equal(t, "d1", run.DaemonRunID)
	require.Len(t, nodes.started, 1)
	sent := nodes.started[0]
	assert.Equal(t, "pw-secret", sent.Password)
	assert.Equal(t, "[hetzner_box]\ntype = sftp", sent.RcloneConfig)
	assert.Equal(t, []string{"/var/lib/fugu/servers", "/etc/fugu"}, sent.Paths)
	assert.Equal(t, "main", sent.Label)

	_, err = s.Run(context.Background(), v.ID, TriggerManual, 7, nil)
	assert.ErrorIs(t, err, ErrProfileBusy)
	assert.ErrorIs(t, s.DeleteProfile(v.ID), ErrProfileBusy)

	fin := time.Now().UTC()
	nodes.finish("d1", restic.RunStatus{Status: restic.StatusSuccess, Phase: restic.PhaseDone, FinishedAt: &fin, DurationMs: 1234,
		Summary: &restic.Summary{SnapshotID: "abcdef0123", DataAdded: 4096}, Forget: &restic.ForgetResult{Kept: 3, Removed: 1},
		Log: []string{"line one", "snapshot saved"}})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done, err := s.WaitRun(ctx, run.ID)
	require.NoError(t, err)
	assert.Equal(t, restic.StatusSuccess, done.Status)
	assert.Equal(t, "abcdef0123", done.SnapshotID)
	assert.Equal(t, int64(4096), done.BytesAdded)
	assert.Equal(t, int64(1234), done.DurationMs)
	assert.Equal(t, &restic.ForgetResult{Kept: 3, Removed: 1}, done.Forget)
	assert.Nil(t, done.Log)

	full, err := s.GetRun(run.ID, true)
	require.NoError(t, err)
	assert.Equal(t, []string{"line one", "snapshot saved"}, full.Log)
	assert.Equal(t, "main", full.ProfileName)
	assert.Equal(t, TriggerManual, full.Trigger)
	assert.Equal(t, uint(7), full.CreatedBy)

	list, err := s.ListRuns(v.ID, 10)
	require.NoError(t, err)
	require.Len(t, list, 1)
	p, _ := s.GetProfile(v.ID)
	require.NotNil(t, p.LastRun)
	assert.Equal(t, restic.StatusSuccess, p.LastRun.Status)
}

func TestRunCancelAndLostRun(t *testing.T) {
	s, nodes := newService(t)
	v, err := s.CreateProfile(validRequest())
	require.NoError(t, err)
	run, err := s.Run(context.Background(), v.ID, TriggerManual, 0, nil)
	require.NoError(t, err)
	_, err = s.CancelRun(context.Background(), run.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"d1"}, nodes.cancelled)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done, err := s.WaitRun(ctx, run.ID)
	require.NoError(t, err)
	assert.Equal(t, restic.StatusCancelled, done.Status)
	_, err = s.CancelRun(context.Background(), run.ID)
	assert.ErrorIs(t, err, restic.ErrNotRunning)

	// the daemon forgot the run (restart)
	run, err = s.Run(context.Background(), v.ID, TriggerManual, 0, nil)
	require.NoError(t, err)
	nodes.mu.Lock()
	delete(nodes.statuses, run.DaemonRunID)
	nodes.mu.Unlock()
	done, err = s.WaitRun(ctx, run.ID)
	require.NoError(t, err)
	assert.Equal(t, restic.StatusFailed, done.Status)
	assert.Contains(t, done.Error, "does not know this run")
}

func TestRunUnsupportedNode(t *testing.T) {
	s, nodes := newService(t)
	nodes.supported = false
	v, err := s.CreateProfile(validRequest())
	require.NoError(t, err)
	_, err = s.Run(context.Background(), v.ID, TriggerManual, 0, nil)
	assert.ErrorIs(t, err, restic.ErrNodeUnsupported)
	c, err := s.Capabilities(context.Background(), 1)
	require.NoError(t, err)
	assert.False(t, c.Supported)
	assert.Contains(t, c.Message, "upstream PufferPanel")

	nodes.supported = true
	c, err = s.Capabilities(context.Background(), 1)
	require.NoError(t, err)
	assert.True(t, c.Supported)
	assert.Equal(t, "0.16.4", c.Restic.Restic.Version)
	_, err = s.Capabilities(context.Background(), 42)
	assert.ErrorIs(t, err, ErrNodeNotFound)
}

func TestSchedule(t *testing.T) {
	s, nodes := newService(t)
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	r := validRequest()
	r.Schedule = "0 3 * * *"
	r.Timezone = "UTC"
	v, err := s.CreateProfile(r)
	require.NoError(t, err)
	require.NotNil(t, v.NextRunAt)
	assert.Equal(t, time.Date(2026, 12, 17, 3, 0, 0, 0, time.UTC), v.NextRunAt.UTC())

	s.RunDue()
	assert.Empty(t, nodes.started, "not due yet")
	now = now.Add(18 * time.Hour)
	s.RunDue()
	require.Len(t, nodes.started, 1)
	p, _ := s.GetProfile(v.ID)
	assert.Equal(t, time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC), p.NextRunAt.UTC())
	runs, _ := s.ListRuns(v.ID, 10)
	require.Len(t, runs, 1)
	assert.Equal(t, TriggerSchedule, runs[0].Trigger)

	// a run that cannot start is recorded as failed
	nodes.supported = false
	now = now.Add(24 * time.Hour)
	nodes.finish("d1", restic.RunStatus{Status: restic.StatusSuccess})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = s.WaitRun(ctx, runs[0].ID)
	s.RunDue()
	runs, _ = s.ListRuns(v.ID, 10)
	require.Len(t, runs, 2)
	assert.Equal(t, restic.StatusFailed, runs[0].Status)
	assert.Contains(t, runs[0].Error, "fugu-restic")
}

func TestResticBackupAction(t *testing.T) {
	s, nodes := newService(t)
	v, err := s.CreateProfile(validRequest())
	require.NoError(t, err)
	env := &network.Env{DB: s.DB}
	a := &Action{Service: func(*network.Env) *Service { return s }}
	network.RegisterAction(a)

	_, err = network.PlanFor(context.Background(), env, ActionName, json.RawMessage(`{}`))
	assert.Error(t, err)
	_, err = network.PlanFor(context.Background(), env, ActionName, json.RawMessage(`{"profiles":[99]}`))
	assert.ErrorContains(t, err, "unknown restic profiles: 99")
	plan, err := network.PlanFor(context.Background(), env, ActionName, json.RawMessage(`{"all":true}`))
	require.NoError(t, err)
	require.Len(t, plan.Steps, 1)
	assert.Equal(t, "restic: main", plan.Steps[0].Name)
	assert.Len(t, plan.Steps[0].Changes, 2)

	runner := network.NewRunner(env, func() int { return 2 })
	job, err := runner.Start(context.Background(), ActionName, json.RawMessage(`{"profiles":[1]}`), plan.Hash, 5, "")
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		nodes.mu.Lock()
		defer nodes.mu.Unlock()
		return len(nodes.started) == 1
	}, 5*time.Second, 10*time.Millisecond)
	nodes.finish("d1", restic.RunStatus{Status: restic.StatusSuccess, Summary: &restic.Summary{SnapshotID: "feedbeef", DataAdded: 10}, Log: []string{"from the node"}})
	runner.Wait()

	view, err := runner.View(job.ID, true)
	require.NoError(t, err)
	assert.Equal(t, network.StatusSuccess, view.Status)
	assert.Contains(t, view.Steps[0].Log, "from the node")
	assert.Contains(t, view.Steps[0].Log, "snapshot feedbeef")
	runs, _ := s.ListRuns(v.ID, 1)
	require.Len(t, runs, 1)
	assert.Equal(t, TriggerJob, runs[0].Trigger)
	require.NotNil(t, runs[0].NetworkJobID)
	assert.Equal(t, job.ID, *runs[0].NetworkJobID)
	assert.Equal(t, uint(5), runs[0].CreatedBy)

	// a failed run fails the step
	job, err = runner.Start(context.Background(), ActionName, json.RawMessage(`{"profiles":[1]}`), "", 5, "")
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		nodes.mu.Lock()
		defer nodes.mu.Unlock()
		return len(nodes.started) == 2
	}, 5*time.Second, 10*time.Millisecond)
	nodes.finish("d2", restic.RunStatus{Status: restic.StatusFailed, Error: "wrong repository password"})
	runner.Wait()
	view, _ = runner.View(job.ID, false)
	assert.Equal(t, network.StatusFailed, view.Status)
	assert.Contains(t, view.Steps[0].Message, "wrong repository password")
}
