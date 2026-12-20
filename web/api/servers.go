package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid/v5"
	"github.com/gorilla/websocket"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/audit"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/servermove"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/pufferpanel/pufferpanel/v3/utils"
	"github.com/spf13/cast"
	"gorm.io/gorm"
)

func registerServers(g *gin.RouterGroup) {
	g.Handle("GET", "", searchServers)
	g.Handle("OPTIONS", "", response.CreateOptions("GET"))

	g.Handle("GET", "/:serverId", middleware.RequiresPermission(scopes.ScopeServerView), middleware.ResolveServerPanel, getServer)
	g.Handle("PUT", "/:serverId", middleware.RequiresPermission(scopes.ScopeServerCreate), audit.OnSuccess("server.create", audit.TargetServer, "serverId"), middleware.HasTransaction, createServer)
	g.Handle("DELETE", "/:serverId", middleware.RequiresPermission(scopes.ScopeServerDelete), audit.OnSuccess("server.delete", audit.TargetServer, "serverId"), middleware.ResolveServerPanel, middleware.HasTransaction, deleteServer)
	g.Handle("OPTIONS", "/:serverId", response.CreateOptions("PUT", "GET", "POST", "DELETE"))

	g.Handle("PUT", "/:serverId/name/:name", middleware.RequiresPermission(scopes.ScopeServerEditName), audit.OnSuccess("server.rename", audit.TargetServer, "serverId", "name"), middleware.ResolveServerPanel, middleware.HasTransaction, renameServer)
	g.Handle("OPTIONS", "/:serverId/name", response.CreateOptions("PUT"))
	g.Handle("OPTIONS", "/:serverId/name/:name", response.CreateOptions("PUT"))

	g.Handle("GET", "/:serverId/definition", middleware.RequiresPermission(scopes.ScopeServerViewDefinition), middleware.ResolveServerPanel, proxyServerRequest)
	g.Handle("PUT", "/:serverId/definition", middleware.RequiresPermission(scopes.ScopeServerEditDefinition), audit.OnSuccess("server.definition.edit", audit.TargetServer, "serverId"), middleware.ResolveServerPanel, middleware.HasTransaction, editServer)
	g.Handle("OPTIONS", "/:serverId/definition", response.CreateOptions("PUT", "GET"))

	g.Handle("GET", "/:serverId/user", middleware.RequiresPermission(scopes.ScopeServerUserView), middleware.ResolveServerPanel, getServerUsers)
	g.Handle("OPTIONS", "/:serverId/user", response.CreateOptions("GET"))

	g.Handle("GET", "/:serverId/user/:email", middleware.RequiresPermission(scopes.ScopeServerUserView), middleware.ResolveServerPanel, getServerUsers)
	g.Handle("PUT", "/:serverId/user/:email", middleware.RequiresPermission(scopes.ScopeServerUserEdit), audit.OnSuccess("server.user.edit", audit.TargetServer, "serverId", "email"), middleware.ResolveServerPanel, middleware.HasTransaction, editServerUser)
	g.Handle("DELETE", "/:serverId/user/:email", middleware.RequiresPermission(scopes.ScopeServerUserDelete), audit.OnSuccess("server.user.remove", audit.TargetServer, "serverId", "email"), middleware.ResolveServerPanel, middleware.HasTransaction, removeServerUser)
	g.Handle("OPTIONS", "/:serverId/user/:email", response.CreateOptions("GET", "PUT", "DELETE"))

	g.GET("/:serverId/data", middleware.RequiresPermission(scopes.ScopeServerViewData), middleware.ResolveServerPanel, proxyServerRequest)
	g.POST("/:serverId/data", middleware.RequiresPermission(scopes.ScopeServerEditData), audit.OnSuccess("server.data.edit", audit.TargetServer, "serverId"), middleware.ResolveServerPanel, editServerData)
	g.PUT("/:serverId/data", middleware.RequiresPermission(scopes.ScopeServerEditDataAdmin), audit.OnSuccess("server.data.edit", audit.TargetServer, "serverId"), middleware.ResolveServerPanel, editServerDataAdmin)
	g.OPTIONS("/:serverId/data", response.CreateOptions("GET", "POST", "PUT"))

	g.GET("/:serverId/flags", middleware.RequiresPermission(scopes.ScopeServerViewFlags), middleware.ResolveServerPanel, proxyServerRequest)
	g.POST("/:serverId/flags", middleware.RequiresPermission(scopes.ScopeServerEditFlags), audit.OnSuccess("server.flags.edit", audit.TargetServer, "serverId"), middleware.ResolveServerPanel, proxyServerRequest)
	g.OPTIONS("/:serverId/flags", response.CreateOptions("GET", "POST"))

	g.GET("/:serverId/tasks", middleware.RequiresPermission(scopes.ScopeServerTaskView), middleware.ResolveServerPanel, proxyServerRequest)
	g.OPTIONS("/:serverId/tasks", response.CreateOptions("GET"))

	g.GET("/:serverId/tasks/:taskId", middleware.RequiresPermission(scopes.ScopeServerTaskRun), middleware.ResolveServerPanel, proxyServerRequest)
	g.PUT("/:serverId/tasks/:taskId", middleware.RequiresPermission(scopes.ScopeServerTaskEdit), audit.OnSuccess("automation.task.edit", audit.TargetServer, "serverId", "taskId"), middleware.ResolveServerPanel, proxyServerRequest)
	g.DELETE("/:serverId/tasks/:taskId", middleware.RequiresPermission(scopes.ScopeServerTaskDelete), audit.OnSuccess("automation.task.delete", audit.TargetServer, "serverId", "taskId"), middleware.ResolveServerPanel, proxyServerRequest)
	g.OPTIONS("/:serverId/tasks/:taskId", response.CreateOptions("GET", "PUT", "DELETE"))

	g.POST("/:serverId/tasks/:taskId/run", middleware.RequiresPermission(scopes.ScopeServerTaskRun), audit.OnSuccess("automation.task.run", audit.TargetServer, "serverId", "taskId"), middleware.ResolveServerPanel, proxyServerRequest)
	g.OPTIONS("/:serverId/tasks/:taskId/run", response.CreateOptions("POST"))

	g.POST("/:serverId/reload", middleware.RequiresPermission(scopes.ScopeServerReload), audit.OnSuccess("server.reload", audit.TargetServer, "serverId"), middleware.ResolveServerPanel, proxyServerRequest)
	g.OPTIONS("/:serverId/reload", response.CreateOptions("POST"))

	g.POST("/:serverId/start", middleware.RequiresPermission(scopes.ScopeServerStart), audit.OnSuccess("server.start", audit.TargetServer, "serverId"), middleware.ResolveServerPanel, proxyServerRequest)
	g.OPTIONS("/:serverId/start", response.CreateOptions("POST"))

	g.POST("/:serverId/restart", middleware.RequiresPermission(scopes.ScopeServerStart), audit.OnSuccess("server.restart", audit.TargetServer, "serverId"), middleware.RequiresPermission(scopes.ScopeServerStop), middleware.ResolveServerPanel, proxyServerRequest)
	g.OPTIONS("/:serverId/restart", response.CreateOptions("POST"))

	g.POST("/:serverId/stop", middleware.RequiresPermission(scopes.ScopeServerStop), audit.OnSuccess("server.stop", audit.TargetServer, "serverId"), middleware.ResolveServerPanel, proxyServerRequest)
	g.OPTIONS("/:serverId/stop", response.CreateOptions("POST"))

	g.POST("/:serverId/kill", middleware.RequiresPermission(scopes.ScopeServerKill), audit.OnSuccess("server.kill", audit.TargetServer, "serverId"), middleware.ResolveServerPanel, proxyServerRequest)
	g.OPTIONS("/:serverId/kill", response.CreateOptions("POST"))

	g.POST("/:serverId/install", middleware.RequiresPermission(scopes.ScopeServerInstall), audit.OnSuccess("server.install", audit.TargetServer, "serverId"), middleware.ResolveServerPanel, proxyServerRequest)
	g.OPTIONS("/:serverId/install", response.CreateOptions("POST"))

	g.GET("/:serverId/file/*filename", middleware.RequiresPermission(scopes.ScopeServerFileView), middleware.ResolveServerPanel, proxyServerRequest)
	g.PUT("/:serverId/file/*filename", middleware.RequiresPermission(scopes.ScopeServerFileEdit), audit.Middleware(audit.Spec{Action: "server.file.write", TargetType: audit.TargetServer, TargetParam: "serverId", Params: []string{"filename"}, Query: []string{"folder"}}), middleware.ResolveServerPanel, proxyServerRequest)
	g.DELETE("/:serverId/file/*filename", middleware.RequiresPermission(scopes.ScopeServerFileEdit), audit.OnSuccess("server.file.delete", audit.TargetServer, "serverId", "filename"), middleware.ResolveServerPanel, proxyServerRequest)
	g.POST("/:serverId/file/*filename", middleware.RequiresPermission(scopes.ScopeServerFileEdit), audit.Middleware(audit.Spec{Action: "server.file.move", TargetType: audit.TargetServer, TargetParam: "serverId", Params: []string{"filename"}, Body: audit.BodyFields("to", "overwrite")}), middleware.ResolveServerPanel, proxyServerRequest)
	g.OPTIONS("/:serverId/file/*filename", response.CreateOptions("GET", "PUT", "DELETE", "POST"))

	g.GET("/:serverId/console", middleware.RequiresPermission(scopes.ScopeServerConsole), middleware.ResolveServerPanel, proxyServerRequest)
	g.POST("/:serverId/console", middleware.RequiresPermission(scopes.ScopeServerSendCommand), audit.Middleware(audit.Spec{Action: "server.console.command", TargetType: audit.TargetServer, TargetParam: "serverId", Body: audit.BodyText("command", 500)}), middleware.ResolveServerPanel, proxyServerRequest)
	g.OPTIONS("/:serverId/console", response.CreateOptions("GET", "POST"))

	g.GET("/:serverId/stats", middleware.RequiresPermission(scopes.ScopeServerStats), middleware.ResolveServerPanel, proxyServerRequest)
	g.OPTIONS("/:serverId/stats", response.CreateOptions("GET"))

	g.HEAD("/:serverId/query", middleware.RequiresPermission(scopes.ScopeServerStats), middleware.ResolveServerPanel, proxyServerRequest)
	g.GET("/:serverId/query", middleware.RequiresPermission(scopes.ScopeServerStats), middleware.ResolveServerPanel, proxyServerRequest)
	g.OPTIONS("/:serverId/query", response.CreateOptions("POST"))

	g.GET("/:serverId/status", middleware.RequiresPermission(scopes.ScopeServerStatus), middleware.ResolveServerPanel, proxyServerRequest)
	g.OPTIONS("/:serverId/status", response.CreateOptions("GET"))

	g.HEAD("/:serverId/archive/*filename", middleware.RequiresPermission(scopes.ScopeServerFileEdit), middleware.ResolveServerPanel, proxyServerRequest)
	g.POST("/:serverId/archive/*filename", middleware.RequiresPermission(scopes.ScopeServerFileEdit), audit.Middleware(audit.Spec{Action: "server.file.archive", TargetType: audit.TargetServer, TargetParam: "serverId", Params: []string{"filename"}, Body: archiveFiles}), middleware.ResolveServerPanel, proxyServerRequest)
	g.OPTIONS("/:serverId/archive/*filename", response.CreateOptions("HEAD", "POST"))

	g.POST("/:serverId/extract/*filename", middleware.RequiresPermission(scopes.ScopeServerFileEdit), audit.Middleware(audit.Spec{Action: "server.file.extract", TargetType: audit.TargetServer, TargetParam: "serverId", Params: []string{"filename"}, Query: []string{"destination"}}), middleware.ResolveServerPanel, proxyServerRequest)
	g.OPTIONS("/:serverId/extract/*filename", response.CreateOptions("POST"))

	g.GET("/:serverId/backup", middleware.RequiresPermission(scopes.ScopeServerBackupView), middleware.ResolveServerPanel, getBackups)
	g.OPTIONS("/:serverId/backup", response.CreateOptions("GET"))
	g.GET("/:serverId/backup/:backupId", middleware.RequiresPermission(scopes.ScopeServerBackupView), middleware.ResolveServerPanel, getBackup)
	g.DELETE("/:serverId/backup/:backupId", middleware.RequiresPermission(scopes.ScopeServerBackupDelete), audit.OnSuccess("backup.delete", audit.TargetServer, "serverId", "backupId"), middleware.ResolveServerPanel, deleteBackup)
	g.OPTIONS("/:serverId/backup/:backupId", response.CreateOptions("GET", "DELETE"))
	g.POST("/:serverId/backup/create", middleware.RequiresPermission(scopes.ScopeServerBackupCreate), audit.OnSuccess("backup.create", audit.TargetServer, "serverId"), middleware.ResolveServerPanel, createBackup)
	g.OPTIONS("/:serverId/backup/create", response.CreateOptions("POST"))
	g.POST("/:serverId/backup/restore/:backupId", middleware.RequiresPermission(scopes.ScopeServerBackupRestore), audit.OnSuccess("backup.restore", audit.TargetServer, "serverId", "backupId"), middleware.ResolveServerPanel, restoreBackup)
	g.OPTIONS("/:serverId/backup/restore/:backupId", response.CreateOptions("POST"))
	g.GET("/:serverId/backup/download/:backupId", middleware.RequiresPermission(scopes.ScopeServerBackupView), middleware.ResolveServerPanel, downloadBackup)
	g.OPTIONS("/:serverId/backup/download/:backupId", response.CreateOptions("GET"))
	registerServerBackups(g) // Fugu: scheduled backups

	registerServerIdentity(g)
	registerServerSoftware(g) // Fugu: the server Software tab

	p := g.Group("/:serverId/socket")
	{
		p.GET("", middleware.RequiresPermission(scopes.ScopeServerView), cors.New(cors.Config{
			AllowAllOrigins:  true,
			AllowCredentials: true,
		}), middleware.ResolveServerPanel, stripQuery, proxyServerRequest)
		p.Handle("CONNECT", "", middleware.RequiresPermission(scopes.ScopeServerView), func(c *gin.Context) {
			c.Header("Access-Control-Allow-Origin", "*")
			c.Header("Access-Control-Allow-Credentials", "false")
		})
		p.OPTIONS("", response.CreateOptions("GET"))
	}
}

// @Summary Search servers
// @Description Gets servers, and allowing for filtering of servers. * is a wildcard that can be used for text inputs
// @Success 200 {object} models.ServerSearchResponse
// @Param username query string false "Username to filter on, default is current user if NOT admin"
// @Param node query uint false "Node ID to filter on"
// @Param name query string false "Name of server to filter on"
// @Param limit query uint false "Max number of results to return"
// @Param page query uint false "What page to get back for many results"
// @Router /api/servers [get]
// @Security OAuth2Application[server.view]
func searchServers(c *gin.Context) {
	var err error
	db := middleware.GetDatabase(c)
	ss := &services.Server{DB: db}
	ps := &services.Permission{DB: db}

	username := c.DefaultQuery("username", "")
	nodeQuery := c.DefaultQuery("node", "0")
	nameFilter := c.DefaultQuery("name", "*")
	pageSizeQuery := c.DefaultQuery("limit", strconv.Itoa(DefaultPageSize))
	pageQuery := c.DefaultQuery("page", strconv.Itoa(1))

	pageSize, err := strconv.Atoi(pageSizeQuery)
	if response.HandleError(c, err, http.StatusBadRequest) || pageSize <= 0 {
		response.HandleError(c, pufferpanel.ErrFieldTooSmall("pageSize", 0), http.StatusBadRequest)
		return
	}

	if pageSize > MaxPageSize {
		pageSize = MaxPageSize
	}

	page, err := strconv.Atoi(pageQuery)
	if response.HandleError(c, err, http.StatusBadRequest) || page <= 0 {
		response.HandleError(c, pufferpanel.ErrFieldTooSmall("page", 0), http.StatusBadRequest)
		return
	}

	node, err := strconv.Atoi(nodeQuery)
	if response.HandleError(c, err, http.StatusBadRequest) || node < 0 {
		response.HandleError(c, pufferpanel.ErrFieldTooSmall("nodeId", 0), http.StatusBadRequest)
		return
	}

	user := c.MustGet("user").(*models.User)

	perms, err := ps.GetForUser(user.ID)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	isAdmin := false
	for _, p := range perms {
		if scopes.ContainsScope(p.Scopes, scopes.ScopeAdmin) {
			isAdmin = true
		}
	}

	if !isAdmin && username != "" && user.Username != username {
		c.JSON(http.StatusOK, &models.ServerSearchResponse{
			Servers: []*models.ServerView{},
			Metadata: &pufferpanel.Metadata{Paging: &pufferpanel.Paging{
				Page:    1,
				Size:    0,
				MaxSize: MaxPageSize,
				Total:   0,
			}},
		})
		return
	} else if !isAdmin {
		username = user.Username
	}

	searchCriteria := services.ServerSearch{
		Username: username,
		NodeId:   uint(node),
		Name:     nameFilter,
		PageSize: uint(pageSize),
		Page:     uint(page),
	}

	results, total, err := ss.Search(searchCriteria)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	data := models.RemoveServerPrivateInfoFromAll(models.FromServers(results))

	//perms already holds every permission set of the user (global and per server), so there is no need to
	//query the database again for each server in the page
	canGetStatus := serverStatusChecker(perms)
	for _, v := range data {
		v.CanGetStatus = isAdmin || canGetStatus(v.Identifier)
	}

	//Fugu: mark temporary servers of the network screen
	addTemporaryViews(db, data)

	c.JSON(http.StatusOK, &models.ServerSearchResponse{
		Servers: data,
		Metadata: &pufferpanel.Metadata{Paging: &pufferpanel.Paging{
			Page:    uint(page),
			Size:    uint(pageSize),
			MaxSize: MaxPageSize,
			Total:   total,
		}},
	})
}

// serverStatusChecker returns a function that reports if a user with the given permission sets may get the
// status of a server. Global permission sets apply to every server, server permission sets only to their own
// server, the same rules HasPermission applies.
func serverStatusChecker(perms []*models.Permissions) func(serverId string) bool {
	global := false
	servers := make(map[string]bool)
	for _, p := range perms {
		if p == nil || !scopes.ContainsScope(p.Scopes, scopes.ScopeServerStatus) {
			continue
		}
		if p.ServerIdentifier == nil || *p.ServerIdentifier == "" {
			global = true
		} else {
			servers[*p.ServerIdentifier] = true
		}
	}
	return func(serverId string) bool {
		return global || servers[serverId]
	}
}

// @Summary Get a server
// @Description Gets a particular server
// @Success 200 {object} models.GetServerResponse
// @Param id path string true "Server ID"
// @Router /api/servers/{id} [get]
// @Security OAuth2Application[server.view]
func getServer(c *gin.Context) {
	server := getServerFromGin(c)

	_, includePerms := c.GetQuery("perms")
	var perms *models.PermissionView
	if includePerms {
		db, err := database.GetConnection()
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}

		u := c.MustGet("user").(*models.User)

		ps := &services.Permission{DB: db}

		p, err := ps.GetForUserAndServer(u.ID, server.Identifier)
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}
		perms = models.FromPermission(p)

		//Fugu: when the caller's own access ends
		perms.ExpiresAt, err = (&services.ServerAccess{DB: db}).Expiry(server.Identifier, u.ID)
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}

		//Fugu: the caller's own backup limits
		limit, err := (&services.ServerLimits{DB: db}).Limit(server.Identifier, u.ID)
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}
		if limit.MaxBackups > 0 {
			perms.MaxBackups = &limit.MaxBackups
		}
		if limit.MaxBackupStorageMB > 0 {
			perms.MaxBackupStorageMb = &limit.MaxBackupStorageMB
		}
	}

	d := &models.GetServerResponse{
		Server: models.RemoveServerPrivateInfo(models.FromServer(server)),
		Perms:  perms,
	}
	//Fugu: mark temporary servers of the network screen
	if db, err := database.GetConnection(); err == nil {
		addTemporaryViews(db, []*models.ServerView{d.Server})
	}

	c.JSON(http.StatusOK, d)
}

// @Summary Create server
// @Description Creates a server
// @Success 200 {object} models.CreateServerResponse
// @Param id path string true "Server ID"
// @Param server body models.ServerCreation true "Creation information"
// @Router /api/servers/{id} [put]
// @Security OAuth2Application[server.create]
func createServer(c *gin.Context) {
	//Fugu: the network screen's snapshot must show the change
	defer network.InvalidateInventory()
	var err error
	db := middleware.GetDatabase(c)
	ss := &services.Server{DB: db}
	ns := &services.Node{DB: db}
	us := &services.User{DB: db}
	ps := &services.Permission{DB: db}

	serverId := c.Param("serverId")

	if serverId == "" {
		gen, err := uuid.NewV4()
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}
		serverId = gen.String()[:8]
	}

	postBody := &models.ServerCreation{}
	err = c.ShouldBindJSON(&postBody)
	postBody.Identifier = serverId
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	if !serverTypeAllowed(postBody.Type.Type, config.AllowedServerTypes.Value()) {
		response.HandleError(c, pufferpanel.ErrServerTypeNotAllowed(postBody.Type.Type), http.StatusBadRequest)
		return
	}

	node, err := ns.Get(postBody.NodeId)

	if errors.Is(err, gorm.ErrRecordNotFound) {
		response.HandleError(c, pufferpanel.ErrNodeInvalid, http.StatusBadRequest)
		return
	} else if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	port, err := getFromDataOrDefault(postBody.Variables, "port", uint16(0))
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	ip, err := getFromDataOrDefault(postBody.Variables, "ip", "0.0.0.0")
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	if postBody.Name == "" {
		postBody.Name = postBody.Identifier
	}

	server := &models.Server{
		Name:       postBody.Name,
		Identifier: postBody.Identifier,
		NodeID:     node.ID,
		IP:         cast.ToString(ip),
		Port:       cast.ToUint16(port),
		Type:       postBody.Type.Type,
		Icon:       postBody.Icon,
	}

	users := make([]*models.User, len(postBody.Users))

	for k, v := range postBody.Users {
		user, err := us.Get(v)
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}

		users[k] = user
	}

	err = ss.Create(server)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	for _, v := range users {
		perm, err := ps.GetForUserAndServer(v.ID, server.Identifier)
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}

		perm.Scopes = services.DefaultServerUserScopes()

		err = ps.UpdatePermissions(perm)
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}
	}

	reader := &bytes.Buffer{}
	err = json.NewEncoder(reader).Encode(&postBody.Server)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	nodeResponse, err := ns.CallNode(node, "PUT", "/daemon/server/"+server.Identifier, io.NopCloser(reader), c.Request.Header)
	defer utils.CloseResponse(nodeResponse)

	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	if nodeResponse.StatusCode != http.StatusOK {
		resData, err := io.ReadAll(nodeResponse.Body)
		if err != nil {
			logging.Error.Printf("Failed to parse response from daemon\n%s", err.Error())
		}
		logging.Error.Printf("Unexpected response from daemon: %+v\n%s", nodeResponse.StatusCode, string(resData))
		//assume daemon gives us a valid response, directly forward to client
		c.Header("Content-Type", "application/json")
		c.Status(nodeResponse.StatusCode)
		_, _ = c.Writer.Write(resData)
		c.Abort()
		return
	}

	es := services.GetEmailService()
	for _, user := range users {
		err = es.SendEmail(user.Email, "addedToServer", map[string]interface{}{
			"Server":        server,
			"RegisterToken": "",
		}, true)
		if err != nil {
			//since we don't want to tell the user it failed, we'll log and move on
			logging.Error.Printf("Error sending email: %s", err)
		}
	}

	c.JSON(http.StatusOK, &models.CreateServerResponse{Id: serverId})
}

// @Summary Update server definition
// @Description Updates a server definition
// @Success 204 {object} nil
// @Param id path string true "Server ID"
// @Param server body models.ServerWithName true "Server definition"
// @Router /api/servers/{id}/definition [put]
// @Security OAuth2Application[server.definition.edit]
func editServer(c *gin.Context) {
	//Fugu: the network screen's snapshot must show the change
	defer network.InvalidateInventory()
	var err error
	db := middleware.GetDatabase(c)
	ss := &services.Server{DB: db}
	ns := &services.Node{DB: db}

	server := getServerFromGin(c)

	postBody := &models.ServerWithName{}
	err = c.BindJSON(postBody)
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	postBody.Identifier = server.Identifier

	port, err := getFromDataOrDefault(postBody.Variables, "port", uint16(0))
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	server.Port = cast.ToUint16(port)

	ip, err := getFromDataOrDefault(postBody.Variables, "ip", "0.0.0.0")
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	server.IP = cast.ToString(ip)

	if postBody.Name != "" {
		server.Name = postBody.Name
	}

	if postBody.Type.Type != "" {
		server.Type = postBody.Type.Type
	}

	if postBody.Icon != "" {
		server.Icon = postBody.Icon
	}

	err = ss.Update(server)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	data, _ := json.Marshal(postBody)
	reader := io.NopCloser(bytes.NewReader(data))

	nodeResponse, err := ns.CallNode(&server.Node, "PUT", "/daemon/server/"+postBody.Identifier+"/definition", reader, c.Request.Header)
	defer utils.CloseResponse(nodeResponse)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	if nodeResponse.StatusCode != http.StatusNoContent {
		resData, err := io.ReadAll(nodeResponse.Body)
		if err != nil {
			logging.Error.Printf("Failed to parse response from daemon\n%s", err.Error())
		}
		logging.Error.Printf("Unexpected response from daemon: %+v\n%s", nodeResponse.StatusCode, string(resData))
		//assume daemon gives us a valid response, directly forward to client
		c.Header("Content-Type", "application/json")
		c.Status(nodeResponse.StatusCode)
		_, _ = c.Writer.Write(resData)
		return
	}

	if response.HandleError(c, db.Commit().Error, http.StatusInternalServerError) {
		return
	}
	c.Status(http.StatusNoContent)
}

// @Summary Deletes a server
// @Description Deletes a server from the panel
// @Success 204 {object} nil
// @Param id path string true "Server ID"
// @Router /api/servers/{id} [delete]
// @Security OAuth2Application[server.delete]
func deleteServer(c *gin.Context) {
	//Fugu: the network screen's snapshot must show the change
	defer network.InvalidateInventory()
	var err error

	db := middleware.GetDatabase(c)
	ss := &services.Server{DB: db}
	ns := &services.Node{DB: db}

	server := getServerFromGin(c)

	node := &server.Node

	//we need to know what users are impacted by a server being deleted
	ps := services.Permission{DB: db}
	users := make([]models.User, 0)
	perms, err := ps.GetForServer(server.Identifier)
	if err != nil {
		response.HandleError(c, err, http.StatusInternalServerError)
		return
	}
	for _, p := range perms {
		exists := false
		for _, u := range users {
			if u.ID == p.User.ID {
				exists = true
				break
			}
		}
		if exists {
			continue
		}
		users = append(users, p.User)
	}

	_, skipNode := c.GetQuery("skipNode")
	if !skipNode {
		nodeRes, err := ns.CallNode(node, "DELETE", "/daemon/server/"+server.Identifier, nil, nil)
		if response.HandleError(c, err, http.StatusInternalServerError) {
			//node didn't permit it, REVERT!
			db.Rollback()
			return
		}

		if nodeRes.StatusCode != http.StatusNoContent {
			response.HandleError(c, errors.New("invalid status code response: "+nodeRes.Status), http.StatusInternalServerError)
			return
		}
	}

	err = ss.Delete(server.Identifier)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		db.Rollback()
		return
	}

	if response.HandleError(c, db.Commit().Error, http.StatusInternalServerError) {
		return
	}

	removeServerImages(server.Identifier)
	// Fugu: copies earlier moves left on other nodes go with the server (docs/features/server-move.md)
	if r := servermove.Started(); r != nil {
		r.ForgetServer(server.Identifier)
	}

	es := services.GetEmailService()
	for _, u := range users {
		err = es.SendEmail(u.Email, "deletedServer", map[string]interface{}{
			"Server": server,
		}, true)
		if err != nil {
			//since we don't want to tell the user it failed, we'll log and move on
			logging.Error.Printf("Error sending email: %s\n", err)
		}
	}

	c.Status(http.StatusNoContent)
}

// @Summary Gets all users for a server
// @Success 200 {object} []models.UserPermissionsView
// @Param id path string true "Server ID"
// @Param email path string true "Email"
// @Router /api/servers/{id}/user [get]
// @Router /api/servers/{id}/user/{email} [get]
// @Security OAuth2Application[server.users.view]
func getServerUsers(c *gin.Context) {
	var err error
	db := middleware.GetDatabase(c)
	ps := &services.Permission{DB: db}

	server := getServerFromGin(c)

	email := c.Param("email")

	var perms []*models.Permissions
	if email != "" {
		us := &services.User{DB: db}
		var user *models.User
		user, err = us.GetByEmail(email)
		if user == nil || errors.Is(err, gorm.ErrRecordNotFound) {
			response.HandleError(c, err, http.StatusNotFound)
			return
		}
		var p *models.Permissions
		p, err = ps.GetForUserAndServer(user.ID, server.Identifier)
		if p != nil {
			perms = []*models.Permissions{p}
		}
	} else {
		perms, err = ps.GetForServer(server.Identifier)
	}

	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	users := map[*models.User][]*scopes.Scope{}

	for _, v := range perms {
		p := make([]*scopes.Scope, 0)
		for z, r := range users {
			if v.User.ID == z.ID {
				//this is the user
				p = r
				break
			}
		}
		p = append(p, v.Scopes...)

		found := false
		for z := range users {
			if v.User.ID == z.ID {
				//this is the user
				users[z] = p
				found = true
				break
			}
		}
		if !found {
			users[&v.User] = p
		}
	}

	//Fugu: which picture to show for each user, in two queries for the whole list
	emails := make(map[uint]string, len(users))
	for k := range users {
		emails[k.ID] = k.Email
	}
	avatars, err := services.AvatarRefs(db, emails)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	//Fugu: when time-limited access ends
	expiries, err := (&services.ServerAccess{DB: db}).Expiries(server.Identifier)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	//Fugu: per-user backup limits
	limits, err := (&services.ServerLimits{DB: db}).Limits(server.Identifier)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	data := make([]*models.UserPermissionsView, 0)
	for k, v := range users {
		view := &models.UserPermissionsView{
			Username: k.Username,
			Email:    k.Email,
			Scopes:   v,
			Avatar:   avatars[k.ID],
		}
		if end, ok := expiries[k.ID]; ok {
			view.ExpiresAt = &end
		}
		if l, ok := limits[k.ID]; ok {
			view.MaxBackups, view.MaxBackupStorageMb = l.MaxBackups, l.MaxBackupStorageMB
		}
		data = append(data, view)
	}

	c.JSON(http.StatusOK, data)
}

// @Summary Edits access to a server
// @Success 204 {object} nil
// @Param id path string true "Server ID"
// @Param email path string true "Email of user"
// @Param permissions body models.PermissionView true "New permissions to apply"
// @Router /api/servers/{id}/users/{email} [put]
// @Security OAuth2Application[server.users.edit]
func editServerUser(c *gin.Context) {
	var err error
	db := middleware.GetDatabase(c)
	us := &services.User{DB: db}
	ps := &services.Permission{DB: db}

	email := c.Param("email")
	username := c.Param("username")
	if email == "" && username == "" {
		return
	}

	perms := &models.PermissionView{}
	err = c.BindJSON(perms)
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	server := getServerFromGin(c)

	currentUser := c.MustGet("user").(*models.User)
	currentPerms, err := ps.GetForUserAndServer(currentUser.ID, server.Identifier)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	currentGlobalPerms, err := ps.GetForUserAndServer(currentUser.ID, "")
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	var registerToken string
	var user *models.User
	if email != "" {
		user, err = us.GetByEmail(email)
	} else {
		user, err = us.Get(username)
	}

	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) && response.HandleError(c, err, http.StatusInternalServerError) {
		return
	} else if errors.Is(err, gorm.ErrRecordNotFound) {
		if email == "" {
			response.HandleError(c, err, http.StatusBadRequest)
			return
		}
		//we need to create the user here, since it's a new email we've not seen

		un, err := uuid.NewV4()
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}
		user = &models.User{
			Username: un.String(),
			Email:    email,
		}
		token, err := uuid.NewV4()
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}
		registerToken = token.String()
		err = user.SetPassword(registerToken)
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}

		err = us.Create(user)
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}
	}

	existing, err := ps.GetForUserAndServer(user.ID, server.Identifier)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	var firstTimeAccess = false
	if existing.ID == 0 {
		firstTimeAccess = true
	}

	//update perms to match this "setup", but not stomp over what the user can't change
	if scopes.ContainsScope(currentPerms.Scopes, scopes.ScopeServerAdmin) || scopes.ContainsScope(currentGlobalPerms.Scopes, scopes.ScopeServerAdmin) || scopes.ContainsScope(currentGlobalPerms.Scopes, scopes.ScopeAdmin) {
		existing.Scopes = perms.Scopes
	} else {
		//update perms to match this "setup", but not stomp over what the user can't change
		replacement := scopes.UpdateScopesWhereGranted(existing.Scopes, perms.Scopes, currentPerms.Scopes)
		existing.Scopes = replacement
	}

	err = ps.UpdatePermissions(existing)

	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	//Fugu: time-limited access
	isAdmin := scopes.ContainsScope(currentGlobalPerms.Scopes, scopes.ScopeAdmin) || scopes.ContainsScope(currentGlobalPerms.Scopes, scopes.ScopeServerAdmin)
	if !applyAccessExpiry(c, &services.ServerAccess{DB: db}, server.Identifier, user.ID, currentUser.ID, perms, firstTimeAccess, isAdmin) {
		return
	}

	//Fugu: per-user backup limits
	if firstTimeAccess {
		//limits left by an upstream panel removing the access must not carry over to the new access
		if response.HandleError(c, (&services.ServerLimits{DB: db}).ClearLimits(server.Identifier, user.ID), http.StatusInternalServerError) {
			return
		}
	}
	if !applyBackupLimits(c, &services.ServerLimits{DB: db}, server.Identifier, user.ID, currentUser.ID, perms, isAdmin) {
		return
	}

	if response.HandleError(c, db.Commit().Error, http.StatusInternalServerError) {
		return
	}

	//now we can send emails to the people
	if firstTimeAccess {
		es := services.GetEmailService()
		err = es.SendEmail(user.Email, "addedToServer", map[string]interface{}{
			"Server":        server,
			"RegisterToken": registerToken,
			"Email":         user.Email,
		}, true)
		if err != nil {
			//since we don't want to tell the user it failed, we'll log and move on
			logging.Error.Printf("Error sending email: %s\n", err)
		}
	}

	c.Status(http.StatusNoContent)
}

// @Summary Removes access to a server
// @Success 204 {object} nil
// @Param id path string true "Server ID"
// @Param email path string true "Email of user"
// @Router /api/servers/{id}/users/{email} [delete]
// @Security OAuth2Application[server.users.delete]
func removeServerUser(c *gin.Context) {
	var err error
	db := middleware.GetDatabase(c)
	us := &services.User{DB: db}
	ps := &services.Permission{DB: db}

	email := c.Param("email")
	username := c.Param("username")
	if email == "" && username == "" {
		return
	}

	server := getServerFromGin(c)

	var user *models.User
	if email != "" {
		user, err = us.GetByEmail(email)
	} else {
		user, err = us.Get(username)
	}

	if err != nil && response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	perms, err := ps.GetForUserAndServer(user.ID, server.Identifier)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	err = ps.Remove(perms)

	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	//Fugu: the end of time-limited access goes with the access
	err = (&services.ServerAccess{DB: db}).ClearExpiry(server.Identifier, user.ID)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	err = (&services.ServerLimits{DB: db}).ClearLimits(server.Identifier, user.ID)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	if response.HandleError(c, db.Commit().Error, http.StatusInternalServerError) {
		return
	}

	es := services.GetEmailService()
	err = es.SendEmail(user.Email, "removedFromServer", map[string]interface{}{
		"Server": server,
	}, true)
	if err != nil {
		//since we don't want to tell the user it failed, we'll log and move on
		logging.Error.Printf("Error sending email: %s\n", err)
	}

	c.Status(http.StatusNoContent)
}

// @Summary Rename server
// @Description Renames a server
// @Success 204 {object} nil
// @Param id path string true "Server ID"
// @Param name path string true "New server name"
// @Router /api/servers/{id}/name/{name} [put]
// @Security OAuth2Application[server.name.edit]
func renameServer(c *gin.Context) {
	//Fugu: the network screen's snapshot must show the change
	defer network.InvalidateInventory()
	server := getServerFromGin(c)
	db := middleware.GetDatabase(c)
	ss := &services.Server{DB: db}

	server.Name = c.Param("name")
	err := ss.Update(server)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	c.Status(http.StatusNoContent)
}

// @Summary Update server data
// @Description Updates a server's set of variables
// @Success 202 {object} nil
// @Param id path string true "Server ID"
// @Param server body map[string]interface{} true "Server variables"
// @Router /api/servers/{id}/data [post]
// @Security OAuth2Application[server.data.edit]
func editServerData(c *gin.Context) {
	proxyServerRequest(c)
}

// @Summary Update server data with admin level rights
// @Description Updates a server's set of variables
// @Success 202 {object} nil
// @Param id path string true "Server ID"
// @Param server body map[string]interface{} true "Server variables"
// @Router /api/servers/{id}/data [put]
// @Security OAuth2Application[server.data.edit.admin]
func editServerDataAdmin(c *gin.Context) {
	server := getServerFromGin(c)

	//clone request body, so we can re-set it for the proxy call
	useHere := &bytes.Buffer{}
	useThere := &bytes.Buffer{}

	multi := io.MultiWriter(useHere, useThere)
	_, err := io.Copy(multi, c.Request.Body)
	if err != nil && response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	_ = c.Request.Body.Close()
	c.Request.Body = io.NopCloser(useThere)

	var postBody map[string]interface{}
	err = json.NewDecoder(useHere).Decode(&postBody)
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	dirty := false
	port, exist := postBody["port"]
	if exist {
		portVal, err := cast.ToUint16E(port)
		if response.HandleError(c, err, http.StatusBadRequest) {
			return
		}
		server.Port = portVal
		dirty = true
	}

	ip, exist := postBody["ip"]
	if exist {
		if response.HandleError(c, err, http.StatusBadRequest) {
			return
		}
		server.IP = cast.ToString(ip)
		dirty = true
	}

	if dirty {
		db := middleware.GetDatabase(c)
		ss := &services.Server{DB: db}
		err = ss.Update(server)
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}
	}

	proxyServerRequest(c)
}

// @Summary Gets servers backups
// @Description Gets all backups made on this server
// @Success 200 {object} models.Backup
// @Param id path string true "Server ID"
// @Router /api/servers/{id}/backup [get]
// @Security OAuth2Application[server.backup.view]
func getBackups(c *gin.Context) {
	server := getServerFromGin(c)
	db := middleware.GetDatabase(c)
	bs := &services.Backup{DB: db}

	records, err := bs.GetAllForServer(server.Identifier)

	if response.HandleError(c, err, http.StatusInternalServerError) {
	} else {
		c.JSON(http.StatusOK, records)
	}
}

// @Summary Gets a specific backup on a server
// @Description Gets a specific backup made on this server
// @Success 200 {object} models.Backup
// @Param id path string true "Server ID"
// @Param backupId path string true "BackupId"
// @Router /api/servers/{id}/backup/{backupId} [get]
// @Security OAuth2Application[server.backup.view]
func getBackup(c *gin.Context) {
	server := getServerFromGin(c)
	db := middleware.GetDatabase(c)
	bs := &services.Backup{DB: db}
	backupId, err := cast.ToUintE(c.Param("backupId"))
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	records, err := bs.Get(server.Identifier, backupId)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	c.JSON(http.StatusOK, records)
}

// @Summary Create backup
// @Description Creates a full backup of the server
// @Success 204 {object} nil
// @Param id path string true "Server ID"
// @Query name query string true "name of the backup"
// @Router /api/servers/{id}/backup/create [post]
// @Security OAuth2Application[server.backup.create]
func createBackup(c *gin.Context) {
	server := getServerFromGin(c)
	db := middleware.GetDatabase(c)
	ns := &services.Node{DB: db}
	bs := &services.Backup{DB: db}
	name := c.Query("name")
	node := &server.Node

	if name == "" {
		response.HandleError(c, pufferpanel.ErrFieldRequired("name"), http.StatusBadRequest)
		return
	}

	if max := config.MaxBackupsPerServer.Value(); max > 0 {
		count, err := bs.CountForServer(server.Identifier)
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}
		if count >= int64(max) {
			response.HandleError(c, pufferpanel.ErrBackupLimitReached(max), http.StatusBadRequest)
			return
		}
	}

	//Fugu: the caller's own backup limits on this server
	if !checkBackupLimits(c, db, server) {
		return
	}

	resolvedPath := "/daemon/server/" + url.PathEscape(server.Identifier) + "/backup/create"
	if c.Request.URL.RawQuery != "" {
		resolvedPath += "?" + c.Request.URL.RawQuery
	}

	callResponse, err := ns.CallNode(node, c.Request.Method, resolvedPath, c.Request.Body, c.Request.Header)
	defer utils.CloseResponse(callResponse)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	if callResponse.StatusCode == http.StatusBadRequest { //If its a local node, the err will not be set, have to check the status code
		newHeaders := cleanHttpReturnErrors(callResponse.Header)

		c.DataFromReader(callResponse.StatusCode, callResponse.ContentLength, callResponse.Header.Get("Content-Type"), callResponse.Body, newHeaders)
		c.Abort()
		return
	}

	responseData := &pufferpanel.ServerBackupResponse{}
	err = json.NewDecoder(callResponse.Body).Decode(responseData)
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	backup := &models.Backup{Name: name, FileName: responseData.BackupFileName, ServerID: server.Identifier}
	err = bs.Create(backup)
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	recordBackupOwner(c, db, backup)

	c.Status(http.StatusNoContent)
}

// @Summary Delete backup
// @Description Removes the backup and its associated file
// @Success 204 {object} nil
// @Param id path string true "Server ID"
// @Param backupId path string true "Backup ID"
// @Router /api/servers/{id}/backup/delete/{backupId} [delete]
// @Security OAuth2Application[server.backup.delete]
func deleteBackup(c *gin.Context) {
	server := getServerFromGin(c)
	db := middleware.GetDatabase(c)
	ns := &services.Node{DB: db}
	bs := &services.Backup{DB: db}
	node := &server.Node

	backupId, err := cast.ToUintE(c.Param("backupId"))
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	backup, err := bs.Get(server.Identifier, backupId)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	if backup == nil {
		c.Status(http.StatusNotFound)
		return
	}

	resolvedPath := "/daemon/server/" + url.PathEscape(server.Identifier) + "/backup?fileName=" + url.QueryEscape(backup.FileName)

	callResponse, err := ns.CallNode(node, "DELETE", resolvedPath, nil, nil)
	defer utils.CloseResponse(callResponse)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	if callResponse.StatusCode == http.StatusBadRequest { //If its a local node, the err will not be set, have to check the status code
		newHeaders := cleanHttpReturnErrors(callResponse.Header)

		c.DataFromReader(callResponse.StatusCode, callResponse.ContentLength, callResponse.Header.Get("Content-Type"), callResponse.Body, newHeaders)
		c.Abort()
		return
	}

	err = bs.Delete(backupId)
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	// Fugu: scheduled backup jobs no longer have this archive on the node
	if err = (&services.BackupJobs{DB: db}).ForgetLocalBackup(backupId); err != nil {
		logging.Error.Printf("unlinking backup jobs from backup %d: %s", backupId, err)
	}

	c.Status(http.StatusNoContent)
}

// @Summary Restore backup
// @Description Removes all exisiting files and restores the server to the state of the backup
// @Success 204 {object} nil
// @Param id path string true "Server ID"
// @Param backupId path string true "Backup ID"
// @Router /api/servers/{id}/backup/restore/{backupId} [post]
// @Security OAuth2Application[server.backup.restore]
func restoreBackup(c *gin.Context) {
	server := getServerFromGin(c)
	db := middleware.GetDatabase(c)
	ns := &services.Node{DB: db}
	bs := &services.Backup{DB: db}
	node := &server.Node

	backupId, err := cast.ToUintE(c.Param("backupId"))
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	backup, err := bs.Get(server.Identifier, backupId)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	if backup == nil {
		c.Status(http.StatusNotFound)
		return
	}

	resolvedPath := "/daemon/server/" + url.PathEscape(server.Identifier) + "/backup/restore?fileName=" + url.QueryEscape(backup.FileName)

	callResponse, err := ns.CallNode(node, "POST", resolvedPath, nil, nil)
	defer utils.CloseResponse(callResponse)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	if callResponse.StatusCode == http.StatusBadRequest { //If its a local node, the err will not be set, have to check the status code
		newHeaders := cleanHttpReturnErrors(callResponse.Header)

		c.DataFromReader(callResponse.StatusCode, callResponse.ContentLength, callResponse.Header.Get("Content-Type"), callResponse.Body, newHeaders)
		c.Abort()
		return
	}

	c.Status(http.StatusNoContent)
}

// @Summary Download backup
// @Description Download a server backup
// @Success 204 {object} nil
// @Param id path string true "Server ID"
// @Param backupId path string true "Backup ID"
// @Router /api/servers/{id}/backup/download/{backupId} [get]
// @Security OAuth2Application[server.backup.restore]
func downloadBackup(c *gin.Context) {
	server := getServerFromGin(c)
	db := middleware.GetDatabase(c)
	ns := &services.Node{DB: db}
	bs := &services.Backup{DB: db}
	node := &server.Node

	backupId, err := cast.ToUintE(c.Param("backupId"))
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	backup, err := bs.Get(server.Identifier, backupId)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	if backup == nil {
		c.Status(http.StatusNotFound)
		return
	}

	resolvedPath := "/daemon/server/" + url.PathEscape(server.Identifier) + "/backup/download?fileName=" + url.QueryEscape(backup.FileName)

	callResponse, err := ns.CallNode(node, "GET", resolvedPath, nil, nil)
	defer utils.CloseResponse(callResponse)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	newHeaders := cleanHttpReturnErrors(callResponse.Header)

	c.DataFromReader(callResponse.StatusCode, callResponse.ContentLength, callResponse.Header.Get("Content-Type"), callResponse.Body, newHeaders)
}

func getFromData(variables map[string]pufferpanel.Variable, key string) (result interface{}, exists bool) {
	for k, v := range variables {
		if k == key {
			return v.Value, true
		}
	}
	return nil, false
}

func getFromDataOrDefault(variables map[string]pufferpanel.Variable, key string, val interface{}) (interface{}, error) {
	res, exists := getFromData(variables, key)

	if exists {
		return utils.Convert(res, val)
	}

	return val, nil
}

func proxyDaemonPath(reqURL *url.URL, serverId string) (string, error) {
	if reqURL == nil || serverId == "" || strings.ContainsAny(serverId, "/\\\x00") || serverId == "." || serverId == ".." {
		return "", pufferpanel.ErrInvalidField("path")
	}
	prefix := "/api/servers/" + serverId
	reqPath := reqURL.Path
	if reqPath != prefix && !strings.HasPrefix(reqPath, prefix+"/") {
		return "", pufferpanel.ErrInvalidField("path")
	}
	suffix := strings.TrimPrefix(reqPath, prefix)
	if strings.ContainsAny(suffix, "\\\x00") {
		return "", pufferpanel.ErrInvalidField("path")
	}
	for _, seg := range strings.Split(suffix, "/") {
		if seg == ".." {
			return "", pufferpanel.ErrInvalidField("path")
		}
	}
	daemonPrefix := "/daemon/server/" + serverId
	daemonPath := daemonPrefix + suffix
	cleaned := path.Clean(daemonPath)
	if cleaned != daemonPrefix && !strings.HasPrefix(cleaned, daemonPrefix+"/") {
		return "", pufferpanel.ErrInvalidField("path")
	}
	// Preserve path escaping so literal '?' or '#' in filenames cannot inject query parameters or fragments.
	escaped := (&url.URL{Path: daemonPath}).EscapedPath()
	if reqURL.RawQuery != "" {
		escaped += "?" + reqURL.RawQuery
	}
	return escaped, nil
}

func proxyServerRequest(c *gin.Context) {
	db := middleware.GetDatabase(c)
	ns := &services.Node{DB: db}

	user := c.MustGet("user").(*models.User)
	server := c.MustGet("server").(*models.Server)
	node := &server.Node

	resolvedPath, err := proxyDaemonPath(c.Request.URL, server.Identifier)
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	ts, err := services.NewTokenService()
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	token, err := ts.GenerateRequest()
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	//switch to our token for auth
	c.Request.Header.Set("Authorization", "Bearer "+token)

	if websocket.IsWebSocketUpgrade(c.Request) {
		//for websocket, nuke the query params to avoid trying to escalate
		resolvedPath = strings.SplitN(resolvedPath, "?", 2)[0]
		if !strings.HasPrefix(resolvedPath, "/") {
			resolvedPath = "/" + resolvedPath
		}

		permService := &services.Permission{DB: db}
		perms, err := permService.GetForUserAndServer(user.ID, server.Identifier)
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}

		allScopes := perms.Scopes

		perms, err = permService.GetForUserAndServer(user.ID, "")
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}

		allScopes = append(allScopes, perms.Scopes...)

		//add the params we can grant for this request
		var params []string
		if scopes.ContainsScope(allScopes, scopes.ScopeServerConsole) {
			params = append(params, "console")
		}
		if scopes.ContainsScope(allScopes, scopes.ScopeServerStatus) {
			params = append(params, "status")
		}
		if scopes.ContainsScope(allScopes, scopes.ScopeServerStats) {
			params = append(params, "stats")
		}
		resolvedPath = resolvedPath + "?" + strings.Join(params, "&")

		proxySocketRequest(c, resolvedPath, ns, node)
	} else {
		proxyHttpRequest(c, resolvedPath, ns, node)
	}

	c.Abort()
}

func proxyHttpRequest(c *gin.Context, path string, ns *services.Node, node *models.Node) {
	if node.IsLocal() {
		var err error
		c.Request.URL, err = url.Parse("http://localhost:8080" + path)
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}

		pufferpanel.Engine.Handler().ServeHTTP(c.Writer, c.Request)
	} else {
		callResponse, err := ns.CallNode(node, c.Request.Method, path, c.Request.Body, c.Request.Header)
		defer utils.CloseResponse(callResponse)

		if (callResponse == nil || callResponse.StatusCode == 0) && response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}

		newHeaders := cleanHttpReturnErrors(callResponse.Header)

		c.DataFromReader(callResponse.StatusCode, callResponse.ContentLength, callResponse.Header.Get("Content-Type"), callResponse.Body, newHeaders)
	}
}

func cleanHttpReturnErrors(currentHeaders http.Header) map[string]string {
	//Even though apache isn't going to be in place, we can't set certain headers
	newHeaders := make(map[string]string)
	for k, v := range currentHeaders {
		switch k {
		case "Transfer-Encoding":
		case "Content-Type":
		case "Content-Length":
			continue
		default:
			newHeaders[k] = strings.Join(v, ", ")
		}
	}
	return newHeaders
}

func proxySocketRequest(c *gin.Context, path string, ns *services.Node, node *models.Node) {
	if node.IsLocal() {
		//have gin handle the request again, but send it to daemon instead
		//c.Request.URL.Path = path
		addr, err := url.Parse(path)
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return
		}
		c.Request.URL = addr
		pufferpanel.Engine.HandleContext(c)
	} else {
		err := ns.OpenSocket(node, path, c.Writer, c.Request)
		response.HandleError(c, err, http.StatusInternalServerError)
	}
	c.Abort()
}

func getServerFromGin(c *gin.Context) *models.Server {
	return c.MustGet("server").(*models.Server)
}

func stripQuery(c *gin.Context) {
	c.Params = make(gin.Params, 0)
	c.Request.URL.RawQuery = ""
}

// serverTypeAllowed reports whether a server of the given type may be created under
// panel.servers.allowedTypes. An empty list allows every type.
func serverTypeAllowed(serverType string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, v := range allowed {
		if v == serverType {
			return true
		}
	}
	return false
}

// archiveFiles records which files went into an archive (the request body is a JSON list of paths).
func archiveFiles(body []byte, e *audit.Entry) {
	var files []string
	if json.Unmarshal(body, &files) == nil && len(files) > 0 {
		if len(files) > 50 {
			e.Details["count"] = len(files)
			files = files[:50]
		}
		e.Details["files"] = files
	}
}
