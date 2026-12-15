package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLocateConfigFile(t *testing.T) {
	dir := t.TempDir()
	fugu := filepath.Join(dir, "fugu.json")
	puffer := filepath.Join(dir, "pufferpanel.json")
	orig := defaultConfigFiles
	defaultConfigFiles = []string{fugu, puffer}
	t.Cleanup(func() { defaultConfigFiles = orig })

	tests := []struct {
		name      string
		fuguEnv   string
		pufferEnv string
		files     []string
		want      string
	}{
		{"nothing", "", "", nil, "config.json"},
		{"pufferpanel install only", "", "", []string{puffer}, puffer},
		{"fugu preferred over pufferpanel", "", "", []string{fugu, puffer}, fugu},
		{"PUFFER_CONFIG wins over files", "", "/x/puffer.json", []string{fugu}, "/x/puffer.json"},
		{"FUGU_CONFIG wins over PUFFER_CONFIG", "/x/fugu.json", "/x/puffer.json", nil, "/x/fugu.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_ = os.Remove(fugu)
			_ = os.Remove(puffer)
			for _, f := range tt.files {
				if err := os.WriteFile(f, []byte("{}"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("FUGU_CONFIG", tt.fuguEnv)
			t.Setenv("PUFFER_CONFIG", tt.pufferEnv)
			if got := LocateConfigFile(); got != tt.want {
				t.Fatalf("got %q want %q", got, tt.want)
			}
		})
	}
}
