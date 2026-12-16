package network_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// keepAction plans one step per server and returns the undo data given for the server, like a software upgrade
// (fileUndo) or a config apply (configUndo) does.
type keepAction struct{ undo map[string]string }

func (keepAction) Name() string { return "finalize-test" }

func (a keepAction) Plan(_ context.Context, _ *network.Env, raw json.RawMessage) (*network.Plan, error) {
	var req struct {
		Servers []string `json:"servers"`
	}
	_ = json.Unmarshal(raw, &req)
	p := &network.Plan{}
	for _, s := range req.Servers {
		p.Steps = append(p.Steps, network.PlanStep{ServerID: s, Name: "change " + s})
	}
	return p, nil
}

func (a keepAction) RunStep(_ context.Context, _ *network.Env, run *network.StepRun) (json.RawMessage, error) {
	if u := a.undo[run.Step.ServerID]; u != "" {
		return json.RawMessage(u), nil
	}
	return nil, nil
}

func (keepAction) UndoStep(context.Context, *network.Env, *network.StepRun, json.RawMessage) error {
	return nil
}

func TestFinalizeJob(t *testing.T) {
	env := networktest.NewEnv(t)
	files := env.Files
	stamp := ".fugu/previous/20261217-100000"
	files.Put("srv1", "server.jar", "new")
	files.Put("srv1", stamp+"/server.jar", "old jar")
	files.Put("srv1", stamp+"/keep.txt", "someone else's file in the same run folder")
	files.Put("srv1", "server.properties", "motd=keep")
	files.Put("srv2", stamp+"-job1/config/paper-global.yml", "old config")
	files.Put("srv2", ".fugu/previous/stray.txt", "not a run folder")
	files.Put("srv3", stamp+"/plugins/Old.jar", "old plugin")

	network.RegisterAction(keepAction{undo: map[string]string{
		// a software upgrade; the hostile entries must never be deleted
		"srv1": `{"serverId":"srv1","moves":[{"from":"` + stamp + `/server.jar","to":"server.jar"},` +
			`{"from":"server.properties","to":"x"},{"from":".fugu/previous/../server.properties","to":"x"},` +
			`{"from":"../../etc/passwd","to":"x"}],"policy":"none"}`,
		// a config apply
		"srv2": `{"files":[{"path":"config/paper-global.yml","backup":"` + stamp + `-job1/config/paper-global.yml","afterHash":"x"},` +
			`{"path":"new.yml","created":true,"afterHash":"y"},{"path":"s","backup":".fugu/previous/stray.txt","afterHash":"z"}]}`,
		"srv3": `{"serverId":"srv3","moves":[{"from":"` + stamp + `/plugins/Old.jar","to":"plugins/Old.jar"}]}`,
		// srv4 keeps no files (like an access change): finalize only drops its rollback
		"srv4": `{"kind":"guard","data":{}}`,
	}})
	runner := network.NewRunner(env.Env, func() int { return 2 })
	job, err := runner.Start(context.Background(), "finalize-test", json.RawMessage(`{"servers":["srv1","srv2","srv3","srv4"]}`), "", 1, "")
	require.NoError(t, err)
	runner.Wait()

	v, err := runner.View(job.ID, true)
	require.NoError(t, err)
	assert.True(t, v.RollbackAvailable)
	assert.Nil(t, v.FinalizedAt)
	assert.Equal(t, []string{stamp + "/server.jar"}, v.Steps[0].RollbackFiles, "only paths inside a run folder")
	assert.Equal(t, []string{stamp + "-job1/config/paper-global.yml"}, v.Steps[1].RollbackFiles)
	for _, s := range v.Steps {
		assert.True(t, s.RollbackAvailable, s.ServerID)
	}

	_, err = runner.Finalize(context.Background(), job.ID, []string{"nope"})
	assert.ErrorIs(t, err, network.ErrInvalidRequest)

	// one server first
	res, err := runner.Finalize(context.Background(), job.ID, []string{"srv3"})
	require.NoError(t, err)
	require.Len(t, res.Servers, 1)
	assert.Equal(t, []string{stamp + "/plugins/Old.jar"}, res.Servers[0].Deleted)
	_, ok := files.Get("srv3", stamp+"/plugins/Old.jar")
	assert.False(t, ok)
	assert.NotContains(t, files.Paths("srv3"), stamp+"/plugins", "the emptied run folder is removed")
	assert.Nil(t, res.Job.FinalizedAt, "other servers can still roll back")
	assert.True(t, res.Job.RollbackAvailable)
	assert.False(t, res.Job.Steps[2].RollbackAvailable)
	assert.Contains(t, res.Job.Steps[2].Log, "--- finalized")

	// then the rest
	res, err = runner.Finalize(context.Background(), job.ID, nil)
	require.NoError(t, err)
	require.NotNil(t, res.Job.FinalizedAt)
	assert.False(t, res.Job.RollbackAvailable)
	_, ok = files.Get("srv1", stamp+"/server.jar")
	assert.False(t, ok)
	for _, keep := range []struct{ server, path string }{
		{"srv1", stamp + "/keep.txt"}, {"srv1", "server.properties"}, {"srv1", "server.jar"}, {"srv2", ".fugu/previous/stray.txt"},
	} {
		_, ok := files.Get(keep.server, keep.path)
		assert.True(t, ok, "%s:%s must stay", keep.server, keep.path)
	}
	_, ok = files.Get("srv2", stamp+"-job1/config/paper-global.yml")
	assert.False(t, ok)

	// rollback is no longer offered
	_, err = runner.Rollback(context.Background(), job.ID, nil)
	assert.ErrorIs(t, err, network.ErrNothingToUndo)
	list, err := runner.List(10, false)
	require.NoError(t, err)
	assert.NotNil(t, list[0].FinalizedAt)
	assert.False(t, list[0].RollbackAvailable)

	// finalizing again is harmless
	res, err = runner.Finalize(context.Background(), job.ID, nil)
	require.NoError(t, err)
	assert.Empty(t, res.Servers)
}

func TestFinalizeKeepsRollbackWhenDeleteFails(t *testing.T) {
	env := networktest.NewEnv(t)
	stamp := ".fugu/previous/20261217-100000"
	env.Files.Put("srv1", stamp+"/server.jar", "old")
	env.Files.Fail["srv1:"+stamp+"/server.jar"] = assert.AnError
	network.RegisterAction(keepAction{undo: map[string]string{
		"srv1": `{"serverId":"srv1","moves":[{"from":"` + stamp + `/server.jar","to":"server.jar"}]}`,
	}})
	runner := network.NewRunner(env.Env, nil)
	job, err := runner.Start(context.Background(), "finalize-test", json.RawMessage(`{"servers":["srv1"]}`), "", 1, "")
	require.NoError(t, err)
	runner.Wait()
	res, err := runner.Finalize(context.Background(), job.ID, nil)
	require.NoError(t, err)
	require.Len(t, res.Servers, 1)
	assert.NotEmpty(t, res.Servers[0].Error)
	assert.True(t, res.Job.RollbackAvailable, "the rollback stays when its files could not be deleted")
	assert.Nil(t, res.Job.FinalizedAt)
}

func TestFinalizeRunningJob(t *testing.T) {
	env := networktest.NewEnv(t)
	runner := network.NewRunner(env.Env, nil)
	_, err := runner.Finalize(context.Background(), 999, nil)
	assert.ErrorIs(t, err, network.ErrJobNotFound)
}
