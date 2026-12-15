package beaconlabs

import (
	"regexp"
	"strings"
)

// LogEntry is one plugin log record (plus continuation lines such as stack traces).
type LogEntry struct {
	Time    string `json:"time"`
	Level   string `json:"level"`
	Logger  string `json:"logger"`
	Message string `json:"message"`
}

var (
	ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b[()][A-Za-z0-9]|\x1b[=>]`)
	// Velocity (log4j2) console / latest.log layout:
	//   [12:34:56 INFO] [beaconlabsvelocity]: message
	//   [12:34:56 INFO]: [beaconlabsvelocity] message   (some layouts)
	logLineRe = regexp.MustCompile(`^\[([^\]]*?)\s*(TRACE|DEBUG|INFO|WARN|WARNING|ERROR|FATAL)\]:?\s*\[([^\]]+)\]:?\s?(.*)$`)
	// any log4j-looking line start, used to end a continuation block
	anyLineRe = regexp.MustCompile(`^\[[^\]]*(TRACE|DEBUG|INFO|WARN|WARNING|ERROR|FATAL)\]`)
)

var levelRank = map[string]int{"TRACE": 0, "DEBUG": 1, "INFO": 2, "WARN": 3, "WARNING": 3, "ERROR": 4, "FATAL": 5}

// StripANSI removes terminal escape sequences and carriage returns.
func StripANSI(s string) string {
	return strings.ReplaceAll(ansiRe.ReplaceAllString(s, ""), "\r", "")
}

// IsPluginLogger reports whether a log4j logger name belongs to BeaconLabsVelocity.
func IsPluginLogger(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	return n == "beaconlabsvelocity" || strings.Contains(n, "beaconlabs") || strings.Contains(n, "bcnlab")
}

// LogFilter narrows ParsePluginLogs.
type LogFilter struct {
	// MinLevel drops records below this level (TRACE..FATAL); empty keeps all.
	MinLevel string
	// Search keeps records whose message contains this text (case-insensitive).
	Search string
	// Limit keeps only the newest records; 0 keeps all.
	Limit int
}

// ParsePluginLogs extracts BeaconLabsVelocity records from raw console or
// latest.log text. Lines that do not start a new log record (stack traces,
// multi-line messages) are attached to the preceding plugin record.
func ParsePluginLogs(raw string, f LogFilter) []LogEntry {
	out := []LogEntry{}
	minRank := -1
	if f.MinLevel != "" {
		if r, ok := levelRank[strings.ToUpper(f.MinLevel)]; ok {
			minRank = r
		}
	}
	search := strings.ToLower(f.Search)

	var cur *LogEntry
	flush := func() {
		if cur == nil {
			return
		}
		e := *cur
		cur = nil
		if minRank >= 0 && levelRank[e.Level] < minRank {
			return
		}
		if search != "" && !strings.Contains(strings.ToLower(e.Message), search) {
			return
		}
		out = append(out, e)
	}

	for _, line := range strings.Split(StripANSI(raw), "\n") {
		line = strings.TrimPrefix(line, "> ")
		if m := logLineRe.FindStringSubmatch(line); m != nil {
			flush()
			if IsPluginLogger(m[3]) {
				level := m[2]
				if level == "WARNING" {
					level = "WARN"
				}
				cur = &LogEntry{Time: strings.TrimSpace(m[1]), Level: level, Logger: m[3], Message: m[4]}
			}
			continue
		}
		if anyLineRe.MatchString(line) {
			flush()
			continue
		}
		if cur != nil && strings.TrimSpace(line) != "" {
			cur.Message += "\n" + line
		}
	}
	flush()

	if f.Limit > 0 && len(out) > f.Limit {
		out = out[len(out)-f.Limit:]
	}
	return out
}

// CleanConsole strips escape sequences and blank lines from console output.
func CleanConsole(raw string) []string {
	out := []string{}
	for _, line := range strings.Split(StripANSI(raw), "\n") {
		line = strings.TrimPrefix(line, "> ")
		if strings.TrimSpace(line) != "" {
			out = append(out, line)
		}
	}
	return out
}
