package automations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var testEpoch = time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)

// fakeClock advances instantly: every Sleep moves the clock forward by its duration.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: testEpoch}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
	return nil
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

type call struct {
	At     time.Duration
	Server string
	Kind   string
	Arg    string
}

type fakeServer struct {
	running    bool
	installing bool
	stopAt     time.Time
	players    int
	queryable  bool
	stuck      bool
}

// fakeController simulates servers on the fake clock.
type fakeController struct {
	mu    sync.Mutex
	clock *fakeClock

	servers map[string]*fakeServer
	calls   []call
	// stopDelay is how long a server takes to go offline after a stop.
	stopDelay time.Duration
	// fail makes SendCommand fail for "server|command".
	fail map[string]error

	// block, when set, makes SendCommand wait until it is closed or the context ends; entered gets a value first.
	block   chan struct{}
	entered chan string

	realDelay     time.Duration
	concurrent    int
	maxConcurrent int
}

func newFakeController(clock *fakeClock) *fakeController {
	return &fakeController{clock: clock, servers: map[string]*fakeServer{}, fail: map[string]error{}, entered: make(chan string, 100)}
}

func (f *fakeController) server(id string) *fakeServer {
	s, ok := f.servers[id]
	if !ok {
		s = &fakeServer{}
		f.servers[id] = s
	}
	if !s.stopAt.IsZero() && !f.clock.Now().Before(s.stopAt) {
		s.running = false
		s.stopAt = time.Time{}
	}
	return s
}

func (f *fakeController) set(id string, mod func(s *fakeServer)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	mod(f.server(id))
}

func (f *fakeController) record(server, kind, arg string) {
	f.calls = append(f.calls, call{At: f.clock.Now().Sub(testEpoch), Server: server, Kind: kind, Arg: arg})
}

func (f *fakeController) Calls() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]call{}, f.calls...)
}

func (f *fakeController) callsOf(kind string) []call {
	var res []call
	for _, c := range f.Calls() {
		if c.Kind == kind {
			res = append(res, c)
		}
	}
	return res
}

func (f *fakeController) SendCommand(ctx context.Context, t *Target, command string) error {
	f.mu.Lock()
	f.record(t.ID, "command", command)
	err := f.fail[t.ID+"|"+command]
	block := f.block
	f.concurrent++
	if f.concurrent > f.maxConcurrent {
		f.maxConcurrent = f.concurrent
	}
	delay := f.realDelay
	f.mu.Unlock()

	defer func() {
		f.mu.Lock()
		f.concurrent--
		f.mu.Unlock()
	}()

	if delay > 0 {
		time.Sleep(delay)
	}
	if block != nil {
		f.entered <- t.ID
		select {
		case <-block:
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
	return err
}

func (f *fakeController) Power(_ context.Context, t *Target, action string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record(t.ID, "power", action)
	s := f.server(t.ID)
	switch action {
	case "start", "restart":
		s.running = true
	case "stop":
		if s.stuck {
			return nil
		}
		if f.stopDelay == 0 {
			s.running = false
		} else {
			s.stopAt = f.clock.Now().Add(f.stopDelay)
		}
	case "kill":
		s.running = false
	}
	return nil
}

func (f *fakeController) Status(_ context.Context, t *Target) (ServerStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.server(t.ID)
	return ServerStatus{Running: s.running, Installing: s.installing}, nil
}

func (f *fakeController) Query(_ context.Context, t *Target) (QueryResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.server(t.ID)
	if !s.queryable || !s.running {
		return QueryResult{}, nil
	}
	return QueryResult{Available: true, Players: s.players, MaxPlayers: 20}, nil
}

type fakeBackups struct {
	mu    sync.Mutex
	names []string
	err   error
}

func (b *fakeBackups) CreateBackup(_ context.Context, t *Target, name string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err != nil {
		return "", b.err
	}
	b.names = append(b.names, t.ID+":"+name)
	return "backup-" + t.ID, nil
}

// fakePerms allows everything except what is denied.
type fakePerms struct {
	mu   sync.Mutex
	deny map[string]bool
}

func newFakePerms() *fakePerms {
	return &fakePerms{deny: map[string]bool{}}
}

func (p *fakePerms) Deny(user uint, server string, scope *scopes.Scope) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.deny[fmt.Sprintf("%d|%s|%s", user, server, scope.Value)] = true
}

func (p *fakePerms) HasServerScope(user uint, server string, scope *scopes.Scope) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.deny[fmt.Sprintf("%d|%s|%s", user, server, scope.Value)], nil
}

func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "automations.db")+"?_busy_timeout=5000"), &gorm.Config{
		Logger:                                   logger.Default.LogMode(logger.Silent),
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err = db.AutoMigrate(&models.Node{}, &models.Server{}, &models.User{}, &models.Permissions{}, &models.Backup{}); err != nil {
		t.Fatal(err)
	}
	if err = addAutomationTablesForTest(db); err != nil {
		t.Fatal(err)
	}
	return db
}

// addAutomationTablesForTest mirrors the "fugu-automations-..." migration.
func addAutomationTablesForTest(db *gorm.DB) error {
	return db.Migrator().AutoMigrate(&models.Automation{}, &models.AutomationRun{}, &models.AutomationRunStep{})
}

type testEnv struct {
	t       *testing.T
	db      *gorm.DB
	clock   *fakeClock
	ctrl    *fakeController
	perms   *fakePerms
	backups *fakeBackups
	engine  *Engine
}

func newTestEnv(t *testing.T, mod ...func(o *Options)) *testEnv {
	t.Helper()
	env := &testEnv{t: t, db: newTestDB(t), clock: newFakeClock(), perms: newFakePerms(), backups: &fakeBackups{}}
	env.ctrl = newFakeController(env.clock)
	o := Options{
		DB:                env.db,
		Controller:        env.ctrl,
		Backups:           env.backups,
		Permissions:       env.perms,
		Clock:             env.clock,
		MaxConcurrentRuns: 4,
	}
	for _, m := range mod {
		m(&o)
	}
	env.engine = NewEngine(o)
	t.Cleanup(env.engine.Stop)
	return env
}

func (env *testEnv) addServer(id, name, typ string, node uint) {
	env.t.Helper()
	s := &models.Server{Identifier: id, Name: name, Type: typ, IP: "0.0.0.0", Port: 25565, NodeID: node}
	if err := env.db.Create(s).Error; err != nil {
		env.t.Fatal(err)
	}
}

func step(typ string, p interface{}, mods ...func(s *models.AutomationStep)) models.AutomationStep {
	data, err := json.Marshal(p)
	if err != nil {
		panic(err)
	}
	s := models.AutomationStep{Type: typ, Params: data}
	for _, m := range mods {
		m(&s)
	}
	return s
}

func onError(policy string) func(s *models.AutomationStep) {
	return func(s *models.AutomationStep) { s.OnError = policy }
}

func withTimeout(d string) func(s *models.AutomationStep) {
	return func(s *models.AutomationStep) { s.Timeout = d }
}

func (env *testEnv) create(a *models.Automation) *models.Automation {
	env.t.Helper()
	if a.OwnerID == 0 {
		a.OwnerID = 1
	}
	if err := Validate(a); err != nil {
		env.t.Fatalf("invalid automation: %s", err)
	}
	if err := env.db.Create(a).Error; err != nil {
		env.t.Fatal(err)
	}
	return a
}

// run triggers an automation and waits for it to finish.
func (env *testEnv) run(a *models.Automation, req RunRequest) *models.AutomationRunDetailView {
	env.t.Helper()
	run, err := env.engine.Trigger(a, req)
	if err != nil {
		env.t.Fatalf("trigger: %s", err)
	}
	return env.wait(run.ID)
}

func (env *testEnv) wait(runId string) *models.AutomationRunDetailView {
	env.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := env.engine.Wait(ctx, runId); err != nil {
		env.t.Fatalf("run %s did not finish: %s", runId, err)
	}
	return env.detail(runId)
}

func (env *testEnv) detail(runId string) *models.AutomationRunDetailView {
	env.t.Helper()
	run := &models.AutomationRun{}
	if err := env.db.First(run, "id = ?", runId).Error; err != nil {
		env.t.Fatal(err)
	}
	var steps []*models.AutomationRunStep
	if err := env.db.Where("run_id = ?", runId).Order("id").Find(&steps).Error; err != nil {
		env.t.Fatal(err)
	}
	return models.FromAutomationRunDetail(run, steps)
}

func stepStatuses(t *models.AutomationRunTargetView) []string {
	res := make([]string, len(t.Steps))
	for i, s := range t.Steps {
		res[i] = s.Status
	}
	return res
}

func waitEntered(t *testing.T, ch chan string) string {
	t.Helper()
	select {
	case id := <-ch:
		return id
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for a blocked command")
		return ""
	}
}

var errFake = errors.New("fake failure")
