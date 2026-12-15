package database

import (
	"fmt"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/utils"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/driver/sqlserver"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"log"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

var dbConn *gorm.DB
var lock sync.Mutex

func openConnection() (err error) {
	//lock system so we can only connect one at a time
	lock.Lock()
	defer lock.Unlock()

	//if we had 2 calls to this before it was established, quick out since it's already created
	if dbConn != nil {
		return
	}

	dialect := GetDialect()
	connString := GetConnectionString()

	var dialector gorm.Dialector
	switch dialect {
	case "sqlite3":
		dialector = sqlite.Open(connString)
	case "mysql":
		dialector = mysql.Open(connString)
	case "postgresql":
		dialector = postgres.Open(connString)
	case "sqlserver":
		dialector = sqlserver.Open(connString)
	default:
		return fmt.Errorf("unknown dialect %s", dialect)
	}

	gormConfig := gorm.Config{}
	gormConfig.Logger = logger.New(log.New(os.Stdout, "\r\n", log.LstdFlags), logger.Config{
		SlowThreshold:             time.Second, // Slow SQL threshold
		LogLevel:                  logger.Silent,
		IgnoreRecordNotFoundError: true,
		Colorful:                  false,
	})

	if config.DatabaseLoggingEnabled.Value() {
		logging.Info.Printf("Database logging enabled")
		gormConfig.Logger = gormConfig.Logger.LogMode(logger.Info)
	} else {
		// keep SQL logging off even where gorm or a driver calls db.Debug()
		gormConfig.Logger = FixedLevel(gormConfig.Logger)
	}

	// Sqlite doesn't implement constraints see https://gorm.io/docs/migration.html#Auto-Migration
	gormConfig.DisableForeignKeyConstraintWhenMigrating = dialect == "sqlite3"

	dbConn, err = gorm.Open(dialector, &gormConfig)

	if err != nil {
		dbConn = nil
		logging.Error.Printf("Error connecting to database: %s", err)
		return pufferpanel.ErrDatabaseNotAvailable
	}

	if dialect == "sqlite3" {
		d, e := dbConn.DB()
		if e != nil {
			return e
		}
		d.SetMaxOpenConns(1)
	}

	return nil
}

func GetConnection() (*gorm.DB, error) {
	var err error
	if dbConn == nil {
		err = openConnection()
	}

	return dbConn, err
}

func Close() {
	if dbConn != nil {
		sqlDB, _ := dbConn.DB()
		utils.Close(sqlDB)
	}
}

func GetDialect() string {
	dialect := config.DatabaseDialect.Value()
	if dialect == "" {
		dialect = "sqlite3"
	}
	return dialect
}

// sqliteStmtCacheSize is how many prepared statements the sqlite driver keeps per connection.
const sqliteStmtCacheSize = 64

func GetConnectionString() string {
	dialect := GetDialect()

	connString := config.DatabaseUrl.Value()
	if connString == "" {
		switch dialect {
		case "mysql":
			connString = "pufferpanel:pufferpanel@/pufferpanel"
		case "sqlite3":
			connString = "file:pufferpanel.db"
		}
	}

	if dialect == "mysql" {
		connString = addConnectionSetting(connString, "charset=utf8")
		connString = addConnectionSetting(connString, "parseTime=true")
	} else if dialect == "sqlite3" {
		connString = addConnectionSetting(connString, "cache=shared")
		connString = addConnectionSetting(connString, "_loc=auto")
		connString = addConnectionSetting(connString, "_foreign_keys=1")
		connString = addConnectionSetting(connString, "_journal_mode=WAL")
		connString = addConnectionSetting(connString, "_busy_timeout=5000")
		connString = addConnectionSetting(connString, "_tx_lock=immediate")
		// Keep the most recently used prepared statements of each connection, so the handful of queries every
		// request runs (session, permissions, ...) are not compiled again each time. Set _stmt_cache_size=0 in the
		// database url to turn this off.
		if !hasConnectionSetting(connString, "_stmt_cache_size") {
			connString = addConnectionSetting(connString, "_stmt_cache_size="+strconv.Itoa(sqliteStmtCacheSize))
		}
		// In WAL mode, synchronous=NORMAL cannot corrupt the database (a power loss may only roll back the most
		// recently committed transactions) and avoids an fsync on every commit. Only apply it when we are in WAL
		// mode and the admin has not chosen a synchronous mode themselves.
		if !hasConnectionSetting(connString, "_synchronous", "_sync") && isWalMode(connString) {
			connString = addConnectionSetting(connString, "_synchronous=NORMAL")
		}
	}
	return connString
}

// connectionSettings returns the query parameters of a DSN (the part after the first "?").
func connectionSettings(connString string) url.Values {
	_, query, found := strings.Cut(connString, "?")
	if !found {
		return url.Values{}
	}
	values, err := url.ParseQuery(query)
	if err != nil {
		return url.Values{}
	}
	return values
}

// hasConnectionSetting reports if any of the given keys are set in the DSN.
func hasConnectionSetting(connString string, keys ...string) bool {
	values := connectionSettings(connString)
	for _, k := range keys {
		if values.Has(k) {
			return true
		}
	}
	return false
}

// isWalMode reports if the sqlite DSN will open the database in WAL mode.
// The sqlite driver prefers the alias _journal over _journal_mode, and the first value of a key wins.
func isWalMode(connString string) bool {
	values := connectionSettings(connString)
	for _, k := range []string{"_journal", "_journal_mode"} {
		if values.Has(k) {
			return strings.EqualFold(values.Get(k), "WAL")
		}
	}
	return false
}

func addConnectionSetting(connString, setting string) string {
	if strings.Contains(connString, setting) {
		return connString
	}

	if strings.Contains(connString, "?") {
		connString += "&"
	} else {
		connString += "?"
	}
	connString += setting

	return connString
}
