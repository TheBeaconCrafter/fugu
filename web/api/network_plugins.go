package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/network"
)

// Plugin resolution, remembered mappings, the plugin registry and the one-shot updates list
// (docs/features/network.md, "Plugin updates").

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func queryBool(c *gin.Context, name string) *bool {
	v := c.Query(name)
	if v == "" {
		return nil
	}
	b := v == "true" || v == "1"
	return &b
}

// @Summary Plugin updates
// @Description Fugu addition. For every installed plugin on every server: its source (remembered mapping,
// @Description built-in registry, blueprint or catalog search), the newest compatible release and whether an
// @Description update (same major version) or only a major update is available. Update with the action
// @Description plugin-update.
// @Success 200 {object} network.PluginUpdates
// @Param servers query string false "Comma separated server ids (default: all)"
// @Param plugins query string false "Comma separated plugin ids or names (default: all)"
// @Param search query bool false "Search the catalogs for unknown plugins (default true)"
// @Router /api/network/plugins/updates [get]
// @Security OAuth2Application[network.view]
func netPluginUpdates(c *gin.Context) {
	inv, ok := netInventory(c)
	if !ok {
		return
	}
	search := queryBool(c, "search")
	out, err := network.ListPluginUpdates(c.Request.Context(), netEnv(c), inv, network.PluginUpdatesOptions{
		Servers: splitList(c.Query("servers")), Plugins: splitList(c.Query("plugins")), Search: search == nil || *search})
	if netError(c, err) {
		return
	}
	c.JSON(http.StatusOK, out)
}

// @Summary Resolve a plugin
// @Description Fugu addition. Maps an installed plugin to catalog candidates: the remembered mapping, the
// @Description built-in registry, blueprints, then a Modrinth and Hangar search, with the newest compatible
// @Description version of the first candidates.
// @Success 200 {object} network.PluginResolveResult
// @Param plugin query string false "Descriptor id"
// @Param name query string false "Plugin name"
// @Param main query string false "Main class"
// @Param version query string false "Installed version"
// @Param software query string false "Server software"
// @Param mc query string false "Minecraft version"
// @Param server query string false "Server id (fills software, mc and version)"
// @Param search query bool false "Always (true) or never (false) search; default only for unknown plugins"
// @Param versions query bool false "Look up the newest versions (default true)"
// @Router /api/network/plugins/resolve [get]
// @Security OAuth2Application[network.view]
func netResolvePlugin(c *gin.Context) {
	inv, ok := netInventory(c)
	if !ok {
		return
	}
	req := network.PluginResolveRequest{Plugins: []network.PluginResolveQuery{{Plugin: c.Query("plugin"), Name: c.Query("name"),
		Main: c.Query("main"), Version: c.Query("version"), Software: c.Query("software"), MC: c.Query("mc"), ServerID: c.Query("server")}},
		Search: queryBool(c, "search"), Versions: queryBool(c, "versions")}
	out, err := network.ResolvePlugins(c.Request.Context(), netEnv(c), inv, req)
	if netError(c, err) {
		return
	}
	c.JSON(http.StatusOK, out[0])
}

// @Summary Resolve plugins
// @Description Fugu addition. GET /api/network/plugins/resolve for up to 50 plugins.
// @Success 200 {object} []network.PluginResolveResult
// @Param body body network.PluginResolveRequest true "Plugins"
// @Router /api/network/plugins/resolve [post]
// @Security OAuth2Application[network.view]
func netResolvePlugins(c *gin.Context) {
	req := network.PluginResolveRequest{}
	if !bindNetBody(c, &req, 1<<20) {
		return
	}
	inv, ok := netInventory(c)
	if !ok {
		return
	}
	out, err := network.ResolvePlugins(c.Request.Context(), netEnv(c), inv, req)
	if netError(c, err) {
		return
	}
	c.JSON(http.StatusOK, out)
}

// @Summary Plugin registry
// @Description Fugu addition. The built-in logical plugins with their per-platform sources.
// @Success 200 {object} []network.LogicalPlugin
// @Router /api/network/plugins/registry [get]
// @Security OAuth2Application[network.view]
func netPluginRegistry(c *gin.Context) {
	c.JSON(http.StatusOK, network.KnownPlugins())
}

// @Summary Remembered plugin mappings
// @Description Fugu addition. Which catalog project each installed plugin comes from, per platform.
// @Success 200 {object} []models.NetworkPluginMapping
// @Router /api/network/plugins/mappings [get]
// @Security OAuth2Application[network.view]
func netListPluginMappings(c *gin.Context) {
	out, err := network.ListPluginMappings(middleware.GetDatabase(c))
	if netError(c, err) {
		return
	}
	c.JSON(http.StatusOK, out)
}

// @Summary Remember a plugin mapping
// @Description Fugu addition. Remembers the catalog source of a plugin (by descriptor id) for one platform or,
// @Description with platform empty, every platform. Replaces an existing mapping.
// @Success 200 {object} models.NetworkPluginMapping
// @Param plugin path string true "Descriptor id"
// @Param body body network.PluginMappingRequest true "Source"
// @Router /api/network/plugins/mappings/{plugin} [put]
// @Security OAuth2Application[network.edit]
func netPutPluginMapping(c *gin.Context) {
	req := network.PluginMappingRequest{}
	if !bindNetBody(c, &req, 64<<10) {
		return
	}
	row, err := network.SavePluginMapping(middleware.GetDatabase(c), c.Param("plugin"), req, netUser(c).ID)
	if netError(c, err) {
		return
	}
	c.JSON(http.StatusOK, row)
}

// @Summary Forget a plugin mapping
// @Description Fugu addition. Removes the mapping of a plugin for one platform (query platform, default "").
// @Success 204 {object} nil
// @Param plugin path string true "Descriptor id"
// @Param platform query string false "Platform key (default: the all-platform mapping)"
// @Router /api/network/plugins/mappings/{plugin} [delete]
// @Security OAuth2Application[network.edit]
func netDeletePluginMapping(c *gin.Context) {
	if netError(c, network.DeletePluginMapping(middleware.GetDatabase(c), c.Param("plugin"), c.Query("platform"))) {
		return
	}
	c.Status(http.StatusNoContent)
}
