package network

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/backup/jobs"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"gorm.io/gorm"
)

// ActionBackup backs up servers now with the scheduled backup mechanism (docs/features/backups.md): every step is
// a normal server backup job, with the server's backup policy (target, stop/pre-command, retention), so it shows
// in the backup history like a "back up now".
const ActionBackup = "backup"

// BackupRequest is the request of the backup action: the servers of a selector, or every member with All.
type BackupRequest struct {
	Selector Selector `json:"selector"`
	All      bool     `json:"all,omitempty"`
}

// ServerBackups is what the backup action needs from the backup jobs (replaced in tests).
type ServerBackups interface {
	// Policy returns the server's backup policy and its target (nil: kept on the node).
	Policy(serverID string) (*models.BackupPolicy, *models.BackupTarget, error)
	// Running reports whether a backup or restore of the server is running.
	Running(serverID string) bool
	// Trigger starts a backup job of the server.
	Trigger(serverID string, userID *uint) (*models.BackupJob, error)
	// Job returns a backup job.
	Job(id uint) (*models.BackupJob, error)
}

// NewServerBackups returns the backup jobs of the panel (backup/jobs default runner).
var NewServerBackups = func(env *Env) ServerBackups {
	return &panelBackups{db: env.DB}
}

// BackupPollInterval is how often a step checks its backup job.
var BackupPollInterval = 2 * time.Second

type panelBackups struct {
	db *gorm.DB
}

func (b *panelBackups) Policy(serverID string) (*models.BackupPolicy, *models.BackupTarget, error) {
	p, err := (&services.BackupPolicies{DB: b.db}).Get(models.BackupPolicyScopeServer, serverID)
	if err != nil {
		return nil, nil, err
	}
	if p.TargetID == nil {
		return p, nil, nil
	}
	t, err := (&services.BackupTargets{DB: b.db}).Get(*p.TargetID)
	if err != nil {
		return p, nil, nil
	}
	return p, t, nil
}

func (b *panelBackups) Running(serverID string) bool {
	return jobs.Default(b.db).IsActive("server:" + serverID)
}

func (b *panelBackups) Trigger(serverID string, userID *uint) (*models.BackupJob, error) {
	return jobs.Default(b.db).TriggerServerBackup(serverID, models.BackupJobTriggerManual, userID)
}

func (b *panelBackups) Job(id uint) (*models.BackupJob, error) {
	return (&services.BackupJobs{DB: b.db}).Get(id)
}

type backupAction struct{}

func init() {
	RegisterAction(&backupAction{})
}

func (backupAction) Name() string { return ActionBackup }

// backupMembers returns the network members and groups selectors work on.
func backupMembers(ctx context.Context, env *Env) ([]MemberView, map[string]GroupSpec, error) {
	inv, err := BuildInventory(ctx, env)
	if err != nil {
		return nil, nil, err
	}
	return inv.Members, inv.GroupSpecs, nil
}

func (backupAction) Plan(ctx context.Context, env *Env, raw json.RawMessage) (*Plan, error) {
	var req BackupRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, Invalid("request: %s", err.Error())
	}
	if err := req.Selector.Match.Validate(); err != nil {
		return nil, err
	}
	members, groups, err := backupMembers(ctx, env)
	if err != nil {
		return nil, err
	}
	var ids, missing []string
	if req.All {
		for _, m := range members {
			ids = append(ids, m.ServerID)
		}
		sort.Strings(ids)
	} else {
		if len(req.Selector.Servers) == 0 && len(req.Selector.Groups) == 0 && req.Selector.Match.IsEmpty() {
			return nil, Invalid("pick the servers to back up (selector) or all")
		}
		ids, missing = req.Selector.Resolve(members, groups)
	}
	byID := indexMembers(members)
	backups := NewServerBackups(env)
	plan := &Plan{Steps: []PlanStep{}}
	for _, m := range missing {
		plan.Warnings = append(plan.Warnings, "not found: "+m)
	}
	for _, id := range ids {
		name := id
		if m := byID[id]; m != nil && m.Name != "" {
			name = m.Name
		}
		policy, target, err := backups.Policy(id)
		if err != nil {
			return nil, err
		}
		where := "kept on the node"
		if target != nil {
			where = fmt.Sprintf("uploaded to %s (%s)", target.Name, target.Type)
			if policy.KeepLocal {
				where += ", also kept on the node"
			}
		}
		step := PlanStep{ServerID: id, Name: name, Changes: []Change{{Kind: "server", Summary: "back up now, " + where}}}
		if policy.StopServer {
			step.Notes = append(step.Notes, "the server is stopped during the backup and started again")
		}
		if policy.PreCommand != "" {
			step.Commands = append(step.Commands, policy.PreCommand)
		}
		if policy.PostCommand != "" {
			step.Commands = append(step.Commands, policy.PostCommand)
		}
		if backups.Running(id) {
			step.Notes = append(step.Notes, "a backup or restore of this server is running now; the step fails if it still runs (one backup per server at a time)")
		}
		plan.Steps = append(plan.Steps, step)
	}
	if len(plan.Steps) == 0 {
		plan.Warnings = append(plan.Warnings, "no servers selected")
	}
	return plan, nil
}

func (backupAction) RunStep(ctx context.Context, env *Env, run *StepRun) (json.RawMessage, error) {
	return nil, runServerBackup(ctx, env, run, run.Step.ServerID)
}

// backupWhere describes where a server's backup goes, for plans.
func backupWhere(env *Env, serverID string) string {
	policy, target, err := NewServerBackups(env).Policy(serverID)
	if err != nil || policy == nil {
		return "kept on the node"
	}
	if target == nil {
		return "kept on the node"
	}
	where := fmt.Sprintf("uploaded to %s (%s)", target.Name, target.Type)
	if policy.KeepLocal {
		where += ", also kept on the node"
	}
	return where
}

// runServerBackup starts a backup job of the server (with its backup policy) and waits until it is done.
func runServerBackup(ctx context.Context, env *Env, run *StepRun, serverID string) error {
	var userID *uint
	var job models.NetworkJob
	if env.DB.Select("id", "created_by").First(&job, run.JobID).Error == nil && job.CreatedBy != 0 {
		u := job.CreatedBy
		userID = &u
	}
	backups := NewServerBackups(env)
	bj, err := backups.Trigger(serverID, userID)
	if err != nil {
		return err
	}
	run.Logf("backup job %d started", bj.ID)
	for {
		select {
		case <-ctx.Done():
			run.Logf("stopped waiting; backup job %d keeps running in the backup history", bj.ID)
			return ctx.Err()
		case <-time.After(BackupPollInterval):
		}
		cur, err := backups.Job(bj.ID)
		if err != nil {
			return err
		}
		if cur.Status == models.BackupJobStatusRunning {
			continue
		}
		for _, w := range strings.Split(cur.Warnings, "\n") {
			if w != "" {
				run.Logf("warning: %s", w)
			}
		}
		if cur.Status != models.BackupJobStatusSuccess {
			msg := cur.Error
			if msg == "" {
				msg = cur.Status
			}
			return fmt.Errorf("backup job %d failed: %s", cur.ID, msg)
		}
		where := "on the node"
		if cur.TargetName != "" {
			where = "to " + cur.TargetName
		}
		run.Logf("backup job %d done: %s %s in %s", cur.ID, formatSize(cur.Size), where, (time.Duration(cur.DurationMs) * time.Millisecond).Round(time.Second))
		return nil
	}
}

func formatSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// UndoStep: a backup is not rolled back (delete it in the backup history).
func (backupAction) UndoStep(context.Context, *Env, *StepRun, json.RawMessage) error {
	return nil
}
