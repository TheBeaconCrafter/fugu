package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/beaconlabs"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"gorm.io/gorm"
)

// BeaconLabsGateway builds the gateway to the proxy server; tests replace it.
var BeaconLabsGateway = func(db *gorm.DB) beaconlabs.Gateway {
	return &beaconlabs.NodeGateway{DB: db}
}

const blSettingsKey = "beaconlabs.settings"

// registerBeaconLabs wires the Fugu-only BeaconLabs integration under /api/beaconlabs.
func registerBeaconLabs(g *gin.RouterGroup) {
	view := middleware.RequiresPermission(scopes.ScopeBeaconLabsView)
	ips := middleware.RequiresPermission(scopes.ScopeBeaconLabsViewIps)
	manage := middleware.RequiresPermission(scopes.ScopeBeaconLabsManage)
	settings := middleware.RequiresPermission(scopes.ScopeBeaconLabsSettings)

	route := func(method, path string, handlers ...gin.HandlerFunc) {
		g.Handle(method, path, handlers...)
	}
	options := func(path string, methods ...string) {
		g.Handle("OPTIONS", path, response.CreateOptions(methods...))
	}

	route("GET", "/status", view, blLoad, blStatus)
	options("/status", "GET")

	route("GET", "/settings", settings, blLoad, blGetSettings)
	route("PUT", "/settings", settings, blLoad, blPutSettings)
	options("/settings", "GET", "PUT")
	route("POST", "/settings/test", settings, blLoad, blTestSettings)
	options("/settings/test", "POST")
	route("POST", "/settings/import", settings, blLoad, blImportSettings)
	options("/settings/import", "POST")

	route("GET", "/state", view, blLoad, blEnabled, blState)
	options("/state", "GET")
	route("GET", "/metrics", view, blLoad, blEnabled, blMetrics)
	options("/metrics", "GET")

	route("GET", "/players", view, blLoad, blEnabled, blListPlayers)
	options("/players", "GET")
	route("GET", "/players/:uuid", view, blLoad, blEnabled, blGetPlayer)
	options("/players/:uuid", "GET")
	route("GET", "/players/:uuid/punishments", view, blLoad, blEnabled, blPlayerPunishments)
	options("/players/:uuid/punishments", "GET")
	route("GET", "/players/:uuid/reports", view, blLoad, blEnabled, blPlayerReports)
	options("/players/:uuid/reports", "GET")
	route("GET", "/players/:uuid/sessions", view, blLoad, blEnabled, blPlayerSessions)
	options("/players/:uuid/sessions", "GET")
	route("GET", "/players/:uuid/friends", view, blLoad, blEnabled, blPlayerFriends)
	options("/players/:uuid/friends", "GET")
	route("GET", "/players/:uuid/settings", view, blLoad, blEnabled, blPlayerSettings)
	options("/players/:uuid/settings", "GET")
	route("GET", "/players/:uuid/ips", ips, blLoad, blEnabled, blPlayerIPs)
	options("/players/:uuid/ips", "GET")
	route("GET", "/players/:uuid/chatlog", view, blLoad, blEnabled, blPlayerChatlog)
	options("/players/:uuid/chatlog", "GET")
	route("GET", "/players/:uuid/details", view, blLoad, blEnabled, blPlayerDetails)
	options("/players/:uuid/details", "GET")
	route("GET", "/players/:uuid/alts", ips, blLoad, blEnabled, blPlayerAlts)
	options("/players/:uuid/alts", "GET")
	route("GET", "/names", view, blLoad, blEnabled, blNames)
	options("/names", "GET")
	route("GET", "/lookup", view, blLoad, blEnabled, blLookup)
	options("/lookup", "GET")
	route("GET", "/ips/:ip/players", ips, blLoad, blEnabled, blPlayersByIP)
	options("/ips/:ip/players", "GET")
	route("GET", "/ips/:ip", ips, blLoad, blEnabled, blIPDetail)
	options("/ips/:ip", "GET")

	route("GET", "/punishments", view, blLoad, blEnabled, blListPunishments)
	options("/punishments", "GET")
	route("GET", "/punishments/:id", view, blLoad, blEnabled, blGetPunishment)
	route("DELETE", "/punishments/:id", manage, blLoad, blEnabled, blWritable, blDeletePunishment)
	options("/punishments/:id", "GET", "DELETE")
	route("POST", "/punishments/:id/revoke", manage, blLoad, blEnabled, blWritable, blRevokePunishment)
	options("/punishments/:id/revoke", "POST")

	route("GET", "/reports", view, blLoad, blEnabled, blListReports)
	options("/reports", "GET")
	route("GET", "/reports/:id", view, blLoad, blEnabled, blGetReport)
	options("/reports/:id", "GET")

	route("GET", "/whitelist", view, blLoad, blEnabled, blListWhitelist)
	options("/whitelist", "GET")

	route("GET", "/legal", view, blLoad, blEnabled, blListLegal)
	options("/legal", "GET")
	route("POST", "/legal/reset", manage, blLoad, blEnabled, blWritable, blResetLegal)
	options("/legal/reset", "POST")

	route("GET", "/antiabuse", view, blLoad, blEnabled, blAbuseStatus)
	options("/antiabuse", "GET")
	route("GET", "/antiabuse/ips", ips, blLoad, blEnabled, blAbuseIPs)
	options("/antiabuse/ips", "GET")
	route("GET", "/antiabuse/flagged", view, blLoad, blEnabled, blAbuseFlagged)
	options("/antiabuse/flagged", "GET")

	route("GET", "/playtime/top", view, blLoad, blEnabled, blTopPlaytime)
	options("/playtime/top", "GET")
	route("GET", "/activity", view, blLoad, blEnabled, blActivity)
	options("/activity", "GET")

	route("GET", "/actions", view, blLoad, blEnabled, blListActions)
	route("POST", "/actions", manage, blLoad, blEnabled, blWritable, blRunAction)
	options("/actions", "GET", "POST")

	route("GET", "/live", view, blLoad, blEnabled, blListLive)
	options("/live", "GET")
	route("GET", "/live/:query", view, blLoad, blEnabled, blRunLive)
	options("/live/:query", "GET")

	route("GET", "/config", view, blLoad, blEnabled, blListConfig)
	options("/config", "GET")
	route("GET", "/config/:name", view, blLoad, blEnabled, blGetConfig)
	route("PUT", "/config/:name", manage, blLoad, blEnabled, blWritable, blPutConfig)
	options("/config/:name", "GET", "PUT")

	route("GET", "/badwords", view, blLoad, blEnabled, blGetBadwords)
	route("PUT", "/badwords", manage, blLoad, blEnabled, blWritable, blPutBadwords)
	options("/badwords", "GET", "PUT")

	route("GET", "/logs", view, blLoad, blEnabled, blLogs)
	options("/logs", "GET")
}

// ------------------------------------------------------------------ helpers

func blStatusFor(err error) int {
	switch {
	case errors.Is(err, beaconlabs.ErrNotEnabled), errors.Is(err, beaconlabs.ErrDBNotConfigured), errors.Is(err, beaconlabs.ErrNoProxyServer):
		return http.StatusConflict
	case errors.Is(err, beaconlabs.ErrReadOnly):
		return http.StatusForbidden
	case errors.Is(err, beaconlabs.ErrNotFound), errors.Is(err, beaconlabs.ErrTableMissing), errors.Is(err, gorm.ErrRecordNotFound):
		return http.StatusNotFound
	case errors.Is(err, beaconlabs.ErrDaemon):
		return http.StatusBadGateway
	case errors.Is(err, beaconlabs.ErrInvalidPlayer), errors.Is(err, beaconlabs.ErrInvalidUUID),
		errors.Is(err, beaconlabs.ErrInvalidDuration), errors.Is(err, beaconlabs.ErrInvalidText),
		errors.Is(err, beaconlabs.ErrInvalidType), errors.Is(err, beaconlabs.ErrInvalidStatus),
		errors.Is(err, beaconlabs.ErrInvalidIP), errors.Is(err, beaconlabs.ErrInvalidServer),
		errors.Is(err, beaconlabs.ErrInvalidMode), errors.Is(err, beaconlabs.ErrInvalidReason),
		errors.Is(err, beaconlabs.ErrUnknownFile), errors.Is(err, beaconlabs.ErrInvalidYAML),
		errors.Is(err, beaconlabs.ErrInvalidSettings), errors.Is(err, beaconlabs.ErrTooLarge),
		errors.Is(err, beaconlabs.ErrUnknownServer), errors.Is(err, beaconlabs.ErrUnknownAction),
		errors.Is(err, pufferpanel.ErrIllegalFileAccess):
		return http.StatusBadRequest
	}
	return http.StatusBadGateway
}

func blError(c *gin.Context, err error) bool {
	if err == nil {
		return false
	}
	status := blStatusFor(err)
	if status == http.StatusBadGateway {
		logging.Error.Printf("beaconlabs: %s", err.Error())
	}
	c.AbortWithStatusJSON(status, &pufferpanel.ErrorResponse{Error: pufferpanel.FromError(err)})
	return true
}

func blSettings(c *gin.Context) *models.BeaconLabsSettings {
	return c.MustGet(blSettingsKey).(*models.BeaconLabsSettings)
}

func blLoad(c *gin.Context) {
	s, err := beaconlabs.LoadSettings(middleware.GetDatabase(c))
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.Set(blSettingsKey, s)
}

func blEnabled(c *gin.Context) {
	if !blSettings(c).Enabled {
		blError(c, beaconlabs.ErrNotEnabled)
	}
}

func blWritable(c *gin.Context) {
	if blSettings(c).ReadOnly {
		blError(c, beaconlabs.ErrReadOnly)
	}
}

func blStore(c *gin.Context) (*beaconlabs.Store, bool) {
	st, err := beaconlabs.DefaultManager.Store(blSettings(c))
	if blError(c, err) {
		return nil, false
	}
	return st, true
}

// blPluginFile is a file in the plugin folder, matched case-insensitively.
func blPluginFile(c *gin.Context, gw beaconlabs.Gateway, server, name string) string {
	return beaconlabs.ResolvedPluginFile(gw, server, blSettings(c).PluginDir, name)
}

func blServer(c *gin.Context, requested string) (string, bool) {
	id, err := beaconlabs.ResolveServer(blSettings(c), requested)
	if blError(c, err) {
		return "", false
	}
	return id, true
}

func blPage(c *gin.Context) beaconlabs.Page {
	limit, _ := strconv.Atoi(c.Query("limit"))
	offset, _ := strconv.Atoi(c.Query("offset"))
	return beaconlabs.NewPage(limit, offset)
}

func blUUID(c *gin.Context) (string, bool) {
	u := strings.ToLower(c.Param("uuid"))
	if !beaconlabs.ValidUUID(u) {
		blError(c, beaconlabs.ErrInvalidUUID)
		return "", false
	}
	return u, true
}

func blID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		blError(c, beaconlabs.ErrNotFound)
		return 0, false
	}
	return id, true
}

func blUser(c *gin.Context) string {
	if u, ok := c.Get("user"); ok {
		if user, ok := u.(*models.User); ok {
			return user.Username
		}
	}
	return "unknown"
}

func blAudit(c *gin.Context, format string, args ...any) {
	logging.Info.Printf("beaconlabs: user %q: "+format, append([]any{blUser(c)}, args...)...)
}

// ------------------------------------------------------------ status/settings

// BeaconLabsStatus is returned by GET /api/beaconlabs/status.
type BeaconLabsStatus struct {
	Enabled          bool                    `json:"enabled"`
	ReadOnly         bool                    `json:"readOnly"`
	DBConfigured     bool                    `json:"dbConfigured"`
	ProxyServers     []BeaconLabsProxyServer `json:"proxyServers"`
	ProxyConfigured  bool                    `json:"proxyConfigured"`
	SupportedActions []string                `json:"supportedActions"`
}

// BeaconLabsProxyServer names a configured proxy server.
type BeaconLabsProxyServer struct {
	Identifier string `json:"identifier"`
	Name       string `json:"name"`
	Exists     bool   `json:"exists"`
}

// @Summary BeaconLabs integration status
// @Description Whether the BeaconLabs page is enabled and configured (Fugu only)
// @Success 200 {object} api.BeaconLabsStatus
// @Router /api/beaconlabs/status [get]
// @Security OAuth2Application[beaconlabs.view]
func blStatus(c *gin.Context) {
	s := blSettings(c)
	ss := &services.Server{DB: middleware.GetDatabase(c)}
	out := BeaconLabsStatus{
		Enabled:          s.Enabled,
		ReadOnly:         s.ReadOnly,
		DBConfigured:     beaconlabs.DBConfigured(s),
		ProxyServers:     []BeaconLabsProxyServer{},
		SupportedActions: beaconlabs.Actions,
	}
	for _, id := range beaconlabs.ProxyServerList(s) {
		p := BeaconLabsProxyServer{Identifier: id}
		if srv, err := ss.Get(id); err == nil {
			p.Name, p.Exists = srv.Name, true
		}
		out.ProxyServers = append(out.ProxyServers, p)
	}
	out.ProxyConfigured = len(out.ProxyServers) > 0
	c.JSON(http.StatusOK, out)
}

// @Summary Get BeaconLabs settings
// @Description The database password is write-only and never returned
// @Success 200 {object} beaconlabs.Settings
// @Router /api/beaconlabs/settings [get]
// @Security OAuth2Application[beaconlabs.settings]
func blGetSettings(c *gin.Context) {
	c.JSON(http.StatusOK, beaconlabs.ToView(blSettings(c)))
}

// @Summary Update BeaconLabs settings
// @Description Partial update; omit database.password to keep it, database.clearPassword removes it
// @Success 200 {object} beaconlabs.Settings
// @Param body body beaconlabs.SettingsUpdate true "changes"
// @Router /api/beaconlabs/settings [put]
// @Security OAuth2Application[beaconlabs.settings]
func blPutSettings(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	var u beaconlabs.SettingsUpdate
	if err := c.ShouldBindJSON(&u); err != nil {
		blError(c, beaconlabs.ErrInvalidSettings)
		return
	}
	db := middleware.GetDatabase(c)
	s := blSettings(c)
	key, err := beaconlabs.DefaultManager.SealKey()
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	ss := &services.Server{DB: db}
	exists := func(id string) bool {
		_, err := ss.Get(id)
		return err == nil
	}
	if blError(c, beaconlabs.ApplyUpdate(s, u, exists, key)) {
		return
	}
	if response.HandleError(c, beaconlabs.SaveSettings(db, s), http.StatusInternalServerError) {
		return
	}
	beaconlabs.DefaultManager.Reset()
	blAudit(c, "updated settings (enabled=%t readOnly=%t servers=%q)", s.Enabled, s.ReadOnly, s.ProxyServers)
	c.JSON(http.StatusOK, beaconlabs.ToView(s))
}

// @Summary Test the BeaconLabs database connection
// @Description Optionally with unsaved changes in the body (same shape as the settings update)
// @Success 200 {object} beaconlabs.TestResult
// @Router /api/beaconlabs/settings/test [post]
// @Security OAuth2Application[beaconlabs.settings]
func blTestSettings(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	s := *blSettings(c)
	var u beaconlabs.SettingsUpdate
	if c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&u); err != nil {
			blError(c, beaconlabs.ErrInvalidSettings)
			return
		}
	}
	key, err := beaconlabs.DefaultManager.SealKey()
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	// proxy servers are irrelevant for a connection test
	u.ProxyServers = nil
	if blError(c, beaconlabs.ApplyUpdate(&s, u, nil, key)) {
		return
	}
	c.JSON(http.StatusOK, beaconlabs.DefaultManager.TestConnection(c.Request.Context(), &s))
}

// BeaconLabsImportRequest is the body of POST /api/beaconlabs/settings/import.
type BeaconLabsImportRequest struct {
	Server string `json:"server"`
	Apply  bool   `json:"apply"`
	// PluginDir reads from this folder instead of the saved one (unsaved form value).
	PluginDir string `json:"pluginDir,omitempty"`
}

// BeaconLabsImportResult is returned by POST /api/beaconlabs/settings/import.
type BeaconLabsImportResult struct {
	Found    beaconlabs.PluginDBConfig `json:"found"`
	Applied  bool                      `json:"applied"`
	Settings beaconlabs.Settings       `json:"settings"`
}

// @Summary Import database settings from the plugin's config.yml
// @Description Reads the database section of config.yml on the proxy server; with apply=true it is stored (password sealed)
// @Success 200 {object} api.BeaconLabsImportResult
// @Router /api/beaconlabs/settings/import [post]
// @Security OAuth2Application[beaconlabs.settings]
func blImportSettings(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	var req BeaconLabsImportRequest
	if c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			blError(c, beaconlabs.ErrInvalidSettings)
			return
		}
	}
	s := blSettings(c)
	server, ok := blServer(c, req.Server)
	if !ok {
		return
	}
	dir := s.PluginDir
	if req.PluginDir != "" {
		clean, err := beaconlabs.CleanRelativePath(req.PluginDir)
		if err != nil {
			blError(c, beaconlabs.ErrInvalidSettings)
			return
		}
		dir = clean
	}
	db := middleware.GetDatabase(c)
	gw := BeaconLabsGateway(db)
	file := beaconlabs.ResolvedPluginFile(gw, server, dir, "config.yml")
	data, err := gw.ReadFile(server, file)
	if errors.Is(err, beaconlabs.ErrNotFound) {
		blError(c, pufferpanel.CreateError("config.yml not found at "+file+" on the proxy server (check the plugin folder)", beaconlabs.ErrNotFound.Code))
		return
	}
	if blError(c, err) {
		return
	}
	found, err := beaconlabs.ReadPluginDBConfig(data)
	if err != nil {
		blError(c, pufferpanel.CreateError(file+": "+err.Error(), beaconlabs.ErrInvalidYAML.Code))
		return
	}
	found.Path = file
	out := BeaconLabsImportResult{Found: found}
	if req.Apply {
		key, err := beaconlabs.DefaultManager.SealKey()
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}
		u := beaconlabs.SettingsUpdate{Database: &beaconlabs.DBUpdate{
			Host: &found.Host, Port: &found.Port, Name: &found.Database, User: &found.Username, Password: &found.Password,
		}}
		if blError(c, beaconlabs.ApplyUpdate(s, u, nil, key)) {
			return
		}
		if response.HandleError(c, beaconlabs.SaveSettings(db, s), http.StatusInternalServerError) {
			return
		}
		beaconlabs.DefaultManager.Reset()
		out.Applied = true
		blAudit(c, "imported database settings from %s", server)
	}
	out.Settings = beaconlabs.ToView(s)
	c.JSON(http.StatusOK, out)
}

// ---------------------------------------------------------------- overview

// BeaconLabsState is returned by GET /api/beaconlabs/state.
type BeaconLabsState struct {
	Server string `json:"server"`
	// PluginDir is the plugin folder that was found (case-insensitive match of the setting).
	PluginDir string                 `json:"pluginDir"`
	Plugin    beaconlabs.PluginState `json:"plugin"`
	Files     map[string]bool        `json:"files"`
	Database  beaconlabs.TestResult  `json:"database"`
}

// @Summary Plugin state
// @Description Toggles from the plugin's YAML files, which config files exist, and which plugin tables exist
// @Success 200 {object} api.BeaconLabsState
// @Param server query string false "proxy server identifier (default: first configured)"
// @Router /api/beaconlabs/state [get]
// @Security OAuth2Application[beaconlabs.view]
func blState(c *gin.Context) {
	s := blSettings(c)
	server, ok := blServer(c, c.Query("server"))
	if !ok {
		return
	}
	gw := BeaconLabsGateway(middleware.GetDatabase(c))
	dir := beaconlabs.ResolvePluginDir(gw, server, s.PluginDir)
	out := BeaconLabsState{Server: server, PluginDir: dir, Files: map[string]bool{}, Database: beaconlabs.TestResult{Tables: map[string]bool{}}}
	contents := map[string][]byte{}
	for _, f := range beaconlabs.ConfigFiles {
		data, err := gw.ReadFile(server, dir+"/"+f.Name)
		out.Files[f.Name] = err == nil
		if err == nil {
			contents[f.Name] = data
		}
	}
	out.Plugin = beaconlabs.ReadPluginState(contents["config.yml"], contents["abuse.yml"], contents["punishments.yml"])

	if !beaconlabs.DBConfigured(s) {
		out.Database.Error = beaconlabs.ErrDBNotConfigured.Message
	} else if st, err := beaconlabs.DefaultManager.Store(s); err != nil {
		out.Database.Error = err.Error()
	} else if tables, err := st.Tables(c.Request.Context()); err != nil {
		out.Database.Error = err.Error()
	} else {
		out.Database.OK = true
		out.Database.Tables = tables
	}
	c.JSON(http.StatusOK, out)
}

// @Summary Dashboard metrics
// @Success 200 {object} beaconlabs.Metrics
// @Router /api/beaconlabs/metrics [get]
// @Security OAuth2Application[beaconlabs.view]
func blMetrics(c *gin.Context) {
	st, ok := blStore(c)
	if !ok {
		return
	}
	m, err := st.Metrics(c.Request.Context())
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, m)
}

// ------------------------------------------------------------------ players

// @Summary Search players
// @Param search query string false "name substring or exact UUID"
// @Param sort query string false "lastSeen (default), playtime, name, firstJoin"
// @Success 200 {object} beaconlabs.List[beaconlabs.Player]
// @Router /api/beaconlabs/players [get]
// @Security OAuth2Application[beaconlabs.view]
func blListPlayers(c *gin.Context) {
	st, ok := blStore(c)
	if !ok {
		return
	}
	l, err := st.ListPlayers(c.Request.Context(), c.Query("search"), c.Query("sort"), blPage(c))
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, l)
}

// BeaconLabsPlayerProfile is returned by GET /api/beaconlabs/players/{uuid}.
type BeaconLabsPlayerProfile struct {
	Player        beaconlabs.Player      `json:"player"`
	ActiveBan     *beaconlabs.Punishment `json:"activeBan"`
	ActiveMute    *beaconlabs.Punishment `json:"activeMute"`
	Punishments   int64                  `json:"punishments"`
	Reports       int64                  `json:"reports"`
	Whitelisted   bool                   `json:"whitelisted"`
	LegalAccepted *int64                 `json:"legalAccepted"`
}

// @Summary Player profile
// @Success 200 {object} api.BeaconLabsPlayerProfile
// @Router /api/beaconlabs/players/{uuid} [get]
// @Security OAuth2Application[beaconlabs.view]
func blGetPlayer(c *gin.Context) {
	uuid, ok := blUUID(c)
	if !ok {
		return
	}
	st, ok := blStore(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	p, err := st.GetPlayer(ctx, uuid)
	if blError(c, err) {
		return
	}
	out := BeaconLabsPlayerProfile{Player: *p}
	tables, err := st.Tables(ctx)
	if blError(c, err) {
		return
	}
	if tables["punishments"] {
		for _, t := range []string{"ban", "mute"} {
			l, err := st.ListPunishments(ctx, beaconlabs.PunishmentFilter{Type: t, ActiveOnly: true, PlayerUUID: uuid}, beaconlabs.NewPage(1, 0))
			if blError(c, err) {
				return
			}
			if len(l.Items) > 0 {
				item := l.Items[0]
				if t == "ban" {
					out.ActiveBan = &item
				} else {
					out.ActiveMute = &item
				}
			}
		}
		l, err := st.ListPunishments(ctx, beaconlabs.PunishmentFilter{PlayerUUID: uuid}, beaconlabs.NewPage(1, 0))
		if blError(c, err) {
			return
		}
		out.Punishments = l.Total
	}
	if tables["player_reports"] {
		l, err := st.ListReports(ctx, beaconlabs.ReportFilter{PlayerUUID: uuid}, beaconlabs.NewPage(1, 0))
		if blError(c, err) {
			return
		}
		out.Reports = l.Total
	}
	if tables["proxy_whitelist"] && p.Name != "" {
		l, err := st.ListWhitelist(ctx, p.Name, beaconlabs.NewPage(500, 0))
		if blError(c, err) {
			return
		}
		for _, e := range l.Items {
			if strings.EqualFold(e.PlayerName, p.Name) {
				out.Whitelisted = true
			}
		}
	}
	if tables["legal_acceptance"] {
		l, err := st.LegalAcceptances(ctx, uuid, beaconlabs.NewPage(1, 0))
		if blError(c, err) {
			return
		}
		if len(l.Items) > 0 {
			out.LegalAccepted = l.Items[0].AcceptedAt
		}
	}
	c.JSON(http.StatusOK, out)
}

// @Summary Player punishment history
// @Success 200 {object} beaconlabs.List[beaconlabs.Punishment]
// @Router /api/beaconlabs/players/{uuid}/punishments [get]
// @Security OAuth2Application[beaconlabs.view]
func blPlayerPunishments(c *gin.Context) {
	uuid, ok := blUUID(c)
	if !ok {
		return
	}
	st, ok := blStore(c)
	if !ok {
		return
	}
	l, err := st.ListPunishments(c.Request.Context(), beaconlabs.PunishmentFilter{PlayerUUID: uuid}, blPage(c))
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, l)
}

// @Summary Reports by or against a player
// @Success 200 {object} beaconlabs.List[beaconlabs.Report]
// @Router /api/beaconlabs/players/{uuid}/reports [get]
// @Security OAuth2Application[beaconlabs.view]
func blPlayerReports(c *gin.Context) {
	uuid, ok := blUUID(c)
	if !ok {
		return
	}
	st, ok := blStore(c)
	if !ok {
		return
	}
	l, err := st.ListReports(c.Request.Context(), beaconlabs.ReportFilter{PlayerUUID: uuid}, blPage(c))
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, l)
}

// @Summary Player play sessions
// @Success 200 {object} beaconlabs.List[beaconlabs.Session]
// @Router /api/beaconlabs/players/{uuid}/sessions [get]
// @Security OAuth2Application[beaconlabs.view]
func blPlayerSessions(c *gin.Context) {
	uuid, ok := blUUID(c)
	if !ok {
		return
	}
	st, ok := blStore(c)
	if !ok {
		return
	}
	l, err := st.PlayerSessions(c.Request.Context(), uuid, blPage(c))
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, l)
}

// @Summary Player friends and pending requests
// @Success 200 {array} beaconlabs.Friend
// @Router /api/beaconlabs/players/{uuid}/friends [get]
// @Security OAuth2Application[beaconlabs.view]
func blPlayerFriends(c *gin.Context) {
	uuid, ok := blUUID(c)
	if !ok {
		return
	}
	st, ok := blStore(c)
	if !ok {
		return
	}
	l, err := st.PlayerFriends(c.Request.Context(), uuid)
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, l)
}

// @Summary Player /settings values
// @Success 200 {object} map[string]string
// @Router /api/beaconlabs/players/{uuid}/settings [get]
// @Security OAuth2Application[beaconlabs.view]
func blPlayerSettings(c *gin.Context) {
	uuid, ok := blUUID(c)
	if !ok {
		return
	}
	st, ok := blStore(c)
	if !ok {
		return
	}
	m, err := st.PlayerSettings(c.Request.Context(), uuid)
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, m)
}

// @Summary Player IP history
// @Success 200 {object} beaconlabs.List[beaconlabs.IPEntry]
// @Router /api/beaconlabs/players/{uuid}/ips [get]
// @Security OAuth2Application[beaconlabs.ips.view]
func blPlayerIPs(c *gin.Context) {
	uuid, ok := blUUID(c)
	if !ok {
		return
	}
	st, ok := blStore(c)
	if !ok {
		return
	}
	l, err := st.PlayerIPs(c.Request.Context(), uuid, blPage(c))
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, l)
}

// @Summary Players that used an IP
// @Success 200 {array} beaconlabs.Player
// @Router /api/beaconlabs/ips/{ip}/players [get]
// @Security OAuth2Application[beaconlabs.ips.view]
func blPlayersByIP(c *gin.Context) {
	ip := c.Param("ip")
	if !beaconlabs.ValidIP(ip) {
		blError(c, beaconlabs.ErrInvalidIP)
		return
	}
	st, ok := blStore(c)
	if !ok {
		return
	}
	l, err := st.PlayersByIP(c.Request.Context(), ip)
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, l)
}

// @Summary Everything else the plugin stores about a player
// @Description Known names, the last 30 days of sessions and logins, punishment counts by type, report and friend counts, screening state
// @Success 200 {object} beaconlabs.PlayerDetails
// @Router /api/beaconlabs/players/{uuid}/details [get]
// @Security OAuth2Application[beaconlabs.view]
func blPlayerDetails(c *gin.Context) {
	uuid, ok := blUUID(c)
	if !ok {
		return
	}
	st, ok := blStore(c)
	if !ok {
		return
	}
	d, err := st.PlayerDetails(c.Request.Context(), uuid)
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, d)
}

// @Summary Accounts that share an IP with a player
// @Success 200 {array} beaconlabs.Alt
// @Router /api/beaconlabs/players/{uuid}/alts [get]
// @Security OAuth2Application[beaconlabs.ips.view]
func blPlayerAlts(c *gin.Context) {
	uuid, ok := blUUID(c)
	if !ok {
		return
	}
	st, ok := blStore(c)
	if !ok {
		return
	}
	l, err := st.PlayerAlts(c.Request.Context(), uuid)
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, l)
}

// @Summary Names for player UUIDs
// @Description Looks UUIDs up in the plugin tables (at most 100 per call). With remote=true, online-mode UUIDs the database does not know are asked from Mojang (cached). Unknown UUIDs are left out.
// @Param uuid query []string true "player UUIDs" collectionFormat(multi)
// @Param remote query bool false "ask Mojang for unknown online-mode UUIDs"
// @Success 200 {object} map[string]string
// @Router /api/beaconlabs/names [get]
// @Security OAuth2Application[beaconlabs.view]
func blNames(c *gin.Context) {
	var uuids []string
	for _, v := range c.QueryArray("uuid") {
		for _, u := range strings.Split(v, ",") {
			if u = strings.ToLower(strings.TrimSpace(u)); u != "" {
				if !beaconlabs.ValidUUID(u) {
					blError(c, beaconlabs.ErrInvalidUUID)
					return
				}
				uuids = append(uuids, u)
			}
		}
	}
	if len(uuids) > beaconlabs.MaxNameLookups {
		blError(c, beaconlabs.ErrInvalidUUID)
		return
	}
	st, ok := blStore(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	names, err := st.ResolveNames(ctx, uuids)
	if blError(c, err) {
		return
	}
	if c.Query("remote") == "true" {
		var missing []string
		for _, u := range uuids {
			if names[u] == "" {
				missing = append(missing, u)
			}
		}
		for u, n := range beaconlabs.DefaultMojang.Lookup(ctx, missing) {
			names[u] = n
		}
	}
	c.JSON(http.StatusOK, names)
}

// @Summary What is known about one IP
// @Description The anti-abuse cache entry (parsed AbuseIPDB answer), the players seen on it and screening passes
// @Success 200 {object} beaconlabs.IPDetail
// @Router /api/beaconlabs/ips/{ip} [get]
// @Security OAuth2Application[beaconlabs.ips.view]
func blIPDetail(c *gin.Context) {
	ip := c.Param("ip")
	if !beaconlabs.ValidIP(ip) {
		blError(c, beaconlabs.ErrInvalidIP)
		return
	}
	st, ok := blStore(c)
	if !ok {
		return
	}
	d, err := st.IPDetail(c.Request.Context(), ip)
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, d)
}

// @Summary Activity overview
// @Description Per-day logins, unique players, new players, playtime, peak online, punishments and reports, logins per hour, top playtime and recent events. Cached for a minute.
// @Param days query int false "7, 14, 30 (default) or 90"
// @Success 200 {object} beaconlabs.Activity
// @Router /api/beaconlabs/activity [get]
// @Security OAuth2Application[beaconlabs.view]
func blActivity(c *gin.Context) {
	days, _ := strconv.Atoi(c.Query("days"))
	st, ok := blStore(c)
	if !ok {
		return
	}
	a, err := st.Activity(c.Request.Context(), days)
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, a)
}

// BeaconLabsLookup is returned by GET /api/beaconlabs/lookup.
type BeaconLabsLookup struct {
	Name string `json:"name"`
	UUID string `json:"uuid"`
}

// @Summary Resolve a player name to a UUID
// @Param name query string true "player name"
// @Success 200 {object} api.BeaconLabsLookup
// @Router /api/beaconlabs/lookup [get]
// @Security OAuth2Application[beaconlabs.view]
func blLookup(c *gin.Context) {
	name := c.Query("name")
	if !beaconlabs.ValidPlayerName(name) {
		blError(c, beaconlabs.ErrInvalidPlayer)
		return
	}
	st, ok := blStore(c)
	if !ok {
		return
	}
	uuid, err := st.ResolvePlayerName(c.Request.Context(), name)
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, BeaconLabsLookup{Name: name, UUID: uuid})
}

// BeaconLabsChatlog is returned by GET /api/beaconlabs/players/{uuid}/chatlog.
type BeaconLabsChatlog struct {
	Server    string   `json:"server"`
	UUID      string   `json:"uuid"`
	Lines     []string `json:"lines"`
	Truncated bool     `json:"truncated"`
}

// @Summary Proxy-side chat log of a player
// @Description Reads <pluginDir>/logs/<uuid>.log written by the plugin's FileChatLogger (used by /chatreport)
// @Success 200 {object} api.BeaconLabsChatlog
// @Router /api/beaconlabs/players/{uuid}/chatlog [get]
// @Security OAuth2Application[beaconlabs.view]
func blPlayerChatlog(c *gin.Context) {
	uuid, ok := blUUID(c)
	if !ok {
		return
	}
	server, ok := blServer(c, c.Query("server"))
	if !ok {
		return
	}
	gw := BeaconLabsGateway(middleware.GetDatabase(c))
	data, truncated, err := gw.ReadFileTail(server, blPluginFile(c, gw, server, "logs/"+uuid+".log"), 512*1024)
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, BeaconLabsChatlog{Server: server, UUID: uuid, Lines: beaconlabs.CleanConsole(string(data)), Truncated: truncated})
}

// -------------------------------------------------------------- punishments

// @Summary List punishments
// @Param type query string false "ban, mute, kick or warn"
// @Param active query bool false "only effective (active, not expired) punishments"
// @Param search query string false "player, issuer or reason substring"
// @Success 200 {object} beaconlabs.List[beaconlabs.Punishment]
// @Router /api/beaconlabs/punishments [get]
// @Security OAuth2Application[beaconlabs.view]
func blListPunishments(c *gin.Context) {
	f := beaconlabs.PunishmentFilter{Search: c.Query("search"), ActiveOnly: c.Query("active") == "true"}
	if t := c.Query("type"); t != "" {
		nt, err := beaconlabs.NormalizePunishmentType(t)
		if blError(c, err) {
			return
		}
		f.Type = nt
	}
	if u := c.Query("player"); u != "" {
		if !beaconlabs.ValidUUID(u) {
			blError(c, beaconlabs.ErrInvalidUUID)
			return
		}
		f.PlayerUUID = strings.ToLower(u)
	}
	st, ok := blStore(c)
	if !ok {
		return
	}
	l, err := st.ListPunishments(c.Request.Context(), f, blPage(c))
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, l)
}

// @Summary Get a punishment
// @Success 200 {object} beaconlabs.Punishment
// @Router /api/beaconlabs/punishments/{id} [get]
// @Security OAuth2Application[beaconlabs.view]
func blGetPunishment(c *gin.Context) {
	id, ok := blID(c)
	if !ok {
		return
	}
	st, ok := blStore(c)
	if !ok {
		return
	}
	p, err := st.GetPunishment(c.Request.Context(), id)
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, p)
}

// @Summary Revoke one punishment
// @Description Sets active=false and end_time=now on this row (the plugin has no command for a single entry)
// @Success 200 {object} beaconlabs.Punishment
// @Router /api/beaconlabs/punishments/{id}/revoke [post]
// @Security OAuth2Application[beaconlabs.manage]
func blRevokePunishment(c *gin.Context) {
	id, ok := blID(c)
	if !ok {
		return
	}
	st, ok := blStore(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	if blError(c, st.RevokePunishment(ctx, id)) {
		return
	}
	p, err := st.GetPunishment(ctx, id)
	if blError(c, err) {
		return
	}
	blAudit(c, "revoked punishment %d (%s of %s)", id, p.Type, p.PlayerName)
	c.JSON(http.StatusOK, p)
}

// @Summary Delete one punishment record
// @Success 204
// @Router /api/beaconlabs/punishments/{id} [delete]
// @Security OAuth2Application[beaconlabs.manage]
func blDeletePunishment(c *gin.Context) {
	id, ok := blID(c)
	if !ok {
		return
	}
	st, ok := blStore(c)
	if !ok {
		return
	}
	if blError(c, st.DeletePunishment(c.Request.Context(), id)) {
		return
	}
	blAudit(c, "deleted punishment %d", id)
	c.Status(http.StatusNoContent)
}

// ------------------------------------------------------------------ reports

// @Summary List reports
// @Param status query string false "OPEN, IN_PROGRESS, RESOLVED or REJECTED"
// @Param search query string false "reported, reporter or reason substring"
// @Success 200 {object} beaconlabs.List[beaconlabs.Report]
// @Router /api/beaconlabs/reports [get]
// @Security OAuth2Application[beaconlabs.view]
func blListReports(c *gin.Context) {
	f := beaconlabs.ReportFilter{Search: c.Query("search")}
	if s := c.Query("status"); s != "" {
		ns, err := beaconlabs.NormalizeReportStatus(s)
		if blError(c, err) {
			return
		}
		f.Status = ns
	}
	st, ok := blStore(c)
	if !ok {
		return
	}
	l, err := st.ListReports(c.Request.Context(), f, blPage(c))
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, l)
}

// @Summary Get a report
// @Success 200 {object} beaconlabs.Report
// @Router /api/beaconlabs/reports/{id} [get]
// @Security OAuth2Application[beaconlabs.view]
func blGetReport(c *gin.Context) {
	id, ok := blID(c)
	if !ok {
		return
	}
	st, ok := blStore(c)
	if !ok {
		return
	}
	r, err := st.GetReport(c.Request.Context(), id)
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, r)
}

// ---------------------------------------------------------- whitelist/legal

// @Summary List the proxy whitelist
// @Success 200 {object} beaconlabs.List[beaconlabs.WhitelistEntry]
// @Router /api/beaconlabs/whitelist [get]
// @Security OAuth2Application[beaconlabs.view]
func blListWhitelist(c *gin.Context) {
	st, ok := blStore(c)
	if !ok {
		return
	}
	l, err := st.ListWhitelist(c.Request.Context(), c.Query("search"), blPage(c))
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, l)
}

// @Summary List legal (TOS/privacy) acceptances
// @Success 200 {object} beaconlabs.List[beaconlabs.LegalAcceptance]
// @Router /api/beaconlabs/legal [get]
// @Security OAuth2Application[beaconlabs.view]
func blListLegal(c *gin.Context) {
	uuid := ""
	if u := c.Query("player"); u != "" {
		if !beaconlabs.ValidUUID(u) {
			blError(c, beaconlabs.ErrInvalidUUID)
			return
		}
		uuid = strings.ToLower(u)
	}
	st, ok := blStore(c)
	if !ok {
		return
	}
	l, err := st.LegalAcceptances(c.Request.Context(), uuid, blPage(c))
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, l)
}

// BeaconLabsLegalReset is the body of POST /api/beaconlabs/legal/reset.
type BeaconLabsLegalReset struct {
	// PlayerUUID resets one player; empty resets everyone (requires All=true).
	PlayerUUID string `json:"playerUuid"`
	All        bool   `json:"all"`
}

// BeaconLabsLegalResetResult is returned by POST /api/beaconlabs/legal/reset.
type BeaconLabsLegalResetResult struct {
	Removed int64 `json:"removed"`
}

// @Summary Reset legal acceptance
// @Description Same as the player-only "/legal reset confirm" (all players) or for one player
// @Success 200 {object} api.BeaconLabsLegalResetResult
// @Router /api/beaconlabs/legal/reset [post]
// @Security OAuth2Application[beaconlabs.manage]
func blResetLegal(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	var req BeaconLabsLegalReset
	if err := c.ShouldBindJSON(&req); err != nil {
		blError(c, beaconlabs.ErrInvalidUUID)
		return
	}
	uuid := strings.ToLower(req.PlayerUUID)
	if uuid == "" && !req.All {
		blError(c, beaconlabs.ErrInvalidUUID)
		return
	}
	if uuid != "" && !beaconlabs.ValidUUID(uuid) {
		blError(c, beaconlabs.ErrInvalidUUID)
		return
	}
	st, ok := blStore(c)
	if !ok {
		return
	}
	n, err := st.ResetLegal(c.Request.Context(), uuid)
	if blError(c, err) {
		return
	}
	blAudit(c, "reset legal acceptance (player=%q, removed=%d)", uuid, n)
	c.JSON(http.StatusOK, BeaconLabsLegalResetResult{Removed: n})
}

// --------------------------------------------------------------- anti-abuse

// BeaconLabsAbuse is returned by GET /api/beaconlabs/antiabuse.
type BeaconLabsAbuse struct {
	Stats              beaconlabs.AbuseStats `json:"stats"`
	DefenseMode        string                `json:"defenseMode"`
	ModuleEnabled      bool                  `json:"moduleEnabled"`
	MinConfidenceScore int64                 `json:"minConfidenceScore"`
}

func blAbuseConfig(c *gin.Context) beaconlabs.PluginState {
	s := blSettings(c)
	server, err := beaconlabs.ResolveServer(s, c.Query("server"))
	if err != nil {
		return beaconlabs.ReadPluginState(nil, nil, nil)
	}
	gw := BeaconLabsGateway(middleware.GetDatabase(c))
	data, err := gw.ReadFile(server, blPluginFile(c, gw, server, "abuse.yml"))
	if err != nil {
		data = nil
	}
	return beaconlabs.ReadPluginState(nil, data, nil)
}

// @Summary Anti-abuse overview
// @Success 200 {object} api.BeaconLabsAbuse
// @Router /api/beaconlabs/antiabuse [get]
// @Security OAuth2Application[beaconlabs.view]
func blAbuseStatus(c *gin.Context) {
	st, ok := blStore(c)
	if !ok {
		return
	}
	cfg := blAbuseConfig(c)
	stats, err := st.AbuseStatus(c.Request.Context(), cfg.MinConfidenceScore)
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, BeaconLabsAbuse{Stats: stats, DefenseMode: cfg.DefenseMode, ModuleEnabled: cfg.AbuseModuleEnabled, MinConfidenceScore: cfg.MinConfidenceScore})
}

// @Summary AbuseIPDB IP cache
// @Param filter query string false "whitelisted, blacklisted or flagged"
// @Success 200 {object} beaconlabs.List[beaconlabs.AbuseIP]
// @Router /api/beaconlabs/antiabuse/ips [get]
// @Security OAuth2Application[beaconlabs.ips.view]
func blAbuseIPs(c *gin.Context) {
	f := beaconlabs.AbuseIPFilter{Kind: c.Query("filter"), Search: c.Query("search")}
	switch f.Kind {
	case "", "whitelisted", "blacklisted", "flagged":
	default:
		blError(c, beaconlabs.ErrInvalidType)
		return
	}
	st, ok := blStore(c)
	if !ok {
		return
	}
	if f.Kind == "flagged" {
		f.MinScore = blAbuseConfig(c).MinConfidenceScore
	}
	l, err := st.ListAbuseIPs(c.Request.Context(), f, blPage(c))
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, l)
}

// @Summary Players that joined from flagged IPs (/aa history)
// @Success 200 {object} beaconlabs.List[beaconlabs.FlaggedPlayer]
// @Router /api/beaconlabs/antiabuse/flagged [get]
// @Security OAuth2Application[beaconlabs.view]
func blAbuseFlagged(c *gin.Context) {
	st, ok := blStore(c)
	if !ok {
		return
	}
	l, err := st.FlaggedPlayers(c.Request.Context(), blAbuseConfig(c).MinConfidenceScore, blPage(c))
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, l)
}

// @Summary Playtime leaderboard
// @Success 200 {array} beaconlabs.Player
// @Router /api/beaconlabs/playtime/top [get]
// @Security OAuth2Application[beaconlabs.view]
func blTopPlaytime(c *gin.Context) {
	st, ok := blStore(c)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	if limit <= 0 {
		limit = 10
	}
	l, err := st.TopPlaytime(c.Request.Context(), limit)
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, l)
}

// ------------------------------------------------------------------ actions

// @Summary Supported actions
// @Success 200 {array} string
// @Router /api/beaconlabs/actions [get]
// @Security OAuth2Application[beaconlabs.view]
func blListActions(c *gin.Context) {
	c.JSON(http.StatusOK, beaconlabs.Actions)
}

// BeaconLabsActionRequest is the body of POST /api/beaconlabs/actions.
type BeaconLabsActionRequest struct {
	beaconlabs.Action
	// Server is the proxy server identifier (default: first configured).
	ProxyServer string `json:"proxyServer"`
	// WaitMs collects console output for up to this long (0-5000, default 1000).
	WaitMs *int `json:"waitMs,omitempty"`
}

// @Summary Run a plugin action
// @Description Validates the action and sends the matching plugin console command to the proxy server
// @Success 200 {object} beaconlabs.CommandResult
// @Router /api/beaconlabs/actions [post]
// @Security OAuth2Application[beaconlabs.manage]
func blRunAction(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	var req BeaconLabsActionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		blError(c, beaconlabs.ErrUnknownAction)
		return
	}
	cmd, err := beaconlabs.BuildCommand(req.Action)
	if blError(c, err) {
		return
	}
	server, ok := blServer(c, req.ProxyServer)
	if !ok {
		return
	}
	wait := 1000
	if req.WaitMs != nil {
		wait = *req.WaitMs
	}
	if wait < 0 {
		wait = 0
	}
	if wait > 5000 {
		wait = 5000
	}
	blAudit(c, "action %s on %s: %q", req.Action.Action, server, cmd)
	res, err := beaconlabs.RunCommand(BeaconLabsGateway(middleware.GetDatabase(c)), server, cmd, time.Duration(wait)*time.Millisecond)
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, res)
}

// ------------------------------------------------------------- live queries

// @Summary Read-only live queries
// @Description Commands that show in-memory proxy state (online players, proxies, staff, metrics)
// @Success 200 {array} beaconlabs.LiveQuery
// @Router /api/beaconlabs/live [get]
// @Security OAuth2Application[beaconlabs.view]
func blListLive(c *gin.Context) {
	c.JSON(http.StatusOK, beaconlabs.LiveQueries)
}

// @Summary Run a read-only live query
// @Description Sends the allowlisted read-only command to the proxy console and returns the console output
// @Description collected for waitMs (100-3000, default 1000). Allowed in read-only mode.
// @Param query path string true "query name from GET /api/beaconlabs/live"
// @Param server query string false "proxy server identifier (default: first configured)"
// @Param waitMs query int false "how long to collect console output"
// @Success 200 {object} beaconlabs.CommandResult
// @Router /api/beaconlabs/live/{query} [get]
// @Security OAuth2Application[beaconlabs.view]
func blRunLive(c *gin.Context) {
	q, ok := beaconlabs.FindLiveQuery(c.Param("query"))
	if !ok {
		blError(c, beaconlabs.ErrUnknownAction)
		return
	}
	server, ok := blServer(c, c.Query("server"))
	if !ok {
		return
	}
	wait, err := strconv.Atoi(c.DefaultQuery("waitMs", "1000"))
	if err != nil {
		wait = 1000
	}
	wait = min(max(wait, 100), 3000)
	res, err := beaconlabs.RunCommand(BeaconLabsGateway(middleware.GetDatabase(c)), server, q.Command, time.Duration(wait)*time.Millisecond)
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, res)
}

// ------------------------------------------------------------- config files

// @Summary List the plugin's config files
// @Success 200 {array} beaconlabs.ConfigFile
// @Router /api/beaconlabs/config [get]
// @Security OAuth2Application[beaconlabs.view]
func blListConfig(c *gin.Context) {
	c.JSON(http.StatusOK, beaconlabs.ConfigFiles)
}

// BeaconLabsConfigFile is returned by GET /api/beaconlabs/config/{name}.
type BeaconLabsConfigFile struct {
	Server   string         `json:"server"`
	Name     string         `json:"name"`
	Content  string         `json:"content"`
	Parsed   map[string]any `json:"parsed"`
	Redacted []string       `json:"redacted"`
}

// BeaconLabsConfigUpdate is the body of PUT /api/beaconlabs/config/{name}.
type BeaconLabsConfigUpdate struct {
	Content string `json:"content"`
}

func blConfigName(c *gin.Context) (string, bool) {
	name := c.Param("name")
	if _, ok := beaconlabs.FindConfigFile(name); !ok {
		blError(c, beaconlabs.ErrUnknownFile)
		return "", false
	}
	return name, true
}

// @Summary Read a plugin config file
// @Description Credentials (database/redis passwords, shared secret, AbuseIPDB key, webhook URL) are replaced by "********"
// @Success 200 {object} api.BeaconLabsConfigFile
// @Router /api/beaconlabs/config/{name} [get]
// @Security OAuth2Application[beaconlabs.view]
func blGetConfig(c *gin.Context) {
	name, ok := blConfigName(c)
	if !ok {
		return
	}
	server, ok := blServer(c, c.Query("server"))
	if !ok {
		return
	}
	gw := BeaconLabsGateway(middleware.GetDatabase(c))
	data, err := gw.ReadFile(server, blPluginFile(c, gw, server, name))
	if blError(c, err) {
		return
	}
	redacted, keys, err := beaconlabs.RedactConfig(name, data)
	if blError(c, err) {
		return
	}
	parsed, err := beaconlabs.ParseConfig(name, data)
	if err != nil {
		parsed = nil
	}
	c.JSON(http.StatusOK, BeaconLabsConfigFile{Server: server, Name: name, Content: string(redacted), Parsed: parsed, Redacted: keys})
}

// @Summary Replace a plugin config file
// @Description The YAML is validated against the plugin's expected types; "********" keeps the stored secret
// @Success 200 {object} api.BeaconLabsConfigFile
// @Router /api/beaconlabs/config/{name} [put]
// @Security OAuth2Application[beaconlabs.manage]
func blPutConfig(c *gin.Context) {
	name, ok := blConfigName(c)
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2*beaconlabs.MaxFileSize)
	var req BeaconLabsConfigUpdate
	if err := c.ShouldBindJSON(&req); err != nil {
		blError(c, beaconlabs.ErrInvalidYAML)
		return
	}
	content := []byte(req.Content)
	if blError(c, beaconlabs.ValidateConfig(name, content)) {
		return
	}
	server, ok := blServer(c, c.Query("server"))
	if !ok {
		return
	}
	gw := BeaconLabsGateway(middleware.GetDatabase(c))
	file := blPluginFile(c, gw, server, name)
	original, err := gw.ReadFile(server, file)
	if err != nil && !errors.Is(err, beaconlabs.ErrNotFound) {
		blError(c, err)
		return
	}
	content, err = beaconlabs.RestoreSecrets(name, content, original)
	if blError(c, err) {
		return
	}
	if blError(c, gw.WriteFile(server, file, content)) {
		return
	}
	blAudit(c, "wrote %s on %s", name, server)
	redacted, keys, err := beaconlabs.RedactConfig(name, content)
	if blError(c, err) {
		return
	}
	parsed, _ := beaconlabs.ParseConfig(name, content)
	c.JSON(http.StatusOK, BeaconLabsConfigFile{Server: server, Name: name, Content: string(redacted), Parsed: parsed, Redacted: keys})
}

// BeaconLabsBadwords is the body/response of /api/beaconlabs/badwords.
type BeaconLabsBadwords struct {
	Words []string `json:"words"`
}

// @Summary Chat filter words
// @Success 200 {object} api.BeaconLabsBadwords
// @Router /api/beaconlabs/badwords [get]
// @Security OAuth2Application[beaconlabs.view]
func blGetBadwords(c *gin.Context) {
	server, ok := blServer(c, c.Query("server"))
	if !ok {
		return
	}
	gw := BeaconLabsGateway(middleware.GetDatabase(c))
	data, err := gw.ReadFile(server, blPluginFile(c, gw, server, "badwords.yml"))
	if blError(c, err) {
		return
	}
	words, err := beaconlabs.ReadBadwords(data)
	if blError(c, err) {
		return
	}
	c.JSON(http.StatusOK, BeaconLabsBadwords{Words: words})
}

// @Summary Replace the chat filter words
// @Description Rewrites badwords.yml (comments are not kept); takes effect after a proxy restart
// @Success 200 {object} api.BeaconLabsBadwords
// @Router /api/beaconlabs/badwords [put]
// @Security OAuth2Application[beaconlabs.manage]
func blPutBadwords(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2*beaconlabs.MaxFileSize)
	var req BeaconLabsBadwords
	if err := c.ShouldBindJSON(&req); err != nil {
		blError(c, beaconlabs.ErrInvalidText)
		return
	}
	if len(req.Words) > 10000 {
		blError(c, beaconlabs.ErrTooLarge)
		return
	}
	data, err := beaconlabs.BuildBadwords(req.Words)
	if blError(c, err) {
		return
	}
	server, ok := blServer(c, c.Query("server"))
	if !ok {
		return
	}
	gw := BeaconLabsGateway(middleware.GetDatabase(c))
	if blError(c, gw.WriteFile(server, blPluginFile(c, gw, server, "badwords.yml"), data)) {
		return
	}
	words, _ := beaconlabs.ReadBadwords(data)
	blAudit(c, "wrote badwords.yml on %s (%d words)", server, len(words))
	c.JSON(http.StatusOK, BeaconLabsBadwords{Words: words})
}

// --------------------------------------------------------------------- logs

// BeaconLabsLogs is returned by GET /api/beaconlabs/logs.
type BeaconLabsLogs struct {
	Server    string                `json:"server"`
	Source    string                `json:"source"`
	Epoch     int64                 `json:"epoch"`
	Truncated bool                  `json:"truncated"`
	Entries   []beaconlabs.LogEntry `json:"entries"`
}

// @Summary Plugin log lines
// @Description source=console (default) filters the live console buffer; pass the returned epoch as since to tail.
// @Description source=file reads the tail of the proxy log file (default logs/latest.log).
// @Param source query string false "console or file"
// @Param since query int false "console epoch from the previous response"
// @Param level query string false "minimum level (DEBUG, INFO, WARN, ERROR)"
// @Param search query string false "message substring"
// @Param limit query int false "newest N entries (default 500, max 5000)"
// @Success 200 {object} api.BeaconLabsLogs
// @Router /api/beaconlabs/logs [get]
// @Security OAuth2Application[beaconlabs.view]
func blLogs(c *gin.Context) {
	server, ok := blServer(c, c.Query("server"))
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	if limit <= 0 {
		limit = 500
	}
	if limit > 5000 {
		limit = 5000
	}
	f := beaconlabs.LogFilter{MinLevel: c.Query("level"), Search: c.Query("search"), Limit: limit}
	gw := BeaconLabsGateway(middleware.GetDatabase(c))
	out := BeaconLabsLogs{Server: server, Source: c.DefaultQuery("source", "console")}
	switch out.Source {
	case "console":
		since, _ := strconv.ParseInt(c.DefaultQuery("since", "0"), 10, 64)
		raw, epoch, err := gw.Console(server, since)
		if blError(c, err) {
			return
		}
		out.Epoch = epoch
		out.Entries = beaconlabs.ParsePluginLogs(string(raw), f)
	case "file":
		raw, truncated, err := gw.ReadFileTail(server, blSettings(c).LogFile, beaconlabs.MaxFileSize)
		if blError(c, err) {
			return
		}
		out.Truncated = truncated
		out.Entries = beaconlabs.ParsePluginLogs(string(raw), f)
	default:
		blError(c, beaconlabs.ErrInvalidType)
		return
	}
	c.JSON(http.StatusOK, out)
}
