package api

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/pufferpanel/pufferpanel/v3/audit"
	"io"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/backup/jobs"
	"github.com/pufferpanel/pufferpanel/v3/backup/target"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/servers"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/pufferpanel/pufferpanel/v3/utils"
	"gorm.io/gorm"
)

// Fugu: scheduled server backups, backup targets and panel backups. See docs/features/backups.md.

// maxBackupRequestBody bounds JSON bodies of the backup endpoints.
const maxBackupRequestBody = 64 * 1024

// targetTestTimeout bounds a connectivity test of a backup target.
const targetTestTimeout = 30 * time.Second

// BackupTargetType describes a supported target type.
type BackupTargetType struct {
	Type       string `json:"type"`
	UsesSecret bool   `json:"usesPassword"`
} //@name FuguBackupTargetType

// BackupTargetTestResult is the result of a target connectivity test.
type BackupTargetTestResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
} //@name FuguBackupTargetTestResult

// BackupCapabilities tells the UI which backup features the node of a server supports.
type BackupCapabilities struct {
	// FuguBackups is false for nodes running upstream PufferPanel.
	FuguBackups bool `json:"fuguBackups"`
	// Formats are the archive formats the node can write.
	Formats []string `json:"formats"`
	// LiveBackup: running servers can be backed up without stopping them.
	LiveBackup bool `json:"liveBackup"`
	// RemoteRestore: archives that only exist on a backup target can be restored.
	RemoteRestore bool `json:"remoteRestore"`
	// DeleteLocalAfterUpload: keepLocal=false is honoured.
	DeleteLocalAfterUpload bool `json:"deleteLocalAfterUpload"`
	// ReportsCompletion: the node reports when a backup or restore has finished.
	ReportsCompletion bool `json:"reportsCompletion"`
	// Reachable is false when the node could not be asked.
	Reachable bool `json:"reachable"`
} //@name FuguBackupCapabilities

// BackupRestoreRequest is the body of a restore.
type BackupRestoreRequest struct {
	// StopServer stops a running server for the restore and starts it again afterwards.
	StopServer bool `json:"stopServer"`
} //@name FuguBackupRestoreRequest

func registerBackups(g *gin.RouterGroup) {
	g.GET("/types", middleware.RequiresPermission(scopes.ScopeBackupTargetsView), getBackupTargetTypes)
	g.OPTIONS("/types", response.CreateOptions("GET"))

	g.GET("/targets", middleware.RequiresPermission(scopes.ScopeBackupTargetsView), listBackupTargets)
	g.POST("/targets", middleware.RequiresPermission(scopes.ScopeBackupTargetsEdit), audit.Middleware(audit.Spec{Action: "backup.target.create", TargetType: audit.TargetBackupTarget, FromResponse: true}), createBackupTarget)
	g.OPTIONS("/targets", response.CreateOptions("GET", "POST"))
	g.POST("/targets/test", middleware.RequiresPermission(scopes.ScopeBackupTargetsEdit), testNewBackupTarget)
	g.OPTIONS("/targets/test", response.CreateOptions("POST"))
	g.GET("/targets/:id", middleware.RequiresPermission(scopes.ScopeBackupTargetsView), getBackupTarget)
	g.PUT("/targets/:id", middleware.RequiresPermission(scopes.ScopeBackupTargetsEdit), audit.Middleware(audit.Spec{Action: "backup.target.update", TargetType: audit.TargetBackupTarget, TargetParam: "id", FromResponse: true}), updateBackupTarget)
	g.DELETE("/targets/:id", middleware.RequiresPermission(scopes.ScopeBackupTargetsEdit), audit.OnSuccess("backup.target.delete", audit.TargetBackupTarget, "id"), deleteBackupTarget)
	g.OPTIONS("/targets/:id", response.CreateOptions("GET", "PUT", "DELETE"))
	g.POST("/targets/:id/test", middleware.RequiresPermission(scopes.ScopeBackupTargetsEdit), testBackupTarget)
	g.OPTIONS("/targets/:id/test", response.CreateOptions("POST"))

	g.GET("/panel/policy", middleware.RequiresPermission(scopes.ScopeBackupPanel), getPanelBackupPolicy)
	g.PUT("/panel/policy", middleware.RequiresPermission(scopes.ScopeBackupPanel), audit.OnSuccess("backup.panel.policy", "", ""), updatePanelBackupPolicy)
	g.OPTIONS("/panel/policy", response.CreateOptions("GET", "PUT"))
	g.POST("/panel/run", middleware.RequiresPermission(scopes.ScopeBackupPanel), audit.OnSuccess("backup.panel.run", "", ""), runPanelBackup)
	g.OPTIONS("/panel/run", response.CreateOptions("POST"))

	g.GET("/jobs", middleware.RequiresPermission(scopes.ScopeBackupPanel), listAllBackupJobs)
	g.OPTIONS("/jobs", response.CreateOptions("GET"))
	g.GET("/jobs/:id", middleware.RequiresPermission(scopes.ScopeBackupPanel), getAnyBackupJob)
	g.OPTIONS("/jobs/:id", response.CreateOptions("GET"))
	g.GET("/jobs/:id/download", middleware.RequiresPermission(scopes.ScopeBackupPanel), downloadPanelBackup)
	g.OPTIONS("/jobs/:id/download", response.CreateOptions("GET"))
}

func registerServerBackups(g *gin.RouterGroup) {
	g.GET("/:serverId/backups/policy", middleware.RequiresPermission(scopes.ScopeServerBackupView), middleware.ResolveServerPanel, getServerBackupPolicy)
	g.PUT("/:serverId/backups/policy", middleware.RequiresPermission(scopes.ScopeServerBackupSchedule), audit.OnSuccess("backup.policy.update", audit.TargetServer, "serverId"), middleware.ResolveServerPanel, updateServerBackupPolicy)
	g.OPTIONS("/:serverId/backups/policy", response.CreateOptions("GET", "PUT"))
	g.GET("/:serverId/backups/targets", middleware.RequiresPermission(scopes.ScopeServerBackupSchedule), middleware.ResolveServerPanel, listServerBackupTargets)
	g.OPTIONS("/:serverId/backups/targets", response.CreateOptions("GET"))
	g.GET("/:serverId/backups/capabilities", middleware.RequiresPermission(scopes.ScopeServerBackupView), middleware.ResolveServerPanel, getServerBackupCapabilities)
	g.OPTIONS("/:serverId/backups/capabilities", response.CreateOptions("GET"))
	g.GET("/:serverId/backups/jobs", middleware.RequiresPermission(scopes.ScopeServerBackupView), middleware.ResolveServerPanel, listServerBackupJobs)
	g.POST("/:serverId/backups/jobs", middleware.RequiresPermission(scopes.ScopeServerBackupCreate), audit.OnSuccess("backup.job.run", audit.TargetServer, "serverId"), middleware.ResolveServerPanel, runServerBackup)
	g.OPTIONS("/:serverId/backups/jobs", response.CreateOptions("GET", "POST"))
	g.GET("/:serverId/backups/jobs/:jobId", middleware.RequiresPermission(scopes.ScopeServerBackupView), middleware.ResolveServerPanel, getServerBackupJob)
	g.OPTIONS("/:serverId/backups/jobs/:jobId", response.CreateOptions("GET"))
	g.POST("/:serverId/backups/jobs/:jobId/restore", middleware.RequiresPermission(scopes.ScopeServerBackupRestore), audit.OnSuccess("backup.job.restore", audit.TargetServer, "serverId", "jobId"), middleware.ResolveServerPanel, restoreServerBackupJob)
	g.OPTIONS("/:serverId/backups/jobs/:jobId/restore", response.CreateOptions("POST"))
}

func backupRunner(c *gin.Context) *jobs.Runner {
	return jobs.Default(middleware.GetDatabase(c))
}

func currentUserId(c *gin.Context) *uint {
	if u, ok := c.Get("user"); ok {
		if user, ok := u.(*models.User); ok && user != nil {
			id := user.ID
			return &id
		}
	}
	return nil
}

// hasScope reports whether the current user holds perm (globally or, for server scopes, on
// serverId). It mirrors middleware.RequiresPermission for checks that depend on the body.
func hasScope(c *gin.Context, serverId string, perm *scopes.Scope) (bool, error) {
	userId := currentUserId(c)
	if userId == nil {
		return false, nil
	}
	ps := &services.Permission{DB: middleware.GetDatabase(c)}
	ids := []string{""}
	if perm.ForServer && serverId != "" {
		ids = append(ids, serverId)
	}
	for _, id := range ids {
		p, err := ps.GetForUserAndServer(*userId, id)
		if err != nil {
			return false, err
		}
		if p != nil && scopes.ContainsScope(p.Scopes, perm) {
			return true, nil
		}
	}
	return false, nil
}

// requireScopes aborts with 403 unless the user holds every scope.
func requireScopes(c *gin.Context, serverId string, perms ...*scopes.Scope) bool {
	for _, perm := range perms {
		ok, err := hasScope(c, serverId, perm)
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return false
		}
		if !ok {
			response.HandleError(c, pufferpanel.CreateErrMissingScope(*perm), http.StatusForbidden)
			return false
		}
	}
	return true
}

func bindBackupJSON(c *gin.Context, v interface{}) bool {
	dec := json.NewDecoder(io.LimitReader(c.Request.Body, maxBackupRequestBody))
	if err := dec.Decode(v); err != nil {
		response.HandleError(c, pufferpanel.ErrFieldNotValid("body"), http.StatusBadRequest)
		return false
	}
	return true
}

func parseUintParam(c *gin.Context, name string) (uint, bool) {
	v, err := strconv.ParseUint(c.Param(name), 10, 32)
	if err != nil || v == 0 {
		c.AbortWithStatus(http.StatusNotFound)
		return 0, false
	}
	return uint(v), true
}

// handleBackupError maps backup errors to status codes.
func handleBackupError(c *gin.Context, err error) {
	var pe *pufferpanel.Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.AbortWithStatus(http.StatusNotFound)
	case errors.Is(err, pufferpanel.ErrBackupJobRunning), errors.Is(err, pufferpanel.ErrBackupTargetInUse):
		response.HandleError(c, err, http.StatusConflict)
	case errors.Is(err, pufferpanel.ErrBackupNotAvailable):
		response.HandleError(c, err, http.StatusGone)
	case errors.As(err, &pe):
		response.HandleError(c, err, http.StatusBadRequest)
	default:
		response.HandleError(c, err, http.StatusInternalServerError)
	}
}

// @Summary List backup target types
// @Description Lists the supported backup target types (Fugu)
// @Success 200 {array} BackupTargetType
// @Router /api/backups/types [get]
// @Security OAuth2Application[backups.targets.view]
func getBackupTargetTypes(c *gin.Context) {
	list := make([]BackupTargetType, 0, len(target.Types))
	for k, v := range target.Types {
		list = append(list, BackupTargetType{Type: k, UsesSecret: v.UsesSecret})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Type < list[j].Type })
	c.JSON(http.StatusOK, list)
}

// @Summary List backup targets
// @Description Lists backup targets. Passwords are never returned (Fugu)
// @Success 200 {array} models.BackupTargetView
// @Router /api/backups/targets [get]
// @Security OAuth2Application[backups.targets.view]
func listBackupTargets(c *gin.Context) {
	ts := &services.BackupTargets{DB: middleware.GetDatabase(c)}
	list, err := ts.List()
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	views := make([]*models.BackupTargetView, 0, len(list))
	for _, t := range list {
		views = append(views, models.FromBackupTarget(t))
	}
	c.JSON(http.StatusOK, views)
}

// @Summary Get a backup target
// @Success 200 {object} models.BackupTargetView
// @Param id path uint true "Target ID"
// @Router /api/backups/targets/{id} [get]
// @Security OAuth2Application[backups.targets.view]
func getBackupTarget(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	t, err := (&services.BackupTargets{DB: middleware.GetDatabase(c)}).Get(id)
	if err != nil {
		handleBackupError(c, err)
		return
	}
	c.JSON(http.StatusOK, models.FromBackupTarget(t))
}

// @Summary Create a backup target
// @Description The password is write-only (Fugu)
// @Success 201 {object} models.BackupTargetView
// @Param body body models.BackupTargetRequest true "Target"
// @Router /api/backups/targets [post]
// @Security OAuth2Application[backups.targets.edit]
func createBackupTarget(c *gin.Context) {
	var req models.BackupTargetRequest
	if !bindBackupJSON(c, &req) {
		return
	}
	ts := &services.BackupTargets{DB: middleware.GetDatabase(c)}
	t := &models.BackupTarget{}
	if err := ts.Apply(t, &req); err != nil {
		handleBackupError(c, err)
		return
	}
	if response.HandleError(c, ts.Save(t), http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusCreated, models.FromBackupTarget(t))
}

// @Summary Update a backup target
// @Description Omitted fields keep their value; omit password to keep it, send "" to clear it (Fugu)
// @Success 200 {object} models.BackupTargetView
// @Param id path uint true "Target ID"
// @Param body body models.BackupTargetRequest true "Target"
// @Router /api/backups/targets/{id} [put]
// @Security OAuth2Application[backups.targets.edit]
func updateBackupTarget(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	ts := &services.BackupTargets{DB: middleware.GetDatabase(c)}
	t, err := ts.Get(id)
	if err != nil {
		handleBackupError(c, err)
		return
	}
	var req models.BackupTargetRequest
	if !bindBackupJSON(c, &req) {
		return
	}
	if err = ts.Apply(t, &req); err != nil {
		handleBackupError(c, err)
		return
	}
	if response.HandleError(c, ts.Save(t), http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusOK, models.FromBackupTarget(t))
}

// @Summary Delete a backup target
// @Description Fails with 409 while a backup schedule uses the target. Archives on the target are kept (Fugu)
// @Success 204 {object} nil
// @Param id path uint true "Target ID"
// @Router /api/backups/targets/{id} [delete]
// @Security OAuth2Application[backups.targets.edit]
func deleteBackupTarget(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	ts := &services.BackupTargets{DB: middleware.GetDatabase(c)}
	if _, err := ts.Get(id); err != nil {
		handleBackupError(c, err)
		return
	}
	if err := ts.Delete(id); err != nil {
		handleBackupError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func runTargetTest(c *gin.Context, ts *services.BackupTargets, t *models.BackupTarget) {
	impl, err := ts.Open(t)
	if err == nil {
		ctx, cancel := context.WithTimeout(c.Request.Context(), targetTestTimeout)
		defer cancel()
		err = impl.Test(ctx)
	}
	if err != nil {
		c.JSON(http.StatusOK, &BackupTargetTestResult{OK: false, Error: err.Error()})
		return
	}
	c.JSON(http.StatusOK, &BackupTargetTestResult{OK: true})
}

// @Summary Test an unsaved backup target
// @Description Checks that the target is reachable and writable without saving it (Fugu)
// @Success 200 {object} BackupTargetTestResult
// @Param body body models.BackupTargetRequest true "Target"
// @Router /api/backups/targets/test [post]
// @Security OAuth2Application[backups.targets.edit]
func testNewBackupTarget(c *gin.Context) {
	var req models.BackupTargetRequest
	if !bindBackupJSON(c, &req) {
		return
	}
	ts := &services.BackupTargets{DB: middleware.GetDatabase(c)}
	t := &models.BackupTarget{}
	if err := ts.Apply(t, &req); err != nil {
		handleBackupError(c, err)
		return
	}
	runTargetTest(c, ts, t)
}

// @Summary Test a backup target
// @Description Checks the stored target; an optional body overlays unsaved changes (not saved) (Fugu)
// @Success 200 {object} BackupTargetTestResult
// @Param id path uint true "Target ID"
// @Param body body models.BackupTargetRequest false "Unsaved changes"
// @Router /api/backups/targets/{id}/test [post]
// @Security OAuth2Application[backups.targets.edit]
func testBackupTarget(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	ts := &services.BackupTargets{DB: middleware.GetDatabase(c)}
	t, err := ts.Get(id)
	if err != nil {
		handleBackupError(c, err)
		return
	}
	if c.Request.ContentLength != 0 {
		var req models.BackupTargetRequest
		dec := json.NewDecoder(io.LimitReader(c.Request.Body, maxBackupRequestBody))
		if err = dec.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			response.HandleError(c, pufferpanel.ErrFieldNotValid("body"), http.StatusBadRequest)
			return
		}
		if err = ts.Apply(t, &req); err != nil {
			handleBackupError(c, err)
			return
		}
	}
	runTargetTest(c, ts, t)
}

// savePolicyFromRequest decodes a policy body on top of the stored policy (omitted fields keep
// their value), validates it and schedules the next run.
func savePolicyFromRequest(c *gin.Context, scope, serverId string, authorize func(old, updated *models.BackupPolicy) bool) {
	db := middleware.GetDatabase(c)
	ps := &services.BackupPolicies{DB: db}
	stored, err := ps.Get(scope, serverId)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	view := models.FromBackupPolicy(stored)
	if !bindBackupJSON(c, view) {
		return
	}
	updated := *stored
	updated.Enabled = view.Enabled
	updated.Schedule = view.Schedule
	updated.IntervalMinutes = view.IntervalMinutes
	updated.Timezone = view.Timezone
	updated.KeepLast = view.KeepLast
	updated.MaxAgeDays = view.MaxAgeDays
	updated.PreCommand = view.PreCommand
	updated.PostCommand = view.PostCommand
	updated.CommandDelaySeconds = view.CommandDelaySeconds
	updated.StopServer = view.StopServer
	updated.Format = view.Format
	updated.TargetID = view.TargetID
	updated.KeepLocal = view.KeepLocal
	updated.Scope = scope
	updated.ServerID = serverId
	if updated.TargetID != nil && *updated.TargetID == 0 {
		updated.TargetID = nil
	}

	if err = services.ValidateBackupPolicy(&updated); err != nil {
		handleBackupError(c, err)
		return
	}
	if updated.TargetID != nil {
		if _, err = (&services.BackupTargets{DB: db}).Get(*updated.TargetID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				response.HandleError(c, pufferpanel.ErrFieldNotValid("targetId"), http.StatusBadRequest)
			} else {
				response.HandleError(c, err, http.StatusInternalServerError)
			}
			return
		}
	}
	if authorize != nil && !authorize(stored, &updated) {
		return
	}

	next, ok, err := services.NextBackupRun(&updated, time.Now())
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	if ok {
		updated.NextRunAt = &next
	} else {
		updated.NextRunAt = nil
	}
	if response.HandleError(c, ps.Save(&updated), http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusOK, models.FromBackupPolicy(&updated))
}

// @Summary Get the panel backup schedule
// @Success 200 {object} models.BackupPolicyView
// @Router /api/backups/panel/policy [get]
// @Security OAuth2Application[backups.panel]
func getPanelBackupPolicy(c *gin.Context) {
	p, err := (&services.BackupPolicies{DB: middleware.GetDatabase(c)}).Get(models.BackupPolicyScopePanel, "")
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusOK, models.FromBackupPolicy(p))
}

// @Summary Update the panel backup schedule
// @Description Omitted fields keep their value (Fugu)
// @Success 200 {object} models.BackupPolicyView
// @Param body body models.BackupPolicyView true "Policy"
// @Router /api/backups/panel/policy [put]
// @Security OAuth2Application[backups.panel]
func updatePanelBackupPolicy(c *gin.Context) {
	savePolicyFromRequest(c, models.BackupPolicyScopePanel, "", nil)
}

// @Summary Run a panel backup now
// @Description Backs up the panel database and config.json to the panel policy's target (Fugu)
// @Success 202 {object} models.BackupJobView
// @Router /api/backups/panel/run [post]
// @Security OAuth2Application[backups.panel]
func runPanelBackup(c *gin.Context) {
	job, err := backupRunner(c).TriggerPanelBackup(models.BackupJobTriggerManual, currentUserId(c))
	if err != nil {
		handleBackupError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, models.FromBackupJob(job))
}

func pageParams(c *gin.Context) (int, int, bool) {
	page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
	if err != nil || page < 1 {
		response.HandleError(c, pufferpanel.ErrFieldTooSmall("page", 1), http.StatusBadRequest)
		return 0, 0, false
	}
	size, err := strconv.Atoi(c.DefaultQuery("limit", strconv.Itoa(DefaultPageSize)))
	if err != nil || size < 1 || size > MaxPageSize {
		response.HandleError(c, pufferpanel.ErrFieldNotBetween("limit", 1, MaxPageSize), http.StatusBadRequest)
		return 0, 0, false
	}
	return page, size, true
}

func validJobFilter(kind, status string) bool {
	switch kind {
	case "", models.BackupJobKindServerBackup, models.BackupJobKindServerRestore, models.BackupJobKindPanelBackup:
	default:
		return false
	}
	switch status {
	case "", models.BackupJobStatusRunning, models.BackupJobStatusSuccess, models.BackupJobStatusFailed:
	default:
		return false
	}
	return true
}

func writeJobList(c *gin.Context, search services.BackupJobSearch) {
	page, size, ok := pageParams(c)
	if !ok {
		return
	}
	if !validJobFilter(search.Kind, search.Status) {
		response.HandleError(c, pufferpanel.ErrFieldNotValid("kind/status"), http.StatusBadRequest)
		return
	}
	search.Page = page
	search.PageSize = size
	list, total, err := (&services.BackupJobs{DB: middleware.GetDatabase(c)}).Search(search)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	views := make([]*models.BackupJobView, 0, len(list))
	for _, j := range list {
		views = append(views, models.FromBackupJob(j))
	}
	c.JSON(http.StatusOK, &models.BackupJobList{
		Jobs: views,
		Paging: &pufferpanel.Paging{
			Page:    uint(page),
			Size:    uint(size),
			MaxSize: MaxPageSize,
			Total:   total,
		},
	})
}

// @Summary List all backup jobs
// @Description Server and panel backup history, newest first (Fugu)
// @Success 200 {object} models.BackupJobList
// @Param kind query string false "server-backup, server-restore or panel-backup"
// @Param status query string false "running, success or failed"
// @Param serverId query string false "Server ID"
// @Param page query uint false "Page"
// @Param limit query uint false "Page size"
// @Router /api/backups/jobs [get]
// @Security OAuth2Application[backups.panel]
func listAllBackupJobs(c *gin.Context) {
	writeJobList(c, services.BackupJobSearch{Kind: c.Query("kind"), Status: c.Query("status"), ServerID: c.Query("serverId")})
}

// @Summary Get a backup job
// @Success 200 {object} models.BackupJobView
// @Param id path uint true "Job ID"
// @Router /api/backups/jobs/{id} [get]
// @Security OAuth2Application[backups.panel]
func getAnyBackupJob(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	j, err := (&services.BackupJobs{DB: middleware.GetDatabase(c)}).Get(id)
	if err != nil {
		handleBackupError(c, err)
		return
	}
	c.JSON(http.StatusOK, models.FromBackupJob(j))
}

// @Summary Download a panel backup
// @Description Streams the archive of a successful panel backup job (Fugu)
// @Success 200 {file} binary
// @Param id path uint true "Job ID"
// @Router /api/backups/jobs/{id}/download [get]
// @Security OAuth2Application[backups.panel]
func downloadPanelBackup(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	db := middleware.GetDatabase(c)
	j, err := (&services.BackupJobs{DB: db}).Get(id)
	if err != nil {
		handleBackupError(c, err)
		return
	}
	rc, size, err := jobs.OpenPanelBackup(c.Request.Context(), db, j)
	if err != nil {
		handleBackupError(c, err)
		return
	}
	defer utils.Close(rc)
	_, name := target.SplitKey(j.RemoteKey)
	if _, err = target.CleanKey(name, false); err != nil {
		name = "panel-backup.tar.gz"
	}
	c.DataFromReader(http.StatusOK, size, "application/gzip", rc, map[string]string{
		"Content-Disposition": `attachment; filename="fugu-panel-` + name + `"`,
	})
}

// @Summary Get the backup schedule of a server
// @Success 200 {object} models.BackupPolicyView
// @Param id path string true "Server ID"
// @Router /api/servers/{id}/backups/policy [get]
// @Security OAuth2Application[server.backup.view]
func getServerBackupPolicy(c *gin.Context) {
	server := getServerFromGin(c)
	p, err := (&services.BackupPolicies{DB: middleware.GetDatabase(c)}).Get(models.BackupPolicyScopeServer, server.Identifier)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusOK, models.FromBackupPolicy(p))
}

// @Summary Update the backup schedule of a server
// @Description Omitted fields keep their value. Setting console commands needs server.console.send, stopServer needs server.stop and server.start (Fugu)
// @Success 200 {object} models.BackupPolicyView
// @Param id path string true "Server ID"
// @Param body body models.BackupPolicyView true "Policy"
// @Router /api/servers/{id}/backups/policy [put]
// @Security OAuth2Application[server.backup.schedule]
func updateServerBackupPolicy(c *gin.Context) {
	server := getServerFromGin(c)
	savePolicyFromRequest(c, models.BackupPolicyScopeServer, server.Identifier, func(old, updated *models.BackupPolicy) bool {
		var need []*scopes.Scope
		if (updated.PreCommand != "" && updated.PreCommand != old.PreCommand) || (updated.PostCommand != "" && updated.PostCommand != old.PostCommand) {
			need = append(need, scopes.ScopeServerSendCommand)
		}
		if updated.StopServer && !old.StopServer {
			need = append(need, scopes.ScopeServerStop, scopes.ScopeServerStart)
		}
		return requireScopes(c, server.Identifier, need...)
	})
}

// @Summary List backup targets usable by a server
// @Description Only id, name and type are returned (Fugu)
// @Success 200 {array} models.BackupTargetSummary
// @Param id path string true "Server ID"
// @Router /api/servers/{id}/backups/targets [get]
// @Security OAuth2Application[server.backup.schedule]
func listServerBackupTargets(c *gin.Context) {
	list, err := (&services.BackupTargets{DB: middleware.GetDatabase(c)}).List()
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	res := make([]*models.BackupTargetSummary, 0, len(list))
	for _, t := range list {
		res = append(res, &models.BackupTargetSummary{ID: t.ID, Name: t.Name, Type: t.Type})
	}
	c.JSON(http.StatusOK, res)
}

// @Summary Backup features of a server's node
// @Description Nodes running upstream PufferPanel support fewer backup features (Fugu)
// @Success 200 {object} BackupCapabilities
// @Param id path string true "Server ID"
// @Router /api/servers/{id}/backups/capabilities [get]
// @Security OAuth2Application[server.backup.view]
func getServerBackupCapabilities(c *gin.Context) {
	server := getServerFromGin(c)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	fugu, reachable := jobs.NodeFeatures(ctx, &services.Node{DB: middleware.GetDatabase(c)}, &server.Node)
	caps := &BackupCapabilities{
		FuguBackups: fugu,
		Formats:     []string{servers.DefaultBackupFormat},
		Reachable:   reachable,
	}
	if fugu {
		caps.Formats = append([]string{}, servers.BackupFormats...)
		caps.LiveBackup = true
		caps.RemoteRestore = true
		caps.DeleteLocalAfterUpload = true
		caps.ReportsCompletion = true
	}
	c.JSON(http.StatusOK, caps)
}

// @Summary List backup jobs of a server
// @Description Backup and restore history, newest first (Fugu)
// @Success 200 {object} models.BackupJobList
// @Param id path string true "Server ID"
// @Param kind query string false "server-backup or server-restore"
// @Param status query string false "running, success or failed"
// @Param page query uint false "Page"
// @Param limit query uint false "Page size"
// @Router /api/servers/{id}/backups/jobs [get]
// @Security OAuth2Application[server.backup.view]
func listServerBackupJobs(c *gin.Context) {
	server := getServerFromGin(c)
	kind := c.Query("kind")
	if kind == models.BackupJobKindPanelBackup {
		response.HandleError(c, pufferpanel.ErrFieldNotValid("kind"), http.StatusBadRequest)
		return
	}
	writeJobList(c, services.BackupJobSearch{Kind: kind, Status: c.Query("status"), ServerID: server.Identifier, ServerOnly: true})
}

func getServerJob(c *gin.Context) (*models.Server, *models.BackupJob, bool) {
	server := getServerFromGin(c)
	id, ok := parseUintParam(c, "jobId")
	if !ok {
		return nil, nil, false
	}
	j, err := (&services.BackupJobs{DB: middleware.GetDatabase(c)}).Get(id)
	if err == nil && (j.ServerID != server.Identifier || j.Kind == models.BackupJobKindPanelBackup) {
		err = gorm.ErrRecordNotFound
	}
	if err != nil {
		handleBackupError(c, err)
		return nil, nil, false
	}
	return server, j, true
}

// @Summary Get a backup job of a server
// @Success 200 {object} models.BackupJobView
// @Param id path string true "Server ID"
// @Param jobId path uint true "Job ID"
// @Router /api/servers/{id}/backups/jobs/{jobId} [get]
// @Security OAuth2Application[server.backup.view]
func getServerBackupJob(c *gin.Context) {
	_, j, ok := getServerJob(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, models.FromBackupJob(j))
}

// @Summary Back up a server now
// @Description Runs a backup with the server's schedule settings (target, format, commands, retention) (Fugu)
// @Success 202 {object} models.BackupJobView
// @Param id path string true "Server ID"
// @Router /api/servers/{id}/backups/jobs [post]
// @Security OAuth2Application[server.backup.create]
func runServerBackup(c *gin.Context) {
	server := getServerFromGin(c)
	//Fugu: the caller's own backup limits on this server
	if !checkBackupLimits(c, middleware.GetDatabase(c), server) {
		return
	}
	job, err := backupRunner(c).TriggerServerBackup(server.Identifier, models.BackupJobTriggerManual, backupActor(c))
	if err != nil {
		handleBackupError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, models.FromBackupJob(job))
}

// @Summary Restore a backup job
// @Description Replaces the server files with the archive of a successful backup job, from the node or the backup target. stopServer needs server.stop and server.start (Fugu)
// @Success 202 {object} models.BackupJobView
// @Param id path string true "Server ID"
// @Param jobId path uint true "Job ID"
// @Param body body BackupRestoreRequest false "Options"
// @Router /api/servers/{id}/backups/jobs/{jobId}/restore [post]
// @Security OAuth2Application[server.backup.restore]
func restoreServerBackupJob(c *gin.Context) {
	server, source, ok := getServerJob(c)
	if !ok {
		return
	}
	var req BackupRestoreRequest
	if c.Request.ContentLength != 0 {
		dec := json.NewDecoder(io.LimitReader(c.Request.Body, maxBackupRequestBody))
		if err := dec.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			response.HandleError(c, pufferpanel.ErrFieldNotValid("body"), http.StatusBadRequest)
			return
		}
	}
	if req.StopServer && !requireScopes(c, server.Identifier, scopes.ScopeServerStop, scopes.ScopeServerStart) {
		return
	}
	job, err := backupRunner(c).TriggerServerRestore(server.Identifier, source.ID, jobs.RestoreOptions{StopServer: req.StopServer}, currentUserId(c))
	if err != nil {
		handleBackupError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, models.FromBackupJob(job))
}
