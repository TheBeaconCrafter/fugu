package network

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
)

// propertiesEngine edits Java properties files (server.properties, eula.txt) line by line. Values are strings.
type propertiesEngine struct{}

// propEntry is one logical line with a key (it may span physical lines ending in a backslash).
type propEntry struct {
	first, last int // physical line indexes, inclusive
	key         string
	value       string
	// rawKeySep is the key and separator exactly as written ("motd=", "key : ").
	rawKeySep string
}

func parsePropEntries(lines []string) []propEntry {
	var out []propEntry
	for i := 0; i < len(lines); i++ {
		line := strings.TrimRight(lines[i], "\r\n")
		trimmed := strings.TrimLeft(line, " \t\f")
		if trimmed == "" || trimmed[0] == '#' || trimmed[0] == '!' {
			continue
		}
		first := i
		logical := trimmed
		for continues(logical) && i+1 < len(lines) {
			i++
			logical = logical[:len(logical)-1] + strings.TrimLeft(strings.TrimRight(lines[i], "\r\n"), " \t\f")
		}
		if continues(logical) {
			logical = logical[:len(logical)-1]
		}
		// key ends at the first unescaped separator or whitespace
		k := 0
		for k < len(logical) {
			c := logical[k]
			if c == '\\' {
				k += 2
				continue
			}
			if c == '=' || c == ':' || c == ' ' || c == '\t' || c == '\f' {
				break
			}
			k++
		}
		if k > len(logical) {
			k = len(logical)
		}
		rawKey := logical[:k]
		j := k
		for j < len(logical) && (logical[j] == ' ' || logical[j] == '\t' || logical[j] == '\f') {
			j++
		}
		if j < len(logical) && (logical[j] == '=' || logical[j] == ':') {
			j++
			for j < len(logical) && (logical[j] == ' ' || logical[j] == '\t' || logical[j] == '\f') {
				j++
			}
		}
		// the raw prefix of the first physical line up to the value
		phys := strings.TrimRight(lines[first], "\r\n")
		indent := phys[:len(phys)-len(strings.TrimLeft(phys, " \t\f"))]
		rawKeySep := indent + logical[:j]
		if i != first && j > len(strings.TrimLeft(phys, " \t\f")) {
			// key or separator continued over lines: rewrite the key plainly
			rawKeySep = escapePropKey(unescapeProp(rawKey)) + "="
		}
		out = append(out, propEntry{first: first, last: i, key: unescapeProp(rawKey), value: unescapeProp(logical[j:]), rawKeySep: rawKeySep})
	}
	return out
}

// continues reports whether a line ends with an odd number of backslashes.
func continues(s string) bool {
	n := 0
	for i := len(s) - 1; i >= 0 && s[i] == '\\'; i-- {
		n++
	}
	return n%2 == 1
}

func unescapeProp(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	var b strings.Builder
	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r != '\\' || i+1 >= len(runes) {
			b.WriteRune(r)
			continue
		}
		i++
		switch runes[i] {
		case 't':
			b.WriteByte('\t')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 'f':
			b.WriteByte('\f')
		case 'u':
			if i+4 < len(runes) {
				if v, err := strconv.ParseUint(string(runes[i+1:i+5]), 16, 32); err == nil {
					u := rune(v)
					i += 4
					// a UTF-16 surrogate pair written as two escapes
					if utf16.IsSurrogate(u) && i+6 < len(runes) && runes[i+1] == '\\' && runes[i+2] == 'u' {
						if v2, err := strconv.ParseUint(string(runes[i+3:i+7]), 16, 32); err == nil {
							if dec := utf16.DecodeRune(u, rune(v2)); dec != 0xFFFD {
								b.WriteRune(dec)
								i += 6
								continue
							}
						}
					}
					b.WriteRune(u)
					continue
				}
			}
			b.WriteRune('u')
		default:
			b.WriteRune(runes[i])
		}
	}
	return b.String()
}

func escapePropValue(s string) string {
	var b strings.Builder
	for i, r := range s {
		switch {
		case r == ' ' && i == 0:
			b.WriteString(`\ `)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\f':
			b.WriteString(`\f`)
		case r < 0x20 || r > 0x7e:
			for _, u := range utf16.Encode([]rune{r}) {
				fmt.Fprintf(&b, `\u%04X`, u)
			}
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func escapePropKey(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case ' ', '=', ':', '#', '!':
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteString(strings.TrimPrefix(escapePropValue(string(r)), `\ `))
		}
	}
	return b.String()
}

func (propertiesEngine) decode(data []byte) (any, error) {
	out := map[string]any{}
	for _, e := range parsePropEntries(splitLines(data)) {
		out[e.key] = e.value
	}
	return out, nil
}

func (propertiesEngine) set(data []byte, _ any, p keyPath, v any) ([]byte, error) {
	if !isScalar(v) {
		return nil, fmt.Errorf("properties values must be text, numbers or booleans")
	}
	key := p[0].Key
	lines := splitLines(data)
	entries := parsePropEntries(lines)
	text := escapePropValue(scalarText(v))
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.key != key {
			continue
		}
		eol := lineEOL(lines[e.last], eolOf(data))
		repl := e.rawKeySep + text + eol
		out := deleteLines(lines, e.first, e.last)
		return joinLines(insertLines(out, e.first, []string{repl})), nil
	}
	eol := eolOf(data)
	lines = ensureTrailingEOL(lines, eol)
	lines = append(lines, escapePropKey(key)+"="+text+eol)
	return joinLines(lines), nil
}

func lineEOL(line, def string) string {
	switch {
	case strings.HasSuffix(line, "\r\n"):
		return "\r\n"
	case strings.HasSuffix(line, "\n"):
		return "\n"
	}
	return ""
}

func (propertiesEngine) unset(data []byte, _ any, p keyPath) ([]byte, error) {
	lines := splitLines(data)
	entries := parsePropEntries(lines)
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].key == p[0].Key {
			lines = deleteLines(lines, entries[i].first, entries[i].last)
		}
	}
	return joinLines(lines), nil
}

func (propertiesEngine) appendItem([]byte, any, keyPath, any) ([]byte, error) {
	return nil, fmt.Errorf("properties files have no lists")
}

func (propertiesEngine) removeAt([]byte, any, keyPath, int) ([]byte, error) {
	return nil, fmt.Errorf("properties files have no lists")
}
