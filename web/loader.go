package web

import (
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/pufferpanel/pufferpanel/v3/client/frontend/dist"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/files"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/web/api"
	"github.com/pufferpanel/pufferpanel/v3/web/auth"
	"github.com/pufferpanel/pufferpanel/v3/web/daemon"
	"github.com/pufferpanel/pufferpanel/v3/web/oauth2"
	_ "github.com/pufferpanel/pufferpanel/v3/web/swagger"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
	_ "github.com/swaggo/swag"
)

var noHtmlRedirectOn404 = []string{"/api/", "/oauth2/", "/daemon/"}
var clientFiles fs.ReadFileFS

// RegisterRoutes Registers all routes
// @title Fugu API
// @version 3.0
// @description Fugu API interface for both the panel and daemon (compatible with the PufferPanel v3 API).
// @contact.name Fugu
// @contact.url https://github.com/TheBeaconCrafter/fugu
// @license.name Apache 2.0
// @license.url http://www.apache.org/licenses/LICENSE-2.0.html
// @Accept json
// @Produce json
// @description.markdown
// @securitydefinitions.oauth2.application OAuth2Application
// @tokenUrl /oauth2/token
// @scope.none No scope needed
// @scope.admin Administrator, full rights to all actions
// @scope.login Allows logging into the panel
// @scope.oauth2.auth Scope to validate another OAuth2 credential
// @scope.nodes.view Allows viewing nodes
// @scope.nodes.create Allows creating nodes
// @scope.nodes.delete Allows for deleting nodes
// @scope.nodes.edit Allows editing of node connection information
// @scope.nodes.deploy Allows getting the config of a node for deployment
// @scope.self.edit Allows editing of personal account
// @scope.self.clients Allows creating OAuth2 clients under the account
// @scope.server.admin Admin access to a server (full permissions)
// @scope.server.view Allows viewing a server
// @scope.server.create Allows creating servers
// @scope.server.delete Allows deleting servers
// @scope.server.definition.edit Allows editing a server's definition
// @scope.server.data.edit Allows editing the values of variables
// @scope.server.flags.edit Allows changing flags on the server
// @scope.server.name.edit Allows editing of a server name
// @scope.server.identity.edit Allows editing of a server slug, banner and icon
// @scope.server.definition.view Allows viewing a server's definition
// @scope.server.data.view Allows viewing a server's variables
// @scope.server.flags.view Allows viewing a server's flags
// @scope.server.clients.view Allows viewing OAuth2 clients associated to a server
// @scope.server.clients.edit Allows editing OAuth2 clients associated to a server
// @scope.server.clients.create Allows adding a new OAuth2 client to a server
// @scope.server.clients.delete Allows deleting OAuth2 clients associated to a server
// @scope.server.users.view Allows viewing users associated to a server
// @scope.server.users.edit Allows editing user permissions to a server
// @scope.server.users.create Allows adding a new user to a server
// @scope.server.users.delete Allows removing users from to a server
// @scope.server.tasks.view Allows viewing tasks associated to a server
// @scope.server.tasks.edit Allows editing tasks associated to a server
// @scope.server.tasks.add Allows adding a new tasks to a server
// @scope.server.tasks.delete Allows deleting tasks from to a server
// @scope.server.tasks.run Allows for running tasks on a server
// @scope.server.reload Allows reloading of a server's definition from disk
// @scope.server.start Allow starting a server
// @scope.server.stop Allows stopping a server
// @scope.server.kill Allows killing a server
// @scope.server.install Allows using the "Install" button for a server
// @scope.server.files.view Allows viewing and downloading files for a server through the File Manager
// @scope.server.files.edit Allows editing files for a server through the File Manager
// @scope.server.sftp Allows connection to a server over SFTP
// @scope.server.console Allows viewing the console of a server
// @scope.server.console.send Allows sending commands to a server's console
// @scope.server.stats Allows getting stats of a server like CPU and memory usage
// @scope.server.status Allows getting the status of a server
// @scope.server.backup.schedule Allows editing the backup schedule and retention of a server (Fugu)
// @scope.server.software.view Allows viewing a server's software, plugins and their updates (Fugu)
// @scope.server.software.edit Allows updating a server's software and installing, updating and removing its plugins (Fugu)
// @scope.settings.edit Allows for editing of panel settings
// @scope.beaconlabs.view Allows viewing BeaconLabs plugin data, config files and logs
// @scope.beaconlabs.ips.view Allows viewing IP addresses stored by the BeaconLabs plugin
// @scope.beaconlabs.manage Allows running BeaconLabs plugin actions and editing its config files
// @scope.beaconlabs.settings Allows configuring the BeaconLabs integration
// @scope.templates.view Allows viewing templates
// @scope.templates.local.edit Allows editing of templates in the local repo
// @scope.templates.repo.create Allows adding a new template repo
// @scope.templates.repo.delete Allows deleting of a template repo
// @scope.users.info.search Allows for searching for users
// @scope.users.info.view Allows for viewing a user's info
// @scope.users.info.edit Allows for editing a user's info
// @scope.users.perms.view Allows for viewing a user's global permissions
// @scope.users.perms.edit Allows for editing a user's global permissions
// @scope.automations.view Allows viewing automations and their runs
// @scope.automations.edit Allows creating, editing and deleting automations
// @scope.automations.run Allows running automations manually and cancelling runs
// @scope.users.status.edit Allows suspending, locking and reactivating users
// @scope.users.security.edit Allows forcing password resets, resetting 2FA and sending invite and password reset emails
// @scope.users.sessions.view Allows viewing other users' sessions and OAuth2 clients
// @scope.users.sessions.edit Allows revoking other users' sessions and OAuth2 clients
// @scope.users.roles.view Allows viewing permission roles
// @scope.users.roles.edit Allows creating, editing and deleting permission roles
// @scope.audit.view Allows reading the audit log
// @scope.backups.targets.view Allows viewing backup targets (Fugu, admin)
// @scope.backups.targets.edit Allows creating, editing and deleting backup targets (Fugu, admin)
// @scope.backups.panel Allows managing, running and downloading panel backups and viewing all backup jobs (Fugu, admin)
// @scope.status.view Allows viewing the installation status page: every node and server with usage and players (Fugu, admin)
// @scope.network.view Allows viewing the Minecraft network screen, its inventory, plans and jobs
// @scope.network.edit Allows editing network groups, blueprints, config sets and access, and running network jobs
// @scope.network.servers.create Allows spinning up and tearing down network servers
// @scope.backups.restic Allows managing restic backup profiles and runs
func RegisterRoutes(e *gin.Engine) {
	e.Use(func(c *gin.Context) {
		middleware.Recover(c)
	})

	e.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler, ginSwagger.DefaultModelsExpandDepth(0), ginSwagger.DeepLinking(false)))

	if config.DaemonEnabled.Value() {
		daemon.RegisterDaemonRoutes(e.Group("/daemon"))
	}

	if config.PanelEnabled.Value() {
		api.RegisterRoutes(e.Group("/api"))
		e.GET("/manifest.json", webManifest)
		oauth2.RegisterRoutes(e.Group("/oauth2"))
		auth.RegisterRoutes(e.Group("/auth"))

		clientFiles = dist.ClientFiles
		if config.WebRoot.Value() != "" {
			clientFiles = files.NewMergedFS(os.DirFS(config.WebRoot.Value()), clientFiles)
		}

		//static files, see static.go for how these are cached and compressed
		for _, v := range []struct {
			folder      string
			contentType string
		}{
			{folder: "css", contentType: "text/css"},
			{folder: "fonts"},
			{folder: "img"},
			{folder: "js", contentType: "application/javascript"},
			{folder: "wasm", contentType: "application/wasm"},
			{folder: "theme", contentType: "application/x-tar"},
		} {
			f, err := fs.Sub(clientFiles, v.folder)
			if err != nil {
				panic(err)
			}
			newStaticHandler(f, v.contentType).register(e.Group("/" + v.folder))
		}
		e.StaticFileFS("/favicon.png", "favicon.png", http.FS(clientFiles))
		e.StaticFileFS("/favicon.ico", "favicon.ico", http.FS(clientFiles))
		// Fugu: main.js registers /sw.js, which upstream answers with index.html (a script MIME error in every
		// browser console); serve the real file, never cached so an update reaches the browser
		e.GET("/sw.js", serveServiceWorker)
		e.HEAD("/sw.js", serveServiceWorker)
		e.NoRoute(handle404)
	}
}

func serveServiceWorker(c *gin.Context) {
	file, err := fs.ReadFile(clientFiles, "sw.js")
	if err != nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	c.Header("Cache-Control", "no-cache")
	c.Data(http.StatusOK, "application/javascript", file)
}

func handle404(c *gin.Context) {
	for _, v := range noHtmlRedirectOn404 {
		if strings.HasPrefix(c.Request.URL.Path, v) {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
	}

	if c.Request.Method == http.MethodConnect {
		c.AbortWithStatus(http.StatusMethodNotAllowed)
		return
	}

	c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
	c.Header("Pragma", "no-cache")
	c.Header("Expires", "0")
	file, err := clientFiles.ReadFile("index.html")
	if err != nil {
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	c.Data(http.StatusOK, binding.MIMEHTML, file)
}

func webManifest(c *gin.Context) {
	iconSizes := []int{72, 96, 128, 144, 152, 192, 384, 512}
	icons := make([]map[string]interface{}, len(iconSizes))

	for i, s := range iconSizes {
		icons[i] = map[string]interface{}{
			"src":   fmt.Sprintf("img/appicons/%d.png", s),
			"sizes": fmt.Sprintf("%dx%d", s, s),
			"type":  "image/png",
		}
	}

	c.JSON(http.StatusOK, map[string]interface{}{
		"name":             config.CompanyName.Value(),
		"short_name":       config.CompanyName.Value(),
		"background_color": "#fff",
		"display":          "standalone",
		"scope":            "/",
		"start_url":        "/servers",
		"icons":            icons,
	})
}
