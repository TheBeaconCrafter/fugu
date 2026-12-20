package servers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSchedulerExportAndReplace(t *testing.T) {
	dir := t.TempDir()
	old := config.ServersFolder.Value()
	_ = config.ServersFolder.Set(dir, false)
	t.Cleanup(func() { _ = config.ServersFolder.Set(old, false) })

	s := NewDefaultScheduler("srv1")
	require.NoError(t, s.Init())
	s.Start()
	t.Cleanup(func() {
		if s.IsRunning() {
			s.Stop()
		}
	})
	require.NoError(t, s.AddTask("a", pufferpanel.Task{Name: "A", CronSchedule: "0 4 * * *"}))

	exported := s.Export()
	assert.Equal(t, "A", exported.Tasks["a"].Name)
	exported.Tasks["mutated"] = pufferpanel.Task{}
	assert.Len(t, s.Tasks, 1, "Export returns a copy")

	st := SchedulerState{
		Tasks: map[string]pufferpanel.Task{
			"b": {Name: "B", CronSchedule: "*/5 * * * *", Operations: []pufferpanel.ConditionalMetadataType{{MetadataType: pufferpanel.MetadataType{Type: "command"}}}},
			"c": {Name: "C"},
		},
		Timezone: "UTC", ConcurrentLimit: 3, LimitMode: "reschedule",
	}
	require.NoError(t, s.Replace(st))
	assert.True(t, s.IsRunning(), "a running scheduler keeps running")
	assert.Len(t, s.Tasks, 2)
	assert.Equal(t, "UTC", s.Timezone)
	assert.Equal(t, uint(3), s.ConcurrentLimit)
	assert.Len(t, s.GetExecutor().Jobs(), 2, "the old jobs are gone, the new ones scheduled")

	// saved in <id>.cron
	data, err := os.ReadFile(filepath.Join(dir, "srv1.cron"))
	require.NoError(t, err)
	var saved SchedulerState
	require.NoError(t, json.Unmarshal(data, &saved))
	assert.Len(t, saved.Tasks, 2)
	assert.Equal(t, "command", saved.Tasks["b"].Operations[0].Type)

	// an invalid schedule or time zone leaves everything as it was
	assert.Error(t, s.Replace(SchedulerState{Tasks: map[string]pufferpanel.Task{"x": {CronSchedule: "not a cron"}}}))
	assert.Error(t, s.Replace(SchedulerState{Timezone: "Nowhere/City"}))
	assert.Len(t, s.Tasks, 2)
	assert.Len(t, s.GetExecutor().Jobs(), 2)

	// an empty state clears the tasks and defaults the time zone
	require.NoError(t, s.Replace(SchedulerState{}))
	assert.Empty(t, s.Tasks)
	assert.Equal(t, "Local", s.Timezone)
	assert.Empty(t, s.GetExecutor().Jobs())
}
