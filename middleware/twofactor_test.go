package middleware

import (
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/scopes"
)

func TestAllTwoFactorExempt(t *testing.T) {
	tests := []struct {
		name     string
		required []*scopes.Scope
		want     bool
	}{
		{name: "none", required: nil, want: false},
		{name: "login", required: []*scopes.Scope{scopes.ScopeLogin}, want: true},
		{name: "self edit", required: []*scopes.Scope{scopes.ScopeSelfEdit}, want: true},
		{name: "all exempt", required: []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeSelfEdit}, want: true},
		{name: "admin scope", required: []*scopes.Scope{scopes.ScopeSettingsEdit}, want: false},
		{name: "any of exempt and not exempt", required: []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeSettingsEdit}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := allTwoFactorExempt(tt.required); got != tt.want {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}
