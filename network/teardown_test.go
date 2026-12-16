package network_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func spunUp(t *testing.T, f *fakeNet, mod func(r *network.SpinUpRequest)) string {
	t.Helper()
	v := runNetJob(t, f, "spinup", spinReq(mod))
	require.Equal(t, network.StatusSuccess, v.Status, v.Steps)
	return f.Servers.Created[len(f.Servers.Created)-1].Name
}

func teardownReq(force bool, servers ...string) json.RawMessage {
	b, _ := json.Marshal(network.TeardownRequest{Selector: network.Selector{Servers: servers}, Force: force})
	return b
}

func TestTeardown(t *testing.T) {
	f := newFakeNet(t)
	origToml, _ := f.Files.Get("proxyna1", "velocity.toml")
	spunUp(t, f, func(r *network.SpinUpRequest) {
		r.Access = &network.SpinUpAccess{Mode: "permission"}
		r.Try = true
		r.ForcedHosts = []string{"mg.example.com", "lobby.example.com"}
		r.Groups = []string{"minigames"}
	})
	id := "new00001"

	plan, err := network.PlanFor(context.Background(), f.Env.Env, "teardown", teardownReq(false, "mg-1"))
	require.NoError(t, err)
	require.Len(t, plan.Steps, 1)
	st := plan.Steps[0]
	assert.Equal(t, id, st.ServerID)
	assert.Contains(t, st.Commands, "Proxy NA: labsvelocity servers unregister mg-1")
	assert.Contains(t, st.Commands, "Proxy EU: serverguard reload")
	assert.Empty(t, plan.Warnings)

	v := runNetJob(t, f, "teardown", teardownReq(false, "mg-1"))
	require.Equal(t, network.StatusSuccess, v.Status, v.Steps[0].Message+"\n"+v.Steps[0].Log)
	toml, _ := f.Files.Get("proxyna1", "velocity.toml")
	assert.Equal(t, origToml, toml, "entry, try and forced hosts removed, rest byte-identical")
	for _, p := range []string{"proxyna1", "proxyeu1"} {
		assert.NotContains(t, guardOf(t, f, p)["permissions"], "mg-1")
		assert.Contains(t, f.Servers.Commands[p], "labsvelocity servers unregister mg-1")
	}
	assert.Equal(t, []string{id}, f.Servers.Deleted)
	var count int64
	f.DB.Model(&models.NetworkMember{}).Where("server_id = ?", id).Count(&count)
	assert.Zero(t, count)
	var g models.NetworkGroup
	require.NoError(t, f.DB.First(&g, "name = ?", "minigames").Error)
	assert.NotContains(t, g.RawSpec, id)

	// cannot be undone
	_, err = network.NewRunner(f.Env.Env, nil).Rollback(context.Background(), v.ID, nil)
	assert.ErrorIs(t, err, network.ErrNothingToUndo)
}

func TestTeardownRefusesForeignServers(t *testing.T) {
	f := newFakeNet(t)
	_, err := network.PlanFor(context.Background(), f.Env.Env, "teardown", teardownReq(false, "lobby"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not created by the network")

	_, err = network.PlanFor(context.Background(), f.Env.Env, "teardown", teardownReq(true, "proxyna1"))
	assert.ErrorContains(t, err, "is a proxy")
	_, err = network.PlanFor(context.Background(), f.Env.Env, "teardown", teardownReq(false, "nope"))
	assert.ErrorContains(t, err, "unknown")
	_, err = network.PlanFor(context.Background(), f.Env.Env, "teardown", json.RawMessage(`{}`))
	assert.ErrorContains(t, err, "picks no server")

	plan, err := network.PlanFor(context.Background(), f.Env.Env, "teardown", teardownReq(true, "lobby"))
	require.NoError(t, err)
	require.Len(t, plan.Warnings, 1)
	assert.Contains(t, plan.Warnings[0], "DELETED")
	assert.True(t, strings.HasPrefix(plan.Steps[0].Notes[0], "WARNING"))
	// lobby is always-allowed on NA: the rule goes away too
	found := false
	for _, c := range plan.Steps[0].Changes {
		found = found || strings.Contains(c.Summary, "server guard rule of lobby removed")
	}
	assert.True(t, found)
}

func TestPower(t *testing.T) {
	f := newFakeNet(t)
	f.Servers.SetRunning("lobby001", false, 0)
	body := func(r network.PowerRequest) json.RawMessage { b, _ := json.Marshal(r); return b }

	plan, err := network.PlanFor(context.Background(), f.Env.Env, "power", body(network.PowerRequest{
		Selector: network.Selector{Servers: []string{"lobby", "proxyna1"}}, Action: "start"}))
	require.NoError(t, err)
	assert.False(t, plan.Steps[0].Skip)
	assert.True(t, plan.Steps[1].Skip, "the proxy already runs")

	v := runNetJob(t, f, "power", body(network.PowerRequest{Selector: network.Selector{Servers: []string{"lobby"}}, Action: "start", Wait: ptr(true)}))
	require.Equal(t, network.StatusSuccess, v.Status)
	assert.Contains(t, v.Steps[0].Log, "answering")

	// rolling restart: sequential, wait for players to leave, delay between servers
	f.Servers.SetRunning("lobby001", true, 2)
	var once sync.Once
	go func() {
		time.Sleep(30 * time.Millisecond)
		once.Do(func() { f.Servers.SetRunning("lobby001", true, 0) })
	}()
	v = runNetJob(t, f, "power", body(network.PowerRequest{Selector: network.Selector{Servers: []string{"lobby", "proxyeu1"}},
		Action: "restart", WhenEmpty: true, Sequential: true, DelaySeconds: 0}))
	require.Equal(t, network.StatusSuccess, v.Status, v.Steps)
	assert.Contains(t, v.Steps[0].Log, "waiting until the server is empty")
	// restart is stop (waiting until it is gone) and start, not the daemon's asynchronous restart
	assert.Subset(t, f.Servers.PowerLog, []string{"lobby001:stop", "lobby001:start", "proxyeu1:stop", "proxyeu1:start"})
	assert.NotContains(t, f.Servers.PowerLog, "lobby001:restart")

	v = runNetJob(t, f, "power", body(network.PowerRequest{Selector: network.Selector{Servers: []string{"lobby"}}, Action: "stop"}))
	require.Equal(t, network.StatusSuccess, v.Status)
	running, _ := f.Servers.Running(context.Background(), "lobby001")
	assert.False(t, running)

	for _, bad := range []network.PowerRequest{
		{Selector: network.Selector{Servers: []string{"lobby"}}, Action: "explode"},
		{Selector: network.Selector{Servers: []string{"lobby"}}, Action: "start", WhenEmpty: true},
		{Selector: network.Selector{Servers: []string{"lobby"}}, Action: "start", DelaySeconds: -1},
		{Action: "start"},
	} {
		_, err := network.PlanFor(context.Background(), f.Env.Env, "power", body(bad))
		assert.Error(t, err)
	}
}

func ptr[T any](v T) *T { return &v }

func TestTicker(t *testing.T) {
	f := newFakeNet(t)
	now := time.Now()
	f.Env.Env.Now = func() time.Time { return now }
	runner := network.NewRunner(f.Env.Env, func() int { return 2 })
	enabled := true
	ticker := network.NewTicker(runner, func() bool { return enabled })

	spunUp(t, f, func(r *network.SpinUpRequest) {
		r.Name = "temp-1"
		r.Temporary = &network.SpinUpTemporary{Minutes: 30}
	})
	spunUp(t, f, func(r *network.SpinUpRequest) {
		r.Name = "empty-1"
		r.Temporary = &network.SpinUpTemporary{TeardownWhenEmptyMinutes: 5}
	})
	// a member without temporary data is never touched
	spunUp(t, f, func(r *network.SpinUpRequest) { r.Name = "perm-1" })

	ctx := context.Background()
	job, err := ticker.Tick(ctx)
	require.NoError(t, err)
	assert.Zero(t, job, "nothing due yet; empty-1 starts counting")

	enabled = false
	now = now.Add(31 * time.Minute)
	job, err = ticker.Tick(ctx)
	require.NoError(t, err)
	assert.Zero(t, job, "disabled")
	enabled = true

	// a player joined empty-1: the counter resets
	f.Servers.SetRunning("new00002", true, 1)
	job, err = ticker.Tick(ctx)
	require.NoError(t, err)
	require.NotZero(t, job)
	runner.Wait()
	v, _ := runner.View(job, true)
	assert.Equal(t, network.StatusSuccess, v.Status, v.Steps)
	assert.Equal(t, uint(0), v.CreatedBy)
	assert.Contains(t, v.Summary, "automatic teardown: temp-1 expired")
	assert.Equal(t, []string{"new00001"}, f.Servers.Deleted)

	f.Servers.SetRunning("new00002", true, 0)
	job, _ = ticker.Tick(ctx)
	assert.Zero(t, job, "empty since now")
	now = now.Add(4 * time.Minute)
	job, _ = ticker.Tick(ctx)
	assert.Zero(t, job)
	now = now.Add(2 * time.Minute)
	job, err = ticker.Tick(ctx)
	require.NoError(t, err)
	require.NotZero(t, job)
	runner.Wait()
	v, _ = runner.View(job, false)
	assert.Contains(t, v.Summary, "empty-1 empty for 6 min")
	assert.Equal(t, []string{"new00001", "new00002"}, f.Servers.Deleted)

	job, _ = ticker.Tick(ctx)
	assert.Zero(t, job)

	ticker.Interval = 5 * time.Millisecond
	ticker.Start()
	ticker.Stop()
}

func TestConsoleCommandErrors(t *testing.T) {
	f := newFakeNet(t)
	f.Servers.OnCommand = nil
	// no reply to the runtime register command: the step fails after the reply timeout
	v := runNetJob(t, f, "spinup", spinReq(func(r *network.SpinUpRequest) { r.Proxies = []string{"eu"} }))
	last := v.Steps[len(v.Steps)-1]
	assert.Equal(t, network.StatusFailed, last.Status)
	assert.Contains(t, last.Message, "no reply")
}

// stubbornServers ignores "stop" (like a server that is busy restarting) and keeps reporting a killed server as
// running for a few polls, as a real process does while it exits.
type stubbornServers struct {
	*networktest.Servers
	mu      sync.Mutex
	log     []string
	linger  int
	stopped bool
}

func (s *stubbornServers) Power(ctx context.Context, id, action string) error {
	s.mu.Lock()
	s.log = append(s.log, action)
	switch action {
	case "stop":
		s.mu.Unlock()
		return nil
	case "kill":
		s.linger = 3
	}
	s.mu.Unlock()
	return s.Servers.Power(ctx, id, action)
}

func (s *stubbornServers) Running(ctx context.Context, id string) (bool, error) {
	s.mu.Lock()
	if s.linger > 0 {
		s.linger--
		s.mu.Unlock()
		return true, nil
	}
	s.mu.Unlock()
	return s.Servers.Running(ctx, id)
}

func (s *stubbornServers) Delete(ctx context.Context, id string) error {
	if running, _ := s.Running(ctx, id); running {
		return errors.New("server running")
	}
	return s.Servers.Delete(ctx, id)
}

func TestRestartAndTeardownWaitForTheProcess(t *testing.T) {
	f := newFakeNet(t)
	stubborn := &stubbornServers{Servers: f.Servers}
	f.Env.Env.Servers = stubborn
	body := func(r any) json.RawMessage { b, _ := json.Marshal(r); return b }

	v := runNetJob(t, f, "power", body(network.PowerRequest{Selector: network.Selector{Servers: []string{"lobby"}}, Action: "restart", Wait: ptr(true)}))
	require.Equal(t, network.StatusSuccess, v.Status, v.Steps)
	assert.Equal(t, []string{"stop", "kill", "start"}, stubborn.log, "kill after the stop timeout, start only once it is gone")
	assert.Contains(t, v.Steps[0].Log, "killing it")
	assert.Contains(t, v.Steps[0].Log, "answering")

	name := spunUp(t, f, nil)
	stubborn.log = nil
	v = runNetJob(t, f, "teardown", body(network.TeardownRequest{Selector: network.Selector{Servers: []string{name}}}))
	require.Equal(t, network.StatusSuccess, v.Status, v.Steps)
	assert.Equal(t, []string{"stop", "kill"}, stubborn.log)
}
