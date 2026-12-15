package updatecheck

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func releaseServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Accept"); got != "application/vnd.github+json" {
			t.Errorf("Accept header = %q", got)
		}
		if r.Header.Get("User-Agent") == "" {
			t.Error("no User-Agent sent (GitHub rejects those requests)")
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestCheck(t *testing.T) {
	const body = `{"tag_name":"v3.2.0","html_url":"https://example.invalid/releases/v3.2.0","name":"x"}`
	tests := []struct {
		current    string
		update     bool
		comparable bool
	}{
		{"3.1.0", true, true},
		{"3.2.0", false, true},
		{"3.2.0+git4.abcdef12", false, true},
		{"3.1.9+git4.abcdef12", true, true},
		{"3.3.0", false, true},
		{"3.2.0-rc1", true, true},
		{"nightly", false, false},
		{"0.0.0+git4343.a1663e0a", true, true},
	}
	srv := releaseServer(t, http.StatusOK, body)
	for _, tt := range tests {
		t.Run(tt.current, func(t *testing.T) {
			res, err := Check(context.Background(), srv.Client(), srv.URL, tt.current, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			if res.Latest.Version() != "3.2.0" || res.Latest.HTMLURL == "" {
				t.Errorf("latest = %+v", res.Latest)
			}
			if res.UpdateAvailable != tt.update || res.Comparable != tt.comparable {
				t.Errorf("update=%v comparable=%v, want %v %v", res.UpdateAvailable, res.Comparable, tt.update, tt.comparable)
			}
		})
	}
}

func TestCheckErrors(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"not found", http.StatusNotFound, `{"message":"Not Found"}`, "404"},
		{"rate limited", http.StatusForbidden, `{"message":"API rate limit exceeded"}`, "403"},
		{"bad json", http.StatusOK, `<html>`, "reading release"},
		{"no tag", http.StatusOK, `{"name":"x"}`, "without tag_name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := releaseServer(t, tt.status, tt.body)
			_, err := Check(context.Background(), srv.Client(), srv.URL, "3.0.0", time.Second)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tt.want)
			}
		})
	}
}

func TestCheckTimesOutFast(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() {
		close(release)
		srv.Close()
	})

	start := time.Now()
	_, err := Check(context.Background(), srv.Client(), srv.URL, "3.0.0", 200*time.Millisecond)
	elapsed := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "no answer") {
		t.Fatalf("err = %v, want a timeout", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("check took %s, the timeout is not applied", elapsed)
	}
}

func TestDefaultTimeoutIsShort(t *testing.T) {
	if DefaultTimeout > 10*time.Second {
		t.Fatalf("DefaultTimeout = %s, a version check must not hang", DefaultTimeout)
	}
}

func TestURLEnv(t *testing.T) {
	t.Setenv(URLEnv, "")
	if URL() != DefaultURL {
		t.Errorf("URL() = %q", URL())
	}
	t.Setenv(URLEnv, "http://127.0.0.1:1/latest")
	if URL() != "http://127.0.0.1:1/latest" {
		t.Errorf("URL() = %q", URL())
	}
}

func TestCompare(t *testing.T) {
	tests := []struct {
		a, b string
		want int
		ok   bool
	}{
		{"3.0.0", "3.0.0", 0, true},
		{"v3.0.0", "3.0.0", 0, true},
		{"3.0.0", "3.0.1", -1, true},
		{"3.10.0", "3.9.0", 1, true},
		{"3.0.0-rc1", "3.0.0", -1, true},
		{"3.0.0-rc.2", "3.0.0-rc.10", -1, true},
		{"3.0.0-alpha", "3.0.0-beta", -1, true},
		{"3.0.0-1", "3.0.0-alpha", -1, true},
		{"3.0.0+git3.abc", "3.0.0", 1, true},
		{"3.0.0+build5", "3.0.0", 0, true},
		{"nightly", "3.0.0", 0, false},
		{"3.0", "3.0.0", 0, false},
		{"3.0.x", "3.0.0", 0, false},
		{"3.0.0-", "3.0.0", 0, false},
		{"", "3.0.0", 0, false},
	}
	for _, tt := range tests {
		got, ok := Compare(tt.a, tt.b)
		if got != tt.want || ok != tt.ok {
			t.Errorf("Compare(%q, %q) = %d, %v; want %d, %v", tt.a, tt.b, got, ok, tt.want, tt.ok)
		}
	}
}

func TestDetectInstallation(t *testing.T) {
	mk := func(t *testing.T, files ...string) string {
		root := t.TempDir()
		for _, f := range files {
			p := filepath.Join(root, f)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return root
	}
	tests := []struct {
		name  string
		files []string
		want  Installation
	}{
		{"deb", []string{"/var/lib/dpkg/info/fugu.list", "/usr/sbin/fugu"}, InstallDeb},
		{"rpm", []string{"/usr/bin/rpm", "/usr/bin/dnf", "/usr/sbin/fugu"}, InstallRPM},
		{"docker image", []string{"/.dockerenv", "/pufferpanel/bin/fugu"}, InstallDocker},
		{"deb in a container", []string{"/.dockerenv", "/var/lib/dpkg/info/fugu.list", "/usr/sbin/fugu"}, InstallDeb},
		{"source build", []string{"/usr/bin/rpm"}, InstallUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := DetectInstallation(mk(t, tt.files...)); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestUpdateCommand(t *testing.T) {
	for inst, want := range map[Installation]string{
		InstallDeb:     "apt-get install --only-upgrade fugu",
		InstallRPM:     "dnf upgrade --refresh fugu",
		InstallDocker:  "docker pull ghcr.io/thebeaconcrafter/pufferpanel:3.2.0",
		InstallUnknown: "install.sh | sudo bash",
	} {
		if got := UpdateCommand(inst, "3.2.0"); !strings.Contains(got, want) {
			t.Errorf("UpdateCommand(%v) = %q, want it to contain %q", inst, got, want)
		}
	}
}
