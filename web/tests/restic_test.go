package tests

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/restic"
	resticpanel "github.com/pufferpanel/pufferpanel/v3/restic/panel"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/web/daemon"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Fugu: restic profiles and runs (docs/features/network.md, "Restic"), end to end through the in-process daemon
// with a fake restic on PATH.

const webFakeRestic = `#!/bin/sh
echo "ARGS $*" >> "$FAKE_RESTIC_LOG"
echo "PASS $RESTIC_PASSWORD" >> "$FAKE_RESTIC_LOG"
case "$1" in
  version) echo "restic 0.17.3 compiled with go1.23 on linux/amd64"; exit 0 ;;
  backup)
    echo '{"message_type":"status","percent_done":1}'
    echo '{"message_type":"summary","files_new":2,"data_added":4096,"total_duration":0.1,"snapshot_id":"5eed5eed5eed5eed"}'
    exit 0 ;;
  forget) echo '[{"keep":[{}],"remove":[]}]'; exit 0 ;;
esac
exit 1
`

func setupResticTest(t *testing.T) (log string) {
	bin := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "restic"), []byte(webFakeRestic), 0o755))
	log = filepath.Join(t.TempDir(), "calls.log")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_RESTIC_LOG", log)

	servers, err := filepath.Abs("servers")
	require.NoError(t, err)
	m := restic.NewManager(func() string { return servers })
	m.RcloneBinary = "fugu-no-such-rclone"
	daemon.SetResticManager(m)

	db, err := database.GetConnection()
	require.NoError(t, err)
	svc := resticpanel.New(db)
	svc.PollInterval = 20 * time.Millisecond
	resticpanel.SetDefault(svc)
	t.Cleanup(func() {
		svc.Stop()
		m.Stop()
		resticpanel.SetDefault(nil)
		daemon.SetResticManager(nil)
	})
	return log
}

func decodeJSON[T any](t *testing.T, body []byte) T {
	var v T
	require.NoError(t, json.Unmarshal(body, &v), string(body))
	return v
}

func TestResticProfilesAndRuns(t *testing.T) {
	log := setupResticTest(t)
	admin, err := createSessionAdmin()
	require.NoError(t, err)
	servers, _ := filepath.Abs("servers")

	profile := map[string]any{
		"name": "main", "nodeId": models.LocalNode.ID, "repository": "rclone:hetzner_box:main-repo",
		"password": "web-pw-secret", "rcloneConfig": "[hetzner_box]\ntype = sftp", "host": "nc1", "tags": []string{"auto"},
		"paths": []string{servers, "/etc/fugu-test"}, "allowedRoots": []string{"/etc/fugu-test"}, "keepDaily": 7,
		"flags": []string{"--one-file-system"},
	}

	var id uint
	t.Run("create", func(t *testing.T) {
		res := CallAPI("POST", "/api/restic/profiles", profile, admin)
		require.Equal(t, http.StatusCreated, res.Code, res.Body.String())
		assert.NotContains(t, res.Body.String(), "web-pw-secret")
		assert.NotContains(t, res.Body.String(), "type = sftp")
		v := decodeJSON[resticpanel.ProfileView](t, res.Body.Bytes())
		id = v.ID
		assert.True(t, v.HasPassword)
		assert.True(t, v.HasRcloneConfig)
		assert.Equal(t, []string{"--one-file-system"}, v.Flags)
		assert.Len(t, v.Warnings, 1)
	})

	t.Run("validation", func(t *testing.T) {
		bad := map[string]any{"name": "x", "nodeId": 0, "repository": "rclone:a:b", "password": "p", "paths": []string{"../etc"}}
		res := CallAPI("POST", "/api/restic/profiles", bad, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code)
		assert.Equal(t, "ErrResticInvalid", errorCode(t, res.Body.Bytes()))
		bad["paths"] = []string{}
		bad["flags"] = []string{"--password-command=sh"}
		assert.Equal(t, http.StatusBadRequest, CallAPI("POST", "/api/restic/profiles", bad, admin).Code)
		assert.Equal(t, http.StatusNotFound, CallAPI("GET", "/api/restic/profiles/9999", nil, admin).Code)
		assert.Equal(t, http.StatusBadRequest, CallAPI("GET", "/api/restic/profiles/abc", nil, admin).Code)
	})

	t.Run("update keeps secrets", func(t *testing.T) {
		upd := map[string]any{}
		for k, v := range profile {
			upd[k] = v
		}
		delete(upd, "password")
		delete(upd, "rcloneConfig")
		upd["name"] = "main renamed"
		res := CallAPI("PUT", fmt.Sprintf("/api/restic/profiles/%d", id), upd, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		v := decodeJSON[resticpanel.ProfileView](t, res.Body.Bytes())
		assert.Equal(t, "main renamed", v.Name)
		assert.True(t, v.HasPassword)
		assert.True(t, v.HasRcloneConfig)
	})

	var runID uint
	t.Run("run", func(t *testing.T) {
		res := CallAPI("POST", fmt.Sprintf("/api/restic/profiles/%d/run", id), nil, admin)
		require.Equal(t, http.StatusAccepted, res.Code, res.Body.String())
		run := decodeJSON[resticpanel.RunView](t, res.Body.Bytes())
		runID = run.ID
		assert.NotEmpty(t, run.DaemonRunID)
		assert.Equal(t, "manual", run.Trigger)

		var done resticpanel.RunView
		require.Eventually(t, func() bool {
			res := CallAPI("GET", fmt.Sprintf("/api/restic/runs/%d", runID), nil, admin)
			done = decodeJSON[resticpanel.RunView](t, res.Body.Bytes())
			return done.Status != restic.StatusRunning
		}, 15*time.Second, 50*time.Millisecond)
		assert.Equal(t, restic.StatusSuccess, done.Status, done.Error)
		assert.Equal(t, "5eed5eed5eed5eed", done.SnapshotID)
		assert.Equal(t, int64(4096), done.BytesAdded)
		require.NotNil(t, done.Forget)
		assert.Equal(t, 1, done.Forget.Kept)
		assert.NotEmpty(t, done.Log)
		assert.NotContains(t, strings.Join(done.Log, "\n"), "web-pw-secret")

		calls, err := os.ReadFile(log)
		require.NoError(t, err)
		assert.Contains(t, string(calls), "ARGS backup --json --host nc1 --tag auto --one-file-system -- "+servers+" /etc/fugu-test")
		assert.Contains(t, string(calls), "ARGS forget --json --prune --host nc1 --tag auto --keep-daily 7")
		assert.Contains(t, string(calls), "PASS web-pw-secret")

		res = CallAPI("GET", fmt.Sprintf("/api/restic/runs?profile=%d", id), nil, admin)
		require.Equal(t, http.StatusOK, res.Code)
		list := decodeJSON[[]resticpanel.RunView](t, res.Body.Bytes())
		require.Len(t, list, 1)
		assert.Nil(t, list[0].Log)
		assert.Equal(t, "main renamed", list[0].ProfileName)

		res = CallAPI("POST", fmt.Sprintf("/api/restic/runs/%d/cancel", runID), nil, admin)
		assert.Equal(t, http.StatusConflict, res.Code)
		assert.Equal(t, http.StatusNotFound, CallAPI("GET", "/api/restic/runs/99999", nil, admin).Code)
	})

	t.Run("capabilities", func(t *testing.T) {
		res := CallAPI("GET", fmt.Sprintf("/api/restic/capabilities/%d", models.LocalNode.ID), nil, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		c := decodeJSON[resticpanel.CapabilitiesView](t, res.Body.Bytes())
		assert.True(t, c.Supported)
		require.NotNil(t, c.Restic)
		assert.Equal(t, "0.17.3", c.Restic.Restic.Version)
		assert.False(t, c.Restic.Rclone.Found)
		assert.Equal(t, servers, c.Restic.ServersFolder)
		assert.Equal(t, http.StatusNotFound, CallAPI("GET", "/api/restic/capabilities/9999", nil, admin).Code)
	})

	t.Run("import script", func(t *testing.T) {
		script := "#!/bin/bash\nREMOTE=\"rclone:hetzner_box:main-repo\"\nPASS_FILE=\"/root/.restic_pw\"\nBACKUP_FOLDERS=(\n  \"/var/lib/pufferpanel/servers\"\n  \"/etc/pufferpanel\"\n)\nexport RESTIC_PASSWORD_FILE=$PASS_FILE\nrestic -r $REMOTE backup \"${BACKUP_FOLDERS[@]}\" --tag auto --host nc1\n"
		res := CallAPI("POST", "/api/restic/import-script", map[string]string{"script": script}, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		r := decodeJSON[restic.ImportResult](t, res.Body.Bytes())
		assert.Equal(t, "rclone:hetzner_box:main-repo", r.Profile.Repository)
		assert.Equal(t, []string{"/var/lib/pufferpanel/servers", "/etc/pufferpanel"}, r.Profile.Paths)
		assert.NotEmpty(t, r.Notes)
		assert.Equal(t, http.StatusBadRequest, CallAPI("POST", "/api/restic/import-script", map[string]string{}, admin).Code)
	})

	t.Run("network job action", func(t *testing.T) {
		res := CallAPI("GET", "/api/network/status", nil, admin)
		require.Equal(t, http.StatusOK, res.Code)
		assert.Contains(t, res.Body.String(), `"restic-backup"`)
	})

	t.Run("delete", func(t *testing.T) {
		assert.Equal(t, http.StatusNoContent, CallAPI("DELETE", fmt.Sprintf("/api/restic/profiles/%d", id), nil, admin).Code)
		assert.Equal(t, http.StatusNotFound, CallAPI("GET", fmt.Sprintf("/api/restic/runs/%d", runID), nil, admin).Code)
	})
}

func TestResticPermissions(t *testing.T) {
	setupResticTest(t)
	f := newTransferFixture(t)
	plain := f.session(f.user("restic-plain", []*scopes.Scope{scopes.ScopeLogin}, nil))
	for _, c := range []struct{ method, url string }{
		{"GET", "/api/restic/profiles"}, {"POST", "/api/restic/profiles"}, {"GET", "/api/restic/runs"},
		{"POST", "/api/restic/import-script"}, {"GET", "/api/restic/capabilities/0"}, {"POST", "/api/restic/profiles/1/run"},
	} {
		assert.Equal(t, http.StatusForbidden, CallAPI(c.method, c.url, map[string]string{}, plain).Code, c.method+" "+c.url)
	}
	allowed := f.session(f.user("restic-allowed", []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeBackupRestic}, nil))
	assert.Equal(t, http.StatusOK, CallAPI("GET", "/api/restic/profiles", nil, allowed).Code)

	// the daemon routes need the panel's signed request token: user sessions and no token are refused
	admin, err := createSessionAdmin()
	require.NoError(t, err)
	for _, token := range []string{"", admin, plain} {
		res := CallAPI("POST", "/daemon/restic/runs", map[string]any{"repository": "/srv/x", "password": "p"}, token)
		assert.GreaterOrEqual(t, res.Code, 400, "token %q", token)
		res = CallAPI("GET", "/daemon/restic/runs", nil, token)
		assert.GreaterOrEqual(t, res.Code, 400)
	}
}

func TestResticUpstreamNode(t *testing.T) {
	setupResticTest(t)
	admin, err := createSessionAdmin()
	require.NoError(t, err)

	// an upstream PufferPanel daemon: no fugu-restic feature
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/daemon/features" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"features":["docker"],"environments":["host"],"os":"linux","arch":"amd64","version":"3.0.0"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer upstream.Close()
	_, port, _ := net.SplitHostPort(upstream.Listener.Addr().String())
	var p uint16
	_, _ = fmt.Sscan(port, &p)
	db, err := database.GetConnection()
	require.NoError(t, err)
	node := &models.Node{Name: "upstream-restic", PublicHost: "127.0.0.1", PrivateHost: "127.0.0.1", PublicPort: p, PrivatePort: p, SFTPPort: 5657, Secret: "x"}
	require.NoError(t, db.Create(node).Error)
	t.Cleanup(func() { db.Delete(node) })

	res := CallAPI("GET", fmt.Sprintf("/api/restic/capabilities/%d", node.ID), nil, admin)
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	c := decodeJSON[resticpanel.CapabilitiesView](t, res.Body.Bytes())
	assert.False(t, c.Supported)
	assert.Contains(t, c.Message, "upstream PufferPanel daemon")

	res = CallAPI("POST", "/api/restic/profiles", map[string]any{"name": "up", "nodeId": node.ID, "repository": "/srv/repo", "password": "p"}, admin)
	require.Equal(t, http.StatusCreated, res.Code, res.Body.String())
	v := decodeJSON[resticpanel.ProfileView](t, res.Body.Bytes())
	res = CallAPI("POST", fmt.Sprintf("/api/restic/profiles/%d/run", v.ID), nil, admin)
	assert.Equal(t, http.StatusConflict, res.Code)
	assert.Equal(t, "ErrResticNodeUnsupported", errorCode(t, res.Body.Bytes()))
	assert.Equal(t, http.StatusNoContent, CallAPI("DELETE", fmt.Sprintf("/api/restic/profiles/%d", v.ID), nil, admin).Code)
}
