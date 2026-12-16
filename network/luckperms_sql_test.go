package network

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestReadLuckPermsRealDatabases reads LuckPerms tables from real MariaDB/PostgreSQL servers through the production
// drivers. It runs only when FUGU_TEST_LP_MARIADB / FUGU_TEST_LP_POSTGRES name a host:port with user "lp",
// password "lp" and database "luckperms" (see docs/features/network.md, Access).
func TestReadLuckPermsRealDatabases(t *testing.T) {
	for _, c := range []struct{ env, kind, driver, boolType string }{
		{"FUGU_TEST_LP_MARIADB", "mariadb", "mysql", "TINYINT(1)"},
		{"FUGU_TEST_LP_POSTGRES", "postgresql", "pgx", "BOOLEAN"},
	} {
		t.Run(c.kind, func(t *testing.T) {
			addr := os.Getenv(c.env)
			if addr == "" {
				t.Skip(c.env + " is not set")
			}
			host, portStr, _ := splitHostPortDefault(addr)
			port, _ := strconv.Atoi(portStr)
			src := lpSQLSource{Driver: c.driver, Kind: c.kind, Host: host, Port: port, Database: "luckperms", User: "lp", Password: "lp", Prefix: "lptest_"}
			db, err := lpOpenSQL(src)
			require.NoError(t, err)
			defer db.Close()
			for _, q := range []string{
				"DROP TABLE IF EXISTS lptest_group_permissions",
				"DROP TABLE IF EXISTS lptest_groups",
				"CREATE TABLE lptest_groups (name VARCHAR(36) PRIMARY KEY)",
				"CREATE TABLE lptest_group_permissions (id INT PRIMARY KEY, name VARCHAR(36) NOT NULL, permission VARCHAR(200) NOT NULL, value " + c.boolType + " NOT NULL, server VARCHAR(36) NOT NULL, world VARCHAR(64) NOT NULL, expiry BIGINT NOT NULL, contexts VARCHAR(200) NOT NULL)",
				"INSERT INTO lptest_groups (name) VALUES ('vip'), ('vip+'), ('default')",
				"INSERT INTO lptest_group_permissions VALUES (1, 'vip', 'beaconlabs.server.survival', TRUE, 'global', 'global', 0, '{}')",
				"INSERT INTO lptest_group_permissions VALUES (2, 'vip+', 'group.vip', TRUE, 'global', 'global', 0, '{}')",
				"INSERT INTO lptest_group_permissions VALUES (3, 'default', 'beaconlabs.server.survival', FALSE, 'global', 'global', 0, '{}')",
				"INSERT INTO lptest_group_permissions VALUES (4, 'default', 'beaconlabs.server.fun', TRUE, 'lobby', 'global', 0, '{}')",
			} {
				_, err := db.Exec(q)
				require.NoError(t, err, q)
			}
			info := &luckPermsInfo{Server: "proxy"}
			start := time.Now()
			require.NoError(t, readLuckPermsSQL(context.Background(), src, info, time.Now()))
			assert.Less(t, time.Since(start), 2*time.Second)
			assert.Equal(t, []string{"default", "vip", "vip+"}, info.GroupNames())
			assert.Equal(t, []string{"vip"}, info.groupsWith("beaconlabs.server.survival"))
			assert.Equal(t, []string{"vip+"}, info.groupsInheriting("beaconlabs.server.survival"))
			v, ok := info.direct("default", "beaconlabs.server.survival")
			assert.True(t, ok)
			assert.False(t, v)
			_, ok = info.direct("default", "beaconlabs.server.fun")
			assert.False(t, ok, "lobby-only node")

			bad := src
			bad.Password = "wrong"
			err = readLuckPermsSQL(context.Background(), bad, &luckPermsInfo{}, time.Now())
			assert.Error(t, err)
		})
	}
}

func splitHostPortDefault(addr string) (string, string, error) {
	for i := len(addr) - 1; i >= 0; i-- {
		if addr[i] == ':' {
			return addr[:i], addr[i+1:], nil
		}
	}
	return addr, "", nil
}
