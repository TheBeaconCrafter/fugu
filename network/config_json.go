package network

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

// jsonEngine edits JSON files: it keeps key order and number literals and re-encodes with the file's own
// indentation (compact files stay compact).
type jsonEngine struct{}

// orderedMap is a JSON object that remembers its key order.
type orderedMap struct {
	keys []string
	vals map[string]any
}

func decodeOrderedJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := decodeOrderedValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("unexpected content after the JSON value")
	}
	return v, nil
}

func decodeOrderedValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			m := &orderedMap{vals: map[string]any{}}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k, _ := kt.(string)
				v, err := decodeOrderedValue(dec)
				if err != nil {
					return nil, err
				}
				if _, dup := m.vals[k]; !dup {
					m.keys = append(m.keys, k)
				}
				m.vals[k] = v
			}
			_, err := dec.Token()
			return m, err
		case '[':
			list := []any{}
			for dec.More() {
				v, err := decodeOrderedValue(dec)
				if err != nil {
					return nil, err
				}
				list = append(list, v)
			}
			_, err := dec.Token()
			return list, err
		}
		return nil, fmt.Errorf("unexpected %v", t)
	}
	return tok, nil
}

func (jsonEngine) decode(data []byte) (any, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{}, nil
	}
	v, err := decodeOrderedJSON(data)
	if err != nil {
		return nil, Invalid("invalid JSON: %s", jsonErrorLine(data, err))
	}
	return normalizeValue(v), nil
}

func jsonErrorLine(data []byte, err error) string {
	if se, ok := err.(*json.SyntaxError); ok {
		line := 1 + bytes.Count(data[:min(int(se.Offset), len(data))], []byte("\n"))
		return fmt.Sprintf("line %d: %s", line, se.Error())
	}
	return err.Error()
}

// jsonLayout is the indentation of a JSON file ("" for compact files) and whether it ends with a newline.
type jsonLayout struct {
	indent  string
	eol     string
	trailer bool
}

func detectJSONLayout(data []byte) jsonLayout {
	l := jsonLayout{eol: eolOf(data), trailer: bytes.HasSuffix(bytes.TrimRight(data, " \t"), []byte("\n"))}
	lines := splitLines(bytes.TrimSpace(data))
	if len(lines) < 2 {
		return l
	}
	for _, line := range lines[1:] {
		t := strings.TrimRight(line, "\r\n")
		ws := t[:len(t)-len(strings.TrimLeft(t, " \t"))]
		if ws != "" {
			l.indent = ws
			return l
		}
	}
	l.indent = "  "
	return l
}

func (jsonEngine) edit(data []byte, f func(root any) (any, error)) ([]byte, error) {
	var root any = &orderedMap{vals: map[string]any{}}
	if len(bytes.TrimSpace(data)) > 0 {
		var err error
		if root, err = decodeOrderedJSON(data); err != nil {
			return nil, err
		}
	}
	layout := detectJSONLayout(data)
	if len(bytes.TrimSpace(data)) == 0 {
		layout = jsonLayout{indent: "  ", eol: "\n", trailer: true}
	}
	root, err := f(root)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	encodeJSONValue(&b, root, layout, 0)
	if layout.trailer {
		b.WriteString(layout.eol)
	}
	return []byte(b.String()), nil
}

func encodeJSONValue(b *strings.Builder, v any, l jsonLayout, depth int) {
	nl := func(d int) {
		if l.indent == "" {
			return
		}
		b.WriteString(l.eol)
		b.WriteString(strings.Repeat(l.indent, d))
	}
	sep := ":"
	if l.indent != "" {
		sep = ": "
	}
	switch t := v.(type) {
	case *orderedMap:
		if len(t.keys) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteByte('{')
		for i, k := range t.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			nl(depth + 1)
			b.WriteString(jsonString(k))
			b.WriteString(sep)
			encodeJSONValue(b, t.vals[k], l, depth+1)
		}
		nl(depth)
		b.WriteByte('}')
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		encodeJSONValue(b, &orderedMap{keys: keys, vals: t}, l, depth)
	case []any:
		if len(t) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteByte('[')
		for i, x := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			nl(depth + 1)
			encodeJSONValue(b, x, l, depth+1)
		}
		nl(depth)
		b.WriteByte(']')
	case json.Number:
		b.WriteString(t.String())
	case string:
		b.WriteString(jsonString(t))
	case float64:
		s := scalarText(t)
		if !strings.ContainsAny(s, ".eE") {
			s += ".0"
		}
		b.WriteString(s)
	default:
		data, _ := json.Marshal(t)
		b.Write(data)
	}
}

func jsonString(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimRight(buf.String(), "\n")
}

// jsonNav walks to the container holding the last segment of p, creating maps on the way when create is set.
func jsonSetIn(node any, p keyPath, f func(parent any, last pathSeg) (any, error)) (any, error) {
	if len(p) == 1 {
		return f(node, p[0])
	}
	s := p[0]
	if s.IsIndex {
		list, ok := node.([]any)
		if !ok || s.Index >= len(list) {
			return nil, fmt.Errorf("list index %d out of range", s.Index)
		}
		child, err := jsonSetIn(list[s.Index], p[1:], f)
		if err != nil {
			return nil, err
		}
		list[s.Index] = child
		return list, nil
	}
	m, ok := node.(*orderedMap)
	if !ok {
		if node != nil {
			return nil, fmt.Errorf("%q is inside a value that is not an object", s.Key)
		}
		m = &orderedMap{vals: map[string]any{}}
	}
	child, exists := m.vals[s.Key]
	if !exists {
		child = &orderedMap{vals: map[string]any{}}
	}
	nc, err := jsonSetIn(child, p[1:], f)
	if err != nil {
		return nil, err
	}
	if !exists {
		m.keys = append(m.keys, s.Key)
	}
	m.vals[s.Key] = nc
	return m, nil
}

func (e jsonEngine) set(data []byte, _ any, p keyPath, v any) ([]byte, error) {
	return e.edit(data, func(root any) (any, error) {
		return jsonSetIn(root, p, func(parent any, last pathSeg) (any, error) {
			if last.IsIndex {
				list, ok := parent.([]any)
				if !ok || last.Index >= len(list) {
					return nil, fmt.Errorf("list index %d out of range", last.Index)
				}
				list[last.Index] = v
				return list, nil
			}
			m, ok := parent.(*orderedMap)
			if !ok {
				if parent != nil {
					return nil, fmt.Errorf("%q is inside a value that is not an object", last.Key)
				}
				m = &orderedMap{vals: map[string]any{}}
			}
			if _, ok := m.vals[last.Key]; !ok {
				m.keys = append(m.keys, last.Key)
			}
			m.vals[last.Key] = v
			return m, nil
		})
	})
}

func (e jsonEngine) unset(data []byte, _ any, p keyPath) ([]byte, error) {
	return e.edit(data, func(root any) (any, error) {
		return jsonSetIn(root, p, func(parent any, last pathSeg) (any, error) {
			if last.IsIndex {
				list, ok := parent.([]any)
				if !ok || last.Index >= len(list) {
					return nil, fmt.Errorf("list index %d out of range", last.Index)
				}
				return append(list[:last.Index], list[last.Index+1:]...), nil
			}
			m, ok := parent.(*orderedMap)
			if !ok {
				return nil, fmt.Errorf("%q is inside a value that is not an object", last.Key)
			}
			delete(m.vals, last.Key)
			for i, k := range m.keys {
				if k == last.Key {
					m.keys = append(m.keys[:i], m.keys[i+1:]...)
					break
				}
			}
			return m, nil
		})
	})
}

func (e jsonEngine) listEdit(data []byte, p keyPath, f func([]any) ([]any, error)) ([]byte, error) {
	return e.edit(data, func(root any) (any, error) {
		return jsonSetIn(root, p, func(parent any, last pathSeg) (any, error) {
			if last.IsIndex {
				list, ok := parent.([]any)
				if !ok || last.Index >= len(list) {
					return nil, fmt.Errorf("list index %d out of range", last.Index)
				}
				inner, ok := list[last.Index].([]any)
				if !ok {
					return nil, fmt.Errorf("not a list")
				}
				n, err := f(inner)
				if err != nil {
					return nil, err
				}
				list[last.Index] = n
				return list, nil
			}
			m, ok := parent.(*orderedMap)
			if !ok {
				return nil, fmt.Errorf("not an object")
			}
			inner, ok := m.vals[last.Key].([]any)
			if !ok {
				return nil, fmt.Errorf("%q is not a list", last.Key)
			}
			n, err := f(inner)
			if err != nil {
				return nil, err
			}
			m.vals[last.Key] = n
			return m, nil
		})
	})
}

func (e jsonEngine) appendItem(data []byte, _ any, p keyPath, v any) ([]byte, error) {
	return e.listEdit(data, p, func(l []any) ([]any, error) { return append(l, v), nil })
}

func (e jsonEngine) removeAt(data []byte, _ any, p keyPath, idx int) ([]byte, error) {
	return e.listEdit(data, p, func(l []any) ([]any, error) {
		if idx >= len(l) {
			return nil, fmt.Errorf("list index %d out of range", idx)
		}
		return append(l[:idx], l[idx+1:]...), nil
	})
}
