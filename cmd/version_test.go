package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/updatecheck"
)

func TestPrintCheckResult(t *testing.T) {
	latest := updatecheck.Release{TagName: "v3.2.0", HTMLURL: "https://example.invalid/r"}
	tests := []struct {
		name string
		res  updatecheck.Result
		want []string
		not  []string
	}{
		{
			name: "update",
			res:  updatecheck.Result{Current: "3.1.0", Latest: latest, UpdateAvailable: true, Comparable: true},
			want: []string{"Update available: 3.2.0 (installed: 3.1.0)", "apt-get install --only-upgrade fugu", "https://example.invalid/r"},
		},
		{
			name: "up to date",
			res:  updatecheck.Result{Current: "3.2.0", Latest: latest, Comparable: true},
			want: []string{"up to date (latest release: 3.2.0)"},
			not:  []string{"Update with"},
		},
		{
			name: "dev build",
			res:  updatecheck.Result{Current: "nightly", Latest: latest},
			want: []string{"development build (nightly)", "latest release is 3.2.0", "Update with"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			printCheckResult(&buf, tt.res, updatecheck.InstallDeb)
			for _, w := range tt.want {
				if !strings.Contains(buf.String(), w) {
					t.Errorf("output %q misses %q", buf.String(), w)
				}
			}
			for _, w := range tt.not {
				if strings.Contains(buf.String(), w) {
					t.Errorf("output %q contains %q", buf.String(), w)
				}
			}
		})
	}
}

func TestVersionSkipsConfigAndDoesNotCheckByDefault(t *testing.T) {
	if versionCmd.Annotations[skipConfigLoadAnnotation] != "true" {
		t.Error("version should not load the config")
	}
	f := versionCmd.Flags().Lookup("check")
	if f == nil || f.DefValue != "false" {
		t.Fatal("--check must exist and default to false (no network access unless asked)")
	}
}
