package network

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Blueprint inputs are typed values a spin-up request fills in (BlueprintSpec.Inputs, SpinUpRequest.Inputs).
// Templates see them as {{ .Inputs.name }}: config patch values, template files, config templates, the software
// version and build, and plugin versions. Free-form request variables (SpinUpRequest.Variables) are merged over
// the blueprint's vars and seen as {{ .Vars.key }}. Values are data: they are never parsed as templates.

// Input types.
const (
	InputString  = "string"
	InputVersion = "version"
	InputSelect  = "select"
	InputBool    = "bool"
	InputNumber  = "number"
)

// Limits of inputs and request variables.
const (
	MaxBlueprintInputs = 50
	MaxInputValueBytes = 4096
	MaxSpinUpVariables = 50
	MaxVariableBytes   = 4096
	MaxVariablesBytes  = 32 * 1024
)

// BlueprintInput is an input a blueprint declares; the UI renders a form field for it.
type BlueprintInput struct {
	// Name is the key in {{ .Inputs.<name> }} and in the request's inputs: a letter, then letters, digits or _.
	Name  string `json:"name" yaml:"name"`
	Label string `json:"label,omitempty" yaml:"label,omitempty"`
	// Type is string, version, select, bool or number.
	Type string `json:"type" yaml:"type"`
	// Default is used when the request leaves the input out: a string (string, version, select), a bool or a
	// number. Version inputs default to "latest".
	Default any `json:"default,omitempty" yaml:"default,omitempty"`
	// Options are the allowed values of a select input.
	Options []string `json:"options,omitempty" yaml:"options,omitempty"`
	// Required inputs must be given when they have no default.
	Required    bool   `json:"required,omitempty" yaml:"required,omitempty"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
	// Min and Max bound a number input.
	Min *float64 `json:"min,omitempty" yaml:"min,omitempty"`
	Max *float64 `json:"max,omitempty" yaml:"max,omitempty"`
	// VersionOf tells the UI where to list versions of a version input: "software" (the blueprint software's
	// catalog versions) or "plugin:<source>:<id>" (a catalog plugin's versions, e.g.
	// "plugin:github:TheBeaconCrafter/BeaconLabsCore"). Informational; the backend does not use it.
	VersionOf string `json:"versionOf,omitempty" yaml:"versionOf,omitempty"`
}

var (
	reInputName    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)
	reVersionValue = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,99}$`)
)

// validateInputs checks a blueprint's input declarations and normalizes their defaults.
func validateInputs(inputs []BlueprintInput) error {
	if len(inputs) > MaxBlueprintInputs {
		return Invalid("a blueprint has at most %d inputs", MaxBlueprintInputs)
	}
	seen := map[string]bool{}
	for i := range inputs {
		in := &inputs[i]
		if !reInputName.MatchString(in.Name) {
			return Invalid("input %d: name must start with a letter and use letters, digits and _ (at most 64)", i+1)
		}
		if seen[in.Name] {
			return Invalid("input %s is declared twice", in.Name)
		}
		seen[in.Name] = true
		if len(in.Label) > 200 || len(in.Description) > 1000 {
			return Invalid("input %s: label is at most 200 and description 1000 characters", in.Name)
		}
		switch in.Type {
		case InputString, InputVersion, InputBool, InputNumber:
			if len(in.Options) > 0 {
				return Invalid("input %s: only select inputs have options", in.Name)
			}
		case InputSelect:
			if len(in.Options) == 0 || len(in.Options) > 200 {
				return Invalid("input %s: a select input needs 1 to 200 options", in.Name)
			}
			for _, o := range in.Options {
				if o == "" || len(o) > 200 {
					return Invalid("input %s: options are 1 to 200 characters", in.Name)
				}
			}
		default:
			return Invalid("input %s: type must be string, version, select, bool or number", in.Name)
		}
		if (in.Min != nil || in.Max != nil) && in.Type != InputNumber {
			return Invalid("input %s: only number inputs have min and max", in.Name)
		}
		if in.Min != nil && in.Max != nil && *in.Min > *in.Max {
			return Invalid("input %s: min is larger than max", in.Name)
		}
		if len(in.VersionOf) > 300 {
			return Invalid("input %s: versionOf is too long", in.Name)
		}
		if in.Default != nil {
			v, err := in.coerce(in.Default)
			if err != nil {
				return Invalid("input %s: default: %s", in.Name, err)
			}
			in.Default = v
		}
	}
	return nil
}

// coerce checks a value against the input's type and returns it as string, bool or float64.
func (in *BlueprintInput) coerce(v any) (any, error) {
	switch in.Type {
	case InputBool:
		switch x := v.(type) {
		case bool:
			return x, nil
		case string:
			if b, err := strconv.ParseBool(x); err == nil {
				return b, nil
			}
		}
		return nil, fmt.Errorf("must be true or false")
	case InputNumber:
		var f float64
		switch x := v.(type) {
		case float64:
			f = x
		case int:
			f = float64(x)
		case json.Number:
			n, err := x.Float64()
			if err != nil {
				return nil, fmt.Errorf("must be a number")
			}
			f = n
		case string:
			n, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
			if err != nil {
				return nil, fmt.Errorf("must be a number")
			}
			f = n
		default:
			return nil, fmt.Errorf("must be a number")
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("must be a number")
		}
		if in.Min != nil && f < *in.Min {
			return nil, fmt.Errorf("must be at least %v", *in.Min)
		}
		if in.Max != nil && f > *in.Max {
			return nil, fmt.Errorf("must be at most %v", *in.Max)
		}
		return f, nil
	}
	s, ok := v.(string)
	if !ok {
		return nil, fmt.Errorf("must be a string")
	}
	if err := checkValueText(s, MaxInputValueBytes); err != nil {
		return nil, err
	}
	switch in.Type {
	case InputVersion:
		s = strings.TrimSpace(s)
		if s == "" {
			s = "latest"
		}
		if !reVersionValue.MatchString(s) || strings.Contains(s, "..") {
			return nil, fmt.Errorf("%q is not a version (letters, digits, '.', '_', '+' and '-')", s)
		}
	case InputSelect:
		for _, o := range in.Options {
			if o == s {
				return s, nil
			}
		}
		return nil, fmt.Errorf("%q is not one of %s", s, strings.Join(in.Options, ", "))
	}
	return s, nil
}

// checkValueText rejects values that could smuggle secrets into rendered files: the secret placeholders the
// files step resolves (${fugu-secret:...}) and NUL bytes.
func checkValueText(s string, max int) error {
	if len(s) > max {
		return fmt.Errorf("is longer than %d bytes", max)
	}
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return fmt.Errorf("must be text")
	}
	if strings.Contains(s, "${fugu-secret:") {
		return fmt.Errorf("must not contain ${fugu-secret:...}")
	}
	return nil
}

// ResolveInputs checks request inputs against a blueprint's declarations and fills in defaults. Unknown names,
// missing required inputs and values of the wrong type (or not among a select's options) are errors.
func ResolveInputs(decl []BlueprintInput, given map[string]any) (map[string]any, error) {
	out := map[string]any{}
	byName := map[string]*BlueprintInput{}
	for i := range decl {
		byName[decl[i].Name] = &decl[i]
	}
	var unknown []string
	for k := range given {
		if byName[k] == nil {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return nil, Invalid("unknown inputs: %s", strings.Join(unknown, ", "))
	}
	for i := range decl {
		in := &decl[i]
		v, ok := given[in.Name]
		if !ok || v == nil {
			switch {
			case in.Default != nil:
				v = in.Default
			case in.Type == InputVersion:
				v = "latest"
			case in.Required:
				return nil, Invalid("input %s is required", in.Name)
			case in.Type == InputBool:
				v = false
			case in.Type == InputNumber:
				v = float64(0)
			case in.Type == InputSelect:
				v = in.Options[0]
			default:
				v = ""
			}
		}
		x, err := in.coerce(v)
		if err != nil {
			return nil, Invalid("input %s %s", in.Name, err)
		}
		if in.Required && in.Type == InputString && x == "" {
			return nil, Invalid("input %s is required", in.Name)
		}
		out[in.Name] = x
	}
	return out, nil
}

// ValidateVariables checks free-form request variables: names like inputs, string values of at most
// MaxVariableBytes, at most MaxSpinUpVariables and MaxVariablesBytes together.
func ValidateVariables(vars map[string]string) error {
	if len(vars) > MaxSpinUpVariables {
		return Invalid("at most %d variables", MaxSpinUpVariables)
	}
	total := 0
	for k, v := range vars {
		if !reInputName.MatchString(k) {
			return Invalid("variable %q: names start with a letter and use letters, digits and _ (at most 64)", k)
		}
		if err := checkValueText(v, MaxVariableBytes); err != nil {
			return Invalid("variable %s %s", k, err)
		}
		total += len(k) + len(v)
	}
	if total > MaxVariablesBytes {
		return Invalid("the variables are larger than %d bytes together", MaxVariablesBytes)
	}
	return nil
}

// inputSummary renders resolved inputs for plans: name=value, sorted, with "(default)" where the request left
// the input out.
func inputSummary(decl []BlueprintInput, given, resolved map[string]any) []string {
	out := make([]string, 0, len(resolved))
	for _, in := range decl {
		v, ok := resolved[in.Name]
		if !ok {
			continue
		}
		s := fmt.Sprintf("%s=%v", in.Name, v)
		if _, set := given[in.Name]; !set {
			s += " (default)"
		}
		out = append(out, s)
	}
	return out
}

// renderField renders a short spec field (a version or build) with the inputs and variables. Fields without
// "{{" are returned as they are.
func renderField(name, text string, inputs map[string]any, vars map[string]string) (string, error) {
	if !strings.Contains(text, "{{") {
		return text, nil
	}
	data := TemplateData{Vars: map[string]string{}, Inputs: map[string]any{}, Group: TemplateGroup{Vars: map[string]string{}}}
	for k, v := range vars {
		data.Vars[k] = v
	}
	for k, v := range inputs {
		data.Inputs[k] = v
	}
	out, err := NewRenderer(data, nil).Render(name, text)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// SpinUpArgs are the inputs and variables a server was spun up with (stored on its network member, so "create
// another" and auto-update can reuse them).
type SpinUpArgs struct {
	Inputs    map[string]any    `json:"inputs,omitempty"`
	Variables map[string]string `json:"variables,omitempty"`
}

// ParseSpinUpArgs reads stored args; nil when there are none.
func ParseSpinUpArgs(raw string) *SpinUpArgs {
	if raw == "" {
		return nil
	}
	var a SpinUpArgs
	if json.Unmarshal([]byte(raw), &a) != nil || (len(a.Inputs) == 0 && len(a.Variables) == 0) {
		return nil
	}
	return &a
}
