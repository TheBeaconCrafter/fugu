package backup

import (
	"errors"
	"testing"
)

func TestValidateEntryName(t *testing.T) {
	tests := []struct {
		name    string
		want    string
		wantErr bool
	}{
		{"dataroot/servers/a.json", "dataroot/servers/a.json", false},
		{"dataroot/servers/", "dataroot/servers", false},
		{"config/config.json", "config/config.json", false},
		{"a/..b/c", "a/..b/c", false},
		{"", "", true},
		{".", "", true},
		{"/etc/passwd", "", true},
		{"\\evil", "", true},
		{"C:/evil", "", true},
		{"../evil", "", true},
		{"dataroot/../../evil", "", true},
		{"dataroot/..", "", true},
		{"dataroot/./x", "", true},
		{"dataroot//x", "", true},
		{"dataroot\\..\\x", "", true},
		{"data\x00root/x", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ValidateEntryName(tt.name)
			if tt.wantErr {
				if !errors.Is(err, ErrUnsafePath) {
					t.Fatalf("expected ErrUnsafePath, got %v (%q)", err, got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("got %q want %q", got, tt.want)
			}
		})
	}
}

func TestValidateSymlink(t *testing.T) {
	tests := []struct {
		rel, link string
		ok        bool
	}{
		{"servers/a/link", "file", true},
		{"servers/a/link", "../b/file", true},
		{"servers/a/link", "../../x", true},
		{"servers/a/link", "../../../x", false},
		{"link", "..", false},
		{"link", ".", true},
		{"a/link", "/etc/passwd", false},
		{"a/link", "", false},
		{"a/link", "b/../../..", false},
		{"a/link", "\\windows", false},
		{"a/link", "x\x00", false},
	}
	for _, tt := range tests {
		t.Run(tt.rel+"->"+tt.link, func(t *testing.T) {
			err := ValidateSymlink(tt.rel, tt.link)
			if tt.ok && err != nil {
				t.Fatalf("unexpected error %v", err)
			}
			if !tt.ok && !errors.Is(err, ErrUnsafePath) {
				t.Fatalf("expected ErrUnsafePath, got %v", err)
			}
		})
	}
}
