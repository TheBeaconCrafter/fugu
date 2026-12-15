package backup

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pufferpanel/pufferpanel/v3/database"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/driver/sqlserver"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// OpenDatabase opens a dedicated gorm connection for the given layout. It applies the same
// connection settings as the database package but does not touch its global connection.
func OpenDatabase(l *Layout) (*gorm.DB, error) {
	var dialector gorm.Dialector
	switch l.DBDialect {
	case "sqlite3":
		if l.SQLitePath == "" {
			return nil, errors.New("sqlite database is not file based")
		}
		_, _, query := splitSQLiteURL(l.DBURL)
		conn := "file:" + escapeSQLitePath(l.SQLitePath) + query
		for _, s := range []string{"_loc=auto", "_foreign_keys=1", "_journal_mode=WAL", "_busy_timeout=5000", "_tx_lock=immediate"} {
			conn = addSetting(conn, s)
		}
		dialector = sqlite.Open(conn)
	case "mysql":
		url := l.DBURL
		if url == "" {
			url = "pufferpanel:pufferpanel@/pufferpanel"
		}
		dialector = mysql.Open(addSetting(addSetting(url, "charset=utf8"), "parseTime=true"))
	case "postgresql":
		dialector = postgres.Open(l.DBURL)
	case "sqlserver":
		dialector = sqlserver.Open(l.DBURL)
	default:
		return nil, fmt.Errorf("unknown dialect %s", l.DBDialect)
	}
	db, err := gorm.Open(dialector, &gorm.Config{
		Logger:                                   database.FixedLevel(logger.Default.LogMode(logger.Silent)),
		DisableForeignKeyConstraintWhenMigrating: l.DBDialect == "sqlite3",
	})
	if err != nil {
		return nil, err
	}
	if l.DBDialect == "sqlite3" {
		sqlDB, err := db.DB()
		if err != nil {
			return nil, err
		}
		sqlDB.SetMaxOpenConns(1)
	}
	return db, nil
}

// openDatabaseForInspection opens l only to look at it. For sqlite it never writes: the
// regular connection switches the journal mode to WAL, and even a mode=ro connection
// leaves -wal/-shm files behind (owned by whoever ran us, which can lock the panel
// service out). Without a -wal file every committed row is in the main file, so it is
// read as immutable; with one (the database is in use, or was not closed cleanly) a
// read-only connection uses the existing side files.
func openDatabaseForInspection(l *Layout) (*gorm.DB, error) {
	if l.DBDialect != "sqlite3" {
		return OpenDatabase(l)
	}
	if l.SQLitePath == "" {
		return nil, errors.New("sqlite database is not file based")
	}
	if _, err := os.Stat(l.SQLitePath); err != nil {
		return nil, err
	}
	conn := "file:" + escapeSQLitePath(l.SQLitePath) + "?mode=ro&_busy_timeout=5000"
	if _, err := os.Lstat(l.SQLitePath + "-wal"); os.IsNotExist(err) {
		conn += "&immutable=1"
	}
	db, err := gorm.Open(sqlite.Open(conn), &gorm.Config{Logger: database.FixedLevel(logger.Default.LogMode(logger.Silent))})
	if err != nil {
		return nil, err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxOpenConns(1)
	return db, nil
}

// CloseDatabase closes a connection opened by OpenDatabase.
func CloseDatabase(db *gorm.DB) {
	if db == nil {
		return
	}
	if sqlDB, err := db.DB(); err == nil {
		_ = sqlDB.Close()
	}
}

func addSetting(conn, setting string) string {
	key := setting[:strings.IndexByte(setting, '=')+1]
	if strings.Contains(conn, key) {
		return conn
	}
	if strings.Contains(conn, "?") {
		return conn + "&" + setting
	}
	return conn + "?" + setting
}

func planDatabase(opts *CreateOptions, l *Layout, m *Manifest, workDir string) (*walkPlan, error) {
	m.Database.Dialect = l.DBDialect
	if opts.SkipDatabase {
		m.Database.Note = "database skipped on request"
		return nil, nil
	}
	if !l.PanelEnabled {
		m.Database.Note = "panel disabled, no database"
		return nil, nil
	}
	format := opts.DBFormat
	if format == "" {
		if l.DBDialect == "sqlite3" {
			format = DBFormatSQLite
		} else {
			format = DBFormatJSONL
		}
	}
	if format == DBFormatSQLite && l.DBDialect != "sqlite3" {
		return nil, fmt.Errorf("database format sqlite requires a sqlite3 database, have %s", l.DBDialect)
	}
	if format != DBFormatSQLite && format != DBFormatJSONL {
		return nil, fmt.Errorf("unknown database format %q", format)
	}
	if l.DBDialect == "sqlite3" {
		if l.SQLitePath == "" {
			m.Database.Note = "in-memory sqlite database, nothing to back up"
			return nil, nil
		}
		if _, err := os.Stat(l.SQLitePath); err != nil {
			if os.IsNotExist(err) {
				m.Database.Note = "sqlite database file does not exist: " + l.SQLitePath
				opts.logf("warning: %s", m.Database.Note)
				return nil, nil
			}
			return nil, err
		}
	}

	if opts.planOnly {
		m.Database.Format = format
		role, kind := RoleDBJSONL, TypeDir
		if format == DBFormatSQLite {
			role, kind = RoleDBSQLite, TypeFile
		}
		src := l.DBDialect
		if l.SQLitePath != "" {
			src = l.SQLitePath
		}
		return &walkPlan{comp: Component{Name: "database", Role: role, Kind: kind, SourcePath: src}, temp: true}, nil
	}

	db, err := OpenDatabase(l)
	if err != nil {
		return nil, fmt.Errorf("opening database: %w", err)
	}
	defer CloseDatabase(db)

	m.Database.Migrations = appliedMigrations(db)
	tables, err := db.Migrator().GetTables()
	if err != nil {
		return nil, err
	}
	sort.Strings(tables)
	m.Database.Tables = tables
	m.Database.Format = format

	if format == DBFormatSQLite {
		opts.logf("snapshotting sqlite database %s", l.SQLitePath)
		dir := filepath.Join(workDir, "db")
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		target := filepath.Join(dir, filepath.Base(l.SQLitePath))
		if err := SnapshotSQLite(db, target); err != nil {
			return nil, err
		}
		return &walkPlan{
			comp: Component{Name: "database", Role: RoleDBSQLite, Kind: TypeFile, SourcePath: l.SQLitePath},
			root: target,
			temp: true,
		}, nil
	}

	opts.logf("exporting %s database as JSON lines", l.DBDialect)
	dir := filepath.Join(workDir, "dbjsonl")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if err := exportSnapshot(db, tables, workDir, dir); err != nil {
		return nil, err
	}
	return &walkPlan{
		comp: Component{Name: "database", Role: RoleDBJSONL, Kind: TypeDir, SourcePath: l.DBDialect},
		root: dir,
		temp: true,
	}, nil
}

// exportSnapshot exports all tables as of one moment, so rows written by a running panel
// meanwhile cannot leave the tables inconsistent with each other.
func exportSnapshot(db *gorm.DB, tables []string, workDir, dir string) error {
	switch db.Dialector.Name() {
	case "sqlite":
		// sqlite has no read-only snapshot transaction that does not block the panel's
		// writers (connections use _tx_lock=immediate), so export a VACUUM INTO copy
		snapDir := filepath.Join(workDir, "dbsnap")
		if err := os.MkdirAll(snapDir, 0700); err != nil {
			return err
		}
		snap := filepath.Join(snapDir, "snapshot.db")
		if err := SnapshotSQLite(db, snap); err != nil {
			return err
		}
		sdb, err := openDatabaseForInspection(&Layout{DBDialect: "sqlite3", SQLitePath: snap})
		if err != nil {
			return err
		}
		defer CloseDatabase(sdb)
		return ExportJSONL(sdb, tables, dir)
	case "postgres", "mysql":
		return db.Transaction(func(tx *gorm.DB) error {
			return ExportJSONL(tx, tables, dir)
		}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	default:
		return ExportJSONL(db, tables, dir)
	}
}

func appliedMigrations(db *gorm.DB) []string {
	if !db.Migrator().HasTable("migrations") {
		return nil
	}
	var ids []string
	if err := db.Table("migrations").Order("id").Pluck("id", &ids).Error; err != nil {
		return nil
	}
	return ids
}

// SnapshotSQLite writes a transactionally consistent copy of a live sqlite database to
// target using VACUUM INTO. Safe while the panel is running (WAL mode).
func SnapshotSQLite(db *gorm.DB, target string) error {
	if _, err := os.Lstat(target); err == nil {
		return fmt.Errorf("snapshot target %s already exists", target)
	}
	if err := db.Exec("VACUUM INTO ?", target).Error; err != nil {
		return fmt.Errorf("sqlite snapshot failed: %w", err)
	}
	return os.Chmod(target, 0600)
}

// JSON lines encoding of rows. Every line is a JSON object mapping column name to value.
// Scalars are plain JSON values; byte strings and timestamps are wrapped in objects
// ({"$b": base64} / {"$t": RFC3339Nano}) so they survive a round trip into any dialect.

const jsonlExt = ".jsonl"

// beforeExportTable is called before each table is exported (tests use it to write
// concurrently).
var beforeExportTable = func(table string) {}

// ExportJSONL writes one <table>.jsonl file per table into dir.
func ExportJSONL(db *gorm.DB, tables []string, dir string) error {
	for _, table := range tables {
		beforeExportTable(table)
		if err := exportTable(db, table, filepath.Join(dir, table+jsonlExt)); err != nil {
			return fmt.Errorf("exporting table %s: %w", table, err)
		}
	}
	return nil
}

func exportTable(db *gorm.DB, table, file string) error {
	if strings.ContainsAny(table, "/\\") || table == "" || table == "." || table == ".." {
		return fmt.Errorf("refusing unsafe table name %q", table)
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	bw := bufio.NewWriter(f)

	rows, err := db.Table(table).Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	cols, err := rows.ColumnTypes()
	if err != nil {
		return err
	}
	textual := make([]bool, len(cols))
	for i, c := range cols {
		textual[i] = isTextType(c.DatabaseTypeName())
	}
	values := make([]interface{}, len(cols))
	ptrs := make([]interface{}, len(cols))
	for i := range values {
		ptrs[i] = &values[i]
	}
	enc := json.NewEncoder(bw)
	enc.SetEscapeHTML(false)
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		row := make(map[string]interface{}, len(cols))
		for i, c := range cols {
			row[c.Name()] = encodeValue(values[i], textual[i])
		}
		if err := enc.Encode(row); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := bw.Flush(); err != nil {
		return err
	}
	return f.Sync()
}

func isTextType(t string) bool {
	t = strings.ToUpper(t)
	for _, s := range []string{"CHAR", "TEXT", "CLOB", "JSON", "STRING", "ENUM", "UUID"} {
		if strings.Contains(t, s) {
			return true
		}
	}
	return false
}

func encodeValue(v interface{}, textual bool) interface{} {
	switch t := v.(type) {
	case nil:
		return nil
	case []byte:
		if textual && utf8.Valid(t) {
			return string(t)
		}
		return map[string]string{"$b": base64.StdEncoding.EncodeToString(t)}
	case time.Time:
		return map[string]string{"$t": t.Format(time.RFC3339Nano)}
	case string, bool, int64, int32, int, int16, int8, uint64, uint32, uint, float64, float32:
		return t
	default:
		return fmt.Sprint(t)
	}
}

func decodeValue(v interface{}) (interface{}, error) {
	switch t := v.(type) {
	case map[string]interface{}:
		if b, ok := t["$b"].(string); ok && len(t) == 1 {
			return base64.StdEncoding.DecodeString(b)
		}
		if s, ok := t["$t"].(string); ok && len(t) == 1 {
			return time.Parse(time.RFC3339Nano, s)
		}
		return nil, fmt.Errorf("unexpected object value %v", t)
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return i, nil
		}
		return t.Float64()
	default:
		return t, nil
	}
}

// ErrDatabaseNotEmpty is returned when importing into a database that already holds data.
var ErrDatabaseNotEmpty = errors.New("target database is not empty")

// tables which are populated by a fresh install (schema migrations + default template repo)
// and therefore do not count when deciding whether a database is "empty".
var seedTables = map[string]bool{"migrations": true, "template_repos": true}

// DatabaseHasData reports whether any non-seed table contains rows.
func DatabaseHasData(db *gorm.DB) (bool, error) {
	tables, err := db.Migrator().GetTables()
	if err != nil {
		return false, err
	}
	for _, t := range tables {
		// sqlite_sequence and friends are internal bookkeeping
		if seedTables[t] || strings.HasPrefix(t, "sqlite_") {
			continue
		}
		var n int64
		if err := db.Table(t).Count(&n).Error; err != nil {
			return false, err
		}
		if n > 0 {
			return true, nil
		}
	}
	return false, nil
}

// importOrder sorts tables so that every table comes after the tables its foreign keys
// reference: the order AutoMigrate creates the panel's tables in. Other tables follow
// alphabetically. MySQL and PostgreSQL enforce the keys, so rows must be inserted in this
// order and deleted in the reverse one.
func importOrder(db *gorm.DB, tables []string) []string {
	models := database.Models()
	if r, ok := db.Migrator().(interface {
		ReorderModels([]interface{}, bool) []interface{}
	}); ok {
		models = r.ReorderModels(models, true)
	}
	rank := map[string]int{}
	for _, m := range models {
		stmt := &gorm.Statement{DB: db}
		if err := stmt.Parse(m); err == nil {
			if _, seen := rank[stmt.Schema.Table]; !seen {
				rank[stmt.Schema.Table] = len(rank)
			}
		}
	}
	sorted := append([]string{}, tables...)
	sort.SliceStable(sorted, func(i, j int) bool {
		ri, iok := rank[sorted[i]]
		rj, jok := rank[sorted[j]]
		switch {
		case iok && jok:
			return ri < rj
		case iok != jok:
			return iok
		default:
			return sorted[i] < sorted[j]
		}
	})
	return sorted
}

// ImportJSONL loads <table>.jsonl files from dir into db. The schema must already exist
// (run database.Upgrade first). Existing rows of every imported table are deleted inside
// the same transaction. Columns unknown to the target schema are dropped and reported.
func ImportJSONL(db *gorm.DB, dir string, logf func(string, ...interface{})) error {
	if logf == nil {
		logf = func(string, ...interface{}) {}
	}
	files, err := filepath.Glob(filepath.Join(dir, "*"+jsonlExt))
	if err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var tables []string
		for _, file := range files {
			table := strings.TrimSuffix(filepath.Base(file), jsonlExt)
			if !tx.Migrator().HasTable(table) {
				logf("warning: table %s does not exist in target schema, skipped", table)
				continue
			}
			tables = append(tables, table)
		}
		tables = importOrder(tx, tables)
		for i := len(tables) - 1; i >= 0; i-- {
			if err := tx.Exec("DELETE FROM " + tx.Statement.Quote(tables[i])).Error; err != nil {
				return err
			}
		}
		var imported []string
		for _, table := range tables {
			file := filepath.Join(dir, table+jsonlExt)
			imported = append(imported, file)
			colTypes, err := tx.Migrator().ColumnTypes(table)
			if err != nil {
				return err
			}
			boolCols := map[string]bool{}
			known := map[string]bool{}
			for _, c := range colTypes {
				known[c.Name()] = true
				if strings.Contains(strings.ToUpper(c.DatabaseTypeName()), "BOOL") {
					boolCols[c.Name()] = true
				}
			}
			n, err := importTable(tx, table, file, known, boolCols, logf)
			if err != nil {
				return fmt.Errorf("importing table %s: %w", table, err)
			}
			logf("imported %d rows into %s", n, table)
		}
		if tx.Dialector.Name() == "postgres" {
			resetPostgresSequences(tx, imported)
		}
		return nil
	})
}

func importTable(tx *gorm.DB, table, file string, known, boolCols map[string]bool, logf func(string, ...interface{})) (int, error) {
	f, err := os.Open(file)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	dropped := map[string]bool{}
	count := 0
	batch := make([]map[string]interface{}, 0, 100)
	var batchKeys string
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		err := tx.Table(table).Create(&batch).Error
		batch = batch[:0]
		batchKeys = ""
		return err
	}
	for {
		line, err := r.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			dec := json.NewDecoder(bytes.NewReader(line))
			dec.UseNumber()
			var raw map[string]interface{}
			if err := dec.Decode(&raw); err != nil {
				return count, fmt.Errorf("line %d: %w", count+1, err)
			}
			row := make(map[string]interface{}, len(raw))
			for k, v := range raw {
				if !known[k] {
					dropped[k] = true
					continue
				}
				dv, err := decodeValue(v)
				if err != nil {
					return count, fmt.Errorf("line %d column %s: %w", count+1, k, err)
				}
				if boolCols[k] {
					if i, ok := dv.(int64); ok {
						dv = i != 0
					}
				}
				row[k] = dv
			}
			// gorm batches maps by the key set of the first row; keep batches homogeneous
			keys := strings.Join(sortedKeys(row), ",")
			if batchKeys != "" && keys != batchKeys {
				if err := flush(); err != nil {
					return count, err
				}
			}
			batchKeys = keys
			batch = append(batch, row)
			count++
			if len(batch) == cap(batch) {
				if err := flush(); err != nil {
					return count, err
				}
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return count, err
		}
	}
	if err := flush(); err != nil {
		return count, err
	}
	for _, k := range sortedKeys(dropped) {
		logf("warning: column %s.%s does not exist in target schema, values dropped", table, k)
	}
	return count, nil
}

func resetPostgresSequences(tx *gorm.DB, files []string) {
	for _, file := range files {
		table := strings.TrimSuffix(filepath.Base(file), jsonlExt)
		if !tx.Migrator().HasColumn(table, "id") {
			continue
		}
		q := fmt.Sprintf("SELECT setval(pg_get_serial_sequence('%s', 'id'), COALESCE((SELECT MAX(id) FROM %s), 1))",
			strings.ReplaceAll(table, "'", "''"), tx.Statement.Quote(table))
		// best effort: tables without a serial id simply have no sequence
		_ = tx.SavePoint("seq").Error
		if err := tx.Exec(q).Error; err != nil {
			_ = tx.RollbackTo("seq").Error
		}
	}
}
