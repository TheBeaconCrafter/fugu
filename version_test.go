package pufferpanel_test

import (
	"testing"

	"github.com/pufferpanel/pufferpanel/v3"
)

func TestFormatVersion(t *testing.T) {
	tests := []struct {
		name    string
		version string
		hash    string
		want    string
	}{
		{name: "defaults", version: "nightly", hash: "unknown", want: "Fugu nightly (unknown)"},
		{name: "release", version: "3.0.0", hash: "abc1234", want: "Fugu 3.0.0 (abc1234)"},
		{name: "empty", version: "", hash: "", want: "Fugu  ()"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := pufferpanel.FormatVersion(tt.version, tt.hash); got != tt.want {
				t.Errorf("FormatVersion(%q, %q) = %q, want %q", tt.version, tt.hash, got, tt.want)
			}
		})
	}
}

func TestDisplayMatchesBuildVars(t *testing.T) {
	want := pufferpanel.FormatVersion(pufferpanel.Version, pufferpanel.Hash)
	if pufferpanel.Display != want {
		t.Errorf("Display = %q, want %q", pufferpanel.Display, want)
	}
}
