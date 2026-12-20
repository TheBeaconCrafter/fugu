package servermove

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/backup/jobs"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/servers"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

var testDB *gorm.DB

func TestMain(m *testing.M) {
	os.Exit(runTests(m))
}

func runTests(m *testing.M) int {
	dir, err := os.MkdirTemp("", "servermove-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	_ = config.PanelEnabled.Set(true, false)
	_ = config.DatabaseDialect.Set("sqlite3", false)
	_ = config.DatabaseUrl.Set("file:"+filepath.Join(dir, "moves.db"), false)
	testDB, err = database.GetConnection()
	if err != nil {
		panic(err)
	}
	defer database.Close()
	if err = database.Upgrade(testDB, false); err != nil {
		panic(err)
	}
	return m.Run()
}

// fakeServer is a server on a fake daemon.
type fakeServer struct {
	def     pufferpanel.Server
	running bool
	files   map[string]string
	sched   servers.SchedulerState
}

func (s *fakeServer) flags() Flags { return flagsOf(&s.def) }

// fakeNode is an in-memory Fugu daemon. Archives are the JSON of a server's files; like a real daemon, a
// server's archives stay when the server is deleted.
type fakeNode struct {
	mu       sync.Mutex
	id       uint
	name     string
	down     bool
	features []string
	servers  map[string]*fakeServer
	archives map[string]map[string][]byte
	counter  int
	// fail makes the named method fail (always); failOnce makes it fail the next time only.
	fail     map[string]error
	failOnce map[string]error
	// restoreFails makes the restore report a failure; corrupt stores other bytes than it received.
	restoreFails bool
	corrupt      bool
	// block, when set, holds CreateBackup until it is closed.
	block chan struct{}
	// stubborn servers ignore Stop (only Kill ends them).
	stubborn bool
	calls    []string
}

func newFakeNode(id uint, name string) *fakeNode {
	return &fakeNode{id: id, name: name, features: []string{FeatureFuguBackups, FeatureFuguMove, "docker"},
		servers: map[string]*fakeServer{}, archives: map[string]map[string][]byte{},
		fail: map[string]error{}, failOnce: map[string]error{}}
}

var errInjected = errors.New("injected failure")
var errDown = errors.New("connection refused")

// enter records a call and returns an injected failure, if any. Callers hold no lock.
func (f *fakeNode) enter(method string, args ...interface{}) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, strings.TrimSpace(method+" "+fmt.Sprint(args...)))
	if f.down {
		return errDown
	}
	if err, ok := f.failOnce[method]; ok {
		delete(f.failOnce, method)
		return err
	}
	return f.fail[method]
}

func (f *fakeNode) called(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == method || strings.HasPrefix(c, method+" ") {
			n++
		}
	}
	return n
}

func notFound() error { return &jobs.NodeError{Status: http.StatusNotFound} }

func (f *fakeNode) server(id string) (*fakeServer, error) {
	s := f.servers[id]
	if s == nil {
		return nil, notFound()
	}
	return s, nil
}

func (f *fakeNode) Features(context.Context) ([]string, error) {
	if err := f.enter("Features"); err != nil {
		return nil, err
	}
	return f.features, nil
}

func (f *fakeNode) Exists(_ context.Context, id string) (bool, error) {
	if err := f.enter("Exists", id); err != nil {
		return false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.servers[id] != nil, nil
}

func (f *fakeNode) Definition(_ context.Context, id string) (*pufferpanel.Server, error) {
	if err := f.enter("Definition", id); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	s, err := f.server(id)
	if err != nil {
		return nil, err
	}
	def := s.def
	def.Variables = copyVariables(s.def.Variables)
	return &def, nil
}

func (f *fakeNode) Create(_ context.Context, id string, def *pufferpanel.Server) error {
	if err := f.enter("Create", id); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.servers[id] != nil {
		return &jobs.NodeError{Status: http.StatusConflict}
	}
	d := *def
	d.Variables = copyVariables(def.Variables)
	f.servers[id] = &fakeServer{def: d, files: map[string]string{}, sched: servers.SchedulerState{Tasks: map[string]pufferpanel.Task{}}}
	return nil
}

func (f *fakeNode) Delete(_ context.Context, id string) error {
	if err := f.enter("Delete", id); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	s, err := f.server(id)
	if err != nil {
		return nil
	}
	if s.running {
		return &jobs.NodeError{Status: http.StatusNotAcceptable}
	}
	delete(f.servers, id)
	return nil
}

func (f *fakeNode) Running(_ context.Context, id string) (bool, error) {
	if err := f.enter("Running", id); err != nil {
		return false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	s, err := f.server(id)
	if err != nil {
		return false, err
	}
	return s.running, nil
}

func (f *fakeNode) Stop(_ context.Context, id string) error {
	if err := f.enter("Stop", id); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	s, err := f.server(id)
	if err != nil {
		return err
	}
	if !f.stubborn {
		s.running = false
	}
	return nil
}

func (f *fakeNode) Kill(_ context.Context, id string) error {
	if err := f.enter("Kill", id); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	s, err := f.server(id)
	if err != nil {
		return err
	}
	s.running = false
	return nil
}

func (f *fakeNode) Start(_ context.Context, id string) error {
	if err := f.enter("Start", id); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	s, err := f.server(id)
	if err != nil {
		return err
	}
	s.running = true
	return nil
}

func (f *fakeNode) SetFlags(_ context.Context, id string, fl Flags) error {
	if err := f.enter("SetFlags", id, fl); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	s, err := f.server(id)
	if err != nil {
		return err
	}
	s.def.Execution.AutoStart = fl.AutoStart
	s.def.Execution.AutoRestartFromCrash = fl.AutoRestartOnCrash
	s.def.Execution.AutoRestartFromGraceful = fl.AutoRestartOnGraceful
	return nil
}

func (f *fakeNode) Scheduler(_ context.Context, id string) (servers.SchedulerState, error) {
	if err := f.enter("Scheduler", id); err != nil {
		return servers.SchedulerState{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	s, err := f.server(id)
	if err != nil {
		return servers.SchedulerState{}, err
	}
	return copySched(s.sched), nil
}

func (f *fakeNode) SetScheduler(_ context.Context, id string, st servers.SchedulerState) error {
	if err := f.enter("SetScheduler", id, len(st.Tasks)); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	s, err := f.server(id)
	if err != nil {
		return err
	}
	s.sched = copySched(st)
	return nil
}

func copySched(st servers.SchedulerState) servers.SchedulerState {
	out := st
	out.Tasks = map[string]pufferpanel.Task{}
	for k, v := range st.Tasks {
		out.Tasks[k] = v
	}
	return out
}

func (f *fakeNode) store(id string) map[string][]byte {
	m := f.archives[id]
	if m == nil {
		m = map[string][]byte{}
		f.archives[id] = m
	}
	return m
}

func (f *fakeNode) CreateBackup(_ context.Context, id string) (string, error) {
	if err := f.enter("CreateBackup", id); err != nil {
		return "", err
	}
	f.mu.Lock()
	block := f.block
	f.mu.Unlock()
	if block != nil {
		<-block
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	s, err := f.server(id)
	if err != nil {
		return "", err
	}
	if s.running {
		return "", pufferpanel.ErrBackupServerRunning
	}
	data, _ := json.Marshal(s.files)
	f.counter++
	name := fmt.Sprintf("backup-%s-%d.tar.gz", f.name, f.counter)
	f.store(id)[name] = data
	return name, nil
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func (f *fakeNode) BackupState(_ context.Context, id, op, fileName string) (jobs.ArchiveState, error) {
	if err := f.enter("BackupState", op, fileName); err != nil {
		return jobs.ArchiveState{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.servers[id] == nil {
		return jobs.ArchiveState{}, notFound()
	}
	data, ok := f.archives[id][fileName]
	if !ok {
		return jobs.ArchiveState{State: servers.BackupStateMissing}, nil
	}
	if op == servers.BackupOpRestore && f.restoreFails {
		return jobs.ArchiveState{State: servers.BackupStateFailed, Error: "disk full"}, nil
	}
	return jobs.ArchiveState{State: servers.BackupStateDone, Size: int64(len(data)), Sha256: sum(data)}, nil
}

func (f *fakeNode) OpenBackup(_ context.Context, id, fileName string) (io.ReadCloser, int64, error) {
	if err := f.enter("OpenBackup", fileName); err != nil {
		return nil, 0, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	data, ok := f.archives[id][fileName]
	if !ok || f.servers[id] == nil {
		return nil, 0, notFound()
	}
	return io.NopCloser(bytes.NewReader(append([]byte{}, data...))), int64(len(data)), nil
}

func (f *fakeNode) UploadBackup(_ context.Context, id, fileName string, r io.Reader, _ int64) (Upload, error) {
	if err := f.enter("UploadBackup", fileName); err != nil {
		return Upload{}, err
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return Upload{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.servers[id] == nil {
		return Upload{}, notFound()
	}
	if _, ok := f.archives[id][fileName]; ok {
		return Upload{}, pufferpanel.ErrFileExists
	}
	stored := data
	if f.corrupt {
		stored = append(append([]byte{}, data...), 'x')
	}
	f.store(id)[fileName] = stored
	return Upload{Size: int64(len(data)), Sha256: sum(stored)}, nil
}

func (f *fakeNode) DeleteBackup(_ context.Context, id, fileName string) error {
	if err := f.enter("DeleteBackup", fileName); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.servers[id] == nil {
		return notFound()
	}
	delete(f.archives[id], fileName)
	return nil
}

func (f *fakeNode) Restore(_ context.Context, id, fileName string) error {
	if err := f.enter("Restore", fileName); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	s, err := f.server(id)
	if err != nil {
		return err
	}
	data, ok := f.archives[id][fileName]
	if !ok {
		return notFound()
	}
	if f.restoreFails {
		return nil
	}
	files := map[string]string{}
	if err := json.Unmarshal(data, &files); err != nil {
		return err
	}
	s.files = files
	return nil
}

// helpers for assertions

func (f *fakeNode) has(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.servers[id] != nil
}

func (f *fakeNode) get(t *testing.T, id string) *fakeServer {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.servers[id]
	require.NotNil(t, s, "%s has no server %s", f.name, id)
	return s
}

func (f *fakeNode) archiveNames(id string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for k := range f.archives[id] {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (f *fakeNode) setDown(down bool) {
	f.mu.Lock()
	f.down = down
	f.mu.Unlock()
}

// cluster is the panel database plus fake daemons for one test.
type cluster struct {
	t      *testing.T
	r      *Runner
	nodes  map[uint]*fakeNode
	models map[uint]*models.Node
	locked map[string]bool
	mu     sync.Mutex
}

var nodeSeq uint = 100

// newCluster creates n nodes (rows in the panel database) with fake daemons.
func newCluster(t *testing.T, n int) *cluster {
	t.Helper()
	c := &cluster{t: t, nodes: map[uint]*fakeNode{}, models: map[uint]*models.Node{}, locked: map[string]bool{}}
	for i := 0; i < n; i++ {
		nodeSeq++
		name := fmt.Sprintf("node%d", nodeSeq)
		node := &models.Node{Name: name, PublicHost: fmt.Sprintf("%s.example.com", name), PrivateHost: fmt.Sprintf("10.0.0.%d", nodeSeq%250+1),
			PublicPort: 8080, PrivatePort: 8080, SFTPPort: 5657, Secret: "secret"}
		require.NoError(t, testDB.Create(node).Error)
		c.models[node.ID] = node
		c.nodes[node.ID] = newFakeNode(node.ID, name)
	}
	r := New(testDB)
	r.NodeFor = func(node *models.Node) Node {
		f := c.nodes[node.ID]
		if f == nil {
			t.Fatalf("no fake daemon for node %d", node.ID)
		}
		return f
	}
	r.Nodes = func() ([]*models.Node, error) {
		var out []*models.Node
		for _, n := range c.models {
			out = append(out, n)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
		return out, nil
	}
	r.PollInterval = time.Millisecond
	r.ArchiveTimeout = 10 * time.Second
	r.UndoTimeout = 10 * time.Second
	r.ReconcileInterval = 0
	r.RecoverWait = time.Second
	r.StopTimeout = 50 * time.Millisecond
	r.RecoverRetry = time.Millisecond
	r.LockBackups = func(serverId string) (func(), bool) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.locked[serverId] {
			return func() {}, false
		}
		c.locked[serverId] = true
		return func() {
			c.mu.Lock()
			delete(c.locked, serverId)
			c.mu.Unlock()
		}, true
	}
	c.r = r
	t.Cleanup(func() { r.Stop() })
	return c
}

// node returns the fake daemon of the i-th node (0-based, in creation order).
func (c *cluster) node(i int) *fakeNode {
	var ids []uint
	for id := range c.nodes {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(a, b int) bool { return ids[a] < ids[b] })
	return c.nodes[ids[i]]
}

var serverSeq int

// addServer creates a server on a node: panel row and daemon copy with files, flags, tasks and backups.
func (c *cluster) addServer(on *fakeNode, running bool, backups int) string {
	c.t.Helper()
	serverSeq++
	id := fmt.Sprintf("mv%06d", serverSeq)
	node := c.models[on.id]
	s := &models.Server{Identifier: id, Name: "Server " + id, NodeID: node.ID, Node: *node, IP: node.PublicHost,
		Port: uint16(25000 + serverSeq), Type: "minecraft-java"}
	require.NoError(c.t, testDB.Create(s).Error)
	def := pufferpanel.Server{Identifier: id, Display: "Server " + id,
		Variables: map[string]pufferpanel.Variable{
			"ip":   {Value: node.PublicHost},
			"port": {Value: s.Port},
		},
		Execution: pufferpanel.Execution{AutoStart: true, AutoRestartFromCrash: true, AutoRestartFromGraceful: false},
	}
	on.mu.Lock()
	on.servers[id] = &fakeServer{def: def, running: running,
		files: map[string]string{"world/level.dat": "level of " + id, "server.properties": "motd=" + id},
		sched: servers.SchedulerState{Timezone: "Europe/Berlin", ConcurrentLimit: 2, LimitMode: "wait",
			Tasks: map[string]pufferpanel.Task{"restart": {Name: "Nightly restart", CronSchedule: "0 4 * * *"}}},
	}
	on.mu.Unlock()
	for i := 0; i < backups; i++ {
		name := fmt.Sprintf("old-%s-%d.tar.gz", id, i)
		data, _ := json.Marshal(map[string]string{"world/level.dat": fmt.Sprintf("backup %d", i)})
		on.mu.Lock()
		on.store(id)[name] = data
		on.mu.Unlock()
		require.NoError(c.t, testDB.Create(&models.Backup{Name: fmt.Sprintf("Backup %d", i), FileName: name, ServerID: id}).Error)
	}
	return id
}

// nodeOf returns the node the panel has the server on.
func (c *cluster) nodeOf(id string) uint {
	c.t.Helper()
	var s models.Server
	require.NoError(c.t, testDB.Where("identifier = ?", id).First(&s).Error)
	if s.RawNodeID == nil {
		return 0
	}
	return *s.RawNodeID
}

func (c *cluster) serverRow(id string) models.Server {
	c.t.Helper()
	var s models.Server
	require.NoError(c.t, testDB.Where("identifier = ?", id).First(&s).Error)
	return s
}

// wait waits for a move to finish and returns it.
func (c *cluster) wait(id uint) *models.ServerMove {
	c.t.Helper()
	c.r.Wait()
	m, err := c.r.moves().Get(id)
	require.NoError(c.t, err)
	return m
}

func (c *cluster) move(id string, to *fakeNode, start *bool) *models.ServerMove {
	c.t.Helper()
	m, err := c.r.StartMove(context.Background(), id, Request{NodeID: to.id, Start: start}, nil)
	require.NoError(c.t, err)
	return c.wait(m.ID)
}

func boolPtr(b bool) *bool { return &b }

func decodeProgress(t *testing.T, m *models.ServerMove) progress {
	t.Helper()
	var p progress
	if m.Progress != "" {
		require.NoError(t, json.Unmarshal([]byte(m.Progress), &p))
	}
	return p
}
