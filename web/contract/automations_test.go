package contract

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/automations"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
)

var automationShape = shape{
	"id":          "number",
	"name":        "string",
	"description": "string",
	"enabled":     "bool",
	"triggers":    "array",
	"targets":     "object",
	"steps":       "array",
	"options":     "object",
	"variables":   "object",
	"ownerId":     "number",
	"createdAt":   "string",
	"updatedAt":   "string",
	"nextRunAt":   "string|null",
	"running":     "bool",
}

var automationStepShape = shape{
	"id":      "?string",
	"type":    "string",
	"name":    "?string",
	"timeout": "?string",
	"onError": "?string",
	"params":  "?object",
}

var automationRunShape = shape{
	"id":             "string",
	"automationId":   "number",
	"automationName": "string",
	"trigger":        "string",
	"triggeredBy":    "number|null",
	"parentRunId":    "string|null",
	"status":         "string",
	"error":          "string",
	"createdAt":      "string",
	"startedAt":      "string|null",
	"finishedAt":     "string|null",
}

var automationRunTargetShape = shape{
	"serverId":   "string",
	"serverName": "string",
	"status":     "string",
	"steps":      "array",
}

var automationRunStepShape = shape{
	"index":            "number",
	"type":             "string",
	"name":             "string",
	"status":           "string",
	"error":            "string",
	"logs":             "array",
	"startedAt":        "string|null",
	"finishedAt":       "string|null",
	"continuedOnError": "bool",
}

// instantClock makes waits in automations return immediately.
type instantClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *instantClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *instantClock) Sleep(ctx context.Context, d time.Duration) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
	return nil
}

// fakeServers stands in for the daemons: it records commands and power actions.
type fakeServers struct {
	mu       sync.Mutex
	running  map[string]bool
	commands []string
	entered  chan struct{}
}

func (f *fakeServers) SendCommand(ctx context.Context, t *automations.Target, command string) error {
	if command == "block" {
		f.entered <- struct{}{}
		<-ctx.Done()
		return context.Cause(ctx)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commands = append(f.commands, t.ID+": "+command)
	return nil
}

func (f *fakeServers) Power(_ context.Context, t *automations.Target, action string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commands = append(f.commands, t.ID+": power "+action)
	f.running[t.ID] = action == "start" || action == "restart"
	return nil
}

func (f *fakeServers) Status(_ context.Context, t *automations.Target) (automations.ServerStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return automations.ServerStatus{Running: f.running[t.ID]}, nil
}

func (f *fakeServers) Query(context.Context, *automations.Target) (automations.QueryResult, error) {
	return automations.QueryResult{}, nil
}

func (f *fakeServers) CreateBackup(_ context.Context, t *automations.Target, name string) (string, error) {
	return t.ID + ".tar.gz", nil
}

var automationUsers int

// newAutomationsUser creates a user holding the automation scopes and the given scopes on ownedServer.
func newAutomationsUser(t *testing.T, name string, serverScopes []*scopes.Scope) *fixture {
	t.Helper()
	db, err := database.GetConnection()
	if err != nil {
		t.Fatal(err)
	}
	automationUsers++
	name = fmt.Sprintf("%s%d", name, automationUsers)
	f := &fixture{User: &models.User{Username: name, Email: name + "@contract.test"}, Password: name + "-pw"}
	if err = f.User.SetPassword(f.Password); err != nil {
		t.Fatal(err)
	}
	if err = db.Create(f.User).Error; err != nil {
		t.Fatal(err)
	}
	global := []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeAutomationsView, scopes.ScopeAutomationsEdit, scopes.ScopeAutomationsRun}
	if err = db.Create(&models.Permissions{UserId: &f.User.ID, Scopes: global}).Error; err != nil {
		t.Fatal(err)
	}
	owned := ownedServer
	if err = db.Create(&models.Permissions{UserId: &f.User.ID, ServerIdentifier: &owned, Scopes: serverScopes}).Error; err != nil {
		t.Fatal(err)
	}
	ss := &services.Session{DB: db}
	if f.Token, err = ss.CreateForUser(f.User); err != nil {
		t.Fatal(err)
	}
	return f
}

func startTestEngine(t *testing.T) *fakeServers {
	t.Helper()
	db, err := database.GetConnection()
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeServers{running: map[string]bool{ownedServer: true, otherServer: true}, entered: make(chan struct{}, 10)}
	e := automations.NewEngine(automations.Options{
		DB:         db,
		Controller: fake,
		Backups:    fake,
		Clock:      &instantClock{now: time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)},
	})
	if err = e.Start(); err != nil {
		t.Fatal(err)
	}
	automations.SetDefault(e)
	t.Cleanup(func() {
		e.Stop()
		automations.SetDefault(nil)
	})
	return fake
}

func waitRun(t *testing.T, runId string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := automations.Default().Wait(ctx, runId); err != nil {
		t.Fatalf("run %s did not finish: %s", runId, err)
	}
}

func restartTemplateBody(t *testing.T, servers ...string) map[string]interface{} {
	t.Helper()
	tmpl := automations.GetTemplate("restart-with-warning")
	if tmpl == nil {
		t.Fatal("restart-with-warning template missing")
	}
	tmpl.Automation.Targets.Servers = servers
	data, err := json.Marshal(tmpl.Automation)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]interface{}
	if err = json.Unmarshal(data, &body); err != nil {
		t.Fatal(err)
	}
	return body
}

func commandAutomation(name string, servers []string, commands ...string) map[string]interface{} {
	return map[string]interface{}{
		"name":    name,
		"targets": map[string]interface{}{"servers": servers},
		"steps":   []interface{}{map[string]interface{}{"type": "command", "params": map[string]interface{}{"commands": commands}}},
	}
}

func TestContractAutomationsScopes(t *testing.T) {
	for _, path := range []struct{ method, path string }{
		{http.MethodGet, "/api/automations"},
		{http.MethodPost, "/api/automations"},
		{http.MethodGet, "/api/automations/schema"},
		{http.MethodGet, "/api/automations/templates"},
		{http.MethodGet, "/api/automations/runs"},
		{http.MethodGet, "/api/automations/1"},
		{http.MethodPut, "/api/automations/1"},
		{http.MethodDelete, "/api/automations/1"},
		{http.MethodPost, "/api/automations/1/run"},
		{http.MethodGet, "/api/automations/1/runs"},
		{http.MethodGet, "/api/automations/runs/0b7c1f5e-1a2b-4c3d-8e9f-0123456789ab"},
		{http.MethodPost, "/api/automations/runs/0b7c1f5e-1a2b-4c3d-8e9f-0123456789ab/cancel"},
	} {
		t.Run(path.method+" "+path.path, func(t *testing.T) {
			expectStatus(t, call(t, path.method, path.path, nil, ""), http.StatusUnauthorized)
			expectStatus(t, call(t, path.method, path.path, nil, loginOnlyUser.Token), http.StatusForbidden)
			expectStatus(t, call(t, path.method, path.path, nil, serverUser.Token), http.StatusForbidden)
		})
	}
}

func TestContractAutomationsMeta(t *testing.T) {
	t.Run("Schema", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/automations/schema", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		assertShape(t, "$", body, shape{
			"stepTypes":              "array",
			"commonStepSchema":       "object",
			"triggerTypes":           "array",
			"events":                 "array",
			"onErrorPolicies":        "array",
			"targetModes":            "array",
			"variables":              "array",
			"broadcastFormats":       "array",
			"defaultBroadcastFormat": "string",
			"limits":                 "object",
		})
		assertShape(t, "$.limits", asObject(t, "$.limits", body["limits"]), shape{
			"maxSteps": "number", "maxTriggers": "number", "maxServers": "number",
			"maxNestingDepth": "number", "maxStepDuration": "string", "maxVariables": "number",
		})
		types := map[string]bool{}
		for i, st := range asArray(t, "$.stepTypes", body["stepTypes"]) {
			path := fmt.Sprintf("$.stepTypes[%d]", i)
			obj := asObject(t, path, st)
			assertShape(t, path, obj, shape{
				"type": "string", "name": "string", "description": "string", "category": "string",
				"defaultTimeout": "string", "schema": "object", "scopes": "array",
			})
			types[obj["type"].(string)] = true
		}
		for _, k := range []string{"command", "broadcast", "wait", "waitUntil", "power", "backup", "condition", "runAutomation"} {
			if !types[k] {
				t.Errorf("step type %q missing", k)
			}
		}
		for i, ev := range asArray(t, "$.events", body["events"]) {
			assertShape(t, fmt.Sprintf("$.events[%d]", i), asObject(t, "", ev), shape{"name": "string", "description": "string"})
		}
	})

	t.Run("Templates", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/automations/templates", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		found := false
		for i, v := range expectArray(t, res) {
			path := fmt.Sprintf("$[%d]", i)
			obj := asObject(t, path, v)
			assertShape(t, path, obj, shape{"key": "string", "name": "string", "description": "string", "automation": "object"})
			if obj["key"] == "restart-with-warning" {
				found = true
			}
		}
		if !found {
			t.Error("restart-with-warning template missing")
		}
	})
}

func TestContractAutomationsCRUD(t *testing.T) {
	var id int64

	t.Run("Create", func(t *testing.T) {
		res := call(t, http.MethodPost, "/api/automations", restartTemplateBody(t, ownedServer), adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		assertShape(t, "$", body, automationShape)
		for i, s := range asArray(t, "$.steps", body["steps"]) {
			assertShape(t, fmt.Sprintf("$.steps[%d]", i), asObject(t, "", s), automationStepShape)
		}
		assertNumber(t, "$.ownerId", body["ownerId"], int64(adminUser.User.ID))
		n, err := body["id"].(json.Number).Int64()
		if err != nil || n == 0 {
			t.Fatalf("$.id: %v", body["id"])
		}
		id = n
		if body["nextRunAt"] != nil {
			t.Errorf("$.nextRunAt: expected null without cron trigger, got %v", body["nextRunAt"])
		}
	})
	if id == 0 {
		t.FailNow()
	}
	path := fmt.Sprintf("/api/automations/%d", id)

	t.Run("Get", func(t *testing.T) {
		res := call(t, http.MethodGet, path, nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		assertShape(t, "$", body, automationShape)
		if body["name"] != "Restart with warning" {
			t.Errorf("$.name: %v", body["name"])
		}
	})

	t.Run("List", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/automations", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		found := false
		for i, v := range expectArray(t, res) {
			obj := asObject(t, fmt.Sprintf("$[%d]", i), v)
			assertShape(t, fmt.Sprintf("$[%d]", i), obj, automationShape)
			if n, _ := obj["id"].(json.Number).Int64(); n == id {
				found = true
			}
		}
		if !found {
			t.Error("created automation not listed")
		}
	})

	t.Run("Update", func(t *testing.T) {
		body := restartTemplateBody(t, ownedServer)
		body["name"] = "Nightly restart"
		body["enabled"] = true
		body["triggers"] = []interface{}{map[string]interface{}{"type": "cron", "cron": "0 4 * * *", "timezone": "UTC"}}
		res := call(t, http.MethodPut, path, body, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		obj := expectObject(t, res)
		assertShape(t, "$", obj, automationShape)
		if obj["name"] != "Nightly restart" || obj["enabled"] != true {
			t.Errorf("update not applied: %v / %v", obj["name"], obj["enabled"])
		}
		if obj["nextRunAt"] == nil {
			t.Error("$.nextRunAt: expected a time for an enabled cron automation")
		}
	})

	t.Run("Invalid", func(t *testing.T) {
		cases := []struct {
			name   string
			body   interface{}
			status int
			code   string
		}{
			{"no steps", map[string]interface{}{"name": "x", "steps": []interface{}{}}, http.StatusBadRequest, "ErrAutomationInvalid"},
			{"unknown step type", map[string]interface{}{"name": "x", "steps": []interface{}{map[string]interface{}{"type": "rm -rf"}}}, http.StatusBadRequest, "ErrAutomationInvalid"},
			{"unknown param", map[string]interface{}{"name": "x", "steps": []interface{}{map[string]interface{}{"type": "wait", "params": map[string]interface{}{"duration": "1s", "typo": 1}}}}, http.StatusBadRequest, "ErrAutomationInvalid"},
			{"bad cron", map[string]interface{}{"name": "x", "triggers": []interface{}{map[string]interface{}{"type": "cron", "cron": "every day"}}, "steps": []interface{}{map[string]interface{}{"type": "wait", "params": map[string]interface{}{"duration": "1s"}}}}, http.StatusBadRequest, "ErrAutomationInvalid"},
			{"line break in command", commandAutomation("x", []string{ownedServer}, "say hi\nstop"), http.StatusBadRequest, "ErrAutomationInvalid"},
			{"unknown server", commandAutomation("x", []string{"nosuch01"}, "say hi"), http.StatusBadRequest, "ErrAutomationInvalid"},
			{"path in server id", commandAutomation("x", []string{"../../etc"}, "say hi"), http.StatusBadRequest, "ErrAutomationInvalid"},
			{"unknown node", map[string]interface{}{"name": "x", "targets": map[string]interface{}{"nodes": []int{99999}}, "steps": []interface{}{map[string]interface{}{"type": "wait", "params": map[string]interface{}{"duration": "1s"}}}}, http.StatusBadRequest, "ErrAutomationInvalid"},
			{"unknown nested automation", map[string]interface{}{"name": "x", "steps": []interface{}{map[string]interface{}{"type": "runAutomation", "params": map[string]interface{}{"automationId": 99999}}}}, http.StatusBadRequest, "ErrAutomationInvalid"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				res := call(t, http.MethodPost, "/api/automations", tc.body, adminUser.Token)
				expectStatus(t, res, tc.status)
				assertErrorBody(t, res, tc.code)
			})
		}
		res := call(t, http.MethodPut, path, map[string]interface{}{"name": "", "steps": []interface{}{}}, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)
		assertErrorBody(t, res, "ErrAutomationInvalid")
	})

	t.Run("UnknownIs404", func(t *testing.T) {
		for _, p := range []string{"/api/automations/99999", "/api/automations/abc", "/api/automations/99999/runs"} {
			expectStatus(t, call(t, http.MethodGet, p, nil, adminUser.Token), http.StatusNotFound)
		}
		expectStatus(t, call(t, http.MethodGet, "/api/automations/runs/not-a-uuid", nil, adminUser.Token), http.StatusNotFound)
		expectStatus(t, call(t, http.MethodGet, "/api/automations/runs/0b7c1f5e-1a2b-4c3d-8e9f-0123456789ab", nil, adminUser.Token), http.StatusNotFound)
	})

	t.Run("RunWithoutEngine", func(t *testing.T) {
		res := call(t, http.MethodPost, path+"/run", nil, adminUser.Token)
		expectStatus(t, res, http.StatusServiceUnavailable)
		assertErrorBody(t, res, "ErrAutomationEngineUnavailable")
	})

	t.Run("Delete", func(t *testing.T) {
		expectStatus(t, call(t, http.MethodDelete, path, nil, adminUser.Token), http.StatusNoContent)
		expectStatus(t, call(t, http.MethodGet, path, nil, adminUser.Token), http.StatusNotFound)
		expectStatus(t, call(t, http.MethodDelete, path, nil, adminUser.Token), http.StatusNotFound)
	})
}

func TestContractAutomationsRuns(t *testing.T) {
	fake := startTestEngine(t)

	res := call(t, http.MethodPost, "/api/automations", restartTemplateBody(t, ownedServer), adminUser.Token)
	expectStatus(t, res, http.StatusOK)
	id, _ := expectObject(t, res)["id"].(json.Number).Int64()
	path := fmt.Sprintf("/api/automations/%d", id)
	defer call(t, http.MethodDelete, path, nil, adminUser.Token)

	var runId string
	t.Run("RunNow", func(t *testing.T) {
		res := call(t, http.MethodPost, path+"/run", map[string]interface{}{"variables": map[string]string{"minutes": "5"}}, adminUser.Token)
		expectStatus(t, res, http.StatusAccepted)
		body := expectObject(t, res)
		assertShape(t, "$", body, automationRunShape)
		assertNumber(t, "$.triggeredBy", body["triggeredBy"], int64(adminUser.User.ID))
		if body["trigger"] != "manual" {
			t.Errorf("$.trigger: %v", body["trigger"])
		}
		runId = body["id"].(string)
		waitRun(t, runId)
	})
	if runId == "" {
		t.FailNow()
	}

	t.Run("Detail", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/automations/runs/"+runId, nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		s := shape{"targets": "array"}
		for k, v := range automationRunShape {
			s[k] = v
		}
		assertShape(t, "$", body, s)
		if body["status"] != models.AutomationStatusSucceeded {
			t.Fatalf("$.status: %v (%v)", body["status"], body["error"])
		}
		targets := asArray(t, "$.targets", body["targets"])
		if len(targets) != 1 {
			t.Fatalf("expected 1 target, got %d", len(targets))
		}
		target := asObject(t, "$.targets[0]", targets[0])
		assertShape(t, "$.targets[0]", target, automationRunTargetShape)
		steps := asArray(t, "$.targets[0].steps", target["steps"])
		if len(steps) != 8 {
			t.Fatalf("expected 8 steps, got %d", len(steps))
		}
		for i, st := range steps {
			p := fmt.Sprintf("$.targets[0].steps[%d]", i)
			obj := asObject(t, p, st)
			assertShape(t, p, obj, automationRunStepShape)
			if obj["status"] != models.AutomationStatusSucceeded {
				t.Errorf("%s.status: %v", p, obj["status"])
			}
		}
		fake.mu.Lock()
		got := strings.Join(fake.commands, "\n")
		fake.mu.Unlock()
		want := strings.Join([]string{
			ownedServer + ": say Server restarting in 5 minutes",
			ownedServer + ": say Server restarting in 1 minute",
			ownedServer + ": power stop",
			ownedServer + ": power start",
		}, "\n")
		if got != want {
			t.Errorf("commands:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("Lists", func(t *testing.T) {
		for _, p := range []string{path + "/runs?page=1&limit=10", "/api/automations/runs", "/api/automations/runs?status=succeeded"} {
			res := call(t, http.MethodGet, p, nil, adminUser.Token)
			expectStatus(t, res, http.StatusOK)
			body := expectObject(t, res)
			assertShape(t, "$", body, shape{"runs": "array", "paging": "object"})
			assertShape(t, "$.paging", asObject(t, "$.paging", body["paging"]), shape{"page": "number", "size": "number", "total": "number"})
			runs := asArray(t, "$.runs", body["runs"])
			if len(runs) == 0 {
				t.Fatalf("%s: no runs", p)
			}
			for i, r := range runs {
				assertShape(t, fmt.Sprintf("$.runs[%d]", i), asObject(t, "", r), automationRunShape)
			}
		}
		expectStatus(t, call(t, http.MethodGet, "/api/automations/runs?status=bogus", nil, adminUser.Token), http.StatusBadRequest)
	})

	t.Run("InvalidRunRequest", func(t *testing.T) {
		res := call(t, http.MethodPost, path+"/run", map[string]interface{}{"servers": []string{"../x"}}, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)
		assertErrorBody(t, res, "ErrAutomationInvalid")
	})

	t.Run("CancelAndConflict", func(t *testing.T) {
		res := call(t, http.MethodPost, "/api/automations", commandAutomation("blocking", []string{ownedServer}, "block"), adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		bid, _ := expectObject(t, res)["id"].(json.Number).Int64()
		bpath := fmt.Sprintf("/api/automations/%d", bid)
		defer call(t, http.MethodDelete, bpath, nil, adminUser.Token)

		res = call(t, http.MethodPost, bpath+"/run", nil, adminUser.Token)
		expectStatus(t, res, http.StatusAccepted)
		run := expectObject(t, res)["id"].(string)
		select {
		case <-fake.entered:
		case <-time.After(10 * time.Second):
			t.Fatal("blocking command never started")
		}

		running := expectObject(t, call(t, http.MethodGet, bpath, nil, adminUser.Token))
		if running["running"] != true {
			t.Errorf("$.running: expected true while a run is active")
		}
		res = call(t, http.MethodPost, bpath+"/run", nil, adminUser.Token)
		expectStatus(t, res, http.StatusConflict)
		assertErrorBody(t, res, "ErrAutomationRunning")

		expectStatus(t, call(t, http.MethodPost, "/api/automations/runs/"+run+"/cancel", nil, adminUser.Token), http.StatusNoContent)
		waitRun(t, run)
		detail := expectObject(t, call(t, http.MethodGet, "/api/automations/runs/"+run, nil, adminUser.Token))
		if detail["status"] != models.AutomationStatusCancelled {
			t.Errorf("$.status: expected cancelled, got %v", detail["status"])
		}
		res = call(t, http.MethodPost, "/api/automations/runs/"+run+"/cancel", nil, adminUser.Token)
		expectStatus(t, res, http.StatusConflict)
		assertErrorBody(t, res, "ErrRunNotActive")
	})
}

func TestContractAutomationsPermissions(t *testing.T) {
	startTestEngine(t)
	user := newAutomationsUser(t, "contractautomations", []*scopes.Scope{scopes.ScopeServerView, scopes.ScopeServerSendCommand})

	res := call(t, http.MethodPost, "/api/automations", commandAutomation("admin only", []string{otherServer}, "say hi"), adminUser.Token)
	expectStatus(t, res, http.StatusOK)
	adminId, _ := expectObject(t, res)["id"].(json.Number).Int64()
	defer call(t, http.MethodDelete, fmt.Sprintf("/api/automations/%d", adminId), nil, adminUser.Token)

	t.Run("OthersAutomationsAreInvisible", func(t *testing.T) {
		p := fmt.Sprintf("/api/automations/%d", adminId)
		for _, r := range []struct{ method, path string }{
			{http.MethodGet, p}, {http.MethodPut, p}, {http.MethodDelete, p}, {http.MethodPost, p + "/run"}, {http.MethodGet, p + "/runs"},
		} {
			var body interface{}
			if r.method == http.MethodPut {
				body = commandAutomation("steal", []string{ownedServer}, "say hi")
			}
			expectStatus(t, call(t, r.method, r.path, body, user.Token), http.StatusNotFound)
		}
		list := expectArray(t, call(t, http.MethodGet, "/api/automations", nil, user.Token))
		if len(list) != 0 {
			t.Errorf("expected no visible automations, got %d", len(list))
		}
	})

	t.Run("TargetChecks", func(t *testing.T) {
		res := call(t, http.MethodPost, "/api/automations", commandAutomation("other", []string{otherServer}, "say hi"), user.Token)
		expectStatus(t, res, http.StatusBadRequest)
		assertErrorBody(t, res, "ErrAutomationInvalid")

		power := map[string]interface{}{
			"name":    "power",
			"targets": map[string]interface{}{"servers": []string{ownedServer}},
			"steps":   []interface{}{map[string]interface{}{"type": "power", "params": map[string]interface{}{"action": "stop"}}},
		}
		res = call(t, http.MethodPost, "/api/automations", power, user.Token)
		expectStatus(t, res, http.StatusForbidden)
		assertErrorBody(t, res, "ErrAutomationTargetPermission")

		nested := map[string]interface{}{
			"name":  "nested",
			"steps": []interface{}{map[string]interface{}{"type": "runAutomation", "params": map[string]interface{}{"automationId": adminId}}},
		}
		res = call(t, http.MethodPost, "/api/automations", nested, user.Token)
		expectStatus(t, res, http.StatusBadRequest)
		assertErrorBody(t, res, "ErrAutomationInvalid")
	})

	t.Run("AllTargetsOnlyCoverVisibleServers", func(t *testing.T) {
		body := map[string]interface{}{
			"name":    "everything",
			"targets": map[string]interface{}{"all": true},
			"steps":   []interface{}{map[string]interface{}{"type": "command", "params": map[string]interface{}{"commands": []string{"say {{server.name}}"}}}},
		}
		res := call(t, http.MethodPost, "/api/automations", body, user.Token)
		expectStatus(t, res, http.StatusOK)
		obj := expectObject(t, res)
		assertNumber(t, "$.ownerId", obj["ownerId"], int64(user.User.ID))
		id, _ := obj["id"].(json.Number).Int64()
		p := fmt.Sprintf("/api/automations/%d", id)
		defer call(t, http.MethodDelete, p, nil, user.Token)

		res = call(t, http.MethodPost, p+"/run", nil, user.Token)
		expectStatus(t, res, http.StatusAccepted)
		runId := expectObject(t, res)["id"].(string)
		waitRun(t, runId)

		detail := expectObject(t, call(t, http.MethodGet, "/api/automations/runs/"+runId, nil, user.Token))
		targets := asArray(t, "$.targets", detail["targets"])
		if len(targets) != 1 || asObject(t, "$.targets[0]", targets[0])["serverId"] != ownedServer {
			t.Fatalf("expected only %s as target, got %v", ownedServer, targets)
		}
		if detail["status"] != models.AutomationStatusSucceeded {
			t.Errorf("$.status: %v (%v)", detail["status"], detail["error"])
		}

		runs := asArray(t, "$.runs", expectObject(t, call(t, http.MethodGet, "/api/automations/runs", nil, user.Token))["runs"])
		for i, r := range runs {
			if n, _ := asObject(t, fmt.Sprintf("$.runs[%d]", i), r)["automationId"].(json.Number).Int64(); n != id {
				t.Errorf("$.runs[%d]: run of automation %d is not visible to this user", i, n)
			}
		}
	})
}
