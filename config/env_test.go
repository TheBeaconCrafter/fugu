package config

import (
	"os"
	"testing"
)

func TestApplyEnvAliases(t *testing.T) {
	tests := []struct {
		name    string
		environ []string
		want    map[string]string
	}{
		{name: "nothing set", environ: nil, want: map[string]string{}},
		{name: "fugu only", environ: []string{"FUGU_WEB_HOST=1.2.3.4:80"}, want: map[string]string{"PUFFER_WEB_HOST": "1.2.3.4:80"}},
		{name: "puffer only is left alone", environ: []string{"PUFFER_WEB_HOST=x"}, want: map[string]string{}},
		{name: "empty fugu ignored", environ: []string{"FUGU_WEB_HOST="}, want: map[string]string{}},
		{name: "bare prefix ignored", environ: []string{"FUGU_=x", "FUGU=x"}, want: map[string]string{}},
		{name: "unrelated ignored", environ: []string{"HOME=/root", "XFUGU_A=b"}, want: map[string]string{}},
		{name: "value containing equals", environ: []string{"FUGU_PANEL_DATABASE_URL=a=b"}, want: map[string]string{"PUFFER_PANEL_DATABASE_URL": "a=b"}},
		{
			name:    "multiple",
			environ: []string{"FUGU_CONFIG=/etc/fugu/config.json", "FUGU_LOGS=/var/log/fugu"},
			want:    map[string]string{"PUFFER_CONFIG": "/etc/fugu/config.json", "PUFFER_LOGS": "/var/log/fugu"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := map[string]string{}
			err := applyEnvAliases(tt.environ, func(k, v string) error {
				got[k] = v
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			for k, v := range tt.want {
				if got[k] != v {
					t.Errorf("%s = %q, want %q", k, got[k], v)
				}
			}
		})
	}
}

func TestLookupEnv(t *testing.T) {
	tests := []struct {
		name   string
		env    map[string]string
		want   string
		wantOk bool
	}{
		{name: "none", env: map[string]string{}, want: "", wantOk: false},
		{name: "puffer only", env: map[string]string{"PUFFER_X": "p"}, want: "p", wantOk: true},
		{name: "fugu only", env: map[string]string{"FUGU_X": "f"}, want: "f", wantOk: true},
		{name: "fugu wins", env: map[string]string{"FUGU_X": "f", "PUFFER_X": "p"}, want: "f", wantOk: true},
		{name: "empty fugu falls back", env: map[string]string{"FUGU_X": "", "PUFFER_X": "p"}, want: "p", wantOk: true},
		{name: "both empty", env: map[string]string{"FUGU_X": "", "PUFFER_X": ""}, want: "", wantOk: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := lookupEnv("X", func(k string) (string, bool) {
				v, ok := tt.env[k]
				return v, ok
			})
			if got != tt.want || ok != tt.wantOk {
				t.Errorf("lookupEnv = (%q, %v), want (%q, %v)", got, ok, tt.want, tt.wantOk)
			}
		})
	}
}

func TestIsPanelEnvVar(t *testing.T) {
	tests := map[string]bool{
		"PUFFER_PANEL_TOKEN":         true,
		"FUGU_PANEL_TOKEN":           true,
		"PUFFERPANEL_SERVER_COMMAND": false,
		"FUGUX":                      false,
		"HOME":                       false,
		"":                           false,
	}
	for key, want := range tests {
		t.Run(key, func(t *testing.T) {
			if got := IsPanelEnvVar(key); got != want {
				t.Errorf("IsPanelEnvVar(%q) = %v, want %v", key, got, want)
			}
		})
	}
}

// TestEnvPrecedenceThroughViper checks the real wiring: FUGU_ beats PUFFER_, PUFFER_ still works alone.
func TestEnvPrecedenceThroughViper(t *testing.T) {
	tests := []struct {
		name   string
		fugu   string
		puffer string
		want   string
	}{
		{name: "neither set uses default", want: "0.0.0.0:8080"},
		{name: "puffer only", puffer: "10.0.0.1:1", want: "10.0.0.1:1"},
		{name: "fugu only", fugu: "10.0.0.2:2", want: "10.0.0.2:2"},
		{name: "both set fugu wins", fugu: "10.0.0.3:3", puffer: "10.0.0.4:4", want: "10.0.0.3:3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// t.Setenv restores the previous values afterwards, including the PUFFER_ value set by the alias.
			t.Setenv("FUGU_WEB_HOST", tt.fugu)
			t.Setenv("PUFFER_WEB_HOST", tt.puffer)
			if err := applyEnvAliases(os.Environ(), os.Setenv); err != nil {
				t.Fatal(err)
			}
			if got := WebHost.Value(); got != tt.want {
				t.Errorf("WebHost = %q, want %q", got, tt.want)
			}
		})
	}
}
