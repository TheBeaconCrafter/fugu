package tests

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/files"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/sftp"
	"github.com/pufferpanel/pufferpanel/v3/web"
)

func TestMain(m *testing.M) {
	_ = os.RemoveAll("test-dir")
	err := os.Mkdir("test-dir", 0755)
	os.Chdir("test-dir")

	var exitCode = 1

	_ = config.DatabaseDialect.Set("sqlite3", false)
	_ = config.DatabaseUrl.Set("file:testing.db", false)
	_ = config.DaemonEnabled.Set(true, false)
	_ = config.PanelEnabled.Set(true, false)
	//_ = config.DatabaseLoggingEnabled.Set(false, false)

	_ = os.Remove("testing.db")
	_ = os.Remove("testing.db-wal")
	_ = os.Remove("testing.db-shm")
	_ = os.RemoveAll("cache")
	_ = os.RemoveAll("servers")
	_ = os.RemoveAll("binaries")
	_ = os.RemoveAll("backups")

	_ = os.Mkdir("servers", 0755)
	_ = os.Mkdir("cache", 0755)
	_ = os.Mkdir("binaries", 0755)
	_ = os.Mkdir("backups", 0755)

	//the same as cmd/run.go: the absolute binaries folder is appended as a new PATH entry, so a JDK that one
	//install downloaded is found by the next one (and by the servers, which run in their own directory)
	binariesPath, _ := filepath.Abs(config.BinariesFolder.Value())
	_ = os.Setenv("PATH", fmt.Sprintf("%s%c%s", os.Getenv("PATH"), os.PathListSeparator, binariesPath))

	err = files.InitSharedFileSystems()
	if err != nil {
		panic(err)
	}

	//open db connection
	db, err := database.GetConnection()
	if err != nil {
		panic(err)
	}

	err = database.Upgrade(db, false)
	if err != nil {
		panic(err)
	}

	err = prepareUsers(db)
	if err == nil {
		router := gin.New()
		router.Use(gin.Recovery())
		//router.Use(gin.Logger())
		gin.SetMode(gin.ReleaseMode)
		web.RegisterRoutes(router)

		models.LocalNode.PublicHost = "127.0.0.1"
		models.LocalNode.PrivateHost = "127.0.0.1"
		models.LocalNode.PrivatePort = uint16(rand.Intn(50000) + 10000)

		models.LocalNode.SFTPPort = uint16(rand.Intn(50000) + 10000)
		RemoteNode.SFTPPort = models.LocalNode.SFTPPort
		_ = config.SftpHost.Set(fmt.Sprintf("%s:%d", models.LocalNode.PrivateHost, models.LocalNode.SFTPPort), false)
		_ = config.AuthUrl.Set(fmt.Sprintf("http://%s:%d/oauth2/token", models.LocalNode.PrivateHost, models.LocalNode.PrivatePort), false)

		webService := &http.Server{Handler: router, Addr: fmt.Sprintf("%s:%d", models.LocalNode.PrivateHost, models.LocalNode.PrivatePort)}
		pufferpanel.Engine = router

		go func() {
			if err := webService.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				fmt.Printf("Error starting web services: %s", err.Error())
				os.Exit(1)
			}
		}()

		go func() {
			sftp.Run()
		}()

		//wait for the services to start (sftp creates its host key first)
		if !waitForListener(webService.Addr, 30*time.Second) {
			fmt.Printf("Web server did not start listening on %s\n", webService.Addr)
		} else if !waitForListener(config.SftpHost.Value(), 30*time.Second) {
			fmt.Printf("SFTP server did not start listening on %s\n", config.SftpHost.Value())
		} else {
			exitCode = m.Run()
		}
		database.Close()
	} else {
		fmt.Printf("Error preparing users: %s", err.Error())
	}

	_ = os.Remove("testing.db")
	_ = os.Remove("sftp.key")
	_ = os.RemoveAll("cache")
	_ = os.RemoveAll("servers")
	_ = os.RemoveAll("binaries")
	_ = os.RemoveAll("backups")

	os.Exit(exitCode)
}

func CallAPI(method, url string, body interface{}, token string) *httptest.ResponseRecorder {
	requestBody, _ := json.Marshal(body)
	return CallAPIRaw(method, url, requestBody, token)
}

func CallAPIRaw(method, url string, body []byte, token string) *httptest.ResponseRecorder {
	request, _ := http.NewRequest(method, url, bytes.NewBuffer(body))
	if token != "" {
		request.Header.Add("Authorization", "Bearer "+token)
	}
	writer := httptest.NewRecorder()
	pufferpanel.Engine.ServeHTTP(writer, request)
	return writer
}
