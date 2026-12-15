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

	const defaults = "cache=shared&_loc=auto&_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000&_tx_lock=immediate&_stmt_cache_size=64"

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
			want: "file:test.db?_journal_mode=DELETE&cache=shared&_loc=auto&_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000&_tx_lock=immediate&_stmt_cache_size=64",
		},
		{
			name: "admin chose a non-wal journal mode via alias",
			url:  "file:test.db?_journal=TRUNCATE",
			want: "file:test.db?_journal=TRUNCATE&" + defaults,
		},
		{
			name: "admin chose a statement cache size",
			url:  "file:test.db?_stmt_cache_size=0",
			want: "file:test.db?_stmt_cache_size=0&cache=shared&_loc=auto&_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000&_tx_lock=immediate&_synchronous=NORMAL",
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
	expected := 0
	for _, group := range migrations {
		expected += len(group)
	}
	assert.Equal(t, int64(expected), count, "every migration runs exactly once")
	assert.GreaterOrEqual(t, count, int64(7))

	for _, table := range []string{"automations", "automation_runs", "automation_run_steps"} {
		assert.True(t, db.Migrator().HasTable(table), "table %s", table)
	}
	for _, model := range []interface{}{&models.UserSecurity{}, &models.SessionInfo{}, &models.Role{}, &models.UserRole{}, &models.UserToken{}, &models.AuditLog{}} {
		assert.True(t, db.Migrator().HasTable(model), "table for %T", model)
	}
	assert.True(t, db.Migrator().HasTable("fugu_beaconlabs_settings"))

	// Fugu: scheduled backups (fugu-backups-20261215-tables)
	for _, table := range []string{"fugu_backup_targets", "fugu_backup_policies", "fugu_backup_jobs"} {
		assert.True(t, db.Migrator().HasTable(table), table)
	}
	assert.True(t, db.Migrator().HasTable(&models.UserAvatar{}), "user avatars table")

	assert.True(t, db.Migrator().HasIndex(&backupServerIndex{}, "idx_backups_server_id"))
	assert.True(t, db.Migrator().HasIndex(&clientServerIndex{}, "idx_clients_server_id"))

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

func TestAddServerIdIndexes_ExistingDatabase(t *testing.T) {
	dsn := "file:" + filepath.Join(t.TempDir(), "existing.db") + "?_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000"
	db := openTestDb(t, dsn)
	//a database created before the migration existed, with data in it
	if !assert.NoError(t, db.AutoMigrate(&models.Backup{}, &models.Client{})) {
		return
	}
	assert.NoError(t, db.Create(&models.Backup{Name: "a", FileName: "a.tar.gz", ServerID: "ABCDEF12"}).Error)
	assert.False(t, db.Migrator().HasIndex(&backupServerIndex{}, "idx_backups_server_id"))

	assert.NoError(t, addServerIdIndexes(db))
	assert.True(t, db.Migrator().HasIndex(&backupServerIndex{}, "idx_backups_server_id"))
	assert.True(t, db.Migrator().HasIndex(&clientServerIndex{}, "idx_clients_server_id"))
	//running it again is a no-op
	assert.NoError(t, addServerIdIndexes(db))

	//the model still works with the index in place, and AutoMigrate leaves it alone
	assert.NoError(t, db.AutoMigrate(&models.Backup{}, &models.Client{}))
	assert.True(t, db.Migrator().HasIndex(&backupServerIndex{}, "idx_backups_server_id"))
	var backups []*models.Backup
	assert.NoError(t, db.Where(&models.Backup{ServerID: "ABCDEF12"}).Find(&backups).Error)
	assert.Len(t, backups, 1)
}

// BenchmarkBackupListForServer lists the backups of one server out of 500 servers with 20 backups each.
func BenchmarkBackupListForServer(b *testing.B) {
	for _, indexed := range []bool{false, true} {
		b.Run(fmt.Sprintf("indexed=%t", indexed), func(b *testing.B) {
			dsn := "file:" + filepath.Join(b.TempDir(), "backups.db") + "?_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000&_synchronous=NORMAL"
			db := openTestDb(b, dsn)
			if err := db.AutoMigrate(&models.Backup{}); err != nil {
				b.Fatal(err)
			}
			backups := make([]*models.Backup, 0, 10000)
			for i := 0; i < 10000; i++ {
				backups = append(backups, &models.Backup{Name: "backup", FileName: "backup.tar.gz", ServerID: fmt.Sprintf("S%07d", i%500)})
			}
			if err := db.CreateInBatches(backups, 500).Error; err != nil {
				b.Fatal(err)
			}
			if indexed {
				if err := db.Migrator().CreateIndex(&backupServerIndex{}, "idx_backups_server_id"); err != nil {
					b.Fatal(err)
				}
			}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				var result []*models.Backup
				if err := db.Where(&models.Backup{ServerID: "S0000250"}).Find(&result).Error; err != nil {
					b.Fatal(err)
				}
				if len(result) != 20 {
					b.Fatalf("expected 20 backups, got %d", len(result))
				}
			}
		})
	}
}

// legacyNode and legacyServer are the upstream nodes and servers tables, before the identity columns existed.
type legacyNode struct {
	ID          uint   `gorm:"primaryKey"`
	Name        string `gorm:"column:name;not null;size:100;uniqueIndex"`
	PublicHost  string `gorm:"column:public_host;not null;size:100"`
	PrivateHost string `gorm:"column:private_host;not null;size:100"`
	PublicPort  uint16 `gorm:"column:public_port;not null;default:8080"`
	PrivatePort uint16 `gorm:"column:private_port;not null;default:8080"`
	SFTPPort    uint16 `gorm:"column:sftp_port;not null;default:5657"`
	Secret      string `gorm:"column:secret;not null"`
}

func (*legacyNode) TableName() string {
	return "nodes"
}

type legacyServer struct {
	Name       string `gorm:"column:name;not null;size:40"`
	Identifier string `gorm:"column:identifier;primaryKey;size:20"`
	NodeID     *uint  `gorm:"column:node_id"`
	IP         string
	Port       uint16
	Type       string `gorm:"NOT NULL;default='generic'"`
	Icon       string
}

func (*legacyServer) TableName() string {
	return "servers"
}

func TestAddIdentityColumns_ExistingDatabase(t *testing.T) {
	dsn := "file:" + filepath.Join(t.TempDir(), "identity.db") + "?_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000"
	db := openTestDb(t, dsn)
	if !assert.NoError(t, db.AutoMigrate(&legacyNode{}, &legacyServer{})) {
		return
	}
	assert.NoError(t, db.Create(&legacyNode{Name: "n1", PublicHost: "a", PrivateHost: "b", Secret: "s"}).Error)
	assert.NoError(t, db.Create(&legacyServer{Name: "s1", Identifier: "aaaa0001", Type: "generic"}).Error)
	assert.NoError(t, db.Create(&legacyServer{Name: "s2", Identifier: "aaaa0002", Type: "generic"}).Error)

	m := db.Migrator()
	assert.False(t, m.HasColumn(&identityNode{}, "Nickname"))
	assert.False(t, m.HasColumn(&identityServer{}, "Slug"))

	assert.NoError(t, addIdentityColumns(db))
	for _, f := range []string{"Slug", "BannerImage", "IconImage"} {
		assert.True(t, m.HasColumn(&identityServer{}, f), f)
	}
	assert.True(t, m.HasColumn(&identityNode{}, "Nickname"))
	assert.True(t, m.HasIndex(&identityServer{}, serverSlugIndex))
	//running it again is a no-op
	assert.NoError(t, addIdentityColumns(db))

	//existing rows read back with the defaults through the real models
	var servers []*models.Server
	assert.NoError(t, db.Order("identifier").Find(&servers).Error)
	if assert.Len(t, servers, 2) {
		assert.Nil(t, servers[0].Slug)
		assert.Equal(t, "", servers[0].BannerImage)
		assert.Equal(t, "", servers[0].IconImage)
	}
	var node models.Node
	assert.NoError(t, db.First(&node).Error)
	assert.Equal(t, "", node.Nickname)

	//several servers without a slug are fine, a duplicate slug is not
	assert.NoError(t, db.Exec("UPDATE servers SET slug = ? WHERE identifier = ?", "my-server", "aaaa0001").Error)
	assert.Error(t, db.Exec("UPDATE servers SET slug = ? WHERE identifier = ?", "my-server", "aaaa0002").Error)

	//the models still migrate cleanly on top
	assert.NoError(t, db.AutoMigrate(&models.Node{}, &models.Server{}))
	assert.True(t, m.HasIndex(&identityServer{}, serverSlugIndex))
}

func TestUpgrade_FreshDatabaseHasIdentityColumns(t *testing.T) {
	dsn := "file:" + filepath.Join(t.TempDir(), "fresh.db") + "?_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000"
	db := openTestDb(t, dsn)
	defer func() {
		_ = config.DatabaseDialect.Set("", false)
	}()
	_ = config.DatabaseDialect.Set("sqlite3", false)
	if !assert.NoError(t, Upgrade(db, false)) {
		return
	}
	m := db.Migrator()
	assert.True(t, m.HasColumn(&identityNode{}, "Nickname"))
	assert.True(t, m.HasColumn(&identityServer{}, "Slug"))
	assert.True(t, m.HasIndex(&identityServer{}, serverSlugIndex))
	var count int64
	assert.NoError(t, db.Table("migrations").Where("id = ?", "fugu-identity-20261215-nickname-slug-images").Count(&count).Error)
	assert.Equal(t, int64(1), count)
}

func TestSqliteStmtCache_SchemaChange(t *testing.T) {
	defer func() {
		_ = config.DatabaseDialect.Set("", false)
		_ = config.DatabaseUrl.Set("", false)
	}()
	_ = config.DatabaseDialect.Set("sqlite3", false)
	_ = config.DatabaseUrl.Set("file:"+filepath.Join(t.TempDir(), "cache.db"), false)
	dsn := GetConnectionString()
	assert.Contains(t, dsn, "_stmt_cache_size=64")
	db := openTestDb(t, dsn)

	type row struct {
		ID   uint
		Name string
	}
	assert.NoError(t, db.Exec("CREATE TABLE cached (id INTEGER PRIMARY KEY, name TEXT)").Error)
	assert.NoError(t, db.Exec("INSERT INTO cached (id, name) VALUES (1, 'a')").Error)

	read := func() []map[string]interface{} {
		var result []map[string]interface{}
		assert.NoError(t, db.Raw("SELECT * FROM cached WHERE id = ?", 1).Scan(&result).Error)
		return result
	}
	//run the statement a few times so it is served from the cache
	for i := 0; i < 3; i++ {
		assert.Len(t, read()[0], 2)
	}

	//a cached statement must pick up schema changes (sqlite prepares it again)
	assert.NoError(t, db.Exec("ALTER TABLE cached ADD COLUMN extra TEXT DEFAULT 'x'").Error)
	result := read()
	if assert.Len(t, result, 1) {
		assert.Len(t, result[0], 3)
		assert.Equal(t, "x", result[0]["extra"])
	}

	//and a statement that is abandoned halfway (rows not read to the end) can be reused
	rows, err := db.Raw("SELECT id FROM cached").Rows()
	assert.NoError(t, err)
	assert.NoError(t, rows.Close())
	var r row
	assert.NoError(t, db.Raw("SELECT id, name FROM cached WHERE id = ?", 1).Scan(&r).Error)
	assert.Equal(t, "a", r.Name)
}

// BenchmarkSqliteStmtCache is a permission lookup (the query every authorized request runs) with and without
// the driver statement cache.
func BenchmarkSqliteStmtCache(b *testing.B) {
	for _, size := range []int{0, 64} {
		b.Run(fmt.Sprintf("stmt_cache_size=%d", size), func(b *testing.B) {
			dsn := fmt.Sprintf("file:%s?cache=shared&_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000&_synchronous=NORMAL&_stmt_cache_size=%d", filepath.Join(b.TempDir(), "stmt.db"), size)
			db := openTestDb(b, dsn)
			if err := db.AutoMigrate(&models.Permissions{}); err != nil {
				b.Fatal(err)
			}
			userId := uint(1)
			if err := db.Create(&models.Permissions{UserId: &userId, RawScopes: "login"}).Error; err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				var p models.Permissions
				err := db.Where(map[string]interface{}{"user_id": userId, "server_identifier": nil}).Take(&p).Error
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
