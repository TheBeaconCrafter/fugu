package database

import (
	"github.com/go-gormigrate/gormigrate/v2"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
)

// usersMigrations create the tables of Fugu's user management and audit log feature. They only add new tables,
// so upstream PufferPanel keeps working against the same database (it simply ignores them).
var usersMigrations = []*gormigrate.Migration{
	{
		ID: "fugu-users-20261215-security-tables",
		Migrate: func(db *gorm.DB) error {
			return db.Migrator().AutoMigrate(
				&models.UserSecurity{},
				&models.SessionInfo{},
				&models.Role{},
				&models.UserRole{},
				&models.UserToken{},
			)
		},
	},
	{
		ID: "fugu-audit-20261215-audit-log",
		Migrate: func(db *gorm.DB) error {
			return db.Migrator().AutoMigrate(&models.AuditLog{})
		},
	},
}

func init() {
	// appended to the last group, which runs after the upstream models were migrated
	last := len(migrations) - 1
	migrations[last] = append(migrations[last], usersMigrations...)
}
