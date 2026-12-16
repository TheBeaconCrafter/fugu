package api

import (
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/network"
)

// Fugu: temporary servers (docs/features/network.md, Temporary servers): presets, the list of temporary servers,
// and changing, cancelling, re-arming and running a temporary server's teardown.

// @Summary Temporary server presets
// @Description Fugu addition. Lifetimes for a dropdown: durationMinutes, emptyMinutes or both.
// @Success 200 {array} network.TemporaryPreset
// @Router /api/network/temporary/presets [get]
// @Security OAuth2Application[network.view]
func netTemporaryPresets(c *gin.Context) {
	c.JSON(http.StatusOK, network.TemporaryPresets)
}

// @Summary List temporary servers
// @Description Fugu addition. Read from the database only (fast); soonest teardown first.
// @Success 200 {array} network.TemporaryServer
// @Router /api/network/temporary [get]
// @Security OAuth2Application[network.view]
func netListTemporary(c *gin.Context) {
	list, err := network.ListTemporary(c.Request.Context(), netEnv(c))
	if netError(c, err) {
		return
	}
	c.JSON(http.StatusOK, list)
}

// NetworkTemporaryResponse is the answer of the temporary server changes.
type NetworkTemporaryResponse struct {
	ServerID  string                  `json:"serverId"`
	Temporary *network.TemporaryState `json:"temporary"`
	// Before is the state before the change.
	Before *network.TemporaryState `json:"before"`
}

// netTemporaryServer resolves the server parameter (id, slug, proxy name or name of a member) to an id.
func netTemporaryServer(c *gin.Context) (string, bool) {
	env := netEnv(c)
	ref := c.Param("serverId")
	if s, err := env.Servers.Get(c.Request.Context(), ref); err == nil {
		return s.Identifier, true
	}
	inv, ok := netInventory(c)
	if !ok {
		return "", false
	}
	if m := inv.Member(ref); m != nil {
		return m.ServerID, true
	}
	response404(c)
	return "", false
}

func response404(c *gin.Context) {
	netError(c, pufferpanel.ErrServerNotFound)
}

func netTemporaryAnswer(c *gin.Context, id string, ch *network.TemporaryChange) {
	// with the live empty counter
	after := network.TemporaryStateOf(netEnv(c), id)
	netAuditDetail(c, "before", ch.Before)
	netAuditDetail(c, "after", ch.After)
	c.JSON(http.StatusOK, NetworkTemporaryResponse{ServerID: id, Temporary: after, Before: ch.Before})
}

// @Summary Change a temporary server's teardown
// @Description Fugu addition. Sets or extends the lifetime and sets the empty timeout of a server the network
// @Description created (it becomes temporary when it was not). A paused teardown stays paused. 409 while the
// @Description server is being torn down.
// @Success 200 {object} NetworkTemporaryResponse
// @Param serverId path string true "Server ID"
// @Param body body network.TemporaryUpdate true "Changes"
// @Router /api/network/temporary/{serverId} [put]
// @Security OAuth2Application[network.servers.create]
func netPutTemporary(c *gin.Context) {
	var req network.TemporaryUpdate
	if !bindNetJSON(c, &req) {
		return
	}
	id, ok := netTemporaryServer(c)
	if !ok {
		return
	}
	ch, err := network.UpdateTemporary(netEnv(c), id, req)
	if netError(c, err) {
		return
	}
	netTemporaryAnswer(c, id, ch)
}

// NetworkTemporaryCancelRequest cancels a teardown.
type NetworkTemporaryCancelRequest struct {
	// Permanent clears the lifetime and empty timeout (the server is kept for good); otherwise the teardown is
	// paused and can be re-armed with the same values.
	Permanent bool `json:"permanent,omitempty"`
}

// @Summary Cancel a temporary server's teardown
// @Description Fugu addition. Pauses the teardown, or makes the server permanent. Wins against a pending
// @Description automatic teardown that has not started deleting; 409 once the teardown deletes the server.
// @Success 200 {object} NetworkTemporaryResponse
// @Param serverId path string true "Server ID"
// @Param body body NetworkTemporaryCancelRequest false "Permanent"
// @Router /api/network/temporary/{serverId}/cancel [post]
// @Security OAuth2Application[network.servers.create]
func netCancelTemporary(c *gin.Context) {
	var req NetworkTemporaryCancelRequest
	if c.Request.ContentLength != 0 && !bindNetJSON(c, &req) {
		return
	}
	id, ok := netTemporaryServer(c)
	if !ok {
		return
	}
	ch, err := network.CancelTemporary(netEnv(c), id, req.Permanent)
	if netError(c, err) {
		return
	}
	netTemporaryAnswer(c, id, ch)
}

// @Summary Re-arm a temporary server's teardown
// @Description Fugu addition. Resumes a paused teardown, optionally with new values (required when the server was
// @Description made permanent or its lifetime ended while paused).
// @Success 200 {object} NetworkTemporaryResponse
// @Param serverId path string true "Server ID"
// @Param body body network.TemporaryUpdate false "New values"
// @Router /api/network/temporary/{serverId}/resume [post]
// @Security OAuth2Application[network.servers.create]
func netResumeTemporary(c *gin.Context) {
	var req network.TemporaryUpdate
	if c.Request.ContentLength != 0 && !bindNetJSON(c, &req) {
		return
	}
	id, ok := netTemporaryServer(c)
	if !ok {
		return
	}
	ch, err := network.ResumeTemporary(netEnv(c), id, req)
	if netError(c, err) {
		return
	}
	netTemporaryAnswer(c, id, ch)
}

// @Summary Tear a temporary server down now
// @Description Fugu addition. Shortcut for a teardown job of one server the network created (needs
// @Description network.servers.create and server.delete).
// @Success 202 {object} network.JobView
// @Param serverId path string true "Server ID"
// @Router /api/network/temporary/{serverId}/teardown [post]
// @Security OAuth2Application[network.servers.create]
func netTeardownTemporary(c *gin.Context) {
	if !netActionAllowed(c, "teardown") {
		return
	}
	id, ok := netTemporaryServer(c)
	if !ok {
		return
	}
	if network.TearingDown(id) {
		netError(c, network.ErrTeardownRunning)
		return
	}
	body, _ := json.Marshal(network.TeardownRequest{Selector: network.Selector{Servers: []string{id}}})
	runner := NetworkRunner(middleware.GetDatabase(c))
	job, err := runner.Start(c.Request.Context(), "teardown", body, "", netUser(c).ID, "tear down "+id+" now")
	if netError(c, err) {
		return
	}
	v, err := runner.View(job.ID, false)
	if netError(c, err) {
		return
	}
	netAuditDetail(c, "jobId", job.ID)
	c.JSON(http.StatusAccepted, v)
}

// NetworkFinalizeRequest picks the servers to finalize (all when empty).
type NetworkFinalizeRequest struct {
	Servers []string `json:"servers,omitempty"`
}

// @Summary Finalize a network job ("looks good")
// @Description Fugu addition. Confirms a finished job: deletes the rollback files its successful steps kept
// @Description (.fugu/previous/...) on every server, or only on the given servers, through the daemon, and drops
// @Description their rollback. finalizedAt is set once no step can be rolled back any more.
// @Success 200 {object} network.FinalizeView
// @Param id path int true "Job ID"
// @Param body body NetworkFinalizeRequest false "Servers"
// @Router /api/network/jobs/{id}/finalize [post]
// @Security OAuth2Application[network.edit]
func netFinalizeJob(c *gin.Context) {
	id, ok := netJobID(c)
	if !ok {
		return
	}
	var req NetworkFinalizeRequest
	if c.Request.ContentLength != 0 && !bindNetJSON(c, &req) {
		return
	}
	res, err := NetworkRunner(middleware.GetDatabase(c)).Finalize(c.Request.Context(), id, req.Servers)
	if netError(c, err) {
		return
	}
	deleted := 0
	failed := []string{}
	for _, s := range res.Servers {
		deleted += len(s.Deleted)
		if s.Error != "" {
			failed = append(failed, s.ServerID)
		}
	}
	netAuditDetail(c, "deletedFiles", deleted)
	if len(failed) > 0 {
		netAuditDetail(c, "failedServers", failed)
	}
	c.JSON(http.StatusOK, res)
}
