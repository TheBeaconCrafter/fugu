package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/response"
)

// Network proxies: access (BeaconLabs server guard + LuckPerms), free ports and spin-up (docs/features/network.md).

// @Summary Network access rules
// @Description Fugu addition. Per proxy server name: server guard rule, permission, LuckPerms groups that set it and
// @Description groups that inherit it (LuckPerms yaml/json files, or MySQL/MariaDB/PostgreSQL storage the panel can
// @Description reach), and the proxies that list it. The proxy list comes from the inventory cache.
// @Success 200 {object} network.AccessView
// @Router /api/network/access [get]
// @Security OAuth2Application[network.view]
func netGetAccess(c *gin.Context) {
	runner := NetworkRunner(middleware.GetDatabase(c))
	view, err := network.GetAccess(c.Request.Context(), runner.Env)
	if netError(c, err) {
		return
	}
	c.JSON(http.StatusOK, view)
}

// @Summary Free ports for a new server
// @Description Fugu addition. Ports of panel.network.portRange not used by any server on the node or proxy entry.
// @Success 200 {object} network.PortsView
// @Param node query string false "Node id or name (default: the node of the first proxy)"
// @Param count query int false "How many ports (default 10, max 200)"
// @Router /api/network/ports [get]
// @Security OAuth2Application[network.view]
func netFreePorts(c *gin.Context) {
	count := 10
	if s := c.Query("count"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			response.HandleError(c, pufferpanel.ErrFieldInvalid("count", "must be a positive number"), http.StatusBadRequest)
			return
		}
		count = min(n, 200)
	}
	runner := NetworkRunner(middleware.GetDatabase(c))
	view, err := network.PortsFor(c.Request.Context(), runner.Env, c.Query("node"), count)
	if netError(c, err) {
		return
	}
	c.JSON(http.StatusOK, view)
}

// NetworkSpinUpRequest is a spin-up request with the reviewed plan hash.
type NetworkSpinUpRequest struct {
	network.SpinUpRequest
	PlanHash string `json:"planHash,omitempty"`
	Summary  string `json:"summary,omitempty"`
}

// @Summary Spin up a server
// @Description Fugu addition. Shortcut for POST /api/network/jobs with action spinup: plans the spin-up again and
// @Description runs it as a job. With planHash, refused (409) when the plan changed. Needs network.servers.create
// @Description and server.create.
// @Success 202 {object} network.JobView
// @Param body body NetworkSpinUpRequest true "Spin-up request"
// @Router /api/network/servers [post]
// @Security OAuth2Application[network.servers.create]
func netSpinUp(c *gin.Context) {
	if !netActionAllowed(c, "spinup") {
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20))
	if err != nil {
		response.HandleError(c, pufferpanel.ErrFieldInvalid("body", err.Error()), http.StatusBadRequest)
		return
	}
	req := &NetworkSpinUpRequest{}
	if err := json.Unmarshal(raw, req); err != nil {
		response.HandleError(c, pufferpanel.ErrFieldInvalid("body", err.Error()), http.StatusBadRequest)
		return
	}
	body, err := json.Marshal(req.SpinUpRequest)
	if netError(c, err) {
		return
	}
	runner := NetworkRunner(middleware.GetDatabase(c))
	summary := req.Summary
	if summary == "" {
		summary = "spin up " + req.Name
	}
	job, err := runner.Start(c.Request.Context(), "spinup", body, req.PlanHash, netUser(c).ID, summary)
	if netError(c, err) {
		return
	}
	v, err := runner.View(job.ID, false)
	if netError(c, err) {
		return
	}
	c.JSON(http.StatusAccepted, v)
}

// @Summary Node addresses
// @Description Fugu addition. Every node with the addresses the network screen knows for it: public and private
// @Description host, stored extra addresses, the local node's interface addresses, resolved IPs, learned private
// @Description addresses, and the hosts proxies on other nodes already use for it (routes).
// @Success 200 {array} network.NodeAddressView
// @Router /api/network/nodes [get]
// @Security OAuth2Application[network.view]
func netListNodeAddresses(c *gin.Context) {
	runner := NetworkRunner(middleware.GetDatabase(c))
	view, err := network.ListNodeAddresses(c.Request.Context(), runner.Env)
	if netError(c, err) {
		return
	}
	c.JSON(http.StatusOK, view)
}

// @Summary Set a node's extra addresses
// @Description Fugu addition. Replaces the addresses (host names or IPs, no port) the node is reached at from
// @Description other nodes, such as a WireGuard address. The first one is used for new proxy entries on other
// @Description nodes unless their proxies already use another host for this node.
// @Success 200 {object} network.NodeAddressView
// @Param id path int true "Node id (0 for the local node)"
// @Param body body network.NodeAddressesRequest true "Addresses"
// @Router /api/network/nodes/{id}/addresses [put]
// @Security OAuth2Application[network.edit]
func netPutNodeAddresses(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		response.HandleError(c, pufferpanel.ErrFieldInvalid("id", "must be a node id"), http.StatusBadRequest)
		return
	}
	req := network.NodeAddressesRequest{}
	if !bindNetBody(c, &req, 64<<10) {
		return
	}
	runner := NetworkRunner(middleware.GetDatabase(c))
	view, err := network.PutNodeAddresses(c.Request.Context(), runner.Env, uint(id), req.Addresses)
	if netError(c, err) {
		return
	}
	c.JSON(http.StatusOK, view)
}
