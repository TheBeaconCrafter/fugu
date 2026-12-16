package automations

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func exportFixtures() []*models.Automation {
	child := &models.Automation{ID: 7, Name: "Warn", Enabled: true,
		Steps: []models.AutomationStep{step(StepBroadcast, map[string]interface{}{"message": "Restart in {{minutes}} min", "vars": map[string]string{"minutes": "5"}})}}
	parent := &models.Automation{ID: 9, Name: "Nightly restart", Description: "restarts at 4", Enabled: true,
		Triggers: []models.AutomationTrigger{{Type: TriggerCron, Cron: "0 4 * * *", Timezone: "Europe/Berlin"}},
		Targets:  models.AutomationTargets{Servers: []string{"abc12345", "gone0001"}, Nodes: []uint{0}, Types: []string{"minecraft-java"}},
		Steps: []models.AutomationStep{
			step(StepRunAutomation, map[string]interface{}{"automationId": 7, "target": "current"}, func(s *models.AutomationStep) { s.Name = "warn" }),
			step(StepWait, map[string]interface{}{"duration": "1.5m"}, func(s *models.AutomationStep) { s.Timeout = "5m"; s.OnError = "continue"; s.ID = "w1" }),
			step(StepPower, map[string]interface{}{"action": "restart"}),
		},
		Options:   models.AutomationOptions{TargetMode: "parallel", MaxParallel: 3, AllowOverlap: true},
		Variables: map[string]string{"minutes": "5"},
	}
	return []*models.Automation{parent, child}
}

func TestExportAutomations(t *testing.T) {
	list := exportFixtures()
	data, err := ExportAutomations(list, map[string]string{"abc12345": "Lobby"}, map[uint]string{7: "Warn", 9: "Nightly restart"})
	require.NoError(t, err)
	out := string(data)
	for _, want := range []string{
		"apiVersion: fugu.automations/v1\nkind: AutomationList\n",
		"- id: abc12345\n          name: Lobby\n        - id: gone0001\n",
		"automation: Warn\n",
		"targetMode: parallel\n",
		"cron: 0 4 * * *\n",
	} {
		assert.Contains(t, out, want)
	}
	assert.NotContains(t, out, "automationId")

	parsed, err := ParseAutomationList(data)
	require.NoError(t, err)
	require.Len(t, parsed.Items, 2)
	order, err := parsed.ImportOrder()
	require.NoError(t, err)
	assert.Equal(t, []int{1, 0}, order, "the started automation is imported first")

	servers := map[string]string{}
	resolveServer := func(r ServerRef) (string, error) {
		servers[r.ID] = r.Name
		return r.ID, nil
	}
	resolveAutomation := func(name string) (uint, error) {
		if name == "Warn" {
			return 7, nil
		}
		return 0, errors.New("unknown")
	}
	for i, item := range parsed.Items {
		a, err := item.ToModel(resolveServer, resolveAutomation)
		require.NoError(t, err)
		require.NoError(t, Validate(a), item.Name)
		a.ID = list[i].ID
		orig := *list[i]
		orig.Steps = append([]models.AutomationStep(nil), orig.Steps...)
		require.NoError(t, Validate(&orig))
		assert.True(t, SameDefinition(&orig, a), item.Name)
	}
	assert.Equal(t, map[string]string{"abc12345": "Lobby", "gone0001": ""}, servers)

	again, err := ExportAutomations(list, map[string]string{"abc12345": "Lobby"}, map[uint]string{7: "Warn", 9: "Nightly restart"})
	require.NoError(t, err)
	assert.Equal(t, out, string(again), "export is stable")
}

func TestExportKeepsUnknownNestedID(t *testing.T) {
	a := &models.Automation{Name: "x", Steps: []models.AutomationStep{step(StepRunAutomation, map[string]interface{}{"automationId": 3, "ratio": 0.5, "big": 1e3})}}
	data, err := ExportAutomations([]*models.Automation{a}, nil, map[uint]string{})
	require.NoError(t, err)
	assert.Contains(t, string(data), "automationId: 3\n")
	assert.Contains(t, string(data), "ratio: 0.5\n")
	assert.Contains(t, string(data), "big: 1000\n")
	assert.NotContains(t, string(data), "automation: ")
}

func TestSameDefinition(t *testing.T) {
	a := &models.Automation{Name: "a", Steps: []models.AutomationStep{{Type: StepWait, Params: json.RawMessage(`{"duration": "1m", "x": 1}`)}}}
	b := &models.Automation{Name: "a", Steps: []models.AutomationStep{{Type: StepWait, Params: json.RawMessage(`{"x":1,"duration":"1m"}`)}}, Variables: map[string]string{}}
	assert.True(t, SameDefinition(a, b))
	b.Enabled = true
	assert.False(t, SameDefinition(a, b))
	b.Enabled = false
	b.Steps[0].Params = json.RawMessage(`{"duration":"2m","x":1}`)
	assert.False(t, SameDefinition(a, b))
}

func TestParseAutomationList(t *testing.T) {
	head := "apiVersion: fugu.automations/v1\nkind: AutomationList\n"
	for _, tc := range []struct {
		name, yaml, err string
	}{
		{"empty", "", "is empty"},
		{"version", "apiVersion: v2\nkind: AutomationList\n", "apiVersion: must be fugu.automations/v1"},
		{"kind", "apiVersion: fugu.automations/v1\nkind: Network\n", "kind: must be AutomationList"},
		{"unknown field", head + "items:\n  - name: a\n    steps: []\n    colour: red\n", "field colour not found"},
		{"two docs", head + "items: []\n---\nx: 1\n", "single document"},
		{"no name", head + "items:\n  - steps: []\n", "items[0].name: is required"},
		{"duplicate", head + "items:\n  - name: a\n    steps: []\n  - name: ' a'\n    steps: []\n", "items[1].name: is used twice"},
		{"empty server ref", head + "items:\n  - name: a\n    steps: []\n    targets:\n      servers: [{}]\n", "items[0].targets.servers[0]: needs an id or a name"},
		{"syntax", head + "items: [\n", "did not find expected"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseAutomationList([]byte(tc.yaml))
			require.Error(t, err)
			assert.Contains(t, errText(err), tc.err)
		})
	}

	l, err := ParseAutomationList([]byte(head + "items: []\n"))
	require.NoError(t, err)
	assert.Empty(t, l.Items)

	big := strings.Repeat("#", MaxImportSize+1)
	_, err = ParseAutomationList([]byte(big))
	assert.Error(t, err)
}

func TestImportOrderCycle(t *testing.T) {
	l := &AutomationList{Items: []ListItem{
		{Name: "a", Steps: []ListStep{{Type: StepRunAutomation, Automation: "b"}}},
		{Name: "b", Steps: []ListStep{{Type: StepRunAutomation, Automation: "a"}}},
		{Name: "c", Steps: []ListStep{{Type: StepRunAutomation, Automation: "elsewhere"}}},
	}}
	_, err := l.ImportOrder()
	assert.ErrorContains(t, err, "cycle")
	l.Items = l.Items[2:]
	order, err := l.ImportOrder()
	require.NoError(t, err)
	assert.Equal(t, []int{0}, order)
}

func TestToModelErrors(t *testing.T) {
	ok := func(r ServerRef) (string, error) { return r.ID, nil }
	none := func(string) (uint, error) { return 0, fmt.Errorf("unknown automation") }
	item := ListItem{Name: "a", Steps: []ListStep{{Type: StepWait, Automation: "b"}}}
	_, err := item.ToModel(ok, none)
	assert.ErrorContains(t, err, "only run-automation steps")
	item.Steps[0].Type = StepRunAutomation
	_, err = item.ToModel(ok, none)
	assert.ErrorContains(t, err, "unknown automation")
	item.Targets.Servers = []ServerRef{{Name: "x"}}
	_, err = item.ToModel(func(ServerRef) (string, error) { return "", errors.New("unknown server") }, none)
	assert.ErrorContains(t, err, "unknown server")
}

func errText(err error) string {
	var pe interface{ GetMessage() string }
	if errors.As(err, &pe) {
		return pe.GetMessage()
	}
	return err.Error()
}
