package restic

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeRestic is a restic stand-in: it records its arguments and the variables Fugu sets, then answers like
// restic does for the subcommand, steered by FAKE_MODE.
const fakeRestic = `#!/bin/sh
echo "ARGS $*" >> "$FAKE_LOG"
echo "REPO $RESTIC_REPOSITORY" >> "$FAKE_LOG"
echo "PASS $RESTIC_PASSWORD" >> "$FAKE_LOG"
if [ -n "$RCLONE_CONFIG" ]; then
  echo "RCLONE $(stat -c %a "$RCLONE_CONFIG") $(cat "$RCLONE_CONFIG")" >> "$FAKE_LOG"
fi
echo "B2 $B2_ACCOUNT_KEY" >> "$FAKE_LOG"
case "$1" in
  version) echo "restic 0.16.4 compiled with go1.21.6 on linux/amd64"; exit 0 ;;
  cat)
    if [ "$FAKE_MODE" = "noinit" ] && [ ! -f "$FAKE_LOG.init" ]; then
      echo "Fatal: repository does not exist: unable to open config file" >&2; exit 10
    fi
    echo '{"version":2}'; exit 0 ;;
  init) touch "$FAKE_LOG.init"; echo "created restic repository"; exit 0 ;;
  forget)
    if [ "$FAKE_MODE" = "forgetfail" ]; then echo "Fatal: unable to create lock" >&2; exit 11; fi
    echo '[{"host":"nc1","keep":[{},{}],"remove":[{}]}]'; exit 0 ;;
  backup)
    case "$FAKE_MODE" in
      wrongpw) echo "Fatal: wrong password or no key found $RESTIC_PASSWORD" >&2; exit 12 ;;
      slow) trap 'echo interrupted >&2; exit 130' INT; echo '{"message_type":"status","percent_done":0.1}'; i=0; while [ $i -lt 100 ]; do sleep 0.1; i=$((i+1)); done; exit 0 ;;
      partial)
        echo '{"message_type":"error","error":{"message":"permission denied"},"during":"archival","item":"/x/secret"}'
        echo '{"message_type":"summary","files_new":1,"data_added":10,"snapshot_id":"aaaabbbbccccdddd"}'
        exit 3 ;;
    esac
    echo '{"message_type":"status","percent_done":0.5,"total_files":4,"files_done":2,"total_bytes":100,"bytes_done":50}'
    echo "warning from restic mentioning $RESTIC_PASSWORD" >&2
    echo '{"message_type":"summary","files_new":3,"files_changed":1,"files_unmodified":0,"data_added":2048,"total_files_processed":4,"total_bytes_processed":100,"total_duration":0.2,"snapshot_id":"0123456789abcdef0123"}'
    exit 0 ;;
esac
exit 1
`

type fakeEnv struct {
	m       *Manager
	log     string
	servers string
}

func newFake(t *testing.T, mode string) *fakeEnv {
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	bin := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "restic"), []byte(fakeRestic), 0o755))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	log := filepath.Join(t.TempDir(), "calls.log")
	servers := t.TempDir()
	m := NewManager(func() string { return servers })
	m.RcloneBinary = "fugu-no-such-rclone"
	m.TempDir = t.TempDir()
	m.CancelGrace = 2 * time.Second
	m.Environ = func() []string {
		return append(os.Environ(), "FAKE_LOG="+log, "FAKE_MODE="+mode, "RESTIC_PASSWORD=from-node-env")
	}
	t.Cleanup(m.Stop)
	return &fakeEnv{m: m, log: log, servers: servers}
}

func (f *fakeEnv) calls(t *testing.T) string {
	data, err := os.ReadFile(f.log)
	require.NoError(t, err)
	return string(data)
}

func (f *fakeEnv) run(t *testing.T, req RunRequest) RunStatus {
	st, err := f.m.Start(req)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	done, err := f.m.Wait(ctx, st.ID)
	require.NoError(t, err)
	return done
}

func TestManagerBackup(t *testing.T) {
	f := newFake(t, "")
	req := RunRequest{
		Spec:         Spec{Repository: "rclone:box:repo", Host: "nc1", Tags: []string{"auto"}, Excludes: []string{"*.log"}},
		Password:     "s3cret-pw",
		RcloneConfig: "[box]\ntype = sftp",
		Env:          map[string]string{"B2_ACCOUNT_KEY": "b2key-value"},
		Forget:       &Retention{KeepDaily: 7},
		Label:        "main",
	}
	st := f.run(t, req)
	assert.Equal(t, StatusSuccess, st.Status, st.Error)
	assert.Equal(t, PhaseDone, st.Phase)
	require.NotNil(t, st.Summary)
	assert.Equal(t, "0123456789abcdef0123", st.Summary.SnapshotID)
	assert.Equal(t, int64(2048), st.Summary.DataAdded)
	require.NotNil(t, st.Progress)
	assert.Equal(t, 0.5, st.Progress.PercentDone)
	assert.Equal(t, &ForgetResult{Kept: 2, Removed: 1}, st.Forget)
	assert.Equal(t, "main", st.Label)

	calls := f.calls(t)
	assert.Contains(t, calls, "ARGS backup --json --host nc1 --tag auto --exclude=*.log -- "+f.servers)
	assert.Contains(t, calls, "ARGS forget --json --prune --host nc1 --tag auto --keep-daily 7")
	assert.Contains(t, calls, "PASS s3cret-pw", "password via RESTIC_PASSWORD, not the node's environment")
	assert.NotContains(t, calls, "from-node-env")
	assert.Contains(t, calls, "REPO rclone:box:repo")
	assert.Contains(t, calls, "RCLONE 600 [box]")
	assert.Contains(t, calls, "B2 b2key-value")
	assert.NotContains(t, calls, "ARGS cat", "no init check unless asked")
	for _, line := range strings.Split(calls, "\n") {
		if strings.HasPrefix(line, "ARGS") {
			assert.NotContains(t, line, "s3cret-pw")
		}
	}

	// the log never shows secrets, the temp rclone config is gone
	log := strings.Join(st.Log, "\n")
	assert.NotContains(t, log, "s3cret-pw")
	assert.Contains(t, log, "warning from restic mentioning ***")
	assert.Contains(t, log, "snapshot 01234567 saved")
	assert.Contains(t, log, "forget: kept 2, removed 1")
	left, _ := os.ReadDir(f.m.TempDir)
	assert.Empty(t, left)

	// list without logs
	list := f.m.List()
	require.Len(t, list, 1)
	assert.Nil(t, list[0].Log)
}

func TestManagerInit(t *testing.T) {
	f := newFake(t, "noinit")
	st := f.run(t, RunRequest{Spec: Spec{Repository: "/srv/repo"}, Password: "pw12345", Init: true})
	assert.Equal(t, StatusSuccess, st.Status, st.Error)
	calls := f.calls(t)
	assert.Contains(t, calls, "ARGS cat config")
	assert.Contains(t, calls, "ARGS init")

	// without init the missing repository fails the run
	f = newFake(t, "noinit")
	st = f.run(t, RunRequest{Spec: Spec{Repository: "/srv/repo"}, Password: "pw12345"})
	assert.Equal(t, StatusSuccess, st.Status, "the fake only fails cat, backup runs")
	assert.NotContains(t, f.calls(t), "ARGS init")
}

func TestManagerFailures(t *testing.T) {
	f := newFake(t, "wrongpw")
	st := f.run(t, RunRequest{Spec: Spec{Repository: "/srv/repo"}, Password: "badpassword"})
	assert.Equal(t, StatusFailed, st.Status)
	assert.Equal(t, 12, st.ExitCode)
	assert.Contains(t, st.Error, "wrong repository password")
	assert.NotContains(t, strings.Join(st.Log, "\n"), "badpassword")

	f = newFake(t, "partial")
	st = f.run(t, RunRequest{Spec: Spec{Repository: "/srv/repo"}, Password: "pw12345"})
	assert.Equal(t, StatusWarning, st.Status)
	assert.Equal(t, "aaaabbbbccccdddd", st.Summary.SnapshotID)
	assert.Contains(t, strings.Join(st.Log, "\n"), "error (archival) /x/secret: permission denied")

	f = newFake(t, "forgetfail")
	st = f.run(t, RunRequest{Spec: Spec{Repository: "/srv/repo"}, Password: "pw12345", Forget: &Retention{KeepLast: 1}})
	assert.Equal(t, StatusWarning, st.Status)
	assert.Contains(t, st.Error, "forget/prune failed")
}

func TestManagerCancelAndBusy(t *testing.T) {
	f := newFake(t, "slow")
	st, err := f.m.Start(RunRequest{Spec: Spec{Repository: "/srv/repo"}, Password: "pw12345"})
	require.NoError(t, err)
	_, err = f.m.Start(RunRequest{Spec: Spec{Repository: "/srv/repo"}, Password: "pw12345"})
	assert.ErrorIs(t, err, ErrRunning)

	require.Eventually(t, func() bool {
		s, _ := f.m.Get(st.ID, false)
		return s.Progress != nil
	}, 10*time.Second, 50*time.Millisecond)
	_, err = f.m.Cancel(st.ID)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done, err := f.m.Wait(ctx, st.ID)
	require.NoError(t, err)
	assert.Equal(t, StatusCancelled, done.Status)
	_, err = f.m.Cancel(st.ID)
	assert.ErrorIs(t, err, ErrNotRunning)
	_, err = f.m.Get("nope", false)
	assert.ErrorIs(t, err, ErrRunNotFound)
}

func TestManagerValidation(t *testing.T) {
	f := newFake(t, "")
	_, err := f.m.Start(RunRequest{Spec: Spec{Repository: "/srv/repo"}})
	assert.ErrorContains(t, err, "password")
	_, err = f.m.Start(RunRequest{Spec: Spec{Repository: "/srv/repo", Paths: []string{"/etc"}}, Password: "x"})
	assert.ErrorContains(t, err, "outside the node's servers folder")
	_, err = f.m.Start(RunRequest{Spec: Spec{Repository: "/srv/repo", Paths: []string{"/etc"}, AllowedRoots: []string{"/etc"}}, Password: "x"})
	assert.NoError(t, err)
	f.m.Stop()
	_, err = f.m.Start(RunRequest{Spec: Spec{Repository: "/srv/other"}, Password: "x", Env: map[string]string{"RESTIC_PASSWORD_COMMAND": "sh"}})
	assert.Error(t, err)

	f.m.ResticBinary = "fugu-no-such-restic"
	_, err = f.m.Start(RunRequest{Spec: Spec{Repository: "/srv/other"}, Password: "x"})
	assert.ErrorIs(t, err, ErrResticMissing)
}

func TestManagerCapabilities(t *testing.T) {
	f := newFake(t, "")
	c := f.m.Capabilities(context.Background())
	assert.True(t, c.Restic.Found)
	assert.Equal(t, "0.16.4", c.Restic.Version)
	assert.False(t, c.Rclone.Found)
	assert.Equal(t, f.servers, c.ServersFolder)
}
