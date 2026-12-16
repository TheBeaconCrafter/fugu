package network

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	"text/template"
)

// Config values and blueprint files are Go text/template templates rendered per server (missingkey=error, no
// functions that reach outside the template except secret):
//
//	{{ .Server.Name }} {{ .Server.ID }} {{ .Server.Port }} {{ .Server.IP }} {{ .Server.Node }} {{ .Server.ProxyName }}
//	{{ .Member.ProxyName }} {{ .Member.Role }} {{ .Member.Software }} {{ .Member.Version }}
//	{{ .Group.Names }} {{ .Group.Vars.motd }} {{ .Vars.motd }}  (merged: set vars, then groups, then server overrides)
//	{{ .Inputs.paperVersion }}  (blueprint inputs at spin-up: string, bool or number; empty elsewhere)
//	{{ secret "forwarding" }}
//
// Helpers: lower, upper, trim, replace, default, join, quote.

// TemplateServer is the server part of template data.
type TemplateServer struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	IP        string `json:"ip"`
	Port      int    `json:"port"`
	Node      string `json:"node"`
	NodeID    uint   `json:"nodeId"`
	ProxyName string `json:"proxyName"`
}

// TemplateMember is the network part of template data.
type TemplateMember struct {
	ProxyName string   `json:"proxyName"`
	Role      string   `json:"role"`
	Software  string   `json:"software"`
	Version   string   `json:"version"`
	Groups    []string `json:"groups"`
}

// TemplateGroup holds the server's groups and their merged variables.
type TemplateGroup struct {
	Names []string          `json:"names"`
	Vars  map[string]string `json:"vars"`
}

// TemplateData is what templates see.
type TemplateData struct {
	Server TemplateServer    `json:"server"`
	Member TemplateMember    `json:"member"`
	Group  TemplateGroup     `json:"group"`
	Vars   map[string]string `json:"vars"`
	// Inputs are the blueprint inputs of a spin-up (blueprint_inputs.go); empty outside spin-up.
	Inputs map[string]any `json:"inputs"`
}

// NewTemplateData builds the data of a member. Variables are merged in order: base (a config set or blueprint),
// then the member's groups (in name order), then server overrides; later wins.
func NewTemplateData(m *MemberView, groups []GroupView, base, server map[string]string) TemplateData {
	d := TemplateData{
		Server: TemplateServer{ID: m.ServerID, Name: m.Name, IP: m.IP, Port: m.Port, Node: m.NodeName, NodeID: m.NodeID, ProxyName: m.ProxyName},
		Member: TemplateMember{ProxyName: m.ProxyName, Role: m.Role, Software: m.Software, Version: m.Version, Groups: append([]string{}, m.Groups...)},
		Group:  TemplateGroup{Names: append([]string{}, m.Groups...), Vars: map[string]string{}},
		Vars:   map[string]string{},
		Inputs: map[string]any{},
	}
	if d.Member.Groups == nil {
		d.Member.Groups = []string{}
		d.Group.Names = []string{}
	}
	sort.Strings(d.Group.Names)
	for k, v := range base {
		d.Vars[k] = v
	}
	byName := map[string]GroupView{}
	for _, g := range groups {
		byName[g.Name] = g
	}
	for _, name := range d.Group.Names {
		for k, v := range byName[name].Vars {
			d.Group.Vars[k] = v
			d.Vars[k] = v
		}
	}
	for k, v := range server {
		d.Group.Vars[k] = v
		d.Vars[k] = v
	}
	return d
}

// Renderer renders templates for one server and remembers the secrets it used (for redaction).
type Renderer struct {
	Data    TemplateData
	Secrets SecretSource
	used    map[string]string
}

// NewRenderer creates a renderer.
func NewRenderer(data TemplateData, secrets SecretSource) *Renderer {
	return &Renderer{Data: data, Secrets: secrets, used: map[string]string{}}
}

func (r *Renderer) funcs() template.FuncMap {
	return template.FuncMap{
		"secret": func(name string) (string, error) {
			if r.Secrets == nil {
				return "", fmt.Errorf("secret %q: no secret store", name)
			}
			v, err := r.Secrets(name)
			if err != nil {
				return "", fmt.Errorf("secret %q: %w", name, err)
			}
			r.used[name] = v
			return v, nil
		},
		"lower":   strings.ToLower,
		"upper":   strings.ToUpper,
		"trim":    strings.TrimSpace,
		"replace": func(old, new, s string) string { return strings.ReplaceAll(s, old, new) },
		"join":    func(sep string, l []string) string { return strings.Join(l, sep) },
		"quote":   func(s string) string { return fmt.Sprintf("%q", s) },
		"default": func(def string, v any) string {
			if s := fmt.Sprint(v); v != nil && s != "" {
				return s
			}
			return def
		},
	}
}

// ParseTemplate checks a template's syntax.
func ParseTemplate(name, text string) error {
	_, err := template.New(name).Option("missingkey=error").Funcs((&Renderer{}).funcs()).Parse(text)
	if err != nil {
		return Invalid("template %s: %s", name, strings.TrimPrefix(err.Error(), "template: "))
	}
	return nil
}

// Render renders a template text. Text without "{{" is returned as is.
func (r *Renderer) Render(name, text string) (string, error) {
	if !strings.Contains(text, "{{") {
		return text, nil
	}
	t, err := template.New(name).Option("missingkey=error").Funcs(r.funcs()).Parse(text)
	if err != nil {
		return "", Invalid("template %s: %s", name, strings.TrimPrefix(err.Error(), "template: "))
	}
	var b bytes.Buffer
	if err := t.Execute(&limitedWriter{w: &b, n: MaxTextFile}, r.Data); err != nil {
		return "", Invalid("template %s: %s", name, strings.TrimPrefix(err.Error(), "template: "))
	}
	return b.String(), nil
}

// RenderValue renders every string inside a patch value.
func (r *Renderer) RenderValue(name string, v any) (any, error) {
	switch t := v.(type) {
	case string:
		return r.Render(name, t)
	case []any:
		out := make([]any, len(t))
		for i := range t {
			x, err := r.RenderValue(name, t[i])
			if err != nil {
				return nil, err
			}
			out[i] = x
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			y, err := r.RenderValue(name, x)
			if err != nil {
				return nil, err
			}
			out[k] = y
		}
		return out, nil
	}
	return v, nil
}

// Redact replaces the values of the secrets used so far with <secret:name>.
func (r *Renderer) Redact(s string) string {
	names := make([]string, 0, len(r.used))
	for n := range r.used {
		names = append(names, n)
	}
	// longest values first so a secret that contains another is replaced whole
	sort.Slice(names, func(i, j int) bool { return len(r.used[names[i]]) > len(r.used[names[j]]) })
	for _, n := range names {
		if v := r.used[n]; len(v) >= 3 {
			s = strings.ReplaceAll(s, v, "<secret:"+n+">")
		}
	}
	return s
}

// UsedSecrets lists the secrets rendered so far.
func (r *Renderer) UsedSecrets() []string {
	out := make([]string, 0, len(r.used))
	for n := range r.used {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

type limitedWriter struct {
	w interface{ Write([]byte) (int, error) }
	n int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if len(p) > l.n {
		return 0, fmt.Errorf("output larger than %d bytes", MaxTextFile)
	}
	l.n -= len(p)
	return l.w.Write(p)
}
