package seed

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

var testRoot string

func TestMain(m *testing.M) {
	var err error
	testRoot, err = os.MkdirTemp("", "fugu-demo-seed-")
	if err != nil {
		panic(err)
	}

	_ = config.DatabaseDialect.Set("sqlite3", false)
	_ = config.DatabaseUrl.Set("file:"+filepath.Join(testRoot, "demo.db"), false)
	_ = config.DataRootFolder.Set(testRoot, false)
	_ = config.PanelEnabled.Set(true, false)
	_ = config.DaemonEnabled.Set(true, false)

	// data folders are intentionally not created here: Run must create them,
	// as it does on a fresh demo container before `fugu run` ever started.

	code := m.Run()

	database.Close()
	_ = os.RemoveAll(testRoot)
	os.Exit(code)
}

func openDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := database.GetConnection()
	require.NoError(t, err)
	require.NoError(t, database.Upgrade(db, false))
	return db
}

func count(t *testing.T, db *gorm.DB, model interface{}) int64 {
	t.Helper()
	var c int64
	require.NoError(t, db.Model(model).Count(&c).Error)
	return c
}

func TestRun(t *testing.T) {
	db := openDB(t)

	nUsers := len(Users())
	nServers := len(Servers())
	tmpls, err := LoadTemplates()
	require.NoError(t, err)
	nTemplates := len(tmpls)
	nContent := 0
	for _, ds := range Servers() {
		names, err := ContentFiles(ds.ID)
		require.NoError(t, err)
		nContent += len(names) + len(networkJars(ds.ID))
	}
	require.Greater(t, nContent, 0)

	t.Run("first run creates everything", func(t *testing.T) {
		res, err := Run(db, Options{})
		require.NoError(t, err)

		assert.Equal(t, Counter{Created: nUsers}, res.Users)
		assert.Equal(t, Counter{Created: nTemplates}, res.Templates)
		assert.Equal(t, Counter{Created: 1}, res.Nodes)
		assert.Equal(t, Counter{Created: nServers}, res.Servers)
		assert.Equal(t, Counter{Created: nServers}, res.ServerFiles)
		assert.Equal(t, Counter{Created: nContent}, res.ContentFiles)
		assert.Equal(t, Counter{Created: 1}, res.Clients)

		assert.EqualValues(t, nUsers, count(t, db, &models.User{}))
		assert.EqualValues(t, nTemplates, count(t, db, &models.Template{}))
		assert.EqualValues(t, 1, count(t, db, &models.Node{}))
		assert.EqualValues(t, nServers, count(t, db, &models.Server{}))
		assert.EqualValues(t, 1, count(t, db, &models.Client{}))
	})

	t.Run("second run is a no-op", func(t *testing.T) {
		var permsBefore int64 = count(t, db, &models.Permissions{})

		res, err := Run(db, Options{})
		require.NoError(t, err)

		assert.Equal(t, Counter{Existing: nUsers}, res.Users)
		assert.Equal(t, Counter{Existing: nTemplates}, res.Templates)
		assert.Equal(t, Counter{Existing: 1}, res.Nodes)
		assert.Equal(t, Counter{Existing: nServers}, res.Servers)
		assert.Equal(t, Counter{Existing: nServers}, res.ServerFiles)
		// example files are only written for newly created servers
		assert.Equal(t, Counter{}, res.ContentFiles)
		assert.Equal(t, Counter{Existing: 1}, res.Clients)

		assert.EqualValues(t, nUsers, count(t, db, &models.User{}))
		assert.EqualValues(t, nServers, count(t, db, &models.Server{}))
		assert.EqualValues(t, permsBefore, count(t, db, &models.Permissions{}))
	})

	t.Run("passwords work", func(t *testing.T) {
		us := &services.User{DB: db}
		for _, u := range Users() {
			user, err := us.GetByEmail(u.Email)
			require.NoError(t, err)
			assert.True(t, us.IsValidCredentials(user, DefaultPassword), u.Email)
			assert.False(t, us.IsValidCredentials(user, "wrong-password"), u.Email)
		}
	})

	t.Run("oauth2 client works", func(t *testing.T) {
		os2 := &services.OAuth2{DB: db}
		client, err := os2.Get(DemoClientID)
		require.NoError(t, err)
		assert.True(t, client.ValidateSecret(DemoClientSecret))
		admin, err := (&services.User{DB: db}).GetByEmail("admin@fugu.local")
		require.NoError(t, err)
		assert.Equal(t, admin.ID, client.UserId)
	})

	t.Run("permissions", func(t *testing.T) {
		us := &services.User{DB: db}
		ps := &services.Permission{DB: db}

		tests := []struct {
			user   string
			server string
			scope  *scopes.Scope
			want   bool
		}{
			{"admin", "", scopes.ScopeAdmin, true},
			{"admin", "demo-terraria", scopes.ScopeServerStart, true},
			{"operator", "", scopes.ScopeLogin, true},
			{"operator", "", scopes.ScopeServerCreate, true},
			{"operator", "", scopes.ScopeAdmin, false},
			{"operator", "demo-lobby", scopes.ScopeServerFileEdit, true},
			{"operator", "demo-terraria", scopes.ScopeServerView, false},
			{"moderator", "demo-survival", scopes.ScopeServerStart, true},
			{"moderator", "demo-survival", scopes.ScopeServerSendCommand, true},
			{"moderator", "demo-survival", scopes.ScopeServerFileEdit, false},
			{"moderator", "demo-lobby", scopes.ScopeServerView, false},
			{"player", "demo-lobby", scopes.ScopeServerConsole, true},
			{"player", "demo-survival", scopes.ScopeServerConsole, true},
			{"player", "demo-lobby", scopes.ScopeServerSendCommand, false},
			{"player", "demo-lobby", scopes.ScopeServerStart, false},
			{"player", "demo-creative", scopes.ScopeServerView, false},
			{"newbie", "", scopes.ScopeLogin, true},
			{"newbie", "demo-lobby", scopes.ScopeServerView, false},
		}
		for _, tt := range tests {
			name := tt.user + "/" + tt.server + "/" + tt.scope.String()
			t.Run(name, func(t *testing.T) {
				user, err := us.Get(tt.user)
				require.NoError(t, err)
				got, err := ps.HasPermission(user.ID, tt.server, tt.scope)
				require.NoError(t, err)
				assert.Equal(t, tt.want, got)
			})
		}

		// newbie sees no servers at all
		newbie, err := us.Get("newbie")
		require.NoError(t, err)
		perms, err := ps.GetForUser(newbie.ID)
		require.NoError(t, err)
		for _, p := range perms {
			assert.Nil(t, p.ServerIdentifier)
		}
	})

	t.Run("servers are on the local node", func(t *testing.T) {
		ss := &services.Server{DB: db}
		for _, ds := range Servers() {
			s, err := ss.Get(ds.ID)
			require.NoError(t, err, ds.ID)
			assert.True(t, s.Node.IsLocal(), ds.ID)
			assert.Equal(t, ds.Name, s.Name)
		}
	})

	t.Run("server definitions on disk", func(t *testing.T) {
		runnable := 0
		for _, ds := range Servers() {
			raw, err := os.ReadFile(filepath.Join(config.ServersFolder.Value(), ds.ID+".json"))
			require.NoError(t, err, ds.ID)

			var def map[string]interface{}
			require.NoError(t, json.Unmarshal(raw, &def))
			run := def["run"].(map[string]interface{})
			assert.Equal(t, ds.AutoStart, run["autostart"], ds.ID)
			env := def["environment"].(map[string]interface{})
			// the daemon migrates "standard" to "host" when loading
			assert.Contains(t, []string{"standard", "host"}, env["type"], ds.ID)

			if strings.HasPrefix(ds.Template, "fugu-demo") {
				runnable++
				assert.Contains(t, string(raw), "fugu-demo-server.sh")
			}

			info, err := os.Stat(filepath.Join(config.ServersFolder.Value(), ds.ID))
			require.NoError(t, err)
			assert.True(t, info.IsDir())
		}
		assert.GreaterOrEqual(t, runnable, 3, "at least 3 demo servers must run without downloads")
	})

	t.Run("example files in server folders", func(t *testing.T) {
		withFiles := 0
		for _, ds := range Servers() {
			names, err := ContentFiles(ds.ID)
			require.NoError(t, err)
			if len(names) > 0 {
				withFiles++
			}
			for _, name := range names {
				got, err := os.ReadFile(filepath.Join(config.ServersFolder.Value(), ds.ID, filepath.FromSlash(name)))
				require.NoError(t, err, ds.ID+"/"+name)
				want, err := contentFiles.ReadFile("files/" + ds.ID + "/" + name)
				require.NoError(t, err)
				assert.Equal(t, string(want), string(got), ds.ID+"/"+name)
			}
		}
		assert.Equal(t, len(Servers()), withFiles, "every demo server gets example files")

		survival, err := ContentFiles("demo-survival")
		require.NoError(t, err)
		assert.Contains(t, survival, "logs/latest.log")
		assert.Contains(t, survival, "plugins/ReefGuard/config.yml")
	})
}

func TestContentFilesOnlyForKnownServers(t *testing.T) {
	entries, err := contentFiles.ReadDir("files")
	require.NoError(t, err)
	known := map[string]bool{}
	for _, ds := range Servers() {
		known[ds.ID] = true
	}
	for _, e := range entries {
		assert.True(t, e.IsDir(), e.Name())
		assert.True(t, known[e.Name()], "files/%s does not belong to a demo server", e.Name())
	}

	names, err := ContentFiles("no-such-server")
	require.NoError(t, err)
	assert.Empty(t, names)
}

func TestWriteContentFilesKeepsExistingFiles(t *testing.T) {
	dir := t.TempDir()
	custom := filepath.Join(dir, "server.properties")
	require.NoError(t, os.WriteFile(custom, []byte("motd=mine\n"), 0644))

	var c Counter
	require.NoError(t, writeContentFiles(dir, "demo-lobby", &c))

	names, err := ContentFiles("demo-lobby")
	require.NoError(t, err)
	assert.Equal(t, Counter{Created: len(names) - 1, Existing: 1}, c)

	got, err := os.ReadFile(custom)
	require.NoError(t, err)
	assert.Equal(t, "motd=mine\n", string(got))
	_, err = os.Stat(filepath.Join(dir, "plugins", "ReefGuard", "config.yml"))
	assert.NoError(t, err, "nested folders are created")
}

func TestAllowed(t *testing.T) {
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == EnvVar {
				return v
			}
			return ""
		}
	}
	tests := []struct {
		name   string
		flag   bool
		lookup func(string) string
		ok     bool
	}{
		{"nothing set", false, env(""), false},
		{"nil lookup", false, nil, false},
		{"flag", true, env(""), true},
		{"env 1", false, env("1"), true},
		{"env true", false, env("TRUE"), true},
		{"env yes with spaces", false, env(" yes "), true},
		{"env 0", false, env("0"), false},
		{"env garbage", false, env("production"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Allowed(tt.flag, tt.lookup)
			if tt.ok {
				assert.NoError(t, err)
			} else {
				assert.ErrorIs(t, err, ErrNotDemo)
			}
		})
	}
}

func TestDefinition(t *testing.T) {
	tmpls, err := LoadTemplates()
	require.NoError(t, err)

	for _, ds := range Servers() {
		t.Run(ds.ID, func(t *testing.T) {
			def, err := Definition(tmpls[ds.Template], ds)
			require.NoError(t, err)
			assert.Equal(t, ds.ID, def.Identifier)
			assert.Equal(t, ds.AutoStart, def.Execution.AutoStart)
			for k, v := range ds.Variables {
				assert.EqualValues(t, v, def.Variables[k].Value, k)
			}
		})
	}

	t.Run("does not mutate template", func(t *testing.T) {
		tmpl := tmpls["fugu-demo-game"]
		before := tmpl.Variables["motd"].Value
		_, err := Definition(tmpl, DemoServer{ID: "x", Template: "fugu-demo-game", Variables: map[string]interface{}{"motd": "changed"}})
		require.NoError(t, err)
		assert.Equal(t, before, tmpl.Variables["motd"].Value)
	})

	t.Run("unknown variable", func(t *testing.T) {
		_, err := Definition(tmpls["fugu-demo-game"], DemoServer{ID: "x", Template: "fugu-demo-game", Variables: map[string]interface{}{"nope": 1}})
		assert.Error(t, err)
	})

	t.Run("unknown template", func(t *testing.T) {
		_, err := Definition(nil, DemoServer{ID: "x", Template: "missing"})
		assert.Error(t, err)
	})
}

func TestLoadTemplatesInjectsScript(t *testing.T) {
	tmpls, err := LoadTemplates()
	require.NoError(t, err)
	for _, name := range []string{"fugu-demo-game", "fugu-demo-crashy"} {
		tmpl, ok := tmpls[name]
		require.True(t, ok, name)
		require.Len(t, tmpl.Execution.PreExecution, 1)
		pre := tmpl.Execution.PreExecution[0]
		assert.Equal(t, "writefile", pre.Type)
		assert.Equal(t, FakeServerScript(), pre.Metadata["text"])
		assert.Equal(t, "standard", tmpl.Environment.Type)
	}
	assert.Equal(t, "3", tmpls["fugu-demo-crashy"].Execution.EnvironmentVariables["FUGU_DEMO_CRASH_AFTER"])
}

// renderScript substitutes the template tokens the way the writefile operation does.
func renderScript(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	script := strings.NewReplacer("${motd}", "hello reef", "${maxplayers}", "5", "${world}", "testworld").Replace(FakeServerScript())
	p := filepath.Join(dir, "fugu-demo-server.sh")
	require.NoError(t, os.WriteFile(p, []byte(script), 0644))
	return p
}

func TestFakeServerScript(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}

	tests := []struct {
		name     string
		stdin    string
		env      []string
		wantCode int
		want     []string
	}{
		{
			name:     "startup and stop",
			stdin:    "stop\n",
			want:     []string{"MOTD: hello reef", `Preparing level "testworld"`, "Done! For help", "Closing Server"},
			wantCode: 0,
		},
		{
			name:     "list help say tps unknown",
			stdin:    "help\nlist\nsay hi there\ntps\nfoo\nkick Nobody\nstop\n",
			want:     []string{"Available commands", "There are 0 of a max of 5 players online", "[Server] hi there", "TPS from last", "Unknown command", "No player was found: Nobody"},
			wantCode: 0,
		},
		{
			name:     "crash command",
			stdin:    "crash\n",
			want:     []string{"OutOfMemoryError"},
			wantCode: 1,
		},
		{
			name:     "crash after ticks",
			stdin:    "",
			env:      []string{"FUGU_DEMO_TICK=0.1", "FUGU_DEMO_CRASH_AFTER=2"},
			want:     []string{"OutOfMemoryError"},
			wantCode: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := renderScript(t)
			cmd := exec.Command("bash", p)
			cmd.Stdin = strings.NewReader(tt.stdin)
			cmd.Env = append(os.Environ(), tt.env...)

			done := make(chan struct{})
			var out []byte
			var runErr error
			go func() {
				out, runErr = cmd.CombinedOutput()
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(20 * time.Second):
				_ = cmd.Process.Kill()
				t.Fatal("script did not exit")
			}

			code := 0
			if exitErr, ok := runErr.(*exec.ExitError); ok {
				code = exitErr.ExitCode()
			} else {
				require.NoError(t, runErr)
			}
			assert.Equal(t, tt.wantCode, code, string(out))
			for _, w := range tt.want {
				assert.Contains(t, string(out), w)
			}
		})
	}
}

// TestFakeServerListFormat runs the script's list_players function on its own,
// because players join at random in the real main loop.
func TestFakeServerListFormat(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	p := renderScript(t)
	snippet := `eval "$(sed -n -e '/^log()/,/^}/p' -e '/^list_players()/,/^}/p' "$1")"
MAX_PLAYERS=5
ONLINE=()
list_players
ONLINE=(Takifugu)
list_players
ONLINE=(Takifugu Bubbles Spike)
list_players`
	out, err := exec.Command("bash", "-c", snippet, "bash", p).CombinedOutput()
	require.NoError(t, err, string(out))
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	require.Len(t, lines, 3, string(out))
	assert.True(t, strings.HasSuffix(lines[0], "There are 0 of a max of 5 players online: "), lines[0])
	assert.True(t, strings.HasSuffix(lines[1], "There are 1 of a max of 5 players online: Takifugu"), lines[1])
	assert.True(t, strings.HasSuffix(lines[2], "There are 3 of a max of 5 players online: Takifugu, Bubbles, Spike"), lines[2])
}

// openFreshDB returns a migrated database that is not shared with the other tests.
func openFreshDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "fresh.db")+"?_foreign_keys=1"), &gorm.Config{})
	require.NoError(t, err)
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	require.NoError(t, database.Upgrade(db, false))
	return db
}

// TestRunRefusesRealInstallations: whatever flags or variables are set, seeding must never
// add the well-known demo accounts to a database that is in real use.
func TestRunRefusesRealInstallations(t *testing.T) {
	t.Run("foreign account", func(t *testing.T) {
		db := openFreshDB(t)
		real := &models.User{Username: "realadmin", Email: "admin@example.com"}
		require.NoError(t, real.SetPassword("Sup3rSecret!"))
		require.NoError(t, (&services.User{DB: db}).Create(real))

		_, err := Run(db, Options{SkipServerFiles: true})
		assert.ErrorIs(t, err, ErrNotDemoDatabase)
		assert.EqualValues(t, 1, count(t, db, &models.User{}))
		assert.EqualValues(t, 0, count(t, db, &models.Client{}))
		assert.EqualValues(t, 0, count(t, db, &models.Server{}))
	})

	t.Run("foreign server", func(t *testing.T) {
		db := openFreshDB(t)
		srv := &models.Server{Name: "Prod", Identifier: "prod1234", NodeID: models.LocalNode.ID, Node: *models.LocalNode, IP: "0.0.0.0", Port: 25565, Type: "minecraft-java"}
		require.NoError(t, (&services.Server{DB: db}).Create(srv))

		_, err := Run(db, Options{SkipServerFiles: true})
		assert.ErrorIs(t, err, ErrNotDemoDatabase)
		assert.EqualValues(t, 0, count(t, db, &models.User{}))
	})

	t.Run("empty database is accepted", func(t *testing.T) {
		_, err := Run(openFreshDB(t), Options{SkipServerFiles: true})
		assert.NoError(t, err)
	})

	t.Run("seeded demo with accounts added later is accepted", func(t *testing.T) {
		db := openFreshDB(t)
		_, err := Run(db, Options{SkipServerFiles: true})
		require.NoError(t, err)
		visitor := &models.User{Username: "visitor", Email: "visitor@example.com"}
		require.NoError(t, visitor.SetPassword("Sup3rSecret!"))
		require.NoError(t, (&services.User{DB: db}).Create(visitor))

		_, err = Run(db, Options{SkipServerFiles: true})
		assert.NoError(t, err)
	})
}

func TestClientSecret(t *testing.T) {
	assert.Equal(t, DemoClientSecret, ClientSecret(""))
	assert.Equal(t, DemoClientSecret, ClientSecret(DefaultPassword))
	assert.Equal(t, "my own password", ClientSecret("my own password"))
}

// TestRunWithCustomPasswordHasNoWellKnownSecrets seeds a fresh database with a custom
// password: neither the API client nor the offline node may use a public secret.
func TestRunWithCustomPasswordHasNoWellKnownSecrets(t *testing.T) {
	db := openFreshDB(t)

	_, err := Run(db, Options{Password: "correct horse battery", SkipServerFiles: true})
	require.NoError(t, err)

	client, err := (&services.OAuth2{DB: db}).Get(DemoClientID)
	require.NoError(t, err)
	assert.True(t, client.ValidateSecret("correct horse battery"))
	assert.False(t, client.ValidateSecret(DemoClientSecret))

	var node models.Node
	require.NoError(t, db.Where("name = ?", DemoRemoteNode().Name).First(&node).Error)
	assert.NotEqual(t, "fugudemoofflinenodesecret0000000", node.Secret)
	assert.Len(t, node.Secret, 32)
	assert.NotEqual(t, DemoRemoteNode().Secret, DemoRemoteNode().Secret, "node secret must be random")
}
