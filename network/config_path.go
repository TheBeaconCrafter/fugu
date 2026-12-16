package network

import (
	"strconv"
	"strings"
)

// pathSeg is one segment of a key path: a map key or a list index.
type pathSeg struct {
	Key     string
	Index   int
	IsIndex bool
}

func (s pathSeg) String() string {
	if s.IsIndex {
		return "[" + strconv.Itoa(s.Index) + "]"
	}
	return s.Key
}

type keyPath []pathSeg

func (p keyPath) String() string {
	var b strings.Builder
	for i, s := range p {
		if s.IsIndex {
			b.WriteString(s.String())
			continue
		}
		if i > 0 {
			b.WriteByte('.')
		}
		if strings.ContainsAny(s.Key, ".[]\"") || s.Key == "" {
			b.WriteString(strconv.Quote(s.Key))
		} else {
			b.WriteString(s.Key)
		}
	}
	return b.String()
}

// parent returns the path without its last segment.
func (p keyPath) parent() keyPath {
	if len(p) == 0 {
		return p
	}
	return p[:len(p)-1]
}

func (p keyPath) child(s pathSeg) keyPath {
	out := make(keyPath, len(p), len(p)+1)
	copy(out, p)
	return append(out, s)
}

// parseKeyPath parses a dotted key path: segments are separated by dots, a literal dot is written "\." (or the
// segment is double-quoted, "a.b"), and "[n]" after a segment addresses a list item.
func parseKeyPath(s string) (keyPath, error) {
	if strings.TrimSpace(s) == "" {
		return nil, Invalid("empty key path")
	}
	var out keyPath
	i := 0
	expectKey := true
	for i < len(s) {
		c := s[i]
		switch {
		case c == '[':
			end := strings.IndexByte(s[i:], ']')
			if end < 0 {
				return nil, Invalid("key path %q: missing ]", s)
			}
			n, err := strconv.Atoi(s[i+1 : i+end])
			if err != nil || n < 0 {
				return nil, Invalid("key path %q: bad list index %q", s, s[i+1:i+end])
			}
			out = append(out, pathSeg{Index: n, IsIndex: true})
			i += end + 1
			expectKey = false
		case c == '.':
			if expectKey {
				return nil, Invalid("key path %q: empty segment", s)
			}
			i++
			expectKey = true
			if i == len(s) {
				return nil, Invalid("key path %q: ends with a dot", s)
			}
		case c == '"' && expectKey:
			var b strings.Builder
			j := i + 1
			closed := false
			for j < len(s) {
				if s[j] == '\\' && j+1 < len(s) {
					b.WriteByte(s[j+1])
					j += 2
					continue
				}
				if s[j] == '"' {
					closed = true
					break
				}
				b.WriteByte(s[j])
				j++
			}
			if !closed {
				return nil, Invalid("key path %q: missing closing quote", s)
			}
			out = append(out, pathSeg{Key: b.String()})
			i = j + 1
			expectKey = false
		default:
			if !expectKey {
				return nil, Invalid("key path %q: expected . or [ at position %d", s, i)
			}
			var b strings.Builder
			for i < len(s) && s[i] != '.' && s[i] != '[' {
				if s[i] == '\\' && i+1 < len(s) {
					b.WriteByte(s[i+1])
					i += 2
					continue
				}
				b.WriteByte(s[i])
				i++
			}
			out = append(out, pathSeg{Key: b.String()})
			expectKey = false
		}
	}
	if expectKey {
		return nil, Invalid("key path %q: ends with a dot", s)
	}
	return out, nil
}
