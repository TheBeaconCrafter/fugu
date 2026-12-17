package network

import (
	"database/sql"
	"testing"
)

// LuckPermsSQLSource is a LuckPerms database as the proxy's config.yml describes it (tests).
type LuckPermsSQLSource = lpSQLSource

// ResetInventoryCache drops the cached inventory (tests replace BuildInventory).
func ResetInventoryCache() { resetInventoryCache() }

// SetLuckPermsSQL replaces how LuckPerms databases are opened for a test.
func SetLuckPermsSQL(t *testing.T, open func(src LuckPermsSQLSource) (*sql.DB, error)) {
	prev := lpOpenSQL
	lpOpenSQL = open
	t.Cleanup(func() { lpOpenSQL = prev })
}

// InvalidateSoftwareStatus drops cached Software tab statuses (tests).
func InvalidateSoftwareStatus(serverIDs ...string) { invalidateStatus(serverIDs...) }
