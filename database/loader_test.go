package database

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/stretchr/testify/assert"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestGetConnectionString_Sqlite(t *testing.T) {
	defer func() {
		_ = config.DatabaseDialect.Set("", false)
		_ = config.DatabaseUrl.Set("", false)
	}()

	const defaults = "cache=shared&_loc=auto&_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000&_tx_lock=immediate"

	tests := []struct {
		name string
		url  string
		want string
	}{
		{
			name: "default url",
			url:  "",
			want: "file:pufferpanel.db?" + defaults + "&_synchronous=NORMAL",
		},
		{
			name: "custom file",
			url:  "file:/var/lib/pufferpanel/database.db",
			want: "file:/var/lib/pufferpanel/database.db?" + defaults + "&_synchronous=NORMAL",
		},
		{
			name: "admin chose synchronous",
			url:  "file:test.db?_synchronous=FULL",
			want: "file:test.db?_synchronous=FULL&" + defaults,
		},
		{
			name: "admin chose synchronous via alias",
			url:  "file:test.db?_sync=EXTRA",
			want: "file:test.db?_sync=EXTRA&" + defaults,
		},
		{
			name: "admin chose a non-wal journal mode",
			url:  "file:test.db?_journal_mode=DELETE",
			want: "file:test.db?_journal_mode=DELETE&cache=shared&_loc=auto&_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000&_tx_lock=immediate",
		},
		{
			name: "admin chose a non-wal journal mode via alias",
			url:  "file:test.db?_journal=TRUNCATE",
			want: "file:test.db?_journal=TRUNCATE&" + defaults,
		},
		{
			name: "already fully configured",
			url:  "file:test.db?" + defaults + "&_synchronous=NORMAL",
			want: "file:test.db?" + defaults + "&_synchronous=NORMAL",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_ = config.DatabaseDialect.Set("sqlite3", false)
			_ = config.DatabaseUrl.Set(tt.url, false)
			assert.Equal(t, tt.want, GetConnectionString())
		})
	}
}

func TestGetConnectionString_Mysql(t *testing.T) {
	defer func() {
		_ = config.DatabaseDialect.Set("", false)
		_ = config.DatabaseUrl.Set("", false)
	}()
	_ = config.DatabaseDialect.Set("mysql", false)
	_ = config.DatabaseUrl.Set("", false)
	assert.Equal(t, "pufferpanel:pufferpanel@/pufferpanel?charset=utf8&parseTime=true", GetConnectionString())
}

func Test_isWalMode(t *testing.T) {
	tests := []struct {
		conn string
		want bool
	}{
		{conn: "file:test.db", want: false},
		{conn: "file:test.db?_journal_mode=WAL", want: true},
		{conn: "file:test.db?_journal_mode=wal", want: true},
		{conn: "file:test.db?_journal_mode=DELETE&_journal_mode=WAL", want: false},
		{conn: "file:test.db?_journal_mode=WAL&_journal=DELETE", want: false},
		{conn: "file:test.db?_journal=WAL&_journal_mode=DELETE", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.conn, func(t *testing.T) {
			assert.Equal(t, tt.want, isWalMode(tt.conn))
		})
	}
}

func openTestDb(tb testing.TB, dsn string) *gorm.DB {
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger:                                   logger.Default.LogMode(logger.Silent),
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	if err != nil {
		tb.Fatal(err)
	}
	sqlDb, err := db.DB()
	if err != nil {
		tb.Fatal(err)
	}
	sqlDb.SetMaxOpenConns(1)
	tb.Cleanup(func() {
		_ = sqlDb.Close()
	})
	return db
}

func TestUpgrade_FreshDatabaseIsIdempotent(t *testing.T) {
	dsn := "file:" + filepath.Join(t.TempDir(), "upgrade.db") + "?_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000"
	db := openTestDb(t, dsn)

	start := time.Now()
	if !assert.NoError(t, Upgrade(db, false)) {
		return
	}
	//the second run is what every normal startup does
	if !assert.NoError(t, Upgrade(db, false)) {
		return
	}
	//headless upgrades must not sleep for the progress bar (that used to cost ~600ms per run)
	assert.Less(t, time.Since(start), 5*time.Second)

	var count int64
	assert.NoError(t, db.Table("migrations").Count(&count).Error)
	assert.Equal(t, int64(5), count)

	assert.NoError(t, db.Model(&models.TemplateRepo{}).Count(&count).Error)
	assert.Equal(t, int64(1), count, "community repo should only be created once")
}

// BenchmarkUpgrade_NoChanges is the cost of the database upgrade that runs on every panel start.
func BenchmarkUpgrade_NoChanges(b *testing.B) {
	dsn := "file:" + filepath.Join(b.TempDir(), "upgrade.db") + "?_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000"
	db := openTestDb(b, dsn)
	if err := Upgrade(db, false); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := Upgrade(db, false); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkSqliteSessionInsert measures single-row commits (e.g. logins) with each synchronous mode.
func BenchmarkSqliteSessionInsert(b *testing.B) {
	for _, mode := range []string{"FULL", "NORMAL"} {
		b.Run("synchronous="+mode, func(b *testing.B) {
			dsn := "file:" + filepath.Join(b.TempDir(), "bench.db") + "?cache=shared&_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000&_tx_lock=immediate&_synchronous=" + mode
			db := openTestDb(b, dsn)
			if err := db.AutoMigrate(&models.Session{}); err != nil {
				b.Fatal(err)
			}
			userId := uint(1)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				err := db.Create(&models.Session{
					Token:          fmt.Sprintf("%064d", i),
					ExpirationTime: time.Now().Add(time.Hour),
					UserId:         &userId,
				}).Error
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
