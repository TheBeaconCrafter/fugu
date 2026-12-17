package audit

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func useTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + filepath.Join(t.TempDir(), "audit.db") + "?_busy_timeout=5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDb, err := db.DB()
	require.NoError(t, err)
	sqlDb.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDb.Close() })
	require.NoError(t, db.AutoMigrate(&models.AuditLog{}, &models.Server{}, &models.Node{}, &models.User{}, &models.Client{},
		&models.Role{}, &models.Automation{}, &models.BackupTarget{}, &models.ResticProfile{}))
	old := connection
	connection = func() (*gorm.DB, error) { return db, nil }
	t.Cleanup(func() { connection = old })
	return db
}

// serve runs one request through a router with the given audit middleware and handler.
func serve(t *testing.T, method, route, path, body string, user *models.User, mw gin.HandlerFunc, h gin.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Handle(method, route, func(c *gin.Context) {
		if user != nil {
			c.Set("user", user)
		}
	}, mw, h)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w
}

// raw saves without the models' validation hooks
func raw(db *gorm.DB) *gorm.DB {
	return db.Session(&gorm.Session{SkipHooks: true})
}

func lastEntry(t *testing.T, db *gorm.DB) *models.AuditLog {
	t.Helper()
	e := &models.AuditLog{}
	require.NoError(t, db.Order("id DESC").First(e).Error)
	return e
}

func TestMiddleware_NamesWhatADeleteRemoved(t *testing.T) {
	db := useTestDB(t)
	require.NoError(t, raw(db).Create(&models.Server{Identifier: "srv1", Name: "Survival"}).Error)
	w := serve(t, "DELETE", "/servers/:serverId", "/servers/srv1", "", nil,
		OnSuccess("server.delete", TargetServer, "serverId"),
		func(c *gin.Context) {
			db.Where("identifier = ?", "srv1").Delete(&models.Server{})
			c.Status(http.StatusNoContent)
		})
	require.Equal(t, http.StatusNoContent, w.Code)
	e := lastEntry(t, db)
	assert.Equal(t, "server.delete", e.Action)
	assert.Equal(t, "srv1", e.TargetId)
	assert.Equal(t, "Survival", e.TargetName, "the name is looked up before the handler deletes it")
}

func TestMiddleware_SkipsFailures(t *testing.T) {
	db := useTestDB(t)
	serve(t, "POST", "/x", "/x", "", nil, OnSuccess("server.start", TargetServer, ""), func(c *gin.Context) { c.Status(http.StatusForbidden) })
	var n int64
	db.Model(&models.AuditLog{}).Count(&n)
	assert.Zero(t, n)
}

func TestMiddleware_SelfTargetsTheUser(t *testing.T) {
	db := useTestDB(t)
	user := &models.User{ID: 7, Username: "alice"}
	serve(t, "PUT", "/self/passwordless/:value", "/self/passwordless/true", "", user,
		Middleware(Spec{Action: "self.passwordless.change", Self: true, Params: []string{"value"}}),
		func(c *gin.Context) { c.Status(http.StatusNoContent) })
	e := lastEntry(t, db)
	assert.Equal(t, TargetUser, e.TargetType)
	assert.Equal(t, "7", e.TargetId)
	assert.Equal(t, "alice", e.TargetName)
	assert.JSONEq(t, `{"value":"true"}`, e.Details)
}

func TestMiddleware_TargetFromResponse(t *testing.T) {
	db := useTestDB(t)
	serve(t, "POST", "/automations", "/automations", `{"name":"Nightly"}`, nil,
		Middleware(Spec{Action: "automation.create", TargetType: TargetAutomation, FromResponse: true}),
		func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"id": 12, "name": "Nightly restart"}) })
	e := lastEntry(t, db)
	assert.Equal(t, "12", e.TargetId)
	assert.Equal(t, "Nightly restart", e.TargetName)
	assert.Empty(t, e.Details)
}

func TestMiddleware_BodyDetails(t *testing.T) {
	db := useTestDB(t)
	var handlerSaw string
	serve(t, "POST", "/servers/:serverId/console", "/servers/srv1/console", "  say "+strings.Repeat("x", 600)+"  ", nil,
		Middleware(Spec{Action: "server.console.command", TargetType: TargetServer, TargetParam: "serverId", Body: BodyText("command", 20)}),
		func(c *gin.Context) {
			b := make([]byte, 4)
			_, _ = c.Request.Body.Read(b)
			handlerSaw = string(b)
			c.Status(http.StatusNoContent)
		})
	assert.Equal(t, "  sa", handlerSaw, "the handler still reads the whole body")
	details := map[string]string{}
	require.NoError(t, json.Unmarshal([]byte(lastEntry(t, db).Details), &details))
	assert.Equal(t, "say "+strings.Repeat("x", 16)+"…", details["command"])

	serve(t, "POST", "/servers/:serverId/file/*filename", "/servers/srv1/file/a.txt", `{"action":"move","to":"/b.txt","secret":"no"}`, nil,
		Middleware(Spec{Action: "server.file.move", TargetType: TargetServer, TargetParam: "serverId", Params: []string{"filename"}, Body: BodyFields("to", "overwrite")}),
		func(c *gin.Context) { c.Status(http.StatusNoContent) })
	assert.JSONEq(t, `{"filename":"/a.txt","to":"/b.txt"}`, lastEntry(t, db).Details)
}

func TestTargetName(t *testing.T) {
	db := useTestDB(t)
	require.NoError(t, raw(db).Create(&models.Node{Name: "node-a", Nickname: "Frankfurt", PublicHost: "a", PrivateHost: "a"}).Error)
	require.NoError(t, raw(db).Create(&models.User{Username: "alice", Email: "a@example.com", HashedPassword: "x"}).Error)
	require.NoError(t, raw(db).Create(&models.Server{Identifier: "srv1", Name: "Survival"}).Error)
	cases := []struct{ typ, id, want string }{
		{TargetServer, "srv1", "Survival"},
		{TargetNode, "1", "Frankfurt"},
		{TargetUser, "1", "alice"},
		{TargetUser, "abc", ""},
		{TargetServer, "missing", ""},
		{"network.blueprint", "1", ""},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, TargetName(db, c.typ, c.id), c.typ+" "+c.id)
	}
}

func TestRecordWith_FillsTheName(t *testing.T) {
	db := useTestDB(t)
	require.NoError(t, raw(db).Create(&models.Server{Identifier: "srv1", Name: "Survival"}).Error)
	RecordSystem(Entry{Action: "network.temporary.teardown", TargetType: TargetServer, TargetId: "srv1"})
	assert.Equal(t, "Survival", lastEntry(t, db).TargetName)
}
