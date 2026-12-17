package seed

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"gorm.io/gorm"
)

// The demo Minecraft network: a Velocity proxy and three Paper backends, so the
// network screens and the Software tab have something to show. The demo
// container cannot run Java, so these servers stay offline; the network reads
// their files (velocity.toml, version_history.json, the jars) to detect them.
const (
	NetworkProxyID    = "demo-proxy"
	NetworkLobbyID    = "demo-net-lobby"
	NetworkSurvivalID = "demo-net-survival"
	NetworkEventID    = "demo-net-event"
)

// NetworkEventLifetime is how long the seeded temporary server lives after seeding.
const NetworkEventLifetime = 7 * 24 * time.Hour

// demoJar is a small jar generated at seed time: its entries are what Fugu reads
// (the manifest, versions.list, plugin descriptors), no classes.
type demoJar struct {
	Path    string
	Entries map[string]string
}

func manifest(kv ...string) string {
	s := "Manifest-Version: 1.0\r\n"
	for i := 0; i+1 < len(kv); i += 2 {
		s += kv[i] + ": " + kv[i+1] + "\r\n"
	}
	return s + "\r\n"
}

func paperJar(mc string) demoJar {
	return demoJar{Path: "server.jar", Entries: map[string]string{
		"META-INF/MANIFEST.MF":   manifest("Main-Class", "io.papermc.paperclip.Main"),
		"META-INF/versions.list": "0000\tpaper-" + mc + "\tpaper-" + mc + ".jar\n",
	}}
}

// aspJar is an AdvancedSlimePaper server jar (a paperclip bundle of aspaper-<mc>.jar).
func aspJar(mc string) demoJar {
	return demoJar{Path: "server.jar", Entries: map[string]string{
		"META-INF/MANIFEST.MF":   manifest("Main-Class", "io.papermc.paperclip.Main"),
		"META-INF/versions.list": "0000\t" + mc + "\t" + mc + "/aspaper-" + mc + ".jar\n",
	}}
}

// paperPlugin is a plugin jar with a paper-plugin.yml.
func paperPlugin(file, name, version string) demoJar {
	return demoJar{Path: "plugins/" + file, Entries: map[string]string{
		"paper-plugin.yml": "name: " + name + "\nversion: '" + version + "'\nmain: demo.Plugin\napi-version: '1.21'\n",
	}}
}

func bukkitPlugin(file, name, version string) demoJar {
	return demoJar{Path: "plugins/" + file, Entries: map[string]string{
		"plugin.yml": "name: " + name + "\nversion: '" + version + "'\nmain: demo.Plugin\napi-version: '1.21'\n",
	}}
}

func velocityPlugin(file, id, name, version string) demoJar {
	return demoJar{Path: "plugins/" + file, Entries: map[string]string{
		"velocity-plugin.json": `{"id":"` + id + `","name":"` + name + `","version":"` + version + `","main":"demo.Plugin"}`,
	}}
}

// networkJars lists the generated jars per demo server. The versions are a bit
// old on purpose, so the update buttons have something to offer.
func networkJars(serverID string) []demoJar {
	switch serverID {
	case NetworkProxyID:
		return []demoJar{
			{Path: "server.jar", Entries: map[string]string{
				"META-INF/MANIFEST.MF": manifest("Main-Class", "com.velocitypowered.proxy.Velocity",
					"Implementation-Version", "3.4.0-SNAPSHOT (git-6f1b2c3d-b480)"),
			}},
			velocityPlugin("LuckPerms-Velocity-5.4.145.jar", "luckperms", "LuckPerms", "5.4.145"),
			velocityPlugin("BeaconLabsVelocity-1.8.0.jar", "beaconlabsvelocity", "BeaconLabsVelocity", "1.8.0"),
			velocityPlugin("PufferLinkV-1.1.0.jar", "pufferlinkv", "PufferLinkV", "1.1.0"),
		}
	case NetworkLobbyID:
		return []demoJar{
			paperJar("1.21.4"),
			bukkitPlugin("LuckPerms-Bukkit-5.4.145.jar", "LuckPerms", "5.4.145"),
			bukkitPlugin("PlaceholderAPI-2.11.6.jar", "PlaceholderAPI", "2.11.6"),
			bukkitPlugin("BeaconLabsCore-1.3.0.jar", "BeaconLabsCore", "1.3.0"),
			bukkitPlugin("BeaconLabsLobby-1.6.2.jar", "BeaconLabsLobby", "1.6.2"),
			bukkitPlugin("BeaconLabsVelocityLink-1.1.2.jar", "BeaconLabsVelocityLink", "1.1.2"),
		}
	case NetworkSurvivalID:
		return []demoJar{
			paperJar("1.21.4"),
			bukkitPlugin("LuckPerms-Bukkit-5.4.145.jar", "LuckPerms", "5.4.145"),
			bukkitPlugin("ViaVersion-5.2.1.jar", "ViaVersion", "5.2.1"),
			bukkitPlugin("spark-1.10.119-bukkit.jar", "spark", "1.10.119"),
			bukkitPlugin("BeaconLabsVelocityLink-1.1.2.jar", "BeaconLabsVelocityLink", "1.1.2"),
		}
	case NetworkEventID:
		// an AdvancedSlimePaper server: its build and the ASP plugin are matched by sha256, and it can switch to
		// Paper or Purpur from the Software tab
		return []demoJar{
			aspJar("1.21.4"),
			bukkitPlugin("LuckPerms-Bukkit-5.4.145.jar", "LuckPerms", "5.4.145"),
			bukkitPlugin("BeaconLabsVelocityLink-1.1.2.jar", "BeaconLabsVelocityLink", "1.1.2"),
			paperPlugin("asp-plugin-4.2.0-SNAPSHOT.jar", "ASPaperPlugin", "fbf3b28a711c8f67cbec1b5afd6f304eed563d7e"),
			paperPlugin("FancyHolograms-2.4.0.jar", "FancyHolograms", "2.4.0"),
		}
	}
	return nil
}

func (j demoJar) bytes() ([]byte, error) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, name := range sortedKeys(j.Entries) {
		f, err := w.Create(name)
		if err != nil {
			return nil, err
		}
		if _, err = f.Write([]byte(j.Entries[name])); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// writeNetworkJars writes a demo server's generated jars into dir. Files that
// already exist are left untouched.
func writeNetworkJars(dir, serverID string, counter *Counter) error {
	for _, j := range networkJars(serverID) {
		target := filepath.Join(dir, filepath.FromSlash(path.Clean("/"+j.Path)))
		if _, err := os.Stat(target); err == nil {
			counter.add(false)
			continue
		}
		data, err := j.bytes()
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

// seedNetwork marks the event server as a temporary server the network created,
// the same row a spin-up with a lifetime writes. An existing row is left alone.
func seedNetwork(tx *gorm.DB, now time.Time) error {
	var row models.NetworkMember
	err := tx.Where("server_id = ?", NetworkEventID).First(&row).Error
	if err == nil {
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	until := now.Add(NetworkEventLifetime).UTC().Truncate(time.Minute)
	row = models.NetworkMember{
		ServerID:                 NetworkEventID,
		TemporaryUntil:           &until,
		TeardownWhenEmptyMinutes: 30,
		CreatedByNetwork:         true,
		Notes:                    "Weekend build event, seeded by the demo.",
	}
	if err = tx.Create(&row).Error; err != nil {
		return fmt.Errorf("marking %s temporary: %w", NetworkEventID, err)
	}
	return nil
}

// AccessShareLifetime is how long the player's seeded access to the event server lasts.
const AccessShareLifetime = 48 * time.Hour

// seedAccessExpiry makes the player's access to the event server time-limited (docs/features/server-access.md).
// An existing end is left alone.
func seedAccessExpiry(tx *gorm.DB, player *models.User, now time.Time) error {
	if player == nil {
		return nil
	}
	sa := &services.ServerAccess{DB: tx}
	end, err := sa.Expiry(NetworkEventID, player.ID)
	if err != nil || end != nil {
		return err
	}
	until := now.Add(AccessShareLifetime).UTC().Truncate(time.Minute)
	return sa.SetExpiry(NetworkEventID, player.ID, &until, 0)
}
