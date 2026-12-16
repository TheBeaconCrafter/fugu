package network_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeBackups struct {
	mu       sync.Mutex
	jobs     map[uint]*models.BackupJob
	users    []*uint
	failFor  map[string]string
	running  map[string]bool
	policies map[string]*models.BackupPolicy
}

func (f *fakeBackups) Policy(id string) (*models.BackupPolicy, *models.BackupTarget, error) {
	if p, ok := f.policies[id]; ok {
		return p, &models.BackupTarget{Name: "storagebox", Type: "webdav"}, nil
	}
	return &models.BackupPolicy{}, nil, nil
}

func (f *fakeBackups) Running(id string) bool { return f.running[id] }

func (f *fakeBackups) Trigger(id string, user *uint) (*models.BackupJob, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.running[id] {
		return nil, errors.New("a backup job is already running for this server")
	}
	j := &models.BackupJob{ID: uint(len(f.jobs) + 1), ServerID: id, Status: models.BackupJobStatusRunning}
	f.jobs[j.ID] = j
	f.users = append(f.users, user)
	return j, nil
}

func (f *fakeBackups) Job(id uint) (*models.BackupJob, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	j := *f.jobs[id]
	// every job finishes on the first poll
	if msg, ok := f.failFor[j.ServerID]; ok {
		j.Status, j.Error = models.BackupJobStatusFailed, msg
	} else {
		j.Status, j.Size, j.TargetName, j.Warnings = models.BackupJobStatusSuccess, 3<<20, "storagebox", "server was running"
	}
	return &j, nil
}

func setupBackupEnv(t *testing.T) (*networktest.Env, *fakeBackups) {
	network.InvalidateDetection()
	env := networktest.NewEnv(t)
	for _, s := range []struct{ id, name string }{{"aaaa0001", "lobby"}, {"aaaa0002", "survival"}, {"aaaa0003", "proxy"}} {
		addServer(env, s.id, s.name, nodeNA, 25600, "minecraft-java", nil)
	}
	fb := &fakeBackups{jobs: map[uint]*models.BackupJob{}, failFor: map[string]string{}, running: map[string]bool{},
		policies: map[string]*models.BackupPolicy{"aaaa0002": {StopServer: true, PreCommand: "save-all", KeepLocal: true}}}
	oldNew, oldPoll := network.NewServerBackups, network.BackupPollInterval
	network.NewServerBackups = func(*network.Env) network.ServerBackups { return fb }
	network.BackupPollInterval = 5 * time.Millisecond
	t.Cleanup(func() {
		network.NewServerBackups = oldNew
		network.BackupPollInterval = oldPoll
	})
	return env, fb
}

func TestBackupActionPlan(t *testing.T) {
	env, fb := setupBackupEnv(t)
	ctx := context.Background()

	_, err := network.PlanFor(ctx, env.Env, network.ActionBackup, json.RawMessage(`{}`))
	assert.Error(t, err, "an empty selector is refused")

	plan, err := network.PlanFor(ctx, env.Env, network.ActionBackup, json.RawMessage(`{"all":true}`))
	require.NoError(t, err)
	require.Len(t, plan.Steps, 3)
	assert.Equal(t, "lobby", plan.Steps[0].Name)
	assert.Equal(t, "back up now, kept on the node", plan.Steps[0].Changes[0].Summary)
	assert.Equal(t, "back up now, uploaded to storagebox (webdav), also kept on the node", plan.Steps[1].Changes[0].Summary)
	assert.Equal(t, []string{"save-all"}, plan.Steps[1].Commands)
	assert.Contains(t, plan.Steps[1].Notes[0], "stopped")

	fb.running["aaaa0001"] = true
	plan, err = network.PlanFor(ctx, env.Env, network.ActionBackup, json.RawMessage(`{"selector":{"servers":["lobby","aaaa0003","nope"]}}`))
	require.NoError(t, err)
	require.Len(t, plan.Steps, 2)
	assert.Equal(t, "aaaa0001", plan.Steps[0].ServerID)
	assert.Contains(t, plan.Steps[0].Notes[0], "running now")
	assert.Equal(t, []string{"not found: nope"}, plan.Warnings)
}

func TestBackupActionPlanWithInventory(t *testing.T) {
	env, _ := setupBackupEnv(t)
	old := network.BuildInventory
	network.BuildInventory = func(context.Context, *network.Env) (*network.Inventory, error) {
		return &network.Inventory{
			Members:    []network.MemberView{{ServerID: "aaaa0001", Name: "lobby", Software: "paper"}, {ServerID: "aaaa0002", Name: "survival", Software: "paper"}, {ServerID: "aaaa0003", Name: "proxy", Software: "velocity"}},
			GroupSpecs: map[string]network.GroupSpec{"hub": {Servers: []string{"aaaa0001"}}},
		}, nil
	}
	t.Cleanup(func() { network.BuildInventory = old })
	plan, err := network.PlanFor(context.Background(), env.Env, network.ActionBackup, json.RawMessage(`{"selector":{"groups":["hub"],"match":{"software":["paper"]}}}`))
	require.NoError(t, err)
	require.Len(t, plan.Steps, 1)
	assert.Equal(t, "aaaa0001", plan.Steps[0].ServerID)
	plan, err = network.PlanFor(context.Background(), env.Env, network.ActionBackup, json.RawMessage(`{"selector":{"match":{"software":["paper"]}}}`))
	require.NoError(t, err)
	assert.Len(t, plan.Steps, 2)
}

func TestBackupActionRun(t *testing.T) {
	env, fb := setupBackupEnv(t)
	fb.failFor["aaaa0003"] = "the server is running and its node cannot back up running servers"
	runner := network.NewRunner(env.Env, func() int { return 2 })
	job, err := runner.Start(context.Background(), network.ActionBackup, json.RawMessage(`{"all":true}`), "", 9, "")
	require.NoError(t, err)
	runner.Wait()
	view, err := runner.View(job.ID, true)
	require.NoError(t, err)
	assert.Equal(t, network.StatusPartial, view.Status)
	byServer := map[string]network.JobStepView{}
	for _, s := range view.Steps {
		byServer[s.ServerID] = s
	}
	assert.Equal(t, network.StatusSuccess, byServer["aaaa0001"].Status)
	assert.Contains(t, byServer["aaaa0001"].Log, "done: 3.0 MiB to storagebox")
	assert.Contains(t, byServer["aaaa0001"].Log, "warning: server was running")
	assert.Equal(t, network.StatusFailed, byServer["aaaa0003"].Status)
	assert.Contains(t, byServer["aaaa0003"].Message, "cannot back up running servers")
	require.Len(t, fb.users, 3)
	require.NotNil(t, fb.users[0])
	assert.Equal(t, uint(9), *fb.users[0], "backup jobs are recorded for the user who started the network job")
	assert.False(t, byServer["aaaa0001"].CanUndo)
}
