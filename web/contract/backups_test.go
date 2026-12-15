package contract

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/backup/jobs"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"golang.org/x/net/webdav"
)

// Fugu: contract of the scheduled backup API (docs/features/backups.md).

var backupTargetShape = shape{
	"id":             "number",
	"name":           "string",
	"type":           "string",
	"config":         "object",
	"hasPassword":    "bool",
	"verifyChecksum": "bool",
	"createdAt":      "string",
	"updatedAt":      "string",
}

var backupPolicyShape = shape{
	"scope":               "string",
	"serverId":            "?string",
	"enabled":             "bool",
	"schedule":            "string",
	"intervalMinutes":     "number",
	"timezone":            "string",
	"keepLast":            "number",
	"maxAgeDays":          "number",
	"preCommand":          "string",
	"postCommand":         "string",
	"commandDelaySeconds": "number",
	"stopServer":          "bool",
	"format":              "string",
	"targetId":            "number|null",
	"keepLocal":           "bool",
	"lastRunAt":           "string|null",
	"nextRunAt":           "string|null",
}

var backupJobShape = shape{
	"id":            "number",
	"kind":          "string",
	"trigger":       "string",
	"serverId":      "?string",
	"status":        "string",
	"error":         "?string",
	"warnings":      "array",
	"targetId":      "number|null",
	"targetName":    "string",
	"targetType":    "string",
	"fileName":      "string",
	"localBackupId": "number|null",
	"remoteKey":     "string",
	"pruned":        "bool",
	"size":          "number",
	"sha256":        "string",
	"verified":      "bool",
	"sourceJobId":   "number|null",
	"userId":        "number|null",
	"startedAt":     "string",
	"finishedAt":    "string|null",
	"durationMs":    "number",
	"restorable":    "bool",
	"downloadable":  "bool",
}

var backupCapabilitiesShape = shape{
	"fuguBackups":            "bool",
	"formats":                "array",
	"liveBackup":             "bool",
	"remoteRestore":          "bool",
	"deleteLocalAfterUpload": "bool",
	"reportsCompletion":      "bool",
	"reachable":              "bool",
}

// newBackupUser creates a user holding the given scopes on ownedServer (plus global login).
func newBackupUser(t *testing.T, name string, serverScopes ...*scopes.Scope) string {
	t.Helper()
	db, err := database.GetConnection()
	if err != nil {
		t.Fatal(err)
	}
	u := &models.User{Username: name, Email: name + "@contract.test"}
	if err = u.SetPassword("contract-" + name); err != nil {
		t.Fatal(err)
	}
	if err = db.Create(u).Error; err != nil {
		t.Fatal(err)
	}
	if err = db.Create(&models.Permissions{UserId: &u.ID, Scopes: []*scopes.Scope{scopes.ScopeLogin}}).Error; err != nil {
		t.Fatal(err)
	}
	owned := ownedServer
	if err = db.Create(&models.Permissions{UserId: &u.ID, ServerIdentifier: &owned, Scopes: serverScopes}).Error; err != nil {
		t.Fatal(err)
	}
	token, err := (&services.Session{DB: db}).CreateForUser(u)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func jsonInt(t *testing.T, v interface{}) int64 {
	t.Helper()
	n, ok := v.(json.Number)
	if !ok {
		t.Fatalf("expected a number, got %T", v)
	}
	i, err := n.Int64()
	if err != nil {
		t.Fatal(err)
	}
	return i
}

func newContractWebDAV(t *testing.T) *httptest.Server {
	t.Helper()
	h := &webdav.Handler{FileSystem: webdav.Dir(t.TempDir()), LockSystem: webdav.NewMemLS()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "fugu" || p != "dav-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestContractBackups(t *testing.T) {
	dir := t.TempDir()
	_ = config.PanelBackupsFolder.Set(filepath.Join(dir, "panel-backups"), false)
	_ = config.BackupSecretKey.Set(strings.Repeat("cd", 32), false)

	db, err := database.GetConnection()
	if err != nil {
		t.Fatal(err)
	}
	runner := jobs.New(db)
	runner.PanelBackup = func(_ context.Context, output string, _ []string) error {
		return os.WriteFile(output, []byte("panel archive"), 0600)
	}
	jobs.SetDefault(runner)
	t.Cleanup(func() { jobs.SetDefault(nil); runner.Stop() })

	dav := newContractWebDAV(t)
	var davTargetId int64

	t.Run("TargetTypes", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/backups/types", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		types := expectArray(t, res)
		if len(types) < 2 {
			t.Fatalf("expected at least local and webdav, got %v", types)
		}
		for i, v := range types {
			assertShape(t, fmt.Sprintf("$[%d]", i), asObject(t, "$[]", v), shape{"type": "string", "usesPassword": "bool"})
		}
	})

	t.Run("TargetsRequireScope", func(t *testing.T) {
		for _, tc := range []struct{ method, path string }{
			{http.MethodGet, "/api/backups/targets"},
			{http.MethodPost, "/api/backups/targets"},
			{http.MethodGet, "/api/backups/panel/policy"},
			{http.MethodPost, "/api/backups/panel/run"},
			{http.MethodGet, "/api/backups/jobs"},
		} {
			res := call(t, tc.method, tc.path, map[string]string{}, serverUser.Token)
			if res.Code != http.StatusForbidden {
				t.Errorf("%s %s as server user: expected 403, got %d", tc.method, tc.path, res.Code)
			}
			res = call(t, tc.method, tc.path, nil, "")
			if res.Code != http.StatusUnauthorized && res.Code != http.StatusForbidden {
				t.Errorf("%s %s anonymous: expected 401/403, got %d", tc.method, tc.path, res.Code)
			}
		}
	})

	t.Run("CreateWebDAVTargetPasswordIsWriteOnly", func(t *testing.T) {
		body := map[string]interface{}{
			"name":     "nas",
			"type":     "webdav",
			"config":   map[string]interface{}{"url": dav.URL, "username": "fugu", "basePath": "fugu", "insecureSkipVerify": false},
			"password": "dav-secret",
		}
		res := call(t, http.MethodPost, "/api/backups/targets", body, adminUser.Token)
		expectStatus(t, res, http.StatusCreated)
		if strings.Contains(res.Body.String(), "dav-secret") {
			t.Fatal("password returned by the API")
		}
		target := expectObject(t, res)
		assertShape(t, "$", target, backupTargetShape)
		assertShape(t, "$.config", asObject(t, "$.config", target["config"]), shape{"url": "string", "username": "string", "basePath": "string", "insecureSkipVerify": "bool"})
		if target["hasPassword"] != true {
			t.Fatal("hasPassword should be true")
		}
		davTargetId = jsonInt(t, target["id"])

		var stored models.BackupTarget
		db.First(&stored, uint(davTargetId))
		if stored.Secret == "" || strings.Contains(stored.Secret, "dav-secret") {
			t.Fatalf("password not stored encrypted: %q", stored.Secret)
		}

		res = call(t, http.MethodGet, "/api/backups/targets", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		if strings.Contains(res.Body.String(), "dav-secret") || strings.Contains(res.Body.String(), stored.Secret) {
			t.Fatal("secret leaked in list")
		}
		for i, v := range expectArray(t, res) {
			assertShape(t, fmt.Sprintf("$[%d]", i), asObject(t, "$[]", v), backupTargetShape)
		}
	})

	t.Run("TestTarget", func(t *testing.T) {
		res := call(t, http.MethodPost, fmt.Sprintf("/api/backups/targets/%d/test", davTargetId), nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		assertShape(t, "$", body, shape{"ok": "bool", "error": "?string"})
		if body["ok"] != true {
			t.Fatalf("test failed: %v", body["error"])
		}

		// unsaved wrong password overlay fails without changing the stored one
		res = call(t, http.MethodPost, fmt.Sprintf("/api/backups/targets/%d/test", davTargetId), map[string]string{"password": "wrong"}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		if expectObject(t, res)["ok"] != false {
			t.Fatal("wrong password should fail")
		}
		res = call(t, http.MethodPost, fmt.Sprintf("/api/backups/targets/%d/test", davTargetId), nil, adminUser.Token)
		if expectObject(t, res)["ok"] != true {
			t.Fatal("stored password must not change through a test")
		}

		res = call(t, http.MethodPost, "/api/backups/targets/test", map[string]interface{}{
			"name": "tmp", "type": "local", "config": map[string]string{"path": filepath.Join(dir, "local-target")},
		}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		if expectObject(t, res)["ok"] != true {
			t.Fatalf("local test failed: %s", res.Body.String())
		}
	})

	t.Run("TargetValidation", func(t *testing.T) {
		for name, body := range map[string]map[string]interface{}{
			"unknown type":      {"name": "x", "type": "ftp"},
			"relative path":     {"name": "x", "type": "local", "config": map[string]string{"path": "../x"}},
			"base path escape":  {"name": "x", "type": "webdav", "config": map[string]string{"url": "https://h/", "basePath": "../../etc"}},
			"url with password": {"name": "x", "type": "webdav", "config": map[string]string{"url": "https://u:p@h/"}},
			"missing name":      {"type": "local", "config": map[string]string{"path": "/srv/x"}},
		} {
			res := call(t, http.MethodPost, "/api/backups/targets", body, adminUser.Token)
			if res.Code != http.StatusBadRequest {
				t.Errorf("%s: expected 400, got %d %s", name, res.Code, res.Body.String())
				continue
			}
			assertErrorBody(t, res, "")
		}
	})

	t.Run("UpdateTargetKeepsPassword", func(t *testing.T) {
		res := call(t, http.MethodPut, fmt.Sprintf("/api/backups/targets/%d", davTargetId), map[string]interface{}{"name": "nas-renamed"}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		if body["name"] != "nas-renamed" || body["hasPassword"] != true {
			t.Fatalf("unexpected %v", body)
		}
		res = call(t, http.MethodGet, "/api/backups/targets/99999", nil, adminUser.Token)
		expectStatus(t, res, http.StatusNotFound)
	})

	t.Run("PanelPolicy", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/backups/panel/policy", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		assertShape(t, "$", expectObject(t, res), backupPolicyShape)

		res = call(t, http.MethodPut, "/api/backups/panel/policy", map[string]interface{}{"enabled": true, "schedule": "0 4 * * *", "timezone": "UTC", "keepLast": 2}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		p := expectObject(t, res)
		assertShape(t, "$", p, backupPolicyShape)
		if p["scope"] != "panel" || p["nextRunAt"] == nil || p["keepLocal"] != true {
			t.Fatalf("unexpected policy %v", p)
		}

		res = call(t, http.MethodPut, "/api/backups/panel/policy", map[string]interface{}{"stopServer": true}, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)
		res = call(t, http.MethodPut, "/api/backups/panel/policy", map[string]interface{}{"schedule": "not cron"}, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)
		res = call(t, http.MethodPut, "/api/backups/panel/policy", map[string]interface{}{"targetId": 99999}, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)
	})

	t.Run("TargetInUseCannotBeDeleted", func(t *testing.T) {
		res := call(t, http.MethodPut, "/api/backups/panel/policy", map[string]interface{}{"targetId": davTargetId}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		res = call(t, http.MethodDelete, fmt.Sprintf("/api/backups/targets/%d", davTargetId), nil, adminUser.Token)
		expectStatus(t, res, http.StatusConflict)
		assertErrorBody(t, res, "ErrBackupTargetInUse")
	})

	t.Run("PanelBackupRunListDownload", func(t *testing.T) {
		res := call(t, http.MethodPost, "/api/backups/panel/run", nil, adminUser.Token)
		expectStatus(t, res, http.StatusAccepted)
		job := expectObject(t, res)
		assertShape(t, "$", job, backupJobShape)
		if job["status"] != "running" || job["kind"] != "panel-backup" {
			t.Fatalf("unexpected job %v", job)
		}
		runner.Wait()

		res = call(t, http.MethodGet, fmt.Sprintf("/api/backups/jobs/%d", jsonInt(t, job["id"])), nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		job = expectObject(t, res)
		assertShape(t, "$", job, backupJobShape)
		if job["status"] != "success" || job["downloadable"] != true || job["targetType"] != "webdav" {
			t.Fatalf("unexpected finished job %v", job)
		}

		res = call(t, http.MethodGet, "/api/backups/jobs?kind=panel-backup", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		list := expectObject(t, res)
		assertShape(t, "$", list, shape{"jobs": "array", "paging": "object"})
		assertShape(t, "$.paging", asObject(t, "$.paging", list["paging"]), pagingShape)
		for i, v := range asArray(t, "$.jobs", list["jobs"]) {
			assertShape(t, fmt.Sprintf("$.jobs[%d]", i), asObject(t, "$.jobs[]", v), backupJobShape)
		}
		res = call(t, http.MethodGet, "/api/backups/jobs?kind=bogus", nil, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)
		res = call(t, http.MethodGet, "/api/backups/jobs?limit=1000", nil, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)

		res = call(t, http.MethodGet, fmt.Sprintf("/api/backups/jobs/%d/download", jsonInt(t, job["id"])), nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		data, _ := io.ReadAll(res.Body)
		if string(data) != "panel archive" || !strings.HasPrefix(res.Header().Get("Content-Disposition"), "attachment;") {
			t.Fatalf("unexpected download %q %v", data, res.Header())
		}
		res = call(t, http.MethodGet, "/api/backups/jobs/99999/download", nil, adminUser.Token)
		expectStatus(t, res, http.StatusNotFound)

		// panel backups never show up in a server's history
		res = call(t, http.MethodGet, fmt.Sprintf("/api/servers/%s/backups/jobs/%d", ownedServer, jsonInt(t, job["id"])), nil, adminUser.Token)
		expectStatus(t, res, http.StatusNotFound)
	})

	t.Run("ServerPolicyAndJobs", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/servers/"+ownedServer+"/backups/policy", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		p := expectObject(t, res)
		assertShape(t, "$", p, backupPolicyShape)
		if p["enabled"] != false || p["keepLocal"] != true || p["serverId"] != ownedServer {
			t.Fatalf("unexpected default policy %v", p)
		}

		res = call(t, http.MethodPut, "/api/servers/"+ownedServer+"/backups/policy", map[string]interface{}{
			"enabled": true, "intervalMinutes": 360, "keepLast": 5, "maxAgeDays": 14, "targetId": davTargetId,
			"preCommand": "save-all", "stopServer": true, "format": "tar.zst", "keepLocal": false,
		}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		p = expectObject(t, res)
		assertNumber(t, "$.intervalMinutes", p["intervalMinutes"], 360)
		if p["keepLocal"] != false || p["nextRunAt"] == nil {
			t.Fatalf("unexpected policy %v", p)
		}

		res = call(t, http.MethodGet, "/api/servers/"+ownedServer+"/backups/jobs", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		assertShape(t, "$", expectObject(t, res), shape{"jobs": "array", "paging": "object"})
		res = call(t, http.MethodGet, "/api/servers/"+ownedServer+"/backups/jobs?kind=panel-backup", nil, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)

		res = call(t, http.MethodGet, "/api/servers/"+ownedServer+"/backups/capabilities", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		assertShape(t, "$", expectObject(t, res), backupCapabilitiesShape)

		res = call(t, http.MethodGet, "/api/servers/"+ownedServer+"/backups/targets", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		for i, v := range expectArray(t, res) {
			assertShape(t, fmt.Sprintf("$[%d]", i), asObject(t, "$[]", v), shape{"id": "number", "name": "string", "type": "string"})
		}

		res = call(t, http.MethodPost, "/api/servers/"+ownedServer+"/backups/jobs/99999/restore", nil, adminUser.Token)
		expectStatus(t, res, http.StatusNotFound)
	})

	t.Run("ServerScopes", func(t *testing.T) {
		// serverUser only has server.view and server.status
		for _, tc := range []struct{ method, path string }{
			{http.MethodGet, "/api/servers/" + ownedServer + "/backups/policy"},
			{http.MethodPut, "/api/servers/" + ownedServer + "/backups/policy"},
			{http.MethodGet, "/api/servers/" + ownedServer + "/backups/jobs"},
			{http.MethodPost, "/api/servers/" + ownedServer + "/backups/jobs"},
			{http.MethodGet, "/api/servers/" + ownedServer + "/backups/targets"},
		} {
			res := call(t, tc.method, tc.path, map[string]string{}, serverUser.Token)
			if res.Code != http.StatusForbidden {
				t.Errorf("%s %s: expected 403, got %d", tc.method, tc.path, res.Code)
			}
		}

		token := newBackupUser(t, "contractbackup", scopes.ScopeServerBackupView, scopes.ScopeServerBackupSchedule)
		res := call(t, http.MethodGet, "/api/servers/"+ownedServer+"/backups/policy", nil, token)
		expectStatus(t, res, http.StatusOK)
		res = call(t, http.MethodGet, "/api/servers/"+otherServer+"/backups/policy", nil, token)
		expectStatus(t, res, http.StatusForbidden)

		// changing console commands needs server.console.send
		res = call(t, http.MethodPut, "/api/servers/"+ownedServer+"/backups/policy", map[string]interface{}{"preCommand": "op me"}, token)
		expectStatus(t, res, http.StatusForbidden)
		// enabling stopServer needs server.stop and server.start: switch it off first as admin
		res = call(t, http.MethodPut, "/api/servers/"+ownedServer+"/backups/policy", map[string]interface{}{"stopServer": false}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		res = call(t, http.MethodPut, "/api/servers/"+ownedServer+"/backups/policy", map[string]interface{}{"stopServer": true}, token)
		expectStatus(t, res, http.StatusForbidden)
		// unchanged commands and other settings are fine
		res = call(t, http.MethodPut, "/api/servers/"+ownedServer+"/backups/policy", map[string]interface{}{"keepLast": 3}, token)
		expectStatus(t, res, http.StatusOK)
		if expectObject(t, res)["preCommand"] != "save-all" {
			t.Fatal("omitted fields must keep their value")
		}

		// no manual run without server.backup.create
		res = call(t, http.MethodPost, "/api/servers/"+ownedServer+"/backups/jobs", nil, token)
		expectStatus(t, res, http.StatusForbidden)
	})

	t.Run("DeleteTarget", func(t *testing.T) {
		res := call(t, http.MethodPut, "/api/backups/panel/policy", map[string]interface{}{"targetId": nil}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		res = call(t, http.MethodPut, "/api/servers/"+ownedServer+"/backups/policy", map[string]interface{}{"targetId": nil}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		res = call(t, http.MethodDelete, fmt.Sprintf("/api/backups/targets/%d", davTargetId), nil, adminUser.Token)
		expectStatus(t, res, http.StatusNoContent)
		res = call(t, http.MethodDelete, fmt.Sprintf("/api/backups/targets/%d", davTargetId), nil, adminUser.Token)
		expectStatus(t, res, http.StatusNotFound)
	})

}
