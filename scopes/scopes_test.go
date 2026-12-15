package scopes

import (
	"github.com/stretchr/testify/assert"
	"testing"
)

func TestUpdateScopesWhereGranted(t *testing.T) {
	type args struct {
		source  []*Scope
		desired []*Scope
		changer []*Scope
	}
	tests := []struct {
		name string
		args args
		want []*Scope
	}{
		{
			name: "Add all",
			args: args{
				source:  []*Scope{},
				desired: allScopes,
				changer: allScopes,
			},
			want: allScopes,
		},
		{
			name: "Have none",
			args: args{
				source:  allScopes,
				desired: allScopes,
				changer: []*Scope{},
			},
			want: allScopes,
		},
		{
			name: "Add one",
			args: args{
				source:  []*Scope{},
				desired: []*Scope{ScopeServerView},
				changer: []*Scope{ScopeServerView},
			},
			want: []*Scope{ScopeServerView},
		},
		{
			name: "Remove one",
			args: args{
				source:  []*Scope{ScopeServerView, ScopeServerStart},
				desired: []*Scope{ScopeServerView},
				changer: []*Scope{ScopeServerView, ScopeServerStart},
			},
			want: []*Scope{ScopeServerView},
		},
		{
			name: "Add but don't have perms",
			args: args{
				source:  []*Scope{ScopeServerView, ScopeServerSftp},
				desired: []*Scope{ScopeServerAdmin},
				changer: []*Scope{ScopeServerReload},
			},
			want: []*Scope{ScopeServerView, ScopeServerSftp},
		},
		{
			name: "Set with admin indirectly",
			args: args{
				source:  []*Scope{ScopeServerView, ScopeServerSftp},
				desired: []*Scope{ScopeServerReload},
				changer: []*Scope{ScopeAdmin},
			},
			want: []*Scope{ScopeServerReload},
		},
		{
			name: "Add and source has others",
			args: args{
				source:  []*Scope{ScopeServerView, ScopeServerSftp},
				desired: []*Scope{ScopeServerConsole},
				changer: []*Scope{ScopeServerConsole},
			},
			want: []*Scope{ScopeServerView, ScopeServerSftp, ScopeServerConsole},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equalf(t, tt.want, UpdateScopesWhereGranted(tt.args.source, tt.args.desired, tt.args.changer), "UpdateScopesWhereGranted(%v, %v, %v)", tt.args.source, tt.args.desired, tt.args.changer)
		})
	}
}

func TestGetScope(t *testing.T) {
	tests := []struct {
		name      string
		value     string
		want      *Scope
		forServer bool
	}{
		{name: "global scope", value: "admin", want: ScopeAdmin},
		{name: "server scope", value: "server.console", want: ScopeServerConsole, forServer: true},
		{name: "last registered scope", value: "panel", want: ScopePanel},
		{name: "unknown scope", value: "made.up"},
		{name: "empty", value: ""},
		{name: "case sensitive", value: "ADMIN"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := GetScope(tt.value)
			if got == nil {
				t.Fatal("GetScope returned nil")
			}
			if tt.want != nil && got != tt.want {
				t.Errorf("GetScope(%q) = %p, want the registered scope %p", tt.value, got, tt.want)
			}
			if got.Value != tt.value || got.ForServer != tt.forServer {
				t.Errorf("GetScope(%q) = %+v", tt.value, got)
			}
		})
	}

	//every registered scope resolves to itself, unknown values get a new scope each time
	for _, s := range allScopes {
		if GetScope(s.Value) != s {
			t.Errorf("GetScope(%q) does not return the registered scope", s.Value)
		}
	}
	if GetScope("made.up") == GetScope("made.up") {
		t.Error("unknown scopes must not be shared")
	}
}

func BenchmarkGetScope(b *testing.B) {
	values := []string{"login", "server.view", "server.console", "server.status", "users.perms.edit", "panel"}
	for i := 0; i < b.N; i++ {
		for _, v := range values {
			_ = GetScope(v)
		}
	}
}
