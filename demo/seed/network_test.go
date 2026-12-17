package seed

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/spf13/cast"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var networkIDs = []string{NetworkProxyID, NetworkLobbyID, NetworkSurvivalID, NetworkEventID}

// seededNetwork writes the network servers' example files and jars the way the seeder does, into a temporary
// folder (TestRun owns the shared demo database and servers folder), and loads them with the servers' models
// and definitions into a network test environment, so detection reads exactly what the demo container gets.
func seededNetwork(t *testing.T) (*networktest.Env, map[string]*models.Server) {
	t.Helper()
	network.InvalidateDetection()
	env := networktest.NewEnv(t)
	tmpls, err := LoadTemplates()
	require.NoError(t, err)
	byID := map[string]*models.Server{}
	for _, ds := range Servers() {
		if !slices.Contains(networkIDs, ds.ID) {
			continue
		}
		tmpl := tmpls[ds.Template]
		def, err := Definition(tmpl, ds)
		require.NoError(t, err)
		s := &models.Server{Identifier: ds.ID, Name: ds.Name, NodeID: models.LocalNode.ID, Node: *models.LocalNode,
			IP: "0.0.0.0", Port: cast.ToUint16(variableValue(tmpl, ds, "port", 0)), Type: tmpl.Type.Type}
		env.Servers.Add(s, def)
		byID[ds.ID] = s

		root := t.TempDir()
		var c Counter
		require.NoError(t, writeContentFiles(root, ds.ID, &c))
		require.NoError(t, writeNetworkJars(root, ds.ID, &c))
		require.NoError(t, filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, p)
			env.Files.PutBytes(ds.ID, filepath.ToSlash(rel), data)
			return nil
		}))
	}
	require.Len(t, byID, len(networkIDs))
	return env, byID
}

func pluginVersions(d *network.Detection) map[string]string {
	out := map[string]string{}
	for _, p := range d.Plugins {
		out[p.ID] = p.Version
	}
	return out
}

func TestSeededNetworkIsDetected(t *testing.T) {
	env, _ := seededNetwork(t)
	ctx := context.Background()

	cases := []struct {
		id, software, version, build string
		plugins                      map[string]string
	}{
		{NetworkProxyID, network.SoftwareVelocity, "3.4.0-SNAPSHOT", "480",
			map[string]string{"luckperms": "5.4.145", "beaconlabsvelocity": "1.8.0", "pufferlinkv": "1.1.0"}},
		{NetworkLobbyID, network.SoftwarePaper, "1.21.4", "150",
			map[string]string{"luckperms": "5.4.145", "placeholderapi": "2.11.6", "beaconlabscore": "1.3.0", "beaconlabslobby": "1.6.2", "beaconlabsvelocitylink": "1.1.2"}},
		{NetworkSurvivalID, network.SoftwarePaper, "1.21.4", "232",
			map[string]string{"luckperms": "5.4.145", "viaversion": "5.2.1", "spark": "1.10.119", "beaconlabsvelocitylink": "1.1.2"}},
		{NetworkEventID, network.SoftwareASP, "1.21.4", "",
			map[string]string{"luckperms": "5.4.145", "beaconlabsvelocitylink": "1.1.2", "aspaperplugin": "fbf3b28a711c8f67cbec1b5afd6f304eed563d7e",
				"fancyholograms": "2.4.0"}},
	}
	for _, c := range cases {
		t.Run(c.id, func(t *testing.T) {
			d := network.DetectServer(ctx, env.Env, c.id)
			require.Empty(t, d.Error)
			assert.Equal(t, c.software, d.Software)
			assert.Equal(t, c.version, d.Version)
			assert.Equal(t, c.build, d.Build)
			assert.Equal(t, "server.jar", d.Jar)
			assert.Equal(t, c.plugins, pluginVersions(d))
		})
	}
}

func TestSeededProxyListsTheBackends(t *testing.T) {
	env, byID := seededNetwork(t)
	data, ok := env.Files.Get(NetworkProxyID, "velocity.toml")
	require.True(t, ok)
	cfg, err := network.ParseVelocityConfig([]byte(data))
	require.NoError(t, err)

	var others []*models.Server
	for id, s := range byID {
		if id != NetworkProxyID {
			others = append(others, s)
		}
	}
	got := map[string]string{}
	for _, e := range cfg.Servers {
		got[e.Name] = network.MapAddress(e.Address, byID[NetworkProxyID], others)
	}
	assert.Equal(t, map[string]string{"lobby": NetworkLobbyID, "survival": NetworkSurvivalID, "event": NetworkEventID}, got)
	assert.Equal(t, []string{"lobby"}, cfg.Try)
}

func TestSeedNetworkMarksTheEventServerTemporary(t *testing.T) {
	db := openFreshDB(t)
	now := time.Date(2026, 12, 17, 9, 30, 0, 0, time.UTC)
	require.NoError(t, seedNetwork(db, now))

	var row models.NetworkMember
	require.NoError(t, db.Where("server_id = ?", NetworkEventID).First(&row).Error)
	require.NotNil(t, row.TemporaryUntil)
	assert.True(t, row.TemporaryUntil.Equal(now.Add(NetworkEventLifetime)))
	assert.Equal(t, 30, row.TeardownWhenEmptyMinutes)
	assert.True(t, row.CreatedByNetwork)

	// a second run (a container restart) keeps what the user changed
	require.NoError(t, db.Model(&row).Update("teardown_paused", true).Error)
	require.NoError(t, seedNetwork(db, now.Add(time.Hour)))
	var again models.NetworkMember
	require.NoError(t, db.Where("server_id = ?", NetworkEventID).First(&again).Error)
	assert.True(t, again.TemporaryUntil.Equal(*row.TemporaryUntil))
	assert.True(t, again.TeardownPaused)
	assert.EqualValues(t, 1, count(t, db, &models.NetworkMember{}))
}

func TestWriteNetworkJarsKeepsExistingFiles(t *testing.T) {
	dir := t.TempDir()
	custom := filepath.Join(dir, "plugins", "LuckPerms-Bukkit-5.4.145.jar")
	require.NoError(t, os.MkdirAll(filepath.Dir(custom), 0755))
	require.NoError(t, os.WriteFile(custom, []byte("mine"), 0644))

	var c Counter
	require.NoError(t, writeNetworkJars(dir, NetworkLobbyID, &c))
	assert.Equal(t, Counter{Created: len(networkJars(NetworkLobbyID)) - 1, Existing: 1}, c)
	got, err := os.ReadFile(custom)
	require.NoError(t, err)
	assert.Equal(t, "mine", string(got))

	assert.Empty(t, networkJars("demo-lobby"), "only the network servers get jars")
}

// TestDemoConfigEnablesTheNetwork: the demo container's config turns the network screen on, so the seeded
// network is visible (Fugu leaves it off by default).
func TestDemoConfigEnablesTheNetwork(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "config.demo.json"))
	require.NoError(t, err)
	var cfg struct {
		Panel struct {
			Network struct {
				Enable bool `json:"enable"`
			} `json:"network"`
		} `json:"panel"`
	}
	require.NoError(t, json.Unmarshal(raw, &cfg))
	assert.True(t, cfg.Panel.Network.Enable)
	assert.Equal(t, "panel.network.enable", config.NetworkEnabled.Key())
}

func TestSeedAccessExpiryLimitsThePlayersEventAccess(t *testing.T) {
	db := openFreshDB(t)
	player := &models.User{Username: "player", Email: "player@fugu.local", HashedPassword: "x"}
	require.NoError(t, db.Create(player).Error)
	now := time.Date(2026, 12, 17, 9, 30, 0, 0, time.UTC)
	require.NoError(t, seedAccessExpiry(db, player, time.Now()))

	sa := &services.ServerAccess{DB: db}
	end, err := sa.Expiry(NetworkEventID, player.ID)
	require.NoError(t, err)
	require.NotNil(t, end)
	assert.WithinDuration(t, time.Now().Add(AccessShareLifetime), *end, 2*time.Minute)

	// a second run keeps the end
	require.NoError(t, seedAccessExpiry(db, player, now.Add(time.Hour)))
	again, err := sa.Expiry(NetworkEventID, player.ID)
	require.NoError(t, err)
	assert.True(t, end.Equal(*again))
	assert.NoError(t, seedAccessExpiry(db, nil, now))
}
