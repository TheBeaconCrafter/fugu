package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"gorm.io/gorm"
)

// Fugu: the Minecraft network screen (docs/features/network.md). The handlers of each part live in their own
// file: network_inventory.go (members, groups, plugins, catalog, artifacts), network_config.go (config sets,
// blueprints, key files, declarative), network_proxy.go (access, spin-up) and restic.go.

// ErrNetworkDisabled is returned while panel.network.enable is off.
var ErrNetworkDisabled = pufferpanel.CreateError("the network screen is disabled in the panel settings", "ErrNetworkDisabled")

// NetworkRunner returns the job runner; tests replace it.
var NetworkRunner = func(db *gorm.DB) *network.Runner {
	return network.Default(db)
}

// networkActionScopes are the scopes an action needs on top of network.edit.
var networkActionScopes = map[string][]*scopes.Scope{
	"spinup":   {scopes.ScopeNetworkServersCreate, scopes.ScopeServerCreate},
	"teardown": {scopes.ScopeNetworkServersCreate, scopes.ScopeServerDelete},
	// Fugu: moving a server to another node is for panel admins only (docs/features/server-move.md)
	"move": {scopes.ScopeAdmin},
}

func registerNetwork(g *gin.RouterGroup) {
	view := middleware.RequiresPermission(scopes.ScopeNetworkView)
	edit := middleware.RequiresPermission(scopes.ScopeNetworkEdit)
	create := middleware.RequiresPermission(scopes.ScopeNetworkServersCreate)

	route := func(method, path string, handlers ...gin.HandlerFunc) {
		g.Handle(method, path, handlers...)
	}
	options := func(path string, methods ...string) {
		g.Handle("OPTIONS", path, response.CreateOptions(methods...))
	}

	route("GET", "/status", view, netStatus)
	options("/status", "GET")

	// inventory (network_inventory.go)
	route("GET", "", view, netEnabled, netOverview)
	options("", "GET")
	route("GET", "/members/:serverId", view, netEnabled, netGetMember)
	route("PUT", "/members/:serverId", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditMemberUpdate, targetType: network.AuditTargetServer, targetParam: "serverId", request: []string{"role", "proxyName", "software", "notes", "groups", "blueprintId"}}), netPutMember)
	options("/members/:serverId", "GET", "PUT")
	route("POST", "/members/refresh", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditMembersRefresh, targetType: network.AuditTargetNetwork, request: []string{"servers"}}), netRefreshMembers)
	options("/members/refresh", "POST")
	route("GET", "/excluded", view, netEnabled, netListExcluded)
	route("POST", "/excluded", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditExclude, targetType: network.AuditTargetServer, request: []string{"servers"}, targetFrom: "servers"}), netExcludeServers)
	options("/excluded", "GET", "POST")
	route("DELETE", "/excluded/:serverId", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditInclude, targetType: network.AuditTargetServer, targetParam: "serverId"}), netIncludeServer)
	options("/excluded/:serverId", "DELETE")
	route("GET", "/groups", view, netEnabled, netListGroups)
	route("POST", "/groups", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditGroupCreate, targetType: network.AuditTargetGroup, request: []string{"servers", "match"}, targetFrom: "name"}), netCreateGroup)
	options("/groups", "GET", "POST")
	route("GET", "/groups/:name", view, netEnabled, netGetGroup)
	route("PUT", "/groups/:name", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditGroupUpdate, targetType: network.AuditTargetGroup, targetParam: "name", request: []string{"display", "servers", "match"}}), netPutGroup)
	route("DELETE", "/groups/:name", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditGroupDelete, targetType: network.AuditTargetGroup, targetParam: "name"}), netDeleteGroup)
	options("/groups/:name", "GET", "PUT", "DELETE")
	route("GET", "/plugins", view, netEnabled, netPluginMatrix)
	options("/plugins", "GET")
	route("GET", "/plugins/updates", view, netEnabled, netPluginUpdates)
	options("/plugins/updates", "GET")
	route("GET", "/plugins/resolve", view, netEnabled, netResolvePlugin)
	route("POST", "/plugins/resolve", view, netEnabled, netResolvePlugins)
	options("/plugins/resolve", "GET", "POST")
	route("GET", "/plugins/registry", view, netEnabled, netPluginRegistry)
	options("/plugins/registry", "GET")
	route("GET", "/plugins/mappings", view, netEnabled, netListPluginMappings)
	options("/plugins/mappings", "GET")
	route("PUT", "/plugins/mappings/:plugin", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditPluginMappingSet, targetType: network.AuditTargetPlugin, targetParam: "plugin", request: []string{"platform", "source", "id", "asset", "prerelease"}}), netPutPluginMapping)
	route("DELETE", "/plugins/mappings/:plugin", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditPluginMappingDelete, targetType: network.AuditTargetPlugin, targetParam: "plugin", query: []string{"platform"}}), netDeletePluginMapping)
	options("/plugins/mappings/:plugin", "PUT", "DELETE")
	route("GET", "/catalog/software/:type", view, netEnabled, netCatalogVersions)
	options("/catalog/software/:type", "GET")
	route("GET", "/catalog/software/:type/:version", view, netEnabled, netCatalogBuilds)
	options("/catalog/software/:type/:version", "GET")
	route("GET", "/catalog/plugins/search", view, netEnabled, netCatalogPluginSearch)
	options("/catalog/plugins/search", "GET")
	route("GET", "/catalog/plugins/:source/:id/versions", view, netEnabled, netCatalogPluginVersions)
	options("/catalog/plugins/:source/:id/versions", "GET")
	route("GET", "/artifacts", view, netEnabled, netListArtifacts)
	route("POST", "/artifacts", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditArtifactUpload, targetType: network.AuditTargetArtifact, response: []string{"sha256", "fileName", "version", "source"}}), netUploadArtifact)
	options("/artifacts", "GET", "POST")
	route("DELETE", "/artifacts/:sha256", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditArtifactDelete, targetType: network.AuditTargetArtifact, targetParam: "sha256"}), netDeleteArtifact)
	options("/artifacts/:sha256", "DELETE")

	// config (network_config.go)
	route("GET", "/configsets", view, netEnabled, netListConfigSets)
	route("POST", "/configsets", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditConfigSetCreate, targetType: network.AuditTargetConfigSet}), netCreateConfigSet)
	options("/configsets", "GET", "POST")
	route("GET", "/configsets/:id", view, netEnabled, netGetConfigSet)
	route("PUT", "/configsets/:id", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditConfigSetUpdate, targetType: network.AuditTargetConfigSet, targetParam: "id", request: []string{"name"}}), netPutConfigSet)
	route("DELETE", "/configsets/:id", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditConfigSetDelete, targetType: network.AuditTargetConfigSet, targetParam: "id"}), netDeleteConfigSet)
	options("/configsets/:id", "GET", "PUT", "DELETE")
	route("POST", "/configsets/:id/preview", view, netEnabled, netPreviewConfigSet)
	options("/configsets/:id/preview", "POST")
	route("GET", "/blueprints", view, netEnabled, netListBlueprints)
	route("POST", "/blueprints", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditBlueprintCreate, targetType: network.AuditTargetBlueprint}), netCreateBlueprint)
	options("/blueprints", "GET", "POST")
	route("GET", "/blueprints/:id", view, netEnabled, netGetBlueprint)
	route("PUT", "/blueprints/:id", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditBlueprintUpdate, targetType: network.AuditTargetBlueprint, targetParam: "id", request: []string{"name", "display"}}), netPutBlueprint)
	route("DELETE", "/blueprints/:id", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditBlueprintDelete, targetType: network.AuditTargetBlueprint, targetParam: "id"}), netDeleteBlueprint)
	options("/blueprints/:id", "GET", "PUT", "DELETE")
	route("POST", "/blueprints/:id/import", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditBlueprintImport, targetType: network.AuditTargetBlueprint, targetParam: "id", request: []string{"server", "files", "plugins", "template"}}), netImportBlueprint)
	options("/blueprints/:id/import", "POST")
	route("GET", "/blueprint-templates", view, netEnabled, netListBlueprintTemplates)
	options("/blueprint-templates", "GET")
	route("POST", "/blueprint-templates/:id", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditBlueprintCreate, targetType: network.AuditTargetBlueprint, request: []string{"name", "display"}}), netCreateBlueprintFromTemplate)
	options("/blueprint-templates/:id", "POST")
	route("GET", "/autoupdate", view, netEnabled, netAutoUpdateStatus)
	options("/autoupdate", "GET")
	route("GET", "/files/:serverId", edit, netEnabled, netGetKeyFile)
	route("PUT", "/files/:serverId", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditFileUpdate, targetType: network.AuditTargetServer, targetParam: "serverId", query: []string{"path"}}), netPutKeyFile)
	options("/files/:serverId", "GET", "PUT")
	route("GET", "/keyfiles/:serverId", edit, netEnabled, netListKeyFiles)
	options("/keyfiles/:serverId", "GET")
	route("GET", "/secrets", view, netEnabled, netListSecrets)
	options("/secrets", "GET")
	route("PUT", "/secrets/:name", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditSecretSet, targetType: network.AuditTargetSecret, targetParam: "name"}), netPutSecret)
	route("DELETE", "/secrets/:name", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditSecretDelete, targetType: network.AuditTargetSecret, targetParam: "name"}), netDeleteSecret)
	options("/secrets/:name", "PUT", "DELETE")
	route("GET", "/declarative", view, netEnabled, netExportDeclarative)
	options("/declarative", "GET")
	route("POST", "/declarative/plan", edit, netEnabled, netPlanDeclarative)
	options("/declarative/plan", "POST")
	route("POST", "/declarative/apply", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditDeclarativeApply, targetType: network.AuditTargetNetwork, request: []string{"planHash", "skipFiles"}}), netApplyDeclarative)
	options("/declarative/apply", "POST")

	// proxies and spin-up (network_proxy.go)
	route("GET", "/access", view, netEnabled, netGetAccess)
	options("/access", "GET")
	route("GET", "/ports", view, netEnabled, netFreePorts)
	options("/ports", "GET")
	route("POST", "/servers", create, netEnabled, netAudit(netAuditSpec{action: network.AuditServerSpinUp, targetType: network.AuditTargetJob, request: []string{"name", "node", "port", "blueprintId", "temporary", "proxies", "groups"}, response: []string{"action", "summary"}}), netSpinUp)
	options("/servers", "POST")
	route("GET", "/nodes", view, netEnabled, netListNodeAddresses)
	options("/nodes", "GET")
	route("PUT", "/nodes/:id/addresses", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditNodeAddresses, targetType: network.AuditTargetNode, targetParam: "id", request: []string{"addresses"}}), netPutNodeAddresses)
	options("/nodes/:id/addresses", "PUT")

	// temporary servers (network_temporary.go)
	route("GET", "/temporary", view, netEnabled, netListTemporary)
	options("/temporary", "GET")
	route("GET", "/temporary/presets", view, netEnabled, netTemporaryPresets)
	options("/temporary/presets", "GET")
	route("PUT", "/temporary/:serverId", create, netEnabled, netAudit(netAuditSpec{action: network.AuditTemporaryUpdate, targetType: network.AuditTargetServer, targetParam: "serverId", request: []string{"preset", "expiresAt", "durationMinutes", "extendMinutes", "emptyMinutes"}}), netPutTemporary)
	options("/temporary/:serverId", "PUT")
	route("POST", "/temporary/:serverId/cancel", create, netEnabled, netAudit(netAuditSpec{action: network.AuditTemporaryCancel, targetType: network.AuditTargetServer, targetParam: "serverId", request: []string{"permanent"}}), netCancelTemporary)
	options("/temporary/:serverId/cancel", "POST")
	route("POST", "/temporary/:serverId/resume", create, netEnabled, netAudit(netAuditSpec{action: network.AuditTemporaryResume, targetType: network.AuditTargetServer, targetParam: "serverId", request: []string{"preset", "expiresAt", "durationMinutes", "extendMinutes", "emptyMinutes"}}), netResumeTemporary)
	options("/temporary/:serverId/resume", "POST")
	route("POST", "/temporary/:serverId/teardown", create, netEnabled, netAudit(netAuditSpec{action: network.AuditTemporaryTeardown, targetType: network.AuditTargetServer, targetParam: "serverId"}), netTeardownTemporary)
	options("/temporary/:serverId/teardown", "POST")

	// plans and jobs (this file)
	route("POST", "/plan", edit, netEnabled, netPlan)
	options("/plan", "POST")
	route("GET", "/jobs", view, netEnabled, netListJobs)
	route("POST", "/jobs", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditJobStart, targetType: network.AuditTargetJob, request: []string{"action", "planHash"}, response: []string{"action", "summary"}, actionOf: jobStartAudit}), netStartJob)
	options("/jobs", "GET", "POST")
	route("GET", "/jobs/:id", view, netEnabled, netGetJob)
	options("/jobs/:id", "GET")
	route("POST", "/jobs/:id/cancel", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditJobCancel, targetType: network.AuditTargetJob, targetParam: "id"}), netCancelJob)
	options("/jobs/:id/cancel", "POST")
	route("POST", "/jobs/:id/finalize", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditJobFinalize, targetType: network.AuditTargetJob, targetParam: "id", request: []string{"servers"}, response: []string{"action", "finalizedAt"}}), netFinalizeJob)
	options("/jobs/:id/finalize", "POST")
	route("POST", "/jobs/:id/rollback", edit, netEnabled, netAudit(netAuditSpec{action: network.AuditJobRollback, targetType: network.AuditTargetJob, targetParam: "id", request: []string{"steps"}, response: []string{"action", "status"}}), netRollbackJob)
	options("/jobs/:id/rollback", "POST")
}

// netEnabled stops requests while the network screen is switched off.
func netEnabled(c *gin.Context) {
	if !config.NetworkEnabled.Value() {
		response.HandleError(c, ErrNetworkDisabled, http.StatusConflict)
		c.Abort()
		return
	}
	c.Next()
}

// netNotImplemented answers routes whose part is not built yet.
func netNotImplemented(c *gin.Context) {
	response.HandleError(c, network.ErrNotImplemented, http.StatusNotImplemented)
}

// netStatusFor maps network errors to HTTP status codes.
func netStatusFor(err error) int {
	var perr *pufferpanel.Error
	if errors.As(err, &perr) {
		switch perr.Code {
		case network.ErrJobNotFound.Code, network.ErrNotFound.Code, pufferpanel.ErrServerNotFound.Code, network.ErrNodeNotFound.Code,
			network.ErrGroupNotFound.Code, network.ErrArtifactNotFound.Code, network.ErrCatalogNotFound.Code:
			return http.StatusNotFound
		case network.ErrGroupExists.Code:
			return http.StatusConflict
		case network.ErrArtifactTooLarge.Code:
			return http.StatusRequestEntityTooLarge
		case network.ErrCatalogUpstream.Code, network.ErrChecksumMismatch.Code:
			return http.StatusBadGateway
		case network.ErrCatalogRateLimited.Code:
			return http.StatusTooManyRequests
		case network.ErrCatalogUnsupported.Code, network.ErrNotAJar.Code, network.ErrUnsupportedURL.Code:
			return http.StatusBadRequest
		case network.ErrPlanChanged.Code, network.ErrJobRunning.Code, network.ErrJobNotRunning.Code, network.ErrNothingToUndo.Code,
			network.ErrTeardownRunning.Code, network.ErrNotTemporary.Code, network.ErrJobNotFinished.Code:
			return http.StatusConflict
		case network.ErrNotImplemented.Code:
			return http.StatusNotImplemented
		case network.ErrDaemon.Code:
			return http.StatusBadGateway
		case network.ErrUnknownAction.Code, network.ErrFileTooLarge.Code, network.ErrInvalidCommand.Code,
			network.ErrFolderNotEmpty.Code, network.ErrInvalidRequest.Code, pufferpanel.ErrIllegalFileAccess.Code:
			return http.StatusBadRequest
		}
		if perr.Code == "ErrFieldInvalid" || perr.Code == "ErrInvalidField" || perr.Code == "ErrFieldRequired" {
			return http.StatusBadRequest
		}
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return http.StatusNotFound
	}
	var syn *json.SyntaxError
	var typ *json.UnmarshalTypeError
	if errors.As(err, &syn) || errors.As(err, &typ) {
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

// netError writes err with its status and reports whether there was one.
func netError(c *gin.Context, err error) bool {
	if err == nil {
		return false
	}
	response.HandleError(c, err, netStatusFor(err))
	return true
}

func netUser(c *gin.Context) *models.User {
	if u, ok := c.Get("user"); ok {
		if user, ok := u.(*models.User); ok {
			return user
		}
	}
	return &models.User{}
}

// NetworkStatus tells the frontend whether to show the network screen.
type NetworkStatus struct {
	Enabled   bool     `json:"enabled"`
	Actions   []string `json:"actions"`
	PortRange string   `json:"portRange"`
}

// @Summary Network screen status
// @Description Fugu addition. Works while the screen is disabled, so the frontend can decide to show it.
// @Success 200 {object} NetworkStatus
// @Router /api/network/status [get]
// @Security OAuth2Application[network.view]
func netStatus(c *gin.Context) {
	c.JSON(http.StatusOK, NetworkStatus{
		Enabled:   config.NetworkEnabled.Value(),
		Actions:   network.ActionNames(),
		PortRange: config.NetworkPortRange.Value(),
	})
}

// NetworkPlanRequest asks for a plan or starts a job.
type NetworkPlanRequest struct {
	Action  string          `json:"action"`
	Request json.RawMessage `json:"request"`
	// PlanHash, when set, refuses the job if a fresh plan differs from the reviewed one.
	PlanHash string `json:"planHash,omitempty"`
	Summary  string `json:"summary,omitempty"`
}

func bindPlanRequest(c *gin.Context) (*NetworkPlanRequest, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	req := &NetworkPlanRequest{}
	if err := c.ShouldBindJSON(req); err != nil {
		response.HandleError(c, pufferpanel.ErrFieldInvalid("body", err.Error()), http.StatusBadRequest)
		return nil, false
	}
	if req.Action == "" {
		response.HandleError(c, pufferpanel.ErrFieldRequired("action"), http.StatusBadRequest)
		return nil, false
	}
	if len(req.Request) == 0 || string(req.Request) == "null" {
		req.Request = json.RawMessage("{}")
	}
	return req, true
}

// netActionAllowed checks the scopes an action needs on top of network.edit.
func netActionAllowed(c *gin.Context, action string) bool {
	extra := networkActionScopes[action]
	if len(extra) == 0 {
		return true
	}
	ps := &services.Permission{DB: middleware.GetDatabase(c)}
	user := netUser(c)
	for _, s := range extra {
		ok, err := ps.HasPermission(user.ID, "", s)
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return false
		}
		if !ok {
			c.AbortWithStatus(http.StatusForbidden)
			return false
		}
	}
	return true
}

// @Summary Plan a network action
// @Description Fugu addition. Computes what an action would change, without changing anything.
// @Success 200 {object} network.Plan
// @Param body body NetworkPlanRequest true "Action and its request"
// @Router /api/network/plan [post]
// @Security OAuth2Application[network.edit]
func netPlan(c *gin.Context) {
	req, ok := bindPlanRequest(c)
	if !ok || !netActionAllowed(c, req.Action) {
		return
	}
	runner := NetworkRunner(middleware.GetDatabase(c))
	plan, err := network.PlanFor(c.Request.Context(), runner.Env, req.Action, req.Request)
	if netError(c, err) {
		return
	}
	c.JSON(http.StatusOK, plan)
}

// @Summary Start a network job
// @Description Fugu addition. Plans the action again and runs it in the background. With planHash, the job is
// @Description refused (409) when the servers changed since the reviewed plan.
// @Success 202 {object} network.JobView
// @Param body body NetworkPlanRequest true "Action, its request and the reviewed plan hash"
// @Router /api/network/jobs [post]
// @Security OAuth2Application[network.edit]
func netStartJob(c *gin.Context) {
	req, ok := bindPlanRequest(c)
	if !ok || !netActionAllowed(c, req.Action) {
		return
	}
	runner := NetworkRunner(middleware.GetDatabase(c))
	job, err := runner.Start(c.Request.Context(), req.Action, req.Request, req.PlanHash, netUser(c).ID, req.Summary)
	if netError(c, err) {
		return
	}
	v, err := runner.View(job.ID, false)
	if netError(c, err) {
		return
	}
	c.JSON(http.StatusAccepted, v)
}

// @Summary List network jobs
// @Description Fugu addition. Newest first, without step logs.
// @Success 200 {object} []network.JobView
// @Param limit query int false "At most this many (default 50, max 500)"
// @Param active query bool false "Only pending and running jobs"
// @Router /api/network/jobs [get]
// @Security OAuth2Application[network.view]
func netListJobs(c *gin.Context) {
	limit := 50
	if s := c.Query("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			response.HandleError(c, pufferpanel.ErrFieldInvalid("limit", "must be a positive number"), http.StatusBadRequest)
			return
		}
		limit = min(n, 500)
	}
	active := c.Query("active") == "true" || c.Query("active") == "1"
	jobs, err := NetworkRunner(middleware.GetDatabase(c)).List(limit, active)
	if netError(c, err) {
		return
	}
	c.JSON(http.StatusOK, jobs)
}

func netJobID(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		response.HandleError(c, network.ErrJobNotFound, http.StatusNotFound)
		return 0, false
	}
	return uint(id), true
}

// @Summary Get a network job
// @Description Fugu addition. The job with its steps and their logs.
// @Success 200 {object} network.JobView
// @Param id path int true "Job ID"
// @Router /api/network/jobs/{id} [get]
// @Security OAuth2Application[network.view]
func netGetJob(c *gin.Context) {
	id, ok := netJobID(c)
	if !ok {
		return
	}
	v, err := NetworkRunner(middleware.GetDatabase(c)).View(id, true)
	if netError(c, err) {
		return
	}
	c.JSON(http.StatusOK, v)
}

// @Summary Cancel a network job
// @Description Fugu addition. Steps not started are cancelled; running steps are asked to stop.
// @Success 204 {object} nil
// @Param id path int true "Job ID"
// @Router /api/network/jobs/{id}/cancel [post]
// @Security OAuth2Application[network.edit]
func netCancelJob(c *gin.Context) {
	id, ok := netJobID(c)
	if !ok {
		return
	}
	if netError(c, NetworkRunner(middleware.GetDatabase(c)).Cancel(id)) {
		return
	}
	c.Status(http.StatusNoContent)
}

// NetworkRollbackRequest picks the steps to roll back (all successful steps when empty).
type NetworkRollbackRequest struct {
	Steps []uint `json:"steps,omitempty"`
}

// @Summary Roll a network job back
// @Description Fugu addition. Undoes the successful steps of a finished job (or the given steps), newest first.
// @Success 200 {object} network.JobView
// @Param id path int true "Job ID"
// @Param body body NetworkRollbackRequest false "Steps"
// @Router /api/network/jobs/{id}/rollback [post]
// @Security OAuth2Application[network.edit]
func netRollbackJob(c *gin.Context) {
	id, ok := netJobID(c)
	if !ok {
		return
	}
	req := &NetworkRollbackRequest{}
	if c.Request.ContentLength != 0 {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
		if err := c.ShouldBindJSON(req); err != nil {
			response.HandleError(c, pufferpanel.ErrFieldInvalid("body", err.Error()), http.StatusBadRequest)
			return
		}
	}
	v, err := NetworkRunner(middleware.GetDatabase(c)).Rollback(context.WithoutCancel(c.Request.Context()), id, req.Steps)
	if netError(c, err) {
		return
	}
	c.JSON(http.StatusOK, v)
}
