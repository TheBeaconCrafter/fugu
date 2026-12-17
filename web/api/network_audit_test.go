package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// auditRows returns the audit entries of one action, oldest first.
func auditRows(t *testing.T, action string) []models.AuditLog {
	t.Helper()
	db, err := database.GetConnection()
	require.NoError(t, err)
	var rows []models.AuditLog
	require.NoError(t, db.Where("action = ?", action).Order("id").Find(&rows).Error)
	return rows
}

// TestNetAudit covers the audit middleware of the network routes: only successful requests are recorded, with
// the target from the route parameter, the request fields the route names, and nothing else from the body.
func TestNetAudit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := database.GetConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.AuditLog{}))

	status := http.StatusOK
	r := gin.New()
	r.PUT("/plugins/mappings/:plugin",
		netAudit(netAuditSpec{action: network.AuditPluginMappingSet, targetType: network.AuditTargetPlugin, targetParam: "plugin",
			request: []string{"platform", "source", "id"}}),
		func(c *gin.Context) {
			// the handler still reads the whole body after the middleware peeked at it
			var body map[string]any
			if err := c.ShouldBindJSON(&body); err != nil || body["source"] != "modrinth" {
				c.Status(http.StatusTeapot)
				return
			}
			c.JSON(status, gin.H{"plugin": c.Param("plugin")})
		})
	r.PUT("/secrets/:name",
		netAudit(netAuditSpec{action: network.AuditSecretSet, targetType: network.AuditTargetSecret, targetParam: "name"}),
		func(c *gin.Context) { c.Status(http.StatusNoContent) })

	send := func(path, body string) int {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		return w.Code
	}

	before := len(auditRows(t, network.AuditPluginMappingSet))
	require.Equal(t, http.StatusOK, send("/plugins/mappings/luckperms", `{"platform":"velocity","source":"modrinth","id":"luckperms","token":"x"}`))
	rows := auditRows(t, network.AuditPluginMappingSet)
	require.Len(t, rows, before+1)
	got := rows[len(rows)-1]
	assert.True(t, got.Success)
	assert.Equal(t, network.AuditTargetPlugin, got.TargetType)
	assert.Equal(t, "luckperms", got.TargetId)
	var details map[string]any
	require.NoError(t, json.Unmarshal([]byte(got.Details), &details))
	assert.Equal(t, map[string]any{"platform": "velocity", "source": "modrinth", "id": "luckperms"}, details,
		"only the named request fields are recorded")

	// a failed request records nothing
	status = http.StatusBadRequest
	require.Equal(t, http.StatusBadRequest, send("/plugins/mappings/luckperms", `{"source":"modrinth"}`))
	assert.Len(t, auditRows(t, network.AuditPluginMappingSet), before+1)

	// a secret is recorded by name only, never its value
	require.Equal(t, http.StatusNoContent, send("/secrets/velocity-forwarding-secret", `{"value":"hunter2"}`))
	secrets := auditRows(t, network.AuditSecretSet)
	require.NotEmpty(t, secrets)
	last := secrets[len(secrets)-1]
	assert.Equal(t, "velocity-forwarding-secret", last.TargetId)
	assert.NotContains(t, last.Details, "hunter2")
}

// TestNetAudit_TargetNames: a delete records the name the target had, a rename the new name, and targets
// addressed by name are named after it.
func TestNetAudit_TargetNames(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := database.GetConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.AuditLog{}, &models.NetworkBlueprint{}))
	bp := models.NetworkBlueprint{Name: "audit-names-bp", RawSpec: "{}"}
	require.NoError(t, db.Create(&bp).Error)

	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("db", db) })
	r.PUT("/blueprints/:id",
		netAudit(netAuditSpec{action: network.AuditBlueprintUpdate, targetType: network.AuditTargetBlueprint, targetParam: "id"}),
		func(c *gin.Context) {
			db.Model(&models.NetworkBlueprint{}).Where("id = ?", c.Param("id")).Update("name", "audit-names-renamed")
			c.Status(http.StatusNoContent)
		})
	r.DELETE("/blueprints/:id",
		netAudit(netAuditSpec{action: network.AuditBlueprintDelete, targetType: network.AuditTargetBlueprint, targetParam: "id"}),
		func(c *gin.Context) {
			db.Delete(&models.NetworkBlueprint{}, c.Param("id"))
			c.Status(http.StatusNoContent)
		})
	r.DELETE("/groups/:name",
		netAudit(netAuditSpec{action: network.AuditGroupDelete, targetType: network.AuditTargetGroup, targetParam: "name"}),
		func(c *gin.Context) { c.Status(http.StatusNoContent) })

	send := func(method, path string) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		require.Equal(t, http.StatusNoContent, w.Code)
	}
	last := func(action string) models.AuditLog {
		rows := auditRows(t, action)
		require.NotEmpty(t, rows)
		return rows[len(rows)-1]
	}
	id := strconv.FormatUint(uint64(bp.ID), 10)

	send(http.MethodPut, "/blueprints/"+id)
	assert.Equal(t, "audit-names-renamed", last(network.AuditBlueprintUpdate).TargetName)

	send(http.MethodDelete, "/blueprints/"+id)
	got := last(network.AuditBlueprintDelete)
	assert.Equal(t, id, got.TargetId)
	assert.Equal(t, "audit-names-renamed", got.TargetName, "the name survives the delete")

	send(http.MethodDelete, "/groups/lobby")
	assert.Equal(t, "lobby", last(network.AuditGroupDelete).TargetName)
}
