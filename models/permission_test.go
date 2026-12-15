package models

import (
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPermissions_AfterFind(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want []*scopes.Scope
	}{
		{name: "empty", raw: "", want: []*scopes.Scope{}},
		{name: "one scope", raw: "login", want: []*scopes.Scope{scopes.ScopeLogin}},
		{name: "several scopes keep their order", raw: "server.view,server.console,login",
			want: []*scopes.Scope{scopes.ScopeServerView, scopes.ScopeServerConsole, scopes.ScopeLogin}},
		{name: "unknown scopes are kept", raw: "login,made.up", want: []*scopes.Scope{scopes.ScopeLogin, {Value: "made.up"}}},
		{name: "empty entries are kept", raw: "login,,admin", want: []*scopes.Scope{scopes.ScopeLogin, {Value: ""}, scopes.ScopeAdmin}},
		{name: "trailing comma", raw: "login,", want: []*scopes.Scope{scopes.ScopeLogin, {Value: ""}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &Permissions{RawScopes: tt.raw, Scopes: []*scopes.Scope{scopes.ScopePanel}}
			require.NoError(t, p.AfterFind(nil))
			require.NotNil(t, p.Scopes)
			assert.Equal(t, tt.want, p.Scopes)
		})
	}
}

func TestPermissions_AfterFindRoundTrip(t *testing.T) {
	p := &Permissions{Scopes: []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeServerCreate, scopes.ScopeSelfEdit}}
	require.NoError(t, p.BeforeSave(nil))
	loaded := &Permissions{RawScopes: p.RawScopes}
	require.NoError(t, loaded.AfterFind(nil))
	assert.Equal(t, p.Scopes, loaded.Scopes)
	for i := range p.Scopes {
		assert.Same(t, p.Scopes[i], loaded.Scopes[i], "known scopes are the registered values")
	}
}

// BenchmarkPermissions_AfterFind parses a server permission set as the load test seeds it (14 scopes).
func BenchmarkPermissions_AfterFind(b *testing.B) {
	raw := strings.Join([]string{"server.view", "server.data.view", "server.data.edit", "server.name.edit",
		"server.clients.view", "server.users.view", "server.tasks.view", "server.start", "server.stop",
		"server.files.view", "server.console", "server.console.send", "server.stats", "server.status"}, ",")
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		p := &Permissions{RawScopes: raw}
		_ = p.AfterFind(nil)
	}
}
