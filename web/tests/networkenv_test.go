package tests

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNetworkNodeEnv drives the production network adapters against the local node: the real router, daemon
// and file system.
func TestNetworkNodeEnv(t *testing.T) {
	db, err := database.GetConnection()
	require.NoError(t, err)
	_ = config.ClientSecret.Set(models.LocalNode.Secret, false)
	env := network.NewNodeEnv(db, t.Logf)
	ctx := context.Background()

	var owner models.User
	require.NoError(t, db.Where("email = ?", loginAdminUser.Email).First(&owner).Error)

	def := pufferpanel.Server{
		Type:        pufferpanel.Type{Type: "generic"},
		Display:     "network test",
		Environment: pufferpanel.MetadataType{Type: "host"},
		Variables: map[string]pufferpanel.Variable{
			"port":   {Type: pufferpanel.Type{Type: "integer"}, Value: 25611},
			"motd":   {Type: pufferpanel.Type{Type: "string"}, Value: "hello"},
			"secret": {Type: pufferpanel.Type{Type: "string"}, Value: "x", UserEditable: false},
		},
		Execution: pufferpanel.Execution{Command: "echo hi"},
	}
	id, err := env.Servers.Create(ctx, network.CreateServerRequest{Name: "net-test", NodeID: models.LocalNode.ID, OwnerID: owner.ID, Definition: def})
	require.NoError(t, err)
	require.Len(t, id, 8)
	serverDir := filepath.Join(config.ServersFolder.Value(), id)
	assert.DirExists(t, serverDir)
	t.Cleanup(func() { _ = env.Servers.Delete(ctx, id) })

	t.Run("Record", func(t *testing.T) {
		s, err := env.Servers.Get(ctx, id)
		require.NoError(t, err)
		assert.Equal(t, "net-test", s.Name)
		assert.Equal(t, uint16(25611), s.Port)
		assert.Equal(t, "generic", s.Type)
		var perms models.Permissions
		require.NoError(t, db.Where("user_id = ? AND server_identifier = ?", owner.ID, id).First(&perms).Error)

		all, err := env.Servers.List(ctx)
		require.NoError(t, err)
		found := false
		for _, s := range all {
			found = found || s.Identifier == id
		}
		assert.True(t, found)

		_, err = env.Servers.Get(ctx, "nosuchsv")
		assert.ErrorIs(t, err, pufferpanel.ErrServerNotFound)
	})

	t.Run("Files", func(t *testing.T) {
		f := env.Files
		require.NoError(t, f.WriteFile(ctx, id, "config/sub/a.yml", strings.NewReader("a: 1\n"), 5))
		data, err := os.ReadFile(filepath.Join(serverDir, "config", "sub", "a.yml"))
		require.NoError(t, err)
		assert.Equal(t, "a: 1\n", string(data))

		got, err := f.ReadFile(ctx, id, "config/sub/a.yml", 100)
		require.NoError(t, err)
		assert.Equal(t, "a: 1\n", string(got))
		_, err = f.ReadFile(ctx, id, "config/sub/a.yml", 2)
		assert.ErrorIs(t, err, network.ErrFileTooLarge)
		_, err = f.ReadFile(ctx, id, "config/missing.yml", 100)
		assert.True(t, network.IsNotFound(err), "missing file: %v", err)
		_, err = f.ReadFile(ctx, id, "config", 100)
		assert.True(t, network.IsNotFound(err), "a folder is not a file: %v", err)

		big := bytes.Repeat([]byte("x"), 3<<20)
		require.NoError(t, f.WriteFile(ctx, id, "plugins/big.jar", bytes.NewReader(big), int64(len(big))))
		r, size, err := f.Open(ctx, id, "plugins/big.jar")
		require.NoError(t, err)
		streamed, err := io.ReadAll(r)
		require.NoError(t, r.Close())
		require.NoError(t, err)
		assert.Equal(t, len(big), len(streamed))
		assert.True(t, size == -1 || size == int64(len(big)))

		entries, err := f.List(ctx, id, "")
		require.NoError(t, err)
		names := []string{}
		for _, e := range entries {
			names = append(names, e.Name)
		}
		sort.Strings(names)
		assert.Equal(t, []string{"config", "plugins"}, names)

		entries, err = f.List(ctx, id, "config/sub")
		require.NoError(t, err)
		require.Len(t, entries, 1, "no '..' entry")
		assert.Equal(t, "a.yml", entries[0].Name)
		assert.True(t, entries[0].File)

		st, err := f.Stat(ctx, id, "plugins/big.jar")
		require.NoError(t, err)
		assert.Equal(t, int64(len(big)), st.Size)
		_, err = f.Stat(ctx, id, "plugins/none.jar")
		assert.True(t, network.IsNotFound(err))

		require.NoError(t, f.Move(ctx, id, "plugins/big.jar", ".fugu/previous/big.jar"))
		assert.NoFileExists(t, filepath.Join(serverDir, "plugins", "big.jar"))
		assert.FileExists(t, filepath.Join(serverDir, ".fugu", "previous", "big.jar"))

		require.NoError(t, f.Mkdir(ctx, id, "a/b/c"))
		assert.DirExists(t, filepath.Join(serverDir, "a", "b", "c"))
		assert.ErrorIs(t, f.Delete(ctx, id, "a/b"), network.ErrFolderNotEmpty)
		require.NoError(t, f.Delete(ctx, id, "a/b/c"))
		require.NoError(t, f.Delete(ctx, id, "config/sub/a.yml"))
		assert.NoFileExists(t, filepath.Join(serverDir, "config", "sub", "a.yml"))

		for _, bad := range []string{"../escape", "/etc/passwd", "a/../../b", "a\\b", "a?x=1", "", "."} {
			_, err := f.ReadFile(ctx, id, bad, 10)
			assert.ErrorIs(t, err, pufferpanel.ErrIllegalFileAccess, bad)
		}
	})

	t.Run("Definition", func(t *testing.T) {
		d, err := env.Servers.Definition(ctx, id)
		require.NoError(t, err)
		assert.Equal(t, "generic", d.Type.Type)
		assert.Equal(t, "hello", d.Variables["motd"].Value)

		require.NoError(t, env.Servers.SetVariables(ctx, id, map[string]any{"motd": "changed", "secret": "y"}))
		d, err = env.Servers.Definition(ctx, id)
		require.NoError(t, err)
		assert.Equal(t, "changed", d.Variables["motd"].Value)
		assert.Equal(t, "y", d.Variables["secret"].Value, "admin edits reach variables users cannot edit")
	})

	t.Run("StatusAndQuery", func(t *testing.T) {
		running, err := env.Servers.Running(ctx, id)
		require.NoError(t, err)
		assert.False(t, running)
		q, err := env.Servers.Query(ctx, id)
		require.NoError(t, err)
		assert.False(t, q.Online)
		assert.ErrorIs(t, env.Servers.SendCommand(ctx, id, "say a\nstop"), network.ErrInvalidCommand)
		assert.Error(t, env.Servers.Power(ctx, id, "explode"))
		_, epoch, err := env.Servers.Console(ctx, id, 0)
		require.NoError(t, err)
		assert.GreaterOrEqual(t, epoch, int64(0))
	})

	t.Run("Install", func(t *testing.T) {
		require.NoError(t, env.Servers.Install(ctx, id))
	})

	t.Run("Delete", func(t *testing.T) {
		require.NoError(t, db.Create(&models.NetworkMember{ServerID: id, Role: "backend"}).Error)
		require.NoError(t, env.Servers.Delete(ctx, id))
		assert.NoDirExists(t, serverDir)
		var n int64
		db.Model(&models.Server{}).Where("identifier = ?", id).Count(&n)
		assert.Zero(t, n)
		db.Model(&models.NetworkMember{}).Where("server_id = ?", id).Count(&n)
		assert.Zero(t, n, "network settings go with the server")
		db.Model(&models.Permissions{}).Where("server_identifier = ?", id).Count(&n)
		assert.Zero(t, n)
	})

	t.Run("CreateOnMissingNodeLeavesNoRecord", func(t *testing.T) {
		var before int64
		db.Model(&models.Server{}).Count(&before)
		_, err := env.Servers.Create(ctx, network.CreateServerRequest{Name: "bad", NodeID: 4242, Definition: def})
		assert.ErrorIs(t, err, network.ErrNodeNotFound)
		var after int64
		db.Model(&models.Server{}).Count(&after)
		assert.Equal(t, before, after)
	})
}
