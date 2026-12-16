package tests

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/pufferpanel/pufferpanel/v3/web/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// apiTestAction plans one step per server and blocks steps on "slow" until their context ends.
type apiTestAction struct{}

func (apiTestAction) Name() string { return "api-test" }

func (apiTestAction) Plan(_ context.Context, _ *network.Env, raw json.RawMessage) (*network.Plan, error) {
	var req struct {
		Servers []string `json:"servers"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	if len(req.Servers) == 0 {
		return nil, network.Invalid("pick at least one server")
	}
	p := &network.Plan{Sequential: true}
	for _, s := range req.Servers {
		p.Steps = append(p.Steps, network.PlanStep{ServerID: s, Name: "touch " + s})
	}
	return p, nil
}

func (apiTestAction) RunStep(ctx context.Context, _ *network.Env, run *network.StepRun) (json.RawMessage, error) {
	run.Logf("running %s", run.Step.ServerID)
	if run.Step.ServerID == "slow" {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if run.Step.ServerID == "fail" {
		return nil, errors.New("nope")
	}
	return json.RawMessage(`{"ok":true}`), nil
}

func (apiTestAction) UndoStep(context.Context, *network.Env, *network.StepRun, json.RawMessage) error {
	return nil
}

func TestNetworkAPI(t *testing.T) {
	network.RegisterAction(apiTestAction{})
	admin, err := createSessionAdmin()
	require.NoError(t, err)
	db, err := database.GetConnection()
	require.NoError(t, err)
	user, err := createSession(db, loginNoAdminWithServersUser)
	require.NoError(t, err)

	fakes := networktest.NewEnv(t)
	runner := network.NewRunner(&network.Env{DB: db, Files: fakes.Files, Servers: fakes.Servers}, func() int { return 2 })
	prev := api.NetworkRunner
	api.NetworkRunner = func(*gorm.DB) *network.Runner { return runner }
	t.Cleanup(func() {
		runner.Stop()
		api.NetworkRunner = prev
		_ = config.NetworkEnabled.Set(false, false)
	})

	t.Run("StatusWhileDisabled", func(t *testing.T) {
		_ = config.NetworkEnabled.Set(false, false)
		res := CallAPI("GET", "/api/network/status", nil, admin)
		require.Equal(t, http.StatusOK, res.Code)
		var st api.NetworkStatus
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &st))
		assert.False(t, st.Enabled)
		assert.Contains(t, st.Actions, "api-test")
		assert.Equal(t, "25600-25799", st.PortRange)

		res = CallAPI("GET", "/api/network/jobs", nil, admin)
		assert.Equal(t, http.StatusConflict, res.Code)
		assert.Contains(t, res.Body.String(), "ErrNetworkDisabled")
	})

	_ = config.NetworkEnabled.Set(true, false)

	t.Run("NeedsScopes", func(t *testing.T) {
		for _, r := range []struct{ method, path string }{
			{"GET", "/api/network/status"}, {"GET", "/api/network/jobs"}, {"POST", "/api/network/plan"},
			{"POST", "/api/network/jobs"}, {"GET", "/api/network"}, {"POST", "/api/network/servers"},
			{"GET", "/api/restic/profiles"},
		} {
			res := CallAPI(r.method, r.path, map[string]any{"action": "api-test"}, user)
			assert.Equal(t, http.StatusForbidden, res.Code, r.method+" "+r.path)
		}
		res := CallAPI("GET", "/api/network/jobs", nil, "")
		assert.Equal(t, http.StatusUnauthorized, res.Code)
	})

	t.Run("StubsAnswer501", func(t *testing.T) {
		for _, path := range []string{"/api/network/catalog/software/paper", "/api/restic/runs"} {
			res := CallAPI("GET", path, nil, admin)
			assert.Equal(t, http.StatusNotImplemented, res.Code, path)
			assert.Contains(t, res.Body.String(), "ErrNetworkNotImplemented")
		}
	})

	t.Run("PlanValidation", func(t *testing.T) {
		res := CallAPI("POST", "/api/network/plan", map[string]any{}, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code)
		res = CallAPI("POST", "/api/network/plan", map[string]any{"action": "nope"}, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code)
		assert.Contains(t, res.Body.String(), "ErrNetworkUnknownAction")
		res = CallAPI("POST", "/api/network/plan", map[string]any{"action": "api-test", "request": map[string]any{}}, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code)
		assert.Contains(t, res.Body.String(), "pick at least one server")
		res = CallAPIRaw("POST", "/api/network/plan", []byte(`{"action":`), admin)
		assert.Equal(t, http.StatusBadRequest, res.Code)
	})

	var planHash string
	t.Run("PlanAndRun", func(t *testing.T) {
		res := CallAPI("POST", "/api/network/plan", map[string]any{"action": "api-test", "request": map[string]any{"servers": []string{"a", "b"}}}, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var plan network.Plan
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &plan))
		assert.Len(t, plan.Steps, 2)
		planHash = plan.Hash

		// a stale plan is refused
		res = CallAPI("POST", "/api/network/jobs", map[string]any{"action": "api-test", "request": map[string]any{"servers": []string{"a"}}, "planHash": planHash}, admin)
		assert.Equal(t, http.StatusConflict, res.Code)
		assert.Contains(t, res.Body.String(), "ErrNetworkPlanChanged")

		res = CallAPI("POST", "/api/network/jobs", map[string]any{"action": "api-test", "request": map[string]any{"servers": []string{"a", "b"}}, "planHash": planHash}, admin)
		require.Equal(t, http.StatusAccepted, res.Code, res.Body.String())
		var job network.JobView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &job))
		runner.Wait()

		res = CallAPI("GET", "/api/network/jobs/"+strconv.Itoa(int(job.ID)), nil, admin)
		require.Equal(t, http.StatusOK, res.Code)
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &job))
		assert.Equal(t, network.StatusSuccess, job.Status)
		assert.Contains(t, job.Steps[0].Log, "running a")
		assert.NotZero(t, job.CreatedBy)

		res = CallAPI("POST", "/api/network/jobs/"+strconv.Itoa(int(job.ID))+"/rollback", map[string]any{"steps": []uint{job.Steps[1].ID}}, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &job))
		assert.Equal(t, network.StatusSuccess, job.Steps[0].Status)
		assert.Equal(t, network.StatusRolledBack, job.Steps[1].Status)

		res = CallAPIRaw("POST", "/api/network/jobs/"+strconv.Itoa(int(job.ID))+"/rollback", nil, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		res = CallAPIRaw("POST", "/api/network/jobs/"+strconv.Itoa(int(job.ID))+"/rollback", nil, admin)
		assert.Equal(t, http.StatusConflict, res.Code)
		assert.Contains(t, res.Body.String(), "ErrNetworkNothingToUndo")
	})

	t.Run("CancelAndList", func(t *testing.T) {
		res := CallAPI("POST", "/api/network/jobs", map[string]any{"action": "api-test", "request": map[string]any{"servers": []string{"slow", "x"}}}, admin)
		require.Equal(t, http.StatusAccepted, res.Code)
		var job network.JobView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &job))
		id := strconv.Itoa(int(job.ID))

		require.Eventually(t, func() bool {
			res := CallAPI("GET", "/api/network/jobs?active=true", nil, admin)
			var jobs []network.JobView
			_ = json.Unmarshal(res.Body.Bytes(), &jobs)
			return len(jobs) == 1 && jobs[0].ID == job.ID
		}, 5*time.Second, 20*time.Millisecond)

		res = CallAPI("POST", "/api/network/jobs/"+id+"/rollback", nil, admin)
		assert.Equal(t, http.StatusConflict, res.Code, "no rollback while running")

		res = CallAPIRaw("POST", "/api/network/jobs/"+id+"/cancel", nil, admin)
		require.Equal(t, http.StatusNoContent, res.Code)
		runner.Wait()
		res = CallAPIRaw("POST", "/api/network/jobs/"+id+"/cancel", nil, admin)
		assert.Equal(t, http.StatusConflict, res.Code)

		res = CallAPI("GET", "/api/network/jobs/"+id, nil, admin)
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &job))
		assert.Equal(t, network.StatusCancelled, job.Status)

		res = CallAPI("GET", "/api/network/jobs?limit=1", nil, admin)
		require.Equal(t, http.StatusOK, res.Code)
		var jobs []network.JobView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &jobs))
		require.Len(t, jobs, 1)
		assert.Equal(t, job.ID, jobs[0].ID)

		res = CallAPI("GET", "/api/network/jobs?limit=abc", nil, admin)
		assert.Equal(t, http.StatusBadRequest, res.Code)
		res = CallAPI("GET", "/api/network/jobs/0", nil, admin)
		assert.Equal(t, http.StatusNotFound, res.Code)
		res = CallAPI("GET", "/api/network/jobs/999999", nil, admin)
		assert.Equal(t, http.StatusNotFound, res.Code)
	})

}
