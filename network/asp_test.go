package network_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// aspServerJar is an AdvancedSlimePaper paperclip jar as InfernalSuite ships it (nc1's layout); tag makes builds
// differ.
func aspServerJar(mc, tag string) []byte {
	return networktest.Jar(map[string]string{
		"META-INF/MANIFEST.MF":   networktest.Manifest("Main-Class", "io.papermc.paperclip.Main"),
		"META-INF/versions.list": "d77e669b\t" + mc + "\t" + mc + "/aspaper-" + mc + ".jar\n",
		"tag.txt":                tag,
	})
}

// aspPluginJar is the ASP plugin, versioned by commit.
func aspPluginJar(commit string) []byte {
	return networktest.Jar(map[string]string{"paper-plugin.yml": "name: ASPaperPlugin\nversion: \"" + commit + "\"\nmain: com.infernalsuite.asp.plugin.SWPlugin\n"})
}

type aspBuild struct {
	id, branch string
	date       int64
	server     []byte
	plugin     []byte
}

func (b aspBuild) json() string {
	file := func(id, name string, data []byte) string {
		return fmt.Sprintf(`{"uploadDate":%d,"fileName":"%s","sha256Hash":"%s","id":"%s"}`, b.date, name, sha256Hex(data), id)
	}
	files := []string{
		file("f-api-"+b.id, "api-4.2.0-SNAPSHOT.jar", []byte("api")),
		file("f-server-"+b.id, "asp-server.jar", b.server),
		file("f-plugin-src-"+b.id, "asp-plugin-4.2.0-SNAPSHOT-sources.jar", []byte("src")),
		file("f-plugin-"+b.id, "asp-plugin-4.2.0-SNAPSHOT.jar", b.plugin),
	}
	return fmt.Sprintf(`{"id":"%s","date":%d,"branch":"%s","mcVersion":["26.3"],"paperRef":"x","changes":[],"files":[%s]}`,
		b.id, b.date, b.branch, strings.Join(files, ","))
}

// aspCatalog serves InfernalSuite builds of 26.3 (and their downloads) and makes it the network's catalog.
func aspCatalog(t *testing.T, builds ...aspBuild) *networktest.CatalogServer {
	t.Helper()
	parts := make([]string, len(builds))
	routes := map[string][]byte{
		"/v1/projects/asp/branches": []byte(`{"26.3":["dev/26.3","develop","pull/207"],"1.21.4":["main"],"1.21.6-pre3":["dev/1.21.6"],"1.20.2":["pull/9"]}`),
	}
	for i, b := range builds {
		parts[i] = b.json()
		routes["/v1/projects/asp/"+b.id+"/download/f-server-"+b.id] = b.server
		routes["/v1/projects/asp/"+b.id+"/download/f-plugin-"+b.id] = b.plugin
	}
	routes["/v1/projects/asp/mcVersion/26.3"] = []byte("[" + strings.Join(parts, ",") + "]")
	cs := networktest.NewCatalogServer(t, routes)
	catalog := network.NewCatalog(network.CatalogURLs{InfernalSuite: cs.URL, Modrinth: cs.URL, Hangar: cs.URL, GitHub: cs.URL})
	prev := network.CatalogFor
	network.CatalogFor = func(*network.Env) *network.Catalog { return catalog }
	t.Cleanup(func() { network.CatalogFor = prev })
	return cs
}

var (
	aspOld = aspBuild{id: "11111111-aaaa-4bbb-8ccc-000000000001", branch: "develop", date: 1793462175569,
		server: aspServerJar("26.3", "old"), plugin: aspPluginJar("fbf3b28a711c8f67cbec1b5afd6f304eed563d7e")}
	aspNew = aspBuild{id: "22222222-aaaa-4bbb-8ccc-000000000002", branch: "develop", date: 1795967460133,
		server: aspServerJar("26.3", "new"), plugin: aspPluginJar("0a1b2c3d4e5f60718293a4b5c6d7e8f901234567")}
	aspPreview = aspBuild{id: "33333333-aaaa-4bbb-8ccc-000000000003", branch: "dev/26.3", date: 1795967460999,
		server: aspServerJar("26.3", "preview"), plugin: aspPluginJar("1111111111111111111111111111111111111abc")}
	aspPull = aspBuild{id: "44444444-aaaa-4bbb-8ccc-000000000004", branch: "pull/207", date: 1799999999999,
		server: aspServerJar("26.3", "pull"), plugin: aspPluginJar("2222222222222222222222222222222222222abc")}
)

func TestASPCatalog(t *testing.T) {
	aspCatalog(t, aspOld, aspPull, aspNew, aspPreview)
	c := network.CatalogFor(nil)
	ctx := context.Background()

	versions, err := c.Versions(ctx, network.SoftwareASP)
	require.NoError(t, err)
	assert.Equal(t, []network.CatalogVersion{{Version: "26.3", Stable: true}, {Version: "1.21.6-pre3", Stable: false}, {Version: "1.21.4", Stable: true}},
		versions, "newest first; versions with only pull request builds are left out")

	builds, err := c.Builds(ctx, network.SoftwareASP, "26.3")
	require.NoError(t, err)
	require.Len(t, builds, 3, "pull request builds are not offered")
	assert.Equal(t, "33333333", builds[0].Build, "newest first")
	assert.Equal(t, "beta", builds[0].Channel, "dev/ branches are previews")
	assert.Equal(t, "22222222", builds[1].Build)
	assert.Equal(t, "release", builds[1].Channel)
	assert.Equal(t, sha256Hex(aspNew.server), builds[1].SHA256)
	assert.True(t, strings.HasSuffix(builds[1].URL, "/v1/projects/asp/"+aspNew.id+"/download/f-server-"+aspNew.id), builds[1].URL)
	assert.Equal(t, "asp-26.3-22222222.jar", builds[1].FileName)

	b, err := c.ResolveBuild(ctx, network.SoftwareASP, "latest", "latest")
	require.NoError(t, err)
	assert.Equal(t, "22222222", b.Build, "latest is the newest develop or main build")

	pv, err := c.PluginVersions(ctx, network.PluginSourceInfernalSuite, "asp", network.PluginQuery{MC: "26.3"})
	require.NoError(t, err)
	require.Len(t, pv, 3)
	assert.Equal(t, "asp-plugin-4.2.0-SNAPSHOT.jar", pv[1].FileName, "sources and javadoc jars are skipped")
	assert.Equal(t, sha256Hex(aspNew.plugin), pv[1].SHA256)
	assert.Equal(t, "22222222", pv[1].Version)

	// without a Minecraft version, the newest stable one
	pv, err = c.PluginVersions(ctx, network.PluginSourceInfernalSuite, "asp", network.PluginQuery{})
	require.NoError(t, err)
	assert.Len(t, pv, 3)
	// a version without builds has no releases
	pv, err = c.PluginVersions(ctx, network.PluginSourceInfernalSuite, "asp", network.PluginQuery{MC: "1.8.8"})
	require.NoError(t, err)
	assert.Empty(t, pv)
}

// aspServer adds an ASP server running aspOld's jar and plugin.
func aspServer(t *testing.T) *networktest.Env {
	t.Helper()
	network.InvalidateDetection()
	env := networktest.NewEnv(t)
	env.Servers.Add(&models.Server{Identifier: "asp00001", Name: "Minigames", Type: "minecraft-java"},
		&pufferpanel.Server{Execution: pufferpanel.Execution{Command: "java -Xmx4G -jar asp-server.jar nogui"}})
	env.Files.PutBytes("asp00001", "asp-server.jar", aspOld.server)
	env.Files.PutBytes("asp00001", "plugins/asp-plugin-4.2.0-SNAPSHOT.jar", aspOld.plugin)
	env.Files.PutBytes("asp00001", "plugins/LuckPerms.jar", networktest.BukkitPlugin("LuckPerms", "5.4.100"))
	return env
}

func TestASPServerIsDetected(t *testing.T) {
	env := aspServer(t)
	d := network.DetectServer(context.Background(), env.Env, "asp00001")
	assert.Equal(t, network.SoftwareASP, d.Software, d.Sources)
	assert.Equal(t, "26.3", d.Version)
	assert.Equal(t, "asp-server.jar", d.Jar)
	assert.Equal(t, sha256Hex(aspOld.server), d.JarSHA256)
	p := network.FindPlugin(d, "aspaperplugin")
	require.NotNil(t, p)
	assert.Equal(t, sha256Hex(aspOld.plugin), p.SHA256)
	assert.True(t, network.SoftwareSupported(network.SoftwareASP))
	assert.Equal(t, "ASP", network.SoftwareDisplayName(network.SoftwareASP))
}

func TestASPSoftwareTabFindsUpdatesBySHA256(t *testing.T) {
	env := aspServer(t)
	aspCatalog(t, aspOld, aspNew, aspPreview)

	v, err := network.BuildServerSoftwareView(context.Background(), env.Env, "asp00001", false)
	require.NoError(t, err)
	assert.True(t, v.Eligible)
	assert.Equal(t, network.SoftwareASP, v.Software)
	require.True(t, v.Update.Supported, v.Update.Error)
	assert.Equal(t, "11111111", v.Update.InstalledBuild, "the installed jar is matched to its build")
	assert.Equal(t, "11111111", v.Build)
	require.NotNil(t, v.Update.Latest)
	assert.Equal(t, "22222222", v.Update.Latest.Build)
	assert.True(t, v.Update.Available)

	var asp *network.ServerPluginView
	for i := range v.Plugins {
		if v.Plugins[i].ID == "aspaperplugin" {
			asp = &v.Plugins[i]
		}
	}
	require.NotNil(t, asp)
	assert.Equal(t, network.UpdateAvailable, asp.Status, asp.Message)
	assert.True(t, asp.Known)
	require.NotNil(t, asp.Latest)
	assert.Equal(t, "22222222", asp.Latest.Version)
	assert.Empty(t, asp.Latest.Number, "a build id is not a version number")

	// the plan replaces the jar with the newest build and the plugin with its jar
	plan, _, _, err := network.PlanForServer(context.Background(), env.Env, "asp00001", network.ServerSoftwareRequest{Kind: network.SoftwareKindSoftware})
	require.NoError(t, err)
	require.Len(t, plan.Steps, 1)
	require.False(t, plan.Steps[0].Skip, plan.Steps[0].Notes)
	assert.Equal(t, "asp-server.jar", plan.Steps[0].Changes[0].Path)
	assert.Equal(t, "asp 26.3 (build 11111111) → asp 26.3 (build 22222222)", plan.Steps[0].Changes[0].Summary)

	plan, _, _, err = network.PlanForServer(context.Background(), env.Env, "asp00001", network.ServerSoftwareRequest{Kind: network.SoftwareKindPlugins, Plugins: []string{"aspaperplugin"}})
	require.NoError(t, err)
	require.Len(t, plan.Steps, 1)
	require.NotEmpty(t, plan.Steps[0].Changes, plan.Steps[0].Notes)
	assert.Contains(t, plan.Steps[0].Changes[0].Summary, "ASPaperPlugin fbf3b28a711c8f67cbec1b5afd6f304eed563d7e → 0a1b2c3d4e5f60718293a4b5c6d7e8f901234567")
}

func TestASPOnTheLatestBuildIsCurrent(t *testing.T) {
	env := aspServer(t)
	env.Files.PutBytes("asp00001", "asp-server.jar", aspNew.server)
	env.Files.PutBytes("asp00001", "plugins/asp-plugin-4.2.0-SNAPSHOT.jar", aspNew.plugin)
	network.InvalidateDetection()
	aspCatalog(t, aspOld, aspNew)

	v, err := network.BuildServerSoftwareView(context.Background(), env.Env, "asp00001", false)
	require.NoError(t, err)
	assert.Equal(t, "22222222", v.Build)
	assert.False(t, v.Update.Available)
	for _, p := range v.Plugins {
		if p.ID == "aspaperplugin" {
			assert.Equal(t, network.UpdateCurrent, p.Status, p.Message)
		}
	}
	plan, _, _, err := network.PlanForServer(context.Background(), env.Env, "asp00001", network.ServerSoftwareRequest{Kind: network.SoftwareKindSoftware})
	require.NoError(t, err)
	require.Len(t, plan.Steps, 1)
	assert.True(t, plan.Steps[0].Skip, "already on the latest build")

	// a jar that is in no build list is replaced by the latest one
	env.Files.PutBytes("asp00001", "asp-server.jar", aspServerJar("26.3", "self-built"))
	network.InvalidateDetection()
	v, err = network.BuildServerSoftwareView(context.Background(), env.Env, "asp00001", false)
	require.NoError(t, err)
	assert.Empty(t, v.Update.InstalledBuild)
	assert.True(t, v.Update.Available)
}

func TestPaperSelectorPicksASPServers(t *testing.T) {
	asp := &network.MemberView{ServerID: "a", Software: network.SoftwareASP}
	paper := &network.MemberView{ServerID: "p", Software: network.SoftwarePaper}
	assert.True(t, (&network.Match{Software: []string{"paper"}}).Matches(asp), "ASP is Paper with slime worlds")
	assert.True(t, (&network.Match{Software: []string{"asp"}}).Matches(asp))
	assert.False(t, (&network.Match{Software: []string{"asp"}}).Matches(paper))
	assert.False(t, (&network.Match{Software: []string{"purpur"}}).Matches(asp))
}

func TestIsCommitVersion(t *testing.T) {
	for v, want := range map[string]bool{
		"fbf3b28a711c8f67cbec1b5afd6f304eed563d7e": true,
		"d77e669b":       true,
		"git-a1b2c3d":    true,
		"5.4.145":        false,
		"12345678":       false,
		"2.16.2+eef5a6f": false,
		"":               false,
	} {
		assert.Equal(t, want, network.IsCommitVersion(v), v)
	}
}

func TestPluginDescriptorPlaceholderVersion(t *testing.T) {
	env := networktest.NewEnv(t)
	env.Servers.Add(&models.Server{Identifier: "velo0001", Name: "Proxy", Type: "minecraft-java"}, nil)
	env.Files.PutBytes("velo0001", "plugins/ViaRewind-4.2.0.jar", networktest.Jar(map[string]string{
		"META-INF/MANIFEST.MF": networktest.Manifest("Implementation-Version", "4.2.0"),
		"velocity-plugin.json": `{"id":"viarewind","name":"ViaRewind","version":"${version}"}`,
	}))
	env.Files.PutBytes("velo0001", "plugins/Both.jar", networktest.Jar(map[string]string{
		"paper-plugin.yml":     "name: Both\nversion: ${project.version}\nmain: a.B\n",
		"velocity-plugin.json": `{"id":"both","version":"1.2.3"}`,
	}))
	list, err := network.ListPlugins(context.Background(), env.Env, "velo0001", "plugins")
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, "both", list[0].ID)
	assert.Equal(t, "1.2.3", list[0].Version, "another descriptor knows the version")
	assert.Equal(t, "viarewind", list[1].ID)
	assert.Equal(t, "4.2.0", list[1].Version, "the manifest knows the version")
}

func TestPluginCacheRowsWithoutSHA256AreReadAgain(t *testing.T) {
	env := networktest.NewEnv(t)
	env.Servers.Add(&models.Server{Identifier: "solo0001", Name: "Solo", Type: "minecraft-java"}, nil)
	jar := networktest.BukkitPlugin("LuckPerms", "5.4.100")
	env.Files.PutBytes("solo0001", "plugins/LuckPerms.jar", jar)
	list, err := network.ListPlugins(context.Background(), env.Env, "solo0001", "plugins")
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, sha256Hex(jar), list[0].SHA256)

	// a row cached by an older Fugu (no sha256) is read again once
	var row models.NetworkPluginCache
	require.NoError(t, env.DB.Where("server_id = ?", "solo0001").First(&row).Error)
	var info map[string]any
	require.NoError(t, json.Unmarshal([]byte(row.RawDescriptor), &info))
	delete(info, "sha256")
	raw, _ := json.Marshal(info)
	require.NoError(t, env.DB.Model(&models.NetworkPluginCache{}).Where("server_id = ?", "solo0001").Update("descriptor", string(raw)).Error)
	list, err = network.ListPlugins(context.Background(), env.Env, "solo0001", "plugins")
	require.NoError(t, err)
	assert.Equal(t, sha256Hex(jar), list[0].SHA256)
	require.NoError(t, env.DB.Where("server_id = ?", "solo0001").First(&row).Error)
	assert.Contains(t, row.RawDescriptor, sha256Hex(jar), "and cached with its sha256")
}

func TestSoftwareTabSwitchesBetweenPaperPurpurAndASP(t *testing.T) {
	env := aspServer(t)
	cs := aspCatalog(t, aspOld, aspNew)
	paperJar := networktest.PaperJar("paper", "26.3")
	cs.Set("/v3/projects/paper/versions/26.3/builds", []byte(fmt.Sprintf(`[{"id":40,"channel":"STABLE","downloads":{"server:default":{"name":"paper-26.3-40.jar","checksums":{"sha256":"%s"},"size":%d,"url":"BASE/dl/paper-26.3-40.jar"}}}]`,
		sha256Hex(paperJar), len(paperJar))))
	cs.Set("/dl/paper-26.3-40.jar", paperJar)
	catalog := network.NewCatalog(network.CatalogURLs{InfernalSuite: cs.URL, PaperMC: cs.URL, Purpur: cs.URL, Modrinth: cs.URL})
	network.CatalogFor = func(*network.Env) *network.Catalog { return catalog }

	v, err := network.BuildServerSoftwareView(context.Background(), env.Env, "asp00001", false)
	require.NoError(t, err)
	require.Len(t, v.Update.Switch, 1, "Purpur has no 26.3 build in this catalog")
	assert.Equal(t, network.SoftwareSwitchOption{Software: "paper", Name: "Paper", Version: "26.3", Build: "40", Channel: "stable"}, v.Update.Switch[0])

	req := network.ServerSoftwareRequest{Kind: network.SoftwareKindSoftware, Software: "paper"}
	plan, inv, _, err := network.PlanForServer(context.Background(), env.Env, "asp00001", req)
	require.NoError(t, err)
	require.Len(t, plan.Steps, 1)
	require.False(t, plan.Steps[0].Skip, plan.Steps[0].Notes)
	assert.Equal(t, "asp 26.3 (build 11111111) → paper 26.3 (build 40)", plan.Steps[0].Changes[0].Summary)
	assert.Contains(t, strings.Join(plan.Warnings, " "), "switches from asp to paper")
	described := network.DescribeServerPlan(plan, inv, "asp00001", req)
	require.Len(t, described.Items, 1)
	assert.Empty(t, described.Warnings, "a requested switch is not warned about")
	assert.Equal(t, network.SoftwarePlanItem{Change: "software", Name: "paper", From: "ASP 26.3 build 11111111", To: "Paper 26.3 build 40"}, described.Items[0])

	_, _, _, err = network.PlanForServer(context.Background(), env.Env, "asp00001", network.ServerSoftwareRequest{Kind: network.SoftwareKindSoftware, Software: "purpur"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Purpur has no build for Minecraft 26.3 yet")
	_, _, _, err = network.PlanForServer(context.Background(), env.Env, "asp00001", network.ServerSoftwareRequest{Kind: network.SoftwareKindSoftware, Software: "velocity"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Paper, Purpur and ASP can be switched between")
	_, _, _, err = network.PlanForServer(context.Background(), env.Env, "asp00001", network.ServerSoftwareRequest{Kind: network.SoftwareKindSoftware, Software: "paper", Version: "1.21.4"})
	require.Error(t, err, "going back is refused")

	assert.True(t, network.SoftwareSwitchable("paper", "asp"))
	assert.True(t, network.SoftwareSwitchable("purpur", "paper"))
	assert.False(t, network.SoftwareSwitchable("paper", "paper"))
	assert.False(t, network.SoftwareSwitchable("paper", "folia"))
	assert.False(t, network.SoftwareSwitchable("velocity", "waterfall"))
	assert.True(t, network.SoftwareSwitchable("spigot", "paper"), "Spigot can move to Paper")
	assert.False(t, network.SoftwareSwitchable("paper", "spigot"), "but nothing moves to Spigot")
}

func TestSpigotServerCanSwitchToPaper(t *testing.T) {
	network.InvalidateDetection()
	env := networktest.NewEnv(t)
	env.Servers.Add(&models.Server{Identifier: "spig0001", Name: "Lobby", Type: "minecraft-java"},
		&pufferpanel.Server{Execution: pufferpanel.Execution{Command: "java -jar spigot.jar nogui"}})
	env.Files.PutBytes("spig0001", "spigot.jar", networktest.PaperJar("spigot", "26.3"))
	cs := aspCatalog(t, aspOld, aspNew)
	paperJar := networktest.PaperJar("paper", "26.3")
	cs.Set("/v3/projects/paper/versions/26.3/builds", []byte(fmt.Sprintf(`[{"id":40,"channel":"STABLE","downloads":{"server:default":{"name":"paper-26.3-40.jar","checksums":{"sha256":"%s"},"size":%d,"url":"BASE/dl/paper-26.3-40.jar"}}}]`,
		sha256Hex(paperJar), len(paperJar))))
	cs.Set("/dl/paper-26.3-40.jar", paperJar)
	catalog := network.NewCatalog(network.CatalogURLs{InfernalSuite: cs.URL, PaperMC: cs.URL, Purpur: cs.URL, Modrinth: cs.URL})
	network.CatalogFor = func(*network.Env) *network.Catalog { return catalog }

	v, err := network.BuildServerSoftwareView(context.Background(), env.Env, "spig0001", false)
	require.NoError(t, err)
	assert.Equal(t, network.SoftwareSpigot, v.Software)
	assert.False(t, v.Update.Supported, "Spigot itself is not updated here")
	assert.Equal(t, network.SoftwareUpdateBuildTools, v.Update.Reason)
	require.NotEmpty(t, v.Update.Switch)
	assert.Equal(t, "paper", v.Update.Switch[0].Software)
	assert.Equal(t, "26.3", v.Update.Switch[0].Version)

	req := network.ServerSoftwareRequest{Kind: network.SoftwareKindSoftware, Software: "paper"}
	plan, _, _, err := network.PlanForServer(context.Background(), env.Env, "spig0001", req)
	require.NoError(t, err)
	require.Len(t, plan.Steps, 1)
	require.False(t, plan.Steps[0].Skip, plan.Steps[0].Notes)
	assert.Equal(t, "spigot 26.3 → paper 26.3 (build 40)", plan.Steps[0].Changes[0].Summary)

	// updating Spigot in place stays unsupported
	_, _, _, err = network.PlanForServer(context.Background(), env.Env, "spig0001", network.ServerSoftwareRequest{Kind: network.SoftwareKindSoftware})
	assert.ErrorIs(t, err, network.ErrSoftwareUnsupported)
}
