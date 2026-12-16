package api

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/database"
)

// TestMain points the global database (used by audit.Record) at a temporary file, so handler
// tests never create pufferpanel.db in the package folder.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "fugu-api-test")
	if err != nil {
		panic(err)
	}
	_ = config.DatabaseDialect.Set("sqlite3", false)
	_ = config.DatabaseUrl.Set("file:"+filepath.Join(dir, "api.db"), false)
	code := m.Run()
	database.Close()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
