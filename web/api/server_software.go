package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
)

// Fugu: the server Software tab (docs/features/server-software.md). Software and plugin updates of one server
// for its owner, on top of the network actions and job runner. The routes work while the network screen is
// disabled; every plan and job is limited to the server of the route.

func registerServerSoftware(g *gin.RouterGroup) {
	view := middleware.RequiresPermission(scopes.ScopeServerSoftwareView)
	edit := middleware.RequiresPermission(scopes.ScopeServerSoftwareEdit)
	resolve := middleware.ResolveServerPanel
	audit := func(action string, request, response []string) gin.HandlerFunc {
		return netAudit(netAuditSpec{action: action, targetType: network.AuditTargetServer, targetParam: "serverId", request: request, response: response})
	}

	g.GET("/:serverId/software/status", view, resolve, softwareStatus)
	g.OPTIONS("/:serverId/software/status", response.CreateOptions("GET"))
	g.GET("/:serverId/software", view, resolve, softwareGet)
	g.OPTIONS("/:serverId/software", response.CreateOptions("GET"))
	g.GET("/:serverId/software/search", edit, resolve, softwareSearch)
	g.OPTIONS("/:serverId/software/search", response.CreateOptions("GET"))
	g.POST("/:serverId/software/plan", edit, resolve, softwarePlan)
	g.OPTIONS("/:serverId/software/plan", response.CreateOptions("POST"))
	g.POST("/:serverId/software/apply", edit, resolve,
		audit(network.AuditSoftwareApply, []string{"kind", "version", "build", "newMinecraft", "plugins", "all", "allowMajor", "plugin", "source", "backup", "restart"}, []string{"summary"}),
		softwareApply)
	g.OPTIONS("/:serverId/software/apply", response.CreateOptions("POST"))
	g.GET("/:serverId/software/jobs", view, resolve, softwareJobs)
	g.OPTIONS("/:serverId/software/jobs", response.CreateOptions("GET"))
	g.GET("/:serverId/software/jobs/:id", view, resolve, softwareJob)
	g.OPTIONS("/:serverId/software/jobs/:id", response.CreateOptions("GET"))
	g.POST("/:serverId/software/jobs/:id/rollback", edit, resolve, audit(network.AuditSoftwareRollback, nil, []string{"summary", "status"}), softwareRollback)
	g.OPTIONS("/:serverId/software/jobs/:id/rollback", response.CreateOptions("POST"))
	g.POST("/:serverId/software/jobs/:id/finalize", edit, resolve, audit(network.AuditSoftwareFinalize, nil, nil), softwareFinalize)
	g.OPTIONS("/:serverId/software/jobs/:id/finalize", response.CreateOptions("POST"))
}

func softwareServer(c *gin.Context) *models.Server {
	if v, ok := c.Get("server"); ok {
		if s, ok := v.(*models.Server); ok {
			return s
		}
	}
	return &models.Server{Identifier: c.Param("serverId")}
}

// softwareError writes err with the status of the Software tab routes.
func softwareError(c *gin.Context, err error) bool {
	if err == nil {
		return false
	}
	var perr *pufferpanel.Error
	if errors.As(err, &perr) {
		switch perr.Code {
		case network.ErrSoftwareUnsupported.Code, network.ErrSoftwareBusy.Code:
			response.HandleError(c, err, http.StatusConflict)
			return true
		}
	}
	return netError(c, err)
}

// @Summary Software tab eligibility
// @Description Fugu addition. Whether the server gets the Software tab: supported Minecraft server software
// @Description (Paper, Purpur, Folia, Spigot, Velocity, BungeeCord, Waterfall, Fabric, Forge, NeoForge). Cheap and
// @Description cached; non-Minecraft servers are answered from their type.
// @Success 200 {object} network.ServerSoftwareStatus
// @Param serverId path string true "Server ID"
// @Router /api/servers/{serverId}/software/status [get]
// @Security OAuth2Application[server.software.view]
func softwareStatus(c *gin.Context) {
	runner := NetworkRunner(middleware.GetDatabase(c))
	st, err := network.SoftwareStatus(c.Request.Context(), runner.Env, softwareServer(c))
	if softwareError(c, err) {
		return
	}
	c.JSON(http.StatusOK, st)
}

// @Summary Server software and plugins
// @Description Fugu addition. The detected software and version, what it can be updated to (same line by
// @Description default, newer lines separately), the installed plugins or mods with their update status and the
// @Description recent changes of the Software tab. 409 ErrServerSoftwareUnsupported for unsupported servers.
// @Success 200 {object} network.ServerSoftwareView
// @Param serverId path string true "Server ID"
// @Param search query bool false "Search the catalogs for unknown plugins (default true)"
// @Router /api/servers/{serverId}/software [get]
// @Security OAuth2Application[server.software.view]
func softwareGet(c *gin.Context) {
	runner := NetworkRunner(middleware.GetDatabase(c))
	search := queryBool(c, "search")
	v, err := network.BuildServerSoftwareView(c.Request.Context(), runner.Env, softwareServer(c).Identifier, search == nil || *search)
	if softwareError(c, err) {
		return
	}
	if !v.Eligible {
		softwareError(c, network.ErrSoftwareUnsupported)
		return
	}
	c.JSON(http.StatusOK, v)
}

// SoftwareSearchResponse is the answer of GET /api/servers/:id/software/search.
type SoftwareSearchResponse struct {
	Results  []network.SoftwareSearchResult `json:"results"`
	Warnings []string                       `json:"warnings"`
}

// @Summary Find plugins or mods to install
// @Description Fugu addition. Known plugins of the built-in registry first, then Modrinth and Hangar results
// @Description for the server's platform and Minecraft version.
// @Success 200 {object} SoftwareSearchResponse
// @Param serverId path string true "Server ID"
// @Param q query string true "Search text"
// @Router /api/servers/{serverId}/software/search [get]
// @Security OAuth2Application[server.software.edit]
func softwareSearch(c *gin.Context) {
	q := strings.TrimSpace(c.Query("q"))
	if len(q) > 100 {
		response.HandleError(c, pufferpanel.ErrFieldInvalid("q", "at most 100 characters"), http.StatusBadRequest)
		return
	}
	runner := NetworkRunner(middleware.GetDatabase(c))
	id := softwareServer(c).Identifier
	env := network.ScopedEnv(runner.Env, id)
	inv, err := network.BuildServerInventory(c.Request.Context(), env, id)
	if softwareError(c, err) {
		return
	}
	if m := inv.Member(id); m == nil || !network.SoftwareSupported(m.Software) {
		softwareError(c, network.ErrSoftwareUnsupported)
		return
	}
	results, warnings := network.SearchServerPlugins(c.Request.Context(), env, inv, id, q, 20)
	if warnings == nil {
		warnings = []string{}
	}
	c.JSON(http.StatusOK, SoftwareSearchResponse{Results: results, Warnings: warnings})
}

// bindSoftwareRequest reads a Software tab request. Unknown fields (a selector or another server) are refused.
func bindSoftwareRequest(c *gin.Context) (*network.ServerSoftwareRequest, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	req := &network.ServerSoftwareRequest{}
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(req); err != nil {
		response.HandleError(c, pufferpanel.ErrFieldInvalid("body", err.Error()), http.StatusBadRequest)
		return nil, false
	}
	if req.Backup {
		ps := &services.Permission{DB: middleware.GetDatabase(c)}
		ok, err := ps.HasPermission(netUser(c).ID, softwareServer(c).Identifier, scopes.ScopeServerBackupCreate)
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return nil, false
		}
		if !ok {
			response.HandleError(c, pufferpanel.CreateError("taking a backup needs the server.backup.create permission", "ErrServerSoftwareBackupDenied"), http.StatusForbidden)
			return nil, false
		}
	}
	return req, true
}

// @Summary Plan a software change
// @Description Fugu addition. What a change of this server would do, in plain items: a software update, plugin
// @Description updates (some or all), or installing or removing a plugin. Changes nothing (plugin jars may be
// @Description downloaded into the panel's cache).
// @Success 200 {object} network.ServerSoftwarePlan
// @Param serverId path string true "Server ID"
// @Param body body network.ServerSoftwareRequest true "The change"
// @Router /api/servers/{serverId}/software/plan [post]
// @Security OAuth2Application[server.software.edit]
func softwarePlan(c *gin.Context) {
	req, ok := bindSoftwareRequest(c)
	if !ok {
		return
	}
	runner := NetworkRunner(middleware.GetDatabase(c))
	id := softwareServer(c).Identifier
	plan, inv, _, err := network.PlanForServer(c.Request.Context(), runner.Env, id, *req)
	if softwareError(c, err) {
		return
	}
	c.JSON(http.StatusOK, network.DescribeServerPlan(plan, inv, id, *req))
}

// @Summary Apply a software change
// @Description Fugu addition. Plans the change again and runs it as a job limited to this server. With planHash,
// @Description the change is refused (409) when the server changed since the reviewed plan. 409
// @Description ErrServerSoftwareBusy while another change of the server runs.
// @Success 202 {object} network.JobView
// @Param serverId path string true "Server ID"
// @Param body body network.ServerSoftwareRequest true "The change and the reviewed plan hash"
// @Router /api/servers/{serverId}/software/apply [post]
// @Security OAuth2Application[server.software.edit]
func softwareApply(c *gin.Context) {
	req, ok := bindSoftwareRequest(c)
	if !ok {
		return
	}
	db := middleware.GetDatabase(c)
	runner := NetworkRunner(db)
	id := softwareServer(c).Identifier
	busy, err := network.SoftwareBusy(db, id)
	if softwareError(c, err) {
		return
	}
	if busy {
		softwareError(c, network.ErrSoftwareBusy)
		return
	}
	plan, inv, raw, err := network.PlanForServer(c.Request.Context(), runner.Env, id, *req)
	if softwareError(c, err) {
		return
	}
	if req.PlanHash != "" && plan.Hash != req.PlanHash {
		softwareError(c, network.ErrPlanChanged)
		return
	}
	desc := network.DescribeServerPlan(plan, inv, id, *req)
	job, err := runner.StartPlan(plan, raw, netUser(c).ID, desc.Summary)
	if softwareError(c, err) {
		return
	}
	v, err := runner.View(job.ID, false)
	if softwareError(c, err) {
		return
	}
	netAuditDetail(c, "jobId", job.ID)
	c.JSON(http.StatusAccepted, v)
}

// @Summary Software changes of a server
// @Description Fugu addition. The newest Software tab jobs of the server (software and plugin jobs that only
// @Description changed this server).
// @Success 200 {object} []network.JobView
// @Param serverId path string true "Server ID"
// @Param limit query int false "At most this many (default 10, max 50)"
// @Router /api/servers/{serverId}/software/jobs [get]
// @Security OAuth2Application[server.software.view]
func softwareJobs(c *gin.Context) {
	limit := 10
	if s := c.Query("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			response.HandleError(c, pufferpanel.ErrFieldInvalid("limit", "must be a positive number"), http.StatusBadRequest)
			return
		}
		limit = min(n, 50)
	}
	out, err := network.ServerJobs(middleware.GetDatabase(c), softwareServer(c).Identifier, limit)
	if softwareError(c, err) {
		return
	}
	c.JSON(http.StatusOK, out)
}

// softwareJobID reads the job id and checks that the job belongs to the server's Software tab.
func softwareJobID(c *gin.Context) (uint, bool) {
	id, ok := netJobID(c)
	if !ok {
		return 0, false
	}
	if softwareError(c, network.CheckServerJob(middleware.GetDatabase(c), id, softwareServer(c).Identifier)) {
		return 0, false
	}
	return id, true
}

// @Summary Get a software change
// @Description Fugu addition. A Software tab job of the server with its steps and logs.
// @Success 200 {object} network.JobView
// @Param serverId path string true "Server ID"
// @Param id path int true "Job ID"
// @Router /api/servers/{serverId}/software/jobs/{id} [get]
// @Security OAuth2Application[server.software.view]
func softwareJob(c *gin.Context) {
	id, ok := softwareJobID(c)
	if !ok {
		return
	}
	v, err := NetworkRunner(middleware.GetDatabase(c)).View(id, true)
	if softwareError(c, err) {
		return
	}
	c.JSON(http.StatusOK, v)
}

// @Summary Undo a software change
// @Description Fugu addition. Puts the replaced jars back (rollback of the job), as long as it was not confirmed.
// @Success 200 {object} network.JobView
// @Param serverId path string true "Server ID"
// @Param id path int true "Job ID"
// @Router /api/servers/{serverId}/software/jobs/{id}/rollback [post]
// @Security OAuth2Application[server.software.edit]
func softwareRollback(c *gin.Context) {
	id, ok := softwareJobID(c)
	if !ok {
		return
	}
	netAuditDetail(c, "jobId", id)
	v, err := NetworkRunner(middleware.GetDatabase(c)).Rollback(context.WithoutCancel(c.Request.Context()), id, nil)
	if softwareError(c, err) {
		return
	}
	c.JSON(http.StatusOK, v)
}

// @Summary Confirm a software change
// @Description Fugu addition. "Looks good": deletes the files kept for the rollback of the job on this server.
// @Success 200 {object} network.FinalizeView
// @Param serverId path string true "Server ID"
// @Param id path int true "Job ID"
// @Router /api/servers/{serverId}/software/jobs/{id}/finalize [post]
// @Security OAuth2Application[server.software.edit]
func softwareFinalize(c *gin.Context) {
	id, ok := softwareJobID(c)
	if !ok {
		return
	}
	netAuditDetail(c, "jobId", id)
	res, err := NetworkRunner(middleware.GetDatabase(c)).Finalize(c.Request.Context(), id, []string{softwareServer(c).Identifier})
	if softwareError(c, err) {
		return
	}
	deleted := 0
	for _, s := range res.Servers {
		deleted += len(s.Deleted)
	}
	netAuditDetail(c, "deletedFiles", deleted)
	c.JSON(http.StatusOK, res)
}
