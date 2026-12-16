package panel

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/restic"
)

// ActionName is the network job action that runs restic profiles, so restic runs show in the network jobs list.
const ActionName = "restic-backup"

// ActionRequest is the request of the restic-backup action: the profiles to run (all when empty and All is set).
type ActionRequest struct {
	Profiles []uint `json:"profiles"`
	All      bool   `json:"all,omitempty"`
}

// Action runs restic profiles as a network job: one step per profile, each waits until its run finished.
type Action struct {
	// Service returns the service runs go through (default: Default(env.DB)).
	Service func(env *network.Env) *Service
}

func init() {
	network.RegisterAction(&Action{})
}

func (a *Action) Name() string { return ActionName }

func (a *Action) service(env *network.Env) *Service {
	if a.Service != nil {
		return a.Service(env)
	}
	return Default(env.DB)
}

func (a *Action) Plan(_ context.Context, env *network.Env, raw json.RawMessage) (*network.Plan, error) {
	var req ActionRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, network.Invalid("request: %s", err.Error())
	}
	var profiles []models.ResticProfile
	q := env.DB.Order("id")
	if !req.All {
		if len(req.Profiles) == 0 {
			return nil, network.Invalid("pick the restic profiles to run (profiles) or all")
		}
		q = q.Where("id IN ?", req.Profiles)
	}
	if err := q.Find(&profiles).Error; err != nil {
		return nil, err
	}
	found := map[uint]bool{}
	for _, p := range profiles {
		found[p.ID] = true
	}
	var missing []string
	for _, id := range req.Profiles {
		if !found[id] {
			missing = append(missing, fmt.Sprint(id))
		}
	}
	if len(missing) > 0 {
		return nil, network.Invalid("unknown restic profiles: %s", strings.Join(missing, ", "))
	}
	plan := &network.Plan{Steps: []network.PlanStep{}}
	for i := range profiles {
		p := &profiles[i]
		sp := spec(p)
		paths := sp.Paths
		if len(paths) == 0 {
			paths = []string{"(servers folder)"}
		}
		step := network.PlanStep{
			Name: "restic: " + p.Name,
			Changes: []network.Change{{Kind: "command", Summary: fmt.Sprintf("restic backup of %s to %s on node %d",
				strings.Join(paths, ", "), p.Repository, p.NodeID)}},
			Data: map[string]any{"profileId": p.ID},
		}
		if r := retention(p); !r.IsZero() {
			step.Changes = append(step.Changes, network.Change{Kind: "command", Summary: "restic forget --prune with the profile's retention"})
		}
		if p.InitRepo {
			step.Notes = append(step.Notes, "initializes the repository when it does not exist")
		}
		plan.Steps = append(plan.Steps, step)
	}
	return plan, nil
}

func stepProfileID(step network.PlanStep) uint {
	switch v := step.Data["profileId"].(type) {
	case float64:
		return uint(v)
	case uint:
		return v
	case int:
		return uint(v)
	}
	return 0
}

func (a *Action) RunStep(ctx context.Context, env *network.Env, run *network.StepRun) (json.RawMessage, error) {
	id := stepProfileID(run.Step)
	if id == 0 {
		return nil, network.Invalid("step without profile")
	}
	var job models.NetworkJob
	_ = env.DB.Select("id", "created_by").First(&job, run.JobID).Error
	jobID := run.JobID
	svc := a.service(env)
	started, err := svc.Run(ctx, id, TriggerJob, job.CreatedBy, &jobID)
	if err != nil {
		return nil, err
	}
	run.Logf("restic run %d started on the node (daemon run %s)", started.ID, started.DaemonRunID)
	done, err := svc.WaitRun(ctx, started.ID)
	if err != nil {
		if ctx.Err() != nil {
			cctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			_, _ = svc.CancelRun(cctx, started.ID)
			cancel()
		}
		return nil, err
	}
	if full, err := svc.GetRun(done.ID, true); err == nil {
		for _, line := range full.Log {
			run.Logf("%s", line)
		}
	}
	switch done.Status {
	case restic.StatusSuccess:
		run.Logf("snapshot %s, %s added", done.SnapshotID, restic.FormatBytes(done.BytesAdded))
		return nil, nil
	case restic.StatusWarning:
		run.Logf("finished with a warning: %s", done.Error)
		return nil, nil
	}
	if done.Error == "" {
		done.Error = done.Status
	}
	return nil, fmt.Errorf("restic run %d %s: %s", done.ID, done.Status, done.Error)
}

// UndoStep: a backup cannot be rolled back.
func (a *Action) UndoStep(context.Context, *network.Env, *network.StepRun, json.RawMessage) error {
	return nil
}
