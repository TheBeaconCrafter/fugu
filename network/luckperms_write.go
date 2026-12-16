package network

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

// LuckPerms changes: access-apply sends "lpv group <g> permission set|unset ..." to the running proxy, so LuckPerms
// writes its own storage (files or database) and syncs the other proxies. A stopped proxy with yaml/json storage
// gets its group files edited instead; database storage needs the proxy running.

// lpOp sets (Value non-nil) or unsets a permission of a group in the global context.
type lpOp struct {
	Group      string `json:"group"`
	Permission string `json:"permission"`
	Value      *bool  `json:"value,omitempty"`
}

func (o lpOp) command(prefix string) string {
	if o.Value == nil {
		return fmt.Sprintf("%s group %s permission unset %s", prefix, o.Group, o.Permission)
	}
	return fmt.Sprintf("%s group %s permission set %s %t", prefix, o.Group, o.Permission, *o.Value)
}

func boolPtr(v bool) *bool { return &v }

// luckPermsStep changes LuckPerms groups on one proxy. Commands and Undo are the console lines (older plans have only
// those); Ops and UndoOps are what runs.
type luckPermsStep struct {
	Commands []string `json:"commands"`
	Undo     []string `json:"undo,omitempty"`
	Prefix   string   `json:"prefix,omitempty"`
	Ops      []lpOp   `json:"ops,omitempty"`
	UndoOps  []lpOp   `json:"undoOps,omitempty"`
	Storage  string   `json:"storage,omitempty"`
	Dir      string   `json:"dir,omitempty"`
}

// LuckPerms console replies: success and "already set" lines both end in "in context <ctx>".
const (
	lpReplyWant = "in context"
	lpReplyFail = "could not be found"
)

func runLuckPermsStep(ctx context.Context, env *Env, run *StepRun, spec luckPermsStep) (any, error) {
	if len(spec.Ops) == 0 {
		return runLuckPermsCommands(ctx, env, run, spec)
	}
	done, err := applyLuckPerms(ctx, env, run, spec, spec.Ops, spec.UndoOps)
	undo := luckPermsStep{Prefix: spec.Prefix, Storage: spec.Storage, Dir: spec.Dir}
	for i := len(done) - 1; i >= 0; i-- {
		undo.Ops = append(undo.Ops, done[i])
	}
	for _, o := range undo.Ops {
		undo.Commands = append(undo.Commands, o.command(spec.Prefix))
	}
	if len(undo.Ops) == 0 {
		return nil, err
	}
	return undo, err
}

func undoLuckPermsStep(ctx context.Context, env *Env, run *StepRun, u luckPermsStep) error {
	if len(u.Ops) == 0 {
		for _, c := range u.Commands {
			if err := runLogged(ctx, env, run, run.Step.ServerID, c, "", ""); err != nil {
				return err
			}
		}
		return nil
	}
	_, err := applyLuckPerms(ctx, env, run, u, u.Ops, nil)
	return err
}

// applyLuckPerms runs ops on the proxy console, or edits group files of a stopped proxy with file storage. It returns
// the undo ops of the ops that were applied.
func applyLuckPerms(ctx context.Context, env *Env, run *StepRun, spec luckPermsStep, ops, undoOps []lpOp) ([]lpOp, error) {
	id := run.Step.ServerID
	prefix := spec.Prefix
	if prefix == "" {
		prefix = "lpv"
	}
	running, err := env.Servers.Running(ctx, id)
	if err != nil {
		return nil, err
	}
	var done []lpOp
	if running {
		for i, o := range ops {
			if err := runLogged(ctx, env, run, id, o.command(prefix), lpReplyWant, lpReplyFail); err != nil {
				return done, err
			}
			if i < len(undoOps) {
				done = append(done, undoOps[i])
			}
		}
		return done, runLogged(ctx, env, run, id, prefix+" networksync", "", "")
	}
	if spec.Storage != "yaml" && spec.Storage != "json" {
		return nil, fmt.Errorf("the proxy is stopped and LuckPerms uses %s storage: start the proxy and run the job again (Fugu changes database storage only through LuckPerms)", spec.Storage)
	}
	run.Logf("the proxy is stopped: editing LuckPerms %s group files", spec.Storage)
	for i, o := range ops {
		if err := editLuckPermsFile(ctx, env, run, id, spec.Dir, spec.Storage, o); err != nil {
			return done, err
		}
		if i < len(undoOps) {
			done = append(done, undoOps[i])
		}
	}
	return done, nil
}

func editLuckPermsFile(ctx context.Context, env *Env, run *StepRun, id, dir, storage string, o lpOp) error {
	ext := ".yml"
	if storage == "json" {
		ext = ".json"
	}
	p := dir + "/" + storage + "-storage/groups/" + strings.ToLower(o.Group) + ext
	unlock := lockFile(id, p)
	defer unlock()
	data, err := env.Files.ReadFile(ctx, id, p, MaxTextFile)
	if IsNotFound(err) {
		return fmt.Errorf("LuckPerms has no group %s (%s is missing)", o.Group, p)
	}
	if err != nil {
		return err
	}
	var out []byte
	if storage == "json" {
		out, err = lpEditGroupJSON(data, o)
	} else {
		out, err = lpEditGroupYAML(data, o)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", p, err)
	}
	if bytes.Equal(out, data) {
		run.Logf("%s: %s already up to date", p, o.Permission)
		return nil
	}
	if err := env.Files.WriteFile(ctx, id, p, bytes.NewReader(out), int64(len(out))); err != nil {
		return err
	}
	run.Logf("%s: %s", p, o.command("")[1:])
	return nil
}

// lpGlobalItem reports whether a permission item's attributes have no context (server, world or others).
func lpGlobalItem(attrs map[string]any) bool {
	for _, k := range []string{"context", "server", "world"} {
		if v, ok := attrs[k]; ok {
			if s, isStr := v.(string); isStr && (s == "" || strings.EqualFold(s, "global")) {
				continue
			}
			return false
		}
	}
	return true
}

// lpEditGroupYAML sets or unsets a global permission in a LuckPerms yaml group file.
func lpEditGroupYAML(data []byte, o lpOp) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("not a LuckPerms group file")
	}
	root := doc.Content[0]
	var list *yaml.Node
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "permissions" {
			if root.Content[i+1].Kind != yaml.SequenceNode {
				root.Content[i+1] = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
			}
			list = root.Content[i+1]
		}
	}
	if list == nil {
		if o.Value == nil {
			return data, nil
		}
		list = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "permissions"}, list)
	}
	present := false
	var kept []*yaml.Node
	for _, item := range list.Content {
		if !lpYAMLItemMatches(item, o.Permission) {
			kept = append(kept, item)
			continue
		}
		// keep the first item that already has the wanted value, drop the others
		if o.Value != nil && !present && lpYAMLItemValue(item) == *o.Value {
			present = true
			kept = append(kept, item)
		}
	}
	list.Content = kept
	if o.Value != nil && !present {
		if *o.Value {
			list.Content = append(list.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: o.Permission})
		} else {
			list.Content = append(list.Content, &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{
				{Kind: yaml.ScalarNode, Tag: "!!str", Value: o.Permission},
				{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{
					{Kind: yaml.ScalarNode, Tag: "!!str", Value: "value"},
					{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "false"},
				}},
			}})
		}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	_ = enc.Close()
	out := buf.Bytes()
	// keep the file byte-identical when nothing changed
	var a, b any
	if yaml.Unmarshal(out, &a) == nil && yaml.Unmarshal(data, &b) == nil && fmt.Sprint(a) == fmt.Sprint(b) {
		return data, nil
	}
	return out, nil
}

func lpYAMLAttrs(n *yaml.Node) map[string]any {
	m := map[string]any{}
	_ = n.Decode(&m)
	return m
}

func lpYAMLItemMatches(item *yaml.Node, perm string) bool {
	switch item.Kind {
	case yaml.ScalarNode:
		return strings.EqualFold(item.Value, perm)
	case yaml.MappingNode:
		attrs := lpYAMLAttrs(item)
		if p, ok := attrs["permission"].(string); ok {
			return strings.EqualFold(p, perm) && lpGlobalItem(attrs)
		}
		if len(item.Content) == 2 && strings.EqualFold(item.Content[0].Value, perm) {
			inner := map[string]any{}
			if item.Content[1].Kind == yaml.MappingNode {
				inner = lpYAMLAttrs(item.Content[1])
			}
			return lpGlobalItem(inner)
		}
	}
	return false
}

func lpYAMLItemValue(item *yaml.Node) bool {
	if item.Kind == yaml.ScalarNode {
		return true
	}
	attrs := lpYAMLAttrs(item)
	if _, ok := attrs["permission"]; !ok && len(item.Content) == 2 && item.Content[1].Kind == yaml.MappingNode {
		attrs = lpYAMLAttrs(item.Content[1])
	}
	if v, ok := attrs["value"].(bool); ok {
		return v
	}
	return true
}

// lpEditGroupJSON sets or unsets a global permission in a LuckPerms json group file.
func lpEditGroupJSON(data []byte, o lpOp) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	list, _ := doc["permissions"].([]any)
	present := false
	var kept []any
	for _, item := range list {
		m, ok := item.(map[string]any)
		if ok {
			if p, _ := m["permission"].(string); strings.EqualFold(p, o.Permission) && lpGlobalItem(m) {
				v, isBool := m["value"].(bool)
				if !isBool {
					v = true
				}
				if o.Value != nil && !present && v == *o.Value {
					present = true
					kept = append(kept, item)
				}
				continue
			}
		}
		kept = append(kept, item)
	}
	if o.Value != nil && !present {
		kept = append(kept, map[string]any{"permission": o.Permission, "value": *o.Value})
	}
	if len(kept) == len(list) && (o.Value == nil || present) {
		return data, nil
	}
	if kept == nil {
		kept = []any{}
	}
	doc["permissions"] = kept
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// runLuckPermsCommands runs the console lines of a plan made before ops existed.
func runLuckPermsCommands(ctx context.Context, env *Env, run *StepRun, spec luckPermsStep) (any, error) {
	var done []string
	for i, c := range spec.Commands {
		if err := runLogged(ctx, env, run, run.Step.ServerID, c, "", ""); err != nil {
			if len(done) > 0 {
				return luckPermsStep{Commands: done}, err
			}
			return nil, err
		}
		if i < len(spec.Undo) && !strings.HasSuffix(c, "networksync") {
			done = append(done, spec.Undo[i])
		}
	}
	if len(done) == 0 {
		return nil, nil
	}
	return luckPermsStep{Commands: append(done, "lpv networksync")}, nil
}
