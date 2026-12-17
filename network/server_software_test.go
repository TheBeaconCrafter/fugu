package network_test

import (
	"context"
	"errors"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMinecraftLine(t *testing.T) {
	for in, want := range map[string]string{
		"1.21.4": "1.21", "1.21": "1.21", "26.1.2": "26.1", "26.1": "26.1", "3.4.0-SNAPSHOT": "3.4", "v1.20.6": "1.20", "": "", "26": "26",
	} {
		assert.Equal(t, want, network.MinecraftLine(in), in)
	}
}

func TestSoftwareSupported(t *testing.T) {
	for _, s := range []string{"paper", "purpur", "folia", "spigot", "velocity", "bungeecord", "waterfall", "fabric", "forge", "neoforge"} {
		assert.True(t, network.SoftwareSupported(s), s)
	}
	for _, s := range []string{"vanilla", "nanolimbo", "unknown", ""} {
		assert.False(t, network.SoftwareSupported(s), s)
	}
	assert.Equal(t, "mods", network.AddonKind("neoforge"))
	assert.Equal(t, "plugins", network.AddonKind("velocity"))
}

func TestSoftwareUpdateFor(t *testing.T) {
	cs := networktest.NewCatalogServer(t, map[string][]byte{
		"/v3/projects/paper/versions": []byte(`{"versions":[{"version":{"id":"26.2"}},{"version":{"id":"26.1.3-pre1"}},{"version":{"id":"26.1.2"}},` +
			`{"version":{"id":"26.1.1"}},{"version":{"id":"1.21.11"}}]}`),
		"/v3/projects/paper/versions/26.1.2/builds": []byte(`[{"id":130,"channel":"STABLE","downloads":{"server:default":{"name":"paper-26.1.2-130.jar","url":"BASE/x.jar"}}},` +
			`{"id":123,"channel":"STABLE","downloads":{"server:default":{"name":"paper-26.1.2-123.jar","url":"BASE/y.jar"}}}]`),
	})
	catalog := network.NewCatalog(network.CatalogURLs{PaperMC: cs.URL})
	prev := network.CatalogFor
	network.CatalogFor = func(*network.Env) *network.Catalog { return catalog }
	t.Cleanup(func() { network.CatalogFor = prev })
	env := &network.Env{}

	u := network.SoftwareUpdateFor(context.Background(), env, "paper", "26.1.2", "123")
	assert.True(t, u.Supported)
	assert.Equal(t, "26.1", u.Line)
	require.NotNil(t, u.Latest)
	assert.Equal(t, "26.1.2", u.Latest.Version, "the newest stable version of the line, not the pre-release")
	assert.Equal(t, "130", u.Latest.Build)
	assert.True(t, u.Available, "build 130 is newer than 123")
	require.Len(t, u.Newer, 1)
	assert.Equal(t, "26.2", u.Newer[0].Version)
	assert.Len(t, u.Versions, 3)

	u = network.SoftwareUpdateFor(context.Background(), env, "paper", "26.1.2", "130")
	assert.False(t, u.Available, "already on the newest build")

	u = network.SoftwareUpdateFor(context.Background(), env, "forge", "1.21.4", "")
	assert.False(t, u.Supported)
	assert.Equal(t, network.SoftwareUpdateInstaller, u.Reason)
	u = network.SoftwareUpdateFor(context.Background(), env, "paper", "", "")
	assert.Equal(t, network.SoftwareUpdateUnknown, u.Reason)
}

func TestBuildServerInventory(t *testing.T) {
	f := networktest.NewEnv(t)
	f.Servers.Add(&models.Server{Identifier: "solo0001", Name: "Solo", Type: "minecraft-java"},
		&pufferpanel.Server{Execution: pufferpanel.Execution{Command: "java -jar server.jar"}})
	f.Servers.Add(&models.Server{Identifier: "other001", Name: "Other", Type: "minecraft-java"}, nil)
	f.Files.PutBytes("solo0001", "server.jar", networktest.PaperJar("paper", "1.21.4"))
	f.Files.PutBytes("solo0001", "plugins/LuckPerms.jar", networktest.BukkitPlugin("LuckPerms", "5.4.100"))
	f.Servers.SetRunning("solo0001", true, 3)
	// excluded from the network screen: the Software tab still works
	require.NoError(t, f.DB.Create(&models.NetworkMember{ServerID: "solo0001", Excluded: true}).Error)
	network.InvalidateDetection()
	prev := network.BuildInventory
	network.BuildInventory = func(context.Context, *network.Env) (*network.Inventory, error) {
		t.Fatal("a single-server inventory never builds the network inventory")
		return nil, nil
	}
	t.Cleanup(func() { network.BuildInventory = prev })

	inv, err := network.BuildServerInventory(context.Background(), f.Env, "solo0001")
	require.NoError(t, err)
	require.Len(t, inv.Members, 1)
	m := inv.Members[0]
	assert.Equal(t, "paper", m.Software)
	assert.Equal(t, "1.21.4", m.Version)
	require.NotNil(t, m.Running)
	assert.True(t, *m.Running)
	assert.Len(t, inv.Detections["solo0001"].Plugins, 1)

	st, err := network.SoftwareStatus(context.Background(), f.Env, &models.Server{Identifier: "solo0001", Type: "minecraft-java"})
	require.NoError(t, err)
	assert.True(t, st.Eligible)
	st, err = network.SoftwareStatus(context.Background(), f.Env, &models.Server{Identifier: "other001", Type: "terraria"})
	require.NoError(t, err)
	assert.Equal(t, network.ServerSoftwareStatus{Reason: network.SoftwareReasonNotMinecraft}, st)
}

// TestSoftwareStatus_LastInventory: when the daemon cannot be read (starting or slow), the status falls back to
// the network inventory's last detection, so the Software tab does not disappear on the first page load.
func TestSoftwareStatus_LastInventory(t *testing.T) {
	f := networktest.NewEnv(t)
	f.Servers.Add(&models.Server{Identifier: "slow0001", Name: "Slow", Type: "minecraft-java"},
		&pufferpanel.Server{Execution: pufferpanel.Execution{Command: "java -jar server.jar"}})
	f.Files.PutBytes("slow0001", "server.jar", networktest.PaperJar("paper", "1.21.4"))
	network.InvalidateDetection()
	network.ResetInventoryCache()
	t.Cleanup(network.ResetInventoryCache)

	// the last inventory saw it while the daemon answered
	prev := network.BuildInventory
	t.Cleanup(func() { network.BuildInventory = prev })
	network.BuildInventory = func(ctx context.Context, env *network.Env) (*network.Inventory, error) {
		return network.BuildServerInventory(ctx, env, "slow0001")
	}
	_, err := network.CachedInventory(context.Background(), f.Env)
	require.NoError(t, err)

	// now the daemon fails
	f.Files.Fail = map[string]error{"slow0001:*": errors.New("node unreachable")}
	network.InvalidateDetection()
	st, err := network.SoftwareStatus(context.Background(), f.Env, &models.Server{Identifier: "slow0001", Type: "minecraft-java"})
	require.NoError(t, err)
	assert.True(t, st.Eligible, "the last inventory still knows it runs Paper")

	// without an inventory it reports unreachable, as before
	network.ResetInventoryCache()
	network.InvalidateDetection()
	network.InvalidateSoftwareStatus("slow0001")
	st, err = network.SoftwareStatus(context.Background(), f.Env, &models.Server{Identifier: "slow0001", Type: "minecraft-java"})
	require.NoError(t, err)
	assert.Equal(t, network.SoftwareReasonUnreachable, st.Reason)
}
