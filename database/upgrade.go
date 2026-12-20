package database

import (
	"github.com/go-gormigrate/gormigrate/v2"
	"github.com/pterm/pterm"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/utils"
	"gorm.io/gorm"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var dbObjects = []interface{}{
	&models.Node{},
	&models.Server{},
	&models.User{},
	&models.Template{},
	&models.Permissions{},
	&models.Client{},
	&models.UserSetting{},
	&models.Session{},
	&models.TemplateRepo{},
	&models.Backup{},
	&models.RecoveryCode{},
	&models.WebauthnCredential{},
}

// fuguObjects are models of tables added by Fugu migrations rather than AutoMigrate, so a database only
// gets them through a recorded, named migration.
var fuguObjects = []interface{}{
	&models.UserAvatar{},
	&models.NetworkMember{},
	&models.NetworkGroup{},
	&models.NetworkBlueprint{},
	&models.NetworkBlueprintFile{},
	&models.NetworkConfigSet{},
	&models.NetworkJob{},
	&models.NetworkJobStep{},
	&models.NetworkPluginCache{},
	&models.NetworkArtifact{},
	&models.NetworkSecret{},
	&models.NetworkNodeAddress{},
	&models.NetworkPluginMapping{},
	&models.ResticProfile{},
	&models.ResticRun{},
	&models.ServerAccessExpiry{},
	&models.ServerUserLimit{},
	&models.BackupOwner{},
	&models.ServerMove{},
}

// networkTables are the tables of the network screen and restic backups, in creation order.
var networkTables = models.NetworkModels()

// createNetworkTables creates the tables of the network screen and restic backups that don't exist yet.
func createNetworkTables(db *gorm.DB) error {
	m := db.Migrator()
	for _, t := range networkTables {
		if m.HasTable(t) {
			continue
		}
		if err := m.CreateTable(t); err != nil {
			return err
		}
	}
	return nil
}

// addResticColumns adds the restic profile and run columns that databases created before them lack. New
// databases already have them (createNetworkTables creates the tables from the current models).
func addResticColumns(db *gorm.DB) error {
	m := db.Migrator()
	for _, t := range []struct {
		model  interface{}
		fields []string
	}{{&models.ResticProfile{}, models.ResticProfileColumns}, {&models.ResticRun{}, models.ResticRunColumns}} {
		for _, f := range t.fields {
			if m.HasColumn(t.model, f) {
				continue
			}
			if err := m.AddColumn(t.model, f); err != nil {
				return err
			}
		}
	}
	return nil
}

// createNodeAddresses creates the table of extra node addresses (network screen).
func createNodeAddresses(db *gorm.DB) error {
	m := db.Migrator()
	if m.HasTable(&models.NetworkNodeAddress{}) {
		return nil
	}
	return m.CreateTable(&models.NetworkNodeAddress{})
}

// addNetworkMemberColumns adds the network member columns that databases created before them lack.
func addNetworkMemberColumns(db *gorm.DB) error {
	m := db.Migrator()
	for _, f := range models.NetworkMemberColumns {
		if m.HasColumn(&models.NetworkMember{}, f) {
			continue
		}
		if err := m.AddColumn(&models.NetworkMember{}, f); err != nil {
			return err
		}
	}
	return nil
}

// addNetworkJobColumns adds the network job columns that databases created before them lack.
func addNetworkJobColumns(db *gorm.DB) error {
	m := db.Migrator()
	for _, f := range models.NetworkJobColumns {
		if m.HasColumn(&models.NetworkJob{}, f) {
			continue
		}
		if err := m.AddColumn(&models.NetworkJob{}, f); err != nil {
			return err
		}
	}
	return nil
}

// addNetworkMemberSpinUpColumns adds network_members.spin_up_args to databases created before it.
func addNetworkMemberSpinUpColumns(db *gorm.DB) error {
	m := db.Migrator()
	for _, f := range models.NetworkMemberSpinUpColumns {
		if m.HasColumn(&models.NetworkMember{}, f) {
			continue
		}
		if err := m.AddColumn(&models.NetworkMember{}, f); err != nil {
			return err
		}
	}
	return nil
}

// createPluginMappings creates the table of remembered plugin catalog mappings (network screen).
func createPluginMappings(db *gorm.DB) error {
	m := db.Migrator()
	if m.HasTable(&models.NetworkPluginMapping{}) {
		return nil
	}
	return m.CreateTable(&models.NetworkPluginMapping{})
}

// grantServerSoftwareScopes gives server.software.view and server.software.edit to the users who manage a
// server: per-server permission rows holding server.users.edit and server.files.edit (what owners get when a
// server is created). Sub-users without those keep what they have; they are granted in the server Users tab.
// Only scopes are added, so upstream PufferPanel reads the rows as before (it ignores unknown scopes).
func grantServerSoftwareScopes(db *gorm.DB) error {
	type row struct {
		ID     uint
		Scopes string
	}
	var rows []row
	if err := db.Table("permissions").Select("id", "scopes").
		Where("server_identifier IS NOT NULL AND user_id IS NOT NULL").Find(&rows).Error; err != nil {
		return err
	}
	for _, r := range rows {
		have := map[string]bool{}
		for _, s := range strings.Split(r.Scopes, ",") {
			have[strings.TrimSpace(s)] = true
		}
		if !have["server.users.edit"] || !have["server.files.edit"] {
			continue
		}
		raw := r.Scopes
		for _, s := range []string{"server.software.view", "server.software.edit"} {
			if !have[s] {
				raw += "," + s
			}
		}
		if raw == r.Scopes || len(raw) > 1000 {
			continue
		}
		if err := db.Exec("UPDATE permissions SET scopes = ? WHERE id = ?", raw, r.ID).Error; err != nil {
			return err
		}
	}
	return nil
}

// Models returns the models whose tables Upgrade creates, in declaration order.
func Models() []interface{} {
	result := append([]interface{}{}, dbObjects...)
	return append(result, fuguObjects...)
}

// createUserAvatars creates the table of uploaded profile pictures.
func createUserAvatars(db *gorm.DB) error {
	m := db.Migrator()
	if m.HasTable(&models.UserAvatar{}) {
		return nil
	}
	return m.CreateTable(&models.UserAvatar{})
}

func Upgrade(dbConn *gorm.DB, prettyPrint bool) error {
	session := dbConn.Session(&gorm.Session{})
	migrator := session.Migrator()

	var printer *pterm.ProgressbarPrinter
	if prettyPrint {
		size := 1 //include 1 for models
		for _, z := range migrations {
			size += len(z)
		}

		printer, _ = pterm.DefaultProgressbar.WithTitle("Upgrading database").WithTotal(size).Start()

		defer func() {
			_, _ = printer.Stop()
		}()
	}

	options := &gormigrate.Options{TableName: "migrations", IDColumnName: "id", IDColumnSize: 255, UseTransaction: true, ValidateUnknownMigrations: false}

	for k, v := range migrations {
		for _, z := range v {
			if printer != nil {
				printer.UpdateTitle("Upgrading " + z.ID)
				//give the progress bar a moment to render, there is no reason to slow down headless upgrades
				time.Sleep(time.Millisecond * 100)
			}

			if err := gormigrate.New(session, options, []*gormigrate.Migration{z}).Migrate(); err != nil {
				return err
			}
			if printer != nil {
				pterm.Success.Printfln("Upgrading %s", z.ID)
				if printer.Total == printer.Current+1 {
					printer.UpdateTitle("Upgrade complete")
				}
				_ = printer.Increment()
			}
		}

		//these are migrations we need done first before we can do models
		//now we can do the models directly
		if k == 0 {
			if printer != nil {
				printer.UpdateTitle("Upgrading models")
			}
			if err := migrator.AutoMigrate(dbObjects...); err != nil {
				return err
			}
			if printer != nil {
				pterm.Success.Println("Upgrading models")
				_ = printer.Increment()
			}
		}
	}

	if printer != nil {
		_, _ = printer.Stop()
		pterm.Success.Println("Database upgrade complete")
		time.Sleep(time.Millisecond * 100)
	}

	return nil
}

func saveToFile(filename string, data []byte) error {
	//just dump it into working dir
	err := os.MkdirAll("migrations", 0755)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join("migrations", filename), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0666)
	if err != nil {
		return err
	}
	defer utils.Close(file)
	_, err = file.Write(data)
	return err
}

// backupServerIndex and clientServerIndex describe indexes added after the models were defined. They are created
// by a migration rather than a model tag so existing databases get them exactly once and the models stay as upstream.
type backupServerIndex struct {
	ServerID string `gorm:"column:server_id;index:idx_backups_server_id"`
}

func (*backupServerIndex) TableName() string {
	return "backups"
}

type clientServerIndex struct {
	ServerId *string `gorm:"column:server_id;index:idx_clients_server_id"`
}

func (*clientServerIndex) TableName() string {
	return "clients"
}

// addServerIdIndexes indexes the server columns that are filtered on when listing a server's backups and when
// deleting a server. The columns are unbounded text, which MySQL and SQL Server cannot index without a prefix
// length, so those databases are left as they are.
func addServerIdIndexes(db *gorm.DB) error {
	switch db.Dialector.Name() {
	case "sqlite", "postgres":
	default:
		return nil
	}

	m := db.Migrator()
	for _, v := range []struct {
		model interface{}
		name  string
	}{
		{model: &backupServerIndex{}, name: "idx_backups_server_id"},
		{model: &clientServerIndex{}, name: "idx_clients_server_id"},
	} {
		if m.HasIndex(v.model, v.name) {
			continue
		}
		if err := m.CreateIndex(v.model, v.name); err != nil {
			return err
		}
	}
	return nil
}

// identityNode and identityServer describe the columns of the identity feature (node nicknames, server slugs and
// custom server images). The models carry the same columns, so AutoMigrate usually added them already; the
// migration makes sure they exist and adds the unique slug index, which is not a model tag because SQL Server
// needs a filtered index to allow several servers without a slug.
type identityNode struct {
	Nickname string `gorm:"column:nickname;not null;size:100;default:''"`
}

func (*identityNode) TableName() string {
	return "nodes"
}

type identityServer struct {
	Slug        *string `gorm:"column:slug;size:48"`
	BannerImage string  `gorm:"column:banner_image;not null;size:64;default:''"`
	IconImage   string  `gorm:"column:icon_image;not null;size:64;default:''"`
}

func (*identityServer) TableName() string {
	return "servers"
}

const serverSlugIndex = "idx_servers_slug"

func addIdentityColumns(db *gorm.DB) error {
	m := db.Migrator()
	for _, v := range []struct {
		model  interface{}
		fields []string
	}{
		{model: &identityNode{}, fields: []string{"Nickname"}},
		{model: &identityServer{}, fields: []string{"Slug", "BannerImage", "IconImage"}},
	} {
		for _, f := range v.fields {
			if m.HasColumn(v.model, f) {
				continue
			}
			if err := m.AddColumn(v.model, f); err != nil {
				return err
			}
		}
	}

	if m.HasIndex(&identityServer{}, serverSlugIndex) {
		return nil
	}
	query := "CREATE UNIQUE INDEX " + serverSlugIndex + " ON servers (slug)"
	if db.Dialector.Name() == "sqlserver" {
		query += " WHERE slug IS NOT NULL"
	}
	return db.Exec(query).Error
}

// addAutomationTables creates the tables of the automations feature. They are created by a migration instead of
// being listed in dbObjects so that later changes to them are explicit, additive migrations as well.
func addAutomationTables(db *gorm.DB) error {
	return db.Migrator().AutoMigrate(&models.Automation{}, &models.AutomationRun{}, &models.AutomationRunStep{})
}

var migrations = [][]*gormigrate.Migration{
	{
		{
			ID: "1726675832-mysql",
			Migrate: func(db *gorm.DB) error {
				if config.DatabaseDialect.Value() != "mysql" {
					return nil
				}

				//at this point for mysql, just manually do the queries...
				type FKs struct {
					Table string `gorm:"column:TABLE_NAME"`
					Name  string `gorm:"column:CONSTRAINT_NAME"`
				}
				var results []FKs
				err := db.Raw("SELECT TABLE_NAME, CONSTRAINT_NAME FROM INFORMATION_SCHEMA.KEY_COLUMN_USAGE WHERE REFERENCED_TABLE_SCHEMA = (SELECT DATABASE())").Scan(&results).Error
				if err != nil {
					return err
				}

				for _, v := range results {
					if err = db.Exec("alter table " + v.Table + " drop foreign key " + v.Name).Error; err != nil {
						return err
					}
				}
				return nil
			},
		},
		{
			ID: "1726675832",
			Migrate: func(db *gorm.DB) error {
				for _, v := range dbObjects {
					m := db.Migrator()
					indices, err := m.GetIndexes(v)
					if err != nil {
						return err
					}

					for _, z := range indices {
						if isPrim, ok := z.PrimaryKey(); ok && isPrim {
							continue
						}

						if err = m.DropIndex(v, z.Name()); err != nil {
							return err
						}
					}
				}

				return nil
			},
		},
	},
	{
		{
			ID: "1658926619",
			Migrate: func(db *gorm.DB) error {
				err := db.Create(&models.TemplateRepo{
					Name:   "community",
					Url:    "https://github.com/pufferpanel/templates",
					Branch: "v3",
				}).Error
				return err
			},
		},
		{
			ID: "1677250619",
			Migrate: func(db *gorm.DB) error {
				var templates []*models.Template
				err := db.Find(&templates).Error
				if err != nil {
					return err
				}

				for _, v := range templates {
					var rawMap pufferpanel.MetadataType
					err = utils.UnmarshalTo(v.Environment, &rawMap)
					if err != nil {
						logging.Error.Printf("Failed to migrate template %s, template saved off. %s", v.Name, err)
						err = saveToFile("template-"+v.Name+".json", []byte(v.RawValue))
						if err != nil {
							return err
						}
						//return err
						err = db.Delete(&v).Error
						if err != nil {
							return err
						}
					}
					if rawMap.Type == "tty" || rawMap.Type == "standard" {
						rawMap.Type = "host"
						v.Environment = rawMap
						err = db.Save(&v).Error
						if err != nil {
							return err
						}
					}
				}

				return nil
			},
		},
		{
			ID: "permissions-from-v2",
			Migrate: func(db *gorm.DB) error {
				//this is going to be a nightmare
				//go ahead and migrate the table, so that the columns we need are there
				err := db.AutoMigrate(&models.Permissions{})
				if err != nil {
					return err
				}

				if !db.Migrator().HasColumn(&models.Permissions{}, "admin") {
					logging.Info.Printf("No admin column exists, assuming no migration needed")
					return nil
				}

				type permissions struct {
					ID uint `gorm:"primaryKey,autoIncrement" json:"-"`

					//owners of this permission set
					UserId *uint `json:"-"`

					ClientId *uint `json:"-"`

					//if this set is for a server, what server
					ServerIdentifier *string `json:"-"`

					//and here are all the perms we support
					Admin           bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`
					ViewServer      bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`
					CreateServer    bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`
					ViewNodes       bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`
					EditNodes       bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`
					DeployNodes     bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`
					ViewTemplates   bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`
					EditTemplates   bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`
					EditUsers       bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`
					ViewUsers       bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`
					EditServerAdmin bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`
					DeleteServer    bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`
					PanelSettings   bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`

					//these only will exist if tied to a server, and for a user
					EditServerData    bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`
					EditServerUsers   bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`
					InstallServer     bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`
					UpdateServer      bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""` //this is unused currently
					ViewServerConsole bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`
					SendServerConsole bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`
					StopServer        bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`
					StartServer       bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`
					ViewServerStats   bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`
					ViewServerFiles   bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`
					SFTPServer        bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`
					PutServerFiles    bool `gorm:"NOT NULL;DEFAULT:0" json:"-" oneOf:""`
				}

				var allPerms []*permissions
				err = db.Find(&allPerms).Error
				if err != nil {
					return err
				}

				for _, v := range allPerms {
					newPerms := &models.Permissions{
						ID:               v.ID,
						UserId:           v.UserId,
						ClientId:         v.ClientId,
						ServerIdentifier: v.ServerIdentifier,
						Scopes: []*scopes.Scope{
							scopes.ScopeLogin,
							scopes.ScopeSelfEdit,
							scopes.ScopeSelfClients,
						},
					}

					//now... map all the perms to the new scopes
					if v.Admin {
						newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeAdmin)
					}

					if v.CreateServer {
						newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeServerCreate)
					}

					if v.ViewNodes {
						newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeNodesView)
					}
					if v.EditNodes {
						newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeNodesCreate)
						newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeNodesDelete)
						newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeNodesEdit)
					}
					if v.DeployNodes {
						newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeNodesDeploy)
					}

					if v.ViewTemplates {
						newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeTemplatesView)
					}
					if v.EditTemplates {
						newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeTemplatesLocalEdit)
						newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeTemplatesRepoCreate)
						newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeTemplatesRepoDelete)
					}

					if v.EditUsers {
						newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeUserInfoEdit)
						newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeUserPermsEdit)
					}
					if v.ViewUsers {
						newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeUserInfoSearch)
						newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeUserInfoView)
						newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeUserPermsView)
					}

					if v.PanelSettings {
						newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeSettingsEdit)
					}

					if v.ServerIdentifier != nil && *v.ServerIdentifier != "" {
						newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeServerClientView)
						newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeServerClientEdit)
						newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeServerClientCreate)
						newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeServerClientDelete)
						newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeServerStatus)

						if v.EditServerData {
							newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeServerEditData)
						}
						if v.EditServerUsers {
							newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeServerUserCreate)
							newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeServerUserEdit)
							newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeServerUserDelete)
							newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeServerUserView)
						}

						if v.InstallServer {
							newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeServerInstall)
						}
						if v.ViewServerConsole {
							newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeServerConsole)
						}
						if v.SendServerConsole {
							newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeServerSendCommand)
						}

						if v.StartServer {
							newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeServerStart)
						}
						if v.StopServer {
							newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeServerStop)
							newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeServerKill)
						}

						if v.ViewServerStats {
							newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeServerStats)
						}

						if v.SFTPServer {
							newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeServerSftp)
						}
						if v.ViewServerFiles {
							newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeServerFileView)
						}
						if v.PutServerFiles {
							newPerms.Scopes = scopes.AddScope(newPerms.Scopes, scopes.ScopeServerFileEdit)
						}
					}

					err = db.Table("permissions").Save(newPerms).Error
					if err != nil {
						return err
					}
				}

				//now... nuke the old columns
				p := &permissions{}
				for _, v := range []string{"Admin", "ViewServer", "CreateServer", "ViewNodes", "EditNodes",
					"DeployNodes", "ViewTemplates", "EditTemplates", "EditUsers", "ViewUsers", "EditServerAdmin",
					"DeleteServer", "PanelSettings", "EditServerData", "EditServerUsers", "InstallServer",
					"UpdateServer", "ViewServerConsole", "SendServerConsole", "StopServer", "StartServer",
					"ViewServerStats", "ViewServerFiles", "SFTPServer", "PutServerFiles",
				} {
					err = db.Migrator().DropColumn(p, v)
					if err != nil {
						return err
					}
				}

				return nil
			},
		},
		{
			ID:      "fugu-1765800000-server-id-indexes",
			Migrate: addServerIdIndexes,
		},
		{
			ID:      "fugu-identity-20261215-nickname-slug-images",
			Migrate: addIdentityColumns,
		},
		{
			ID:      "fugu-automations-20261215-tables",
			Migrate: addAutomationTables,
		},
		{
			ID:      "fugu-beaconlabs-20261215-settings",
			Migrate: createBeaconLabsSettings,
		},
		{
			// Fugu: scheduled backups (backup targets, policies and job history)
			ID: "fugu-backups-20261215-tables",
			Migrate: func(db *gorm.DB) error {
				return db.AutoMigrate(&models.BackupTarget{}, &models.BackupPolicy{}, &models.BackupJob{})
			},
		},
		{
			ID:      "fugu-profile-avatars-20261215",
			Migrate: createUserAvatars,
			Rollback: func(db *gorm.DB) error {
				return db.Migrator().DropTable(&models.UserAvatar{})
			},
		},
		{
			// Fugu 0.2.0: Minecraft network screen and restic backups (docs/features/network.md)
			ID:      "fugu-network-20261216-tables",
			Migrate: createNetworkTables,
		},
		{
			// Fugu 0.2.0: restic schedule, retention, allowed roots, flags and run results
			ID:      "fugu-restic-20261216-profile-columns",
			Migrate: addResticColumns,
		},
		{
			// Fugu 0.2.x: extra addresses per node for mapping and writing proxy entries
			ID:      "fugu-network-20261216-node-addresses",
			Migrate: createNodeAddresses,
			Rollback: func(db *gorm.DB) error {
				return db.Migrator().DropTable(&models.NetworkNodeAddress{})
			},
		},
		{
			// Fugu 0.2.x: servers excluded from the network screen (network_members.excluded)
			ID:      "fugu-network-20261216-member-excluded",
			Migrate: addNetworkMemberColumns,
		},
		{
			// Fugu 0.2.x: paused teardown of temporary servers (network_members.teardown_paused) and finalized
			// jobs (network_jobs.finalized_at)
			ID: "fugu-network-20261217-temporary-finalize",
			Migrate: func(db *gorm.DB) error {
				if err := addNetworkMemberColumns(db); err != nil {
					return err
				}
				return addNetworkJobColumns(db)
			},
		},
		{
			// Fugu 0.2.x: blueprint inputs and variables a server was spun up with (network_members.spin_up_args)
			ID:      "fugu-network-20261216-member-spinup-args",
			Migrate: addNetworkMemberSpinUpColumns,
		},
		{
			// Fugu 0.2.x: remembered plugin catalog mappings (plugin resolution and one-shot updates)
			ID:      "fugu-network-20261216-plugin-mappings",
			Migrate: createPluginMappings,
			Rollback: func(db *gorm.DB) error {
				return db.Migrator().DropTable(&models.NetworkPluginMapping{})
			},
		},
		{
			// Fugu 0.2.x: the server Software tab scopes for existing server owners (docs/features/server-software.md)
			ID:      "fugu-software-20261218-owner-scopes",
			Migrate: grantServerSoftwareScopes,
		},
		{
			// Fugu 0.2.x: access to a server shared for a limited time (docs/features/server-access.md)
			ID:      "fugu-access-20261218-expiry",
			Migrate: createServerAccessExpiries,
			Rollback: func(db *gorm.DB) error {
				return db.Migrator().DropTable(&models.ServerAccessExpiry{})
			},
		},
		{
			// Fugu 0.3.x: per-user backup limits on a server (docs/features/server-access.md)
			ID:      "fugu-limits-20261218-backups",
			Migrate: createBackupLimits,
			Rollback: func(db *gorm.DB) error {
				return db.Migrator().DropTable(&models.ServerUserLimit{}, &models.BackupOwner{})
			},
		},
		{
			// Fugu 0.3.x: moving servers between nodes (docs/features/server-move.md)
			ID:      "fugu-moves-20261220-table",
			Migrate: createServerMoves,
			Rollback: func(db *gorm.DB) error {
				return db.Migrator().DropTable(&models.ServerMove{})
			},
		},
	},
}

// createServerMoves creates the history of server moves.
func createServerMoves(db *gorm.DB) error {
	m := db.Migrator()
	if m.HasTable(&models.ServerMove{}) {
		return nil
	}
	return m.CreateTable(&models.ServerMove{})
}

// createBackupLimits creates the tables of per-user backup limits and backup owners.
func createBackupLimits(db *gorm.DB) error {
	m := db.Migrator()
	for _, t := range []interface{}{&models.ServerUserLimit{}, &models.BackupOwner{}} {
		if m.HasTable(t) {
			continue
		}
		if err := m.CreateTable(t); err != nil {
			return err
		}
	}
	return nil
}

// createServerAccessExpiries creates the table of time-limited server access.
func createServerAccessExpiries(db *gorm.DB) error {
	m := db.Migrator()
	if m.HasTable(&models.ServerAccessExpiry{}) {
		return nil
	}
	return m.CreateTable(&models.ServerAccessExpiry{})
}
