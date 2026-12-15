package database

import "gorm.io/gorm/logger"

// fixedLevelLogger is a gorm logger whose level cannot be raised by LogMode. gorm's
// db.Debug() calls LogMode(logger.Info) on the session logger, and the sqlite driver uses
// Debug() for its index queries (PRAGMA_index_list in Migrator.GetIndexes), so a silent
// logger would otherwise print every one of those statements, e.g. pages of SQL during
// "fugu db upgrade" in the package scripts.
type fixedLevelLogger struct {
	logger.Interface
}

// FixedLevel wraps l so that LogMode keeps its current level. Use it for connections
// whose SQL logging is meant to stay off (panel.database.log disabled).
func FixedLevel(l logger.Interface) logger.Interface {
	if l == nil {
		return nil
	}
	if f, ok := l.(fixedLevelLogger); ok {
		return f
	}
	return fixedLevelLogger{Interface: l}
}

func (l fixedLevelLogger) LogMode(logger.LogLevel) logger.Interface {
	return l
}
