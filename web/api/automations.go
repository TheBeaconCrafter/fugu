package api

import (
	"errors"
	"github.com/pufferpanel/pufferpanel/v3/audit"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/automations"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"gorm.io/gorm"
)

// Fugu automations API, see docs/features/automations.md.
//
// Visibility: users holding the global admin scope see every automation; everyone else only sees the automations
// they own (the user who last saved them). Runs are visible with their automation.

const maxAutomationBody = 1 << 20

func registerAutomations(g *gin.RouterGroup) {
	g.Handle("GET", "", middleware.RequiresPermission(scopes.ScopeAutomationsView), listAutomations)
	g.Handle("POST", "", middleware.RequiresPermission(scopes.ScopeAutomationsEdit), audit.Middleware(audit.Spec{Action: "automation.create", TargetType: audit.TargetAutomation, FromResponse: true}), createAutomation)
	g.Handle("OPTIONS", "", response.CreateOptions("GET", "POST"))

	g.Handle("GET", "/schema", middleware.RequiresPermission(scopes.ScopeAutomationsView), getAutomationSchema)
	g.Handle("OPTIONS", "/schema", response.CreateOptions("GET"))

	g.Handle("GET", "/templates", middleware.RequiresPermission(scopes.ScopeAutomationsView), getAutomationTemplates)
	g.Handle("OPTIONS", "/templates", response.CreateOptions("GET"))

	g.Handle("GET", "/export", middleware.RequiresPermission(scopes.ScopeAutomationsView), exportAutomations)
	g.Handle("OPTIONS", "/export", response.CreateOptions("GET"))

	g.Handle("POST", "/import", middleware.RequiresPermission(scopes.ScopeAutomationsEdit), audit.Middleware(audit.Spec{Action: "automation.import"}), importAutomations)
	g.Handle("OPTIONS", "/import", response.CreateOptions("POST"))

	g.Handle("GET", "/runs", middleware.RequiresPermission(scopes.ScopeAutomationsView), listAllAutomationRuns)
	g.Handle("OPTIONS", "/runs", response.CreateOptions("GET"))

	g.Handle("GET", "/runs/:runId", middleware.RequiresPermission(scopes.ScopeAutomationsView), getAutomationRun)
	g.Handle("OPTIONS", "/runs/:runId", response.CreateOptions("GET"))

	g.Handle("POST", "/runs/:runId/cancel", middleware.RequiresPermission(scopes.ScopeAutomationsRun), audit.Middleware(audit.Spec{Action: "automation.run.cancel", TargetType: "automation.run", TargetParam: "runId"}), cancelAutomationRun)
	g.Handle("OPTIONS", "/runs/:runId/cancel", response.CreateOptions("POST"))

	g.Handle("GET", "/:id", middleware.RequiresPermission(scopes.ScopeAutomationsView), getAutomation)
	g.Handle("PUT", "/:id", middleware.RequiresPermission(scopes.ScopeAutomationsEdit), audit.Middleware(audit.Spec{Action: "automation.update", TargetType: audit.TargetAutomation, TargetParam: "id", FromResponse: true}), updateAutomation)
	g.Handle("DELETE", "/:id", middleware.RequiresPermission(scopes.ScopeAutomationsEdit), audit.OnSuccess("automation.delete", audit.TargetAutomation, "id"), deleteAutomation)
	g.Handle("OPTIONS", "/:id", response.CreateOptions("GET", "PUT", "DELETE"))

	g.Handle("POST", "/:id/run", middleware.RequiresPermission(scopes.ScopeAutomationsRun), audit.OnSuccess("automation.run", audit.TargetAutomation, "id"), runAutomation)
	g.Handle("OPTIONS", "/:id/run", response.CreateOptions("POST"))

	g.Handle("GET", "/:id/runs", middleware.RequiresPermission(scopes.ScopeAutomationsView), listAutomationRuns)
	g.Handle("OPTIONS", "/:id/runs", response.CreateOptions("GET"))
}

// AutomationRunRequest is the optional body of a manual run.
type AutomationRunRequest struct {
	// Servers restricts the run to these servers out of the automation's targets.
	Servers []string `json:"servers,omitempty"`
	// Variables override the automation's variables for this run.
	Variables map[string]string `json:"variables,omitempty"`
} //@name AutomationRunRequest

func automationUser(c *gin.Context) *models.User {
	return c.MustGet("user").(*models.User)
}

// seesAllAutomations reports if the user holds the global admin scope.
func seesAllAutomations(db *gorm.DB, user *models.User) (bool, error) {
	ps := &services.Permission{DB: db}
	return ps.HasPermission(user.ID, "", scopes.ScopeAdmin)
}

// visibleAutomationQuery restricts a query on automations to those the user may see.
func visibleAutomationQuery(db *gorm.DB, user *models.User) (*gorm.DB, error) {
	all, err := seesAllAutomations(db, user)
	if err != nil {
		return nil, err
	}
	if all {
		return db, nil
	}
	return db.Where("owner_id = ?", user.ID), nil
}

// loadAutomation loads an automation by the :id parameter. It aborts with 404 when it does not exist or the user
// may not see it, so other users' automations cannot be probed.
func loadAutomation(c *gin.Context) (*models.Automation, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		c.AbortWithStatus(http.StatusNotFound)
		return nil, false
	}
	return loadAutomationById(c, uint(id))
}

func loadAutomationById(c *gin.Context, id uint) (*models.Automation, bool) {
	db := middleware.GetDatabase(c)
	query, err := visibleAutomationQuery(db, automationUser(c))
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return nil, false
	}
	a := &models.Automation{}
	err = query.Where("id = ?", id).First(a).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.AbortWithStatus(http.StatusNotFound)
		return nil, false
	}
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return nil, false
	}
	return a, true
}

func automationView(a *models.Automation) *models.AutomationView {
	v := models.FromAutomation(a)
	if e := automations.Default(); e != nil {
		v.NextRunAt = e.NextRun(a)
		v.Running = e.IsRunning(a.ID)
	} else {
		v.NextRunAt = automations.NextRun(a, time.Now())
	}
	return v
}

// @Summary Get automations
// @Description Lists the automations the user can see (all for admins, their own otherwise)
// @Success 200 {object} []models.AutomationView
// @Failure 403 {object} pufferpanel.ErrorResponse
// @Failure 500 {object} pufferpanel.ErrorResponse
// @Router /api/automations [get]
// @Security OAuth2Application[automations.view]
func listAutomations(c *gin.Context) {
	db := middleware.GetDatabase(c)
	query, err := visibleAutomationQuery(db, automationUser(c))
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	var list []*models.Automation
	if err = query.Order("name").Order("id").Find(&list).Error; response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	res := make([]*models.AutomationView, 0, len(list))
	for _, a := range list {
		res = append(res, automationView(a))
	}
	c.JSON(http.StatusOK, res)
}

// @Summary Get automation
// @Success 200 {object} models.AutomationView
// @Failure 403 {object} pufferpanel.ErrorResponse
// @Failure 404 {object} pufferpanel.ErrorResponse
// @Failure 500 {object} pufferpanel.ErrorResponse
// @Param id path uint true "Automation ID"
// @Router /api/automations/{id} [get]
// @Security OAuth2Application[automations.view]
func getAutomation(c *gin.Context) {
	a, ok := loadAutomation(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, automationView(a))
}

// @Summary Get automation schema
// @Description Step types with the JSON schema of their parameters, trigger types, events, variables and limits, for form builders
// @Success 200 {object} automations.Schema
// @Failure 403 {object} pufferpanel.ErrorResponse
// @Router /api/automations/schema [get]
// @Security OAuth2Application[automations.view]
func getAutomationSchema(c *gin.Context) {
	c.JSON(http.StatusOK, automations.GetSchema())
}

// @Summary Get automation templates
// @Description Built-in automations (e.g. "Restart with warning") the UI offers as a starting point
// @Success 200 {object} []automations.Template
// @Failure 403 {object} pufferpanel.ErrorResponse
// @Router /api/automations/templates [get]
// @Security OAuth2Application[automations.view]
func getAutomationTemplates(c *gin.Context) {
	c.JSON(http.StatusOK, automations.Templates())
}

// @Summary Create automation
// @Description The user saving an automation becomes its owner: scheduled and event runs act with their server permissions
// @Success 200 {object} models.AutomationView
// @Failure 400 {object} pufferpanel.ErrorResponse
// @Failure 403 {object} pufferpanel.ErrorResponse
// @Failure 500 {object} pufferpanel.ErrorResponse
// @Param body body models.AutomationInput true "Automation"
// @Router /api/automations [post]
// @Security OAuth2Application[automations.edit]
func createAutomation(c *gin.Context) {
	a := &models.Automation{}
	if !applyAutomationInput(c, a) {
		return
	}
	db := middleware.GetDatabase(c)
	if err := db.Create(a).Error; response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	reloadAutomation(a.ID)
	c.JSON(http.StatusOK, automationView(a))
}

// @Summary Update automation
// @Description Replaces the automation. Runs already in progress keep the old definition
// @Success 200 {object} models.AutomationView
// @Failure 400 {object} pufferpanel.ErrorResponse
// @Failure 403 {object} pufferpanel.ErrorResponse
// @Failure 404 {object} pufferpanel.ErrorResponse
// @Failure 500 {object} pufferpanel.ErrorResponse
// @Param id path uint true "Automation ID"
// @Param body body models.AutomationInput true "Automation"
// @Router /api/automations/{id} [put]
// @Security OAuth2Application[automations.edit]
func updateAutomation(c *gin.Context) {
	a, ok := loadAutomation(c)
	if !ok {
		return
	}
	if !applyAutomationInput(c, a) {
		return
	}
	db := middleware.GetDatabase(c)
	if err := db.Save(a).Error; response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	reloadAutomation(a.ID)
	c.JSON(http.StatusOK, automationView(a))
}

func reloadAutomation(id uint) {
	if e := automations.Default(); e != nil {
		if err := e.Reload(id); err != nil {
			//the automation is saved and validated, only scheduling failed
			logging.Error.Printf("automation %d: cannot schedule: %s", id, err)
		}
	}
}

// applyAutomationInput binds, validates and permission checks the request body onto a.
func applyAutomationInput(c *gin.Context, a *models.Automation) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxAutomationBody)
	in := &models.AutomationInput{}
	if err := c.ShouldBindJSON(in); err != nil {
		response.HandleError(c, automations.ErrInvalid("body", "invalid JSON: "+err.Error()), http.StatusBadRequest)
		return false
	}
	in.ApplyTo(a)
	if err := automations.Validate(a); response.HandleError(c, err, http.StatusBadRequest) {
		return false
	}
	user := automationUser(c)
	if !checkAutomationReferences(c, user, a) {
		return false
	}
	a.OwnerID = user.ID
	return true
}

// checkAutomationReferences makes sure explicit target servers and nodes exist and the saving user may run every
// step on the explicit servers, and that nested automations exist and are visible to them.
func checkAutomationReferences(c *gin.Context, user *models.User, a *models.Automation) bool {
	db := middleware.GetDatabase(c)

	if len(a.Targets.Servers) > 0 {
		var found []string
		err := db.Model(&models.Server{}).Where("identifier IN ?", a.Targets.Servers).Pluck("identifier", &found).Error
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return false
		}
		exists := map[string]bool{}
		for _, id := range found {
			exists[id] = true
		}
		perms := &automations.DBPermissions{DB: db}
		required := automations.RequiredScopes(a.Steps)
		for i, id := range a.Targets.Servers {
			allowed := exists[id]
			if allowed {
				var err error
				allowed, err = perms.HasServerScope(user.ID, id, scopes.ScopeServerView)
				if response.HandleError(c, err, http.StatusInternalServerError) {
					return false
				}
			}
			if !allowed {
				//unknown and invisible servers get the same answer, so ids cannot be probed
				response.HandleError(c, automations.ErrInvalid("targets.servers["+strconv.Itoa(i)+"]", "unknown server"), http.StatusBadRequest)
				return false
			}
			for _, s := range required {
				ok, err := perms.HasServerScope(user.ID, id, s)
				if response.HandleError(c, err, http.StatusInternalServerError) {
					return false
				}
				if !ok {
					response.HandleError(c, automations.ErrTargetPermission(id, s.Value), http.StatusForbidden)
					return false
				}
			}
		}
	}

	for i, n := range a.Targets.Nodes {
		if n == models.LocalNode.ID {
			continue
		}
		var count int64
		if err := db.Model(&models.Node{}).Where("id = ?", n).Count(&count).Error; response.HandleError(c, err, http.StatusInternalServerError) {
			return false
		}
		if count == 0 {
			response.HandleError(c, automations.ErrInvalid("targets.nodes["+strconv.Itoa(i)+"]", "unknown node"), http.StatusBadRequest)
			return false
		}
	}

	query, err := visibleAutomationQuery(db, user)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return false
	}
	for i, id := range automations.NestedAutomationIDs(a.Steps) {
		if id == 0 {
			continue
		}
		var count int64
		if err = query.Session(&gorm.Session{}).Model(&models.Automation{}).Where("id = ?", id).Count(&count).Error; response.HandleError(c, err, http.StatusInternalServerError) {
			return false
		}
		if count == 0 {
			response.HandleError(c, automations.ErrInvalid("steps["+strconv.Itoa(i)+"].params.automationId", "unknown automation"), http.StatusBadRequest)
			return false
		}
	}
	return true
}

// @Summary Delete automation
// @Description Cancels its active runs and deletes it with its run history
// @Success 204 {object} nil
// @Failure 403 {object} pufferpanel.ErrorResponse
// @Failure 404 {object} pufferpanel.ErrorResponse
// @Failure 500 {object} pufferpanel.ErrorResponse
// @Param id path uint true "Automation ID"
// @Router /api/automations/{id} [delete]
// @Security OAuth2Application[automations.edit]
func deleteAutomation(c *gin.Context) {
	a, ok := loadAutomation(c)
	if !ok {
		return
	}
	db := middleware.GetDatabase(c)
	if e := automations.Default(); e != nil {
		e.Remove(a.ID)
	}
	if err := db.Delete(&models.Automation{}, a.ID).Error; response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	if err := automations.DeleteAutomationRuns(db, a.ID); response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.Status(http.StatusNoContent)
}

// @Summary Run automation
// @Description Starts a run now (also for disabled automations). The run executes in the background; poll the run detail for progress. The servers of the run are checked against the permissions of both the owner and the calling user
// @Success 202 {object} models.AutomationRunView
// @Failure 400 {object} pufferpanel.ErrorResponse
// @Failure 403 {object} pufferpanel.ErrorResponse
// @Failure 404 {object} pufferpanel.ErrorResponse
// @Failure 409 {object} pufferpanel.ErrorResponse "The automation is already running and does not allow overlapping runs"
// @Failure 503 {object} pufferpanel.ErrorResponse "Automations are disabled"
// @Param id path uint true "Automation ID"
// @Param body body AutomationRunRequest false "Optional servers and variables"
// @Router /api/automations/{id}/run [post]
// @Security OAuth2Application[automations.run]
func runAutomation(c *gin.Context) {
	a, ok := loadAutomation(c)
	if !ok {
		return
	}
	req := &AutomationRunRequest{}
	if c.Request.ContentLength != 0 {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxAutomationBody)
		if err := c.ShouldBindJSON(req); err != nil {
			response.HandleError(c, automations.ErrInvalid("body", "invalid JSON: "+err.Error()), http.StatusBadRequest)
			return
		}
	}
	if err := automations.ValidateRunRequest(req.Servers, req.Variables); response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	e := automations.Default()
	if e == nil {
		response.HandleError(c, automations.ErrEngineUnavailable, http.StatusServiceUnavailable)
		return
	}
	userId := automationUser(c).ID
	run, err := e.Trigger(a, automations.RunRequest{Trigger: "manual", TriggeredBy: &userId, Servers: req.Servers, Variables: req.Variables})
	if errors.Is(err, automations.ErrAutomationRunning) {
		response.HandleError(c, err, http.StatusConflict)
		return
	}
	if errors.Is(err, automations.ErrEngineUnavailable) {
		response.HandleError(c, err, http.StatusServiceUnavailable)
		return
	}
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusAccepted, models.FromAutomationRun(run))
}

func runPaging(c *gin.Context) (page, size uint) {
	page, size = 1, DefaultPageSize
	if p, err := strconv.ParseUint(c.Query("page"), 10, 32); err == nil && p > 0 {
		page = uint(p)
	}
	if l, err := strconv.ParseUint(c.Query("limit"), 10, 32); err == nil && l > 0 {
		size = uint(l)
	}
	if size > MaxPageSize {
		size = MaxPageSize
	}
	return
}

var runStatuses = map[string]bool{
	models.AutomationStatusQueued:      true,
	models.AutomationStatusRunning:     true,
	models.AutomationStatusSucceeded:   true,
	models.AutomationStatusFailed:      true,
	models.AutomationStatusCancelled:   true,
	models.AutomationStatusInterrupted: true,
}

func listRuns(c *gin.Context, query *gorm.DB) {
	if status := c.Query("status"); status != "" {
		if !runStatuses[status] {
			response.HandleError(c, automations.ErrInvalid("status", "unknown status"), http.StatusBadRequest)
			return
		}
		query = query.Where("status = ?", status)
	}
	page, size := runPaging(c)
	var total int64
	if err := query.Session(&gorm.Session{}).Model(&models.AutomationRun{}).Count(&total).Error; response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	var runs []*models.AutomationRun
	err := query.Session(&gorm.Session{}).Order("created_at desc").Order("id").
		Offset(int((page - 1) * size)).Limit(int(size)).Find(&runs).Error
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	res := &models.AutomationRunList{Runs: make([]*models.AutomationRunView, 0, len(runs)), Paging: &models.AutomationPaging{Page: page, Size: size, Total: total}}
	for _, r := range runs {
		res.Runs = append(res.Runs, models.FromAutomationRun(r))
	}
	c.JSON(http.StatusOK, res)
}

// @Summary Get runs of an automation
// @Description Newest first. Nested runs (started by a "run automation" step) are listed under their own automation and carry parentRunId
// @Success 200 {object} models.AutomationRunList
// @Failure 400 {object} pufferpanel.ErrorResponse
// @Failure 403 {object} pufferpanel.ErrorResponse
// @Failure 404 {object} pufferpanel.ErrorResponse
// @Param id path uint true "Automation ID"
// @Param page query uint false "Page, from 1"
// @Param limit query uint false "Page size, at most 100"
// @Param status query string false "Only runs in this status"
// @Router /api/automations/{id}/runs [get]
// @Security OAuth2Application[automations.view]
func listAutomationRuns(c *gin.Context) {
	a, ok := loadAutomation(c)
	if !ok {
		return
	}
	db := middleware.GetDatabase(c)
	listRuns(c, db.Where("automation_id = ?", a.ID))
}

// @Summary Get runs of every automation
// @Description Newest first, limited to the automations the user can see
// @Success 200 {object} models.AutomationRunList
// @Failure 400 {object} pufferpanel.ErrorResponse
// @Failure 403 {object} pufferpanel.ErrorResponse
// @Param page query uint false "Page, from 1"
// @Param limit query uint false "Page size, at most 100"
// @Param status query string false "Only runs in this status"
// @Router /api/automations/runs [get]
// @Security OAuth2Application[automations.view]
func listAllAutomationRuns(c *gin.Context) {
	db := middleware.GetDatabase(c)
	all, err := seesAllAutomations(db, automationUser(c))
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	query := db
	if !all {
		query = db.Where("automation_id IN (?)", db.Model(&models.Automation{}).Select("id").Where("owner_id = ?", automationUser(c).ID))
	}
	listRuns(c, query)
}

// loadRun loads the run of the :runId parameter, 404 when it does not exist or its automation is not visible.
func loadRun(c *gin.Context) (*models.AutomationRun, bool) {
	runId := c.Param("runId")
	if !automations.IsRunID(runId) {
		c.AbortWithStatus(http.StatusNotFound)
		return nil, false
	}
	db := middleware.GetDatabase(c)
	run := &models.AutomationRun{}
	err := db.Where("id = ?", runId).First(run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.AbortWithStatus(http.StatusNotFound)
		return nil, false
	}
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return nil, false
	}
	if _, ok := loadAutomationById(c, run.AutomationID); !ok {
		return nil, false
	}
	return run, true
}

// @Summary Get run
// @Description The run with the state, error and logs of every step on every target server
// @Success 200 {object} models.AutomationRunDetailView
// @Failure 403 {object} pufferpanel.ErrorResponse
// @Failure 404 {object} pufferpanel.ErrorResponse
// @Param runId path string true "Run ID"
// @Router /api/automations/runs/{runId} [get]
// @Security OAuth2Application[automations.view]
func getAutomationRun(c *gin.Context) {
	run, ok := loadRun(c)
	if !ok {
		return
	}
	db := middleware.GetDatabase(c)
	var steps []*models.AutomationRunStep
	if err := db.Where("run_id = ?", run.ID).Order("id").Find(&steps).Error; response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusOK, models.FromAutomationRunDetail(run, steps))
}

// @Summary Cancel run
// @Description Cancels a queued or running run. Steps in progress are interrupted, remaining steps end as cancelled
// @Success 204 {object} nil
// @Failure 403 {object} pufferpanel.ErrorResponse
// @Failure 404 {object} pufferpanel.ErrorResponse
// @Failure 409 {object} pufferpanel.ErrorResponse "The run is not active"
// @Param runId path string true "Run ID"
// @Router /api/automations/runs/{runId}/cancel [post]
// @Security OAuth2Application[automations.run]
func cancelAutomationRun(c *gin.Context) {
	run, ok := loadRun(c)
	if !ok {
		return
	}
	e := automations.Default()
	if e == nil {
		response.HandleError(c, automations.ErrRunNotActive, http.StatusConflict)
		return
	}
	if err := e.Cancel(run.ID); errors.Is(err, automations.ErrRunNotActive) {
		response.HandleError(c, err, http.StatusConflict)
		return
	} else if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.Status(http.StatusNoContent)
}
