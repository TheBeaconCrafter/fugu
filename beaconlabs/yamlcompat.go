package beaconlabs

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// The plugin reads its YAML files with Configurate, which uses SnakeYAML.
// SnakeYAML accepts a few things yaml.v3 rejects, and real plugin configs
// contain them:
//
//   - \uXXXX escapes of UTF-16 surrogates in double-quoted strings, e.g. an
//     emoji written as "😀". Java strings are UTF-16, so SnakeYAML
//     just appends the two halves; yaml.v3 rejects every escape in the
//     D800-DFFF range ("found invalid Unicode character escape code").
//   - duplicate mapping keys (SnakeYAML keeps the last value, yaml.v3 fails
//     when decoding into a struct or map).
//
// normalizeYAML rewrites the escapes to their \UXXXXXXXX form (a lone
// surrogate becomes U+FFFD) and decodeYAML drops duplicate keys before
// decoding, so the panel reads the same values as the plugin.

// normalizeYAML rewrites surrogate escapes inside double-quoted scalars. Only
// double-quoted scalars interpret escapes, so plain, single-quoted and block
// scalars as well as comments are copied unchanged.
func normalizeYAML(content []byte) []byte {
	out, _ := normalizeYAMLMap(content)
	return out
}

// normalizeYAMLMap is normalizeYAML that also reports where a surrogate pair
// (12 characters) became a 10 character escape: line -> columns (1-based, in
// characters of the normalized text). Line numbers never change.
func normalizeYAMLMap(content []byte) ([]byte, map[int][]int) {
	src := string(content)
	shifts := map[int][]int{}
	if !strings.Contains(src, `\u`) {
		return content, shifts
	}
	var b strings.Builder
	b.Grow(len(src))

	inDQ := false     // inside a double-quoted scalar (may span lines)
	blockIndent := -1 // >= 0 while inside a block scalar (| or >)
	for lineNo, line := range strings.SplitAfter(src, "\n") {
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if blockIndent >= 0 && !inDQ {
			if strings.TrimSpace(line) == "" || indent > blockIndent {
				b.WriteString(line)
				continue
			}
			blockIndent = -1
		}

		inSQ := false
		flow := 0           // depth of [ ] / { } on this line
		var prev byte       // last significant character outside scalars; 0 = line start
		significant := line // the line without its comment, for the block scalar check
		for i := 0; i < len(line); {
			c := line[i]
			if inDQ {
				if c == '\\' && i+1 < len(line) {
					if line[i+1] == 'u' {
						if repl, n := surrogateEscape(line[i:]); n > 0 {
							if n != len(repl) {
								col := utf8.RuneCountInString(line[:i]) + 1 - (n-len(repl))*len(shifts[lineNo+1])
								shifts[lineNo+1] = append(shifts[lineNo+1], col)
							}
							b.WriteString(repl)
							i += n
							continue
						}
					}
					b.WriteString(line[i : i+2])
					i += 2
					continue
				}
				if c == '"' {
					inDQ = false
					prev = '"'
				}
				b.WriteByte(c)
				i++
				continue
			}
			if inSQ {
				if c == '\'' {
					if i+1 < len(line) && line[i+1] == '\'' {
						b.WriteString("''")
						i += 2
						continue
					}
					inSQ = false
					prev = '\''
				}
				b.WriteByte(c)
				i++
				continue
			}
			switch {
			case c == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t'):
				significant = line[:i]
				b.WriteString(line[i:])
				i = len(line)
				continue
			case c == '"' && scalarStart(prev, flow):
				inDQ = true
			case c == '\'' && scalarStart(prev, flow):
				inSQ = true
			case (c == '[' || c == '{') && scalarStart(prev, flow):
				flow++
			case (c == ']' || c == '}') && flow > 0:
				flow--
			}
			if c != ' ' && c != '\t' && c != '\r' && c != '\n' {
				prev = c
			}
			b.WriteByte(c)
			i++
		}
		if !inDQ && !inSQ && blockHeader.MatchString(strings.TrimRight(significant, " \t\r\n")) {
			// content must be indented deeper than the key ("- key: |" counts the dash)
			blockIndent = indent
			for rest := line[indent:]; strings.HasPrefix(rest, "- "); {
				trimmed := strings.TrimLeft(rest[2:], " ")
				blockIndent += len(rest) - len(trimmed)
				rest = trimmed
			}
		}
	}
	return []byte(b.String()), shifts
}

// a block scalar header: "key: |", "- >-", "key: |2+"
var blockHeader = regexp.MustCompile(`(^|[:\-]\s+|^\s*)[|>][1-9]?[+-]?[1-9]?$`)

// scalarStart reports whether a quote after prev opens a quoted scalar (and
// is not just a character inside a plain scalar like `say "hi"`).
func scalarStart(prev byte, flow int) bool {
	switch prev {
	case 0, ':', '-', '?', '[', '{':
		return true
	case ',':
		return flow > 0
	}
	return false
}

// surrogateEscape looks at s = `\uXXXX...`. For a surrogate pair it returns
// the equivalent \UXXXXXXXX escape, for a lone surrogate \uFFFD; n is the
// number of bytes consumed, 0 when s is not a surrogate escape.
func surrogateEscape(s string) (string, int) {
	hi, ok := hex4(s)
	if !ok || hi < 0xD800 || hi > 0xDFFF {
		return "", 0
	}
	if hi <= 0xDBFF && len(s) >= 12 && s[6] == '\\' && s[7] == 'u' {
		if lo, ok := hex4(s[6:]); ok && lo >= 0xDC00 && lo <= 0xDFFF {
			r := 0x10000 + (hi-0xD800)<<10 + (lo - 0xDC00)
			return fmt.Sprintf(`\U%08X`, r), 12
		}
	}
	return `\uFFFD`, 6
}

func hex4(s string) (int, bool) {
	if len(s) < 6 || s[0] != '\\' || s[1] != 'u' {
		return 0, false
	}
	v, err := strconv.ParseUint(s[2:6], 16, 32)
	if err != nil {
		return 0, false
	}
	return int(v), true
}

// parseYAMLNode parses (normalized) YAML into a document node with duplicate
// mapping keys removed, keeping the last one like SnakeYAML.
func parseYAMLNode(content []byte) (*yaml.Node, error) {
	doc, err := parseYAMLPositions(content)
	if err != nil {
		return nil, err
	}
	dedupeKeys(doc, map[*yaml.Node]bool{})
	return doc, nil
}

// parseYAMLPositions parses (normalized) YAML keeping duplicate keys; node
// lines and columns refer to the original content, so the raw text can be
// edited at those positions.
func parseYAMLPositions(content []byte) (*yaml.Node, error) {
	normalized, shifts := normalizeYAMLMap(content)
	var doc yaml.Node
	if err := yaml.Unmarshal(normalized, &doc); err != nil {
		return nil, err
	}
	if len(shifts) > 0 {
		fixColumns(&doc, shifts, map[*yaml.Node]bool{})
	}
	return &doc, nil
}

func fixColumns(n *yaml.Node, shifts map[int][]int, seen map[*yaml.Node]bool) {
	if n == nil || seen[n] {
		return
	}
	seen[n] = true
	add := 0
	for _, col := range shifts[n.Line] {
		if col < n.Column {
			add += 2
		}
	}
	n.Column += add
	for _, c := range n.Content {
		fixColumns(c, shifts, seen)
	}
}

func dedupeKeys(n *yaml.Node, seen map[*yaml.Node]bool) {
	if n == nil || seen[n] {
		return
	}
	seen[n] = true
	if n.Kind == yaml.MappingNode {
		last := map[string]int{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind == yaml.ScalarNode && k.Tag != "!!merge" {
				last[k.Value] = i
			}
		}
		out := n.Content[:0]
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind == yaml.ScalarNode && k.Tag != "!!merge" && last[k.Value] != i {
				continue
			}
			out = append(out, n.Content[i], n.Content[i+1])
		}
		n.Content = out
	}
	for _, c := range n.Content {
		dedupeKeys(c, seen)
	}
	dedupeKeys(n.Alias, seen)
}

// decodeYAML decodes content into out the way the plugin reads it.
func decodeYAML(content []byte, out any) error {
	doc, err := parseYAMLNode(content)
	if err != nil {
		return err
	}
	if len(doc.Content) == 0 {
		return nil
	}
	return doc.Decode(out)
}

// extractSection returns the block of a top-level key: its own line and the
// following indented, blank or comment lines. nil when the key is missing.
func extractSection(content []byte, key string) []byte {
	lines := strings.SplitAfter(string(content), "\n")
	var out []string
	in := false
	for _, line := range lines {
		trimmed := strings.TrimRight(line, "\r\n")
		topLevel := trimmed != "" && trimmed[0] != ' ' && trimmed[0] != '\t' && trimmed[0] != '#'
		if topLevel {
			if in {
				break
			}
			if topLevelKey(trimmed) == key {
				in = true
			}
		}
		if in {
			out = append(out, line)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return []byte(strings.Join(out, ""))
}

// topLevelKey returns the key of a "key: value" line (quotes removed).
func topLevelKey(line string) string {
	if line == "" {
		return ""
	}
	if line[0] == '"' || line[0] == '\'' {
		end := strings.IndexByte(line[1:], line[0])
		if end < 0 {
			return ""
		}
		return line[1 : end+1]
	}
	if i := strings.Index(line, ":"); i > 0 {
		return strings.TrimSpace(line[:i])
	}
	return ""
}

// decodeYAMLSections decodes the whole document into out; when that fails it
// decodes the given top-level sections one by one, so a broken MOTD does not
// hide the database or maintenance settings. The returned error is the one of
// the whole document (nil when it parsed).
func decodeYAMLSections(content []byte, out any, keys ...string) error {
	err := decodeYAML(content, out)
	if err == nil {
		return nil
	}
	for _, k := range keys {
		if section := extractSection(content, k); section != nil {
			_ = decodeYAML(section, out)
		}
	}
	return err
}

var sectionValue = regexp.MustCompile(`^\s+([A-Za-z0-9_-]+)\s*:\s*(.*?)\s*$`)

// scrapeSection reads "key: value" lines of a top-level section without a
// YAML parser, the last resort for a section that does not parse on its own.
// Only single-line scalars directly below the section are returned.
func scrapeSection(content []byte, key string) map[string]string {
	out := map[string]string{}
	section := extractSection(content, key)
	if section == nil {
		return out
	}
	childIndent := -1
	for i, line := range strings.Split(string(section), "\n") {
		if i == 0 || strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		if childIndent < 0 {
			childIndent = indent
		}
		if indent != childIndent {
			continue
		}
		m := sectionValue.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		out[m[1]] = scrapeScalar(m[2])
	}
	return out
}

func scrapeScalar(v string) string {
	switch {
	case strings.HasPrefix(v, `"`):
		end := closingDoubleQuote(v)
		if end < 0 {
			return strings.Trim(v, `"`)
		}
		var s string
		if err := yaml.Unmarshal(normalizeYAML([]byte(v[:end+1])), &s); err == nil {
			return s
		}
		return v[1:end]
	case strings.HasPrefix(v, `'`):
		for i := 1; i < len(v); i++ {
			if v[i] == '\'' {
				if i+1 < len(v) && v[i+1] == '\'' {
					i++
					continue
				}
				return strings.ReplaceAll(v[1:i], "''", "'")
			}
		}
		return strings.Trim(v, `'`)
	}
	if i := strings.Index(v, " #"); i >= 0 {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}

func closingDoubleQuote(v string) int {
	for i := 1; i < len(v); i++ {
		switch v[i] {
		case '\\':
			i++
		case '"':
			return i
		}
	}
	return -1
}

// DecodeYAML decodes plugin YAML the way SnakeYAML-based plugins read it (surrogate escapes, duplicate keys).
// Other packages that read plugin configs (the network screen) use it so they agree with the plugin.
func DecodeYAML(content []byte, out any) error {
	return decodeYAML(content, out)
}
