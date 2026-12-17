// Package seed fills a Fugu (PufferPanel) installation with demo data.
//
// Everything is created through the regular models and services (and the
// daemon's server loader for the on-disk server definitions), so the result is
// exactly what the panel would have produced if a human had clicked through
// the UI. Seeding is idempotent: records that already exist are left alone,
// only missing ones are created and demo permissions are (re)applied.
//
// This package is meant for local demo/test instances only. The CLI wrapper
// (cmd/demo.go) refuses to run it unless explicitly told that this is a demo.
package seed

import (
	"bytes"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/files"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/servers"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/spf13/cast"
	"gorm.io/gorm"
)

// EnvVar is the environment variable that marks an installation as a demo.
const EnvVar = "FUGU_DEMO"

// DefaultPassword is the password every seeded demo account gets.
const DefaultPassword = "fugudemo"

// DemoClientID and DemoClientSecret are the credentials of the OAuth2 client
// seeded for the admin account, handy for poking at the API with curl.
// DemoClientSecret is only used with the default password, see ClientSecret.
const (
	DemoClientID     = "fugu-demo-admin"
	DemoClientSecret = "fugu-demo-secret"
)

// ClientSecret returns the secret of the demo OAuth2 client for the given demo
// password. With the default password it is the documented DemoClientSecret;
// whoever picks their own password (for example to expose a demo) also gets an
// API client secret that is not public knowledge: the password itself.
func ClientSecret(password string) string {
	if password == "" || password == DefaultPassword {
		return DemoClientSecret
	}
	return password
}

// scriptPlaceholder is replaced with the JSON-encoded fake server script.
const scriptPlaceholder = `"@@FUGU_DEMO_SCRIPT@@"`

//go:embed templates/*.json
var templateFiles embed.FS

//go:embed scripts/fake-server.sh
var fakeServerScript string

// contentFiles holds example files for the server folders, one folder per
// demo server identifier (files/<server id>/...).
//
//go:embed all:files
var contentFiles embed.FS

// FakeServerScript returns the raw (un-templated) demo game server script.
func FakeServerScript() string {
	return fakeServerScript
}

// Options controls what gets seeded.
type Options struct {
	// Password for all demo accounts. Defaults to DefaultPassword.
	Password string
	// SkipServerFiles disables writing server definitions to the daemon's
	// servers folder (only database rows are created). Set this when the
	// daemon is not running on this host.
	SkipServerFiles bool
}

// Counter tracks how many records of a kind were created vs already present.
type Counter struct {
	Created  int
	Existing int
}

func (c *Counter) add(created bool) {
	if created {
		c.Created++
	} else {
		c.Existing++
	}
}

// Result summarises a seeding run.
type Result struct {
	Users       Counter
	Templates   Counter
	Nodes       Counter
	Servers     Counter
	ServerFiles Counter
	// ContentFiles counts the example files (and generated jars) placed in server folders.
	ContentFiles Counter
	Clients      Counter
}

// DemoUser describes a seeded account.
type DemoUser struct {
	Username string
	Email    string
	// Role is a human-readable description, printed by the CLI.
	Role string
	// Global scopes (server identifier = nil).
	Scopes []*scopes.Scope
}

// DemoServer describes a seeded server.
type DemoServer struct {
	ID        string
	Name      string
	Template  string
	AutoStart bool
	Variables map[string]interface{}
	// Users maps a username to the server scopes they get on this server.
	Users map[string][]*scopes.Scope
}

var (
	// full server access, the same set the panel grants users added at server creation
	serverOwnerScopes = []*scopes.Scope{
		scopes.ScopeServerView,
		scopes.ScopeServerViewData,
		scopes.ScopeServerEditData,
		scopes.ScopeServerEditFlags,
		scopes.ScopeServerEditName,
		scopes.ScopeServerClientView,
		scopes.ScopeServerClientEdit,
		scopes.ScopeServerClientCreate,
		scopes.ScopeServerClientDelete,
		scopes.ScopeServerUserView,
		scopes.ScopeServerUserCreate,
		scopes.ScopeServerUserEdit,
		scopes.ScopeServerUserDelete,
		scopes.ScopeServerTaskView,
		scopes.ScopeServerTaskRun,
		scopes.ScopeServerTaskCreate,
		scopes.ScopeServerTaskDelete,
		scopes.ScopeServerReload,
		scopes.ScopeServerStart,
		scopes.ScopeServerStop,
		scopes.ScopeServerKill,
		scopes.ScopeServerInstall,
		scopes.ScopeServerFileView,
		scopes.ScopeServerFileEdit,
		scopes.ScopeServerSftp,
		scopes.ScopeServerConsole,
		scopes.ScopeServerSendCommand,
		scopes.ScopeServerStats,
		scopes.ScopeServerStatus,
	}
	// can operate the server but not change its configuration
	serverModeratorScopes = []*scopes.Scope{
		scopes.ScopeServerView,
		scopes.ScopeServerConsole,
		scopes.ScopeServerSendCommand,
		scopes.ScopeServerStart,
		scopes.ScopeServerStop,
		scopes.ScopeServerStats,
		scopes.ScopeServerStatus,
		scopes.ScopeServerFileView,
	}
	// read-only console access
	serverViewerScopes = []*scopes.Scope{
		scopes.ScopeServerView,
		scopes.ScopeServerConsole,
		scopes.ScopeServerStats,
		scopes.ScopeServerStatus,
	}
)

// Users returns the demo accounts.
func Users() []DemoUser {
	return []DemoUser{
		{
			Username: "admin",
			Email:    "admin@fugu.local",
			Role:     "panel administrator",
			Scopes:   []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeAdmin},
		},
		{
			Username: "operator",
			Email:    "operator@fugu.local",
			Role:     "can create servers, owns most demo servers",
			Scopes: []*scopes.Scope{
				scopes.ScopeLogin, scopes.ScopeSelfEdit, scopes.ScopeSelfClients,
				scopes.ScopeServerCreate, scopes.ScopeTemplatesView, scopes.ScopeNodesView,
				scopes.ScopeUserInfoSearch,
			},
		},
		{
			Username: "moderator",
			Email:    "moderator@fugu.local",
			Role:     "can start/stop and use the console of one server",
			Scopes:   []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeSelfEdit},
		},
		{
			Username: "player",
			Email:    "player@fugu.local",
			Role:     "read-only console on two servers",
			Scopes:   []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeSelfEdit},
		},
		{
			Username: "newbie",
			Email:    "newbie@fugu.local",
			Role:     "can log in, has no servers",
			Scopes:   []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeSelfEdit},
		},
	}
}

// Servers returns the demo servers.
func Servers() []DemoServer {
	return []DemoServer{
		{
			ID:        "demo-lobby",
			Name:      "Reef Lobby",
			Template:  "fugu-demo-game",
			AutoStart: true,
			Variables: map[string]interface{}{"motd": "Welcome to the Fugu lobby!", "maxplayers": 6, "world": "lobby", "port": 27015},
			Users: map[string][]*scopes.Scope{
				"operator": serverOwnerScopes,
				"player":   serverViewerScopes,
			},
		},
		{
			ID:        "demo-survival",
			Name:      "Pufferfish Survival",
			Template:  "fugu-demo-game",
			AutoStart: true,
			Variables: map[string]interface{}{"motd": "Hardcore pufferfish survival", "maxplayers": 10, "world": "deep-reef", "port": 27016},
			Users: map[string][]*scopes.Scope{
				"operator":  serverOwnerScopes,
				"moderator": serverModeratorScopes,
				"player":    serverViewerScopes,
			},
		},
		{
			ID:        "demo-creative",
			Name:      "Creative Sandbox",
			Template:  "fugu-demo-game",
			AutoStart: false,
			Variables: map[string]interface{}{"motd": "Build whatever you like", "maxplayers": 4, "world": "sandbox", "port": 27017},
			Users: map[string][]*scopes.Scope{
				"operator": serverOwnerScopes,
			},
		},
		{
			ID:        "demo-crashy",
			Name:      "Crashy McCrashface",
			Template:  "fugu-demo-crashy",
			AutoStart: false,
			Variables: map[string]interface{}{"world": "unstable", "port": 27018},
			Users: map[string][]*scopes.Scope{
				"operator": serverOwnerScopes,
			},
		},
		{
			ID:        "demo-minecraft",
			Name:      "Vanilla Minecraft",
			Template:  "minecraft-java",
			AutoStart: false,
			Variables: map[string]interface{}{"motd": "Not installed: needs downloads", "port": 25565},
			Users: map[string][]*scopes.Scope{
				"operator": serverOwnerScopes,
			},
		},
		{
			ID:        NetworkProxyID,
			Name:      "Network Proxy",
			Template:  "minecraft-java",
			AutoStart: false,
			Variables: map[string]interface{}{"motd": "Fugu demo network", "eula": true, "port": 25577},
			Users: map[string][]*scopes.Scope{
				"operator": serverOwnerScopes,
			},
		},
		{
			ID:        NetworkLobbyID,
			Name:      "Network Lobby",
			Template:  "minecraft-java",
			AutoStart: false,
			Variables: map[string]interface{}{"motd": "Fugu network lobby", "eula": true, "port": 25566},
			Users: map[string][]*scopes.Scope{
				"operator": serverOwnerScopes,
			},
		},
		{
			ID:        NetworkSurvivalID,
			Name:      "Network Survival",
			Template:  "minecraft-java",
			AutoStart: false,
			Variables: map[string]interface{}{"motd": "Fugu network survival", "eula": true, "port": 25567},
			Users: map[string][]*scopes.Scope{
				"operator": serverOwnerScopes,
			},
		},
		{
			ID:        NetworkEventID,
			Name:      "Build Event",
			Template:  "minecraft-java",
			AutoStart: false,
			Variables: map[string]interface{}{"motd": "Build event (temporary)", "eula": true, "port": 25568},
			Users: map[string][]*scopes.Scope{
				"operator": serverOwnerScopes,
				// shared for a limited time, see seedAccessExpiry
				"player": {scopes.ScopeServerView, scopes.ScopeServerConsole, scopes.ScopeServerStatus},
			},
		},
		{
			ID:        "demo-terraria",
			Name:      "Terraria Night",
			Template:  "terraria",
			AutoStart: false,
			Variables: map[string]interface{}{"worldname": "Night", "port": 7777},
		},
	}
}

// DemoRemoteNode is an extra node that points nowhere, so the node list shows
// what an unreachable node looks like. No servers are placed on it.
func DemoRemoteNode() *models.Node {
	return &models.Node{
		Name:        "Remote node (offline demo)",
		PublicHost:  "remote.fugu.invalid",
		PrivateHost: "remote.fugu.invalid",
		PublicPort:  8080,
		PrivatePort: 8080,
		SFTPPort:    5657,
		// node secrets authenticate a node's daemon to the panel, never use a well-known one
		Secret: randomHex(16),
	}
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// LoadTemplates returns the bundled demo templates, keyed by name.
func LoadTemplates() (map[string]*models.Template, error) {
	entries, err := templateFiles.ReadDir("templates")
	if err != nil {
		return nil, err
	}

	scriptJSON, err := json.Marshal(fakeServerScript)
	if err != nil {
		return nil, err
	}

	result := make(map[string]*models.Template, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := templateFiles.ReadFile(path.Join("templates", e.Name()))
		if err != nil {
			return nil, err
		}
		raw = bytes.Replace(raw, []byte(scriptPlaceholder), scriptJSON, -1)

		name := strings.TrimSuffix(e.Name(), ".json")
		tmpl := &models.Template{Name: name}
		if err = json.Unmarshal(raw, &tmpl.Server); err != nil {
			return nil, fmt.Errorf("template %s: %w", name, err)
		}
		tmpl.Readme = fmt.Sprintf("# %s\n\nSeeded by `fugu demo seed`. Part of the Fugu demo data set.\n", tmpl.Display)
		result[name] = tmpl
	}
	return result, nil
}

// Run seeds the database (and, unless disabled, the daemon's server folder).
// It is safe to call repeatedly.
func Run(db *gorm.DB, opts Options) (*Result, error) {
	if opts.Password == "" {
		opts.Password = DefaultPassword
	}

	templates, err := LoadTemplates()
	if err != nil {
		return nil, err
	}

	res := &Result{}

	err = db.Transaction(func(tx *gorm.DB) error {
		if err := checkDemoDatabase(tx); err != nil {
			return err
		}
		users, err := seedUsers(tx, opts.Password, res)
		if err != nil {
			return err
		}
		if err = seedTemplates(tx, templates, res); err != nil {
			return err
		}
		if err = seedNode(tx, res); err != nil {
			return err
		}
		if err = seedServers(tx, templates, users, res); err != nil {
			return err
		}
		if err = seedNetwork(tx, time.Now()); err != nil {
			return err
		}
		if err = seedAccessExpiry(tx, users["player"], time.Now()); err != nil {
			return err
		}
		return seedClient(tx, users["admin"], ClientSecret(opts.Password), res)
	})
	if err != nil {
		return nil, err
	}

	if !opts.SkipServerFiles {
		if err = seedServerFiles(templates, res); err != nil {
			return res, err
		}
	}

	return res, nil
}

func seedUsers(tx *gorm.DB, password string, res *Result) (map[string]*models.User, error) {
	us := &services.User{DB: tx}
	ps := &services.Permission{DB: tx}
	out := make(map[string]*models.User)

	for _, du := range Users() {
		user, err := us.GetByEmail(du.Email)
		created := false
		if errors.Is(err, gorm.ErrRecordNotFound) {
			user = &models.User{Username: du.Username, Email: du.Email}
			if err = user.SetPassword(password); err != nil {
				return nil, err
			}
			if err = us.Create(user); err != nil {
				return nil, fmt.Errorf("creating user %s: %w", du.Username, err)
			}
			created = true
		} else if err != nil {
			return nil, err
		}
		res.Users.add(created)
		out[du.Username] = user

		perms, err := ps.GetForUserAndServer(user.ID, "")
		if err != nil {
			return nil, err
		}
		for _, s := range du.Scopes {
			perms.Scopes = scopes.AddScope(perms.Scopes, s)
		}
		if err = ps.UpdatePermissions(perms); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func seedTemplates(tx *gorm.DB, templates map[string]*models.Template, res *Result) error {
	ts := &services.Template{DB: tx}
	for _, name := range sortedKeys(templates) {
		_, err := ts.Get(ts.GetLocalRepoId(), name)
		if err == nil {
			res.Templates.add(false)
			continue
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		// save a copy, BeforeSave/AfterFind mutate the model
		tmpl := *templates[name]
		if err = ts.Save(&tmpl); err != nil {
			return fmt.Errorf("saving template %s: %w", name, err)
		}
		res.Templates.add(true)
	}
	return nil
}

func seedNode(tx *gorm.DB, res *Result) error {
	node := DemoRemoteNode()
	var count int64
	if err := tx.Model(&models.Node{}).Where("name = ?", node.Name).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		res.Nodes.add(false)
		return nil
	}
	ns := &services.Node{DB: tx}
	if err := ns.Create(node); err != nil {
		return fmt.Errorf("creating demo node: %w", err)
	}
	res.Nodes.add(true)
	return nil
}

func seedServers(tx *gorm.DB, templates map[string]*models.Template, users map[string]*models.User, res *Result) error {
	ss := &services.Server{DB: tx}
	ps := &services.Permission{DB: tx}

	for _, ds := range Servers() {
		tmpl, ok := templates[ds.Template]
		if !ok {
			return fmt.Errorf("server %s references unknown template %s", ds.ID, ds.Template)
		}

		_, err := ss.Get(ds.ID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			ip := cast.ToString(variableValue(tmpl, ds, "ip", "0.0.0.0"))
			port := cast.ToUint16(variableValue(tmpl, ds, "port", 0))
			model := &models.Server{
				Name:       ds.Name,
				Identifier: ds.ID,
				NodeID:     models.LocalNode.ID,
				Node:       *models.LocalNode,
				IP:         ip,
				Port:       port,
				Type:       tmpl.Type.Type,
			}
			if err = ss.Create(model); err != nil {
				return fmt.Errorf("creating server %s: %w", ds.ID, err)
			}
			res.Servers.add(true)
		} else if err != nil {
			return err
		} else {
			res.Servers.add(false)
		}

		for _, username := range sortedKeys(ds.Users) {
			user, ok := users[username]
			if !ok {
				return fmt.Errorf("server %s references unknown user %s", ds.ID, username)
			}
			perms, err := ps.GetForUserAndServer(user.ID, ds.ID)
			if err != nil {
				return err
			}
			for _, s := range ds.Users[username] {
				perms.Scopes = scopes.AddScope(perms.Scopes, s)
			}
			if err = ps.UpdatePermissions(perms); err != nil {
				return err
			}
		}
	}
	return nil
}

func seedClient(tx *gorm.DB, admin *models.User, secret string, res *Result) error {
	if admin == nil {
		return errors.New("admin user missing")
	}
	os2 := &services.OAuth2{DB: tx}
	_, err := os2.Get(DemoClientID)
	if err == nil {
		res.Clients.add(false)
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	client := &models.Client{
		ClientId:    DemoClientID,
		UserId:      admin.ID,
		Name:        "Fugu demo API client",
		Description: "Seeded by fugu demo seed. Use with grant_type=client_credentials.",
	}
	if err = client.SetClientSecret(secret); err != nil {
		return err
	}
	if err = os2.Create(client); err != nil {
		return err
	}
	res.Clients.add(true)
	return nil
}

// seedServerFiles writes the daemon-side server definitions, the same way the
// daemon does when the panel asks it to create a server.
func seedServerFiles(templates map[string]*models.Template, res *Result) error {
	folder := config.ServersFolder.Value()
	// same folders `fugu run` creates on startup; seeding usually runs before it
	for _, dir := range []string{folder, config.BinariesFolder.Value(), config.CacheFolder.Value()} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
	}
	if files.ServerFS == nil {
		if err := files.InitSharedFileSystems(); err != nil {
			return err
		}
	}

	for _, ds := range Servers() {
		if _, err := os.Stat(filepath.Join(folder, ds.ID+".json")); err == nil {
			res.ServerFiles.add(false)
			continue
		}

		def, err := Definition(templates[ds.Template], ds)
		if err != nil {
			return err
		}

		data, err := json.Marshal(def)
		if err != nil {
			return err
		}
		prg := servers.CreateProgram()
		if err = json.Unmarshal(data, prg); err != nil {
			return err
		}
		prg.Identifier = ds.ID

		srv, err := servers.Create(prg)
		if err != nil {
			return fmt.Errorf("creating server files for %s: %w", ds.ID, err)
		}
		// example files only go into freshly created servers, so files a user
		// deleted from an existing demo server do not come back on restart
		if err = writeContentFiles(filepath.Join(folder, ds.ID), ds.ID, &res.ContentFiles); err != nil {
			return fmt.Errorf("writing example files for %s: %w", ds.ID, err)
		}
		if err = writeNetworkJars(filepath.Join(folder, ds.ID), ds.ID, &res.ContentFiles); err != nil {
			return fmt.Errorf("writing jars for %s: %w", ds.ID, err)
		}
		// the CLI does not run servers, release what Load() started
		if srv.Scheduler != nil {
			srv.Scheduler.Stop()
		}
		if fileServer := srv.GetFileServer(); fileServer != nil {
			_ = fileServer.Close()
		}
		res.ServerFiles.add(true)
	}
	return nil
}

// ContentFiles lists the example files seeded into a server's folder, as
// slash-separated paths relative to that folder.
func ContentFiles(serverID string) ([]string, error) {
	var out []string
	root := path.Join("files", serverID)
	if _, err := contentFiles.ReadDir(root); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	err := fs.WalkDir(contentFiles, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		out = append(out, strings.TrimPrefix(p, root+"/"))
		return nil
	})
	return out, err
}

// writeContentFiles copies the example files of a demo server into dir.
// Files that already exist are left untouched.
func writeContentFiles(dir, serverID string, counter *Counter) error {
	names, err := ContentFiles(serverID)
	if err != nil {
		return err
	}
	for _, name := range names {
		target := filepath.Join(dir, filepath.FromSlash(name))
		if _, err = os.Lstat(target); err == nil {
			counter.add(false)
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		data, err := contentFiles.ReadFile(path.Join("files", serverID, name))
		if err != nil {
			return err
		}
		if err = os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		if err = os.WriteFile(target, data, 0644); err != nil {
			return err
		}
		counter.add(true)
	}
	return nil
}

// Definition builds the daemon server definition for a demo server from its template.
func Definition(tmpl *models.Template, ds DemoServer) (*pufferpanel.Server, error) {
	if tmpl == nil {
		return nil, fmt.Errorf("server %s: unknown template %s", ds.ID, ds.Template)
	}
	// deep copy through JSON so the shared template is never mutated
	data, err := json.Marshal(&tmpl.Server)
	if err != nil {
		return nil, err
	}
	def := &pufferpanel.Server{}
	if err = json.Unmarshal(data, def); err != nil {
		return nil, err
	}

	def.Identifier = ds.ID
	def.Execution.AutoStart = ds.AutoStart
	for _, k := range sortedKeys(ds.Variables) {
		v, ok := def.Variables[k]
		if !ok {
			return nil, fmt.Errorf("server %s: template %s has no variable %s", ds.ID, ds.Template, k)
		}
		if err = v.SetValue(ds.Variables[k]); err != nil {
			return nil, fmt.Errorf("server %s: variable %s: %w", ds.ID, k, err)
		}
		def.Variables[k] = v
	}
	return def, nil
}

func variableValue(tmpl *models.Template, ds DemoServer, key string, def interface{}) interface{} {
	if v, ok := ds.Variables[key]; ok {
		return v
	}
	if v, ok := tmpl.Variables[key]; ok && v.Value != nil {
		return v.Value
	}
	return def
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}

// ErrNotDemoDatabase is returned by Run when the database holds accounts or
// servers that the seeder did not create, i.e. it belongs to a real installation.
var ErrNotDemoDatabase = errors.New("refusing to seed demo data: the database holds accounts or servers that are not demo data, this looks like a real installation")

// checkDemoDatabase makes seeding impossible on a database that is in real use,
// whatever flags or environment variables are set: the demo accounts have a
// well-known password and the demo API client acts as an administrator.
// Accepted are a database without accounts and servers of its own, and one that
// was seeded before (the demo API client, which only the seeder creates, exists;
// people trying out the demo may have added accounts and servers since).
func checkDemoDatabase(tx *gorm.DB) error {
	var clients int64
	if err := tx.Model(&models.Client{}).Where("client_id = ?", DemoClientID).Count(&clients).Error; err != nil {
		return err
	}
	if clients > 0 {
		return nil
	}

	var emails []string
	for _, u := range Users() {
		emails = append(emails, u.Email)
	}
	var users int64
	if err := tx.Model(&models.User{}).Where("email NOT IN ?", emails).Count(&users).Error; err != nil {
		return err
	}

	var ids []string
	for _, s := range Servers() {
		ids = append(ids, s.ID)
	}
	var srvs int64
	if err := tx.Model(&models.Server{}).Where("identifier NOT IN ?", ids).Count(&srvs).Error; err != nil {
		return err
	}

	if users > 0 || srvs > 0 {
		return fmt.Errorf("%w (%d other accounts, %d other servers)", ErrNotDemoDatabase, users, srvs)
	}
	return nil
}

// ErrNotDemo is returned by Allowed when seeding was not explicitly permitted.
var ErrNotDemo = errors.New("refusing to seed demo data: this does not look like a demo instance (pass --i-know-this-is-demo or set " + EnvVar + "=1)")

// Allowed reports whether demo seeding may run. It requires either the
// explicit CLI flag or the FUGU_DEMO environment variable set to a true value
// (1, true, yes, on). lookup is usually os.Getenv.
func Allowed(flag bool, lookup func(string) string) error {
	if flag {
		return nil
	}
	if lookup != nil {
		switch strings.ToLower(strings.TrimSpace(lookup(EnvVar))) {
		case "1", "true", "yes", "on":
			return nil
		}
	}
	return ErrNotDemo
}
