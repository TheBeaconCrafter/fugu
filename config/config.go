package config

import (
	"errors"
	"github.com/spf13/viper"
	"os"
	"path/filepath"
	"strings"
)

func init() {
	viper.SetEnvPrefix("PUFFER")
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	viper.AutomaticEnv()
}

// defaultConfigFiles are tried in order when no config file is given. Fugu's own location
// comes first so that, after a migration, commands never touch the PufferPanel install.
var defaultConfigFiles = []string{"/etc/fugu/config.json", "/etc/pufferpanel/config.json"}

// LocateConfigFile returns the config file used when none is given explicitly:
// $FUGU_CONFIG, $PUFFER_CONFIG, /etc/fugu/config.json, /etc/pufferpanel/config.json,
// then ./config.json.
func LocateConfigFile() string {
	for _, env := range []string{"FUGU_CONFIG", "PUFFER_CONFIG"} {
		if v := os.Getenv(env); v != "" {
			return v
		}
	}
	for _, p := range defaultConfigFiles {
		if _, err := os.Lstat(p); err == nil {
			return p
		}
	}
	return "config.json"
}

func LoadConfigFile(configFile string) error {
	if configFile == "" {
		configFile = LocateConfigFile()
	}

	viper.SetConfigFile(configFile)

	if err := viper.ReadInConfig(); err != nil {
		if !errors.As(err, &configFileNotFoundError) {
			return err
		}
	}

	if DataRootFolder.Value() == "" {
		//we need to set root and save it
		serversDir := ServersFolder.Value()
		err := DataRootFolder.Set(filepath.Dir(serversDir), true)
		if err != nil {
			return err
		}
	}

	return nil
}

var configFileNotFoundError viper.ConfigFileNotFoundError
