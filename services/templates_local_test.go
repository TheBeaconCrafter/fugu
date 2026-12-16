package services

import (
	"path/filepath"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newTemplateDb(tb testing.TB) *gorm.DB {
	tb.Helper()
	dsn := "file:" + filepath.Join(tb.TempDir(), "templates.db") + "?_busy_timeout=5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(tb, err)
	sqlDb, err := db.DB()
	require.NoError(tb, err)
	sqlDb.SetMaxOpenConns(1)
	tb.Cleanup(func() { _ = sqlDb.Close() })
	require.NoError(tb, db.AutoMigrate(&models.Template{}))
	return db
}

// insertRawTemplate stores the JSON as is, the way older versions left it in the database.
func insertRawTemplate(tb testing.TB, db *gorm.DB, name, raw string) {
	tb.Helper()
	require.NoError(tb, db.Exec("INSERT INTO templates (name, raw_value) VALUES (?, ?)", name, raw).Error)
}

func TestLocalTemplatesWithStoredOptionValues(t *testing.T) {
	db := newTemplateDb(t)
	insertRawTemplate(t, db, "paper", `{"type": "minecraft-java", "display": "Paper", "environment": {"type": "host"},
		"data": {"memory": {"type": "integer", "value": "1024"}}}`)
	//saved before upstream enforced option values: the option has no value
	insertRawTemplate(t, db, "dontstarvetogether", `{"type": "dontstarvetogether", "display": "Don't Starve Together",
		"data": {"gamemode": {"type": "option", "value": "", "options": [{"value": "survival"}, {"value": "endless"}]}}}`)
	//a value that is not one of the options still doesn't decode, but must not hide the other templates
	insertRawTemplate(t, db, "broken", `{"type": "unturned", "display": "Unturned",
		"data": {"perspective": {"type": "option", "value": "Fourth", "options": [{"value": "First"}, {"value": "Third"}]}}}`)

	ts := &Template{DB: db}
	list, err := ts.GetAllFromRepo(ts.GetLocalRepoId())
	require.NoError(t, err)

	byName := map[string]*models.Template{}
	for _, v := range list {
		byName[v.Name] = v
	}
	require.Len(t, byName, 3)
	assert.Equal(t, "Paper", byName["paper"].Display)
	assert.Equal(t, "minecraft-java", byName["paper"].Type.Type)
	assert.Equal(t, "Don't Starve Together", byName["dontstarvetogether"].Display)
	assert.Equal(t, "broken", byName["broken"].Display, "an unreadable template is listed by its name")

	tpl, err := ts.Get(ts.GetLocalRepoId(), "dontstarvetogether")
	require.NoError(t, err)
	assert.Equal(t, "", tpl.Variables["gamemode"].Value)

	_, err = ts.Get(ts.GetLocalRepoId(), "broken")
	assert.ErrorContains(t, err, "unknown value Fourth (options: First, Third)")
}

func TestLocalTemplatesEmpty(t *testing.T) {
	ts := &Template{DB: newTemplateDb(t)}
	list, err := ts.GetAllFromRepo(ts.GetLocalRepoId())
	require.NoError(t, err)
	assert.NotNil(t, list, "an empty local repo stays an empty JSON list")
	assert.Empty(t, list)
}
