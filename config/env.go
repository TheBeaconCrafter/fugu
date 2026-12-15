package config

import (
	"os"
	"strings"
)

const (
	// EnvPrefix is the preferred prefix for environment variable overrides (FUGU_WEB_HOST, ...).
	EnvPrefix = "FUGU"
	// LegacyEnvPrefix is the upstream PufferPanel prefix (PUFFER_WEB_HOST, ...). It keeps working.
	LegacyEnvPrefix = "PUFFER"
)

// applyEnvAliases mirrors every non-empty FUGU_* variable onto the matching PUFFER_* name, so that viper
// (which only supports a single prefix) and all code that reads PUFFER_* directly see the FUGU_ value.
// If both are set, FUGU_ wins. Empty FUGU_ values are ignored, matching viper's default of treating empty
// environment variables as unset.
func applyEnvAliases(environ []string, setenv func(key, value string) error) error {
	for _, kv := range environ {
		key, value, ok := strings.Cut(kv, "=")
		if !ok || value == "" {
			continue
		}
		suffix, found := strings.CutPrefix(key, EnvPrefix+"_")
		if !found || suffix == "" {
			continue
		}
		if err := setenv(LegacyEnvPrefix+"_"+suffix, value); err != nil {
			return err
		}
	}
	return nil
}

// LookupEnv returns the value of FUGU_<name>, falling back to PUFFER_<name>. Empty values count as unset.
func LookupEnv(name string) (string, bool) {
	return lookupEnv(name, os.LookupEnv)
}

func lookupEnv(name string, lookup func(string) (string, bool)) (string, bool) {
	for _, prefix := range []string{EnvPrefix, LegacyEnvPrefix} {
		if v, ok := lookup(prefix + "_" + name); ok && v != "" {
			return v, true
		}
	}
	return "", false
}

// IsPanelEnvVar reports whether an environment variable name belongs to the panel's own configuration
// (FUGU_* or PUFFER_*). Such variables must not be passed on to game server processes.
func IsPanelEnvVar(key string) bool {
	return strings.HasPrefix(key, EnvPrefix+"_") || strings.HasPrefix(key, LegacyEnvPrefix+"_")
}
