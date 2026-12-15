package database

import (
	"time"

	"gorm.io/gorm"
)

// beaconLabsSettingsV1 is a frozen copy of models.BeaconLabsSettings as of the
// "fugu-beaconlabs-20261215-settings" migration. Later changes to the model
// need their own migration; this struct must never change.
type beaconLabsSettingsV1 struct {
	ID           uint      `gorm:"column:id;primaryKey"`
	Enabled      bool      `gorm:"column:enabled;NOT NULL;default:false"`
	ReadOnly     bool      `gorm:"column:read_only;NOT NULL;default:true"`
	ProxyServers string    `gorm:"column:proxy_servers;NOT NULL;default:''"`
	PluginDir    string    `gorm:"column:plugin_dir;NOT NULL;default:'plugins/BeaconLabsVelocity'"`
	LogFile      string    `gorm:"column:log_file;NOT NULL;default:'logs/latest.log'"`
	DBDriver     string    `gorm:"column:db_driver;NOT NULL;default:'mysql'"`
	DBHost       string    `gorm:"column:db_host;NOT NULL;default:''"`
	DBPort       int       `gorm:"column:db_port;NOT NULL;default:3306"`
	DBName       string    `gorm:"column:db_name;NOT NULL;default:''"`
	DBUser       string    `gorm:"column:db_user;NOT NULL;default:''"`
	DBPassword   string    `gorm:"column:db_password;NOT NULL;default:''"`
	DBTLS        string    `gorm:"column:db_tls;NOT NULL;default:'false'"`
	UpdatedAt    time.Time `gorm:"column:updated_at"`
}

func (*beaconLabsSettingsV1) TableName() string {
	return "fugu_beaconlabs_settings"
}

// createBeaconLabsSettings adds the table backing the optional BeaconLabs
// integration. It only adds a new table, so upstream PufferPanel keeps working
// against the same database.
func createBeaconLabsSettings(db *gorm.DB) error {
	m := db.Migrator()
	if m.HasTable(&beaconLabsSettingsV1{}) {
		return nil
	}
	return m.CreateTable(&beaconLabsSettingsV1{})
}
