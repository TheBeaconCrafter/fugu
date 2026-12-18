package jobs

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/backup"
	"github.com/pufferpanel/pufferpanel/v3/backup/target"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/servers"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"golang.org/x/net/webdav"
	"gorm.io/gorm"
)

var testDB *gorm.DB

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	dir, err := os.MkdirTemp("", "backup-jobs-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	_ = config.PanelEnabled.Set(true, false)
	_ = config.DatabaseDialect.Set("sqlite3", false)
	_ = config.DatabaseUrl.Set("file:"+filepath.Join(dir, "jobs.db"), false)
	_ = config.PanelBackupsFolder.Set(filepath.Join(dir, "panel-backups"), false)
	_ = config.BackupSecretKey.Set(strings.Repeat("ab", 32), false)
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

// fakeNode is an in-memory daemon.
type fakeNode struct {
	mu          sync.Mutex
	fugu        bool
	running     bool
	archives    map[string][]byte
	pending     map[string]int // polls until a backup/restore is done
	calls       []string
	block       chan struct{} // CreateBackup waits on it when set
	failRestore bool
}

func newFakeNode(fugu bool) *fakeNode {
	return &fakeNode{fugu: fugu, archives: map[string][]byte{}, pending: map[string]int{}}
}

func (f *fakeNode) record(format string, args ...interface{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf(format, args...))
}

func (f *fakeNode) called(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func (f *fakeNode) FuguBackups(context.Context) bool { return f.fugu }

func (f *fakeNode) Status(context.Context, string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running, nil
}

func (f *fakeNode) SendCommand(_ context.Context, _ string, cmd string) error {
	f.record("command %s", cmd)
	return nil
}

func (f *fakeNode) Stop(context.Context, string) error {
	f.record("stop")
	f.mu.Lock()
	f.running = false
	f.mu.Unlock()
	return nil
}

func (f *fakeNode) Start(context.Context, string) error {
	f.record("start")
	f.mu.Lock()
	f.running = true
	f.mu.Unlock()
	return nil
}

func tarGz(content string) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "srv/world.dat", Mode: 0644, Size: int64(len(content))})
	_, _ = tw.Write([]byte(content))
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

var archiveCounter int

func (f *fakeNode) CreateBackup(_ context.Context, _ string, format string, live bool) (string, error) {
	if f.block != nil {
		<-f.block
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.running && !(live && f.fugu) {
		return "", pufferpanel.ErrBackupServerRunning
	}
	if format == "" || !f.fugu {
		format = "tar.gz"
	}
	archiveCounter++
	name := fmt.Sprintf("%08d-0000-4000-8000-000000000000.%s", archiveCounter, format)
	f.archives[name] = tarGz(fmt.Sprintf("world data %d", archiveCounter))
	f.pending["backup/"+name] = 1
	f.calls = append(f.calls, fmt.Sprintf("create format=%s live=%v", format, live))
	return name, nil
}

func (f *fakeNode) BackupState(_ context.Context, _ string, op, fileName string) (ArchiveState, error) {
	if !f.fugu {
		return ArchiveState{}, &NodeError{Status: http.StatusNotFound}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if n := f.pending[op+"/"+fileName]; n > 0 {
		f.pending[op+"/"+fileName] = n - 1
		return ArchiveState{State: servers.BackupStateRunning}, nil
	}
	if op == servers.BackupOpRestore {
		if f.failRestore {
			return ArchiveState{State: servers.BackupStateFailed, Error: "broken archive"}, nil
		}
		return ArchiveState{State: servers.BackupStateDone}, nil
	}
	data, ok := f.archives[fileName]
	if !ok {
		return ArchiveState{State: servers.BackupStateMissing}, nil
	}
	sum := sha256.Sum256(data)
	return ArchiveState{State: servers.BackupStateDone, Size: int64(len(data)), Sha256: hex.EncodeToString(sum[:])}, nil
}

func (f *fakeNode) OpenBackup(_ context.Context, _ string, fileName string) (io.ReadCloser, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	data, ok := f.archives[fileName]
	if !ok {
		return nil, 0, &NodeError{Status: http.StatusNotFound}
	}
	return io.NopCloser(bytes.NewReader(data)), int64(len(data)), nil
}

func (f *fakeNode) DeleteBackup(_ context.Context, _ string, fileName string) error {
	f.record("delete %s", fileName)
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.archives, fileName)
	return nil
}

func (f *fakeNode) UploadBackup(_ context.Context, _ string, fileName string, r io.Reader, _ int64) error {
	if !f.fugu {
		return &NodeError{Status: http.StatusNotFound}
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	f.record("upload %s", fileName)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.archives[fileName] = data
	return nil
}

func (f *fakeNode) Restore(_ context.Context, _ string, fileName string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.running {
		return pufferpanel.ErrServerRunning
	}
	if _, ok := f.archives[fileName]; !ok {
		return &NodeError{Status: http.StatusInternalServerError}
	}
	f.pending["restore/"+fileName] = 1
	f.calls = append(f.calls, "restore "+fileName)
	return nil
}

func newRunner(t *testing.T, node *fakeNode) *Runner {
	t.Helper()
	r := New(testDB)
	r.NodeClient = func(*models.Node) NodeClient { return node }
	r.PollInterval = time.Millisecond
	r.ArchiveTimeout = 10 * time.Second
	r.StableChecks = 2
	r.Upload = target.UploadOptions{Attempts: 2, Backoff: time.Millisecond}
	t.Cleanup(r.Stop)
	return r
}

var serverCounter int

func createServer(t *testing.T) string {
	t.Helper()
	serverCounter++
	id := fmt.Sprintf("jobsrv%02d", serverCounter)
	if err := testDB.Create(&models.Server{Name: id, Identifier: id, Type: "test"}).Error; err != nil {
		t.Fatal(err)
	}
	return id
}

func newWebDAVTarget(t *testing.T) *models.BackupTarget {
	t.Helper()
	dir := t.TempDir()
	h := &webdav.Handler{Prefix: "/dav", FileSystem: webdav.Dir(dir), LockSystem: webdav.NewMemLS()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "fugu" || p != "pw" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	ts := &services.BackupTargets{DB: testDB}
	tm := &models.BackupTarget{}
	pw := "pw"
	cfg, _ := json.Marshal(map[string]interface{}{"url": srv.URL + "/dav", "username": "fugu", "basePath": "fugu"})
	if err := ts.Apply(tm, &models.BackupTargetRequest{Name: "dav-" + t.Name(), Type: target.TypeWebDAV, Config: cfg, Password: &pw}); err != nil {
		t.Fatal(err)
	}
	if err := ts.Save(tm); err != nil {
		t.Fatal(err)
	}
	return tm
}

func savePolicy(t *testing.T, p *models.BackupPolicy) {
	t.Helper()
	if err := services.ValidateBackupPolicy(p); err != nil {
		t.Fatal(err)
	}
	if err := (&services.BackupPolicies{DB: testDB}).Save(p); err != nil {
		t.Fatal(err)
	}
}

func getJob(t *testing.T, id uint) *models.BackupJob {
	t.Helper()
	j, err := (&services.BackupJobs{DB: testDB}).Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func runBackup(t *testing.T, r *Runner, serverId string) *models.BackupJob {
	t.Helper()
	job, err := r.TriggerServerBackup(serverId, models.BackupJobTriggerManual, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Wait()
	return getJob(t, job.ID)
}

func TestServerBackupToWebDAVWithRetention(t *testing.T) {
	node := newFakeNode(true)
	r := newRunner(t, node)
	srv := createServer(t)
	tm := newWebDAVTarget(t)
	savePolicy(t, &models.BackupPolicy{Scope: models.BackupPolicyScopeServer, ServerID: srv, TargetID: &tm.ID, KeepLast: 2, Format: "tar.zst", KeepLocal: false})

	var jobs []*models.BackupJob
	for i := 0; i < 3; i++ {
		j := runBackup(t, r, srv)
		if j.Status != models.BackupJobStatusSuccess {
			t.Fatalf("job %d failed: %s", i, j.Error)
		}
		if j.RemoteKey == "" || !j.Verified || j.Size == 0 || len(j.Sha256) != 64 || j.TargetName != tm.Name || j.TargetType != target.TypeWebDAV {
			t.Fatalf("unexpected job %+v", j)
		}
		if !strings.HasSuffix(j.RemoteKey, ".tar.zst") || !strings.HasPrefix(j.RemoteKey, "servers/"+srv+"/") {
			t.Fatalf("unexpected remote key %s", j.RemoteKey)
		}
		if j.LocalBackupID != nil {
			t.Fatal("local copy should have been removed (keepLocal=false)")
		}
		jobs = append(jobs, j)
		// distinct archive timestamps
		time.Sleep(1100 * time.Millisecond)
	}
	if node.called("create format=tar.zst live=false") != 3 {
		t.Fatalf("unexpected calls %v", node.calls)
	}
	if len(node.archives) != 0 {
		t.Fatalf("archives left on the node: %d", len(node.archives))
	}
	var backups int64
	testDB.Model(&models.Backup{}).Where("server_id = ?", srv).Count(&backups)
	if backups != 0 {
		t.Fatalf("expected no upstream backup rows, got %d", backups)
	}

	first := getJob(t, jobs[0].ID)
	if !first.Pruned {
		t.Fatal("oldest remote archive should be pruned")
	}
	if getJob(t, jobs[2].ID).Pruned || getJob(t, jobs[1].ID).Pruned {
		t.Fatal("newest archives must be kept")
	}
	ts := &services.BackupTargets{DB: testDB}
	impl, _ := ts.Open(tm)
	objs, err := impl.List(context.Background(), "servers/"+srv)
	if err != nil || len(objs) != 2 {
		t.Fatalf("expected 2 archives on the target, got %d (%v)", len(objs), err)
	}
	if models.FromBackupJob(first).Restorable {
		t.Fatal("pruned job must not be restorable")
	}
}

func TestServerBackupRunningServer(t *testing.T) {
	t.Run("upstream node refuses without stop", func(t *testing.T) {
		node := newFakeNode(false)
		node.running = true
		r := newRunner(t, node)
		srv := createServer(t)
		savePolicy(t, &models.BackupPolicy{Scope: models.BackupPolicyScopeServer, ServerID: srv, KeepLocal: true})
		j := runBackup(t, r, srv)
		if j.Status != models.BackupJobStatusFailed || !strings.Contains(j.Error, "stop server") {
			t.Fatalf("expected failure, got %s %q", j.Status, j.Error)
		}
		if j.FinishedAt == nil {
			t.Fatal("finishedAt not set")
		}
	})

	t.Run("upstream node with stop and target", func(t *testing.T) {
		node := newFakeNode(false)
		node.running = true
		r := newRunner(t, node)
		srv := createServer(t)
		tm := newWebDAVTarget(t)
		savePolicy(t, &models.BackupPolicy{Scope: models.BackupPolicyScopeServer, ServerID: srv, TargetID: &tm.ID, StopServer: true, PreCommand: "say backup", Format: "zip", KeepLocal: false})
		j := runBackup(t, r, srv)
		if j.Status != models.BackupJobStatusSuccess {
			t.Fatalf("job failed: %s", j.Error)
		}
		if node.called("command say backup") != 1 || node.called("stop") != 1 || node.called("start") != 1 {
			t.Fatalf("unexpected calls %v", node.calls)
		}
		if !node.running {
			t.Fatal("server should run again")
		}
		if node.called("create format=tar.gz live=false") != 1 {
			t.Fatalf("upstream node must get no format: %v", node.calls)
		}
		warnings := strings.Join(models.FromBackupJob(j).Warnings, "|")
		for _, want := range []string{"zip format", "archive size", "kept on the node"} {
			if !strings.Contains(warnings, want) {
				t.Errorf("missing warning %q in %q", want, warnings)
			}
		}
		if j.LocalBackupID == nil {
			t.Fatal("upstream node must keep the local archive")
		}
	})

	t.Run("fugu node backs up live with commands", func(t *testing.T) {
		node := newFakeNode(true)
		node.running = true
		r := newRunner(t, node)
		srv := createServer(t)
		savePolicy(t, &models.BackupPolicy{Scope: models.BackupPolicyScopeServer, ServerID: srv, PreCommand: "save-off", PostCommand: "save-on", KeepLocal: true})
		j := runBackup(t, r, srv)
		if j.Status != models.BackupJobStatusSuccess {
			t.Fatalf("job failed: %s", j.Error)
		}
		if node.called("create format=tar.gz live=true") != 1 || node.called("command save-off") != 1 || node.called("command save-on") != 1 || node.called("stop") != 0 {
			t.Fatalf("unexpected calls %v", node.calls)
		}
		if j.LocalBackupID == nil || j.RemoteKey != "" || !j.Verified {
			t.Fatalf("unexpected job %+v", j)
		}
	})
}

func TestManualBackupRecordsWhoStartedIt(t *testing.T) {
	node := newFakeNode(true)
	r := newRunner(t, node)
	srv := createServer(t)
	savePolicy(t, &models.BackupPolicy{Scope: models.BackupPolicyScopeServer, ServerID: srv, KeepLocal: true})

	uid := uint(42)
	job, err := r.TriggerServerBackup(srv, models.BackupJobTriggerManual, &uid)
	if err != nil {
		t.Fatal(err)
	}
	r.Wait()
	j := getJob(t, job.ID)
	if j.Status != models.BackupJobStatusSuccess || j.LocalBackupID == nil {
		t.Fatalf("unexpected job %+v", j)
	}
	owned, err := (&services.ServerLimits{DB: testDB}).OwnedBackups(srv, uid)
	if err != nil {
		t.Fatal(err)
	}
	if len(owned) != 1 || owned[0].ID != *j.LocalBackupID {
		t.Fatalf("the backup should count for user %d: %+v", uid, owned)
	}

	// a backup nobody started (schedule, upstream panel) counts for no one
	other := runBackup(t, r, srv)
	if other.Status != models.BackupJobStatusSuccess {
		t.Fatalf("job failed: %s", other.Error)
	}
	var n int64
	testDB.Model(&models.BackupOwner{}).Where("backup_id = ?", *other.LocalBackupID).Count(&n)
	if n != 0 {
		t.Fatal("an unowned backup got an owner")
	}
}

func TestLocalRetention(t *testing.T) {
	node := newFakeNode(true)
	r := newRunner(t, node)
	srv := createServer(t)
	// a backup made through the upstream API is never touched by retention
	manual := &models.Backup{Name: "manual", FileName: "manual.tar.gz", ServerID: srv}
	if err := testDB.Create(manual).Error; err != nil {
		t.Fatal(err)
	}
	savePolicy(t, &models.BackupPolicy{Scope: models.BackupPolicyScopeServer, ServerID: srv, KeepLast: 1, KeepLocal: true})

	j1 := runBackup(t, r, srv)
	time.Sleep(10 * time.Millisecond)
	j2 := runBackup(t, r, srv)
	if j1.Status != models.BackupJobStatusSuccess || j2.Status != models.BackupJobStatusSuccess {
		t.Fatalf("jobs failed: %s %s", j1.Error, j2.Error)
	}
	j1 = getJob(t, j1.ID)
	if j1.LocalBackupID != nil || !j1.Pruned {
		t.Fatalf("old local archive should be pruned: %+v", j1)
	}
	if node.called("delete "+j1.FileName) != 1 {
		t.Fatalf("old archive not deleted on the node: %v", node.calls)
	}
	var rows []models.Backup
	testDB.Where("server_id = ?", srv).Find(&rows)
	if len(rows) != 2 {
		t.Fatalf("expected manual + newest backup rows, got %d", len(rows))
	}
}

func TestRestore(t *testing.T) {
	t.Run("from node copy", func(t *testing.T) {
		node := newFakeNode(true)
		node.running = true
		r := newRunner(t, node)
		srv := createServer(t)
		savePolicy(t, &models.BackupPolicy{Scope: models.BackupPolicyScopeServer, ServerID: srv, StopServer: true, KeepLocal: true})
		b := runBackup(t, r, srv)

		if _, err := r.TriggerServerRestore(srv, b.ID, RestoreOptions{}, nil); err != nil {
			t.Fatal(err)
		}
		r.Wait()
		jobs, _, _ := (&services.BackupJobs{DB: testDB}).Search(services.BackupJobSearch{ServerID: srv, Kind: models.BackupJobKindServerRestore})
		if len(jobs) != 1 || jobs[0].Status != models.BackupJobStatusFailed || !strings.Contains(jobs[0].Error, "running") {
			t.Fatalf("restore of a running server without stop must fail: %+v", jobs)
		}

		rj, err := r.TriggerServerRestore(srv, b.ID, RestoreOptions{StopServer: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Wait()
		rj = getJob(t, rj.ID)
		if rj.Status != models.BackupJobStatusSuccess || rj.FileName != b.FileName || *rj.SourceJobID != b.ID {
			t.Fatalf("restore failed: %+v", rj)
		}
		if node.called("restore "+b.FileName) != 1 || !node.running {
			t.Fatalf("unexpected calls %v", node.calls)
		}
	})

	t.Run("from remote target", func(t *testing.T) {
		node := newFakeNode(true)
		r := newRunner(t, node)
		srv := createServer(t)
		tm := newWebDAVTarget(t)
		savePolicy(t, &models.BackupPolicy{Scope: models.BackupPolicyScopeServer, ServerID: srv, TargetID: &tm.ID, KeepLocal: false})
		b := runBackup(t, r, srv)
		if b.Status != models.BackupJobStatusSuccess || b.LocalBackupID != nil {
			t.Fatalf("backup: %+v", b)
		}
		rj, err := r.TriggerServerRestore(srv, b.ID, RestoreOptions{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Wait()
		rj = getJob(t, rj.ID)
		if rj.Status != models.BackupJobStatusSuccess {
			t.Fatalf("restore failed: %s", rj.Error)
		}
		if node.called("upload restore-") != 1 || node.called("restore restore-") != 1 || node.called("delete restore-") != 1 {
			t.Fatalf("unexpected calls %v", node.calls)
		}
		if len(node.archives) != 0 {
			t.Fatal("downloaded archive should be removed after the restore")
		}
	})

	t.Run("restore failure is reported", func(t *testing.T) {
		node := newFakeNode(true)
		node.failRestore = true
		r := newRunner(t, node)
		srv := createServer(t)
		b := runBackup(t, r, srv)
		rj, err := r.TriggerServerRestore(srv, b.ID, RestoreOptions{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Wait()
		rj = getJob(t, rj.ID)
		if rj.Status != models.BackupJobStatusFailed || !strings.Contains(rj.Error, "broken archive") {
			t.Fatalf("expected failure, got %+v", rj)
		}
	})

	t.Run("upstream node cannot restore from target", func(t *testing.T) {
		node := newFakeNode(true)
		r := newRunner(t, node)
		srv := createServer(t)
		tm := newWebDAVTarget(t)
		savePolicy(t, &models.BackupPolicy{Scope: models.BackupPolicyScopeServer, ServerID: srv, TargetID: &tm.ID, KeepLocal: false})
		b := runBackup(t, r, srv)
		node.fugu = false
		rj, err := r.TriggerServerRestore(srv, b.ID, RestoreOptions{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Wait()
		rj = getJob(t, rj.ID)
		if rj.Status != models.BackupJobStatusFailed || !strings.Contains(rj.Error, "does not support") {
			t.Fatalf("expected unsupported, got %+v", rj)
		}
	})

	t.Run("other server's job is rejected", func(t *testing.T) {
		node := newFakeNode(true)
		r := newRunner(t, node)
		srv := createServer(t)
		other := createServer(t)
		b := runBackup(t, r, srv)
		if _, err := r.TriggerServerRestore(other, b.ID, RestoreOptions{}, nil); !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Fatalf("expected not found, got %v", err)
		}
	})
}

func TestConcurrentJobsRejected(t *testing.T) {
	node := newFakeNode(true)
	node.block = make(chan struct{})
	r := newRunner(t, node)
	srv := createServer(t)
	if _, err := r.TriggerServerBackup(srv, models.BackupJobTriggerManual, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := r.TriggerServerBackup(srv, models.BackupJobTriggerManual, nil); !errors.Is(err, pufferpanel.ErrBackupJobRunning) {
		t.Fatalf("expected ErrBackupJobRunning, got %v", err)
	}
	close(node.block)
	r.Wait()
}

func TestScheduler(t *testing.T) {
	node := newFakeNode(true)
	r := newRunner(t, node)
	now := time.Date(2026, 12, 15, 3, 0, 30, 0, time.UTC)
	r.Now = func() time.Time { return now }
	srv := createServer(t)
	past := now.Add(-time.Minute)
	p := &models.BackupPolicy{Scope: models.BackupPolicyScopeServer, ServerID: srv, Enabled: true, IntervalMinutes: 60, KeepLocal: true, NextRunAt: &past}
	savePolicy(t, p)

	r.RunDue()
	r.Wait()
	list, total, err := (&services.BackupJobs{DB: testDB}).Search(services.BackupJobSearch{ServerID: srv})
	if err != nil || total != 1 || list[0].Trigger != models.BackupJobTriggerSchedule || list[0].Status != models.BackupJobStatusSuccess {
		t.Fatalf("scheduled job: %+v %v", list, err)
	}
	p, _ = (&services.BackupPolicies{DB: testDB}).Get(models.BackupPolicyScopeServer, srv)
	if p.NextRunAt == nil || !p.NextRunAt.Equal(now.Add(time.Hour)) || p.LastRunAt == nil {
		t.Fatalf("next run not advanced: %+v", p)
	}

	// not due yet: nothing happens
	r.RunDue()
	r.Wait()
	if _, total, _ = (&services.BackupJobs{DB: testDB}).Search(services.BackupJobSearch{ServerID: srv}); total != 1 {
		t.Fatalf("expected 1 job, got %d", total)
	}

	// enabled policies without next run are scheduled on start
	srv2 := createServer(t)
	savePolicy(t, &models.BackupPolicy{Scope: models.BackupPolicyScopeServer, ServerID: srv2, Enabled: true, Schedule: "0 4 * * *", Timezone: "UTC", KeepLocal: true})
	if err = r.ScheduleUnscheduled(); err != nil {
		t.Fatal(err)
	}
	p2, _ := (&services.BackupPolicies{DB: testDB}).Get(models.BackupPolicyScopeServer, srv2)
	if p2.NextRunAt == nil || !p2.NextRunAt.Equal(time.Date(2026, 12, 15, 4, 0, 0, 0, time.UTC)) {
		t.Fatalf("unexpected next run %v", p2.NextRunAt)
	}
}

func TestFailInterrupted(t *testing.T) {
	j := &models.BackupJob{Kind: models.BackupJobKindPanelBackup, Trigger: models.BackupJobTriggerManual, Status: models.BackupJobStatusRunning, StartedAt: time.Now()}
	if err := testDB.Create(j).Error; err != nil {
		t.Fatal(err)
	}
	r := New(testDB)
	r.Tick = time.Hour
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	r.Stop()
	j = getJob(t, j.ID)
	if j.Status != models.BackupJobStatusFailed || !strings.Contains(j.Error, "interrupted") {
		t.Fatalf("running job not marked as failed: %+v", j)
	}
}

func TestPanelBackup(t *testing.T) {
	r := newRunner(t, newFakeNode(true))
	content := []byte("panel archive")
	var excluded []string
	r.PanelBackup = func(_ context.Context, output string, exclude []string) error {
		excluded = exclude
		return os.WriteFile(output, content, 0600)
	}
	savePolicy(t, &models.BackupPolicy{Scope: models.BackupPolicyScopePanel, KeepLast: 1})

	var last *models.BackupJob
	for i := 0; i < 2; i++ {
		job, err := r.TriggerPanelBackup(models.BackupJobTriggerManual, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Wait()
		last = getJob(t, job.ID)
		if last.Status != models.BackupJobStatusSuccess {
			t.Fatalf("panel backup failed: %s", last.Error)
		}
		time.Sleep(1100 * time.Millisecond)
	}
	if last.TargetType != target.TypeLocal || last.TargetID != nil || !strings.HasPrefix(last.RemoteKey, "panel/") {
		t.Fatalf("unexpected job %+v", last)
	}
	if len(excluded) == 0 || excluded[0] != config.PanelBackupsFolder.Value() {
		t.Fatalf("panel backups folder must be excluded, got %v", excluded)
	}
	view := models.FromBackupJob(last)
	if !view.Downloadable || view.Restorable {
		t.Fatalf("unexpected view flags %+v", view)
	}

	rc, size, err := OpenPanelBackup(context.Background(), testDB, last)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(data, content) || size != int64(len(content)) {
		t.Fatalf("download mismatch")
	}

	entries, _ := os.ReadDir(filepath.Join(config.PanelBackupsFolder.Value(), "panel"))
	if len(entries) != 1 {
		t.Fatalf("retention should keep 1 panel backup, found %d", len(entries))
	}
	all, _, _ := (&services.BackupJobs{DB: testDB}).Search(services.BackupJobSearch{Kind: models.BackupJobKindPanelBackup})
	pruned := 0
	for _, j := range all {
		if j.Pruned {
			pruned++
			if _, _, err = OpenPanelBackup(context.Background(), testDB, j); !errors.Is(err, pufferpanel.ErrBackupNotAvailable) {
				t.Fatalf("pruned backup must not be downloadable: %v", err)
			}
		}
	}
	if pruned != 1 {
		t.Fatalf("expected 1 pruned panel job, got %d", pruned)
	}
}

func TestPanelBackupFailure(t *testing.T) {
	r := newRunner(t, newFakeNode(true))
	r.PanelBackup = func(context.Context, string, []string) error { return errors.New("database locked") }
	job, err := r.TriggerPanelBackup(models.BackupJobTriggerManual, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Wait()
	j := getJob(t, job.ID)
	if j.Status != models.BackupJobStatusFailed || !strings.Contains(j.Error, "database locked") || j.DurationMs < 0 {
		t.Fatalf("unexpected job %+v", j)
	}
}

func TestArchiveExt(t *testing.T) {
	for in, want := range map[string]string{
		"x.tar.gz":                         "tar.gz",
		"servers/a/20261215T030000Z-1.zip": "zip",
		"noext":                            "tar.gz",
	} {
		if got := archiveExt(in); got != want {
			t.Errorf("archiveExt(%q)=%q, want %q", in, got, want)
		}
	}
}

// TestCreatePanelBackupReal runs the production panel backup (backup package) against the
// live test database and checks the archive verifies and holds the database.
func TestCreatePanelBackupReal(t *testing.T) {
	dir := t.TempDir()
	dbFile := strings.TrimPrefix(config.DatabaseUrl.Value(), "file:")
	cfgPath := filepath.Join(dir, "config.json")
	cfg := fmt.Sprintf(`{"panel":{"enable":true,"database":{"dialect":"sqlite3","url":"file:%s"}},"daemon":{"enable":false}}`, dbFile)
	if err := os.WriteFile(cfgPath, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.tar.gz")
	if err := createPanelBackupFrom(cfgPath, out, []string{config.PanelBackupsFolder.Value()}); err != nil {
		t.Fatal(err)
	}
	res, err := backup.Verify(out)
	if err != nil {
		t.Fatalf("verify: %s", err)
	}
	if res.Manifest.Database.Format != backup.DBFormatSQLite {
		t.Fatalf("expected sqlite database in the archive, got %+v", res.Manifest.Database)
	}
	if len(res.ConfigData) == 0 {
		t.Fatal("config.json missing from the archive")
	}
}
