package beaconlabs

import (
	"strconv"
	"strings"
)

// Action is a validated request to run one of the plugin's console commands.
// Every field is validated before a command string is built, so no caller
// input can inject a second command (newline) or an unexpected argument.
type Action struct {
	// Action names the operation, see the Action* constants.
	Action string `json:"action"`
	// Player is the target player name (ban, mute, kick, warn, unban, unmute,
	// clearPunishments, whitelistAdd, whitelistRemove, send, screen*).
	Player string `json:"player,omitempty"`
	// Duration for ban/mute: "30s", "10m", "2h", "7d", "1mo", "1y" or "permanent".
	Duration string `json:"duration,omitempty"`
	// Reason for ban/mute/kick, the note for reportStatus, the message for broadcast.
	Reason string `json:"reason,omitempty"`
	// ReasonKey is a punishments.yml predefined-reasons key (warn).
	ReasonKey string `json:"reasonKey,omitempty"`
	// ReportID and Status for reportStatus.
	ReportID int64  `json:"reportId,omitempty"`
	Status   string `json:"status,omitempty"`
	// Enabled for maintenance, whitelist, featherDebug, antiAbuseWhitelist/Blacklist.
	Enabled *bool `json:"enabled,omitempty"`
	// IP for antiAbuseWhitelist/antiAbuseBlacklist/screenClean (or use Player).
	IP string `json:"ip,omitempty"`
	// Server is a Velocity backend server name (send) or proxy id (proxyTransfer).
	Server string `json:"server,omitempty"`
	// Mode is the anti-abuse defense mode (normal, elevated, attack).
	Mode string `json:"mode,omitempty"`
}

const (
	ActionBan                = "ban"
	ActionMute               = "mute"
	ActionKick               = "kick"
	ActionWarn               = "warn"
	ActionUnban              = "unban"
	ActionUnmute             = "unmute"
	ActionClearPunishments   = "clearPunishments"
	ActionReportStatus       = "reportStatus"
	ActionWhitelistAdd       = "whitelistAdd"
	ActionWhitelistRemove    = "whitelistRemove"
	ActionWhitelistToggle    = "whitelist"
	ActionMaintenance        = "maintenance"
	ActionBroadcast          = "broadcast"
	ActionSend               = "send"
	ActionProxyTransfer      = "proxyTransfer"
	ActionServerGuardReload  = "serverGuardReload"
	ActionAntiAbuseWhitelist = "antiAbuseWhitelist"
	ActionAntiAbuseBlacklist = "antiAbuseBlacklist"
	ActionAntiAbuseMode      = "antiAbuseMode"
	ActionScreenClean        = "screenClean"
	ActionScreenForce        = "screenForce"
	ActionFeatherDebug       = "featherDebug"
	ActionReloadProxy        = "reloadProxy"
)

// Actions lists every supported action (exposed to the UI).
var Actions = []string{
	ActionBan, ActionMute, ActionKick, ActionWarn, ActionUnban, ActionUnmute, ActionClearPunishments,
	ActionReportStatus, ActionWhitelistAdd, ActionWhitelistRemove, ActionWhitelistToggle, ActionMaintenance,
	ActionBroadcast, ActionSend, ActionProxyTransfer, ActionServerGuardReload, ActionAntiAbuseWhitelist,
	ActionAntiAbuseBlacklist, ActionAntiAbuseMode, ActionScreenClean, ActionScreenForce, ActionFeatherDebug,
	ActionReloadProxy,
}

func onOff(b *bool) (string, error) {
	if b == nil {
		return "", ErrInvalidSettings
	}
	if *b {
		return "on", nil
	}
	return "off", nil
}

func player(name string) (string, error) {
	if !ValidPlayerName(name) {
		return "", ErrInvalidPlayer
	}
	return name, nil
}

// BuildCommand turns a validated Action into the plugin console command
// (without a leading slash, as typed into the Velocity console).
func BuildCommand(a Action) (string, error) {
	join := func(parts ...string) string {
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if p != "" {
				out = append(out, p)
			}
		}
		return strings.Join(out, " ")
	}

	switch a.Action {
	case ActionBan, ActionMute:
		p, err := player(a.Player)
		if err != nil {
			return "", err
		}
		d, err := NormalizeDuration(a.Duration)
		if err != nil {
			return "", err
		}
		r, err := CleanText(a.Reason, false)
		if err != nil {
			return "", err
		}
		return join(a.Action, p, d, r), nil
	case ActionKick:
		p, err := player(a.Player)
		if err != nil {
			return "", err
		}
		r, err := CleanText(a.Reason, false)
		if err != nil {
			return "", err
		}
		return join("kick", p, r), nil
	case ActionWarn:
		p, err := player(a.Player)
		if err != nil {
			return "", err
		}
		key := strings.ToLower(strings.TrimSpace(a.ReasonKey))
		if !ValidReasonKey(key) {
			return "", ErrInvalidReason
		}
		return join("warn", p, key), nil
	case ActionUnban, ActionUnmute:
		p, err := player(a.Player)
		if err != nil {
			return "", err
		}
		return join(a.Action, p), nil
	case ActionClearPunishments:
		p, err := player(a.Player)
		if err != nil {
			return "", err
		}
		return join("cpunish", p), nil
	case ActionReportStatus:
		if a.ReportID <= 0 {
			return "", ErrNotFound
		}
		s, err := NormalizeReportStatus(a.Status)
		if err != nil {
			return "", err
		}
		note, err := CleanText(a.Reason, false)
		if err != nil {
			return "", err
		}
		return join("reports", "status", strconv.FormatInt(a.ReportID, 10), s, note), nil
	case ActionWhitelistAdd, ActionWhitelistRemove:
		p, err := player(a.Player)
		if err != nil {
			return "", err
		}
		sub := "add"
		if a.Action == ActionWhitelistRemove {
			sub = "remove"
		}
		return join("proxywhitelist", sub, p), nil
	case ActionWhitelistToggle:
		s, err := onOff(a.Enabled)
		if err != nil {
			return "", err
		}
		return join("proxywhitelist", s), nil
	case ActionMaintenance:
		s, err := onOff(a.Enabled)
		if err != nil {
			return "", err
		}
		return join("maintenance", s), nil
	case ActionFeatherDebug:
		s, err := onOff(a.Enabled)
		if err != nil {
			return "", err
		}
		return join("featherdebug", s), nil
	case ActionBroadcast:
		m, err := CleanText(a.Reason, true)
		if err != nil {
			return "", err
		}
		return join("broadcast", m), nil
	case ActionSend:
		target := a.Player
		if target != "*" {
			if _, err := player(target); err != nil {
				return "", err
			}
		}
		if !ValidServerName(a.Server) {
			return "", ErrInvalidServer
		}
		return join("send", target, a.Server), nil
	case ActionProxyTransfer:
		target := a.Player
		if target != "*" {
			if _, err := player(target); err != nil {
				return "", err
			}
		}
		if !ValidServerName(a.Server) {
			return "", ErrInvalidServer
		}
		return join("proxies", "send", target, a.Server), nil
	case ActionServerGuardReload:
		return "serverguard reload", nil
	case ActionReloadProxy:
		// Velocity's own reload; BeaconLabs re-reads config.yml on ProxyReloadEvent.
		return "velocity reload", nil
	case ActionAntiAbuseWhitelist, ActionAntiAbuseBlacklist:
		target := a.IP
		if target != "" {
			if !ValidIPv4(target) {
				return "", ErrInvalidIP
			}
		} else {
			p, err := player(a.Player)
			if err != nil {
				return "", err
			}
			target = p
		}
		state := "true"
		if a.Enabled != nil && !*a.Enabled {
			state = "false"
		}
		sub := "whitelist"
		if a.Action == ActionAntiAbuseBlacklist {
			sub = "blacklist"
		}
		return join("aa", sub, target, state), nil
	case ActionAntiAbuseMode:
		m, err := NormalizeDefenseMode(a.Mode)
		if err != nil {
			return "", err
		}
		return join("aa", "mode", m), nil
	case ActionScreenClean:
		target := a.IP
		if target != "" {
			if !ValidIPv4(target) {
				return "", ErrInvalidIP
			}
		} else {
			p, err := player(a.Player)
			if err != nil {
				return "", err
			}
			target = p
		}
		return join("screen", "clean", target), nil
	case ActionScreenForce:
		p, err := player(a.Player)
		if err != nil {
			return "", err
		}
		return join("screen", "force", p), nil
	}
	return "", ErrUnknownAction
}

// LiveQuery is a read-only plugin command whose console output shows state
// that only lives in the proxy's memory (online players, proxies, staff,
// metrics). None of them changes anything, so they are allowed in read-only
// mode and only need the view scope.
type LiveQuery struct {
	Name        string `json:"name"`
	Command     string `json:"command"`
	Description string `json:"description"`
}

// LiveQueries is the allowlist of read-only commands.
var LiveQueries = []LiveQuery{
	{Name: "players", Command: "plist", Description: "Online players per backend server (all proxies with Redis cross-proxy)"},
	{Name: "proxies", Command: "proxies", Description: "Known proxies and their player counts (cross-proxy)"},
	{Name: "staff", Command: "staff", Description: "Online staff members"},
	{Name: "serverMetrics", Command: "servermetrics", Description: "Proxy and backend server metrics"},
	{Name: "version", Command: "labsvelocity", Description: "Plugin version"},
	{Name: "antiAbuseStatus", Command: "aa status", Description: "Anti-abuse module status and defense mode"},
	{Name: "antiAbuseRequests", Command: "aa requests", Description: "AbuseIPDB requests used today"},
}

// FindLiveQuery returns the allowlisted live query with that name.
func FindLiveQuery(name string) (LiveQuery, bool) {
	for _, q := range LiveQueries {
		if q.Name == name {
			return q, true
		}
	}
	return LiveQuery{}, false
}
