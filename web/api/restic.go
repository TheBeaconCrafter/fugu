package api

import (
	"errors"
	"github.com/pufferpanel/pufferpanel/v3/audit"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/restic"
	resticpanel "github.com/pufferpanel/pufferpanel/v3/restic/panel"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"gorm.io/gorm"
)

// ResticService returns the restic service; tests replace it.
var ResticService = func(db *gorm.DB) *resticpanel.Service {
	return resticpanel.Default(db)
}

// Fugu: restic backups run by the nodes (docs/features/network.md, "Restic").
func registerRestic(g *gin.RouterGroup) {
	perm := middleware.RequiresPermission(scopes.ScopeBackupRestic)
	route := func(method, path string, handlers ...gin.HandlerFunc) {
		g.Handle(method, path, handlers...)
	}
	options := func(path string, methods ...string) {
		g.Handle("OPTIONS", path, response.CreateOptions(methods...))
	}

	route("GET", "/profiles", perm, resticListProfiles)
	route("POST", "/profiles", perm, audit.Middleware(audit.Spec{Action: "restic.profile.create", TargetType: audit.TargetResticProfile, FromResponse: true}), resticCreateProfile)
	options("/profiles", "GET", "POST")
	route("GET", "/profiles/:id", perm, resticGetProfile)
	route("PUT", "/profiles/:id", perm, audit.Middleware(audit.Spec{Action: "restic.profile.update", TargetType: audit.TargetResticProfile, TargetParam: "id", FromResponse: true}), resticPutProfile)
	route("DELETE", "/profiles/:id", perm, audit.OnSuccess("restic.profile.delete", audit.TargetResticProfile, "id"), resticDeleteProfile)
	options("/profiles/:id", "GET", "PUT", "DELETE")
	route("POST", "/profiles/:id/run", perm, audit.OnSuccess("restic.profile.run", audit.TargetResticProfile, "id"), resticRunProfile)
	options("/profiles/:id/run", "POST")
	route("GET", "/runs", perm, resticListRuns)
	options("/runs", "GET")
	route("GET", "/runs/:id", perm, resticGetRun)
	options("/runs/:id", "GET")
	route("POST", "/runs/:id/cancel", perm, audit.OnSuccess("restic.run.cancel", "restic.run", "id"), resticCancelRun)
	options("/runs/:id/cancel", "POST")
	route("POST", "/import-script", perm, audit.Middleware(audit.Spec{Action: "restic.import", TargetType: audit.TargetResticProfile, FromResponse: true}), resticImportScript)
	options("/import-script", "POST")
	route("GET", "/capabilities/:nodeId", perm, resticCapabilities)
	options("/capabilities/:nodeId", "GET")
}

func resticStatusFor(err error) int {
	var perr *pufferpanel.Error
	if errors.As(err, &perr) {
		switch perr.Code {
		case restic.ErrInvalid.Code, "ErrFieldInvalid":
			return http.StatusBadRequest
		case resticpanel.ErrProfileNotFound.Code, resticpanel.ErrNodeNotFound.Code, restic.ErrRunNotFound.Code:
			return http.StatusNotFound
		case restic.ErrNodeUnsupported.Code, restic.ErrRunning.Code, restic.ErrNotRunning.Code, restic.ErrResticMissing.Code,
			resticpanel.ErrProfileBusy.Code, resticpanel.ErrSecret.Code:
			return http.StatusConflict
		case resticpanel.ErrNode.Code:
			return http.StatusBadGateway
		}
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return http.StatusNotFound
	}
	return http.StatusInternalServerError
}

func resticError(c *gin.Context, err error) bool {
	if err == nil {
		return false
	}
	response.HandleError(c, err, resticStatusFor(err))
	return true
}

func resticID(c *gin.Context, name string) (uint, bool) {
	id, err := strconv.ParseUint(c.Param(name), 10, 32)
	// node 0 is the panel's own node; profiles and runs start at 1
	if err != nil || (id == 0 && name != "nodeId") {
		response.HandleError(c, pufferpanel.ErrFieldInvalid(name, "not a number"), http.StatusBadRequest)
		return 0, false
	}
	return uint(id), true
}

func bindResticProfile(c *gin.Context) (*resticpanel.ProfileRequest, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 256<<10)
	req := &resticpanel.ProfileRequest{}
	if err := c.ShouldBindJSON(req); err != nil {
		response.HandleError(c, pufferpanel.ErrFieldInvalid("body", err.Error()), http.StatusBadRequest)
		return nil, false
	}
	return req, true
}

// @Summary List restic profiles
// @Description Fugu addition. Secrets are never returned (hasPassword, hasRcloneConfig, envKeys).
// @Success 200 {object} []resticpanel.ProfileView
// @Router /api/restic/profiles [get]
// @Security OAuth2Application[backups.restic]
func resticListProfiles(c *gin.Context) {
	list, err := ResticService(middleware.GetDatabase(c)).ListProfiles()
	if resticError(c, err) {
		return
	}
	c.JSON(http.StatusOK, list)
}

// @Summary Create a restic profile
// @Description Fugu addition. password is required; password, rcloneConfig and env are stored encrypted.
// @Param body body resticpanel.ProfileRequest true "Profile"
// @Success 201 {object} resticpanel.ProfileView
// @Router /api/restic/profiles [post]
// @Security OAuth2Application[backups.restic]
func resticCreateProfile(c *gin.Context) {
	req, ok := bindResticProfile(c)
	if !ok {
		return
	}
	v, err := ResticService(middleware.GetDatabase(c)).CreateProfile(req)
	if resticError(c, err) {
		return
	}
	c.JSON(http.StatusCreated, v)
}

// @Summary Get a restic profile
// @Success 200 {object} resticpanel.ProfileView
// @Param id path uint true "Profile ID"
// @Router /api/restic/profiles/{id} [get]
// @Security OAuth2Application[backups.restic]
func resticGetProfile(c *gin.Context) {
	id, ok := resticID(c, "id")
	if !ok {
		return
	}
	v, err := ResticService(middleware.GetDatabase(c)).GetProfile(id)
	if resticError(c, err) {
		return
	}
	c.JSON(http.StatusOK, v)
}

// @Summary Change a restic profile
// @Description Fugu addition. password, rcloneConfig and env left out (null) keep their stored values.
// @Param id path uint true "Profile ID"
// @Param body body resticpanel.ProfileRequest true "Profile"
// @Success 200 {object} resticpanel.ProfileView
// @Router /api/restic/profiles/{id} [put]
// @Security OAuth2Application[backups.restic]
func resticPutProfile(c *gin.Context) {
	id, ok := resticID(c, "id")
	if !ok {
		return
	}
	req, ok := bindResticProfile(c)
	if !ok {
		return
	}
	v, err := ResticService(middleware.GetDatabase(c)).UpdateProfile(id, req)
	if resticError(c, err) {
		return
	}
	c.JSON(http.StatusOK, v)
}

// @Summary Delete a restic profile
// @Description Fugu addition. Deletes the profile and its run history (never the repository). 409 while it runs.
// @Param id path uint true "Profile ID"
// @Success 204
// @Router /api/restic/profiles/{id} [delete]
// @Security OAuth2Application[backups.restic]
func resticDeleteProfile(c *gin.Context) {
	id, ok := resticID(c, "id")
	if !ok {
		return
	}
	if resticError(c, ResticService(middleware.GetDatabase(c)).DeleteProfile(id)) {
		return
	}
	c.Status(http.StatusNoContent)
}

// @Summary Run a restic profile now
// @Description Fugu addition. Starts restic on the profile's node and answers the run (status running); poll
// @Description GET /api/restic/runs/{id}. 409 ErrResticNodeUnsupported for nodes without the fugu-restic feature
// @Description (upstream daemons), 409 ErrResticProfileBusy while a run of the profile is running.
// @Param id path uint true "Profile ID"
// @Success 202 {object} resticpanel.RunView
// @Router /api/restic/profiles/{id}/run [post]
// @Security OAuth2Application[backups.restic]
func resticRunProfile(c *gin.Context) {
	id, ok := resticID(c, "id")
	if !ok {
		return
	}
	v, err := ResticService(middleware.GetDatabase(c)).Run(c.Request.Context(), id, resticpanel.TriggerManual, netUser(c).ID, nil)
	if resticError(c, err) {
		return
	}
	c.JSON(http.StatusAccepted, v)
}

// @Summary List restic runs
// @Description Fugu addition. Newest first, without logs.
// @Param profile query uint false "Only runs of this profile"
// @Param limit query int false "At most this many (default 50, max 500)"
// @Success 200 {object} []resticpanel.RunView
// @Router /api/restic/runs [get]
// @Security OAuth2Application[backups.restic]
func resticListRuns(c *gin.Context) {
	limit := 50
	if s := c.Query("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			response.HandleError(c, pufferpanel.ErrFieldInvalid("limit", "not a positive number"), http.StatusBadRequest)
			return
		}
		limit = min(n, 500)
	}
	var profile uint
	if s := c.Query("profile"); s != "" {
		n, err := strconv.ParseUint(s, 10, 32)
		if err != nil {
			response.HandleError(c, pufferpanel.ErrFieldInvalid("profile", "not a number"), http.StatusBadRequest)
			return
		}
		profile = uint(n)
	}
	list, err := ResticService(middleware.GetDatabase(c)).ListRuns(profile, limit)
	if resticError(c, err) {
		return
	}
	c.JSON(http.StatusOK, list)
}

// @Summary Get a restic run
// @Description Fugu addition. Status, progress, summary, snapshot id, bytes added, duration and log.
// @Param id path uint true "Run ID"
// @Success 200 {object} resticpanel.RunView
// @Router /api/restic/runs/{id} [get]
// @Security OAuth2Application[backups.restic]
func resticGetRun(c *gin.Context) {
	id, ok := resticID(c, "id")
	if !ok {
		return
	}
	v, err := ResticService(middleware.GetDatabase(c)).GetRun(id, true)
	if resticError(c, err) {
		return
	}
	c.JSON(http.StatusOK, v)
}

// @Summary Cancel a restic run
// @Description Fugu addition. The node stops restic (SIGINT, restic removes its lock).
// @Param id path uint true "Run ID"
// @Success 202 {object} resticpanel.RunView
// @Router /api/restic/runs/{id}/cancel [post]
// @Security OAuth2Application[backups.restic]
func resticCancelRun(c *gin.Context) {
	id, ok := resticID(c, "id")
	if !ok {
		return
	}
	v, err := ResticService(middleware.GetDatabase(c)).CancelRun(c.Request.Context(), id)
	if resticError(c, err) {
		return
	}
	c.JSON(http.StatusAccepted, v)
}

// ResticImportRequest is the body of POST /api/restic/import-script.
type ResticImportRequest struct {
	Script string `json:"script"`
}

// @Summary Draft a restic profile from a backup script
// @Description Fugu addition. Parses a bash backup script (variables, arrays, export, restic -r/--repo,
// @Description --password-file, --tag, --host, --exclude, RESTIC_REPOSITORY, ...) into a profile draft and notes
// @Description about what could not be mapped. The script is never executed. Nothing is saved.
// @Param body body ResticImportRequest true "Script"
// @Success 200 {object} restic.ImportResult
// @Router /api/restic/import-script [post]
// @Security OAuth2Application[backups.restic]
func resticImportScript(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, restic.MaxScript+4096)
	var req ResticImportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.HandleError(c, pufferpanel.ErrFieldInvalid("body", err.Error()), http.StatusBadRequest)
		return
	}
	if req.Script == "" {
		response.HandleError(c, pufferpanel.ErrFieldRequired("script"), http.StatusBadRequest)
		return
	}
	c.JSON(http.StatusOK, restic.ParseScript(req.Script))
}

// @Summary Restic capabilities of a node
// @Description Fugu addition. Whether the node supports restic (supported: false for upstream daemons) and
// @Description whether restic and rclone are installed, with versions and the node's servers folder.
// @Param nodeId path uint true "Node ID"
// @Success 200 {object} resticpanel.CapabilitiesView
// @Router /api/restic/capabilities/{nodeId} [get]
// @Security OAuth2Application[backups.restic]
func resticCapabilities(c *gin.Context) {
	id, ok := resticID(c, "nodeId")
	if !ok {
		return
	}
	v, err := ResticService(middleware.GetDatabase(c)).Capabilities(c.Request.Context(), id)
	if resticError(c, err) {
		return
	}
	c.JSON(http.StatusOK, v)
}
