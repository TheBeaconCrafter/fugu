package network_test

import (
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/stretchr/testify/assert"
)

func TestMatchVersion(t *testing.T) {
	tests := []struct {
		expr, version string
		want          bool
	}{
		{"26.2", "26.2", true},
		{"26.2", "26.2.1", true},
		{"26.2", "26.20", false},
		{"26.2", "26.3", false},
		{"26", "26.3.1", true},
		{"1.21", "1.21.4", true},
		{"1.21.4", "1.21.4", true},
		{"1.21.4", "1.21.40", false},
		{"1.21.x", "1.21.11", true},
		{"1.21.*", "1.20.1", false},
		{"26.0+", "26.0", true},
		{"26.0+", "26.3", true},
		{"26.0+", "1.21.4", false},
		{"26.0+", "26.1-rc1", true},
		{">=26.0", "26.2", true},
		{">=26.0", "1.21.11", false},
		{">=26.0", "26.1-snapshot-2", true},
		{">=1.21, <26", "1.21.4", true},
		{">=1.21, <26", "26.1", false},
		{"<26.2", "26.1.3", true},
		{"!=26.2", "26.3", true},
		{"26.0 - 26.2", "26.2.3", true},
		{"26.0 - 26.2", "26.3", false},
		{"26.0 - 26.2", "25.9", false},
		{"26.0 - 26.2", "26.1", true},
		{" 26.2 ", "26.2.1", true},
		// unknown versions never match
		{"26.0+", "", false},
		{">=1", "", false},
		{"26.2", "b3eebddf", false},
		// invalid expressions match nothing
		{"latest", "26.2", false},
		{">=foo", "26.2", false},
		{"", "26.2", false},
	}
	for _, tt := range tests {
		t.Run(tt.expr+"/"+tt.version, func(t *testing.T) {
			assert.Equal(t, tt.want, network.MatchVersion(tt.expr, tt.version))
		})
	}
}

func TestValidateVersionExpr(t *testing.T) {
	for _, ok := range []string{"26.2", "1.21.x", "26.*", "26.0+", ">=26.0", ">=1.21, <26", "26.0 - 26.2", "~> 1.21"} {
		assert.NoError(t, network.ValidateVersionExpr(ok), ok)
	}
	for _, bad := range []string{"", "latest", ">=foo", "26.0 - x", "abc+"} {
		assert.Error(t, network.ValidateVersionExpr(bad), bad)
	}
}

func TestMatchByVersion(t *testing.T) {
	members := []network.MemberView{
		{ServerID: "a", Name: "lobby", Software: "paper", Version: "26.2"},
		{ServerID: "b", Name: "survival", Software: "paper", Version: "26.2.1"},
		{ServerID: "c", Name: "creative", Software: "paper", Version: "26.3"},
		{ServerID: "d", Name: "legacy", Software: "paper", Version: "1.21.4"},
		{ServerID: "e", Name: "modded", Software: "fabric", Version: "26.3"},
		{ServerID: "f", Name: "limbo", Software: "nanolimbo"},
	}
	resolve := func(m network.Match) []string {
		ids, missing := network.Selector{Match: &m}.Resolve(members, nil)
		assert.Empty(t, missing)
		return ids
	}
	assert.Equal(t, []string{"a", "b"}, resolve(network.Match{Version: []string{"26.2"}}))
	assert.Equal(t, []string{"a", "b", "c", "e"}, resolve(network.Match{Version: []string{"26.0+"}}))
	assert.Equal(t, []string{"a", "b", "c"}, resolve(network.Match{Version: []string{"26.0+"}, Software: []string{"paper"}}))
	assert.Equal(t, []string{"a", "b", "d"}, resolve(network.Match{Version: []string{"26.2", "1.21.x"}}), "any entry may match")
	assert.False(t, (&network.Match{Version: []string{"26.2"}}).IsEmpty())
	assert.Error(t, (&network.Match{Version: []string{"newest"}}).Validate())

	// a group selector narrowed by version
	ids, _ := network.Selector{Groups: []string{"all"}, Match: &network.Match{Version: []string{"<26"}}}.Resolve(members,
		map[string]network.GroupSpec{"all": {Servers: []string{"a", "d", "f"}}})
	assert.Equal(t, []string{"d"}, ids)
}
