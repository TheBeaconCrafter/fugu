package network

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
)

// Finalizing a job ("looks good", POST /api/network/jobs/:id/finalize) confirms its successful steps: the files
// the steps kept for a rollback (old jars and configs under .fugu/previous) are deleted through the daemon's file
// API and the steps can no longer be rolled back. Only paths a step recorded in its own undo data, and only below
// .fugu/previous, are ever deleted.

// ErrJobNotFinished is returned when a job that still runs (or never ran) is finalized.
var ErrJobNotFinished = pufferpanel.CreateError("the job has not finished yet", "ErrNetworkJobNotFinished")

// FinalizeResult is the outcome on one server.
type FinalizeResult struct {
	ServerID string `json:"serverId"`
	// Deleted are the rollback files that were deleted.
	Deleted []string `json:"deleted"`
	// Error is set when a file could not be deleted; the step then keeps its rollback.
	Error string `json:"error,omitempty"`
}

// FinalizeView is the answer of a finalize: the job and what happened per server.
type FinalizeView struct {
	Job     *JobView         `json:"job"`
	Servers []FinalizeResult `json:"servers"`
}

// rollbackFiles extracts the files a step kept for its rollback from its undo data (software and plugin
// replacements: fileUndo moves; config apply: configUndo backups). Paths outside PreviousFolder are left out.
func rollbackFiles(raw string) []string {
	if raw == "" {
		return nil
	}
	var u struct {
		Moves []fileMove       `json:"moves"`
		Files []configUndoFile `json:"files"`
	}
	if json.Unmarshal([]byte(raw), &u) != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if p = safePreviousPath(p); p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, m := range u.Moves {
		add(m.From)
	}
	for _, f := range u.Files {
		add(f.Backup)
	}
	sort.Strings(out)
	return out
}

// safePreviousPath returns p cleaned when it lies strictly inside PreviousFolder/<run>/, else "".
func safePreviousPath(p string) string {
	if p == "" || strings.Contains(p, "\\") || strings.Contains(p, "\x00") {
		return ""
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".." {
			return ""
		}
	}
	clean := strings.TrimPrefix(path.Clean("/"+p), "/")
	rest, ok := strings.CutPrefix(clean, PreviousFolder+"/")
	if !ok || !strings.Contains(rest, "/") {
		// a file directly in .fugu/previous is no run's backup
		return ""
	}
	return clean
}

// Finalize confirms a finished job: on every server (or only on servers) it deletes the rollback files of the
// successful steps and drops their undo data. The job's FinalizedAt is set once no step can be rolled back.
func (r *Runner) Finalize(ctx context.Context, jobID uint, servers []string) (*FinalizeView, error) {
	if r.Running(jobID) {
		return nil, ErrJobRunning
	}
	db := r.Env.DB
	var job models.NetworkJob
	if err := db.First(&job, jobID).Error; err != nil {
		return nil, ErrJobNotFound
	}
	if job.Status == StatusPending || job.Status == StatusRunning {
		return nil, ErrJobNotFinished
	}
	q := db.Where("job_id = ? AND status = ? AND undo <> ''", jobID, StatusSuccess)
	if len(servers) > 0 {
		q = q.Where("server_id IN ?", servers)
	}
	var steps []models.NetworkJobStep
	if err := q.Order("id").Find(&steps).Error; err != nil {
		return nil, err
	}
	if len(servers) > 0 {
		known := map[string]bool{}
		var all []models.NetworkJobStep
		if err := db.Omit("log", "undo").Where("job_id = ?", jobID).Find(&all).Error; err != nil {
			return nil, err
		}
		for _, s := range all {
			known[s.ServerID] = true
		}
		var unknown []string
		for _, s := range servers {
			if !known[s] {
				unknown = append(unknown, s)
			}
		}
		if len(unknown) > 0 {
			return nil, Invalid("the job has no step on %s", strings.Join(unknown, ", "))
		}
	}

	results := map[string]*FinalizeResult{}
	var order []string
	for _, row := range steps {
		res := results[row.ServerID]
		if res == nil {
			res = &FinalizeResult{ServerID: row.ServerID, Deleted: []string{}}
			results[row.ServerID] = res
			order = append(order, row.ServerID)
		}
		files := rollbackFiles(row.RawUndo)
		var failed []string
		dirs := map[string]bool{}
		for _, f := range files {
			if row.ServerID == "" {
				break
			}
			if err := r.Env.Files.Delete(ctx, row.ServerID, f); err != nil && !IsNotFound(err) {
				failed = append(failed, fmt.Sprintf("%s: %s", f, err))
				continue
			}
			res.Deleted = append(res.Deleted, f)
			for d := path.Dir(f); d != PreviousFolder && strings.HasPrefix(d, PreviousFolder+"/"); d = path.Dir(d) {
				dirs[d] = true
			}
		}
		log := &stepLog{}
		log.WriteString(row.Log)
		log.printf("--- finalized")
		for _, f := range files {
			log.printf("deleted rollback file %s", f)
		}
		updates := map[string]any{}
		if len(failed) > 0 {
			msg := "finalize failed, the rollback is kept: " + strings.Join(failed, "; ")
			log.printf("%s", msg)
			res.Error = strings.Join(failed, "; ")
			updates["message"] = truncate(msg, 2000)
		} else {
			updates["undo"] = ""
			removeEmptyDirs(ctx, r.Env, row.ServerID, dirs)
		}
		updates["log"] = log.String()
		if err := db.Model(&models.NetworkJobStep{}).Where("id = ?", row.ID).Updates(updates).Error; err != nil {
			return nil, err
		}
	}

	var left int64
	if err := db.Model(&models.NetworkJobStep{}).Where("job_id = ? AND status = ? AND undo <> ''", jobID, StatusSuccess).Count(&left).Error; err != nil {
		return nil, err
	}
	if left == 0 && job.FinalizedAt == nil {
		if err := db.Model(&models.NetworkJob{}).Where("id = ?", jobID).Update("finalized_at", r.Env.now()).Error; err != nil {
			return nil, err
		}
	}
	v, err := r.View(jobID, true)
	if err != nil {
		return nil, err
	}
	out := &FinalizeView{Job: v, Servers: []FinalizeResult{}}
	for _, id := range order {
		out.Servers = append(out.Servers, *results[id])
	}
	return out, nil
}

// removeEmptyDirs deletes the run folders a finalize emptied, deepest first. Folders with other files stay.
func removeEmptyDirs(ctx context.Context, env *Env, serverID string, dirs map[string]bool) {
	list := make([]string, 0, len(dirs))
	for d := range dirs {
		list = append(list, d)
	}
	sort.Slice(list, func(i, j int) bool { return strings.Count(list[i], "/") > strings.Count(list[j], "/") })
	for _, d := range list {
		entries, err := env.Files.List(ctx, serverID, d)
		if err != nil || len(entries) > 0 {
			continue
		}
		_ = env.Files.Delete(ctx, serverID, d)
	}
}
