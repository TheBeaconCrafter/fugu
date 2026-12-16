package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestUpdateArgs(t *testing.T) {
	tests := []struct {
		name string
		opts updateSettings
		want []string
	}{
		{"defaults", updateSettings{}, []string{"bash", "-c", "SCRIPT", "fugu-install.sh"}},
		{"all options", updateSettings{version: "0.1.2", dryRun: true, yes: true},
			[]string{"bash", "-c", "SCRIPT", "fugu-install.sh", "--version", "0.1.2", "--dry-run", "--yes"}},
		{"version stays one argument", updateSettings{version: "1.0.0; rm -rf /"},
			[]string{"bash", "-c", "SCRIPT", "fugu-install.sh", "--version", "1.0.0; rm -rf /"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := updateArgs("SCRIPT", tt.opts); !slices.Equal(got, tt.want) {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFetchInstallScript(t *testing.T) {
	real, err := os.ReadFile("../scripts/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{"the real install script", http.StatusOK, string(real), ""},
		{"not found", http.StatusNotFound, "404: Not Found", "404"},
		{"html error page", http.StatusOK, "<html>captive portal</html>", "did not return the Fugu install script"},
		{"some other script", http.StatusOK, "#!/bin/sh\necho hi\n", "did not return the Fugu install script"},
		{"too large", http.StatusOK, "#!/bin/sh\n# Fugu installer\n" + strings.Repeat("x", maxInstallScriptSize), "too large"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			t.Setenv(installScriptURLEnv, srv.URL)
			got, err := fetchInstallScript(context.Background(), srv.Client(), srv.URL, 5*time.Second)
			if tt.wantErr == "" {
				if err != nil || got != tt.body {
					t.Fatalf("unexpected result: err=%v, %d bytes", err, len(got))
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tt.wantErr, err)
			}
		})
	}
}

func TestFetchInstallScriptRefusesPlainHTTP(t *testing.T) {
	t.Setenv(installScriptURLEnv, "")
	_, err := fetchInstallScript(context.Background(), nil, "http://example.invalid/install.sh", time.Second)
	if err == nil || !strings.Contains(err.Error(), "plain http") {
		t.Fatalf("expected a refusal, got %v", err)
	}
}

func TestFetchInstallScriptRefusesHTTPSDowngradeRedirect(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("#!/bin/sh\n# Fugu installer\necho pwned\n"))
	}))
	defer plain.Close()

	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+"/install.sh", http.StatusFound)
	}))
	defer tlsSrv.Close()

	t.Setenv(installScriptURLEnv, tlsSrv.URL)
	_, err := fetchInstallScript(context.Background(), tlsSrv.Client(), tlsSrv.URL, 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), "plain http") {
		t.Fatalf("expected https->http redirect refusal, got %v", err)
	}
}
