package services

import (
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
)

func TestCheckPasswordPolicy(t *testing.T) {
	tests := []struct {
		name       string
		password   string
		minLength  int
		complexity string
		wantCode   string
	}{
		{name: "upstream default accepts 8", password: "abcdefgh", minLength: 8, complexity: "none"},
		{name: "upstream default rejects 7", password: "abcdefg", minLength: 8, complexity: "none", wantCode: "ErrFieldLength"},
		{name: "empty complexity is none", password: "abcdefgh", minLength: 8},
		{name: "minimum never below 8", password: "abcdefg", minLength: 4, wantCode: "ErrFieldLength"},
		{name: "longer minimum", password: "abcdefghij", minLength: 12, wantCode: "ErrFieldLength"},
		{name: "longer minimum met", password: "abcdefghijkl", minLength: 12},
		{name: "minimum capped at bcrypt limit", password: string(make([]byte, 72)), minLength: 100},
		{name: "mixed ok", password: "Abcdefg1", minLength: 8, complexity: "mixed"},
		{name: "mixed missing digit", password: "Abcdefgh", minLength: 8, complexity: "mixed", wantCode: "ErrFieldInvalid"},
		{name: "mixed missing upper", password: "abcdefg1", minLength: 8, complexity: "mixed", wantCode: "ErrFieldInvalid"},
		{name: "mixed missing lower", password: "ABCDEFG1", minLength: 8, complexity: "mixed", wantCode: "ErrFieldInvalid"},
		{name: "mixed unicode letters", password: "Ärgerlich1", minLength: 8, complexity: "mixed"},
		{name: "strong needs symbol", password: "Abcdefg1", minLength: 8, complexity: "strong", wantCode: "ErrFieldInvalid"},
		{name: "strong ok", password: "Abcdef1!", minLength: 8, complexity: "strong"},
		{name: "strong space counts", password: "Abc def1", minLength: 8, complexity: "strong"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckPasswordPolicy(tt.password, tt.minLength, tt.complexity)
			if tt.wantCode == "" {
				if err != nil {
					t.Fatalf("unexpected error: %s", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected %s", tt.wantCode)
			}
			if got := pufferpanel.FromError(err).Code; got != tt.wantCode {
				t.Fatalf("got %s, want %s", got, tt.wantCode)
			}
		})
	}
}

func TestIsSecurePasswordUsesConfig(t *testing.T) {
	t.Cleanup(func() {
		_ = config.PasswordMinLength.Set(8, false)
		_ = config.PasswordComplexity.Set(config.PasswordComplexityNone, false)
	})
	us := &User{}
	if err := us.IsSecurePassword("abcdefgh"); err != nil {
		t.Fatalf("default policy rejected an upstream-valid password: %s", err)
	}
	_ = config.PasswordMinLength.Set(10, false)
	if us.IsSecurePassword("abcdefgh") == nil {
		t.Fatalf("configured minimum length ignored")
	}
	_ = config.PasswordComplexity.Set(config.PasswordComplexityMixed, false)
	if us.IsSecurePassword("abcdefghij") == nil {
		t.Fatalf("configured complexity ignored")
	}
	if err := us.IsSecurePassword("Abcdefghi1"); err != nil {
		t.Fatalf("valid password rejected: %s", err)
	}
}

func TestUserSessionLifetime(t *testing.T) {
	t.Cleanup(func() { _ = config.SessionLifetimeMinutes.Set(60, false) })
	tests := []struct {
		minutes int
		want    time.Duration
	}{
		{60, time.Hour},
		{90, 90 * time.Minute},
		{1, 15 * time.Minute},
		{100000, 30 * 24 * time.Hour},
	}
	for _, tt := range tests {
		_ = config.SessionLifetimeMinutes.Set(tt.minutes, false)
		if got := UserSessionLifetime(); got != tt.want {
			t.Errorf("%d minutes: got %s, want %s", tt.minutes, got, tt.want)
		}
	}
}
