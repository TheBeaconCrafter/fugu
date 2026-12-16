package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/spf13/viper"
)

func TestServerTypeAllowed(t *testing.T) {
	tests := []struct {
		serverType string
		allowed    []string
		want       bool
	}{
		{"minecraft-java", nil, true},
		{"minecraft-java", []string{}, true},
		{"minecraft-java", []string{"srcds", "minecraft-java"}, true},
		{"minecraft-bedrock", []string{"minecraft-java"}, false},
		{"", []string{"minecraft-java"}, false},
		{"Minecraft-Java", []string{"minecraft-java"}, false},
	}
	for _, tt := range tests {
		if got := serverTypeAllowed(tt.serverType, tt.allowed); got != tt.want {
			t.Errorf("serverTypeAllowed(%q, %v) = %v, want %v", tt.serverType, tt.allowed, got, tt.want)
		}
	}
}

func TestEtagMatches(t *testing.T) {
	tests := []struct {
		header string
		want   bool
	}{
		{`"abc"`, true},
		{`W/"abc"`, true},
		{`"x", "abc"`, true},
		{`*`, true},
		{`"abcd"`, false},
		{`abc`, false},
	}
	for _, tt := range tests {
		if got := etagMatches(tt.header, `"abc"`); got != tt.want {
			t.Errorf("etagMatches(%q) = %v, want %v", tt.header, got, tt.want)
		}
	}
}

func TestBuildSettingsSchemaHidesSecrets(t *testing.T) {
	t.Cleanup(func() { viper.Set(config.EmailKey.Key(), nil) })
	_ = config.EmailKey.Set("top-secret", false)

	schema := buildSettingsSchema()
	if len(schema.Groups) == 0 || len(schema.Settings) != len(config.Settings()) {
		t.Fatalf("schema incomplete: %d groups, %d settings", len(schema.Groups), len(schema.Settings))
	}
	for _, s := range schema.Settings {
		if s.Secret && (s.Value != nil || s.Default != nil) {
			t.Errorf("%s: secret value exposed", s.Key)
		}
		if s.Key == config.EmailKey.Key() && !s.HasValue {
			t.Errorf("%s: hasValue false although set", s.Key)
		}
		if !s.Secret && s.Key == config.CompanyName.Key() && s.Value != config.CompanyName.Value() {
			t.Errorf("%s: value %v", s.Key, s.Value)
		}
	}
}

func TestBeaconLabsPutSettingsRejectsOversizedBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	big := append([]byte(`{"pluginDir":"`), append(bytes.Repeat([]byte("a"), 128<<10), []byte(`"}`)...)...)
	c.Request = httptest.NewRequest(http.MethodPut, "/api/beaconlabs/settings", bytes.NewReader(big))
	c.Request.Header.Set("Content-Type", "application/json")
	blPutSettings(c)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for oversized BeaconLabs settings body, got %d", w.Code)
	}
}
