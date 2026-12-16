package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/response"
)

// Servers excluded from the network screen (docs/features/network.md, "Excluded servers").

// NetworkExcludeRequest names servers to exclude: server ids, slugs, proxy names or names.
type NetworkExcludeRequest struct {
	Servers []string `json:"servers"`
}

// @Summary List excluded servers
// @Description Fugu addition. Servers hidden from the network screen (inventory, warnings, groups, selectors,
// @Description plugin matrix, declarative file and every action).
// @Success 200 {object} []network.ExcludedServer
// @Router /api/network/excluded [get]
// @Security OAuth2Application[network.view]
func netListExcluded(c *gin.Context) {
	list, err := network.ListExcluded(c.Request.Context(), netEnv(c))
	if netError(c, err) {
		return
	}
	c.JSON(http.StatusOK, list)
}

// @Summary Exclude servers from the network screen
// @Description Fugu addition. Member settings are kept and come back when the server is included again. Answers
// @Description the excluded servers.
// @Success 200 {object} []network.ExcludedServer
// @Param body body NetworkExcludeRequest true "Servers"
// @Router /api/network/excluded [post]
// @Security OAuth2Application[network.edit]
func netExcludeServers(c *gin.Context) {
	var req NetworkExcludeRequest
	if !bindNetJSON(c, &req) {
		return
	}
	if len(req.Servers) == 0 {
		response.HandleError(c, pufferpanel.ErrFieldRequired("servers"), http.StatusBadRequest)
		return
	}
	env := netEnv(c)
	ctx := c.Request.Context()
	// resolve every reference first, so a bad one changes nothing
	ids := make([]string, 0, len(req.Servers))
	var inv *network.Inventory
	for _, ref := range req.Servers {
		if s, err := env.Servers.Get(ctx, ref); err == nil {
			ids = append(ids, s.Identifier)
			continue
		}
		if inv == nil {
			snap, err := network.CachedInventory(ctx, env)
			if netError(c, err) {
				return
			}
			inv = snap.Inventory
		}
		m := inv.Member(ref)
		if m == nil {
			response.HandleError(c, pufferpanel.ErrServerNotFound, http.StatusNotFound)
			return
		}
		ids = append(ids, m.ServerID)
	}
	for _, id := range ids {
		if netError(c, network.SetExcluded(ctx, env, id, true)) {
			return
		}
	}
	netListExcluded(c)
}

// @Summary Include an excluded server again
// @Description Fugu addition. The server comes back with its stored member settings. Answers the excluded servers.
// @Success 200 {object} []network.ExcludedServer
// @Param serverId path string true "Server ID"
// @Router /api/network/excluded/{serverId} [delete]
// @Security OAuth2Application[network.edit]
func netIncludeServer(c *gin.Context) {
	if netError(c, network.SetExcluded(c.Request.Context(), netEnv(c), c.Param("serverId"), false)) {
		return
	}
	netListExcluded(c)
}
