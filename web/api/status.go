package api

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/overview"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
)

// Fugu status page (docs/features/status.md).

var panelStartedAt = time.Now()

// statusCache shares one fan-out to the nodes between all admins and refreshes within its TTL.
var statusCache = &overview.Cache[*overview.Status]{TTL: 5 * time.Second}

// StatusNodeTimeout bounds the call to one node (tests shorten it).
var StatusNodeTimeout = overview.DefaultNodeTimeout

// statusExtraTime extends a whole collection: node calls run concurrently, so this is the node timeout
// plus some room for the database.
const statusExtraTime = 3 * time.Second

func registerStatus(g *gin.RouterGroup) {
	g.Handle("GET", "", middleware.RequiresPermission(scopes.ScopeStatusView), getInstallationStatus)
	g.Handle("OPTIONS", "", response.CreateOptions("GET"))
}

// @Summary Get the installation status
// @Description Fugu: state of every node (reachability, version, host usage) and every server (state, CPU, memory, players), with totals. Each node is asked once, concurrently and with a short timeout; nodes without the Fugu overview endpoint are reported as "limited". The result is cached for a few seconds.
// @Success 200 {object} overview.Status
// @Failure 403 {object} pufferpanel.ErrorResponse
// @Router /api/status [get]
// @Security OAuth2Application[status.view]
func getInstallationStatus(c *gin.Context) {
	status, err := statusCache.Get(c.Request.Context(), collectInstallationStatus)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusOK, status)
}

func collectInstallationStatus(ctx context.Context) (*overview.Status, error) {
	ctx, cancel := context.WithTimeout(ctx, StatusNodeTimeout+statusExtraTime)
	defer cancel()

	db, err := database.GetConnection()
	if err != nil {
		return nil, err
	}
	db = db.WithContext(ctx)
	ns := &services.Node{DB: db}
	agg := &overview.Aggregator{
		DB:          db,
		Nodes:       ns.GetAll,
		NodeTimeout: StatusNodeTimeout,
		Call: func(ctx context.Context, node *models.Node, method, path string) (*http.Response, error) {
			return ns.CallNodeBounded(ctx, node, method, path)
		},
		SkipNode: func(node *models.Node) string {
			if node.IsLocal() && (!config.DaemonEnabled.Value() || pufferpanel.Engine == nil) {
				return "daemon disabled"
			}
			return ""
		},
		PanelVersion: pufferpanel.Version,
		StartedAt:    panelStartedAt.UTC(),
	}
	return agg.Collect(ctx)
}
