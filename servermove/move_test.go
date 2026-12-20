package servermove

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMoveCopiesTheServerAndSwitchesThePanel(t *testing.T) {
	c := newCluster(t, 2)
	a, b := c.node(0), c.node(1)
	id := c.addServer(a, true, 2)
	before := a.get(t, id)
	wantFiles := map[string]string{}
	for k, v := range before.files {
		wantFiles[k] = v
	}

	m := c.move(id, b, nil)
	require.Equal(t, models.ServerMoveStatusSuccess, m.Status, m.Error+"\n"+m.Log)
	assert.Empty(t, m.Warnings)

	// the panel uses the new node, with the IP of the new node (it was the old node's public host)
	assert.Equal(t, b.id, c.nodeOf(id))
	assert.Equal(t, c.models[b.id].PublicHost, c.serverRow(id).IP)
	assert.Equal(t, c.models[a.id].PublicHost, m.SourceIP)
	assert.Equal(t, c.models[b.id].PublicHost, m.TargetIP)
	assert.NotNil(t, m.SwitchedAt)
	assert.Equal(t, models.ServerMoveSourceParked, m.SourceState)

	// the new copy has the files, flags, tasks and scheduler settings, and runs again (it was running)
	moved := b.get(t, id)
	assert.Equal(t, wantFiles, moved.files)
	assert.Equal(t, Flags{AutoStart: true, AutoRestartOnCrash: true}, moved.flags())
	assert.Len(t, moved.sched.Tasks, 1)
	assert.Equal(t, "Nightly restart", moved.sched.Tasks["restart"].Name)
	assert.Equal(t, "Europe/Berlin", moved.sched.Timezone)
	assert.Equal(t, uint(2), moved.sched.ConcurrentLimit)
	assert.True(t, moved.running)
	assert.True(t, m.WasRunning)
	assert.True(t, m.StartAfter)
	assert.Equal(t, c.models[b.id].PublicHost, moved.def.Variables["ip"].Value, "the ip variable follows the node host")

	// the old copy is parked: stopped, nothing starts it by itself, files and archive kept
	old := a.get(t, id)
	assert.False(t, old.running)
	assert.Equal(t, Flags{}, old.flags())
	assert.Empty(t, old.sched.Tasks)
	assert.Equal(t, "Europe/Berlin", old.sched.Timezone, "parking keeps the scheduler settings")
	assert.Equal(t, wantFiles, old.files)
	assert.Contains(t, a.archiveNames(id), m.ArchiveName)
	assert.NotZero(t, m.ArchiveSize)
	assert.Len(t, m.ArchiveSha256, 64)
	assert.Equal(t, m.ArchiveSize, m.BytesSent)

	// the backups were copied byte for byte; the transfer archive did not stay on the new node
	assert.Equal(t, 2, m.BackupsTotal)
	assert.Equal(t, 2, m.BackupsCopied)
	assert.Equal(t, []string{"old-" + id + "-0.tar.gz", "old-" + id + "-1.tar.gz"}, b.archiveNames(id))
	for _, name := range b.archiveNames(id) {
		assert.Equal(t, a.archives[id][name], b.archives[id][name])
	}
	assert.ElementsMatch(t, []string{"old-" + id + "-0.tar.gz", "old-" + id + "-1.tar.gz"}, decodeProgress(t, m).CopiedBackups)

	// the copy on the new node was created parked: nothing could start it before the switch
	assert.False(t, services.IsServerMoving(id))
	assert.Equal(t, "", c.r.Reversible(m))
	assert.Equal(t, "", c.r.Removable(m))
}

func TestAServerThatIgnoresStopIsKilled(t *testing.T) {
	c := newCluster(t, 2)
	a, b := c.node(0), c.node(1)
	id := c.addServer(a, true, 0)
	a.stubborn = true

	m, err := c.r.StartMove(context.Background(), id, Request{NodeID: b.id}, nil)
	require.NoError(t, err)
	m = c.wait(m.ID)
	require.Equal(t, models.ServerMoveStatusSuccess, m.Status, m.Error)
	assert.Equal(t, 1, a.called("Kill"))
	assert.Contains(t, m.Log, "did not stop within")
	assert.False(t, a.get(t, id).running)
	assert.True(t, b.get(t, id).running)
}

func TestMoveOfAStoppedServerLeavesItStopped(t *testing.T) {
	c := newCluster(t, 2)
	a, b := c.node(0), c.node(1)
	id := c.addServer(a, false, 0)
	m := c.move(id, b, nil)
	require.Equal(t, models.ServerMoveStatusSuccess, m.Status, m.Error)
	assert.False(t, b.get(t, id).running)
	assert.False(t, m.StartAfter)
	assert.Zero(t, a.called("Stop"))

	// start: true starts it anyway
	id2 := c.addServer(a, false, 0)
	m = c.move(id2, b, boolPtr(true))
	require.Equal(t, models.ServerMoveStatusSuccess, m.Status, m.Error)
	assert.True(t, b.get(t, id2).running)
}

func TestMoveKeepsAnIPThatIsNotANodeHost(t *testing.T) {
	c := newCluster(t, 2)
	a, b := c.node(0), c.node(1)
	id := c.addServer(a, false, 0)
	require.NoError(t, testDB.Table("servers").Where("identifier = ?", id).Update("ip", "0.0.0.0").Error)
	m := c.move(id, b, nil)
	require.Equal(t, models.ServerMoveStatusSuccess, m.Status, m.Error)
	assert.Equal(t, "0.0.0.0", c.serverRow(id).IP)
	assert.Equal(t, "0.0.0.0", m.TargetIP)
}

// every failure before the switch leaves the server where it was, as it was
func TestMoveFailureUndoesEverything(t *testing.T) {
	type setup func(a, b *fakeNode)
	cases := []struct {
		name   string
		setup  setup
		errSub string
	}{
		{"reading the definition", func(a, b *fakeNode) { a.failOnce["Definition"] = errInjected }, "reading the server"},
		{"parking", func(a, b *fakeNode) { a.failOnce["SetScheduler"] = errInjected }, "parking"},
		{"stopping", func(a, b *fakeNode) { a.failOnce["Stop"] = errInjected }, "stopping"},
		{"archiving", func(a, b *fakeNode) { a.failOnce["CreateBackup"] = errInjected }, "archive"},
		{"creating on the target", func(a, b *fakeNode) { b.failOnce["Create"] = errInjected }, "creating the server"},
		{"uploading", func(a, b *fakeNode) { b.failOnce["UploadBackup"] = errInjected }, "sending the archive"},
		{"corrupted upload", func(a, b *fakeNode) { b.corrupt = true }, "does not match"},
		{"starting the restore", func(a, b *fakeNode) { b.failOnce["Restore"] = errInjected }, "restore"},
		{"restore failing on the node", func(a, b *fakeNode) { b.restoreFails = true }, "disk full"},
		{"setting up the target", func(a, b *fakeNode) {
			// the first SetFlags on the target is the unpark before the switch
			b.failOnce["SetFlags"] = errInjected
		}, "setting up the server"},
		{"target goes down", func(a, b *fakeNode) { b.failOnce["Restore"] = errDown }, "connection refused"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newCluster(t, 2)
			a, b := c.node(0), c.node(1)
			id := c.addServer(a, true, 1)
			tc.setup(a, b)
			m, err := c.r.StartMove(context.Background(), id, Request{NodeID: b.id}, nil)
			require.NoError(t, err)
			m = c.wait(m.ID)

			require.Equal(t, models.ServerMoveStatusFailed, m.Status, m.Log)
			assert.Contains(t, m.Error, tc.errSub)
			assert.Nil(t, m.SwitchedAt)
			assert.Equal(t, models.ServerMoveSourceNone, m.SourceState)
			assert.Equal(t, a.id, c.nodeOf(id), "the panel still uses the old node")
			assert.Equal(t, c.models[a.id].PublicHost, c.serverRow(id).IP)

			src := a.get(t, id)
			assert.True(t, src.running, "the server runs again")
			assert.Equal(t, Flags{AutoStart: true, AutoRestartOnCrash: true}, src.flags(), "the flags are back")
			assert.Len(t, src.sched.Tasks, 1, "the tasks are back")
			assert.Equal(t, []string{"old-" + id + "-0.tar.gz"}, a.archiveNames(id), "the move archive is removed")

			b.restoreFails, b.corrupt = false, false
			assert.False(t, b.has(id), "no copy is left on the target")
			assert.Empty(t, b.archiveNames(id), "no archive is left on the target")
			assert.False(t, services.IsServerMoving(id))
			assert.NotEqual(t, "", c.r.Reversible(m))
			assert.NotEqual(t, "", c.r.Removable(m))
		})
	}
}

func TestMoveFailingWhileCopyingBackupsIsUndone(t *testing.T) {
	c := newCluster(t, 2)
	a, b := c.node(0), c.node(1)
	id := c.addServer(a, false, 3)
	// the transfer archive and the first backup go through, the second backup fails
	c.r.NodeFor = func(node *models.Node) Node {
		n := c.nodes[node.ID]
		if n == b {
			return &uploadLimiter{fakeNode: n, left: 2}
		}
		return n
	}
	m, err := c.r.StartMove(context.Background(), id, Request{NodeID: b.id}, nil)
	require.NoError(t, err)
	m = c.wait(m.ID)
	require.Equal(t, models.ServerMoveStatusFailed, m.Status, m.Log)
	assert.Contains(t, m.Error, "copying backup")
	assert.Equal(t, a.id, c.nodeOf(id))
	assert.False(t, b.has(id))
	assert.Empty(t, b.archiveNames(id), "copied backups are removed with the unfinished copy")
	assert.Len(t, a.archiveNames(id), 3, "the backups on the old node are untouched")
}

func TestBackupMissingOnTheOldNodeIsSkipped(t *testing.T) {
	c := newCluster(t, 2)
	a, b := c.node(0), c.node(1)
	id := c.addServer(a, false, 2)
	a.mu.Lock()
	delete(a.archives[id], "old-"+id+"-1.tar.gz")
	a.mu.Unlock()
	m := c.move(id, b, nil)
	require.Equal(t, models.ServerMoveStatusSuccess, m.Status, m.Error)
	assert.Equal(t, 1, m.BackupsCopied)
	assert.Contains(t, m.Warnings, "is not on")
	assert.Equal(t, []string{"old-" + id + "-0.tar.gz"}, b.archiveNames(id))
}

// uploadLimiter lets a number of uploads through, then fails.
type uploadLimiter struct {
	*fakeNode
	left int
}

func (u *uploadLimiter) UploadBackup(ctx context.Context, id, fileName string, r io.Reader, size int64) (Upload, error) {
	if u.left <= 0 {
		return Upload{}, errInjected
	}
	u.left--
	return u.fakeNode.UploadBackup(ctx, id, fileName, r, size)
}

func TestMoveRefusals(t *testing.T) {
	c := newCluster(t, 3)
	a, b, x := c.node(0), c.node(1), c.node(2)
	id := c.addServer(a, false, 0)

	_, err := c.r.StartMove(context.Background(), id, Request{NodeID: a.id}, nil)
	assert.ErrorIs(t, err, pufferpanel.ErrMoveSameNode)

	b.setDown(true)
	chk, err := c.r.Check(context.Background(), id, b.id)
	require.NoError(t, err)
	assert.False(t, chk.Ready)
	assert.Contains(t, chk.Problems[0], "cannot be reached")
	_, err = c.r.StartMove(context.Background(), id, Request{NodeID: b.id}, nil)
	assertMoveError(t, err, "ErrMoveNotPossible")
	b.setDown(false)

	x.features = []string{FeatureFuguBackups} // an older Fugu node
	chk, err = c.r.Check(context.Background(), id, x.id)
	require.NoError(t, err)
	assert.False(t, chk.Ready)
	assert.Contains(t, chk.Problems[0], "update it")

	// a server with the same id on the target that no move left there
	b.mu.Lock()
	b.servers[id] = &fakeServer{files: map[string]string{"x": "y"}}
	b.mu.Unlock()
	chk, err = c.r.Check(context.Background(), id, b.id)
	require.NoError(t, err)
	assert.False(t, chk.Ready)
	assert.Contains(t, chk.Problems[len(chk.Problems)-1], "no move left there")
	b.mu.Lock()
	delete(b.servers, id)
	b.mu.Unlock()

	// another server on the same port and address
	other := c.addServer(b, false, 0)
	require.NoError(t, testDB.Table("servers").Where("identifier = ?", other).Updates(map[string]interface{}{"port": c.serverRow(id).Port, "ip": "0.0.0.0"}).Error)
	chk, err = c.r.Check(context.Background(), id, b.id)
	require.NoError(t, err)
	assert.False(t, chk.Ready)
	assert.Contains(t, chk.Problems[0], "port")
	require.NoError(t, testDB.Table("servers").Where("identifier = ?", other).Update("port", 1).Error)

	// a backup of the server running
	c.locked[id] = true
	_, err = c.r.StartMove(context.Background(), id, Request{NodeID: b.id}, nil)
	assert.ErrorIs(t, err, pufferpanel.ErrBackupJobRunning)
	delete(c.locked, id)
	assert.False(t, services.IsServerMoving(id), "a refused move leaves no mark")

	// unknown server, unknown node
	_, err = c.r.Check(context.Background(), "nope", b.id)
	assert.ErrorIs(t, err, pufferpanel.ErrServerNotFound)
	_, err = c.r.Check(context.Background(), id, 99999)
	assert.ErrorIs(t, err, pufferpanel.ErrNodeInvalid)

	// a move is running
	block := make(chan struct{})
	a.block = block
	m, err := c.r.StartMove(context.Background(), id, Request{NodeID: b.id}, nil)
	require.NoError(t, err)
	assert.Eventually(t, func() bool { return a.called("CreateBackup") > 0 }, 5*time.Second, time.Millisecond)
	assert.True(t, services.IsServerMoving(id), "the panel knows the server is moving")
	_, err = c.r.StartMove(context.Background(), id, Request{NodeID: x.id}, nil)
	assertMoveError(t, err, "ErrMoveNotPossible")
	close(block)
	a.block = nil
	m = c.wait(m.ID)
	assert.Equal(t, models.ServerMoveStatusSuccess, m.Status, m.Error)
	assert.False(t, services.IsServerMoving(id))
}

func assertMoveError(t *testing.T, err error, code string) {
	t.Helper()
	var pe *pufferpanel.Error
	require.True(t, errors.As(err, &pe), "error %v", err)
	assert.Equal(t, code, pe.Code)
}

func TestCheckReportsWhatAMoveDoes(t *testing.T) {
	c := newCluster(t, 2)
	a, b := c.node(0), c.node(1)
	id := c.addServer(a, true, 2)
	chk, err := c.r.Check(context.Background(), id, b.id)
	require.NoError(t, err)
	assert.True(t, chk.Ready, chk.Problems)
	assert.Equal(t, a.id, chk.Source.ID)
	assert.Equal(t, b.id, chk.Target.ID)
	require.NotNil(t, chk.Running)
	assert.True(t, *chk.Running)
	assert.Equal(t, 2, chk.Backups)
	assert.Equal(t, c.models[b.id].PublicHost, chk.NewIP)
	assert.Len(t, chk.Warnings, 2) // IP change, running server
	assert.Nil(t, chk.ReplacesMoveID)
}

func TestRollbackSwitchesBackToTheOldCopy(t *testing.T) {
	c := newCluster(t, 2)
	a, b := c.node(0), c.node(1)
	id := c.addServer(a, true, 1)
	m := c.move(id, b, nil)
	require.Equal(t, models.ServerMoveStatusSuccess, m.Status, m.Error)

	// changes on the new node: data (not carried back) and settings (carried back)
	b.mu.Lock()
	b.servers[id].files["world/level.dat"] = "changed on b"
	b.servers[id].sched.Tasks["backup"] = pufferpanel.Task{Name: "Backup"}
	b.servers[id].def.Execution.AutoRestartFromGraceful = true
	b.mu.Unlock()

	rb, err := c.r.StartRollback(context.Background(), m.ID, RollbackRequest{}, nil)
	require.NoError(t, err)
	rb = c.wait(rb.ID)
	require.Equal(t, models.ServerMoveStatusSuccess, rb.Status, rb.Error+"\n"+rb.Log)
	assert.Equal(t, models.ServerMoveKindRollback, rb.Kind)

	assert.Equal(t, a.id, c.nodeOf(id))
	assert.Equal(t, c.models[a.id].PublicHost, c.serverRow(id).IP, "the IP is back")
	live := a.get(t, id)
	assert.True(t, live.running)
	assert.Equal(t, "level of "+id, live.files["world/level.dat"], "the data of the move is back")
	assert.Len(t, live.sched.Tasks, 2, "settings made on the new node come back")
	assert.Equal(t, Flags{AutoStart: true, AutoRestartOnCrash: true, AutoRestartOnGraceful: true}, live.flags())

	parked := b.get(t, id)
	assert.False(t, parked.running)
	assert.Equal(t, Flags{}, parked.flags())
	assert.Empty(t, parked.sched.Tasks)
	assert.Equal(t, "changed on b", parked.files["world/level.dat"], "the new node keeps its data")

	m, _ = c.r.moves().Get(m.ID)
	assert.Equal(t, models.ServerMoveSourceRestored, m.SourceState)
	require.NotNil(t, m.ReversedByID)
	assert.Equal(t, rb.ID, *m.ReversedByID)
	assert.Equal(t, models.ServerMoveSourceParked, rb.SourceState)
	assert.Equal(t, "it was rolled back already", c.r.Reversible(m))
	assert.Equal(t, "no old copy is left", c.r.Removable(m))

	// the rollback itself can be rolled back (back to the copy on b, with its data)
	assert.Equal(t, "", c.r.Reversible(rb))
	again, err := c.r.StartRollback(context.Background(), rb.ID, RollbackRequest{Start: boolPtr(false)}, nil)
	require.NoError(t, err)
	again = c.wait(again.ID)
	require.Equal(t, models.ServerMoveStatusSuccess, again.Status, again.Error)
	assert.Equal(t, b.id, c.nodeOf(id))
	assert.Equal(t, "changed on b", b.get(t, id).files["world/level.dat"])
	assert.False(t, b.get(t, id).running, "start: false")
}

func TestRollbackRefusals(t *testing.T) {
	c := newCluster(t, 3)
	a, b, x := c.node(0), c.node(1), c.node(2)
	id := c.addServer(a, false, 0)
	first := c.move(id, b, nil)
	require.Equal(t, models.ServerMoveStatusSuccess, first.Status, first.Error)
	second := c.move(id, x, nil)
	require.Equal(t, models.ServerMoveStatusSuccess, second.Status, second.Error)

	_, err := c.r.StartRollback(context.Background(), first.ID, RollbackRequest{}, nil)
	assertMoveError(t, err, "ErrMoveNotReversible")
	assert.Equal(t, "the server was moved again since", c.r.Reversible(first))

	// the new node is down: refused unless forced
	x.setDown(true)
	_, err = c.r.StartRollback(context.Background(), second.ID, RollbackRequest{}, nil)
	assertMoveError(t, err, "ErrMoveNodeUnreachable")
	x.setDown(false)

	// the old copy is gone
	b.mu.Lock()
	delete(b.servers, id)
	b.mu.Unlock()
	_, err = c.r.StartRollback(context.Background(), second.ID, RollbackRequest{}, nil)
	assertMoveError(t, err, "ErrMoveNotReversible")

	failed := &models.ServerMove{Kind: models.ServerMoveKindMove, ServerID: id, Status: models.ServerMoveStatusFailed, StartedAt: time.Now()}
	require.NoError(t, testDB.Create(failed).Error)
	assert.Equal(t, "it did not finish", c.r.Reversible(failed))
}

func TestForcedRollbackWhileTheNewNodeIsDown(t *testing.T) {
	c := newCluster(t, 2)
	a, b := c.node(0), c.node(1)
	id := c.addServer(a, true, 0)
	m := c.move(id, b, nil)
	require.Equal(t, models.ServerMoveStatusSuccess, m.Status, m.Error)

	b.setDown(true)
	rb, err := c.r.StartRollback(context.Background(), m.ID, RollbackRequest{Force: true}, nil)
	require.NoError(t, err)
	rb = c.wait(rb.ID)
	require.Equal(t, models.ServerMoveStatusSuccess, rb.Status, rb.Error+"\n"+rb.Log)
	assert.Equal(t, a.id, c.nodeOf(id))
	assert.True(t, a.get(t, id).running, "it was running before the move")
	assert.Equal(t, Flags{AutoStart: true, AutoRestartOnCrash: true}, a.get(t, id).flags(), "the flags recorded by the move")
	assert.Len(t, a.get(t, id).sched.Tasks, 1)
	assert.Equal(t, models.ServerMoveSourceStale, rb.SourceState)
	assert.NotEmpty(t, rb.Warnings)

	// still down: nothing happens
	c.r.ParkStaleCopies(context.Background())
	rb, _ = c.r.moves().Get(rb.ID)
	assert.Equal(t, models.ServerMoveSourceStale, rb.SourceState)

	// the node comes back with its copy running: it is stopped and parked
	b.setDown(false)
	require.True(t, b.get(t, id).running)
	c.r.ParkStaleCopies(context.Background())
	rb, _ = c.r.moves().Get(rb.ID)
	assert.Equal(t, models.ServerMoveSourceParked, rb.SourceState)
	assert.False(t, b.get(t, id).running)
	assert.Equal(t, Flags{}, b.get(t, id).flags())
	assert.Empty(t, b.get(t, id).sched.Tasks)
	assert.Equal(t, a.id, c.nodeOf(id), "the panel stays on the old node")
}

func TestMoveBackReplacesTheOldCopy(t *testing.T) {
	c := newCluster(t, 2)
	a, b := c.node(0), c.node(1)
	id := c.addServer(a, false, 2)
	there := c.move(id, b, nil)
	require.Equal(t, models.ServerMoveStatusSuccess, there.Status, there.Error)

	b.mu.Lock()
	b.servers[id].files["world/level.dat"] = "played on b"
	b.mu.Unlock()

	chk, err := c.r.Check(context.Background(), id, a.id)
	require.NoError(t, err)
	assert.True(t, chk.Ready, chk.Problems)
	require.NotNil(t, chk.ReplacesMoveID)
	assert.Equal(t, there.ID, *chk.ReplacesMoveID)

	back := c.move(id, a, nil)
	require.Equal(t, models.ServerMoveStatusSuccess, back.Status, back.Error+"\n"+back.Log)
	assert.Equal(t, a.id, c.nodeOf(id))
	assert.Equal(t, "played on b", a.get(t, id).files["world/level.dat"], "the current data came back")
	assert.Equal(t, Flags{AutoStart: true, AutoRestartOnCrash: true}, a.get(t, id).flags())
	assert.Equal(t, 2, back.BackupsCopied, "the backups already on a are kept, not copied twice")
	assert.Empty(t, decodeProgress(t, back).CopiedBackups)
	assert.NotContains(t, a.archiveNames(id), there.ArchiveName, "the old move archive is removed with the old copy")

	there, _ = c.r.moves().Get(there.ID)
	assert.Equal(t, models.ServerMoveSourceReplaced, there.SourceState)
	assert.Equal(t, models.ServerMoveSourceParked, back.SourceState)
	assert.False(t, b.get(t, id).running)
	assert.Equal(t, Flags{}, b.get(t, id).flags())
}

func TestCleanupRemovesTheOldCopy(t *testing.T) {
	c := newCluster(t, 2)
	a, b := c.node(0), c.node(1)
	id := c.addServer(a, false, 2)
	m := c.move(id, b, nil)
	require.Equal(t, models.ServerMoveStatusSuccess, m.Status, m.Error)

	a.setDown(true)
	_, err := c.r.Cleanup(context.Background(), m.ID, nil)
	assertMoveError(t, err, "ErrMoveNodeUnreachable")
	a.setDown(false)

	uid := uint(7)
	m, err = c.r.Cleanup(context.Background(), m.ID, &uid)
	require.NoError(t, err)
	assert.Equal(t, models.ServerMoveSourceRemoved, m.SourceState)
	assert.False(t, a.has(id))
	assert.Empty(t, a.archiveNames(id), "the move archive and the copied backups are removed")
	assert.Equal(t, b.id, c.nodeOf(id))
	assert.True(t, b.has(id), "the live copy is untouched")
	assert.Len(t, b.archiveNames(id), 2)
	assert.Equal(t, "the old copy was removed", c.r.Reversible(m))

	_, err = c.r.Cleanup(context.Background(), m.ID, nil)
	assertMoveError(t, err, "ErrMoveCleanupRefused")
}

func TestCleanupNeverRemovesTheLiveCopy(t *testing.T) {
	c := newCluster(t, 2)
	a, b := c.node(0), c.node(1)
	id := c.addServer(a, false, 0)
	m := c.move(id, b, nil)
	require.Equal(t, models.ServerMoveStatusSuccess, m.Status, m.Error)
	// the panel was pointed back at a by hand: the "old copy" is the live server now
	require.NoError(t, testDB.Table("servers").Where("identifier = ?", id).Update("node_id", a.id).Error)
	assert.Equal(t, "the server runs from that copy", c.r.Removable(m))
	_, err := c.r.Cleanup(context.Background(), m.ID, nil)
	assertMoveError(t, err, "ErrMoveCleanupRefused")
	assert.True(t, a.has(id))
	assert.Zero(t, a.called("Delete"))
}

func TestForgetServerRemovesOldCopiesOfADeletedServer(t *testing.T) {
	c := newCluster(t, 3)
	a, b, x := c.node(0), c.node(1), c.node(2)
	id := c.addServer(a, false, 0)
	require.Equal(t, models.ServerMoveStatusSuccess, c.move(id, b, nil).Status)
	require.Equal(t, models.ServerMoveStatusSuccess, c.move(id, x, nil).Status)
	require.True(t, a.has(id))
	require.True(t, b.has(id))

	require.NoError(t, testDB.Where("identifier = ?", id).Delete(&models.Server{}).Error)
	c.r.ForgetServer(id)
	c.r.Wait()
	assert.False(t, a.has(id))
	assert.False(t, b.has(id))
	list, err := c.r.moves().OldCopies(id)
	require.NoError(t, err)
	assert.Empty(t, list)
}

func TestRecoverInterruptedMoveUndoesIt(t *testing.T) {
	c := newCluster(t, 2)
	a, b := c.node(0), c.node(1)
	id := c.addServer(a, true, 0)

	// what a move had done when the panel died: source parked and stopped, archive made, target created
	src := a.get(t, id)
	flags := src.flags()
	sched := copySched(src.sched)
	require.NoError(t, park(context.Background(), a, id, sched))
	require.NoError(t, a.Stop(context.Background(), id))
	archive, err := a.CreateBackup(context.Background(), id)
	require.NoError(t, err)
	require.NoError(t, b.Create(context.Background(), id, &src.def))
	_, err = b.UploadBackup(context.Background(), id, "fugu-move-1.tar.gz", strings.NewReader("x"), 1)
	require.NoError(t, err)

	fj, _ := json.Marshal(flags)
	sj, _ := json.Marshal(sched)
	pj, _ := json.Marshal(progress{SourceParked: true, SourceStopped: true, Archive: archive, TargetCreated: true, TargetFiles: []string{"fugu-move-1.tar.gz"}})
	m := &models.ServerMove{Kind: models.ServerMoveKindMove, ServerID: id, SourceNodeID: a.id, SourceNodeName: a.name,
		TargetNodeID: b.id, TargetNodeName: b.name, Status: models.ServerMoveStatusRunning, WasRunning: true,
		Flags: string(fj), Scheduler: string(sj), Progress: string(pj), ArchiveName: archive, StartedAt: time.Now()}
	require.NoError(t, testDB.Create(m).Error)

	// a move that had switched: only marked done
	now := time.Now()
	done := &models.ServerMove{Kind: models.ServerMoveKindMove, ServerID: "other", Status: models.ServerMoveStatusRunning,
		SwitchedAt: &now, SourceState: models.ServerMoveSourceParked, StartedAt: now}
	require.NoError(t, testDB.Create(done).Error)

	require.NoError(t, c.r.RecoverInterrupted())
	m = c.wait(m.ID)
	assert.Equal(t, models.ServerMoveStatusFailed, m.Status)
	assert.Contains(t, m.Error, "panel restart")
	assert.False(t, b.has(id))
	assert.Empty(t, b.archiveNames(id))
	live := a.get(t, id)
	assert.True(t, live.running)
	assert.Equal(t, flags, live.flags())
	assert.Len(t, live.sched.Tasks, 1)
	assert.NotContains(t, a.archiveNames(id), archive)
	assert.Equal(t, a.id, c.nodeOf(id))

	done, _ = c.r.moves().Get(done.ID)
	assert.Equal(t, models.ServerMoveStatusSuccess, done.Status)
	assert.NotEmpty(t, done.Warnings)
}

func TestRecoverWaitsForANodeThatIsStillStarting(t *testing.T) {
	c := newCluster(t, 2)
	a, b := c.node(0), c.node(1)
	id := c.addServer(a, true, 0)
	src := a.get(t, id)
	flags := src.flags()
	sched := copySched(src.sched)
	require.NoError(t, park(context.Background(), a, id, sched))
	require.NoError(t, a.Stop(context.Background(), id))
	require.NoError(t, b.Create(context.Background(), id, &src.def))

	fj, _ := json.Marshal(flags)
	sj, _ := json.Marshal(sched)
	pj, _ := json.Marshal(progress{SourceParked: true, SourceStopped: true, TargetCreated: true})
	m := &models.ServerMove{Kind: models.ServerMoveKindMove, ServerID: id, SourceNodeID: a.id, SourceNodeName: a.name,
		TargetNodeID: b.id, TargetNodeName: b.name, Status: models.ServerMoveStatusRunning, WasRunning: true,
		Flags: string(fj), Scheduler: string(sj), Progress: string(pj), StartedAt: time.Now()}
	require.NoError(t, testDB.Create(m).Error)

	b.setDown(true)
	c.r.RecoverWait = 10 * time.Second
	require.NoError(t, c.r.RecoverInterrupted())
	time.Sleep(50 * time.Millisecond)
	assert.True(t, services.IsServerMoving(id), "the server stays locked while waiting")
	b.setDown(false)

	m = c.wait(m.ID)
	assert.Equal(t, models.ServerMoveStatusFailed, m.Status)
	assert.False(t, b.has(id), "the half-made copy is removed once the node answers")
	assert.True(t, a.get(t, id).running)
	assert.False(t, services.IsServerMoving(id))
}

func TestStoppingThePanelDuringAMoveUndoesIt(t *testing.T) {
	c := newCluster(t, 2)
	a, b := c.node(0), c.node(1)
	id := c.addServer(a, true, 0)
	block := make(chan struct{})
	b.mu.Lock()
	b.block = nil
	b.mu.Unlock()
	a.block = block
	m, err := c.r.StartMove(context.Background(), id, Request{NodeID: b.id}, nil)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return a.called("CreateBackup") > 0 }, 5*time.Second, time.Millisecond)
	go func() {
		time.Sleep(20 * time.Millisecond)
		close(block)
	}()
	c.r.cancel()
	m = c.wait(m.ID)
	assert.Equal(t, models.ServerMoveStatusFailed, m.Status, m.Log)
	assert.Equal(t, a.id, c.nodeOf(id))
	assert.True(t, a.get(t, id).running)
	assert.Equal(t, Flags{AutoStart: true, AutoRestartOnCrash: true}, a.get(t, id).flags())
	assert.False(t, b.has(id))
}

func TestMapIP(t *testing.T) {
	src := &models.Node{PublicHost: "a.example.com", PrivateHost: "10.0.0.1"}
	dst := &models.Node{PublicHost: "b.example.com", PrivateHost: "10.0.0.2"}
	local := &models.Node{PublicHost: "127.0.0.1", PrivateHost: "127.0.0.1"}
	cases := []struct {
		ip       string
		src, dst *models.Node
		want     string
	}{
		{"a.example.com", src, dst, "b.example.com"},
		{"A.EXAMPLE.COM", src, dst, "b.example.com"},
		{"10.0.0.1", src, dst, "10.0.0.2"},
		{"0.0.0.0", src, dst, "0.0.0.0"},
		{"", src, dst, ""},
		{"127.0.0.1", src, dst, "127.0.0.1"},
		{"203.0.113.5", src, dst, "203.0.113.5"},
		{"a.example.com", src, local, "a.example.com"}, // the target has no usable host: keep it
		{"10.0.0.1", src, &models.Node{PublicHost: "b.example.com", PrivateHost: "127.0.0.1"}, "b.example.com"},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, MapIP(tc.ip, tc.src, tc.dst), tc.ip)
	}
}

// hookCalls records the AfterSwitch calls of one test and restores the hook afterwards.
func hookCalls(t *testing.T, fail error) *[]models.ServerMove {
	t.Helper()
	var mu sync.Mutex
	calls := []models.ServerMove{}
	old := AfterSwitch
	AfterSwitch = func(ctx context.Context, m *models.ServerMove, logf func(string, ...interface{})) error {
		mu.Lock()
		calls = append(calls, *m)
		mu.Unlock()
		logf("proxies updated")
		return fail
	}
	t.Cleanup(func() { AfterSwitch = old })
	return &calls
}

func TestAfterSwitchRunsAfterMoveAndRollback(t *testing.T) {
	calls := hookCalls(t, nil)
	c := newCluster(t, 2)
	a, b := c.node(0), c.node(1)
	id := c.addServer(a, true, 0)

	m := c.move(id, b, nil)
	require.Equal(t, models.ServerMoveStatusSuccess, m.Status, m.Error)
	require.Len(t, *calls, 1)
	assert.Equal(t, id, (*calls)[0].ServerID)
	assert.Equal(t, a.id, (*calls)[0].SourceNodeID)
	assert.Equal(t, b.id, (*calls)[0].TargetNodeID)
	assert.Contains(t, m.Log, "proxies updated")

	rb, err := c.r.StartRollback(context.Background(), m.ID, RollbackRequest{}, nil)
	require.NoError(t, err)
	rb = c.wait(rb.ID)
	require.Equal(t, models.ServerMoveStatusSuccess, rb.Status, rb.Error)
	require.Len(t, *calls, 2)
	assert.Equal(t, b.id, (*calls)[1].SourceNodeID, "the rollback moves from the new node")
	assert.Equal(t, a.id, (*calls)[1].TargetNodeID)
}

func TestAfterSwitchIsSkippedWhenTheCallerKeepsTheProxies(t *testing.T) {
	calls := hookCalls(t, nil)
	c := newCluster(t, 2)
	a, b := c.node(0), c.node(1)
	id := c.addServer(a, false, 0)

	m, err := c.r.StartMove(context.Background(), id, Request{NodeID: b.id, KeepProxies: true}, nil)
	require.NoError(t, err)
	m = c.wait(m.ID)
	require.Equal(t, models.ServerMoveStatusSuccess, m.Status, m.Error)
	assert.Empty(t, *calls)
}

func TestAFailingAfterSwitchIsOnlyAWarning(t *testing.T) {
	hookCalls(t, errors.New("proxy offline"))
	c := newCluster(t, 2)
	a, b := c.node(0), c.node(1)
	id := c.addServer(a, true, 0)

	m := c.move(id, b, nil)
	require.Equal(t, models.ServerMoveStatusSuccess, m.Status, m.Error)
	assert.Equal(t, b.id, c.nodeOf(id))
	assert.Contains(t, m.Warnings, "proxy offline")
	assert.True(t, b.get(t, id).running, "the server still starts")
}

func TestBusyServersAreNotMoved(t *testing.T) {
	old := Busy
	Busy = func(serverId string) string { return "the network screen is tearing the server down" }
	t.Cleanup(func() { Busy = old })

	c := newCluster(t, 2)
	a, b := c.node(0), c.node(1)
	id := c.addServer(a, true, 0)

	res, err := c.r.Check(context.Background(), id, b.id)
	require.NoError(t, err)
	assert.Contains(t, strings.Join(res.Problems, "\n"), "tearing the server down")

	_, err = c.r.StartMove(context.Background(), id, Request{NodeID: b.id}, nil)
	require.Error(t, err)
	assert.Equal(t, a.id, c.nodeOf(id))
}
