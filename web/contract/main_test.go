package contract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/pufferpanel/pufferpanel/v3/web"
	"github.com/spf13/viper"
	"gorm.io/gorm"
)

// router is the in-process panel router every test talks to.
var router *gin.Engine

// fixture is a seeded user together with its plain-text password and a
// pre-created session token.
type fixture struct {
	User     *models.User
	Password string
	Token    string
}

var (
	// adminUser holds the global "admin" scope.
	adminUser = &fixture{User: &models.User{Username: "contractadmin", Email: "admin@contract.test"}, Password: "contract-admin-pw"}
	// loginOnlyUser may log in, but has no other global scope.
	loginOnlyUser = &fixture{User: &models.User{Username: "contractlogin", Email: "login@contract.test"}, Password: "contract-login-pw"}
	// noScopeUser has no permissions at all, not even "login".
	noScopeUser = &fixture{User: &models.User{Username: "contractnoscope", Email: "noscope@contract.test"}, Password: "contract-noscope-pw"}
	// serverUser may log in and has view/status access to ownedServer only.
	serverUser = &fixture{User: &models.User{Username: "contractserver", Email: "server@contract.test"}, Password: "contract-server-pw"}
	// profileUser may log in and edit their own account (Fugu profile tests).
	profileUser = &fixture{User: &models.User{Username: "contractprofile", Email: "profile@contract.test"}, Password: "contract-profile-pw"}
)

const (
	oauthClientId     = "contract-admin-client"
	oauthClientSecret = "contract-admin-secret"

	// ownedServer is visible to serverUser; otherServer is not.
	ownedServer = "ctrown01"
	otherServer = "ctroth01"

	// totalServers is how many servers are seeded, used by pagination tests.
	totalServers = 5

	templateName = "contract-template"
)

var remoteNode = &models.Node{
	Name:        "contract-remote",
	PublicHost:  "203.0.113.10",
	PrivateHost: "10.0.0.10",
	PublicPort:  8080,
	PrivatePort: 8081,
	SFTPPort:    5657,
	Secret:      "contract-remote-node-secret",
}

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	gin.SetMode(gin.TestMode)

	dir, err := os.MkdirTemp("", "contract-api-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "creating temp dir: %s\n", err)
		return 1
	}
	defer os.RemoveAll(dir)

	// config entries that write files (e.g. settings with save=true) resolve
	// relative to the working directory, so keep everything inside dir.
	if err = os.Chdir(dir); err != nil {
		fmt.Fprintf(os.Stderr, "chdir: %s\n", err)
		return 1
	}

	// settings saved through the API (save=true) are written to this file
	viper.SetConfigFile(filepath.Join(dir, "config.json"))

	_ = config.PanelEnabled.Set(true, false)
	_ = config.DaemonEnabled.Set(false, false)
	_ = config.DatabaseDialect.Set("sqlite3", false)
	_ = config.DatabaseUrl.Set("file:"+filepath.Join(dir, "contract.db"), false)
	_ = config.WebRoot.Set(filepath.Join(dir, "www"), false)

	db, err := database.GetConnection()
	if err != nil {
		fmt.Fprintf(os.Stderr, "opening database: %s\n", err)
		return 1
	}
	defer database.Close()

	if err = database.Upgrade(db, false); err != nil {
		fmt.Fprintf(os.Stderr, "migrating database: %s\n", err)
		return 1
	}

	if err = seed(db); err != nil {
		fmt.Fprintf(os.Stderr, "seeding database: %s\n", err)
		return 1
	}

	router = gin.New()
	web.RegisterRoutes(router)

	return m.Run()
}

func seed(db *gorm.DB) error {
	users := []struct {
		f      *fixture
		scopes []*scopes.Scope
	}{
		{adminUser, []*scopes.Scope{scopes.ScopeAdmin}},
		{loginOnlyUser, []*scopes.Scope{scopes.ScopeLogin}},
		{noScopeUser, nil},
		{serverUser, []*scopes.Scope{scopes.ScopeLogin}},
		{profileUser, []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeSelfEdit}},
	}

	ss := &services.Session{DB: db}
	for _, u := range users {
		if err := u.f.User.SetPassword(u.f.Password); err != nil {
			return err
		}
		if err := db.Create(u.f.User).Error; err != nil {
			return err
		}
		if u.scopes != nil {
			if err := db.Create(&models.Permissions{UserId: &u.f.User.ID, Scopes: u.scopes}).Error; err != nil {
				return err
			}
		}
		token, err := ss.CreateForUser(u.f.User)
		if err != nil {
			return err
		}
		u.f.Token = token
	}

	client := &models.Client{
		ClientId:    oauthClientId,
		Name:        "contract client",
		Description: "OAuth2 client for API contract tests",
		UserId:      adminUser.User.ID,
	}
	if err := client.SetClientSecret(oauthClientSecret); err != nil {
		return err
	}
	if err := db.Create(client).Error; err != nil {
		return err
	}

	if err := db.Create(remoteNode).Error; err != nil {
		return err
	}

	// Servers are inserted directly: creating them through the API would
	// need a running daemon, which is exactly what makes web/tests slow.
	names := map[string]string{
		ownedServer: "contract-a-owned",
		otherServer: "contract-b-other",
	}
	for i := 0; len(names) < totalServers; i++ {
		names[fmt.Sprintf("ctrpad%02d", i)] = fmt.Sprintf("contract-c-pad-%02d", i)
	}
	for id, name := range names {
		server := &models.Server{
			Name:       name,
			Identifier: id,
			IP:         "0.0.0.0",
			Port:       25565,
			Type:       "minecraft-java",
		}
		if err := db.Create(server).Error; err != nil {
			return err
		}
	}

	owned := ownedServer
	if err := db.Create(&models.Permissions{
		UserId:           &serverUser.User.ID,
		ServerIdentifier: &owned,
		Scopes:           []*scopes.Scope{scopes.ScopeServerView, scopes.ScopeServerStatus},
	}).Error; err != nil {
		return err
	}

	tmpl := &models.Template{
		Name: templateName,
		Server: pufferpanel.Server{
			Type:    pufferpanel.Type{Type: "contract"},
			Display: "Contract Template",
			Variables: map[string]pufferpanel.Variable{
				"port": {Value: 25565, Display: "Port", Type: pufferpanel.Type{Type: "integer"}},
			},
			Execution:   pufferpanel.Execution{Command: "echo hi", StopCommand: "stop"},
			Environment: pufferpanel.MetadataType{Type: "host"},
		},
	}
	return db.Create(tmpl).Error
}

// call sends a JSON request (body may be nil) with an optional bearer token.
func call(t *testing.T, method, path string, body interface{}, token string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request body: %s", err)
		}
		reader = bytes.NewReader(data)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return serve(req)
}

// callForm sends an application/x-www-form-urlencoded POST, as OAuth2 clients do.
func callForm(t *testing.T, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return serve(req)
}

// httpRequest builds a bare request for tests that need to tweak headers or cookies.
func httpRequest(method, path string) *http.Request {
	return httptest.NewRequest(method, path, nil)
}

func serve(req *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}
