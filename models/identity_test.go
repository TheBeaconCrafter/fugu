package models

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func strPtr(s string) *string {
	return &s
}

func TestNodeDisplayName(t *testing.T) {
	tests := []struct {
		name string
		node Node
		want string
	}{
		{name: "nickname wins", node: Node{Nickname: "Berlin 1", Name: "node-1", PublicHost: "n1.example.com"}, want: "Berlin 1"},
		{name: "falls back to name", node: Node{Name: "node-1", PublicHost: "n1.example.com"}, want: "node-1"},
		{name: "falls back to host", node: Node{PublicHost: "n1.example.com"}, want: "n1.example.com"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.node.DisplayName())
			assert.Equal(t, tt.want, FromNode(&tt.node).DisplayName)
		})
	}
}

func TestValidateNickname(t *testing.T) {
	tests := []struct {
		name     string
		nickname string
		wantErr  bool
	}{
		{name: "empty clears", nickname: ""},
		{name: "plain", nickname: "Main box"},
		{name: "unicode", nickname: "Frankfurt Ü 🐡"},
		{name: "surrounding whitespace is trimmed", nickname: "  box  "},
		{name: "max length", nickname: strings.Repeat("a", NodeNicknameMaxLength)},
		{name: "too long", nickname: strings.Repeat("a", NodeNicknameMaxLength+1), wantErr: true},
		{name: "control character", nickname: "bad\x00name", wantErr: true},
		{name: "newline", nickname: "bad\nname", wantErr: true},
		{name: "invalid utf8", nickname: "bad\xffname", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateNickname(tt.nickname)
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
			view := &NodeView{Nickname: strPtr(tt.nickname)}
			assert.Equal(t, tt.wantErr, view.Valid(true) != nil)
		})
	}
}

func TestNodeViewCopyNickname(t *testing.T) {
	tests := []struct {
		name     string
		nickname *string
		want     string
	}{
		{name: "absent keeps", nickname: nil, want: "old"},
		{name: "empty clears", nickname: strPtr(""), want: ""},
		{name: "set trims", nickname: strPtr("  new  "), want: "new"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node := &Node{Nickname: "old"}
			(&NodeView{Nickname: tt.nickname}).CopyToModel(node)
			assert.Equal(t, tt.want, node.Nickname)
		})
	}
}

func TestNodeViewJSONAlwaysHasNickname(t *testing.T) {
	data, err := json.Marshal(FromNode(&Node{Name: "n"}))
	assert.NoError(t, err)
	var m map[string]interface{}
	assert.NoError(t, json.Unmarshal(data, &m))
	assert.Equal(t, "", m["nickname"])
	assert.Equal(t, "n", m["displayName"])
}

func TestServerImageUrl(t *testing.T) {
	tests := []struct {
		name     string
		id       string
		kind     string
		stored   string
		expected string
	}{
		{name: "none", id: "abcd1234", kind: "banner", stored: "", expected: ""},
		{name: "banner", id: "abcd1234", kind: "banner", stored: "banner-0123456789abcdef.png", expected: "/api/servers/abcd1234/banner?v=0123456789abcdef"},
		{name: "icon", id: "abcd1234", kind: "icon", stored: "icon-0123456789abcdef.webp", expected: "/api/servers/abcd1234/icon?v=0123456789abcdef"},
		{name: "odd id is escaped", id: "a b/c", kind: "icon", stored: "icon-0123456789abcdef.gif", expected: "/api/servers/a%20b%2Fc/icon?v=0123456789abcdef"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, ServerImageUrl(tt.id, tt.kind, tt.stored))
		})
	}
}

func TestFromServerIdentityFields(t *testing.T) {
	tests := []struct {
		name   string
		server Server
		want   ServerIdentityView
	}{
		{
			name:   "defaults",
			server: Server{Identifier: "abcd1234", Icon: "minecraft-java"},
			want:   ServerIdentityView{DefaultBannerUrl: "/img/heros/minecraft-java.jpg"},
		},
		{
			name:   "no icon has no default banner",
			server: Server{Identifier: "abcd1234"},
			want:   ServerIdentityView{},
		},
		{
			name:   "icon with path characters is not turned into a url",
			server: Server{Identifier: "abcd1234", Icon: "../../evil"},
			want:   ServerIdentityView{},
		},
		{
			name: "custom",
			server: Server{Identifier: "abcd1234", Icon: "rust", Slug: strPtr("my-server"),
				BannerImage: "banner-0123456789abcdef.jpg", IconImage: "icon-fedcba9876543210.png"},
			want: ServerIdentityView{
				Slug:             "my-server",
				BannerUrl:        "/api/servers/abcd1234/banner?v=0123456789abcdef",
				IconUrl:          "/api/servers/abcd1234/icon?v=fedcba9876543210",
				DefaultBannerUrl: "/img/heros/rust.jpg",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FromServerIdentity(&tt.server)
			assert.Equal(t, tt.want, *got)
			view := FromServer(&tt.server)
			assert.Equal(t, tt.want.Slug, view.Slug)
			assert.Equal(t, tt.want.BannerUrl, view.BannerUrl)
			assert.Equal(t, tt.want.IconUrl, view.IconUrl)
		})
	}
}
