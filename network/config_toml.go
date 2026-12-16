package network

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
)

// tomlEngine edits TOML files (velocity.toml) in their text: values are replaced in place, keys are inserted at
// the end of their table, and tables are removed with their sections. Arrays of tables ([[x]]) are read but
// not edited.
type tomlEngine struct{}

func (tomlEngine) decode(data []byte) (any, error) {
	out := map[string]any{}
	if err := toml.Unmarshal(data, &out); err != nil {
		var de *toml.DecodeError
		if errors.As(err, &de) {
			row, col := de.Position()
			return nil, Invalid("invalid TOML: line %d column %d: %s", row, col, de.Error())
		}
		return nil, Invalid("invalid TOML: %s", err)
	}
	return normalizeValue(out), nil
}

const (
	tomlKV = iota
	tomlHeader
	tomlArrayHeader
)

// tomlStmt is a table header or a key/value line. start and end are byte offsets of its whole lines (end
// includes the line ending); vs and ve delimit the value of a key/value.
type tomlStmt struct {
	kind       int
	start, end int
	vs, ve     int
	path       keyPath // full path (table + key) for key/values, the table for headers
	inArray    bool    // inside an array of tables
	indent     string
}

type tomlDoc struct {
	s     string
	eol   string
	stmts []tomlStmt
}

func parseTOMLDoc(data []byte) (*tomlDoc, error) {
	d := &tomlDoc{s: string(data), eol: eolOf(data)}
	s := d.s
	var table keyPath
	inArray := false
	var arrayTables []keyPath
	i := 0
	for i < len(s) {
		lineStart := i
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		indent := s[lineStart:i]
		if i >= len(s) {
			break
		}
		switch s[i] {
		case '\n', '\r':
			i = lineEnd(s, i)
			continue
		case '#':
			i = lineEnd(s, i)
			continue
		case '[':
			kind := tomlHeader
			j := i + 1
			if j < len(s) && s[j] == '[' {
				kind = tomlArrayHeader
				j++
			}
			p, next, err := parseTOMLKey(s, j)
			if err != nil {
				return nil, err
			}
			j = skipSpace(s, next)
			closing := "]"
			if kind == tomlArrayHeader {
				closing = "]]"
			}
			if !strings.HasPrefix(s[j:], closing) {
				return nil, Invalid("invalid TOML: line %d: bad table header", lineNo(s, i))
			}
			table = p
			inArray = kind == tomlArrayHeader
			if inArray {
				arrayTables = append(arrayTables, p)
			}
			for _, at := range arrayTables {
				if hasPrefix(p, at) {
					inArray = true
				}
			}
			end := lineEnd(s, j+len(closing))
			d.stmts = append(d.stmts, tomlStmt{kind: kind, start: lineStart, end: end, path: p, inArray: inArray, indent: indent})
			i = end
		default:
			p, next, err := parseTOMLKey(s, i)
			if err != nil {
				return nil, err
			}
			j := skipSpace(s, next)
			if j >= len(s) || s[j] != '=' {
				return nil, Invalid("invalid TOML: line %d: expected =", lineNo(s, i))
			}
			vs := skipSpace(s, j+1)
			ve, err := scanTOMLValue(s, vs)
			if err != nil {
				return nil, err
			}
			full := append(append(keyPath{}, table...), p...)
			end := lineEnd(s, ve)
			d.stmts = append(d.stmts, tomlStmt{kind: tomlKV, start: lineStart, end: end, vs: vs, ve: ve, path: full, inArray: inArray, indent: indent})
			i = end
		}
	}
	return d, nil
}

func lineNo(s string, i int) int {
	return 1 + strings.Count(s[:i], "\n")
}

func skipSpace(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i
}

// lineEnd returns the offset after the line ending at or after i.
func lineEnd(s string, i int) int {
	j := strings.IndexByte(s[i:], '\n')
	if j < 0 {
		return len(s)
	}
	return i + j + 1
}

func hasPrefix(p, prefix keyPath) bool {
	if len(prefix) > len(p) {
		return false
	}
	for i := range prefix {
		if p[i] != prefix[i] {
			return false
		}
	}
	return true
}

func samePath(a, b keyPath) bool {
	return len(a) == len(b) && hasPrefix(a, b)
}

var tomlBareKey = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// parseTOMLKey parses a dotted TOML key starting at i.
func parseTOMLKey(s string, i int) (keyPath, int, error) {
	var p keyPath
	for {
		i = skipSpace(s, i)
		if i >= len(s) {
			return nil, i, Invalid("invalid TOML: unexpected end of file in a key")
		}
		switch s[i] {
		case '"':
			j := i + 1
			for j < len(s) && s[j] != '"' && s[j] != '\n' {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(s) || s[j] != '"' {
				return nil, i, Invalid("invalid TOML: line %d: unterminated quoted key", lineNo(s, i))
			}
			k, err := strconv.Unquote(s[i : j+1])
			if err != nil {
				k = s[i+1 : j]
			}
			p = append(p, pathSeg{Key: k})
			i = j + 1
		case '\'':
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				return nil, i, Invalid("invalid TOML: line %d: unterminated quoted key", lineNo(s, i))
			}
			p = append(p, pathSeg{Key: s[i+1 : i+1+j]})
			i = i + j + 2
		default:
			j := i
			for j < len(s) && (s[j] >= 'A' && s[j] <= 'Z' || s[j] >= 'a' && s[j] <= 'z' || s[j] >= '0' && s[j] <= '9' || s[j] == '_' || s[j] == '-') {
				j++
			}
			if j == i {
				return nil, i, Invalid("invalid TOML: line %d: bad key", lineNo(s, i))
			}
			p = append(p, pathSeg{Key: s[i:j]})
			i = j
		}
		k := skipSpace(s, i)
		if k < len(s) && s[k] == '.' {
			i = k + 1
			continue
		}
		return p, i, nil
	}
}

// scanTOMLValue returns the offset just after the value starting at i (strings, arrays and inline tables may
// span lines).
func scanTOMLValue(s string, i int) (int, error) {
	depth := 0
	last := i
	for i < len(s) {
		c := s[i]
		switch {
		case strings.HasPrefix(s[i:], `"""`) || strings.HasPrefix(s[i:], `'''`):
			q := s[i : i+3]
			j := i + 3
			for {
				k := strings.Index(s[j:], q)
				if k < 0 {
					return 0, Invalid("invalid TOML: line %d: unterminated multi-line string", lineNo(s, i))
				}
				j += k
				if q == `"""` && escaped(s, j) {
					j++
					continue
				}
				// up to two extra quotes belong to the string
				j += 3
				for n := 0; n < 2 && j < len(s) && s[j] == q[0]; n++ {
					j++
				}
				break
			}
			i, last = j, j
			continue
		case c == '"':
			j := i + 1
			for j < len(s) && s[j] != '"' && s[j] != '\n' {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(s) || s[j] != '"' {
				return 0, Invalid("invalid TOML: line %d: unterminated string", lineNo(s, i))
			}
			i, last = j+1, j+1
			continue
		case c == '\'':
			j := strings.IndexAny(s[i+1:], "'\n")
			if j < 0 || s[i+1+j] != '\'' {
				return 0, Invalid("invalid TOML: line %d: unterminated string", lineNo(s, i))
			}
			i, last = i+j+2, i+j+2
			continue
		case c == '#':
			i = lineEnd(s, i)
			if depth == 0 {
				return last, nil
			}
			continue
		case c == '\n':
			if depth == 0 {
				return last, nil
			}
		case c == '[' || c == '{':
			depth++
		case c == ']' || c == '}':
			depth--
		}
		if c != ' ' && c != '\t' && c != '\r' && c != '\n' {
			last = i + 1
		}
		i++
	}
	if depth != 0 {
		return 0, Invalid("invalid TOML: unterminated array or inline table")
	}
	return last, nil
}

func escaped(s string, j int) bool {
	n := 0
	for k := j - 1; k >= 0 && s[k] == '\\'; k-- {
		n++
	}
	return n%2 == 1
}

func tomlKeyText(k string) string {
	if tomlBareKey.MatchString(k) {
		return k
	}
	return tomlBasicString(k)
}

func tomlKeyPath(p keyPath) string {
	parts := make([]string, len(p))
	for i, s := range p {
		parts[i] = tomlKeyText(s.Key)
	}
	return strings.Join(parts, ".")
}

func tomlBasicString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// tomlValue renders a value, keeping the style of the value text it replaces (old) where it can.
func tomlValue(v any, old string) string {
	switch t := v.(type) {
	case string:
		if strings.HasPrefix(old, "'") && !strings.HasPrefix(old, "'''") && !strings.ContainsAny(t, "'\n\r") && !strings.ContainsFunc(t, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return "'" + t + "'"
		}
		return tomlBasicString(t)
	case float64:
		switch {
		case math.IsInf(t, 1):
			return "inf"
		case math.IsInf(t, -1):
			return "-inf"
		case math.IsNaN(t):
			return "nan"
		}
		s := strconv.FormatFloat(t, 'g', -1, 64)
		if !strings.ContainsAny(s, ".eE") {
			s += ".0"
		}
		return s
	case time.Time:
		return t.Format(time.RFC3339Nano)
	case []any:
		parts := make([]string, len(t))
		for i, x := range t {
			parts[i] = tomlValue(x, "")
		}
		if strings.Contains(old, "\n") && len(parts) > 0 {
			lines := strings.Split(old, "\n")
			elemIndent := "  "
			if len(lines) > 1 {
				l := strings.TrimRight(lines[1], "\r")
				if ws := l[:len(l)-len(strings.TrimLeft(l, " \t"))]; ws != "" {
					elemIndent = ws
				}
			}
			lastLine := strings.TrimRight(lines[len(lines)-1], "\r")
			closeIndent := lastLine[:len(lastLine)-len(strings.TrimLeft(lastLine, " \t"))]
			inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(old), "]"))
			trailing := strings.HasSuffix(stripTOMLComments(inner), ",")
			eol := "\n"
			if strings.Contains(old, "\r\n") {
				eol = "\r\n"
			}
			var b strings.Builder
			b.WriteString("[" + eol)
			for i, p := range parts {
				b.WriteString(elemIndent + p)
				if i < len(parts)-1 || trailing {
					b.WriteByte(',')
				}
				b.WriteString(eol)
			}
			b.WriteString(closeIndent + "]")
			return b.String()
		}
		if len(parts) == 0 {
			return "[]"
		}
		if strings.HasPrefix(old, "[ ") {
			return "[ " + strings.Join(parts, ", ") + " ]"
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]any:
		if len(t) == 0 {
			return "{}"
		}
		keys := sortedMapKeys(t)
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = tomlKeyText(k) + " = " + tomlValue(t[k], "")
		}
		return "{ " + strings.Join(parts, ", ") + " }"
	case nil:
		return `""`
	}
	return scalarText(v)
}

func stripTOMLComments(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if i := strings.Index(l, "#"); i >= 0 && !strings.ContainsAny(l[:i], `"'`) {
			l = l[:i]
		}
		out = append(out, strings.TrimSpace(l))
	}
	return strings.TrimSpace(strings.Join(out, " "))
}

func (d *tomlDoc) splice(from, to int, text string) []byte {
	return []byte(d.s[:from] + text + d.s[to:])
}

func (d *tomlDoc) checkArrayTables(p keyPath) error {
	for _, st := range d.stmts {
		if st.kind == tomlArrayHeader && hasPrefix(p, st.path) {
			return fmt.Errorf("editing arrays of tables ([[%s]]) is not supported", tomlKeyPath(st.path))
		}
	}
	return nil
}

// kvFor returns the key/value statement whose key is p or a prefix of p.
func (d *tomlDoc) kvFor(p keyPath) *tomlStmt {
	for i := range d.stmts {
		st := &d.stmts[i]
		if st.kind == tomlKV && !st.inArray && hasPrefix(p, st.path) {
			return st
		}
	}
	return nil
}

func (d *tomlDoc) header(p keyPath) *tomlStmt {
	for i := range d.stmts {
		if d.stmts[i].kind == tomlHeader && samePath(d.stmts[i].path, p) {
			return &d.stmts[i]
		}
	}
	return nil
}

// editInside re-renders the value of kv with op applied below it.
func (d *tomlDoc) editInside(kv *tomlStmt, tree any, op primOp) ([]byte, error) {
	cur, ok := getPath(tree, kv.path)
	if !ok {
		return nil, fmt.Errorf("%s not found", kv.path)
	}
	rel := op
	rel.path = op.path[len(kv.path):]
	var next any
	var err error
	if len(rel.path) == 0 {
		next, err = applyList(cur, rel)
	} else {
		next, err = applyAt(deepCopy(cur), rel.path, rel)
	}
	if err != nil {
		return nil, err
	}
	return d.splice(kv.vs, kv.ve, tomlValue(next, d.s[kv.vs:kv.ve])), nil
}

// sectionEnd returns the end offset of the section of the header at index h (the last statement before the
// next header that is not below it when nested, else before the next header).
func (d *tomlDoc) sectionEnd(h int, nested bool) int {
	end := d.stmts[h].end
	for j := h + 1; j < len(d.stmts); j++ {
		st := d.stmts[j]
		if st.kind != tomlKV && (!nested || !hasPrefix(st.path, d.stmts[h].path)) {
			break
		}
		end = st.end
	}
	return end
}

func (d *tomlDoc) set(tree any, p keyPath, v any) ([]byte, error) {
	if err := d.checkArrayTables(p); err != nil {
		return nil, err
	}
	if kv := d.kvFor(p); kv != nil {
		if samePath(kv.path, p) {
			return d.splice(kv.vs, kv.ve, tomlValue(v, d.s[kv.vs:kv.ve])), nil
		}
		return d.editInside(kv, tree, primOp{kind: opSet, path: p, value: v})
	}
	if _, exists := getPath(tree, p); exists {
		// a table replaced by another kind of value: remove it, then add the key
		out, err := d.unset(tree, p)
		if err != nil {
			return nil, err
		}
		nd, err := parseTOMLDoc(out)
		if err != nil {
			return nil, err
		}
		t2, _ := applyGeneric(tree, primOp{kind: opUnset, path: p})
		return nd.set(t2, p, v)
	}
	// the longest prefix of p with a [table] header (or the root)
	var section *tomlStmt
	sectionIdx := -1
	for i := range d.stmts {
		st := d.stmts[i]
		if st.kind == tomlHeader && len(st.path) < len(p) && hasPrefix(p, st.path) && (section == nil || len(st.path) > len(section.path)) {
			section, sectionIdx = &d.stmts[i], i
		}
	}
	var base keyPath
	if section != nil {
		base = section.path
	}
	rel := p[len(base):]
	for _, s := range rel {
		if s.IsIndex {
			return nil, fmt.Errorf("list index %d out of range", s.Index)
		}
	}
	if m, ok := v.(map[string]any); ok && len(m) > 0 && d.header(p) == nil {
		// a new table at the end of the file
		var b strings.Builder
		if len(d.s) > 0 && !strings.HasSuffix(d.s, "\n") {
			b.WriteString(d.eol)
		}
		if len(d.s) > 0 {
			b.WriteString(d.eol)
		}
		b.WriteString("[" + tomlKeyPath(p) + "]" + d.eol)
		for _, k := range sortedMapKeys(m) {
			b.WriteString(tomlKeyText(k) + " = " + tomlValue(m[k], "") + d.eol)
		}
		return []byte(d.s + b.String()), nil
	}
	line := tomlKeyPath(rel) + " = " + tomlValue(v, "")
	// insert after the last key/value of the section
	at := -1
	indent := ""
	if section != nil {
		at = section.end
		for j := sectionIdx + 1; j < len(d.stmts) && d.stmts[j].kind == tomlKV; j++ {
			at, indent = d.stmts[j].end, d.stmts[j].indent
		}
	} else {
		for j := 0; j < len(d.stmts) && d.stmts[j].kind == tomlKV; j++ {
			at, indent = d.stmts[j].end, d.stmts[j].indent
		}
		if at < 0 {
			at = 0
			if len(d.stmts) > 0 {
				// before the first header and the comments above it
				at = d.stmts[0].start
				for at > 0 {
					prev := strings.LastIndexByte(d.s[:at-1], '\n') + 1
					if !strings.HasPrefix(strings.TrimSpace(d.s[prev:at]), "#") {
						break
					}
					at = prev
				}
				return []byte(d.s[:at] + line + d.eol + d.eol + d.s[at:]), nil
			}
			at = len(d.s)
		}
	}
	prefix := ""
	if at > 0 && d.s[at-1] != '\n' {
		prefix = d.eol
	}
	return []byte(d.s[:at] + prefix + indent + line + d.eol + d.s[at:]), nil
}

func (d *tomlDoc) unset(tree any, p keyPath) ([]byte, error) {
	if err := d.checkArrayTables(p); err != nil {
		return nil, err
	}
	if kv := d.kvFor(p); kv != nil {
		if samePath(kv.path, p) {
			return d.splice(kv.start, kv.end, ""), nil
		}
		return d.editInside(kv, tree, primOp{kind: opUnset, path: p})
	}
	// a table: remove its header sections, sub-tables and dotted keys below it
	type span struct{ from, to int }
	var spans []span
	for i, st := range d.stmts {
		switch {
		case st.kind == tomlHeader && hasPrefix(st.path, p):
			spans = append(spans, span{st.start, d.sectionEnd(i, false)})
		case st.kind == tomlKV && hasPrefix(st.path, p):
			spans = append(spans, span{st.start, st.end})
		}
	}
	if len(spans) == 0 {
		return []byte(d.s), nil
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].from < spans[j].from })
	var merged []span
	for _, sp := range spans {
		if n := len(merged); n > 0 && sp.from <= merged[n-1].to {
			merged[n-1].to = max(merged[n-1].to, sp.to)
			continue
		}
		merged = append(merged, sp)
	}
	s := d.s
	for i := len(merged) - 1; i >= 0; i-- {
		sp := merged[i]
		// blank lines after a removed section go with it
		to := sp.to
		for to < len(s) {
			e := lineEnd(s, to)
			if strings.TrimSpace(s[to:e]) != "" {
				break
			}
			to = e
		}
		if to < len(s) {
			sp.to = to
		}
		s = s[:sp.from] + s[sp.to:]
	}
	return []byte(s), nil
}

func (e tomlEngine) set(data []byte, tree any, p keyPath, v any) ([]byte, error) {
	d, err := parseTOMLDoc(data)
	if err != nil {
		return nil, err
	}
	return d.set(tree, p, v)
}

func (e tomlEngine) unset(data []byte, tree any, p keyPath) ([]byte, error) {
	d, err := parseTOMLDoc(data)
	if err != nil {
		return nil, err
	}
	return d.unset(tree, p)
}

func (e tomlEngine) listOp(data []byte, tree any, op primOp) ([]byte, error) {
	d, err := parseTOMLDoc(data)
	if err != nil {
		return nil, err
	}
	if err := d.checkArrayTables(op.path); err != nil {
		return nil, err
	}
	kv := d.kvFor(op.path)
	if kv == nil {
		return nil, fmt.Errorf("%s is not a list", op.path)
	}
	return d.editInside(kv, tree, op)
}

func (e tomlEngine) appendItem(data []byte, tree any, p keyPath, v any) ([]byte, error) {
	return e.listOp(data, tree, primOp{kind: opAppend, path: p, value: v})
}

func (e tomlEngine) removeAt(data []byte, tree any, p keyPath, idx int) ([]byte, error) {
	return e.listOp(data, tree, primOp{kind: opRemoveAt, path: p, index: idx})
}
