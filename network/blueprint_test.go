package network_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func strp(s string) *string { return &s }

func TestBlueprintCRUD(t *testing.T) {
	env := networktest.NewEnv(t)
	bp := &network.BlueprintView{Name: "minigame-temp", Display: "Minigame", Spec: network.BlueprintSpec{
		Software: network.BlueprintSoftware{Type: "Paper", Version: "26.3"},
		Java:     25, Memory: 2048,
		Plugins: []network.BlueprintPlugin{{Source: "modrinth", ID: "luckperms"}, {Source: "url", URL: "https://example.com/a.jar"}},
		Config:  []network.ConfigFileSpec{{Path: "server.properties", Patches: []network.Patch{{Op: "set", Path: "motd", Value: "{{ .Server.Name }}"}}}},
		Proxy:   network.BlueprintProxy{Register: []string{"na"}, NamePattern: "mg-{{ .Index }}"},
		Access:  network.BlueprintAccess{Mode: network.AccessPermission, Groups: []string{"staff"}},
		Groups:  []string{"minigames"}, Temporary: network.BlueprintTemporary{Enabled: true, Duration: "2h"},
	}, Files: []network.BlueprintFileView{
		{Path: "plugins/X/config.yml", Content: strp("name: {{ .Server.Name }}\n"), Template: true},
		{Path: "data.bin", Content: strp("AAEC/w=="), Encoding: "base64"},
	}}
	require.NoError(t, network.SaveBlueprint(env.DB, bp))
	assert.Equal(t, "paper", bp.Spec.Software.Type)

	spec, files, err := network.LoadBlueprint(env.DB, bp.ID)
	require.NoError(t, err)
	assert.Equal(t, 2048, spec.Memory)
	require.Len(t, files, 2)
	assert.Equal(t, "data.bin", files[0].Path)
	assert.Equal(t, []byte{0, 1, 2, 255}, files[0].Content)
	assert.True(t, files[1].Template)

	got, err := network.GetBlueprint(env.DB, "minigame-temp")
	require.NoError(t, err)
	assert.Equal(t, "base64", got.Files[0].Encoding)
	assert.Equal(t, "name: {{ .Server.Name }}\n", *got.Files[1].Content)

	list, err := network.ListBlueprints(env.DB)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Nil(t, list[0].Files[0].Content)
	assert.Equal(t, 4, list[0].Files[0].Size)

	// update without files keeps them
	got.Files = nil
	got.Description = "d"
	require.NoError(t, network.SaveBlueprint(env.DB, got))
	_, files, _ = network.LoadBlueprint(env.DB, bp.ID)
	assert.Len(t, files, 2)

	bad := []network.BlueprintSpec{
		{},
		{Software: network.BlueprintSoftware{Type: "bedrock"}},
		{Software: network.BlueprintSoftware{Type: "paper"}, Java: 3},
		{Software: network.BlueprintSoftware{Type: "paper"}, Plugins: []network.BlueprintPlugin{{Source: "ftp"}}},
		{Software: network.BlueprintSoftware{Type: "paper"}, Plugins: []network.BlueprintPlugin{{Source: "github", ID: "x"}}},
		{Software: network.BlueprintSoftware{Type: "paper"}, Plugins: []network.BlueprintPlugin{{Source: "copy", From: "a", File: "../x.jar"}}},
		{Software: network.BlueprintSoftware{Type: "paper"}, Access: network.BlueprintAccess{Mode: "vip"}},
		{Software: network.BlueprintSoftware{Type: "paper"}, Temporary: network.BlueprintTemporary{Duration: "soon"}},
		{Software: network.BlueprintSoftware{Type: "paper"}, Proxy: network.BlueprintProxy{NamePattern: "{{ .X"}},
	}
	for i, s := range bad {
		assert.Error(t, network.SaveBlueprint(env.DB, &network.BlueprintView{Name: "b" + strconv.Itoa(i), Spec: s}), "case %d", i)
	}
	assert.Error(t, network.SaveBlueprint(env.DB, &network.BlueprintView{Name: "x", Spec: network.BlueprintSpec{Software: network.BlueprintSoftware{Type: "paper"}}, Files: []network.BlueprintFileView{{Path: "/etc/passwd", Content: strp("x")}}}))
	assert.Error(t, network.SaveBlueprint(env.DB, &network.BlueprintView{Name: "x", Spec: network.BlueprintSpec{Software: network.BlueprintSoftware{Type: "paper"}}, Files: []network.BlueprintFileView{{Path: "a", Content: strp("{{ .X"), Template: true}}}))
	assert.Error(t, network.SaveBlueprint(env.DB, &network.BlueprintView{Name: "minigame-temp", Spec: network.BlueprintSpec{Software: network.BlueprintSoftware{Type: "paper"}}}), "duplicate name")

	// servers made from it keep running but lose the link, so a new blueprint that gets the same id
	// never takes them over
	other := uint(999)
	require.NoError(t, env.DB.Create(&models.NetworkMember{ServerID: "made0001", Role: network.RoleBackend, BlueprintID: &bp.ID}).Error)
	require.NoError(t, env.DB.Create(&models.NetworkMember{ServerID: "other001", Role: network.RoleBackend, BlueprintID: &other}).Error)

	require.NoError(t, network.DeleteBlueprint(env.DB, bp.ID))
	var made, kept models.NetworkMember
	require.NoError(t, env.DB.First(&made, "server_id = ?", "made0001").Error)
	assert.Nil(t, made.BlueprintID)
	require.NoError(t, env.DB.First(&kept, "server_id = ?", "other001").Error)
	require.NotNil(t, kept.BlueprintID)
	assert.Equal(t, other, *kept.BlueprintID)
	_, _, err = network.LoadBlueprint(env.DB, bp.ID)
	assert.ErrorIs(t, err, network.ErrBlueprintNotFound)
	assert.ErrorIs(t, network.DeleteBlueprint(env.DB, bp.ID), network.ErrBlueprintNotFound)
}

// TestBlueprintImport imports a plugin without a known download source (ReefGuard): its jar is stored.
func TestBlueprintImport(t *testing.T) {
	env := networktest.NewEnv(t)
	inv := testInventory()
	jar := networktest.BukkitPlugin("ReefGuard", "5.4")
	inv.Detections = map[string]*network.Detection{
		"lobby001": {Software: "paper", Plugins: []network.PluginInfo{{File: "plugins/ReefGuard-5.4.jar", ID: "reefguard", Name: "ReefGuard", Version: "5.4"}}},
	}
	useInventory(t, inv)
	env.Files.Put("lobby001", "server.properties", "motd=Lobby\n")
	env.Files.Put("lobby001", "plugins/LuckPerms/config.yml", "server: {{ not a template\n")
	env.Files.PutBytes("lobby001", "plugins/ReefGuard-5.4.jar", jar)

	// the artifact cache cannot be written: plugins are referenced on the server
	blocked := t.TempDir() + "/file"
	require.NoError(t, os.WriteFile(blocked, []byte("x"), 0o600))
	prevArt := network.ArtifactsFor
	network.ArtifactsFor = func(*network.Env) *network.ArtifactStore {
		return &network.ArtifactStore{DB: env.DB, Dir: blocked + "/sub", MaxBytes: 64 << 20}
	}
	t.Cleanup(func() { network.ArtifactsFor = prevArt })

	bp := &network.BlueprintView{Name: "lobby-like", Spec: network.BlueprintSpec{Software: network.BlueprintSoftware{Type: "paper"}}}
	require.NoError(t, network.SaveBlueprint(env.DB, bp))

	res, err := network.ImportBlueprint(context.Background(), env.Env, "lobby-like", network.BlueprintImportRequest{
		Server: "lobby", Files: []string{"server.properties", "plugins/LuckPerms/config.yml"}, Plugins: []string{"ReefGuard"}, Template: true,
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"plugins/LuckPerms/config.yml", "server.properties"}, res.Files)
	sum := sha256.Sum256(jar)
	require.Len(t, res.Plugins, 1)
	assert.Equal(t, network.BlueprintPlugin{Source: "copy", ID: "reefguard", Name: "ReefGuard", Version: "5.4", From: "lobby001", File: "plugins/ReefGuard-5.4.jar", SHA256: hex.EncodeToString(sum[:])}, res.Plugins[0])
	assert.Len(t, res.Warnings, 2, "invalid template stored plain + copy note")

	spec, files, err := network.LoadBlueprint(env.DB, bp.ID)
	require.NoError(t, err)
	require.Len(t, files, 2)
	assert.False(t, files[0].Template)
	assert.True(t, files[1].Template)
	assert.Equal(t, "motd=Lobby\n", string(files[1].Content))
	require.Len(t, spec.Plugins, 1)

	// importing again replaces instead of duplicating; with a working artifact cache the jar goes there
	store := &network.ArtifactStore{DB: env.DB, Dir: t.TempDir(), MaxBytes: 64 << 20}
	network.ArtifactsFor = func(*network.Env) *network.ArtifactStore { return store }
	res, err = network.ImportBlueprint(context.Background(), env.Env, strconv.Itoa(int(bp.ID)), network.BlueprintImportRequest{Server: "lobby001", Plugins: []string{"plugins/ReefGuard-5.4.jar"}})
	require.NoError(t, err)
	assert.Equal(t, "artifact", res.Plugins[0].Source)
	assert.Equal(t, hex.EncodeToString(sum[:]), res.Plugins[0].SHA256)
	spec, _, _ = network.LoadBlueprint(env.DB, bp.ID)
	assert.Len(t, spec.Plugins, 1)
	cached, err := os.ReadFile(store.Path(res.Plugins[0].SHA256))
	require.NoError(t, err)
	assert.Equal(t, jar, cached)

	_, err = network.ImportBlueprint(context.Background(), env.Env, "lobby-like", network.BlueprintImportRequest{Server: "lobby", Plugins: []string{"nope"}})
	assert.Error(t, err)
	_, err = network.ImportBlueprint(context.Background(), env.Env, "lobby-like", network.BlueprintImportRequest{Server: "ghost", Files: []string{"a"}})
	assert.Error(t, err)
	_, err = network.ImportBlueprint(context.Background(), env.Env, "nope", network.BlueprintImportRequest{Server: "lobby", Files: []string{"a"}})
	assert.ErrorIs(t, err, network.ErrBlueprintNotFound)
	_, err = network.ImportBlueprint(context.Background(), env.Env, "lobby-like", network.BlueprintImportRequest{Server: "lobby", Files: []string{"../../etc/passwd"}})
	assert.Error(t, err)
}

// TestBlueprintImportUsesKnownSources: plugins with a known source (the built-in GitHub releases of the BeaconLabs
// plugins, Modrinth for LuckPerms, a remembered mapping) are downloaded at spin-up instead of being copied from the
// server, and re-importing replaces an entry copied before.
func TestBlueprintImportUsesKnownSources(t *testing.T) {
	env := networktest.NewEnv(t)
	inv := testInventory()
	inv.Detections = map[string]*network.Detection{
		"lobby001": {Software: "paper", Plugins: []network.PluginInfo{
			{File: "plugins/BeaconLabsCore-1.4.0.jar", ID: "beaconlabscore", Name: "BeaconLabsCore", Version: "1.4.0"},
			{File: "plugins/BeaconLabsLobby-1.6.4.jar", ID: "beaconlabslobby", Name: "BeaconLabsLobby", Version: "1.6.4"},
			{File: "plugins/LuckPerms-Bukkit-5.4.145.jar", ID: "luckperms", Name: "LuckPerms", Version: "5.4.145"},
			{File: "plugins/ReefGuard-2.jar", ID: "reefguard", Name: "ReefGuard", Version: "2"},
		}},
	}
	useInventory(t, inv)
	for _, f := range inv.Detections["lobby001"].Plugins {
		env.Files.PutBytes("lobby001", f.File, networktest.BukkitPlugin(f.Name, f.Version))
	}
	store := &network.ArtifactStore{DB: env.DB, Dir: t.TempDir(), MaxBytes: 64 << 20}
	prevArt := network.ArtifactsFor
	network.ArtifactsFor = func(*network.Env) *network.ArtifactStore { return store }
	t.Cleanup(func() { network.ArtifactsFor = prevArt })
	_, err := network.SavePluginMapping(env.DB, "reefguard", network.PluginMappingRequest{Source: "github", ID: "reef/ReefGuard", Asset: `^ReefGuard-.*\.jar$`}, 0)
	require.NoError(t, err)

	// an older blueprint that copied BeaconLabsCore from the lobby
	bp := &network.BlueprintView{Name: "lobby-like", Spec: network.BlueprintSpec{Software: network.BlueprintSoftware{Type: "paper"},
		Plugins: []network.BlueprintPlugin{{Source: "copy", ID: "beaconlabscore", Name: "BeaconLabsCore", Version: "1.4.0", From: "lobby001",
			File: "plugins/BeaconLabsCore-1.4.0.jar", SHA256: strings.Repeat("a", 64)}}}}
	require.NoError(t, network.SaveBlueprint(env.DB, bp))

	res, err := network.ImportBlueprint(context.Background(), env.Env, "lobby-like", network.BlueprintImportRequest{
		Server: "lobby", Plugins: []string{"BeaconLabsCore", "BeaconLabsLobby", "LuckPerms", "ReefGuard"},
	})
	require.NoError(t, err)
	assert.Empty(t, res.Warnings)
	on := true
	want := []network.BlueprintPlugin{
		{Source: "github", ID: "TheBeaconCrafter/BeaconLabsCore", Asset: `^BeaconLabsCore-.*\.jar$`, Name: "BeaconLabsCore", AutoUpdate: &on},
		{Source: "github", ID: "TheBeaconCrafter/BeaconLabsLobby", Asset: `^BeaconLabsLobby-.*\.jar$`, Name: "BeaconLabsLobby", AutoUpdate: &on},
		{Source: "modrinth", ID: "luckperms", Name: "LuckPerms", AutoUpdate: &on},
		{Source: "github", ID: "reef/ReefGuard", Asset: `^ReefGuard-.*\.jar$`, Name: "ReefGuard", AutoUpdate: &on},
	}
	assert.Equal(t, want, res.Plugins)
	spec, _, err := network.LoadBlueprint(env.DB, bp.ID)
	require.NoError(t, err)
	assert.Equal(t, want, spec.Plugins, "the copied BeaconLabsCore is replaced, nothing is duplicated")
	for _, p := range spec.Plugins {
		assert.Empty(t, p.From, p.Name)
		assert.Empty(t, p.SHA256, p.Name)
	}
}
