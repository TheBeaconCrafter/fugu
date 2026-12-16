package network

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// yamlEngine edits YAML files in their text: it finds keys with yaml.v3 node positions and rewrites only the
// lines of the value a patch changes. Cases the text editor does not handle (flow mappings, keys after "- ",
// aliases) fall back to editing the yaml.v3 node tree and encoding the whole document, which keeps comments
// but may change indentation; the result is verified either way.
type yamlEngine struct{}

var errYAMLFallback = errors.New("yaml: edit needs the node fallback")

func (yamlEngine) decode(data []byte) (any, error) {
	var v any
	if err := yaml.Unmarshal(data, &v); err != nil {
		return nil, Invalid("invalid YAML: %s", strings.TrimPrefix(err.Error(), "yaml: "))
	}
	if v == nil {
		return map[string]any{}, nil
	}
	return normalizeValue(v), nil
}

type yamlDoc struct {
	lines []string
	eol   string
	doc   yaml.Node
	root  *yaml.Node // nil for an empty document
	step  int        // indentation step
	// seqIndented is false when block lists start at the column of their key ("key:\n- a").
	seqIndented bool
}

func parseYAMLDoc(data []byte) (*yamlDoc, error) {
	d := &yamlDoc{lines: splitLines(data), eol: eolOf(data), step: 2, seqIndented: true}
	if err := yaml.Unmarshal(data, &d.doc); err != nil {
		return nil, Invalid("invalid YAML: %s", strings.TrimPrefix(err.Error(), "yaml: "))
	}
	if d.doc.Kind == yaml.DocumentNode && len(d.doc.Content) > 0 {
		d.root = d.doc.Content[0]
	}
	if d.root != nil {
		stepFound, seqFound := false, false
		var walk func(n *yaml.Node)
		walk = func(n *yaml.Node) {
			if n.Kind == yaml.MappingNode && n.Style&yaml.FlowStyle == 0 {
				for i := 0; i+1 < len(n.Content); i += 2 {
					k, v := n.Content[i], n.Content[i+1]
					if !stepFound && v.Kind == yaml.MappingNode && v.Style&yaml.FlowStyle == 0 && len(v.Content) > 0 && v.Line > k.Line {
						if s := v.Content[0].Column - k.Column; s > 0 {
							d.step, stepFound = s, true
						}
					}
					if !seqFound && v.Kind == yaml.SequenceNode && v.Style&yaml.FlowStyle == 0 && len(v.Content) > 0 && v.Line > k.Line {
						d.seqIndented, seqFound = v.Column > k.Column, true
					}
				}
			}
			for _, c := range n.Content {
				walk(c)
			}
		}
		walk(d.root)
	}
	return d, nil
}

func (d *yamlDoc) bytes() []byte { return joinLines(d.lines) }

func isNullEmpty(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Tag == "!!null" && (n.Value == "" || n.Value == "~" || n.Value == "null")
}

// yloc is a found value: its key (nil for list items), the value and the container.
type yloc struct {
	key, val, parent *yaml.Node
}

// find walks p and returns the locations it found, in order (shorter than p when a segment is missing).
func (d *yamlDoc) find(p keyPath) ([]yloc, error) {
	var out []yloc
	cur := d.root
	for _, s := range p {
		if cur == nil {
			return out, nil
		}
		if cur.Kind == yaml.AliasNode {
			return nil, errYAMLFallback
		}
		if s.IsIndex {
			if cur.Kind != yaml.SequenceNode || s.Index >= len(cur.Content) {
				return out, nil
			}
			out = append(out, yloc{val: cur.Content[s.Index], parent: cur})
			cur = cur.Content[s.Index]
			continue
		}
		if cur.Kind != yaml.MappingNode {
			return out, nil
		}
		var found *yloc
		for i := 0; i+1 < len(cur.Content); i += 2 {
			k := cur.Content[i]
			if k.Kind == yaml.ScalarNode && k.Value == s.Key {
				found = &yloc{key: k, val: cur.Content[i+1], parent: cur}
			}
		}
		if found == nil {
			return out, nil
		}
		out = append(out, *found)
		cur = found.val
	}
	if cur != nil && cur.Kind == yaml.AliasNode {
		return nil, errYAMLFallback
	}
	return out, nil
}

// byteCol converts a 1-based character column into a byte offset of line.
func byteCol(line string, col int) int {
	b := 0
	for i := 1; i < col && b < len(line); i++ {
		_, size := utf8.DecodeRuneInString(line[b:])
		b += size
	}
	return b
}

func runeCol(line string, b int) int {
	return utf8.RuneCountInString(line[:b])
}

func stripEOL(s string) string {
	return strings.TrimRight(s, "\r\n")
}

// entryEnd returns the last line (0-based) of the entry that starts at line start with its key (or dash) at
// character column col: following lines that are more indented, or list items at the same column when
// seqSame. Trailing blank and comment lines are not included.
func (d *yamlDoc) entryEnd(start, col int, seqSame bool) int {
	last := start
	for j := start + 1; j < len(d.lines); j++ {
		t := stripEOL(d.lines[j])
		tt := strings.TrimLeft(t, " \t")
		if tt == "" || strings.HasPrefix(tt, "#") {
			continue
		}
		ind := len(t) - len(tt)
		if ind > col || seqSame && ind == col && (tt == "-" || strings.HasPrefix(tt, "- ")) {
			last = j
			continue
		}
		break
	}
	return last
}

// keyColon finds the colon after a block mapping key and returns its byte offset (-1 when not found).
func keyColon(line string, key *yaml.Node) int {
	b := byteCol(line, key.Column)
	if b >= len(line) {
		return -1
	}
	switch {
	case key.Style&yaml.DoubleQuotedStyle != 0, key.Style&yaml.SingleQuotedStyle != 0:
		e := quotedEnd(line, b)
		if e < 0 {
			return -1
		}
		b = e
	default:
		for b < len(line) {
			if line[b] == ':' && (b+1 == len(line) || line[b+1] == ' ' || line[b+1] == '\t' || line[b+1] == '\r' || line[b+1] == '\n') {
				return b
			}
			b++
		}
		return -1
	}
	for b < len(line) && (line[b] == ' ' || line[b] == '\t') {
		b++
	}
	if b < len(line) && line[b] == ':' {
		return b
	}
	return -1
}

// quotedEnd returns the byte offset just after the quoted scalar starting at b, or -1 when it does not end on
// this line.
func quotedEnd(line string, b int) int {
	q := line[b]
	for i := b + 1; i < len(line); i++ {
		switch {
		case q == '"' && line[i] == '\\':
			i++
		case line[i] == q:
			if q == '\'' && i+1 < len(line) && line[i+1] == '\'' {
				i++
				continue
			}
			return i + 1
		}
	}
	return -1
}

// scalarEnd returns the byte offset after a single-line scalar token starting at b (-1 if it is not one).
func scalarEnd(line string, b int, n *yaml.Node) int {
	if n.Kind != yaml.ScalarNode || n.Anchor != "" || b >= len(line) {
		return -1
	}
	switch line[b] {
	case '"', '\'':
		return quotedEnd(line, b)
	case '|', '>', '&', '*', '!', '[', '{':
		return -1
	}
	t := stripEOL(line)
	end := len(t)
	for i := b; i < len(t); i++ {
		if t[i] == '#' && i > b && (t[i-1] == ' ' || t[i-1] == '\t') {
			end = i
			break
		}
	}
	return len(strings.TrimRight(t[:end], " \t"))
}

// keepComment turns the rest of a line after a value into the text kept after the new value: the comment
// with its spacing, or nothing.
func keepComment(rest string) string {
	rest = stripEOL(rest)
	if strings.HasPrefix(strings.TrimLeft(rest, " \t"), "#") {
		if !strings.HasPrefix(rest, " ") && !strings.HasPrefix(rest, "\t") {
			return " " + rest
		}
		return rest
	}
	return ""
}

func yamlDouble(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\x%02x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// yamlScalar renders a scalar, keeping the quoting style of the value it replaces where it can.
func yamlScalar(v any, style yaml.Style, flow bool) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case string:
		if strings.ContainsAny(t, "\n\r\t") || style&yaml.DoubleQuotedStyle != 0 {
			return yamlDouble(t)
		}
		if style&yaml.SingleQuotedStyle != 0 {
			return "'" + strings.ReplaceAll(t, "'", "''") + "'"
		}
		if flow && (t == "" || strings.ContainsAny(t, ",[]{}#&*!|>'\"%@`:")) {
			return yamlDouble(t)
		}
		out, err := yaml.Marshal(&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: t})
		s := strings.TrimRight(string(out), "\n")
		if err != nil || strings.Contains(s, "\n") {
			return yamlDouble(t)
		}
		return s
	case float64:
		switch {
		case math.IsInf(t, 1):
			return ".inf"
		case math.IsInf(t, -1):
			return "-.inf"
		case math.IsNaN(t):
			return ".nan"
		}
		s := strconv.FormatFloat(t, 'g', -1, 64)
		if !strings.ContainsAny(s, ".eE") {
			s += ".0"
		}
		return s
	case time.Time:
		return t.Format(time.RFC3339Nano)
	}
	return scalarText(v)
}

func yamlKey(k string) string {
	return yamlScalar(k, 0, false)
}

// yamlInline renders v on one line if it is a scalar, an empty collection or (in a flow context) a list of
// scalars.
func yamlInline(v any, style yaml.Style, flow bool) (string, bool) {
	switch t := v.(type) {
	case map[string]any:
		if len(t) == 0 {
			return "{}", true
		}
		return "", false
	case []any:
		if len(t) == 0 {
			return "[]", true
		}
		if !flow {
			return "", false
		}
		parts := make([]string, len(t))
		for i, x := range t {
			if !isScalar(x) {
				return "", false
			}
			parts[i] = yamlScalar(x, 0, true)
		}
		return "[" + strings.Join(parts, ", ") + "]", true
	}
	return yamlScalar(v, style, false), true
}

// renderBlock renders a collection as block YAML lines indented by indent spaces (with line endings).
func (d *yamlDoc) renderBlock(v any, indent int) ([]string, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(d.step)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	_ = enc.Close()
	pad := strings.Repeat(" ", indent)
	var out []string
	for _, l := range strings.Split(strings.TrimRight(buf.String(), "\n"), "\n") {
		out = append(out, pad+l+d.eol)
	}
	return out, nil
}

// replace replaces lines from..to (inclusive) with repl, keeping the file's last-line ending state.
func (d *yamlDoc) replace(from, to int, repl []string) {
	if to == len(d.lines)-1 && !strings.HasSuffix(d.lines[to], "\n") && len(repl) > 0 {
		repl[len(repl)-1] = stripEOL(repl[len(repl)-1])
	}
	d.lines = insertLines(deleteLines(d.lines, from, to), from, repl)
}

func (d *yamlDoc) insertAfter(at int, add []string) {
	if at >= 0 && at < len(d.lines) && !strings.HasSuffix(d.lines[at], "\n") {
		d.lines[at] += d.eol
	}
	d.lines = insertLines(d.lines, at+1, add)
}

func (d *yamlDoc) seqIndentFor(keyCol int) int {
	if d.seqIndented {
		return keyCol + d.step
	}
	return keyCol
}

// replaceMapValue writes v as the value of a block mapping entry.
func (d *yamlDoc) replaceMapValue(loc yloc, v any) error {
	key, val := loc.key, loc.val
	kl := key.Line - 1
	line := d.lines[kl]
	colon := keyColon(line, key)
	if colon < 0 {
		return errYAMLFallback
	}
	keyCol := key.Column - 1
	seqSame := val.Kind == yaml.SequenceNode && val.Style&yaml.FlowStyle == 0 && val.Column-1 == keyCol
	end := d.entryEnd(kl, keyCol, seqSame)
	keep := ""
	switch {
	case isNullEmpty(val) && (val.Line-1 != kl || strings.TrimSpace(stripEOL(line[colon+1:])) == "" || strings.HasPrefix(strings.TrimSpace(line[colon+1:]), "#")):
		keep = keepComment(line[colon+1:])
	case val.Line-1 == kl:
		vb := byteCol(line, val.Column)
		if e := scalarEnd(line, vb, val); e >= 0 && end == kl {
			keep = keepComment(line[e:])
		}
	default:
		keep = keepComment(line[colon+1:])
	}
	prefix := line[:colon+1]
	flow := val.Style&yaml.FlowStyle != 0 && (val.Kind == yaml.SequenceNode || val.Kind == yaml.MappingNode)
	if inline, ok := yamlInline(v, val.Style, flow); ok {
		d.replace(kl, end, []string{prefix + " " + inline + keep + d.eol})
		return nil
	}
	indent := keyCol + d.step
	if _, isList := v.([]any); isList {
		indent = d.seqIndentFor(keyCol)
		if val.Kind == yaml.SequenceNode && val.Style&yaml.FlowStyle == 0 && val.Line-1 > kl {
			indent = val.Column - 1
		}
	} else if val.Kind == yaml.MappingNode && val.Style&yaml.FlowStyle == 0 && val.Line-1 > kl && len(val.Content) > 0 {
		indent = val.Content[0].Column - 1
	}
	block, err := d.renderBlock(v, indent)
	if err != nil {
		return err
	}
	d.replace(kl, end, append([]string{prefix + keep + d.eol}, block...))
	return nil
}

// itemDash finds the dash of a block list item and returns its byte offset and character column.
func itemDash(line string, val *yaml.Node) (int, int, bool) {
	vb := byteCol(line, val.Column)
	before := strings.TrimRight(line[:vb], " \t")
	if !strings.HasSuffix(before, "-") {
		return 0, 0, false
	}
	b := len(before) - 1
	return b, runeCol(line, b), true
}

// itemLines renders a list item at a dash column, joined onto prefix (everything up to and including "-").
func (d *yamlDoc) itemLines(prefix string, dashCol int, v any, keep string) ([]string, error) {
	if inline, ok := yamlInline(v, 0, false); ok {
		return []string{prefix + " " + inline + keep + d.eol}, nil
	}
	block, err := d.renderBlock(v, dashCol+2)
	if err != nil {
		return nil, err
	}
	block[0] = prefix + " " + block[0][dashCol+2:]
	return block, nil
}

func (d *yamlDoc) replaceSeqItem(loc yloc, v any) error {
	val := loc.val
	if isNullEmpty(val) || loc.parent.Style&yaml.FlowStyle != 0 {
		return errYAMLFallback
	}
	vl := val.Line - 1
	line := d.lines[vl]
	dashB, dashCol, ok := itemDash(line, val)
	if !ok {
		return errYAMLFallback
	}
	end := d.entryEnd(vl, dashCol, false)
	keep := ""
	style := yaml.Style(0)
	if e := scalarEnd(line, byteCol(line, val.Column), val); e >= 0 && end == vl {
		keep = keepComment(line[e:])
		style = val.Style
	}
	if inline, ok := yamlInline(v, style, false); ok {
		d.replace(vl, end, []string{line[:dashB+1] + " " + inline + keep + d.eol})
		return nil
	}
	repl, err := d.itemLines(line[:dashB+1], dashCol, v, "")
	if err != nil {
		return err
	}
	d.replace(vl, end, repl)
	return nil
}

func (d *yamlDoc) replaceValue(loc yloc, v any) error {
	if loc.parent.Style&yaml.FlowStyle != 0 {
		return errYAMLFallback
	}
	if loc.key != nil {
		return d.replaceMapValue(loc, v)
	}
	return d.replaceSeqItem(loc, v)
}

func nestValue(rest keyPath, v any) (any, error) {
	for i := len(rest) - 1; i >= 0; i-- {
		if rest[i].IsIndex {
			return nil, fmt.Errorf("list index %d out of range", rest[i].Index)
		}
		v = map[string]any{rest[i].Key: v}
	}
	return v, nil
}

// entryLines renders "key: value" at an indent.
func (d *yamlDoc) entryLines(indent int, key string, v any) ([]string, error) {
	pad := strings.Repeat(" ", indent)
	if inline, ok := yamlInline(v, 0, false); ok {
		return []string{pad + yamlKey(key) + ": " + inline + d.eol}, nil
	}
	childIndent := indent + d.step
	if _, isList := v.([]any); isList {
		childIndent = d.seqIndentFor(indent)
	}
	block, err := d.renderBlock(v, childIndent)
	if err != nil {
		return nil, err
	}
	return append([]string{pad + yamlKey(key) + ":" + d.eol}, block...), nil
}

func (d *yamlDoc) set(p keyPath, v any) error {
	locs, err := d.find(p)
	if err != nil {
		return err
	}
	if len(locs) == len(p) {
		return d.replaceValue(locs[len(locs)-1], v)
	}
	n := len(locs)
	container := d.root
	if n > 0 {
		container = locs[n-1].val
	}
	nv, err := nestValue(p[n+1:], v)
	if err != nil {
		return err
	}
	if p[n].IsIndex {
		return fmt.Errorf("list index %d out of range", p[n].Index)
	}
	key := p[n].Key
	switch {
	case container == nil || n == 0 && isNullEmpty(container):
		// empty document: add the key at the end
		lines, err := d.entryLines(0, key, nv)
		if err != nil {
			return err
		}
		d.lines = ensureTrailingEOL(d.lines, d.eol)
		d.lines = append(d.lines, lines...)
		return nil
	case isNullEmpty(container) || container.Kind == yaml.MappingNode && len(container.Content) == 0:
		return d.replaceValue(locs[n-1], map[string]any{key: nv})
	case container.Kind == yaml.MappingNode && container.Style&yaml.FlowStyle == 0:
		lastKey := container.Content[len(container.Content)-2]
		lastVal := container.Content[len(container.Content)-1]
		keyCol := lastKey.Column - 1
		seqSame := lastVal.Kind == yaml.SequenceNode && lastVal.Style&yaml.FlowStyle == 0 && lastVal.Column-1 == keyCol
		end := d.entryEnd(lastKey.Line-1, keyCol, seqSame)
		lines, err := d.entryLines(container.Content[0].Column-1, key, nv)
		if err != nil {
			return err
		}
		d.insertAfter(end, lines)
		return nil
	case container.Kind == yaml.MappingNode:
		return errYAMLFallback
	}
	return fmt.Errorf("%s is not a map", p[:n])
}

func (d *yamlDoc) unset(p keyPath) error {
	locs, err := d.find(p)
	if err != nil {
		return err
	}
	if len(locs) != len(p) {
		return nil
	}
	loc := locs[len(locs)-1]
	if loc.parent.Style&yaml.FlowStyle != 0 {
		return errYAMLFallback
	}
	only := loc.key != nil && len(loc.parent.Content) == 2 || loc.key == nil && len(loc.parent.Content) == 1
	if only && loc.parent != d.root {
		if loc.key != nil {
			return d.replaceValue(locs[len(locs)-2], map[string]any{})
		}
		return d.replaceValue(locs[len(locs)-2], []any{})
	}
	if loc.key != nil {
		kl := loc.key.Line - 1
		line := d.lines[kl]
		if strings.TrimLeft(line[:byteCol(line, loc.key.Column)], " ") != "" {
			return errYAMLFallback
		}
		keyCol := loc.key.Column - 1
		seqSame := loc.val.Kind == yaml.SequenceNode && loc.val.Style&yaml.FlowStyle == 0 && loc.val.Column-1 == keyCol
		d.lines = deleteLines(d.lines, kl, d.entryEnd(kl, keyCol, seqSame))
		return nil
	}
	vl := loc.val.Line - 1
	line := d.lines[vl]
	dashB, dashCol, ok := itemDash(line, loc.val)
	if !ok || strings.TrimLeft(line[:dashB], " ") != "" || isNullEmpty(loc.val) {
		return errYAMLFallback
	}
	d.lines = deleteLines(d.lines, vl, d.entryEnd(vl, dashCol, false))
	return nil
}

func (d *yamlDoc) appendItem(p keyPath, tree any, v any) error {
	locs, err := d.find(p)
	if err != nil {
		return err
	}
	if len(locs) != len(p) {
		return fmt.Errorf("%s does not exist", p)
	}
	list := locs[len(locs)-1].val
	if list.Kind != yaml.SequenceNode {
		return fmt.Errorf("%s is not a list", p)
	}
	if list.Style&yaml.FlowStyle != 0 || len(list.Content) == 0 {
		cur, _ := getPath(tree, p)
		items, _ := cur.([]any)
		return d.replaceValue(locs[len(locs)-1], append(append([]any{}, items...), v))
	}
	last := list.Content[len(list.Content)-1]
	ll := last.Line - 1
	_, dashCol, ok := itemDash(d.lines[ll], last)
	if !ok || isNullEmpty(last) {
		return errYAMLFallback
	}
	end := d.entryEnd(ll, dashCol, false)
	lines, err := d.itemLines(strings.Repeat(" ", dashCol)+"-", dashCol, v, "")
	if err != nil {
		return err
	}
	d.insertAfter(end, lines)
	return nil
}

func (d *yamlDoc) removeAt(p keyPath, tree any, idx int) error {
	locs, err := d.find(p)
	if err != nil {
		return err
	}
	if len(locs) != len(p) {
		return fmt.Errorf("%s does not exist", p)
	}
	list := locs[len(locs)-1].val
	if list.Style&yaml.FlowStyle != 0 {
		cur, _ := getPath(tree, p)
		items, _ := cur.([]any)
		next := append(append([]any{}, items[:idx]...), items[idx+1:]...)
		return d.replaceValue(locs[len(locs)-1], next)
	}
	return d.unset(p.child(pathSeg{Index: idx, IsIndex: true}))
}

func (yamlEngine) run(data []byte, tree any, op primOp) ([]byte, error) {
	d, err := parseYAMLDoc(data)
	if err != nil {
		return nil, err
	}
	switch op.kind {
	case opSet:
		err = d.set(op.path, op.value)
	case opUnset:
		err = d.unset(op.path)
	case opAppend:
		err = d.appendItem(op.path, tree, op.value)
	case opRemoveAt:
		err = d.removeAt(op.path, tree, op.index)
	}
	if err == nil {
		out := d.bytes()
		// the text edit must produce exactly the expected values, else use the node fallback
		if expected, gerr := applyGeneric(tree, op); gerr == nil {
			if got, derr := (yamlEngine{}).decode(out); derr == nil && deepEqualTree(got, expected) {
				return out, nil
			}
		}
		err = errYAMLFallback
	}
	if !errors.Is(err, errYAMLFallback) {
		return nil, err
	}
	return yamlNodeFallback(data, tree, op)
}

func (e yamlEngine) set(data []byte, tree any, p keyPath, v any) ([]byte, error) {
	return e.run(data, tree, primOp{kind: opSet, path: p, value: v})
}

func (e yamlEngine) unset(data []byte, tree any, p keyPath) ([]byte, error) {
	return e.run(data, tree, primOp{kind: opUnset, path: p})
}

func (e yamlEngine) appendItem(data []byte, tree any, p keyPath, v any) ([]byte, error) {
	return e.run(data, tree, primOp{kind: opAppend, path: p, value: v})
}

func (e yamlEngine) removeAt(data []byte, tree any, p keyPath, idx int) ([]byte, error) {
	return e.run(data, tree, primOp{kind: opRemoveAt, path: p, index: idx})
}

// yamlNodeFallback edits the yaml.v3 node tree and encodes the whole document.
func yamlNodeFallback(data []byte, tree any, op primOp) ([]byte, error) {
	d, err := parseYAMLDoc(data)
	if err != nil {
		return nil, err
	}
	if d.root == nil || isNullEmpty(d.root) {
		d.doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
		d.root = d.doc.Content[0]
	}
	resolveAliases(d.root, map[*yaml.Node]bool{})
	expected, err := applyGeneric(tree, op)
	if err != nil {
		return nil, err
	}
	// rebuild the container of the changed path from the expected values, keeping the other nodes
	parentPath := op.path.parent()
	if op.kind == opAppend || op.kind == opRemoveAt {
		parentPath = op.path
	}
	newVal, _ := getPath(expected, parentPath)
	if len(parentPath) == 0 {
		if err := mergeNode(d.root, newVal); err != nil {
			return nil, err
		}
	} else {
		cur := d.root
		for _, s := range parentPath {
			next := childNode(cur, s)
			if next == nil {
				next = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
				if cur.Kind != yaml.MappingNode {
					return nil, fmt.Errorf("%s is not a map", parentPath)
				}
				cur.Content = append(cur.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s.Key}, next)
			}
			cur = next
		}
		if err := mergeNode(cur, newVal); err != nil {
			return nil, err
		}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(d.step)
	if err := enc.Encode(&d.doc); err != nil {
		return nil, err
	}
	_ = enc.Close()
	out := buf.Bytes()
	if d.eol == "\r\n" {
		out = bytes.ReplaceAll(out, []byte("\n"), []byte("\r\n"))
	}
	return out, nil
}

func resolveAliases(n *yaml.Node, seen map[*yaml.Node]bool) {
	if seen[n] {
		return
	}
	seen[n] = true
	for i, c := range n.Content {
		if c.Kind == yaml.AliasNode && c.Alias != nil {
			cp := copyNode(c.Alias)
			cp.Anchor = ""
			n.Content[i] = cp
		}
		resolveAliases(n.Content[i], seen)
	}
}

func childNode(n *yaml.Node, s pathSeg) *yaml.Node {
	if s.IsIndex {
		if n.Kind == yaml.SequenceNode && s.Index < len(n.Content) {
			return n.Content[s.Index]
		}
		return nil
	}
	if n.Kind != yaml.MappingNode {
		return nil
	}
	var found *yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == s.Key {
			found = n.Content[i+1]
		}
	}
	return found
}

// mergeNode makes node n hold value v, keeping existing child nodes (and their comments) whose values match.
func mergeNode(n *yaml.Node, v any) error {
	switch t := v.(type) {
	case map[string]any:
		if n.Kind != yaml.MappingNode {
			return encodeInto(n, v)
		}
		var content []*yaml.Node
		seen := map[string]bool{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			nv, ok := t[k.Value]
			if !ok || seen[k.Value] {
				continue
			}
			seen[k.Value] = true
			if err := mergeNode(n.Content[i+1], nv); err != nil {
				return err
			}
			content = append(content, k, n.Content[i+1])
		}
		for _, k := range sortedMapKeys(t) {
			if seen[k] {
				continue
			}
			val := &yaml.Node{}
			if err := encodeInto(val, t[k]); err != nil {
				return err
			}
			content = append(content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}, val)
		}
		n.Content = content
		return nil
	case []any:
		if n.Kind != yaml.SequenceNode {
			return encodeInto(n, v)
		}
		var content []*yaml.Node
		for i, x := range t {
			if i < len(n.Content) {
				if err := mergeNode(n.Content[i], x); err != nil {
					return err
				}
				content = append(content, n.Content[i])
				continue
			}
			val := &yaml.Node{}
			if err := encodeInto(val, x); err != nil {
				return err
			}
			content = append(content, val)
		}
		n.Content = content
		return nil
	}
	var cur any
	if n.Kind == yaml.ScalarNode && n.Decode(&cur) == nil && deepEqualTree(normalizeValue(cur), v) {
		return nil
	}
	return encodeInto(n, v)
}

func encodeInto(n *yaml.Node, v any) error {
	var nn yaml.Node
	if err := nn.Encode(v); err != nil {
		return err
	}
	nn.HeadComment, nn.LineComment, nn.FootComment = n.HeadComment, n.LineComment, n.FootComment
	*n = nn
	return nil
}

func copyNode(n *yaml.Node) *yaml.Node {
	cp := *n
	cp.Content = make([]*yaml.Node, len(n.Content))
	for i, c := range n.Content {
		cp.Content[i] = copyNode(c)
	}
	return &cp
}
