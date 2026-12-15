package config

import (
	"errors"
	"fmt"
	"github.com/spf13/viper"
	"os"
	"path/filepath"
	"strings"
)

func init() {
	if err := applyEnvAliases(os.Environ(), os.Setenv); err != nil {
		fmt.Fprintf(os.Stderr, "failed to apply %s_ environment variables: %s\n", EnvPrefix, err)
	}
	viper.SetEnvPrefix(LegacyEnvPrefix)
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	viper.AutomaticEnv()
}

// DefaultConfigFile is used when no config file was specified and none of the SystemConfigFiles exist.
const DefaultConfigFile = "config.json"

// SystemConfigFiles are checked in order when no config file was specified. The Fugu location comes first,
// the upstream PufferPanel location is kept so existing installs keep working without changes.
var SystemConfigFiles = []string{
	"/etc/fugu/config.json",
	"/etc/pufferpanel/config.json",
}

// LocateConfigFile returns the config file used when none is given explicitly:
// $FUGU_CONFIG, $PUFFER_CONFIG, /etc/fugu/config.json, /etc/pufferpanel/config.json,
// then ./config.json.
func LocateConfigFile() string {
	return resolveConfigFile("", os.LookupEnv, fileExists)
}

func LoadConfigFile(configFile string) error {
	configFile = resolveConfigFile(configFile, os.LookupEnv, fileExists)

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

// resolveConfigFile picks the config file to use. Precedence:
// explicit (--config) > FUGU_CONFIG > PUFFER_CONFIG > first existing SystemConfigFiles entry > DefaultConfigFile.
func resolveConfigFile(explicit string, lookup func(string) (string, bool), exists func(string) bool) string {
	if explicit != "" {
		return explicit
	}
	if fromEnv, ok := lookupEnv("CONFIG", lookup); ok {
		return fromEnv
	}
	for _, candidate := range SystemConfigFiles {
		if exists(candidate) {
			return candidate
		}
	}
	return DefaultConfigFile
}

func fileExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

var configFileNotFoundError viper.ConfigFileNotFoundError
