package daemon

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/servers"
)

// FeatureFuguMove is listed in GET /daemon/features by daemons that can take part in moving a server to
// another node (docs/features/server-move.md): GET and PUT /daemon/server/:id/scheduler. Moves also need
// FeatureFuguBackups.
const FeatureFuguMove = "fugu-move"

// getScheduler returns every scheduled task of a server, with operations, and the scheduler settings
// (upstream's task routes leave the operations out).
func getScheduler(c *gin.Context) {
	server := getServerFromGin(c)
	if server.Scheduler == nil {
		response.HandleError(c, pufferpanel.ErrServerNotFound, http.StatusInternalServerError)
		return
	}
	c.JSON(http.StatusOK, server.Scheduler.Export())
}

// putScheduler replaces every scheduled task and the scheduler settings of a server.
func putScheduler(c *gin.Context) {
	server := getServerFromGin(c)
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20)
	var st servers.SchedulerState
	if err := c.ShouldBindJSON(&st); err != nil {
		response.HandleError(c, pufferpanel.ErrFieldInvalid("body", err.Error()), http.StatusBadRequest)
		return
	}
	if server.Scheduler == nil {
		response.HandleError(c, pufferpanel.ErrServerNotFound, http.StatusInternalServerError)
		return
	}
	if err := server.Scheduler.Replace(st); err != nil {
		response.HandleError(c, pufferpanel.ErrFieldInvalid("tasks", err.Error()), http.StatusBadRequest)
		return
	}
	c.Status(http.StatusNoContent)
}
