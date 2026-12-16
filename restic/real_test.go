package restic

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRealRestic runs the real restic binary when it is installed (FUGU_REAL_RESTIC=1 makes a missing binary a
// failure): init a local repository, back up a folder twice with retention, check the snapshot.
//
//	docker run --rm -v "$PWD":/src -w /src golang:1.27 sh -c \
//	  'apt-get update -qq && apt-get install -y -qq restic >/dev/null && FUGU_REAL_RESTIC=1 go test ./restic -run TestRealRestic -v'
func TestRealRestic(t *testing.T) {
	if _, err := exec.LookPath("restic"); err != nil {
		if os.Getenv("FUGU_REAL_RESTIC") == "1" {
			t.Fatal("restic is not installed")
		}
		t.Skip("restic is not installed")
	}
	servers := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(servers, "lobby"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(servers, "lobby", "server.properties"), []byte("motd=hi\n"), 0o644))
	repo := filepath.Join(t.TempDir(), "repo")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())

	m := NewManager(func() string { return servers })
	t.Cleanup(m.Stop)
	req := RunRequest{Spec: Spec{Repository: repo, Host: "fugu-test", Tags: []string{"auto"}}, Password: "correct horse battery", Init: true,
		Forget: &Retention{KeepLast: 1}}

	run := func() RunStatus {
		st, err := m.Start(req)
		require.NoError(t, err)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		done, err := m.Wait(ctx, st.ID)
		require.NoError(t, err)
		return done
	}
	first := run()
	require.Equal(t, StatusSuccess, first.Status, "%s\n%v", first.Error, first.Log)
	require.NotNil(t, first.Summary)
	assert.Len(t, first.Summary.SnapshotID, 64)
	assert.Equal(t, int64(1), first.Summary.FilesNew)
	assert.Greater(t, first.Summary.DataAdded, int64(0))

	require.NoError(t, os.WriteFile(filepath.Join(servers, "lobby", "ops.json"), []byte("[]"), 0o644))
	second := run()
	require.Equal(t, StatusSuccess, second.Status, "%s\n%v", second.Error, second.Log)
	assert.Equal(t, int64(1), second.Summary.FilesNew)
	require.NotNil(t, second.Forget)
	assert.Equal(t, 1, second.Forget.Kept)
	assert.Equal(t, 1, second.Forget.Removed)

	out, err := exec.Command("restic", "-r", repo, "--password-file", writePw(t), "snapshots", "--json").Output()
	require.NoError(t, err)
	assert.Contains(t, string(out), `"id":"`+second.Summary.SnapshotID+`"`)
	assert.NotContains(t, string(out), `"id":"`+first.Summary.SnapshotID+`"`, "forget removed the first snapshot")

	req.Password = "wrong"
	bad := run()
	assert.Equal(t, StatusFailed, bad.Status)
	assert.NotContains(t, bad.Log, "wrong")

	c := m.Capabilities(context.Background())
	assert.True(t, c.Restic.Found)
	assert.NotEmpty(t, c.Restic.Version)
}

func writePw(t *testing.T) string {
	f := filepath.Join(t.TempDir(), "pw")
	require.NoError(t, os.WriteFile(f, []byte("correct horse battery"), 0o600))
	return f
}
