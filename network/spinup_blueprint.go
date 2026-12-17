package network

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
)

// BlueprintSpinUpSpec turns a stored blueprint (blueprint.go) into a spin-up spec:
//
//   - software, Java, memory, groups, node, vars, proxies (proxy.register), try and forced hosts carry over;
//   - temporary.enabled with a duration becomes the default temporary setting of the request;
//   - catalog plugins (modrinth, hangar, github) are resolved to a download URL and checksum now, for the
//     blueprint's software and Minecraft version; artifact and url plugins are used as they are; copy plugins
//     are read from their server into the artifact cache now, checked against their sha256;
//   - files are written as they are (template files are rendered with the new server's data);
//   - config entries become patches, or files for template and raw entries;
//   - the request's inputs are checked against the blueprint's (blueprint_inputs.go) and, with its variables,
//     render the software version and build and the plugin versions now; files and patches get them as
//     {{ .Inputs.x }} and {{ .Vars.x }} when they are rendered for the new server.
func BlueprintSpinUpSpec(ctx context.Context, env *Env, id uint, args SpinUpArgs) (*SpinUpSpec, error) {
	bp, files, err := LoadBlueprint(env.DB, id)
	if err != nil {
		return nil, err
	}
	if bp.Software.Artifact != "" {
		return nil, Invalid("blueprint software is an uploaded jar; spin-up installs software from its download source (give a type and version)")
	}
	inputs, err := ResolveInputs(bp.Inputs, args.Inputs)
	if err != nil {
		return nil, err
	}
	vars := map[string]string{}
	for k, v := range bp.Vars {
		vars[k] = v
	}
	for k, v := range args.Variables {
		vars[k] = v
	}
	if bp.Software.Version, err = renderField("software version", bp.Software.Version, inputs, vars); err != nil {
		return nil, err
	}
	if bp.Software.Build, err = renderField("software build", bp.Software.Build, inputs, vars); err != nil {
		return nil, err
	}
	spec := &SpinUpSpec{
		Software:    SpinUpSoftware{Type: bp.Software.Type, Version: bp.Software.Version, Build: bp.Software.Build},
		Java:        bp.Java,
		Memory:      bp.Memory,
		Proxies:     append([]string{}, bp.Proxy.Register...),
		Groups:      append([]string{}, bp.Groups...),
		Node:        bp.Node,
		Try:         bp.Proxy.Try,
		ForcedHosts: append([]string{}, bp.Proxy.ForcedHosts...),
		Vars:        vars,
		Inputs:      inputs,
		inputNotes:  inputSummary(bp.Inputs, args.Inputs, inputs),
	}
	switch bp.Access.Mode {
	case "":
	case AccessOpen, BlueprintAccessAlways:
		spec.Access = &SpinUpAccess{Mode: AccessOpen, Groups: bp.Access.Groups}
	case AccessPermission:
		spec.Access = &SpinUpAccess{Mode: AccessPermission, Permission: bp.Access.Permission, Groups: bp.Access.Groups}
	case BlueprintAccessBlocked:
		// blocked: the proxy guard default decides, which blocks unless it is open
		spec.Access = &SpinUpAccess{Mode: "default"}
	default:
		return nil, Invalid("blueprint access mode %q cannot be used for spin-up", bp.Access.Mode)
	}
	if bp.Temporary.Enabled {
		t := &SpinUpTemporary{TeardownWhenEmptyMinutes: bp.Temporary.TeardownWhenEmptyMinutes}
		if bp.Temporary.Duration != "" {
			d, err := time.ParseDuration(bp.Temporary.Duration)
			if err != nil || d <= 0 {
				return nil, Invalid("blueprint temporary duration %q is not a duration like 2h", bp.Temporary.Duration)
			}
			t.Minutes = int((d + time.Minute - 1) / time.Minute)
		}
		// enabled without a duration or empty timeout tears nothing down
		if t.Minutes > 0 || t.TeardownWhenEmptyMinutes > 0 {
			spec.Temporary = t
		}
	}
	for i, p := range bp.Plugins {
		if p.Version, err = renderField(fmt.Sprintf("plugin %d version", i+1), p.Version, inputs, vars); err != nil {
			return nil, err
		}
		if p.Version != "" && p.Version != "latest" && (!reVersionValue.MatchString(p.Version) || strings.Contains(p.Version, "..")) {
			return nil, Invalid("blueprint plugin %d: %q is not a version", i+1, p.Version)
		}
		if p, err = resolveAutoPlugin(env.DB, p, firstNonEmpty(bp.Software.Type, SoftwarePaper)); err != nil {
			return nil, fmt.Errorf("blueprint plugin %d (%s): %w", i+1, firstNonEmpty(p.Name, p.ID), err)
		}
		sp, err := blueprintPlugin(ctx, env, bp, p)
		if err != nil {
			return nil, fmt.Errorf("blueprint plugin %d (%s): %w", i+1, firstNonEmpty(p.Name, p.ID, p.URL, p.SHA256), err)
		}
		spec.Plugins = append(spec.Plugins, sp)
	}
	for _, f := range files {
		if !utf8.Valid(f.Content) {
			if f.Template {
				return nil, Invalid("blueprint file %s is a template but not text", f.Path)
			}
			return nil, Invalid("blueprint file %s is binary; spin-up writes text files only (store jars as plugins)", f.Path)
		}
		spec.Files = append(spec.Files, SpinUpFile{Path: f.Path, Content: string(f.Content), Template: f.Template})
	}
	for _, c := range bp.Config {
		switch {
		case c.Template != "":
			spec.Files = append(spec.Files, SpinUpFile{Path: c.Path, Content: c.Template, Template: true})
		case c.Raw != "":
			spec.Files = append(spec.Files, SpinUpFile{Path: c.Path, Content: c.Raw})
		case len(c.Patches) > 0:
			spec.Patches = append(spec.Patches, SpinUpPatch{Path: c.Path, Format: c.Format, Patches: c.Patches})
		}
	}
	return spec, nil
}

func blueprintPlugin(ctx context.Context, env *Env, bp *BlueprintSpec, p BlueprintPlugin) (SpinUpPlugin, error) {
	switch p.Source {
	case PluginSourceArtifact:
		return SpinUpPlugin{SHA256: p.SHA256, File: pluginJarName(p)}, nil
	case PluginSourceURL:
		return SpinUpPlugin{URL: p.URL, SHA256: p.SHA256, File: pluginJarName(p)}, nil
	case PluginSourceModrinth, PluginSourceHangar, PluginSourceGitHub, PluginSourceInfernalSuite:
		mc := bp.Software.Version
		if mc == "latest" {
			mc = ""
		}
		v, err := CatalogFor(env).ResolvePluginVersion(ctx, p.Source, p.ID, p.Version,
			PluginQuery{Platform: firstNonEmpty(bp.Software.Type, SoftwarePaper), MC: mc, Asset: p.Asset, Prerelease: p.Prerelease})
		if err != nil {
			return SpinUpPlugin{}, err
		}
		if v.URL == "" {
			return SpinUpPlugin{}, Invalid("the catalog has no download for version %s", v.Version)
		}
		file := v.FileName
		if file == "" || strings.Contains(file, "/") || !strings.HasSuffix(file, ".jar") {
			file = ""
		}
		return SpinUpPlugin{URL: v.URL, SHA256: v.SHA256, File: file}, nil
	case PluginSourceCopy:
		return copyPluginToCache(ctx, env, p)
	}
	return SpinUpPlugin{}, Invalid("unknown plugin source %q", p.Source)
}

// copyPluginToCache reads a copy plugin's jar from its server into the artifact cache, checking its pinned sha256.
func copyPluginToCache(ctx context.Context, env *Env, p BlueprintPlugin) (SpinUpPlugin, error) {
	r, _, err := env.Files.Open(ctx, p.From, p.File)
	if err != nil {
		return SpinUpPlugin{}, fmt.Errorf("reading %s on %s: %w", p.File, p.From, err)
	}
	defer r.Close()
	h := sha256.New()
	a, err := ArtifactsFor(env).Put(io.TeeReader(r, h), ArtifactMeta{Name: p.Name, Version: p.Version, Source: "server",
		SourceRef: p.From + ":" + p.File, FileName: path.Base(p.File)}, Checksums{})
	if err != nil {
		return SpinUpPlugin{}, err
	}
	if sum := hex.EncodeToString(h.Sum(nil)); p.SHA256 != "" && sum != p.SHA256 {
		return SpinUpPlugin{}, Invalid("%s on %s changed since the blueprint was saved (sha256 %s, expected %s)", p.File, p.From, sum[:12], p.SHA256[:12])
	}
	return SpinUpPlugin{SHA256: a.SHA256, File: path.Base(p.File)}, nil
}

func pluginJarName(p BlueprintPlugin) string {
	if p.File != "" {
		if b := path.Base(p.File); strings.HasSuffix(b, ".jar") {
			return b
		}
	}
	if p.URL != "" {
		if b := path.Base(strings.SplitN(p.URL, "?", 2)[0]); strings.HasSuffix(b, ".jar") && !strings.ContainsAny(b, "/\\") {
			return b
		}
	}
	if p.Name != "" && p.Version != "" {
		name := strings.Map(func(r rune) rune {
			if r == '/' || r == '\\' || r == ' ' {
				return '-'
			}
			return r
		}, p.Name+"-"+p.Version)
		return name + ".jar"
	}
	return ""
}

// secretPlaceholder stands for a secret in rendered spin-up content. Plans and jobs keep the placeholder; the
// files step puts the secret's value in when it writes the file (resolveSecretPlaceholders).
func secretPlaceholder(name string) string { return "${fugu-secret:" + name + "}" }

var reSecretPlaceholder = regexp.MustCompile(`\$\{fugu-secret:([A-Za-z0-9_.-]+)\}`)

// resolveSecretText replaces the secret placeholders of a text with the secrets' values.
func resolveSecretText(db *gorm.DB, s string) (string, error) {
	var firstErr error
	out := reSecretPlaceholder.ReplaceAllStringFunc(s, func(m string) string {
		name := reSecretPlaceholder.FindStringSubmatch(m)[1]
		v, err := GetSecret(db, name)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("secret %q: %w", name, err)
			}
			return m
		}
		return v
	})
	return out, firstErr
}

// resolveSecretPlaceholders replaces the placeholders in a patch value (strings, lists and maps).
func resolveSecretPlaceholders(db *gorm.DB, v any) (any, error) {
	switch x := v.(type) {
	case string:
		return resolveSecretText(db, x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			r, err := resolveSecretPlaceholders(db, e)
			if err != nil {
				return nil, err
			}
			out[i] = r
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			r, err := resolveSecretPlaceholders(db, e)
			if err != nil {
				return nil, err
			}
			out[k] = r
		}
		return out, nil
	}
	return v, nil
}

// renderSpinUpTemplates renders template files and patch values of a resolved spin-up with the new server's
// data. Secrets must exist but are not rendered: the content is kept in the plan and the job, so they become
// placeholders that the files step resolves when it writes the files.
func renderSpinUpTemplates(r *spinUpResolved, db *gorm.DB) error {
	needs := false
	for _, f := range r.spec.Files {
		needs = needs || f.Template
	}
	for _, p := range r.spec.Patches {
		for _, x := range p.Patches {
			if s, ok := x.Value.(string); ok && strings.Contains(s, "{{") {
				needs = true
			}
		}
	}
	if !needs {
		return nil
	}
	name := r.req.Name
	display := firstNonEmpty(r.req.Display, name)
	data := TemplateData{
		Server: TemplateServer{Name: display, IP: r.ip, Port: r.port, ProxyName: name},
		Member: TemplateMember{ProxyName: name, Role: RoleBackend, Software: r.spec.Software.Type, Version: r.spec.Software.Version, Groups: append([]string{}, r.groups...)},
		Group:  TemplateGroup{Names: append([]string{}, r.groups...), Vars: map[string]string{}},
		Vars:   map[string]string{},
	}
	if r.node != nil {
		data.Server.Node, data.Server.NodeID = r.node.Name, r.node.ID
	}
	for k, v := range r.spec.Vars {
		data.Vars[k] = v
	}
	data.Inputs = map[string]any{}
	for k, v := range r.spec.Inputs {
		data.Inputs[k] = v
	}
	rd := NewRenderer(data, func(n string) (string, error) {
		if db == nil {
			return "", fmt.Errorf("spin-up templates cannot use secrets here")
		}
		if _, err := GetSecret(db, n); err != nil {
			if errors.Is(err, ErrSecretNotFound) {
				return "", fmt.Errorf("secret %q is not set (PUT /api/network/secrets/%s)", n, n)
			}
			return "", err
		}
		return secretPlaceholder(n), nil
	})
	for i, f := range r.spec.Files {
		if !f.Template {
			continue
		}
		out, err := rd.Render(f.Path, f.Content)
		if err != nil {
			return err
		}
		r.spec.Files[i] = SpinUpFile{Path: f.Path, Content: out}
	}
	for i, p := range r.spec.Patches {
		patches := make([]Patch, len(p.Patches))
		for j, x := range p.Patches {
			v, err := rd.RenderValue(p.Path, x.Value)
			if err != nil {
				return err
			}
			x.Value = v
			patches[j] = x
		}
		r.spec.Patches[i].Patches = patches
	}
	return nil
}
