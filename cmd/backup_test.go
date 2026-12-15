package main

import (
	"testing"
)

func TestResolveConfigPath(t *testing.T) {
	tests := []struct {
		name     string
		explicit string
		fugu     string
		puffer   string
		want     string
	}{
		{"explicit wins", "/x/config.json", "/fugu.json", "/puffer.json", "/x/config.json"},
		{"FUGU_CONFIG before PUFFER_CONFIG", "", "/fugu.json", "/puffer.json", "/fugu.json"},
		{"PUFFER_CONFIG", "", "", "/puffer.json", "/puffer.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("FUGU_CONFIG", tt.fugu)
			t.Setenv("PUFFER_CONFIG", tt.puffer)
			if got := resolveConfigPath(tt.explicit); got != tt.want {
				t.Fatalf("got %q want %q", got, tt.want)
			}
		})
	}
}

func TestHumanBytes(t *testing.T) {
	tests := map[int64]string{0: "0 B", 1023: "1023 B", 1024: "1.0 KiB", 1536: "1.5 KiB", 5 << 30: "5.0 GiB"}
	for in, want := range tests {
		if got := humanBytes(in); got != want {
			t.Errorf("humanBytes(%d) = %q want %q", in, got, want)
		}
	}
}

func TestBackupCommandsRegisteredAndSkipGlobalConfig(t *testing.T) {
	for _, args := range [][]string{
		{"backup", "create"},
		{"backup", "verify", "x.tar.gz"},
		{"backup", "restore", "x.tar.gz", "--dry-run"},
		{"migrate", "--dry-run"},
		{"--config", "/etc/x.json", "backup", "create", "--output", "o.tar.gz"},
	} {
		cmd, _, err := rootCmd.Find(args)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if cmd.Annotations[skipConfigLoadAnnotation] != "true" {
			t.Errorf("%v resolved to %q without the skip annotation", args, cmd.CommandPath())
		}
	}
	cmd, _, err := rootCmd.Find([]string{"db", "migrate"})
	if err != nil || cmd.Annotations[skipConfigLoadAnnotation] == "true" {
		t.Errorf("db migrate must keep loading the config: %v", err)
	}
}
