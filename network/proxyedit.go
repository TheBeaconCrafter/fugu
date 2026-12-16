package network

import (
	"fmt"
	"regexp"
	"strings"
)

// Line-level edits of velocity.toml: add and remove [servers] entries, the try list and forced hosts, keeping
// every other byte of the file as it was (comments, order, spacing, line endings). Velocity cannot change these
// at runtime, so the file is what survives a proxy restart; BeaconLabsVelocity 1.9.0+ registers servers at
// runtime on top (see spinup.go).

// tomlDoc is a TOML file split into lines that keep their own line endings.
type tomlDoc struct {
	lines []string
	eol   string
}

func parseTomlDoc(data []byte) *tomlDoc {
	s := string(data)
	eol := "\n"
	if strings.Contains(s, "\r\n") {
		eol = "\r\n"
	}
	d := &tomlDoc{eol: eol}
	for s != "" {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			d.lines = append(d.lines, s)
			break
		}
		d.lines = append(d.lines, s[:i+1])
		s = s[i+1:]
	}
	return d
}

func (d *tomlDoc) bytes() []byte {
	return []byte(strings.Join(d.lines, ""))
}

// body returns a line without its line ending.
func lineBody(l string) string {
	return strings.TrimRight(l, "\r\n")
}

func (d *tomlDoc) ending(i int) string {
	l := d.lines[i]
	return l[len(lineBody(l)):]
}

// insert inserts new lines (bodies, without endings) before index at.
func (d *tomlDoc) insert(at int, bodies ...string) {
	if at > 0 && at == len(d.lines) && d.ending(at-1) == "" {
		d.lines[at-1] += d.eol
	}
	add := make([]string, len(bodies))
	for i, b := range bodies {
		add[i] = b + d.eol
	}
	d.lines = append(d.lines[:at], append(add, d.lines[at:]...)...)
}

func (d *tomlDoc) remove(from, to int) {
	d.lines = append(d.lines[:from], d.lines[to+1:]...)
}

// tomlEntry is a key = value pair; the value may span lines (arrays).
type tomlEntry struct {
	Section string
	Key     string
	Quoted  bool
	Line    int
	EndLine int
	// ValueStart is the byte offset of the value in Line, ValueEnd the offset after it in EndLine.
	ValueStart int
	ValueEnd   int
}

type tomlHeader struct {
	Name string
	Line int
}

// scan finds section headers and key/value entries.
func (d *tomlDoc) scan() (headers []tomlHeader, entries []tomlEntry) {
	section := ""
	for i := 0; i < len(d.lines); i++ {
		body := lineBody(d.lines[i])
		trim := strings.TrimSpace(body)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		if strings.HasPrefix(trim, "[") {
			name, ok := parseHeader(trim)
			if ok {
				section = name
				headers = append(headers, tomlHeader{Name: name, Line: i})
			}
			continue
		}
		key, quoted, rest, ok := parseKey(body)
		if !ok {
			continue
		}
		e := tomlEntry{Section: section, Key: key, Quoted: quoted, Line: i}
		// skip spaces after '='
		start := rest
		for start < len(body) && (body[start] == ' ' || body[start] == '\t') {
			start++
		}
		e.ValueStart = start
		endLine, endCol := d.valueEnd(i, start)
		e.EndLine, e.ValueEnd = endLine, endCol
		entries = append(entries, e)
		i = endLine
	}
	return
}

// parseHeader parses "[name]" or "[ \"quoted\" ]" with an optional trailing comment. Array tables are ignored.
func parseHeader(trim string) (string, bool) {
	if strings.HasPrefix(trim, "[[") {
		return "", false
	}
	end := strings.Index(trim, "]")
	if end < 0 {
		return "", false
	}
	inner := strings.TrimSpace(trim[1:end])
	if u, ok := unquoteToml(inner); ok {
		return u, true
	}
	return inner, true
}

var bareKey = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// parseKey parses the key of a key/value line and returns the offset after '='.
func parseKey(body string) (key string, quoted bool, after int, ok bool) {
	i := 0
	for i < len(body) && (body[i] == ' ' || body[i] == '\t') {
		i++
	}
	if i >= len(body) {
		return "", false, 0, false
	}
	switch body[i] {
	case '"', '\'':
		q := body[i]
		j := i + 1
		for j < len(body) && body[j] != q {
			if q == '"' && body[j] == '\\' {
				j++
			}
			j++
		}
		if j >= len(body) {
			return "", false, 0, false
		}
		u, uok := unquoteToml(body[i : j+1])
		if !uok {
			return "", false, 0, false
		}
		key, quoted, i = u, true, j+1
	default:
		j := i
		for j < len(body) && body[j] != '=' && body[j] != ' ' && body[j] != '\t' {
			j++
		}
		key, i = body[i:j], j
	}
	for i < len(body) && (body[i] == ' ' || body[i] == '\t') {
		i++
	}
	if i >= len(body) || body[i] != '=' || key == "" {
		return "", false, 0, false
	}
	return key, quoted, i + 1, true
}

// valueEnd finds where a value starting at (line, col) ends: the matching bracket of an array or inline table
// (possibly lines later), the closing quote of a string, or the end of a scalar.
func (d *tomlDoc) valueEnd(line, col int) (int, int) {
	body := lineBody(d.lines[line])
	if col >= len(body) {
		return line, col
	}
	switch body[col] {
	case '[', '{':
		depth := 0
		l, c := line, col
		for l < len(d.lines) {
			b := lineBody(d.lines[l])
			for c < len(b) {
				ch := b[c]
				switch ch {
				case '#':
					c = len(b)
					continue
				case '"', '\'':
					c = skipString(b, c)
					continue
				case '[', '{':
					depth++
				case ']', '}':
					depth--
					if depth == 0 {
						return l, c + 1
					}
				}
				c++
			}
			l, c = l+1, 0
		}
		// unterminated: treat the rest of the first line as the value
		return line, len(body)
	case '"', '\'':
		if strings.HasPrefix(body[col:], `"""`) || strings.HasPrefix(body[col:], `'''`) {
			delim := body[col : col+3]
			if j := strings.Index(body[col+3:], delim); j >= 0 {
				return line, col + 3 + j + 3
			}
			for l := line + 1; l < len(d.lines); l++ {
				if j := strings.Index(lineBody(d.lines[l]), delim); j >= 0 {
					return l, j + 3
				}
			}
			return line, len(body)
		}
		return line, skipString(body, col)
	}
	end := len(body)
	if j := strings.Index(body[col:], "#"); j >= 0 {
		end = col + j
	}
	return line, len(strings.TrimRight(body[:end], " \t"))
}

// skipString returns the offset after the string starting at col (or the line's end when unterminated).
func skipString(b string, col int) int {
	q := b[col]
	j := col + 1
	for j < len(b) {
		if q == '"' && b[j] == '\\' {
			j += 2
			continue
		}
		if b[j] == q {
			return j + 1
		}
		j++
	}
	return len(b)
}

func unquoteToml(s string) (string, bool) {
	if len(s) < 2 {
		return "", false
	}
	switch {
	case s[0] == '\'' && s[len(s)-1] == '\'':
		return s[1 : len(s)-1], true
	case s[0] == '"' && s[len(s)-1] == '"':
		var b strings.Builder
		in := s[1 : len(s)-1]
		for i := 0; i < len(in); i++ {
			if in[i] == '\\' && i+1 < len(in) {
				i++
				switch in[i] {
				case 'n':
					b.WriteByte('\n')
				case 't':
					b.WriteByte('\t')
				default:
					b.WriteByte(in[i])
				}
				continue
			}
			b.WriteByte(in[i])
		}
		return b.String(), true
	}
	return "", false
}

func quoteToml(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`)
	return `"` + r.Replace(s) + `"`
}

func tomlKey(name string, quoted bool) string {
	if !quoted && bareKey.MatchString(name) {
		return name
	}
	return quoteToml(name)
}

// value returns the raw text of an entry's value.
func (d *tomlDoc) value(e tomlEntry) string {
	if e.Line == e.EndLine {
		return lineBody(d.lines[e.Line])[e.ValueStart:e.ValueEnd]
	}
	var b strings.Builder
	b.WriteString(lineBody(d.lines[e.Line])[e.ValueStart:])
	for l := e.Line + 1; l < e.EndLine; l++ {
		b.WriteString("\n")
		b.WriteString(lineBody(d.lines[l]))
	}
	b.WriteString("\n")
	b.WriteString(lineBody(d.lines[e.EndLine])[:e.ValueEnd])
	return b.String()
}

// stringValue returns the unquoted value of a string entry.
func (d *tomlDoc) stringValue(e tomlEntry) (string, bool) {
	return unquoteToml(d.value(e))
}

// arrayItem is a string in an array with its position.
type arrayItem struct {
	Value string
	Line  int
	Start int
	End   int
}

// arrayItems lists the strings of an array value.
func (d *tomlDoc) arrayItems(e tomlEntry) ([]arrayItem, bool) {
	body := lineBody(d.lines[e.Line])
	if e.ValueStart >= len(body) || body[e.ValueStart] != '[' {
		return nil, false
	}
	var items []arrayItem
	for l := e.Line; l <= e.EndLine; l++ {
		b := lineBody(d.lines[l])
		c, end := 0, len(b)
		if l == e.Line {
			c = e.ValueStart + 1
		}
		if l == e.EndLine {
			end = e.ValueEnd
		}
		for c < end {
			switch b[c] {
			case '#':
				c = end
				continue
			case '"', '\'':
				j := skipString(b, c)
				if u, ok := unquoteToml(b[c:j]); ok {
					items = append(items, arrayItem{Value: u, Line: l, Start: c, End: j})
				}
				c = j
				continue
			}
			c++
		}
	}
	return items, true
}

func indentOf(body string) string {
	return body[:len(body)-len(strings.TrimLeft(body, " \t"))]
}

// setArray replaces the items of an array entry, editing lines in place when the array has one item per inner
// line (Velocity's own layout) and rewriting the array otherwise.
func (d *tomlDoc) setArray(e tomlEntry, items []arrayItem, want []string) {
	if e.Line == e.EndLine {
		body := lineBody(d.lines[e.Line])
		sep := ", "
		if len(items) >= 2 {
			between := body[items[0].End:items[1].Start]
			sep = strings.TrimSpace(between)
			if strings.HasSuffix(between, " ") {
				sep += " "
			}
		}
		quoted := make([]string, len(want))
		for i, w := range want {
			quoted[i] = quoteToml(w)
		}
		d.lines[e.Line] = body[:e.ValueStart] + "[" + strings.Join(quoted, sep) + "]" + body[e.ValueEnd:] + d.ending(e.Line)
		return
	}
	lineBased := true
	perLine := map[int]int{}
	for _, it := range items {
		perLine[it.Line]++
		if it.Line == e.Line || it.Line == e.EndLine || perLine[it.Line] > 1 {
			lineBased = false
		}
	}
	if !lineBased {
		d.rewriteArray(e, want)
		return
	}
	have := make([]string, len(items))
	for i, it := range items {
		have[i] = it.Value
	}
	// removals first, then appends; order of kept items stays
	keep := map[string]bool{}
	for _, w := range want {
		keep[w] = true
	}
	trailingComma := len(items) > 0 && strings.HasPrefix(strings.TrimSpace(lineBody(d.lines[items[len(items)-1].Line])[items[len(items)-1].End:]), ",")
	removed := 0
	for i := len(items) - 1; i >= 0; i-- {
		if !keep[items[i].Value] {
			d.remove(items[i].Line, items[i].Line)
			removed++
		}
	}
	// re-read positions after removals
	e2, ok := d.findEntryAt(e.Line)
	if !ok {
		return
	}
	cur, _ := d.arrayItems(e2)
	present := map[string]bool{}
	for _, it := range cur {
		present[it.Value] = true
	}
	var add []string
	for _, w := range want {
		if !present[w] {
			add = append(add, w)
			present[w] = true
		}
	}
	if len(add) == 0 {
		if removed > 0 && !trailingComma && len(cur) > 0 {
			d.stripComma(cur[len(cur)-1])
		}
		return
	}
	indent := indentOf(lineBody(d.lines[e2.Line])) + "  "
	insertAt := e2.Line + 1
	if len(cur) > 0 {
		last := cur[len(cur)-1]
		indent = indentOf(lineBody(d.lines[last.Line]))
		insertAt = last.Line + 1
		if !d.hasCommaAfter(last) {
			b := lineBody(d.lines[last.Line])
			d.lines[last.Line] = b[:last.End] + "," + b[last.End:] + d.ending(last.Line)
		}
	}
	bodies := make([]string, len(add))
	for i, a := range add {
		bodies[i] = indent + quoteToml(a)
		if i < len(add)-1 || trailingComma {
			bodies[i] += ","
		}
	}
	d.insert(insertAt, bodies...)
}

func (d *tomlDoc) hasCommaAfter(it arrayItem) bool {
	return strings.HasPrefix(strings.TrimSpace(lineBody(d.lines[it.Line])[it.End:]), ",")
}

func (d *tomlDoc) stripComma(it arrayItem) {
	b := lineBody(d.lines[it.Line])
	rest := b[it.End:]
	j := strings.Index(rest, ",")
	if j < 0 || strings.TrimSpace(rest[:j]) != "" {
		return
	}
	d.lines[it.Line] = b[:it.End] + rest[:j] + rest[j+1:] + d.ending(it.Line)
}

// rewriteArray writes an array in Velocity's layout: one item per line, indented two spaces from the key.
func (d *tomlDoc) rewriteArray(e tomlEntry, want []string) {
	first := lineBody(d.lines[e.Line])
	last := lineBody(d.lines[e.EndLine])
	indent := indentOf(first)
	bodies := []string{first[:e.ValueStart] + "["}
	for i, w := range want {
		s := indent + "  " + quoteToml(w)
		if i < len(want)-1 {
			s += ","
		}
		bodies = append(bodies, s)
	}
	bodies = append(bodies, indent+"]"+last[e.ValueEnd:])
	end := d.ending(e.EndLine)
	d.remove(e.Line, e.EndLine)
	d.insert(e.Line, bodies...)
	if end == "" {
		// keep a missing final newline missing
		i := e.Line + len(bodies) - 1
		d.lines[i] = lineBody(d.lines[i])
	}
}

func (d *tomlDoc) findEntryAt(line int) (tomlEntry, bool) {
	_, entries := d.scan()
	for _, e := range entries {
		if e.Line == line {
			return e, true
		}
	}
	return tomlEntry{}, false
}

func (d *tomlDoc) find(section, key string) (tomlEntry, bool) {
	_, entries := d.scan()
	for _, e := range entries {
		if e.Section == section && e.Key == key {
			return e, true
		}
	}
	return tomlEntry{}, false
}

func (d *tomlDoc) sectionEntries(section string) []tomlEntry {
	_, entries := d.scan()
	var out []tomlEntry
	for _, e := range entries {
		if e.Section == section {
			out = append(out, e)
		}
	}
	return out
}

func (d *tomlDoc) header(section string) (int, bool) {
	headers, _ := d.scan()
	for _, h := range headers {
		if h.Name == section {
			return h.Line, true
		}
	}
	return 0, false
}

// afterHeaderComments returns the line after a section header and the comment lines right below it.
func (d *tomlDoc) afterHeaderComments(header int) int {
	i := header + 1
	for i < len(d.lines) && strings.HasPrefix(strings.TrimSpace(lineBody(d.lines[i])), "#") {
		i++
	}
	return i
}

// appendSection appends a section with lines at the end of the file, after a blank line.
func (d *tomlDoc) appendSection(section string, bodies ...string) {
	at := len(d.lines)
	lines := []string{}
	if at > 0 && strings.TrimSpace(lineBody(d.lines[at-1])) != "" {
		lines = append(lines, "")
	}
	lines = append(lines, "["+section+"]")
	lines = append(lines, bodies...)
	d.insert(at, lines...)
}

// VelocityConfig is what the network reads from velocity.toml.
type VelocityConfig struct {
	Bind                 string              `json:"bind,omitempty"`
	ForwardingMode       string              `json:"forwardingMode,omitempty"`
	ForwardingSecretFile string              `json:"forwardingSecretFile,omitempty"`
	ForwardingSecret     string              `json:"-"`
	Servers              []VelocityServer    `json:"servers"`
	Try                  []string            `json:"try"`
	ForcedHosts          map[string][]string `json:"forcedHosts"`
}

// VelocityServer is one [servers] entry.
type VelocityServer struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

// ParseVelocityConfig reads the parts of velocity.toml the network edits.
func ParseVelocityConfig(data []byte) *VelocityConfig {
	d := parseTomlDoc(data)
	_, entries := d.scan()
	cfg := &VelocityConfig{ForcedHosts: map[string][]string{}, Servers: []VelocityServer{}, Try: []string{}}
	for _, e := range entries {
		switch e.Section {
		case "":
			v, _ := d.stringValue(e)
			switch e.Key {
			case "bind":
				cfg.Bind = v
			case "player-info-forwarding-mode":
				cfg.ForwardingMode = strings.ToLower(v)
			case "forwarding-secret-file":
				cfg.ForwardingSecretFile = v
			case "forwarding-secret":
				cfg.ForwardingSecret = v
			}
		case "servers":
			if e.Key == "try" {
				items, _ := d.arrayItems(e)
				for _, it := range items {
					cfg.Try = append(cfg.Try, it.Value)
				}
				continue
			}
			if v, ok := d.stringValue(e); ok {
				cfg.Servers = append(cfg.Servers, VelocityServer{Name: e.Key, Address: v})
			}
		case "forced-hosts":
			items, _ := d.arrayItems(e)
			for _, it := range items {
				cfg.ForcedHosts[e.Key] = append(cfg.ForcedHosts[e.Key], it.Value)
			}
		}
	}
	return cfg
}

// Server returns the address of a [servers] entry.
func (c *VelocityConfig) Server(name string) (string, bool) {
	for _, s := range c.Servers {
		if s.Name == name {
			return s.Address, true
		}
	}
	return "", false
}

// VelocitySetServer adds or updates `name = "address"` in [servers]. New entries go after the last server entry.
func VelocitySetServer(data []byte, name, address string) ([]byte, bool) {
	d := parseTomlDoc(data)
	entries := d.sectionEntries("servers")
	quoted := false
	lastServer := -1
	for _, e := range entries {
		if e.Key == "try" {
			continue
		}
		if _, ok := d.stringValue(e); !ok {
			continue
		}
		if lastServer < 0 {
			quoted = e.Quoted
		}
		lastServer = e.EndLine
		if e.Key == name {
			if v, _ := d.stringValue(e); v == address {
				return data, false
			}
			b := lineBody(d.lines[e.Line])
			d.lines[e.Line] = b[:e.ValueStart] + quoteToml(address) + b[e.ValueEnd:] + d.ending(e.Line)
			return d.bytes(), true
		}
	}
	line := tomlKey(name, quoted) + " = " + quoteToml(address)
	switch {
	case lastServer >= 0:
		d.insert(lastServer+1, line)
	default:
		h, ok := d.header("servers")
		if !ok {
			d.appendSection("servers", line)
			return d.bytes(), true
		}
		d.insert(d.afterHeaderComments(h), line)
	}
	return d.bytes(), true
}

// VelocityRemoveServer removes a [servers] entry.
func VelocityRemoveServer(data []byte, name string) ([]byte, bool) {
	d := parseTomlDoc(data)
	for _, e := range d.sectionEntries("servers") {
		if e.Key == name && e.Key != "try" {
			d.remove(e.Line, e.EndLine)
			return d.bytes(), true
		}
	}
	return data, false
}

// VelocityAddTry appends name to the try list (creating the list after the last server entry if needed).
func VelocityAddTry(data []byte, name string) ([]byte, bool) {
	d := parseTomlDoc(data)
	e, ok := d.find("servers", "try")
	if !ok {
		if _, has := d.header("servers"); !has {
			d.appendSection("servers", "try = [", "  "+quoteToml(name), "]")
			return d.bytes(), true
		}
		at := -1
		for _, se := range d.sectionEntries("servers") {
			at = se.EndLine
		}
		if at < 0 {
			h, _ := d.header("servers")
			at = d.afterHeaderComments(h) - 1
		}
		d.insert(at+1, "try = [", "  "+quoteToml(name), "]")
		return d.bytes(), true
	}
	items, ok := d.arrayItems(e)
	if !ok {
		return data, false
	}
	want := make([]string, 0, len(items)+1)
	for _, it := range items {
		if it.Value == name {
			return data, false
		}
		want = append(want, it.Value)
	}
	d.setArray(e, items, append(want, name))
	return d.bytes(), true
}

// VelocityRemoveTry removes name from the try list.
func VelocityRemoveTry(data []byte, name string) ([]byte, bool) {
	d := parseTomlDoc(data)
	e, ok := d.find("servers", "try")
	if !ok {
		return data, false
	}
	items, ok := d.arrayItems(e)
	if !ok {
		return data, false
	}
	var want []string
	found := false
	for _, it := range items {
		if it.Value == name {
			found = true
			continue
		}
		want = append(want, it.Value)
	}
	if !found {
		return data, false
	}
	d.setArray(e, items, want)
	return d.bytes(), true
}

// VelocityAddForcedHost adds name to the server list of a forced host (creating the entry if needed).
func VelocityAddForcedHost(data []byte, host, name string) ([]byte, bool) {
	d := parseTomlDoc(data)
	entries := d.sectionEntries("forced-hosts")
	for _, e := range entries {
		if e.Key != host {
			continue
		}
		items, ok := d.arrayItems(e)
		if !ok {
			return data, false
		}
		want := make([]string, 0, len(items)+1)
		for _, it := range items {
			if it.Value == name {
				return data, false
			}
			want = append(want, it.Value)
		}
		d.setArray(e, items, append(want, name))
		return d.bytes(), true
	}
	lines := []string{quoteToml(host) + " = [", "  " + quoteToml(name), "]"}
	if len(entries) > 0 {
		d.insert(entries[len(entries)-1].EndLine+1, lines...)
		return d.bytes(), true
	}
	h, ok := d.header("forced-hosts")
	if !ok {
		d.appendSection("forced-hosts", lines...)
		return d.bytes(), true
	}
	d.insert(d.afterHeaderComments(h), lines...)
	return d.bytes(), true
}

// VelocityRemoveFromForcedHosts removes name from every forced host; hosts left without servers are removed.
// It returns the hosts it changed.
func VelocityRemoveFromForcedHosts(data []byte, name string) ([]byte, []string) {
	d := parseTomlDoc(data)
	var hosts []string
	for {
		changed := false
		for _, e := range d.sectionEntries("forced-hosts") {
			items, ok := d.arrayItems(e)
			if !ok {
				continue
			}
			var want []string
			found := false
			for _, it := range items {
				if it.Value == name {
					found = true
					continue
				}
				want = append(want, it.Value)
			}
			if !found {
				continue
			}
			hosts = append(hosts, e.Key)
			if len(want) == 0 {
				d.remove(e.Line, e.EndLine)
			} else {
				d.setArray(e, items, want)
			}
			changed = true
			break // positions changed: scan again
		}
		if !changed {
			break
		}
	}
	if len(hosts) == 0 {
		return data, nil
	}
	return d.bytes(), hosts
}

// VelocityRegister writes a backend into velocity.toml: the server entry, optionally the try list and forced
// hosts. It returns the new content and a readable list of what changed.
func VelocityRegister(data []byte, name, address string, try bool, forcedHosts []string) ([]byte, []string) {
	var notes []string
	out, changed := VelocitySetServer(data, name, address)
	if changed {
		notes = append(notes, fmt.Sprintf("[servers] %s = %q", name, address))
	}
	if try {
		if o, ch := VelocityAddTry(out, name); ch {
			out = o
			notes = append(notes, fmt.Sprintf("try += %q", name))
		}
	}
	for _, h := range forcedHosts {
		if o, ch := VelocityAddForcedHost(out, h, name); ch {
			out = o
			notes = append(notes, fmt.Sprintf("[forced-hosts] %q += %q", h, name))
		}
	}
	return out, notes
}

// VelocityUnregister removes a backend from velocity.toml: entry, try list and forced hosts.
func VelocityUnregister(data []byte, name string) ([]byte, []string) {
	var notes []string
	out, changed := VelocityRemoveServer(data, name)
	if changed {
		notes = append(notes, fmt.Sprintf("[servers] %s removed", name))
	}
	if o, ch := VelocityRemoveTry(out, name); ch {
		out = o
		notes = append(notes, fmt.Sprintf("try -= %q", name))
	}
	if o, hosts := VelocityRemoveFromForcedHosts(out, name); len(hosts) > 0 {
		out = o
		for _, h := range hosts {
			notes = append(notes, fmt.Sprintf("[forced-hosts] %q -= %q", h, name))
		}
	}
	return out, notes
}
