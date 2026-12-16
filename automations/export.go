package automations

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"go.yaml.in/yaml/v3"
)

// The YAML format of automation exports (Fugu addition). Servers are referenced by id plus name and nested
// automations by name, so a file can move between panels: import matches servers by id first, then by name.
const (
	ListAPIVersion = "fugu.automations/v1"
	ListKind       = "AutomationList"
	// MaxImportItems limits the automations of one import.
	MaxImportItems = 200
	// MaxImportSize limits the YAML of one import.
	MaxImportSize = 2 << 20
)

// AutomationList is an exported set of automations.
type AutomationList struct {
	APIVersion string     `yaml:"apiVersion" json:"apiVersion"`
	Kind       string     `yaml:"kind" json:"kind"`
	Items      []ListItem `yaml:"items" json:"items"`
}

// ListItem is one automation of an AutomationList.
type ListItem struct {
	Name        string            `yaml:"name" json:"name"`
	Description string            `yaml:"description,omitempty" json:"description,omitempty"`
	Enabled     bool              `yaml:"enabled" json:"enabled"`
	Triggers    []ListTrigger     `yaml:"triggers,omitempty" json:"triggers,omitempty"`
	Targets     ListTargets       `yaml:"targets,omitempty" json:"targets,omitempty"`
	Steps       []ListStep        `yaml:"steps" json:"steps"`
	Options     ListOptions       `yaml:"options,omitempty" json:"options,omitempty"`
	Variables   map[string]string `yaml:"variables,omitempty" json:"variables,omitempty"`
}

type ListTrigger struct {
	Type     string `yaml:"type" json:"type"`
	Cron     string `yaml:"cron,omitempty" json:"cron,omitempty"`
	Timezone string `yaml:"timezone,omitempty" json:"timezone,omitempty"`
	Event    string `yaml:"event,omitempty" json:"event,omitempty"`
}

// ServerRef names a target server. Import uses ID when it exists, otherwise Name (which must be unique).
type ServerRef struct {
	ID   string `yaml:"id,omitempty" json:"id,omitempty"`
	Name string `yaml:"name,omitempty" json:"name,omitempty"`
}

type ListTargets struct {
	Servers []ServerRef `yaml:"servers,omitempty" json:"servers,omitempty"`
	Nodes   []uint      `yaml:"nodes,omitempty" json:"nodes,omitempty"`
	Types   []string    `yaml:"types,omitempty" json:"types,omitempty"`
	All     bool        `yaml:"all,omitempty" json:"all,omitempty"`
}

type ListStep struct {
	ID      string `yaml:"id,omitempty" json:"id,omitempty"`
	Type    string `yaml:"type" json:"type"`
	Name    string `yaml:"name,omitempty" json:"name,omitempty"`
	Timeout string `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	OnError string `yaml:"onError,omitempty" json:"onError,omitempty"`
	// Automation is the name of the automation a run-automation step starts. It replaces params.automationId,
	// which differs between panels.
	Automation string                 `yaml:"automation,omitempty" json:"automation,omitempty"`
	Params     map[string]interface{} `yaml:"params,omitempty" json:"params,omitempty"`
}

type ListOptions struct {
	TargetMode   string `yaml:"targetMode,omitempty" json:"targetMode,omitempty"`
	MaxParallel  int    `yaml:"maxParallel,omitempty" json:"maxParallel,omitempty"`
	AllowOverlap bool   `yaml:"allowOverlap,omitempty" json:"allowOverlap,omitempty"`
}

// ExportAutomations writes automations as an AutomationList. serverNames maps server ids to names and
// automationNames maps automation ids to names (for run-automation steps); missing entries keep the bare id.
func ExportAutomations(list []*models.Automation, serverNames map[string]string, automationNames map[uint]string) ([]byte, error) {
	doc := AutomationList{APIVersion: ListAPIVersion, Kind: ListKind, Items: make([]ListItem, 0, len(list))}
	for _, a := range list {
		item, err := exportItem(a, serverNames, automationNames)
		if err != nil {
			return nil, fmt.Errorf("automation %q: %w", a.Name, err)
		}
		doc.Items = append(doc.Items, item)
	}
	var buf bytes.Buffer
	buf.WriteString("# Fugu automations. Import with POST /api/automations/import or the Import button.\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func exportItem(a *models.Automation, serverNames map[string]string, automationNames map[uint]string) (ListItem, error) {
	item := ListItem{
		Name:        a.Name,
		Description: a.Description,
		Enabled:     a.Enabled,
		Targets: ListTargets{
			Nodes: a.Targets.Nodes,
			Types: a.Targets.Types,
			All:   a.Targets.All,
		},
		Steps: make([]ListStep, 0, len(a.Steps)),
		Options: ListOptions{
			TargetMode:   a.Options.TargetMode,
			MaxParallel:  a.Options.MaxParallel,
			AllowOverlap: a.Options.AllowOverlap,
		},
	}
	if len(a.Variables) > 0 {
		item.Variables = a.Variables
	}
	for _, t := range a.Triggers {
		item.Triggers = append(item.Triggers, ListTrigger(t))
	}
	for _, id := range a.Targets.Servers {
		item.Targets.Servers = append(item.Targets.Servers, ServerRef{ID: id, Name: serverNames[id]})
	}
	for _, s := range a.Steps {
		params, err := decodeJSONParams(s.Params)
		if err != nil {
			return item, err
		}
		step := ListStep{ID: s.ID, Type: s.Type, Name: s.Name, Timeout: s.Timeout, OnError: s.OnError, Params: params}
		if s.Type == StepRunAutomation {
			p := &runAutomationParams{}
			if decodeParams(s.Params, p) == nil && p.AutomationID != 0 {
				if name, ok := automationNames[p.AutomationID]; ok {
					step.Automation = name
					delete(step.Params, "automationId")
					if len(step.Params) == 0 {
						step.Params = nil
					}
				}
			}
		}
		item.Steps = append(item.Steps, step)
	}
	return item, nil
}

// decodeJSONParams turns step params into plain values with integers kept as integers.
func decodeJSONParams(raw json.RawMessage) (map[string]interface{}, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var v map[string]interface{}
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return fixNumbers(v).(map[string]interface{}), nil
}

func fixNumbers(v interface{}) interface{} {
	switch t := v.(type) {
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return i
		}
		f, _ := t.Float64()
		return f
	case map[string]interface{}:
		for k, e := range t {
			t[k] = fixNumbers(e)
		}
		return t
	case []interface{}:
		for i, e := range t {
			t[i] = fixNumbers(e)
		}
		return t
	}
	return v
}

// ParseAutomationList reads an AutomationList strictly: unknown fields, other kinds and duplicate names are errors.
func ParseAutomationList(data []byte) (*AutomationList, error) {
	if len(data) > MaxImportSize {
		return nil, ErrInvalid("yaml", fmt.Sprintf("must be at most %d bytes", MaxImportSize))
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	doc := &AutomationList{}
	if err := dec.Decode(doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, ErrInvalid("yaml", "is empty")
		}
		return nil, ErrInvalid("yaml", strings.TrimPrefix(err.Error(), "yaml: "))
	}
	var extra interface{}
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, ErrInvalid("yaml", "must hold a single document")
	}
	if doc.APIVersion != ListAPIVersion {
		return nil, ErrInvalid("apiVersion", "must be "+ListAPIVersion)
	}
	if doc.Kind != ListKind {
		return nil, ErrInvalid("kind", "must be "+ListKind)
	}
	if len(doc.Items) > MaxImportItems {
		return nil, ErrInvalid("items", fmt.Sprintf("at most %d automations are allowed", MaxImportItems))
	}
	seen := map[string]bool{}
	for i, item := range doc.Items {
		name := strings.TrimSpace(item.Name)
		if name == "" {
			return nil, ErrInvalid(fmt.Sprintf("items[%d].name", i), "is required")
		}
		if seen[name] {
			return nil, ErrInvalid(fmt.Sprintf("items[%d].name", i), "is used twice in this file")
		}
		seen[name] = true
		for j, s := range item.Targets.Servers {
			if s.ID == "" && s.Name == "" {
				return nil, ErrInvalid(fmt.Sprintf("items[%d].targets.servers[%d]", i, j), "needs an id or a name")
			}
		}
	}
	return doc, nil
}

// ImportOrder returns the item indexes so that automations started by run-automation steps come before the
// automations that start them. A cycle within the file is an error.
func (l *AutomationList) ImportOrder() ([]int, error) {
	index := map[string]int{}
	for i, item := range l.Items {
		index[strings.TrimSpace(item.Name)] = i
	}
	state := make([]int, len(l.Items)) // 0 new, 1 visiting, 2 done
	order := make([]int, 0, len(l.Items))
	var visit func(i int) error
	visit = func(i int) error {
		switch state[i] {
		case 1:
			return ErrInvalid(fmt.Sprintf("items[%d]", i), "run-automation steps form a cycle")
		case 2:
			return nil
		}
		state[i] = 1
		for _, s := range l.Items[i].Steps {
			if j, ok := index[strings.TrimSpace(s.Automation)]; ok && s.Automation != "" {
				if err := visit(j); err != nil {
					return err
				}
			}
		}
		state[i] = 2
		order = append(order, i)
		return nil
	}
	for i := range l.Items {
		if err := visit(i); err != nil {
			return nil, err
		}
	}
	return order, nil
}

// ToModel builds the automation of an item. resolveServer maps a reference to a server id and
// resolveAutomation a name to an automation id; both return an error for unknown references.
func (item *ListItem) ToModel(resolveServer func(ServerRef) (string, error), resolveAutomation func(string) (uint, error)) (*models.Automation, error) {
	in := models.AutomationInput{
		Name:        item.Name,
		Description: item.Description,
		Enabled:     item.Enabled,
		Triggers:    make([]models.AutomationTrigger, 0, len(item.Triggers)),
		Targets: models.AutomationTargets{
			Nodes: item.Targets.Nodes,
			Types: item.Targets.Types,
			All:   item.Targets.All,
		},
		Steps: make([]models.AutomationStep, 0, len(item.Steps)),
		Options: models.AutomationOptions{
			TargetMode:   item.Options.TargetMode,
			MaxParallel:  item.Options.MaxParallel,
			AllowOverlap: item.Options.AllowOverlap,
		},
		Variables: item.Variables,
	}
	for _, t := range item.Triggers {
		in.Triggers = append(in.Triggers, models.AutomationTrigger(t))
	}
	for _, ref := range item.Targets.Servers {
		id, err := resolveServer(ref)
		if err != nil {
			return nil, err
		}
		in.Targets.Servers = append(in.Targets.Servers, id)
	}
	for i, s := range item.Steps {
		params := s.Params
		if s.Automation != "" {
			if s.Type != StepRunAutomation {
				return nil, ErrInvalid(fmt.Sprintf("steps[%d].automation", i), "only run-automation steps reference an automation")
			}
			id, err := resolveAutomation(strings.TrimSpace(s.Automation))
			if err != nil {
				return nil, err
			}
			params = map[string]interface{}{}
			for k, v := range s.Params {
				params[k] = v
			}
			params["automationId"] = id
		}
		var raw json.RawMessage
		if params != nil {
			data, err := json.Marshal(params)
			if err != nil {
				return nil, ErrInvalid(fmt.Sprintf("steps[%d].params", i), err.Error())
			}
			raw = data
		}
		in.Steps = append(in.Steps, models.AutomationStep{ID: s.ID, Type: s.Type, Name: s.Name, Timeout: s.Timeout, OnError: s.OnError, Params: raw})
	}
	a := &models.Automation{}
	in.ApplyTo(a)
	return a, nil
}

// SameDefinition reports if two automations store the same name, description, enabled flag and definition.
func SameDefinition(a, b *models.Automation) bool {
	if a.Name != b.Name || a.Description != b.Description || a.Enabled != b.Enabled {
		return false
	}
	ca, cb := *a, *b
	ca.Steps, cb.Steps = canonicalSteps(a.Steps), canonicalSteps(b.Steps)
	for _, x := range []*models.Automation{&ca, &cb} {
		if x.Triggers == nil {
			x.Triggers = []models.AutomationTrigger{}
		}
		if x.Variables == nil {
			x.Variables = map[string]string{}
		}
	}
	if ca.Encode() != nil || cb.Encode() != nil {
		return false
	}
	return ca.RawTriggers == cb.RawTriggers && ca.RawTargets == cb.RawTargets && ca.RawSteps == cb.RawSteps &&
		ca.RawOptions == cb.RawOptions && ca.RawVariables == cb.RawVariables
}

// canonicalSteps re-encodes step params so key order and spacing do not count as a change.
func canonicalSteps(steps []models.AutomationStep) []models.AutomationStep {
	res := make([]models.AutomationStep, len(steps))
	if steps == nil {
		return res
	}
	for i, s := range steps {
		res[i] = s
		if p, err := decodeJSONParams(s.Params); err == nil {
			if p == nil {
				res[i].Params = nil
			} else if data, err := json.Marshal(p); err == nil {
				res[i].Params = data
			}
		}
	}
	return res
}
