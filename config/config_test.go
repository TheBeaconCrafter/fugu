package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveConfigFile(t *testing.T) {
	const fuguEtc = "/etc/fugu/config.json"
	const pufferEtc = "/etc/pufferpanel/config.json"

	tests := []struct {
		name     string
		explicit string
		env      map[string]string
		existing []string
		want     string
	}{
		{name: "nothing falls back to cwd", want: "config.json"},
		{name: "legacy etc path", existing: []string{pufferEtc}, want: pufferEtc},
		{name: "fugu etc path", existing: []string{fuguEtc}, want: fuguEtc},
		{name: "fugu etc beats legacy etc", existing: []string{fuguEtc, pufferEtc}, want: fuguEtc},
		{name: "PUFFER_CONFIG beats etc", env: map[string]string{"PUFFER_CONFIG": "/p.json"}, existing: []string{fuguEtc}, want: "/p.json"},
		{name: "FUGU_CONFIG beats PUFFER_CONFIG", env: map[string]string{"FUGU_CONFIG": "/f.json", "PUFFER_CONFIG": "/p.json"}, want: "/f.json"},
		{name: "empty FUGU_CONFIG falls back", env: map[string]string{"FUGU_CONFIG": "", "PUFFER_CONFIG": "/p.json"}, want: "/p.json"},
		{name: "empty env ignored", env: map[string]string{"FUGU_CONFIG": "", "PUFFER_CONFIG": ""}, existing: []string{pufferEtc}, want: pufferEtc},
		{name: "explicit flag beats everything", explicit: "/x.json", env: map[string]string{"FUGU_CONFIG": "/f.json"}, existing: []string{fuguEtc}, want: "/x.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lookup := func(k string) (string, bool) {
				v, ok := tt.env[k]
				return v, ok
			}
			exists := func(p string) bool {
				for _, e := range tt.existing {
					if e == p {
						return true
					}
				}
				return false
			}
			if got := resolveConfigFile(tt.explicit, lookup, exists); got != tt.want {
				t.Errorf("resolveConfigFile = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCompanyNameDefault(t *testing.T) {
	tests := []struct {
		name   string
		config string
		want   string
	}{
		{name: "new install defaults to Fugu", config: `{}`, want: "Fugu"},
		{name: "stored setting is kept", config: `{"panel":{"settings":{"companyName":"PufferPanel"}}}`, want: "PufferPanel"},
		{name: "custom stored setting is kept", config: `{"panel":{"settings":{"companyName":"My Servers"}}}`, want: "My Servers"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("FUGU_PANEL_SETTINGS_COMPANYNAME", "")
			t.Setenv("PUFFER_PANEL_SETTINGS_COMPANYNAME", "")
			dir := t.TempDir()
			file := filepath.Join(dir, "config.json")
			if err := os.WriteFile(file, []byte(tt.config), 0644); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PUFFER_DAEMON_DATA_ROOT", dir)
			if err := LoadConfigFile(file); err != nil {
				t.Fatal(err)
			}
			if got := CompanyName.Value(); got != tt.want {
				t.Errorf("CompanyName = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLocateConfigFile(t *testing.T) {
	dir := t.TempDir()
	fugu := filepath.Join(dir, "fugu.json")
	puffer := filepath.Join(dir, "pufferpanel.json")
	orig := SystemConfigFiles
	SystemConfigFiles = []string{fugu, puffer}
	t.Cleanup(func() { SystemConfigFiles = orig })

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
