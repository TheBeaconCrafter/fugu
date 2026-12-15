// Package identity holds the Fugu additions that give servers and nodes a
// human-friendly identity: server slugs, node nicknames and custom server
// banner and icon images.
package identity

import (
	"regexp"
	"strings"

	"github.com/pufferpanel/pufferpanel/v3"
)

const (
	SlugMinLength = 3
	SlugMaxLength = 48
)

var (
	ErrSlugInvalid  = pufferpanel.CreateError("slug must be 3-48 characters of a-z, 0-9 and single hyphens, starting and ending with a letter or digit", "ErrSlugInvalid")
	ErrSlugReserved = pufferpanel.CreateError("slug is reserved", "ErrSlugReserved")
	ErrSlugTaken    = pufferpanel.CreateError("slug is already in use", "ErrSlugTaken")
)

var slugPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// serverIdPattern matches the 8 character hex identifiers the panel and the
// frontend generate for servers. Slugs of that form are refused so a slug can
// never be mistaken for (or shadow) a server ID in links or UI routes.
var serverIdPattern = regexp.MustCompile(`^[0-9a-f]{8}$`)

// reservedSlugs are words a UI is likely to use as route segments next to
// server slugs, plus a few that would only confuse people.
var reservedSlugs = map[string]bool{
	"about": true, "account": true, "add": true, "admin": true, "all": true, "api": true,
	"assets": true, "auth": true, "backup": true, "backups": true, "by-id": true, "by-slug": true,
	"console": true, "create": true, "daemon": true, "dashboard": true, "default": true,
	"delete": true, "edit": true, "error": true, "files": true, "fugu": true, "help": true,
	"home": true, "img": true, "list": true, "login": true, "logout": true, "me": true,
	"new": true, "node": true, "nodes": true, "none": true, "null": true, "oauth2": true,
	"pufferpanel": true, "register": true, "root": true, "search": true, "self": true,
	"server": true, "servers": true, "settings": true, "socket": true, "static": true,
	"system": true, "template": true, "templates": true, "undefined": true, "user": true,
	"users": true, "www": true,
}

// NormalizeSlug trims surrounding whitespace and lowercases a slug. An empty
// result means "no slug".
func NormalizeSlug(slug string) string {
	return strings.ToLower(strings.TrimSpace(slug))
}

// ValidateSlug checks an already normalized slug.
func ValidateSlug(slug string) error {
	if len(slug) < SlugMinLength || len(slug) > SlugMaxLength || !slugPattern.MatchString(slug) {
		return ErrSlugInvalid
	}
	if reservedSlugs[slug] || serverIdPattern.MatchString(slug) {
		return ErrSlugReserved
	}
	return nil
}

// IsReservedSlug reports whether the slug is one of the reserved words.
func IsReservedSlug(slug string) bool {
	return reservedSlugs[NormalizeSlug(slug)]
}
