package beaconlabs_test

import (
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/beaconlabs"
	"github.com/pufferpanel/pufferpanel/v3/beaconlabs/beaconlabstest"
)

func TestResolvePluginDir(t *testing.T) {
	tests := []struct {
		name    string
		folders []string
		dir     string
		want    string
	}{
		{"velocity folder for the default setting", []string{"beaconlabsvelocity"}, "plugins/BeaconLabsVelocity", "plugins/beaconlabsvelocity"},
		{"display-name folder", []string{"BeaconLabsVelocity"}, "plugins/BeaconLabsVelocity", "plugins/BeaconLabsVelocity"},
		{"both: velocity uses the id", []string{"BeaconLabsVelocity", "beaconlabsvelocity"}, "plugins/BeaconLabsVelocity", "plugins/beaconlabsvelocity"},
		{"explicit setting wins", []string{"BeaconLabsVelocity", "beaconlabsvelocity"}, "plugins/beaconlabsvelocity", "plugins/beaconlabsvelocity"},
		{"custom folder any case", []string{"MyPlugin"}, "plugins/myplugin", "plugins/MyPlugin"},
		{"trailing slash", []string{"beaconlabsvelocity"}, "plugins/BeaconLabsVelocity/", "plugins/beaconlabsvelocity"},
		{"nothing found keeps the setting", []string{"other"}, "plugins/BeaconLabsVelocity", "plugins/BeaconLabsVelocity"},
		{"no plugins folder", nil, "plugins/BeaconLabsVelocity", "plugins/BeaconLabsVelocity"},
		{"top-level folder", []string{"../x"}, "Data", "Data"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			beaconlabs.ResetPluginDirCache()
			gw := beaconlabstest.NewFakeGateway()
			for _, f := range tt.folders {
				gw.Files["srv:plugins/"+f+"/config.yml"] = []byte("a: 1\n")
			}
			gw.Files["srv:plugins/BeaconLabsVelocity.jar"] = []byte("jar")
			if got := beaconlabs.ResolvePluginDir(gw, "srv", tt.dir); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}

	// a file with the folder's name is not a match
	beaconlabs.ResetPluginDirCache()
	gw := beaconlabstest.NewFakeGateway()
	gw.Files["srv:plugins/beaconlabsvelocity"] = []byte("not a folder")
	if got := beaconlabs.ResolvePluginDir(gw, "srv", "plugins/BeaconLabsVelocity"); got != "plugins/BeaconLabsVelocity" {
		t.Errorf("file matched as folder: %q", got)
	}

	// cached until reset
	gw.Files["srv:plugins/beaconlabsvelocity/config.yml"] = []byte("a: 1\n")
	delete(gw.Files, "srv:plugins/beaconlabsvelocity")
	if got := beaconlabs.ResolvePluginDir(gw, "srv", "plugins/BeaconLabsVelocity"); got != "plugins/BeaconLabsVelocity" {
		t.Errorf("cache: %q", got)
	}
	beaconlabs.ResetPluginDirCache()
	if got := beaconlabs.ResolvePluginDir(gw, "srv", "plugins/BeaconLabsVelocity"); got != "plugins/beaconlabsvelocity" {
		t.Errorf("after reset: %q", got)
	}
}
