package services

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/stretchr/testify/assert"
)

func TestCheckWebSocketOrigin(t *testing.T) {
	oldMaster := config.MasterUrl.Value()
	_ = config.MasterUrl.Set("https://panel.example.com", false)
	t.Cleanup(func() { _ = config.MasterUrl.Set(oldMaster, false) })

	tests := []struct {
		name   string
		host   string
		origin string
		want   bool
	}{
		{"no origin header (non-browser client)", "panel.example.com", "", true},
		{"same host origin", "panel.example.com", "https://panel.example.com", true},
		{"same host with port", "localhost:8080", "http://localhost:8080", true},
		{"matches masterUrl behind proxy", "127.0.0.1:8080", "https://panel.example.com", true},
		{"cross-site origin rejected", "panel.example.com", "https://evil.example", false},
		{"subdomain prefix spoofing rejected", "panel.example.com", "https://panel.example.com.evil.example", false},
		{"malformed origin rejected", "panel.example.com", "://bad", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://"+tt.host+"/api/servers/abc/socket", nil)
			req.Host = tt.host
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			assert.Equal(t, tt.want, CheckWebSocketOrigin(req))
		})
	}
}
