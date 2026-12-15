package identity

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValidateSlug(t *testing.T) {
	tests := []struct {
		name string
		slug string
		want error
	}{
		{name: "simple", slug: "survival"},
		{name: "hyphens and digits", slug: "smp-2024-main"},
		{name: "minimum length", slug: "abc"},
		{name: "maximum length", slug: strings.Repeat("a", SlugMaxLength)},
		{name: "digits only, not 8 long", slug: "1234567"},
		{name: "hex but 9 long", slug: "deadbeef1"},
		{name: "too short", slug: "ab", want: ErrSlugInvalid},
		{name: "too long", slug: strings.Repeat("a", SlugMaxLength+1), want: ErrSlugInvalid},
		{name: "empty", slug: "", want: ErrSlugInvalid},
		{name: "uppercase", slug: "Survival", want: ErrSlugInvalid},
		{name: "leading hyphen", slug: "-abc", want: ErrSlugInvalid},
		{name: "trailing hyphen", slug: "abc-", want: ErrSlugInvalid},
		{name: "double hyphen", slug: "a--b", want: ErrSlugInvalid},
		{name: "underscore", slug: "a_b_c", want: ErrSlugInvalid},
		{name: "dot", slug: "a.b.c", want: ErrSlugInvalid},
		{name: "slash", slug: "abc/def", want: ErrSlugInvalid},
		{name: "path traversal", slug: "../abc", want: ErrSlugInvalid},
		{name: "space", slug: "my server", want: ErrSlugInvalid},
		{name: "unicode", slug: "sérver", want: ErrSlugInvalid},
		{name: "reserved", slug: "admin", want: ErrSlugReserved},
		{name: "reserved route", slug: "by-slug", want: ErrSlugReserved},
		{name: "looks like a server id", slug: "deadbeef", want: ErrSlugReserved},
		{name: "looks like a numeric server id", slug: "12345678", want: ErrSlugReserved},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateSlug(tt.slug)
			if tt.want == nil {
				assert.NoError(t, err)
			} else {
				assert.ErrorIs(t, err, tt.want)
			}
		})
	}
}

func TestNormalizeSlug(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"  My-Server ", "my-server"},
		{"", ""},
		{"   ", ""},
		{"ABC", "abc"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			assert.Equal(t, tt.want, NormalizeSlug(tt.in))
		})
	}
}

func TestIsReservedSlug(t *testing.T) {
	assert.True(t, IsReservedSlug("Settings"))
	assert.False(t, IsReservedSlug("my-server"))
}
