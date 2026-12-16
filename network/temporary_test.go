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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func memberRow(t *testing.T, f *fakeNet, id string) models.NetworkMember {
	t.Helper()
	var row models.NetworkMember
	require.NoError(t, f.DB.First(&row, "server_id = ?", id).Error)
	return row
}

func TestSpinUpTemporaryEitherOrBoth(t *testing.T) {
	f := newFakeNet(t)
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	f.Env.Env.Now = func() time.Time { return now }

	// only the empty timeout
	spunUp(t, f, func(r *network.SpinUpRequest) {
		r.Name = "empty-only"
		r.Temporary = &network.SpinUpTemporary{TeardownWhenEmptyMinutes: 10}
	})
	row := memberRow(t, f, "new00001")
	assert.Nil(t, row.TemporaryUntil)
	assert.Equal(t, 10, row.TeardownWhenEmptyMinutes)

	// only a lifetime
	spunUp(t, f, func(r *network.SpinUpRequest) {
		r.Name = "life-only"
		r.Temporary = &network.SpinUpTemporary{Minutes: 90}
	})
	row = memberRow(t, f, "new00002")
	require.NotNil(t, row.TemporaryUntil)
	assert.Equal(t, now.Add(90*time.Minute), row.TemporaryUntil.UTC())
	assert.Zero(t, row.TeardownWhenEmptyMinutes)

	// a preset, with an explicit empty timeout winning over it
	spunUp(t, f, func(r *network.SpinUpRequest) {
		r.Name = "preset"
		r.Temporary = &network.SpinUpTemporary{Preset: "4h-or-empty-30m", TeardownWhenEmptyMinutes: 5}
	})
	row = memberRow(t, f, "new00003")
	require.NotNil(t, row.TemporaryUntil)
	assert.Equal(t, now.Add(4*time.Hour), row.TemporaryUntil.UTC())
	assert.Equal(t, 5, row.TeardownWhenEmptyMinutes)

	for _, bad := range []*network.SpinUpTemporary{{}, {Preset: "nope"}, {Minutes: -1}, {TeardownWhenEmptyMinutes: network.MaxTemporaryMinutes + 1}} {
		_, err := network.PlanFor(context.Background(), f.Env.Env, "spinup", spinReq(func(r *network.SpinUpRequest) {
			r.Name = "bad"
			r.Temporary = bad
		}))
		assert.ErrorIs(t, err, network.ErrInvalidRequest, "%+v", bad)
	}

	assert.NotEmpty(t, network.TemporaryPresets)
	for _, p := range network.TemporaryPresets {
		assert.True(t, p.DurationMinutes > 0 || p.EmptyMinutes > 0, p.ID)
		assert.NotEmpty(t, p.Label)
	}
}

func TestTemporaryChanges(t *testing.T) {
	f := newFakeNet(t)
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	f.Env.Env.Now = func() time.Time { return now }
	env := f.Env.Env
	spunUp(t, f, func(r *network.SpinUpRequest) {
		r.Name = "temp-1"
		r.Temporary = &network.SpinUpTemporary{Minutes: 60}
	})
	id := "new00001"
	until := now.Add(time.Hour)

	// extend from the current end
	ch, err := network.UpdateTemporary(env, id, network.TemporaryUpdate{ExtendMinutes: 30})
	require.NoError(t, err)
	assert.Equal(t, until, *ch.Before.ExpiresAt)
	assert.Equal(t, until.Add(30*time.Minute), *ch.After.ExpiresAt)

	// add an empty timeout, drop the lifetime
	zero, ten := 0, 10
	ch, err = network.UpdateTemporary(env, id, network.TemporaryUpdate{DurationMinutes: &zero, EmptyMinutes: &ten})
	require.NoError(t, err)
	assert.Nil(t, ch.After.ExpiresAt)
	assert.Equal(t, 10, ch.After.EmptyMinutes)

	// nothing left is refused: cancel with permanent is the way to keep a server
	_, err = network.UpdateTemporary(env, id, network.TemporaryUpdate{EmptyMinutes: &zero})
	assert.ErrorIs(t, err, network.ErrInvalidRequest)
	past := now.Add(-time.Minute)
	_, err = network.UpdateTemporary(env, id, network.TemporaryUpdate{ExpiresAt: &past})
	assert.ErrorIs(t, err, network.ErrInvalidRequest)
	_, err = network.UpdateTemporary(env, id, network.TemporaryUpdate{ExpiresAt: &until, ExtendMinutes: 5})
	assert.ErrorIs(t, err, network.ErrInvalidRequest)
	_, err = network.UpdateTemporary(env, id, network.TemporaryUpdate{})
	assert.ErrorIs(t, err, network.ErrInvalidRequest)

	// pause, and re-arm
	ch, err = network.CancelTemporary(env, id, false)
	require.NoError(t, err)
	assert.True(t, ch.After.Paused)
	assert.Nil(t, ch.After.TeardownAt)
	ch, err = network.ResumeTemporary(env, id, network.TemporaryUpdate{})
	require.NoError(t, err)
	assert.False(t, ch.After.Paused)

	// permanent clears everything; re-arm then needs values
	ch, err = network.CancelTemporary(env, id, true)
	require.NoError(t, err)
	assert.Nil(t, ch.After)
	_, err = network.CancelTemporary(env, id, true)
	assert.ErrorIs(t, err, network.ErrNotTemporary)
	_, err = network.ResumeTemporary(env, id, network.TemporaryUpdate{})
	assert.ErrorIs(t, err, network.ErrInvalidRequest)
	ch, err = network.ResumeTemporary(env, id, network.TemporaryUpdate{Preset: "1h"})
	require.NoError(t, err)
	assert.Equal(t, now.Add(time.Hour), *ch.After.ExpiresAt)

	// a lifetime that ran out while paused must be renewed when re-arming
	_, err = network.CancelTemporary(env, id, false)
	require.NoError(t, err)
	now = now.Add(2 * time.Hour)
	_, err = network.ResumeTemporary(env, id, network.TemporaryUpdate{})
	assert.ErrorIs(t, err, network.ErrInvalidRequest)
	_, err = network.ResumeTemporary(env, id, network.TemporaryUpdate{ExtendMinutes: 15})
	require.NoError(t, err)
	assert.Equal(t, now.Add(15*time.Minute), *memberRow(t, f, id).TemporaryUntil)

	// servers the network did not create cannot be made temporary
	_, err = network.UpdateTemporary(env, "lobby001", network.TemporaryUpdate{ExtendMinutes: 5})
	assert.ErrorIs(t, err, network.ErrNotTemporary)

	list, err := network.ListTemporary(context.Background(), env)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, id, list[0].ServerID)
	assert.Equal(t, "temp-1", list[0].ProxyName)

	// the overlay shows the stored state on a (cached) member view
	members := network.OverlayTemporary(env, []network.MemberView{{ServerID: id}, {ServerID: "lobby001"}})
	require.NotNil(t, members[0].Temporary)
	assert.Equal(t, now.Add(15*time.Minute), *members[0].Temporary.TeardownAt)
	assert.Nil(t, members[1].Temporary)
}

func TestTickerHonoursPauseAndChanges(t *testing.T) {
	f := newFakeNet(t)
	now := time.Now().UTC()
	f.Env.Env.Now = func() time.Time { return now }
	runner := network.NewRunner(f.Env.Env, func() int { return 2 })
	ticker := network.NewTicker(runner, nil)
	ctx := context.Background()

	spunUp(t, f, func(r *network.SpinUpRequest) {
		r.Name = "temp-1"
		r.Temporary = &network.SpinUpTemporary{Minutes: 30}
	})
	spunUp(t, f, func(r *network.SpinUpRequest) {
		r.Name = "empty-1"
		r.Temporary = &network.SpinUpTemporary{TeardownWhenEmptyMinutes: 5}
	})
	f.Servers.SetRunning("new00002", true, 0)

	_, err := network.CancelTemporary(f.Env.Env, "new00001", false)
	require.NoError(t, err)
	job, err := ticker.Tick(ctx)
	require.NoError(t, err)
	assert.Zero(t, job)
	since, ok := ticker.EmptySince("new00002")
	require.True(t, ok, "empty-1 is counting")
	assert.Equal(t, now, since)

	// paused: the expired lifetime does not tear it down
	now = now.Add(31 * time.Minute)
	_, err = network.CancelTemporary(f.Env.Env, "new00002", false)
	require.NoError(t, err)
	job, err = ticker.Tick(ctx)
	require.NoError(t, err)
	assert.Zero(t, job, "both paused")
	_, ok = ticker.EmptySince("new00002")
	assert.False(t, ok, "a paused server is not counted")

	// re-armed with a new lifetime: not due
	_, err = network.ResumeTemporary(f.Env.Env, "new00001", network.TemporaryUpdate{ExtendMinutes: 60})
	require.NoError(t, err)
	job, err = ticker.Tick(ctx)
	require.NoError(t, err)
	assert.Zero(t, job)
	assert.Empty(t, f.Servers.Deleted)

	// the empty server counts again after re-arming and goes after 5 minutes
	_, err = network.ResumeTemporary(f.Env.Env, "new00002", network.TemporaryUpdate{})
	require.NoError(t, err)
	_, _ = ticker.Tick(ctx)
	now = now.Add(6 * time.Minute)
	job, err = ticker.Tick(ctx)
	require.NoError(t, err)
	require.NotZero(t, job)
	runner.Wait()
	assert.Equal(t, []string{"new00002"}, f.Servers.Deleted)

	// the automatic teardown is in the audit log as a system action
	var entries []models.AuditLog
	require.NoError(t, f.DB.Where("action = ?", network.AuditTemporaryTeardown).Find(&entries).Error)
	require.Len(t, entries, 1)
	assert.Equal(t, models.AuditActorSystem, entries[0].ActorType)
	assert.Equal(t, "new00002", entries[0].TargetId)
	assert.Contains(t, entries[0].Details, `"reason":"empty"`)
}

// automaticTeardown starts the job the ticker starts for a due server.
func automaticTeardown(t *testing.T, f *fakeNet, runner *network.Runner, id, reason string) *network.JobView {
	t.Helper()
	req, _ := json.Marshal(network.TeardownRequest{Selector: network.Selector{Servers: []string{id}}, Reasons: map[string]string{id: reason}})
	job, err := runner.Start(context.Background(), "teardown", req, "", 0, "automatic teardown")
	require.NoError(t, err)
	runner.Wait()
	v, err := runner.View(job.ID, true)
	require.NoError(t, err)
	return v
}

func TestTeardownRaceWithCancel(t *testing.T) {
	f := newFakeNet(t)
	now := time.Now().UTC()
	f.Env.Env.Now = func() time.Time { return now }
	runner := network.NewRunner(f.Env.Env, func() int { return 2 })
	spunUp(t, f, func(r *network.SpinUpRequest) {
		r.Name = "temp-1"
		r.Temporary = &network.SpinUpTemporary{Minutes: 30, TeardownWhenEmptyMinutes: 5}
	})
	id := "new00001"
	now = now.Add(31 * time.Minute)

	// the ticker saw the server due, then the user cancelled before the step ran: the step is skipped
	_, err := network.CancelTemporary(f.Env.Env, id, false)
	require.NoError(t, err)
	v := automaticTeardown(t, f, runner, id, network.TeardownReasonExpired)
	assert.Equal(t, network.StatusSuccess, v.Status)
	require.Len(t, v.Steps, 1)
	assert.Equal(t, network.StatusSkipped, v.Steps[0].Status)
	assert.Contains(t, v.Steps[0].Message, "cancelled meanwhile")
	assert.Empty(t, f.Servers.Deleted)

	// extended instead of cancelled: skipped as well
	_, err = network.ResumeTemporary(f.Env.Env, id, network.TemporaryUpdate{ExtendMinutes: 30})
	require.NoError(t, err)
	v = automaticTeardown(t, f, runner, id, network.TeardownReasonExpired)
	assert.Equal(t, network.StatusSkipped, v.Steps[0].Status)
	assert.Contains(t, v.Steps[0].Message, "lifetime was changed")

	// an empty teardown is skipped when a player joined meanwhile
	f.Servers.SetRunning(id, true, 2)
	v = automaticTeardown(t, f, runner, id, network.TeardownReasonEmpty)
	assert.Equal(t, network.StatusSkipped, v.Steps[0].Status)
	assert.Contains(t, v.Steps[0].Message, "player(s) joined")
	assert.Empty(t, f.Servers.Deleted)

	// once the step deletes the server, changes are refused until it is gone
	f.Servers.SetRunning(id, false, 0)
	blocking := &blockingDelete{Servers: f.Env.Env.Servers, started: make(chan struct{}), release: make(chan struct{})}
	f.Env.Env.Servers = blocking
	now = now.Add(31 * time.Minute)
	var wg sync.WaitGroup
	wg.Add(1)
	var final *network.JobView
	go func() {
		defer wg.Done()
		final = automaticTeardown(t, f, runner, id, network.TeardownReasonExpired)
	}()
	<-blocking.started
	assert.True(t, network.TearingDown(id))
	_, err = network.CancelTemporary(f.Env.Env, id, false)
	assert.ErrorIs(t, err, network.ErrTeardownRunning)
	_, err = network.UpdateTemporary(f.Env.Env, id, network.TemporaryUpdate{ExtendMinutes: 10})
	assert.ErrorIs(t, err, network.ErrTeardownRunning)
	require.NotNil(t, network.TemporaryStateOf(f.Env.Env, id))
	assert.True(t, network.TemporaryStateOf(f.Env.Env, id).TearingDown)
	close(blocking.release)
	wg.Wait()
	assert.Equal(t, network.StatusSuccess, final.Steps[0].Status, final.Steps[0].Message)
	assert.False(t, network.TearingDown(id))
	assert.Equal(t, []string{id}, f.Servers.Deleted)
}

// TestTeardownRaceConcurrent runs cancels against automatic teardowns at the same time: either the cancel wins
// (the server stays and the step is skipped) or the teardown wins (the cancel is refused or finds nothing).
func TestTeardownRaceConcurrent(t *testing.T) {
	for i := 0; i < 5; i++ {
		f := newFakeNet(t)
		now := time.Now().UTC()
		f.Env.Env.Now = func() time.Time { return now }
		runner := network.NewRunner(f.Env.Env, func() int { return 2 })
		spunUp(t, f, func(r *network.SpinUpRequest) {
			r.Name = "temp-1"
			r.Temporary = &network.SpinUpTemporary{Minutes: 1}
		})
		id := "new00001"
		now = now.Add(2 * time.Minute)

		var cancelErr error
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, cancelErr = network.CancelTemporary(f.Env.Env, id, false)
		}()
		v := automaticTeardown(t, f, runner, id, network.TeardownReasonExpired)
		wg.Wait()
		deleted := len(f.Servers.Deleted) == 1
		if deleted {
			assert.Equal(t, network.StatusSuccess, v.Steps[0].Status)
			if cancelErr != nil {
				assert.True(t, errors.Is(cancelErr, network.ErrTeardownRunning) || errors.Is(cancelErr, network.ErrNotTemporary), cancelErr)
			}
		} else {
			require.NoError(t, cancelErr)
			assert.Equal(t, network.StatusSkipped, v.Steps[0].Status)
		}
	}
}

type blockingDelete struct {
	network.Servers
	once    sync.Once
	started chan struct{}
	release chan struct{}
}

func (b *blockingDelete) Delete(ctx context.Context, id string) error {
	b.once.Do(func() { close(b.started) })
	<-b.release
	return b.Servers.Delete(ctx, id)
}
