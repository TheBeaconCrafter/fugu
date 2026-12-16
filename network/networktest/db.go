package networktest

import (
	"path/filepath"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// NewDB opens a temporary SQLite database with the network tables and the audit log (plus extra models).
func NewDB(tb testing.TB, extra ...interface{}) *gorm.DB {
	tb.Helper()
	dsn := "file:" + filepath.Join(tb.TempDir(), "network.db") + "?_busy_timeout=5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		tb.Fatal(err)
	}
	sqlDb, err := db.DB()
	if err != nil {
		tb.Fatal(err)
	}
	sqlDb.SetMaxOpenConns(1)
	tb.Cleanup(func() { _ = sqlDb.Close() })
	if err := db.AutoMigrate(append(append(models.NetworkModels(), &models.NetworkNodeAddress{}, &models.AuditLog{}, &models.NetworkPluginMapping{}), extra...)...); err != nil {
		tb.Fatal(err)
	}
	return db
}

// Env is a test environment with fakes.
type Env struct {
	*network.Env
	Files   *Files
	Servers *Servers
}

// NewEnv creates an Env over a fresh database and empty fakes.
func NewEnv(tb testing.TB, extra ...interface{}) *Env {
	tb.Helper()
	f := NewFiles()
	s := NewServers()
	return &Env{Env: &network.Env{DB: NewDB(tb, extra...), Files: f, Servers: s}, Files: f, Servers: s}
}
