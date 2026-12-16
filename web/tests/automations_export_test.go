package tests

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/web/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAutomationExportImport(t *testing.T) {
	admin, err := createSessionAdmin()
	require.NoError(t, err)
	db, err := database.GetConnection()
	require.NoError(t, err)
	user, err := createSession(db, loginNoAdminWithServersUser)
	require.NoError(t, err)

	for _, s := range []*models.Server{
		{Identifier: "autoexp1", Name: "AutoExpLobby", Type: "minecraft-java"},
		{Identifier: "autoexp2", Name: "AutoExpTwin", Type: "minecraft-java"},
		{Identifier: "autoexp3", Name: "AutoExpTwin", Type: "minecraft-java"},
	} {
		require.NoError(t, db.Create(s).Error)
	}
	t.Cleanup(func() {
		db.Where("identifier LIKE ?", "autoexp%").Delete(&models.Server{})
		db.Where("name LIKE ?", "Exp %").Delete(&models.Automation{})
	})

	create := func(body map[string]any) models.AutomationView {
		res := CallAPI("POST", "/api/automations", body, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var v models.AutomationView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &v))
		return v
	}
	warn := create(map[string]any{"name": "Exp Warn", "steps": []any{map[string]any{"type": "broadcast", "params": map[string]any{"message": "Restart soon"}}}})
	nightly := create(map[string]any{"name": "Exp Nightly", "enabled": false, "description": "restart",
		"triggers": []any{map[string]any{"type": "cron", "cron": "0 4 * * *"}},
		"targets":  map[string]any{"servers": []string{"autoexp1"}},
		"steps": []any{
			map[string]any{"type": "runAutomation", "params": map[string]any{"automationId": warn.ID, "target": "current"}},
			map[string]any{"type": "wait", "params": map[string]any{"duration": "30s"}},
		}})

	importYAML := func(yaml string, dryRun bool, token string) (*api.AutomationImportResult, int, string) {
		res := CallAPI("POST", "/api/automations/import", map[string]any{"yaml": yaml, "dryRun": dryRun}, token)
		if res.Code != http.StatusOK {
			return nil, res.Code, res.Body.String()
		}
		out := &api.AutomationImportResult{}
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), out))
		return out, res.Code, res.Body.String()
	}
	countExp := func() int64 {
		var n int64
		db.Model(&models.Automation{}).Where("name LIKE ?", "Exp %").Count(&n)
		return n
	}

	var exported string
	t.Run("Export", func(t *testing.T) {
		ids := strconv.Itoa(int(nightly.ID)) + "," + strconv.Itoa(int(warn.ID))
		res := CallAPI("GET", "/api/automations/export?download&ids="+ids, nil, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		assert.Equal(t, "application/yaml; charset=utf-8", res.Header().Get("Content-Type"))
		assert.Contains(t, res.Header().Get("Content-Disposition"), "fugu-automations.yaml")
		exported = res.Body.String()
		assert.Contains(t, exported, "kind: AutomationList")
		assert.Contains(t, exported, "- id: autoexp1\n          name: AutoExpLobby\n")
		assert.Contains(t, exported, "automation: Exp Warn\n")
		assert.Less(t, strings.Index(exported, "Exp Nightly"), strings.Index(exported, "name: Exp Warn"), "keeps the requested order")

		res = CallAPI("GET", "/api/automations/export", nil, admin)
		require.Equal(t, http.StatusOK, res.Code)
		assert.Contains(t, res.Body.String(), "Exp Warn")

		assert.Equal(t, http.StatusBadRequest, CallAPI("GET", "/api/automations/export?ids=x", nil, admin).Code)
		assert.Equal(t, http.StatusNotFound, CallAPI("GET", "/api/automations/export?ids=99999", nil, admin).Code)
		//not the owner: the automation is invisible
		res = CallAPI("GET", "/api/automations/export?ids="+strconv.Itoa(int(warn.ID)), nil, user)
		assert.Contains(t, []int{http.StatusForbidden, http.StatusNotFound}, res.Code)
	})

	t.Run("ReimportUnchanged", func(t *testing.T) {
		out, code, body := importYAML(exported, false, admin)
		require.Equal(t, http.StatusOK, code, body)
		require.Len(t, out.Items, 2)
		assert.Equal(t, "unchanged", out.Items[0].Action, body)
		assert.Equal(t, nightly.ID, out.Items[0].ID)
		assert.Equal(t, "unchanged", out.Items[1].Action)
	})

	t.Run("DryRunAndApply", func(t *testing.T) {
		changed := strings.Replace(exported, "duration: 30s", "duration: 45s", 1)
		changed = strings.Replace(changed, "name: Exp Warn", "name: Exp Warn2", 1)
		changed = strings.Replace(changed, "automation: Exp Warn\n", "automation: Exp Warn2\n", 1)
		changed = strings.Replace(changed, "- id: autoexp1\n", "- id: gone9999\n", 1)
		before := countExp()

		out, code, body := importYAML(changed, true, admin)
		require.Equal(t, http.StatusOK, code, body)
		assert.True(t, out.DryRun)
		assert.Equal(t, "update", out.Items[0].Action)
		assert.Contains(t, strings.Join(out.Items[0].Notes, " "), "by name")
		assert.Equal(t, "create", out.Items[1].Action)
		assert.Zero(t, out.Items[1].ID)
		assert.Equal(t, before, countExp(), "dry run saves nothing")

		out, code, body = importYAML(changed, false, admin)
		require.Equal(t, http.StatusOK, code, body)
		require.NotZero(t, out.Items[1].ID)
		assert.Equal(t, before+1, countExp())
		res := CallAPI("GET", "/api/automations/"+strconv.Itoa(int(nightly.ID)), nil, admin)
		var v models.AutomationView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &v))
		assert.Equal(t, []string{"autoexp1"}, v.Targets.Servers)
		assert.JSONEq(t, `{"automationId":`+strconv.Itoa(int(out.Items[1].ID))+`,"target":"current"}`, string(v.Steps[0].Params))
		assert.JSONEq(t, `{"duration":"45s"}`, string(v.Steps[1].Params))
	})

	t.Run("Errors", func(t *testing.T) {
		head := "apiVersion: fugu.automations/v1\nkind: AutomationList\nitems:\n"
		before := countExp()
		for _, tc := range []struct{ yaml, want string }{
			{"kind: x\n", "apiVersion"},
			{head + "  - name: Exp New\n    steps: [{type: nope}]\n", "items[0].steps[0].type"},
			{head + "  - name: Exp New\n    steps: [{type: wait, params: {duration: 1s}}]\n    targets: {servers: [{name: AutoExpTwin}]}\n", "2 servers are named"},
			{head + "  - name: Exp New\n    steps: [{type: wait, params: {duration: 1s}}]\n    targets: {servers: [{id: nope1234}]}\n", "unknown server"},
			{head + "  - name: Exp New\n    steps: [{type: runAutomation, automation: Missing}]\n", "unknown automation"},
			//the first item is valid, the second fails: nothing is saved
			{head + "  - name: Exp Fine\n    steps: [{type: wait, params: {duration: 1s}}]\n  - name: Exp Bad\n    steps: []\n    triggers: [{type: cron, cron: nope}]\n", "items[1].triggers[0].cron"},
		} {
			_, code, body := importYAML(tc.yaml, false, admin)
			assert.Equal(t, http.StatusBadRequest, code, tc.yaml)
			assert.Contains(t, body, tc.want, tc.yaml)
		}
		assert.Equal(t, before, countExp())

		res := CallAPIRaw("POST", "/api/automations/import", []byte("{"), admin)
		assert.Equal(t, http.StatusBadRequest, res.Code)
	})

	t.Run("NeedsEditScope", func(t *testing.T) {
		_, code, _ := importYAML("apiVersion: fugu.automations/v1\nkind: AutomationList\nitems: []\n", false, user)
		assert.Equal(t, http.StatusForbidden, code)
	})
}
