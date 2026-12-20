package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/securecookie"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/audit"
	"github.com/pufferpanel/pufferpanel/v3/automations"
	"github.com/pufferpanel/pufferpanel/v3/backup/jobs"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/files"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	resticpanel "github.com/pufferpanel/pufferpanel/v3/restic/panel"
	"github.com/pufferpanel/pufferpanel/v3/servermove"
	"github.com/pufferpanel/pufferpanel/v3/servers"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/pufferpanel/pufferpanel/v3/sftp"
	"github.com/pufferpanel/pufferpanel/v3/utils"
	"github.com/pufferpanel/pufferpanel/v3/web"
	webdaemon "github.com/pufferpanel/pufferpanel/v3/web/daemon"
	"github.com/spf13/cobra"
	"gorm.io/gorm"
)

var runCmd = &cobra.Command{
	Use:    "run",
	Short:  "Runs the panel",
	Run:    executeRun,
	Hidden: true,
}

var webService *http.Server

func executeRun(cmd *cobra.Command, args []string) {
	term, _ := internalRun()
	<-term
	closePanel()
}

func internalRun() (terminate chan bool, success bool) {
	logging.Initialize(true)
	signal.Ignore(syscall.SIGPIPE, syscall.SIGHUP)

	terminate = make(chan bool, 2)

	go func() {
		quit := make(chan os.Signal, 1)
		// kill (no param) default send syscall.SIGTERM
		// kill -2 is syscall.SIGINT
		// kill -9 is syscall.SIGKILL but can"t be catch, so don't need add it
		signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
		<-quit
		logging.Info.Println("Shutting down...")
		terminate <- true
	}()

	router := gin.New()
	router.Use(gin.Recovery())
	router.Use(gin.LoggerWithWriter(logging.Info.Writer()))

	//do not trust proxies by default
	router.SetTrustedProxies(nil)
	if proxies := config.SecurityTrustedProxies.Value(); proxies != nil {
		err := router.SetTrustedProxies(proxies)
		if err != nil {
			logging.Error.Printf("Failed to add trusted proxies: %s", err.Error())
		}
	}
	if header := config.SecurityTrustedProxyHeader.Value(); header != "" {
		router.TrustedPlatform = header
	}

	gin.DefaultWriter = logging.Info.Writer()
	gin.DefaultErrorWriter = logging.Error.Writer()
	pufferpanel.Engine = router

	if config.PanelEnabled.Value() {
		panel()

		db, err := database.GetConnection()
		if err != nil {
			logging.Error.Printf("error connecting to database: %s", err.Error())
			terminate <- true
			return
		}

		err = database.Upgrade(db, false)
		if err != nil {
			logging.Error.Printf("error upgrading database: %s", err.Error())
			terminate <- true
			return
		}

		if config.SessionKey.Value() == "" {
			k := securecookie.GenerateRandomKey(32)
			if err := config.SessionKey.Set(hex.EncodeToString(k), true); err != nil {
				logging.Error.Printf("error saving session key: %s", err.Error())
				terminate <- true
				return
			}
		}

		result, err := hex.DecodeString(config.SessionKey.Value())
		if err != nil {
			logging.Error.Printf("error decoding session key: %s", err.Error())
			terminate <- true
			return
		}

		sameSite := config.PanelWebCookiesSameSite.Value()
		var sameSiteId http.SameSite

		switch sameSite {
		case "Strict":
			sameSiteId = http.SameSiteStrictMode
		case "None":
			sameSiteId = http.SameSiteNoneMode
		case "Lax":
			sameSiteId = http.SameSiteLaxMode
		default:
			sameSiteId = http.SameSiteStrictMode
		}

		sessionStore := cookie.NewStore(result)
		sessionStore.Options(sessions.Options{
			Path:     config.PanelWebCookiesPath.Value(),
			Domain:   config.PanelWebCookiesDomain.Value(),
			MaxAge:   config.PanelWebCookiesAge.Value(),
			Secure:   config.PanelWebCookiesSecure.Value(),
			HttpOnly: config.PanelWebCookiesHttpOnly.Value(),
			SameSite: sameSiteId,
		})
		router.Use(sessions.Sessions("session", sessionStore))

		//prunes the audit log, expired sessions and spent reset/invite tokens; stops with the process
		services.StartMaintenance(context.Background(), db)
		//ends access to servers shared for a limited time (docs/features/server-access.md)
		services.StartAccessExpiry(context.Background(), db, accessExpired)

		if config.DaemonEnabled.Value() {
			services.SyncNodeToConfig()
		}
		services.SyncLocalNodeNickname()

		startBackupRunner(db)
		startNetwork(db)
	}

	if config.DaemonEnabled.Value() {
		err := daemon()
		if err != nil {
			logging.Error.Printf("error starting daemon server: %s", err.Error())
			terminate <- true
			return
		}
	}

	web.RegisterRoutes(router)

	webService = &http.Server{
		// Fugu: gzip for panel API responses (web/compress.go)
		Handler: web.CompressResponses(router),
		Addr:    config.WebHost.Value(),
	}

	go func() {
		logging.Info.Printf("Listening for HTTP requests on %s", webService.Addr)

		if err := webService.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			logging.Error.Printf("error listening for http requests: %s", err.Error())
			terminate <- true
		}
	}()

	if config.PanelEnabled.Value() {
		startAutomations()
		startMoves()
	}

	success = true
	return
}

func closePanel() {
	//shut down everything
	//all of these can be closed regardless of what type of install this is, as they all check if they are even being
	//used
	logging.Debug.Printf("stopping http server")
	if webService != nil {
		webService.Close()
	}

	if e := automations.Default(); e != nil {
		logging.Debug.Printf("stopping automations")
		e.Stop()
		automations.SetDefault(nil)
	}

	logging.Debug.Printf("stopping sftp server")
	sftp.Stop()

	logging.Debug.Printf("stopping servers")
	servers.ShutdownService()
	for _, p := range servers.GetAll() {
		_ = p.Stop()
		err := p.RunningEnvironment.WaitForMainProcessFor(time.Minute) //wait 60 seconds
		if err != nil {
			logging.Error.Printf("error stopping server: %s", err.Error())
		}
	}

	logging.Debug.Printf("stopping server moves")
	servermove.StopDefault()

	logging.Debug.Printf("stopping backup jobs")
	jobs.StopDefault()

	logging.Debug.Printf("stopping network jobs")
	network.StopDefaultTicker()
	network.StopDefault()

	logging.Debug.Printf("stopping restic runs")
	resticpanel.StopDefault()
	webdaemon.StopRestic()

	logging.Debug.Printf("stopping database connections")
	database.Close()
}

// startAutomations starts the Fugu automation engine (panel.automations.enable, on by default).
func startAutomations() {
	if !config.AutomationsEnabled.Value() {
		logging.Info.Printf("automations are disabled")
		return
	}
	db, err := database.GetConnection()
	if err != nil {
		logging.Error.Printf("automations: error connecting to database: %s", err.Error())
		return
	}
	e := automations.NewEngine(automations.DefaultOptions(db))
	if err = e.Start(); err != nil {
		logging.Error.Printf("automations: error starting: %s", err.Error())
		e.Stop()
		return
	}
	automations.SetDefault(e)
}

// startNetwork prepares the Minecraft network screen's job runner (docs/features/network.md). Jobs left running
// by a previous process are marked interrupted, whether or not the screen is enabled.
func startNetwork(db *gorm.DB) {
	runner := network.Default(db)
	if err := runner.MarkInterrupted(); err != nil {
		logging.Error.Printf("network: error marking interrupted jobs: %s", err.Error())
	}
	// restic schedule; runs left running by the last process are followed again
	resticpanel.Default(db).StartScheduler()
	// tears temporary servers down; idle while the screen is disabled
	network.StartDefaultTicker(runner, config.NetworkEnabled.Value)
	// detect the servers right away, so the first visit of the network screen is quick, and once more when
	// remote nodes had time to come up (WarmInventory skips a fresh build)
	if config.NetworkEnabled.Value() {
		network.WarmInventory(runner.Env)
	}
	time.AfterFunc(network.InventoryFresh+time.Second, func() {
		if config.NetworkEnabled.Value() {
			network.WarmInventory(runner.Env)
		}
	})
}

// accessExpired records the end of time-limited server access in the audit log and tells the user.
func accessExpired(e services.ExpiredAccess) {
	audit.RecordSystem(audit.Entry{
		Action:     "server.user.expire",
		TargetType: audit.TargetServer,
		TargetId:   e.ServerID,
		TargetName: e.ServerName,
		Details:    map[string]interface{}{"email": e.Email},
	})
	if e.Email == "" {
		return
	}
	err := services.GetEmailService().SendEmail(e.Email, "removedFromServer", map[string]interface{}{
		"Server": &models.Server{Identifier: e.ServerID, Name: e.ServerName},
	}, true)
	if err != nil {
		logging.Error.Printf("Error sending email: %s", err)
	}
}

// startMoves starts the runner that moves servers between nodes (docs/features/server-move.md). It runs after the
// web server and the local daemon are up: moves a previous process left running are undone through them.
func startMoves() {
	db, err := database.GetConnection()
	if err != nil {
		logging.Error.Printf("server moves: error connecting to database: %s", err.Error())
		return
	}
	r := servermove.New(db)
	servermove.SetDefault(r)
	if err = r.Start(); err != nil {
		logging.Error.Printf("server moves: error starting: %s", err.Error())
	}
}

// startBackupRunner starts Fugu's scheduled backups (docs/features/backups.md).
func startBackupRunner(db *gorm.DB) {
	if err := services.EnsureBackupSecretKey(true); err != nil {
		logging.Error.Printf("error saving panel.backups.secretKey: %s", err.Error())
	}
	runner := jobs.New(db)
	jobs.SetDefault(runner)
	if !config.BackupSchedulerEnabled.Value() {
		logging.Info.Printf("backup scheduler disabled (panel.backups.scheduler)")
		return
	}
	if err := runner.Start(); err != nil {
		logging.Error.Printf("error starting backup scheduler: %s", err.Error())
	}
}

func panel() {
	services.LoadEmailService()

	//if we have the web, then let's use our sftp auth instead
	sftp.SetAuthorization(&services.DatabaseSFTPAuthorization{})
}

func daemon() error {
	utils.DetermineKernelSupport()

	sftp.Run()

	var err error

	err = servers.InitContainerMountSource()
	if err != nil {
		return err
	}

	if _, err = os.Stat(config.ServersFolder.Value()); os.IsNotExist(err) {
		logging.Info.Printf("No server directory found, creating")
		err = os.MkdirAll(config.ServersFolder.Value(), 0755)
		if err != nil && !os.IsExist(err) {
			return err
		}
	}

	err = os.MkdirAll(config.BinariesFolder.Value(), 0755)
	if err != nil {
		logging.Error.Printf("Error creating binaries folder: %s", err.Error())
	}

	err = os.MkdirAll(config.CacheFolder.Value(), 0755)
	if err != nil {
		logging.Error.Printf("Error creating cache folder: %s", err.Error())
	}

	//update path to include our binary folder
	newPath := os.Getenv("PATH")
	fullPath, _ := filepath.Abs(config.BinariesFolder.Value())
	if !strings.Contains(newPath, fullPath) {
		_ = os.Setenv("PATH", fmt.Sprintf("%s%c%s", newPath, os.PathListSeparator, fullPath))
	}
	logging.Debug.Printf("Daemon PATH variable: %s", os.Getenv("PATH"))

	err = files.InitSharedFileSystems()
	if err != nil {
		return err
	}

	servers.LoadFromFolder()

	servers.InitService()

	for _, element := range servers.GetAll() {
		element.GetEnvironment().DisplayToConsole(true, "Daemon has been started\n")
		if element.IsAutoStart() {
			logging.Info.Printf("Queued server %s", element.Id())
			element.GetEnvironment().DisplayToConsole(true, "Server has been queued to start\n")
			servers.StartViaService(element)
		}
	}
	return nil
}
