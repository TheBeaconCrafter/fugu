package tests

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/overview"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Fugu status page (docs/features/status.md), end to end against the local daemon.
func TestStatus(t *testing.T) {
	t.Run("DaemonOverviewNeedsPanelToken", func(t *testing.T) {
		res := CallAPI("GET", "/daemon/overview", nil, "")
		assert.Equal(t, http.StatusUnauthorized, res.Code)
	})

	t.Run("DaemonOverview", func(t *testing.T) {
		ts, err := services.NewTokenService()
		require.NoError(t, err)
		token, err := ts.GenerateRequest()
		require.NoError(t, err)

		res := CallAPI("GET", "/daemon/overview", nil, token)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var report overview.NodeReport
		require.NoError(t, json.NewDecoder(res.Body).Decode(&report))
		assert.Equal(t, pufferpanel.Version, report.Version)
		assert.NotNil(t, report.Servers)
		require.NotNil(t, report.Host)
		assert.Positive(t, report.Host.CPUCores)
		assert.Positive(t, report.Host.MemoryTotal)
	})

	t.Run("NonAdminIsForbidden", func(t *testing.T) {
		db, err := database.GetConnection()
		require.NoError(t, err)
		session, err := createSession(db, loginNoServerViewUser)
		require.NoError(t, err)
		res := CallAPI("GET", "/api/status", nil, session)
		assert.Equal(t, http.StatusForbidden, res.Code)
	})

	t.Run("Admin", func(t *testing.T) {
		session, err := createSessionAdmin()
		require.NoError(t, err)
		res := CallAPI("GET", "/api/status", nil, session)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())

		var status overview.Status
		require.NoError(t, json.NewDecoder(res.Body).Decode(&status))
		var local *overview.NodeStatus
		for i := range status.Nodes {
			if status.Nodes[i].ID == models.LocalNode.ID {
				local = &status.Nodes[i]
			}
		}
		require.NotNil(t, local, "the local node is listed")
		assert.Equal(t, overview.NodeOnline, local.State, local.Error)
		assert.NotNil(t, local.Host)
		assert.Equal(t, len(status.Servers), status.Totals.Servers)
		assert.Equal(t, pufferpanel.Version, status.Panel.Version)
		assert.GreaterOrEqual(t, status.Totals.Users, 1)
	})
}
