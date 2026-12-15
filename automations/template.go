package automations

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

var placeholderPattern = regexp.MustCompile(`\{\{\s*([A-Za-z0-9_.]+)\s*\}\}`)

// variableNamePattern is what user defined variables may be called. Dots are reserved for built-ins.
var variableNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// BuiltinVariables lists the variables every step can use, for documentation and the UI.
var BuiltinVariables = []VariableInfo{
	{Name: "server.id", Description: "Identifier of the target server"},
	{Name: "server.name", Description: "Name of the target server"},
	{Name: "server.type", Description: "Template type of the target server (e.g. minecraft-java)"},
	{Name: "server.node", Description: "Name of the node the target server runs on"},
	{Name: "automation.id", Description: "Identifier of the automation"},
	{Name: "automation.name", Description: "Name of the automation"},
	{Name: "run.id", Description: "Identifier of the run"},
	{Name: "run.trigger", Description: "What started the run (manual, cron, event:<name>, automation)"},
	{Name: "date", Description: "Current date, 2006-01-02"},
	{Name: "time", Description: "Current time, 15:04"},
	{Name: "datetime", Description: "Current date and time, 2006-01-02 15:04:05"},
	{Name: "timestamp", Description: "Current UNIX time in seconds"},
}

type VariableInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

var reservedVariables = map[string]bool{"date": true, "time": true, "datetime": true, "timestamp": true, "message": true}

// Render replaces {{name}} placeholders with variables. Unknown placeholders are left as they are. Substituted
// values never contain control characters, so a value (e.g. a server name) can never inject a second console
// command through a line break.
func Render(s string, vars map[string]string) string {
	return placeholderPattern.ReplaceAllStringFunc(s, func(m string) string {
		name := placeholderPattern.FindStringSubmatch(m)[1]
		if v, ok := vars[name]; ok {
			return sanitizeValue(v)
		}
		return m
	})
}

func sanitizeValue(v string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, v)
}

// timeVariables are the variables derived from the clock.
func timeVariables(now time.Time) map[string]string {
	return map[string]string{
		"date":      now.Format("2006-01-02"),
		"time":      now.Format("15:04"),
		"datetime":  now.Format("2006-01-02 15:04:05"),
		"timestamp": strconv.FormatInt(now.Unix(), 10),
	}
}

func targetVariables(t *Target) map[string]string {
	return map[string]string{
		"server.id":   t.ID,
		"server.name": t.Name,
		"server.type": t.Type,
		"server.node": t.NodeName,
	}
}

func mergeVariables(sets ...map[string]string) map[string]string {
	res := map[string]string{}
	for _, s := range sets {
		for k, v := range s {
			res[k] = v
		}
	}
	return res
}

// broadcastFormats maps server types (by prefix) to the console command that broadcasts a chat
// message to every player. {{message}} is replaced by the message.
var broadcastFormats = []BroadcastFormatInfo{
	{Match: "minecraft", Format: "say {{message}}"},
	{Match: "bedrock", Format: "say {{message}}"},
	{Match: "ark", Format: "broadcast {{message}}"},
	{Match: "7d2d", Format: "say \"{{message}}\""},
	{Match: "7days", Format: "say \"{{message}}\""},
	{Match: "factorio", Format: "{{message}}"},
	{Match: "terraria", Format: "say {{message}}"},
	{Match: "tmodloader", Format: "say {{message}}"},
	{Match: "rust", Format: "say {{message}}"},
	{Match: "srcds", Format: "say {{message}}"},
}

// DefaultBroadcastFormat is used for every server type without a specific mapping.
const DefaultBroadcastFormat = "say {{message}}"

type BroadcastFormatInfo struct {
	Match  string `json:"match"`
	Format string `json:"format"`
}

// BroadcastFormat returns the broadcast command format for a server type.
func BroadcastFormat(serverType string) string {
	t := strings.ToLower(serverType)
	for _, v := range broadcastFormats {
		if strings.HasPrefix(t, v.Match) {
			return v.Format
		}
	}
	return DefaultBroadcastFormat
}
