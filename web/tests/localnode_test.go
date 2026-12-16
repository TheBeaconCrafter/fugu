package tests

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLocalNodeNickname(t *testing.T) {
	session, err := createSessionAdmin()
	require.NoError(t, err)

	cfg := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, os.WriteFile(cfg, []byte("{}"), 0600))
	viper.SetConfigFile(cfg)
	host, port := models.LocalNode.PublicHost, models.LocalNode.PublicPort
	t.Cleanup(func() { models.LocalNode.Nickname = ""; viper.Set("panel.localNode.nickname", "") })

	getNode := func() models.NodeView {
		res := CallAPI("GET", "/api/nodes/0", nil, session)
		require.Equal(t, http.StatusOK, res.Code)
		var node models.NodeView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &node))
		return node
	}

	//the frontend sends the whole form; only the nickname applies to the local node
	res := CallAPI("PUT", "/api/nodes/0", map[string]any{"nickname": "  Main box ", "name": "Renamed", "publicHost": "example.com", "publicPort": 9999}, session)
	require.Equal(t, http.StatusNoContent, res.Code, res.Body.String())
	node := getNode()
	assert.Equal(t, "Main box", *node.Nickname)
	assert.Equal(t, "Main box", node.DisplayName)
	assert.Equal(t, "LocalNode", node.Name)
	assert.Equal(t, host, node.PublicHost)
	assert.Equal(t, port, node.PublicPort)

	saved, err := os.ReadFile(cfg)
	require.NoError(t, err)
	assert.Contains(t, string(saved), `"nickname": "Main box"`, "the nickname is saved to the config file")
	//what startup does
	models.LocalNode.Nickname = ""
	services.SyncLocalNodeNickname()
	assert.Equal(t, "Main box", models.LocalNode.Nickname)

	res = CallAPI("PUT", "/api/nodes/0", map[string]any{"nickname": "bad\x07name"}, session)
	assert.Equal(t, http.StatusBadRequest, res.Code)
	assert.Equal(t, "Main box", *getNode().Nickname)

	//leaving the nickname out keeps it, "" clears it
	res = CallAPI("PUT", "/api/nodes/0", map[string]any{}, session)
	require.Equal(t, http.StatusNoContent, res.Code)
	assert.Equal(t, "Main box", *getNode().Nickname)
	res = CallAPI("PUT", "/api/nodes/0", map[string]any{"nickname": ""}, session)
	require.Equal(t, http.StatusNoContent, res.Code)
	node = getNode()
	assert.Equal(t, "", *node.Nickname)
	assert.Equal(t, "LocalNode", node.DisplayName)
}
