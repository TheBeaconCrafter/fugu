package network

import (
	"encoding/json"
	"fmt"
	"math"
	"path"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
)

// File formats PatchFile understands.
const (
	FormatProperties = "properties"
	FormatYAML       = "yaml"
	FormatTOML       = "toml"
	FormatJSON       = "json"
)

// Patch operations.
const (
	PatchSet    = "set"
	PatchUnset  = "unset"
	PatchAppend = "append"
	PatchRemove = "remove"
)

// Patch changes one key of a config file. Path is a dotted key path ("proxies.velocity.secret"; a literal dot
// in a key is written "\." or the segment is double-quoted, `forced-hosts."lobby.example.com"`; "[n]" addresses
// a list item, "list[0].name"); for properties files it is the whole key. Append and Remove work on lists.
type Patch struct {
	Op    string `json:"op" yaml:"op"`
	Path  string `json:"path" yaml:"path"`
	Value any    `json:"value,omitempty" yaml:"value,omitempty"`
}

// PatchFile applies patches to a config file of a format and returns the new content.
//
// Behaviour:
//   - Comments, key order, quoting and indentation of everything a patch does not touch stay byte-identical
//     (properties, YAML and TOML are edited in the text; JSON is re-encoded with the file's own indentation).
//   - Patches that change nothing (a set to the current value, an unset of a missing key, a remove of an absent
//     item) are skipped; when nothing changes the input is returned unchanged.
//   - set keeps the type of an existing scalar: setting "25" on an integer writes 25, "true" on a boolean
//     writes true, 25 on a string writes "25". Setting a map on an existing map changes only the differing
//     keys (and unsets keys the new map does not have). Missing parents are created.
//   - append adds an item to a list (creating the list when missing); remove deletes every item equal to the
//     value (compared as text, so 1 and "1" match).
//   - The result is parsed again and compared with the expected values; a broken or unexpected result is an
//     error, never returned. Invalid input files are an error naming the line when the parser gives one.
//
// It is a variable so tests of other parts can replace it.
var PatchFile = patchFile

// FormatForPath guesses a config file's format from its name ("" when unknown). eula.txt is a properties file.
var FormatForPath = formatForPath

func formatForPath(p string) string {
	base := strings.ToLower(path.Base(strings.ReplaceAll(p, "\\", "/")))
	switch {
	case base == "eula.txt":
		return FormatProperties
	case strings.HasSuffix(base, ".properties"):
		return FormatProperties
	case strings.HasSuffix(base, ".yml"), strings.HasSuffix(base, ".yaml"):
		return FormatYAML
	case strings.HasSuffix(base, ".toml"):
		return FormatTOML
	case strings.HasSuffix(base, ".json"), strings.HasSuffix(base, ".mcmeta"):
		return FormatJSON
	}
	return ""
}

// ValidFormat reports whether f is a format PatchFile understands.
func ValidFormat(f string) bool {
	switch f {
	case FormatProperties, FormatYAML, FormatTOML, FormatJSON:
		return true
	}
	return false
}

// textEngine edits one format. Each method gets the current text and returns the new text; the generic tree
// handed in is the decoded current text (normalized), for engines that need values.
type textEngine interface {
	decode(data []byte) (any, error)
	set(data []byte, tree any, p keyPath, v any) ([]byte, error)
	unset(data []byte, tree any, p keyPath) ([]byte, error)
	appendItem(data []byte, tree any, p keyPath, v any) ([]byte, error)
	removeAt(data []byte, tree any, p keyPath, idx int) ([]byte, error)
}

func engineFor(format string) (textEngine, error) {
	switch format {
	case FormatProperties:
		return propertiesEngine{}, nil
	case FormatYAML:
		return yamlEngine{}, nil
	case FormatTOML:
		return tomlEngine{}, nil
	case FormatJSON:
		return jsonEngine{}, nil
	}
	return nil, Invalid("unknown config format %q", format)
}

// DecodeConfig parses a config file into JSON-friendly values (maps, lists, strings, numbers, booleans).
func DecodeConfig(format string, data []byte) (any, error) {
	e, err := engineFor(format)
	if err != nil {
		return nil, err
	}
	return e.decode(data)
}

// primitive operations the patches expand to
const (
	opSet      = "set"
	opUnset    = "unset"
	opAppend   = "append"
	opRemoveAt = "removeAt"
)

type primOp struct {
	kind  string
	path  keyPath
	value any
	index int
}

func patchFile(format string, data []byte, patches []Patch) ([]byte, error) {
	if len(data) > MaxTextFile {
		return nil, ErrFileTooLarge
	}
	e, err := engineFor(format)
	if err != nil {
		return nil, err
	}
	tree, err := e.decode(data)
	if err != nil {
		return nil, err
	}
	original := deepCopy(tree)
	cur := data
	changed := false
	for i, p := range patches {
		var kp keyPath
		if format == FormatProperties {
			if p.Path == "" {
				return nil, Invalid("patch %d: empty key", i+1)
			}
			kp = keyPath{{Key: p.Path}}
		} else if kp, err = parseKeyPath(p.Path); err != nil {
			return nil, err
		}
		if format == FormatProperties && isScalar(p.Value) {
			p.Value = scalarText(normalizePatchValue(p.Value))
		}
		ops, err := expandPatch(tree, p, kp)
		if err != nil {
			return nil, Invalid("patch %d (%s %s): %s", i+1, p.Op, p.Path, errText(err))
		}
		for _, op := range ops {
			var next []byte
			switch op.kind {
			case opSet:
				next, err = e.set(cur, tree, op.path, op.value)
			case opUnset:
				next, err = e.unset(cur, tree, op.path)
			case opAppend:
				next, err = e.appendItem(cur, tree, op.path, op.value)
			case opRemoveAt:
				next, err = e.removeAt(cur, tree, op.path, op.index)
			}
			if err != nil {
				return nil, Invalid("patch %d (%s %s): %s", i+1, p.Op, p.Path, errText(err))
			}
			if tree, err = applyGeneric(tree, op); err != nil {
				return nil, Invalid("patch %d (%s %s): %s", i+1, p.Op, p.Path, errText(err))
			}
			// the text must still parse and hold exactly the expected values
			got, err := e.decode(next)
			if err != nil {
				return nil, fmt.Errorf("patch %d (%s %s) produced an invalid file, nothing was written: %s", i+1, p.Op, p.Path, errText(err))
			}
			if !deepEqualTree(got, tree) {
				return nil, fmt.Errorf("patch %d (%s %s) could not be applied safely to this file, nothing was written", i+1, p.Op, p.Path)
			}
			cur = next
			changed = true
		}
	}
	if !changed || deepEqualTree(original, tree) {
		return data, nil
	}
	return cur, nil
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// expandPatch turns a patch into primitive operations against the current tree, dropping changes that change
// nothing and coercing values to the type already in the file.
func expandPatch(tree any, p Patch, kp keyPath) ([]primOp, error) {
	value := normalizePatchValue(p.Value)
	cur, exists := getPath(tree, kp)
	switch p.Op {
	case PatchSet:
		return expandSet(cur, exists, kp, value), nil
	case PatchUnset:
		if !exists {
			return nil, nil
		}
		return []primOp{{kind: opUnset, path: kp}}, nil
	case PatchAppend:
		if !exists {
			return []primOp{{kind: opSet, path: kp, value: []any{value}}}, nil
		}
		list, ok := cur.([]any)
		if !ok {
			return nil, fmt.Errorf("%s is not a list", kp)
		}
		if len(list) > 0 {
			value = coerceLike(list[0], value)
		}
		return []primOp{{kind: opAppend, path: kp, value: value}}, nil
	case PatchRemove:
		if !exists {
			return nil, nil
		}
		list, ok := cur.([]any)
		if !ok {
			return nil, fmt.Errorf("%s is not a list", kp)
		}
		var ops []primOp
		for i := len(list) - 1; i >= 0; i-- {
			if looseEqual(list[i], value) {
				ops = append(ops, primOp{kind: opRemoveAt, path: kp, index: i})
			}
		}
		return ops, nil
	case "":
		return nil, fmt.Errorf("missing op")
	}
	return nil, fmt.Errorf("unknown op %q (set, unset, append, remove)", p.Op)
}

func expandSet(cur any, exists bool, kp keyPath, value any) []primOp {
	if !exists {
		return []primOp{{kind: opSet, path: kp, value: value}}
	}
	if curMap, ok := cur.(map[string]any); ok {
		if newMap, ok := value.(map[string]any); ok && len(curMap) > 0 && len(newMap) > 0 {
			var ops []primOp
			for _, k := range sortedMapKeys(curMap) {
				if _, keep := newMap[k]; !keep {
					ops = append(ops, primOp{kind: opUnset, path: kp.child(pathSeg{Key: k})})
				}
			}
			for _, k := range sortedMapKeys(newMap) {
				c, ex := curMap[k]
				ops = append(ops, expandSet(c, ex, kp.child(pathSeg{Key: k}), newMap[k])...)
			}
			return ops
		}
	}
	value = coerceLike(cur, value)
	if reflect.DeepEqual(cur, value) {
		return nil
	}
	return []primOp{{kind: opSet, path: kp, value: value}}
}

func sortedMapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// normalizeValue converts values into the generic tree types: map[string]any, []any, string, bool, int64,
// float64, nil (and time values as they are).
func normalizeValue(v any) any {
	switch t := v.(type) {
	case nil, string, bool, int64, time.Time:
		return t
	case int:
		return int64(t)
	case int8:
		return int64(t)
	case int16:
		return int64(t)
	case int32:
		return int64(t)
	case uint:
		return int64(t)
	case uint8:
		return int64(t)
	case uint16:
		return int64(t)
	case uint32:
		return int64(t)
	case uint64:
		if t > math.MaxInt64 {
			return float64(t)
		}
		return int64(t)
	case float32:
		return float64(t)
	case float64:
		return t
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return i
		}
		f, _ := t.Float64()
		return f
	case []any:
		out := make([]any, len(t))
		for i := range t {
			out[i] = normalizeValue(t[i])
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = normalizeValue(x)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[fmt.Sprint(k)] = normalizeValue(x)
		}
		return out
	case *orderedMap:
		out := make(map[string]any, len(t.keys))
		for _, k := range t.keys {
			out[k] = normalizeValue(t.vals[k])
		}
		return out
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		out := make([]any, rv.Len())
		for i := range out {
			out[i] = normalizeValue(rv.Index(i).Interface())
		}
		return out
	case reflect.Map:
		out := make(map[string]any, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			out[fmt.Sprint(iter.Key().Interface())] = normalizeValue(iter.Value().Interface())
		}
		return out
	}
	if s, ok := v.(fmt.Stringer); ok {
		return s.String()
	}
	return fmt.Sprint(v)
}

// normalizePatchValue normalizes a patch value; whole numbers (JSON requests decode them as float64) become
// integers.
func normalizePatchValue(v any) any {
	switch t := normalizeValue(v).(type) {
	case float64:
		return normalizeFloat(t)
	case []any:
		for i := range t {
			t[i] = normalizePatchValue(t[i])
		}
		return t
	case map[string]any:
		for k := range t {
			t[k] = normalizePatchValue(t[k])
		}
		return t
	default:
		return t
	}
}

// normalizeFloat keeps whole numbers from JSON requests as integers.
func normalizeFloat(f float64) any {
	if f == math.Trunc(f) && math.Abs(f) < 1<<53 {
		return int64(f)
	}
	return f
}

// coerceLike converts v to the type of cur when cur is a scalar and v is a scalar that converts cleanly.
func coerceLike(cur, v any) any {
	switch c := cur.(type) {
	case bool:
		switch t := v.(type) {
		case string:
			if b, err := strconv.ParseBool(strings.TrimSpace(t)); err == nil {
				return b
			}
		}
	case int64:
		switch t := v.(type) {
		case string:
			if i, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64); err == nil {
				return i
			}
		case float64:
			if t == math.Trunc(t) {
				return int64(t)
			}
		}
	case float64:
		switch t := v.(type) {
		case string:
			if f, err := strconv.ParseFloat(strings.TrimSpace(t), 64); err == nil {
				return f
			}
		case int64:
			return float64(t)
		}
	case string:
		switch t := v.(type) {
		case bool, int64, float64:
			return scalarText(t)
		}
		_ = c
	}
	return v
}

// scalarText is a scalar as text (for properties files and loose comparisons).
func scalarText(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case time.Time:
		return t.Format(time.RFC3339Nano)
	}
	return fmt.Sprint(v)
}

func isScalar(v any) bool {
	switch v.(type) {
	case map[string]any, []any:
		return false
	}
	return true
}

func looseEqual(a, b any) bool {
	if reflect.DeepEqual(a, b) {
		return true
	}
	if isScalar(a) && isScalar(b) {
		return scalarText(a) == scalarText(b)
	}
	return false
}

func getPath(tree any, p keyPath) (any, bool) {
	cur := tree
	for _, s := range p {
		if s.IsIndex {
			list, ok := cur.([]any)
			if !ok || s.Index >= len(list) {
				return nil, false
			}
			cur = list[s.Index]
			continue
		}
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = m[s.Key]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

func deepCopy(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = deepCopy(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i := range t {
			out[i] = deepCopy(t[i])
		}
		return out
	}
	return v
}

// applyGeneric applies a primitive operation to a generic tree (the expected result of the text edit).
func applyGeneric(tree any, op primOp) (any, error) {
	if len(op.path) == 0 {
		return nil, fmt.Errorf("empty path")
	}
	if tree == nil {
		tree = map[string]any{}
	}
	return applyAt(tree, op.path, op)
}

func applyAt(node any, p keyPath, op primOp) (any, error) {
	seg := p[0]
	last := len(p) == 1
	if seg.IsIndex {
		list, ok := node.([]any)
		if !ok {
			return nil, fmt.Errorf("not a list")
		}
		if seg.Index >= len(list) {
			return nil, fmt.Errorf("list index %d out of range (%d items)", seg.Index, len(list))
		}
		list = append([]any{}, list...)
		if last {
			switch op.kind {
			case opSet:
				list[seg.Index] = op.value
			case opUnset:
				list = append(list[:seg.Index], list[seg.Index+1:]...)
			default:
				child, err := applyList(list[seg.Index], op)
				if err != nil {
					return nil, err
				}
				list[seg.Index] = child
			}
			return list, nil
		}
		child, err := applyAt(list[seg.Index], p[1:], op)
		if err != nil {
			return nil, err
		}
		list[seg.Index] = child
		return list, nil
	}
	m, ok := node.(map[string]any)
	if !ok {
		if node == nil && op.kind == opSet {
			m = map[string]any{}
		} else {
			return nil, fmt.Errorf("%q is inside a value that is not a map", seg.Key)
		}
	}
	out := make(map[string]any, len(m)+1)
	for k, v := range m {
		out[k] = v
	}
	if last {
		switch op.kind {
		case opSet:
			out[seg.Key] = op.value
		case opUnset:
			delete(out, seg.Key)
		default:
			child, err := applyList(out[seg.Key], op)
			if err != nil {
				return nil, err
			}
			out[seg.Key] = child
		}
		return out, nil
	}
	child, ok := out[seg.Key]
	if !ok {
		if op.kind != opSet {
			return nil, fmt.Errorf("%q does not exist", seg.Key)
		}
		child = map[string]any{}
	}
	nc, err := applyAt(child, p[1:], op)
	if err != nil {
		return nil, err
	}
	out[seg.Key] = nc
	return out, nil
}

func applyList(node any, op primOp) (any, error) {
	list, ok := node.([]any)
	if !ok {
		return nil, fmt.Errorf("not a list")
	}
	list = append([]any{}, list...)
	switch op.kind {
	case opAppend:
		return append(list, op.value), nil
	case opRemoveAt:
		if op.index >= len(list) {
			return nil, fmt.Errorf("list index %d out of range", op.index)
		}
		return append(list[:op.index], list[op.index+1:]...), nil
	}
	return nil, fmt.Errorf("unknown operation %s", op.kind)
}

// splitLines splits text into lines that keep their line endings.
func splitLines(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	lines := strings.SplitAfter(string(data), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func joinLines(lines []string) []byte {
	return []byte(strings.Join(lines, ""))
}

// eolOf returns the line ending the text uses.
func eolOf(data []byte) string {
	if strings.Contains(string(data), "\r\n") {
		return "\r\n"
	}
	return "\n"
}

// ensureTrailingEOL makes sure the last line of lines ends with a line break before more lines are added.
func ensureTrailingEOL(lines []string, eol string) []string {
	// SplitAfter leaves an empty last element when the text ends with a newline
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	if n := len(lines); n > 0 && !strings.HasSuffix(lines[n-1], "\n") {
		lines[n-1] += eol
	}
	return lines
}

func insertLines(lines []string, at int, add []string) []string {
	out := make([]string, 0, len(lines)+len(add))
	out = append(out, lines[:at]...)
	out = append(out, add...)
	return append(out, lines[at:]...)
}

func deleteLines(lines []string, from, to int) []string {
	out := make([]string, 0, len(lines))
	out = append(out, lines[:from]...)
	return append(out, lines[to+1:]...)
}

// deepEqualTree compares two generic trees.
func deepEqualTree(a, b any) bool {
	return reflect.DeepEqual(a, b)
}
