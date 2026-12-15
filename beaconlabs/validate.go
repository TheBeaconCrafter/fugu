// Package beaconlabs implements Fugu's optional integration with the
// BeaconLabsVelocity proxy plugin (https://github.com/TheBeaconCrafter/BeaconLabsVelocity).
//
// The plugin has no HTTP API. Fugu therefore
//   - reads (and, where the plugin offers no command, writes) the plugin's
//     MariaDB/MySQL database with parameterized queries only,
//   - performs actions by sending the plugin's own console commands to the
//     Velocity proxy server through the regular daemon console API,
//   - reads and edits the plugin's YAML files through the daemon file API, and
//   - filters the proxy console / log file for the plugin's log lines.
//
// Only upstream daemon endpoints are used, so remote upstream daemons work.
package beaconlabs

import (
	"net"
	"regexp"
	"strings"
	"unicode"

	"github.com/pufferpanel/pufferpanel/v3"
)

var (
	ErrNotEnabled      = pufferpanel.CreateError("the BeaconLabs integration is disabled", "ErrBeaconLabsDisabled")
	ErrReadOnly        = pufferpanel.CreateError("the BeaconLabs integration is in read-only mode", "ErrBeaconLabsReadOnly")
	ErrNoProxyServer   = pufferpanel.CreateError("no proxy server is configured for BeaconLabs", "ErrBeaconLabsNoProxyServer")
	ErrUnknownServer   = pufferpanel.CreateError("server is not a configured BeaconLabs proxy server", "ErrBeaconLabsUnknownServer")
	ErrDBNotConfigured = pufferpanel.CreateError("the BeaconLabs database is not configured", "ErrBeaconLabsDatabaseNotConfigured")
	ErrInvalidPlayer   = pufferpanel.CreateError("invalid player name", "ErrBeaconLabsInvalidPlayer")
	ErrInvalidUUID     = pufferpanel.CreateError("invalid player UUID", "ErrBeaconLabsInvalidUUID")
	ErrInvalidDuration = pufferpanel.CreateError("invalid duration (use e.g. 30s, 10m, 2h, 7d, 1mo, 1y or permanent)", "ErrBeaconLabsInvalidDuration")
	ErrInvalidText     = pufferpanel.CreateError("invalid text (control characters are not allowed, max 255 characters)", "ErrBeaconLabsInvalidText")
	ErrInvalidType     = pufferpanel.CreateError("invalid punishment type", "ErrBeaconLabsInvalidType")
	ErrInvalidStatus   = pufferpanel.CreateError("invalid report status", "ErrBeaconLabsInvalidStatus")
	ErrInvalidIP       = pufferpanel.CreateError("invalid IPv4 address", "ErrBeaconLabsInvalidIP")
	ErrInvalidServer   = pufferpanel.CreateError("invalid backend server name", "ErrBeaconLabsInvalidServerName")
	ErrInvalidMode     = pufferpanel.CreateError("invalid defense mode (normal, elevated, attack)", "ErrBeaconLabsInvalidMode")
	ErrInvalidReason   = pufferpanel.CreateError("invalid predefined reason key", "ErrBeaconLabsInvalidReasonKey")
	ErrUnknownFile     = pufferpanel.CreateError("unknown BeaconLabs config file", "ErrBeaconLabsUnknownFile")
	ErrInvalidYAML     = pufferpanel.CreateError("invalid YAML", "ErrBeaconLabsInvalidYAML")
	ErrInvalidSettings = pufferpanel.CreateError("invalid BeaconLabs settings", "ErrBeaconLabsInvalidSettings")
	ErrTooLarge        = pufferpanel.CreateError("content too large", "ErrBeaconLabsTooLarge")
	ErrNotFound        = pufferpanel.CreateError("not found", "ErrBeaconLabsNotFound")
	ErrUnknownAction   = pufferpanel.CreateError("unknown BeaconLabs action", "ErrBeaconLabsUnknownAction")
	ErrTableMissing    = pufferpanel.CreateError("the plugin has not created this table (feature disabled or database not initialised)", "ErrBeaconLabsTableMissing")
)

// MaxTextLength mirrors the plugin's VARCHAR(255) reason / note columns.
const MaxTextLength = 255

var (
	// Java edition names are 3-16 of [A-Za-z0-9_]. Floodgate (Bedrock) players
	// commonly get a "." or "*" prefix, which the plugin accepts as a name.
	playerNameRe = regexp.MustCompile(`^[.*]?[A-Za-z0-9_]{1,16}$`)
	uuidRe       = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	// Durations exactly as the plugin's DurationUtils.parseDuration understands
	// them. Anything else is parsed as "permanent" by the plugin, so a typo
	// would silently turn into a permanent ban: reject it here instead.
	durationRe = regexp.MustCompile(`^([1-9][0-9]{0,8})(ms|s|m|h|d|mo|y)$`)
	// Velocity server names are free-form in velocity.toml; keep them to a
	// safe, single-token subset.
	serverNameRe = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,64}$`)
	reasonKeyRe  = regexp.MustCompile(`^[a-z0-9_\-]{1,64}$`)
)

// ValidPlayerName reports whether name is a valid single-token player name.
func ValidPlayerName(name string) bool {
	return playerNameRe.MatchString(name)
}

// ValidUUID reports whether s is a dashed UUID as stored by the plugin.
func ValidUUID(s string) bool {
	return uuidRe.MatchString(s)
}

// NormalizeDuration validates a duration and returns it in the plugin's syntax
// ("permanent" for permanent ones).
func NormalizeDuration(d string) (string, error) {
	d = strings.ToLower(strings.TrimSpace(d))
	switch d {
	case "p", "perm", "perma", "permanent":
		return "permanent", nil
	}
	if !durationRe.MatchString(d) {
		return "", ErrInvalidDuration
	}
	return d, nil
}

// CleanText validates free text (reasons, notes, broadcasts). It must not
// contain control characters: a newline would let a caller append a second
// console command.
func CleanText(s string, required bool) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		if required {
			return "", ErrInvalidText
		}
		return "", nil
	}
	if len([]rune(s)) > MaxTextLength {
		return "", ErrInvalidText
	}
	for _, r := range s {
		if unicode.IsControl(r) || r == ' ' || r == ' ' {
			return "", ErrInvalidText
		}
	}
	return s, nil
}

// ValidIPv4 reports whether s is a dotted IPv4 address (the only format the
// plugin's /aa and /screen commands recognise).
func ValidIPv4(s string) bool {
	ip := net.ParseIP(s)
	return ip != nil && ip.To4() != nil && strings.Count(s, ".") == 3
}

// ValidIP reports whether s is an IPv4 or IPv6 address.
func ValidIP(s string) bool {
	return net.ParseIP(s) != nil
}

// ValidServerName reports whether s can be used as a Velocity backend server name.
func ValidServerName(s string) bool {
	return serverNameRe.MatchString(s)
}

// ValidReasonKey reports whether s looks like a punishments.yml predefined reason key.
func ValidReasonKey(s string) bool {
	return reasonKeyRe.MatchString(s)
}

// Report statuses as stored in player_reports.status.
var ReportStatuses = []string{"OPEN", "IN_PROGRESS", "RESOLVED", "REJECTED"}

// NormalizeReportStatus upper-cases and validates a report status.
func NormalizeReportStatus(s string) (string, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	for _, v := range ReportStatuses {
		if v == s {
			return s, nil
		}
	}
	return "", ErrInvalidStatus
}

// PunishmentTypes known to the plugin (punishments.type).
var PunishmentTypes = []string{"ban", "mute", "kick", "warn"}

// NormalizePunishmentType lower-cases and validates a punishment type.
func NormalizePunishmentType(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, v := range PunishmentTypes {
		if v == s {
			return s, nil
		}
	}
	return "", ErrInvalidType
}

// DefenseModes of the anti-abuse module (abuse.yml defense-mode).
var DefenseModes = []string{"normal", "elevated", "attack"}

// NormalizeDefenseMode lower-cases and validates an anti-abuse defense mode.
func NormalizeDefenseMode(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, v := range DefenseModes {
		if v == s {
			return s, nil
		}
	}
	return "", ErrInvalidMode
}
