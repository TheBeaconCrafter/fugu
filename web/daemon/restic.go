package daemon

import (
	"errors"
	"net/http"
	"path/filepath"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/restic"
)

// FeatureFuguRestic is listed in GET /daemon/features by daemons that answer /daemon/restic/* (Fugu addition,
// docs/features/network.md "Restic"). Upstream daemons do not have it; the panel refuses restic runs for them.
const FeatureFuguRestic = restic.FeatureRestic

var (
	resticMu      sync.Mutex
	resticManager *restic.Manager
)

// ResticManager returns the daemon's restic runner.
func ResticManager() *restic.Manager {
	resticMu.Lock()
	defer resticMu.Unlock()
	if resticManager == nil {
		resticManager = restic.NewManager(func() string {
			folder := config.ServersFolder.Value()
			if abs, err := filepath.Abs(folder); err == nil {
				return abs
			}
			return folder
		})
	}
	return resticManager
}

// SetResticManager replaces the runner (tests).
func SetResticManager(m *restic.Manager) {
	resticMu.Lock()
	defer resticMu.Unlock()
	resticManager = m
}

// StopRestic cancels running restic runs (shutdown).
func StopRestic() {
	resticMu.Lock()
	m := resticManager
	resticMu.Unlock()
	if m != nil {
		m.Stop()
	}
}

// registerRestic adds the restic routes. They are node-level and need the panel's signed request token
// (ValidateJWT), like /daemon/overview: user and server tokens cannot reach them.
func registerRestic(e *gin.RouterGroup) {
	g := e.Group("/restic", middleware.ValidateJWT)
	g.GET("/capabilities", getResticCapabilities)
	g.GET("/runs", listResticRuns)
	g.POST("/runs", startResticRun)
	g.GET("/runs/:id", getResticRun)
	g.POST("/runs/:id/cancel", cancelResticRun)

	e.Handle("OPTIONS", "/restic/capabilities", response.CreateOptions("GET"))
	e.Handle("OPTIONS", "/restic/runs", response.CreateOptions("GET", "POST"))
	e.Handle("OPTIONS", "/restic/runs/:id", response.CreateOptions("GET"))
	e.Handle("OPTIONS", "/restic/runs/:id/cancel", response.CreateOptions("POST"))
}

func resticStatus(err error) int {
	var perr *pufferpanel.Error
	if errors.As(err, &perr) {
		switch perr.Code {
		case restic.ErrInvalid.Code:
			return http.StatusBadRequest
		case restic.ErrRunNotFound.Code:
			return http.StatusNotFound
		case restic.ErrRunning.Code, restic.ErrNotRunning.Code, restic.ErrResticMissing.Code:
			return http.StatusConflict
		}
	}
	return http.StatusInternalServerError
}

// @Summary Restic capabilities of the node
// @Description Fugu addition. Whether restic and rclone are installed (and their versions), and the servers folder.
// @Success 200 {object} restic.Capabilities
// @Router /daemon/restic/capabilities [get]
// @Security OAuth2Application[none]
func getResticCapabilities(c *gin.Context) {
	c.JSON(http.StatusOK, ResticManager().Capabilities(c.Request.Context()))
}

// @Summary List restic runs
// @Description Fugu addition. The last runs of this node, newest first, without logs.
// @Success 200 {object} []restic.RunStatus
// @Router /daemon/restic/runs [get]
// @Security OAuth2Application[none]
func listResticRuns(c *gin.Context) {
	c.JSON(http.StatusOK, ResticManager().List())
}

// @Summary Start a restic run
// @Description Fugu addition. Runs restic backup (optionally init first and forget --prune after) as the daemon's
// @Description user. Secrets are passed through the environment and never echoed. 409 when a run of the same
// @Description repository is running or restic is missing.
// @Param body body restic.RunRequest true "Run"
// @Success 202 {object} restic.RunStatus
// @Router /daemon/restic/runs [post]
// @Security OAuth2Application[none]
func startResticRun(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	var req restic.RunRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.HandleError(c, pufferpanel.ErrFieldInvalid("body", err.Error()), http.StatusBadRequest)
		return
	}
	st, err := ResticManager().Start(req)
	if err != nil {
		response.HandleError(c, err, resticStatus(err))
		return
	}
	c.JSON(http.StatusAccepted, st)
}

// @Summary Get a restic run
// @Description Fugu addition. Status, progress, summary and log of a run.
// @Param id path string true "Run ID"
// @Success 200 {object} restic.RunStatus
// @Router /daemon/restic/runs/{id} [get]
// @Security OAuth2Application[none]
func getResticRun(c *gin.Context) {
	st, err := ResticManager().Get(c.Param("id"), true)
	if err != nil {
		response.HandleError(c, err, resticStatus(err))
		return
	}
	c.JSON(http.StatusOK, st)
}

// @Summary Cancel a restic run
// @Description Fugu addition. restic gets SIGINT (it removes its lock) and is killed if it does not stop.
// @Param id path string true "Run ID"
// @Success 202 {object} restic.RunStatus
// @Router /daemon/restic/runs/{id}/cancel [post]
// @Security OAuth2Application[none]
func cancelResticRun(c *gin.Context) {
	st, err := ResticManager().Cancel(c.Param("id"))
	if err != nil {
		response.HandleError(c, err, resticStatus(err))
		return
	}
	c.JSON(http.StatusAccepted, st)
}
