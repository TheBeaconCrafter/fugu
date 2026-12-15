package models

import "time"

// BeaconLabsSettings holds the Fugu-only configuration of the optional
// BeaconLabs (BeaconLabsVelocity proxy plugin) integration. There is at most
// one row (ID 1). The table is created by the
// "fugu-beaconlabs-20261215-settings" migration and is unknown to upstream
// PufferPanel, which simply ignores it.
type BeaconLabsSettings struct {
	ID uint `gorm:"column:id;primaryKey"`

	Enabled  bool `gorm:"column:enabled;NOT NULL;default:false"`
	ReadOnly bool `gorm:"column:read_only;NOT NULL;default:true"`

	// ProxyServers is a comma separated list of Fugu server identifiers that
	// run the Velocity proxy with the plugin. The first one is the default.
	ProxyServers string `gorm:"column:proxy_servers;NOT NULL;default:''"`
	// PluginDir is the plugin data folder relative to the server root.
	PluginDir string `gorm:"column:plugin_dir;NOT NULL;default:'plugins/BeaconLabsVelocity'"`
	// LogFile is the proxy log file relative to the server root.
	LogFile string `gorm:"column:log_file;NOT NULL;default:'logs/latest.log'"`

	DBDriver string `gorm:"column:db_driver;NOT NULL;default:'mysql'"`
	DBHost   string `gorm:"column:db_host;NOT NULL;default:''"`
	DBPort   int    `gorm:"column:db_port;NOT NULL;default:3306"`
	DBName   string `gorm:"column:db_name;NOT NULL;default:''"`
	DBUser   string `gorm:"column:db_user;NOT NULL;default:''"`
	// DBPassword is sealed with AES-GCM (see beaconlabs.Seal); never returned by the API.
	DBPassword string `gorm:"column:db_password;NOT NULL;default:''"`
	DBTLS      string `gorm:"column:db_tls;NOT NULL;default:'false'"`

	UpdatedAt time.Time `gorm:"column:updated_at"`
}

func (*BeaconLabsSettings) TableName() string {
	return "fugu_beaconlabs_settings"
}
