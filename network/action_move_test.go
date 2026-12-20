package network_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeMover stands in for the panel's move runner (servermove): a move switches the server's node at once.
type fakeMover struct {
	mu        sync.Mutex
	f         *fakeNet
	problems  []string
	fail      string
	moves     []fakeMove
	rollbacks []uint
	states    map[uint]*network.MoveState
}

type fakeMove struct {
	server string
	from   uint
	to     uint
	start  *bool
}

func newFakeMover(t *testing.T, f *fakeNet) *fakeMover {
	m := &fakeMover{f: f, states: map[uint]*network.MoveState{}}
	prev, prevPoll := network.ServerMover, network.MovePoll
	network.ServerMover = func(*network.Env) network.Mover { return m }
	network.MovePoll = 0
	t.Cleanup(func() { network.ServerMover, network.MovePoll = prev, prevPoll })
	return m
}

func (m *fakeMover) node(id uint) (*models.Node, error) {
	if id == 0 {
		return models.LocalNode, nil
	}
	var n models.Node
	if err := m.f.DB.First(&n, id).Error; err != nil {
		return nil, network.Invalid("unknown node %d", id)
	}
	return &n, nil
}

func (m *fakeMover) serverNode(id string) uint {
	s, err := m.f.Env.Servers.Get(context.Background(), id)
	if err != nil || s.RawNodeID == nil {
		return 0
	}
	return *s.RawNodeID
}

func (m *fakeMover) Check(ctx context.Context, serverID string, nodeID uint) (*network.MoveCheck, error) {
	n, err := m.node(nodeID)
	if err != nil {
		return nil, err
	}
	src, _ := m.node(m.serverNode(serverID))
	running, _ := m.f.Env.Servers.Running(ctx, serverID)
	m.mu.Lock()
	defer m.mu.Unlock()
	return &network.MoveCheck{Ready: len(m.problems) == 0, Problems: m.problems, Warnings: []string{"players are disconnected"},
		SourceName: src.Name, TargetName: n.Name, Target: n, Running: &running, Backups: 2, IP: "0.0.0.0", NewIP: "0.0.0.0"}, nil
}

func (m *fakeMover) setNode(serverID string, node uint) {
	s, _ := m.f.Env.Servers.Get(context.Background(), serverID)
	n := node
	s.RawNodeID = &n
}

func (m *fakeMover) Move(ctx context.Context, serverID string, nodeID uint, start *bool) (uint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := uint(len(m.moves) + len(m.rollbacks) + 1)
	m.moves = append(m.moves, fakeMove{server: serverID, from: m.serverNode(serverID), to: nodeID, start: start})
	if m.fail != "" {
		m.states[id] = &network.MoveState{ID: id, Status: models.ServerMoveStatusFailed, Step: "copy", Error: m.fail}
		return id, nil
	}
	m.setNode(serverID, nodeID)
	if start != nil && !*start {
		_ = m.f.Env.Servers.Power(ctx, serverID, "stop")
	}
	m.states[id] = &network.MoveState{ID: id, Status: models.ServerMoveStatusSuccess, Step: "done"}
	return id, nil
}

func (m *fakeMover) Rollback(_ context.Context, moveID uint) (uint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if int(moveID) > len(m.moves) {
		return 0, errors.New("no such move")
	}
	mv := m.moves[moveID-1]
	m.rollbacks = append(m.rollbacks, moveID)
	m.setNode(mv.server, mv.from)
	id := uint(len(m.moves) + len(m.rollbacks))
	m.states[id] = &network.MoveState{ID: id, Status: models.ServerMoveStatusSuccess, Step: "done"}
	return id, nil
}

func (m *fakeMover) State(id uint) (*network.MoveState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.states[id]
	if !ok {
		return nil, fmt.Errorf("move %d not found", id)
	}
	return st, nil
}

func moveReq(server string, node uint, mod func(r *network.MoveRequest)) json.RawMessage {
	r := network.MoveRequest{Server: server, NodeID: node}
	if mod != nil {
		mod(&r)
	}
	b, _ := json.Marshal(r)
	return b
}

func velocityEntry(t *testing.T, f *fakeNet, proxy, name string) string {
	data, ok := f.Files.Get(proxy, "velocity.toml")
	require.True(t, ok)
	cfg, err := network.ParseVelocityConfig([]byte(data))
	require.NoError(t, err)
	for _, s := range cfg.Servers {
		if s.Name == name {
			return s.Address
		}
	}
	return ""
}

func TestMovePlanReaddressesTheProxies(t *testing.T) {
	f := newFakeNet(t)
	newFakeMover(t, f)

	plan, err := network.PlanFor(context.Background(), f.Env.Env, "move", moveReq("lobby", 3, nil))
	require.NoError(t, err)
	assert.True(t, plan.Sequential, "the proxies change after the move")
	require.Len(t, plan.Steps, 3)

	mv := plan.Steps[0]
	assert.Equal(t, "lobby001", mv.ServerID)
	assert.Equal(t, "move lobby to node3", mv.Name)
	assert.Contains(t, mv.Changes[0].Summary, "2 backup(s)")
	assert.Contains(t, mv.Changes[2].Summary, "stays")
	assert.Contains(t, plan.Warnings, "players are disconnected")

	byProxy := map[string]network.PlanStep{}
	for _, s := range plan.Steps[1:] {
		byProxy[s.ServerID] = s
	}
	na := byProxy["proxyna1"]
	assert.False(t, na.Skip)
	assert.Equal(t, "re-address lobby on Proxy NA", na.Name)
	assert.Equal(t, "lobby: 127.0.0.1:25566 → 10.0.0.3:25566", na.Changes[0].Summary)
	assert.Equal(t, []string{"labsvelocity servers unregister lobby", "labsvelocity servers register lobby 10.0.0.3:25566"}, na.Commands)
	// the EU proxy is on node3 itself: 127.0.0.1 is right from there
	assert.True(t, byProxy["proxyeu1"].Skip)

	// keeping the addresses: only the move
	plan, err = network.PlanFor(context.Background(), f.Env.Env, "move", moveReq("lobby", 3, func(r *network.MoveRequest) { r.KeepAddresses = true }))
	require.NoError(t, err)
	require.Len(t, plan.Steps, 1)
}

func TestMoveJobMovesAndReaddressesThenRollsBack(t *testing.T) {
	f := newFakeNet(t)
	m := newFakeMover(t, f)

	v := runNetJob(t, f, "move", moveReq("lobby", 3, nil))
	require.Equal(t, network.StatusSuccess, v.Status, v.Steps)
	require.Len(t, m.moves, 1)
	assert.Equal(t, fakeMove{server: "lobby001", from: 0, to: 3}, m.moves[0])
	assert.Contains(t, v.Steps[0].Log, "move #1 to node3 started")
	assert.Equal(t, "10.0.0.3:25566", velocityEntry(t, f, "proxyna1", "lobby"))
	assert.Equal(t, "127.0.0.1:25566", velocityEntry(t, f, "proxyeu1", "lobby"))
	assert.Contains(t, f.Servers.Commands["proxyna1"], "labsvelocity servers register lobby 10.0.0.3:25566")

	// rolling the job back: the proxy points at the old node again and the server moves back
	_, err := network.NewRunner(f.Env.Env, nil).Rollback(context.Background(), v.ID, nil)
	require.NoError(t, err)
	assert.Equal(t, []uint{1}, m.rollbacks)
	assert.Equal(t, uint(0), m.serverNode("lobby001"))
	assert.Equal(t, "127.0.0.1:25566", velocityEntry(t, f, "proxyna1", "lobby"))
	assert.Contains(t, f.Servers.Commands["proxyna1"], "labsvelocity servers register lobby 127.0.0.1:25566")
}

func TestMoveJobStopsWhenTheMoveFails(t *testing.T) {
	f := newFakeNet(t)
	m := newFakeMover(t, f)
	m.fail = "the archive's SHA-256 differs"

	v := runNetJob(t, f, "move", moveReq("lobby", 3, nil))
	assert.Equal(t, network.StatusFailed, v.Status)
	assert.Contains(t, v.Steps[0].Message, "SHA-256")
	for _, s := range v.Steps[1:] {
		assert.NotEqual(t, network.StatusSuccess, s.Status, s.Name)
	}
	assert.Equal(t, "127.0.0.1:25566", velocityEntry(t, f, "proxyna1", "lobby"), "the proxies are left alone")
	assert.Empty(t, f.Servers.Commands["proxyna1"])
}

func TestMovingAProxyStartsItAfterItsListChanged(t *testing.T) {
	f := newFakeNet(t)
	m := newFakeMover(t, f)

	plan, err := network.PlanFor(context.Background(), f.Env.Env, "move", moveReq("proxyna1", 3, nil))
	require.NoError(t, err)
	require.Len(t, plan.Steps, 3)
	assert.Equal(t, "move Proxy NA to node3", plan.Steps[0].Name)
	assert.Equal(t, "re-address lobby on Proxy NA", plan.Steps[1].Name)
	assert.Equal(t, "proxyna1", plan.Steps[1].ServerID)
	// node3 reaches the local node over WireGuard
	assert.Equal(t, "lobby: 127.0.0.1:25566 → 10.66.66.1:25566", plan.Steps[1].Changes[0].Summary)
	assert.Empty(t, plan.Steps[1].Commands, "the moved proxy is stopped while its list changes")
	assert.Equal(t, "start Proxy NA on node3", plan.Steps[2].Name)

	v := runNetJob(t, f, "move", moveReq("proxyna1", 3, nil))
	require.Equal(t, network.StatusSuccess, v.Status, v.Steps)
	require.NotNil(t, m.moves[0].start)
	assert.False(t, *m.moves[0].start, "the move leaves the proxy stopped")
	assert.Equal(t, "10.66.66.1:25566", velocityEntry(t, f, "proxyna1", "lobby"))
	running, _ := f.Servers.Running(context.Background(), "proxyna1")
	assert.True(t, running)
	log := strings.Join(f.Servers.PowerLog, ",")
	assert.True(t, strings.HasSuffix(log, "proxyna1:start"), log)
}

func TestMovePlanRefusals(t *testing.T) {
	f := newFakeNet(t)
	_, err := network.PlanFor(context.Background(), f.Env.Env, "move", moveReq("lobby", 3, nil))
	assert.ErrorContains(t, err, "not available")

	m := newFakeMover(t, f)
	_, err = network.PlanFor(context.Background(), f.Env.Env, "move", moveReq("nope", 3, nil))
	assert.ErrorContains(t, err, "unknown server")
	_, err = network.PlanFor(context.Background(), f.Env.Env, "move", moveReq("", 3, nil))
	assert.ErrorContains(t, err, "pick the server")
	_, err = network.PlanFor(context.Background(), f.Env.Env, "move", moveReq("lobby", 3, func(r *network.MoveRequest) { r.RestartProxies = "later" }))
	assert.ErrorContains(t, err, "restartProxies")
	_, err = network.PlanFor(context.Background(), f.Env.Env, "move", moveReq("lobby", 99, nil))
	assert.ErrorContains(t, err, "unknown node")

	m.problems = []string{"node3 cannot be reached"}
	_, err = network.PlanFor(context.Background(), f.Env.Env, "move", moveReq("lobby", 3, nil))
	assert.ErrorContains(t, err, "lobby cannot be moved: node3 cannot be reached")
	var pe *pufferpanel.Error
	require.True(t, errors.As(err, &pe))
	assert.Equal(t, network.ErrInvalidRequest.Code, pe.Code)
}

func TestReaddressAfterMoveUpdatesFilesAndRuntime(t *testing.T) {
	f := newFakeNet(t)
	// an entry under another name than the server's proxy name: matched by the node and port it reaches
	toml, _ := f.Files.Get("proxyna1", "velocity.toml")
	f.Files.Put("proxyna1", "velocity.toml", strings.Replace(toml, "lobby = \"127.0.0.1:25566\"\n", "lobby = \"127.0.0.1:25566\"\nhub = \"127.0.0.1:25566\"\n", 1))

	// the panel switched lobby to node3 (what servermove did before calling the hook)
	m := newFakeMover(t, f)
	m.setNode("lobby001", 3)
	var log []string
	logf := func(format string, args ...any) { log = append(log, fmt.Sprintf(format, args...)) }
	require.NoError(t, network.ReaddressAfterMove(context.Background(), f.Env.Env, "lobby001", 0, logf))

	assert.Equal(t, "10.0.0.3:25566", velocityEntry(t, f, "proxyna1", "lobby"))
	assert.Equal(t, "10.0.0.3:25566", velocityEntry(t, f, "proxyna1", "hub"))
	assert.Equal(t, "127.0.0.1:25566", velocityEntry(t, f, "proxyeu1", "lobby"), "node3's proxy already reaches it on loopback")
	// live: BeaconLabsVelocity 1.9.0 re-registers at runtime
	assert.Contains(t, f.Servers.Commands["proxyna1"], "labsvelocity servers register lobby 10.0.0.3:25566")
	assert.Contains(t, f.Servers.Commands["proxyna1"], "labsvelocity servers register hub 10.0.0.3:25566")
	assert.Empty(t, f.Servers.Commands["proxyeu1"])
	assert.Contains(t, strings.Join(log, "\n"), "Proxy NA: lobby: 127.0.0.1:25566 -> 10.0.0.3:25566")

	// moving back (rollback): the addresses return, and running it twice changes nothing
	m.setNode("lobby001", 0)
	require.NoError(t, network.ReaddressAfterMove(context.Background(), f.Env.Env, "lobby001", 3, logf))
	assert.Equal(t, "127.0.0.1:25566", velocityEntry(t, f, "proxyna1", "lobby"))
	assert.Equal(t, "127.0.0.1:25566", velocityEntry(t, f, "proxyna1", "hub"))
	before := len(f.Servers.Commands["proxyna1"])
	require.NoError(t, network.ReaddressAfterMove(context.Background(), f.Env.Env, "lobby001", 3, logf))
	assert.Len(t, f.Servers.Commands["proxyna1"], before)
}

func TestReaddressAfterMovingAProxy(t *testing.T) {
	f := newFakeNet(t)
	m := newFakeMover(t, f)
	m.setNode("proxyna1", 3)
	f.Servers.SetRunning("proxyna1", false, 0)
	require.NoError(t, network.ReaddressAfterMove(context.Background(), f.Env.Env, "proxyna1", 0, func(string, ...any) {}))
	// node3 reaches the local node over WireGuard
	assert.Equal(t, "10.66.66.1:25566", velocityEntry(t, f, "proxyna1", "lobby"))
	assert.Empty(t, f.Servers.Commands["proxyna1"], "the moved proxy is not running yet")
}

func TestTemporaryServersMoveAndAreNotTornDownMeanwhile(t *testing.T) {
	f := newFakeNet(t)
	now := time.Now().UTC()
	f.Env.Env.Now = func() time.Time { return now }
	id := spunUp(t, f, func(r *network.SpinUpRequest) {
		r.Name = "temp-1"
		r.Temporary = &network.SpinUpTemporary{Minutes: 30}
	})
	require.Equal(t, "temp-1", id)
	serverID := "new00001"
	naBefore := velocityEntry(t, f, "proxyna1", "temp-1")
	require.NotEmpty(t, naBefore)

	runner := network.NewRunner(f.Env.Env, func() int { return 2 })
	ticker := network.NewTicker(runner, nil)
	release, ok := services.MarkServerMoving(serverID)
	require.True(t, ok)

	// expired while it moves: the ticker leaves it alone
	now = now.Add(31 * time.Minute)
	job, err := ticker.Tick(context.Background())
	require.NoError(t, err)
	assert.Zero(t, job)

	// a teardown started anyway refuses before it touches the proxies
	v := runNetJob(t, f, "teardown", teardownReq(true, serverID))
	assert.Equal(t, network.StatusFailed, v.Status)
	assert.Contains(t, v.Steps[0].Message, "moved")
	assert.Equal(t, naBefore, velocityEntry(t, f, "proxyna1", "temp-1"))
	assert.Empty(t, f.Servers.Deleted)

	// the move switched it to node3: the proxies follow (the hook runs while the server is still marked)
	m := newFakeMover(t, f)
	m.setNode(serverID, 3)
	require.NoError(t, network.ReaddressAfterMove(context.Background(), f.Env.Env, serverID, 0, func(string, ...any) {}))
	_, port := network.SplitAddress(naBefore)
	assert.Equal(t, fmt.Sprintf("10.0.0.3:%d", port), velocityEntry(t, f, "proxyna1", "temp-1"))
	assert.Equal(t, fmt.Sprintf("127.0.0.1:%d", port), velocityEntry(t, f, "proxyeu1", "temp-1"))
	release()

	// moved and still temporary: torn down on its new node by the next check
	job, err = ticker.Tick(context.Background())
	require.NoError(t, err)
	require.NotZero(t, job)
	runner.Wait()
	assert.Equal(t, []string{serverID}, f.Servers.Deleted)
}
