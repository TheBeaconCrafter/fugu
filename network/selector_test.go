package network

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func testMembers() []MemberView {
	return []MemberView{
		{ServerID: "a1b75380", Name: "[MC] Lobby (Paper 26.3)", ProxyName: "lobby", Software: SoftwarePaper, Role: RoleBackend, NodeID: 0, NodeName: "LocalNode"},
		{ServerID: "6cbbd27c", Name: "[MC] Survival 1", ProxyName: "survival", Software: SoftwarePaper, Role: RoleBackend, NodeID: 0, NodeName: "LocalNode", Slug: "survival-1"},
		{ServerID: "5fb8cd73", Name: "[MC] Survival 2", ProxyName: "survival2", Software: SoftwarePaper, Role: RoleBackend, NodeID: 0, NodeName: "LocalNode"},
		{ServerID: "86a4b2c8", Name: "[MC] Velocity Proxy NA", Software: SoftwareVelocity, Role: RoleProxy, NodeID: 0, NodeName: "LocalNode"},
		{ServerID: "ad5bc1ff", Name: "[MC] Limbo", ProxyName: "limbo", Software: SoftwareNanoLimbo, Role: RoleLimbo, NodeID: 0, NodeName: "LocalNode"},
		{ServerID: "e1e1e1e1", Name: "[MC] Ente", ProxyName: "ente", Software: SoftwarePaper, Role: RoleBackend, NodeID: 3, NodeName: "nc2"},
	}
}

func TestSelectorResolve(t *testing.T) {
	members := testMembers()
	groups := map[string]GroupSpec{
		"survival": {Servers: []string{"survival", "survival2"}},
		"paper":    {Match: &Match{Software: []string{"paper"}}},
		"empty":    {},
	}
	tests := []struct {
		name    string
		sel     Selector
		want    []string
		missing []string
	}{
		{name: "by id, slug, proxy name and name", sel: Selector{Servers: []string{"a1b75380", "survival-1", "survival2", "[mc] limbo"}}, want: []string{"5fb8cd73", "6cbbd27c", "a1b75380", "ad5bc1ff"}},
		{name: "groups", sel: Selector{Groups: []string{"survival"}}, want: []string{"5fb8cd73", "6cbbd27c"}},
		{name: "dynamic group", sel: Selector{Groups: []string{"paper"}}, want: []string{"5fb8cd73", "6cbbd27c", "a1b75380", "e1e1e1e1"}},
		{name: "group filtered by node", sel: Selector{Groups: []string{"paper"}, Match: &Match{Node: []string{"nc2"}}}, want: []string{"e1e1e1e1"}},
		{name: "match alone selects all matching", sel: Selector{Match: &Match{Role: []string{"proxy"}}}, want: []string{"86a4b2c8"}},
		{name: "name glob", sel: Selector{Match: &Match{Name: "survival*"}}, want: []string{"5fb8cd73", "6cbbd27c"}},
		{name: "node by id", sel: Selector{Match: &Match{Node: []string{"3"}}}, want: []string{"e1e1e1e1"}},
		{name: "empty selector selects nothing", sel: Selector{}, want: []string{}},
		{name: "empty group", sel: Selector{Groups: []string{"empty"}}, want: []string{}},
		{name: "unknown refs reported", sel: Selector{Servers: []string{"nope"}, Groups: []string{"ghost"}}, want: []string{}, missing: []string{"nope", "group:ghost"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, missing := tt.sel.Resolve(members, groups)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.missing, missing)
		})
	}
}

func TestResolveGroupMixesServersAndMatch(t *testing.T) {
	got := ResolveGroup(GroupSpec{Servers: []string{"limbo"}, Match: &Match{Software: []string{"velocity"}}}, testMembers())
	assert.Equal(t, []string{"86a4b2c8", "ad5bc1ff"}, got)
}
