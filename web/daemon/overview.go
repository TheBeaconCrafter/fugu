package daemon

import (
	"context"
	"net/http"
	"runtime"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/overview"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/servers"
)

// FeatureFuguOverview is listed in GET /daemon/features by daemons that answer GET /daemon/overview
// (Fugu status page, docs/features/status.md).
const FeatureFuguOverview = "fugu-overview"

// overviewDeadline bounds one collection; it stays below the panel's per-node timeout so a busy node still
// answers with what it has instead of timing out.
const overviewDeadline = 2500 * time.Millisecond

var daemonStartedAt = time.Now()

// overviewCache shares one collection between requests that arrive within a few seconds of each other.
var overviewCache = &overview.Cache[*overview.NodeReport]{TTL: 5 * time.Second}

// @Summary Get the state of the node and all its servers
// @Description Fugu: host usage and the state, stats and player counts of every server of this node, collected on demand and cached for a few seconds. Used by the panel's status page.
// @Success 200 {object} overview.NodeReport
// @Router /daemon/overview [get]
// @Security OAuth2Application[none]
func getOverview(c *gin.Context) {
	report, err := overviewCache.Get(c.Request.Context(), collectNodeReport)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusOK, report)
}

func collectNodeReport(ctx context.Context) (*overview.NodeReport, error) {
	ctx, cancel := context.WithTimeout(ctx, overviewDeadline)
	defer cancel()

	host := make(chan *overview.HostStats, 1)
	go func() { host <- overview.CollectHost(config.ServersFolder.Value()) }()

	report := &overview.NodeReport{
		Version:   pufferpanel.Version,
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
		StartedAt: daemonStartedAt.UTC(),
		Servers:   servers.CollectOverview(ctx, servers.GetAll(), servers.OverviewOptions{}),
	}
	select {
	case report.Host = <-host:
	case <-ctx.Done():
	}
	report.CollectedAt = time.Now().UTC()
	return report, nil
}
