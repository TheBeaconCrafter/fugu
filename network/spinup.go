package network

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"go.yaml.in/yaml/v3"
	"gorm.io/gorm"
)

// Spin-up: create a server from a blueprint (or an inline spec), install it, configure proxy forwarding, start
// it, register it on the proxies and apply its access rule (docs/features/network.md, Spin-up). Every part is a
// plan step; rolling a spin-up back tears the server down again.

// SpinUpSoftware picks the server software.
type SpinUpSoftware struct {
	// Type is paper (default), purpur, folia, vanilla or fabric.
	Type    string `json:"type" yaml:"type"`
	Version string `json:"version" yaml:"version"`
	// Build is a PaperMC build number or "latest" (Paper and Folia only).
	Build string `json:"build,omitempty" yaml:"build,omitempty"`
}

// SpinUpPlugin is a plugin jar written into plugins/.
type SpinUpPlugin struct {
	// SHA256 of an artifact in the panel cache, or the expected checksum of URL.
	SHA256 string `json:"sha256,omitempty" yaml:"sha256,omitempty"`
	URL    string `json:"url,omitempty" yaml:"url,omitempty"`
	// File is the file name in plugins/ (default: the URL's last segment, or <sha256>.jar).
	File string `json:"file,omitempty" yaml:"file,omitempty"`
}

// SpinUpFile is a file written into the new server.
type SpinUpFile struct {
	Path    string `json:"path" yaml:"path"`
	Content string `json:"content" yaml:"content"`
	// Template renders Content with the new server's template data first (see template.go). Secrets stay
	// placeholders in plans and jobs and are put in when the file is written.
	Template bool `json:"template,omitempty" yaml:"template,omitempty"`
}

// SpinUpPatch patches a config file of the new server after install.
type SpinUpPatch struct {
	Path    string  `json:"path" yaml:"path"`
	Format  string  `json:"format,omitempty" yaml:"format,omitempty"`
	Patches []Patch `json:"patches" yaml:"patches"`
}

// SpinUpSpec is what a new server consists of: an inline blueprint.
type SpinUpSpec struct {
	Software SpinUpSoftware `json:"software" yaml:"software"`
	// Java is the Java major version (default: derived from the Minecraft version).
	Java   int    `json:"java,omitempty" yaml:"java,omitempty"`
	Memory int    `json:"memory,omitempty" yaml:"memory,omitempty"`
	MOTD   string `json:"motd,omitempty" yaml:"motd,omitempty"`
	// MaxPlayers sets max-players in server.properties (default 50).
	MaxPlayers int            `json:"maxPlayers,omitempty" yaml:"maxPlayers,omitempty"`
	Plugins    []SpinUpPlugin `json:"plugins,omitempty" yaml:"plugins,omitempty"`
	Files      []SpinUpFile   `json:"files,omitempty" yaml:"files,omitempty"`
	Patches    []SpinUpPatch  `json:"patches,omitempty" yaml:"patches,omitempty"`
	// Defaults a blueprint gives; the request overrides them.
	Proxies []string      `json:"proxies,omitempty" yaml:"proxies,omitempty"`
	Access  *SpinUpAccess `json:"access,omitempty" yaml:"access,omitempty"`
	Groups  []string      `json:"groups,omitempty" yaml:"groups,omitempty"`
	Node    string        `json:"node,omitempty" yaml:"node,omitempty"`
	// Try, ForcedHosts and Temporary are blueprint defaults for the request fields of the same name.
	Try         bool             `json:"try,omitempty" yaml:"try,omitempty"`
	ForcedHosts []string         `json:"forcedHosts,omitempty" yaml:"forcedHosts,omitempty"`
	Temporary   *SpinUpTemporary `json:"temporary,omitempty" yaml:"temporary,omitempty"`
	// Vars are the template variables of template files and patch values.
	Vars map[string]string `json:"vars,omitempty" yaml:"vars,omitempty"`
	// Inputs are the resolved blueprint inputs ({{ .Inputs.name }}); set from the blueprint, never from a request.
	Inputs map[string]any `json:"-" yaml:"-"`
	// inputNotes describe the resolved inputs for the plan.
	inputNotes []string
}

// SpinUpAccess is the access rule of the new server.
type SpinUpAccess struct {
	// Mode is open, permission or default.
	Mode       string   `json:"mode" yaml:"mode"`
	Permission string   `json:"permission,omitempty" yaml:"permission,omitempty"`
	Groups     []string `json:"groups,omitempty" yaml:"groups,omitempty"`
}

// SpinUpTemporary makes the server temporary: a lifetime (Minutes or Until), an empty timeout
// (TeardownWhenEmptyMinutes) or both; at least one is required. Preset (a TemporaryPreset id) fills the values
// that are not given.
type SpinUpTemporary struct {
	// Minutes from the start of the job, or Until (RFC 3339). Zero for both: only TeardownWhenEmptyMinutes.
	Minutes                  int        `json:"minutes,omitempty"`
	Until                    *time.Time `json:"until,omitempty"`
	TeardownWhenEmptyMinutes int        `json:"teardownWhenEmptyMinutes,omitempty"`
	Preset                   string     `json:"preset,omitempty"`
}

// SpinUpRequest is the request of the spinup action and of POST /api/network/servers.
type SpinUpRequest struct {
	// Name is the proxy name ([a-z0-9_-]); the server's display name defaults to it.
	Name    string `json:"name"`
	Display string `json:"display,omitempty"`
	// Node is a node id or name; default the node of the first proxy.
	Node string `json:"node,omitempty"`
	// Port defaults to the first free port of panel.network.portRange.
	Port        int         `json:"port,omitempty"`
	BlueprintID *uint       `json:"blueprintId,omitempty"`
	Spec        *SpinUpSpec `json:"spec,omitempty"`
	// Proxies to register on (server ids or names); default all proxies. Register false registers nowhere.
	Proxies  []string `json:"proxies,omitempty"`
	Register *bool    `json:"register,omitempty"`
	// Try appends the server to the proxies' try list; ForcedHosts maps hosts to it.
	Try         bool     `json:"try,omitempty"`
	ForcedHosts []string `json:"forcedHosts,omitempty"`
	// RestartProxies is none (default), restart or when-empty, for proxies that cannot register at runtime.
	RestartProxies string           `json:"restartProxies,omitempty"`
	Access         *SpinUpAccess    `json:"access,omitempty"`
	Groups         []string         `json:"groups,omitempty"`
	Temporary      *SpinUpTemporary `json:"temporary,omitempty"`
	// Inputs fill the blueprint's declared inputs (name -> string, bool or number); unknown names, missing
	// required inputs and invalid values are refused. Needs blueprintId.
	Inputs map[string]any `json:"inputs,omitempty"`
	// Variables are free-form template variables ({{ .Vars.key }}), merged over the blueprint's and the spec's
	// vars. Strings only, size-limited, never executed (blueprint_inputs.go).
	Variables map[string]string `json:"variables,omitempty"`
}

// LoadSpinUpBlueprint loads a stored blueprint as a spin-up spec (spinup_blueprint.go; replaced in tests).
var LoadSpinUpBlueprint = BlueprintSpinUpSpec

// pluginClient downloads plugin URLs.
var pluginClient = &http.Client{Timeout: 5 * time.Minute}

// spinUpResolved is the request with defaults filled in, as plan steps need it.
type spinUpResolved struct {
	req     SpinUpRequest
	spec    SpinUpSpec
	node    *models.Node
	port    int
	ip      string
	proxies []ProxyView
	access  *SpinUpAccess
	groups  []string
}

func mergeSpec(base *SpinUpSpec, over *SpinUpSpec) SpinUpSpec {
	out := SpinUpSpec{}
	if base != nil {
		out = *base
	}
	if over == nil {
		return out
	}
	if over.Software.Type != "" {
		out.Software = over.Software
	}
	if over.Java != 0 {
		out.Java = over.Java
	}
	if over.Memory != 0 {
		out.Memory = over.Memory
	}
	if over.MOTD != "" {
		out.MOTD = over.MOTD
	}
	if over.MaxPlayers != 0 {
		out.MaxPlayers = over.MaxPlayers
	}
	out.Plugins = append(out.Plugins, over.Plugins...)
	out.Files = append(out.Files, over.Files...)
	out.Patches = append(out.Patches, over.Patches...)
	if len(over.Proxies) > 0 {
		out.Proxies = over.Proxies
	}
	if over.Access != nil {
		out.Access = over.Access
	}
	if len(over.Groups) > 0 {
		out.Groups = over.Groups
	}
	if over.Node != "" {
		out.Node = over.Node
	}
	if over.Try {
		out.Try = true
	}
	if len(over.ForcedHosts) > 0 {
		out.ForcedHosts = over.ForcedHosts
	}
	if over.Temporary != nil {
		out.Temporary = over.Temporary
	}
	if len(over.Vars) > 0 {
		vars := map[string]string{}
		for k, v := range out.Vars {
			vars[k] = v
		}
		for k, v := range over.Vars {
			vars[k] = v
		}
		out.Vars = vars
	}
	return out
}

// defaultJava picks the Java version a Minecraft version needs.
func defaultJava(version string) int {
	if version == "" || version == "latest" {
		return 25
	}
	parts := strings.Split(version, ".")
	major, _ := strconv.Atoi(parts[0])
	if major >= 26 {
		return 25
	}
	if major != 1 || len(parts) < 2 {
		return 21
	}
	minor, _ := strconv.Atoi(parts[1])
	patch := 0
	if len(parts) > 2 {
		patch, _ = strconv.Atoi(parts[2])
	}
	switch {
	case minor >= 21 || (minor == 20 && patch >= 5):
		return 21
	case minor >= 18:
		return 17
	case minor == 17:
		return 16
	default:
		return 8
	}
}

func findNode(db *gorm.DB, ref string) (*models.Node, error) {
	nodes, err := (&services.Node{DB: db}).GetAll()
	if err != nil {
		return nil, err
	}
	for _, n := range nodes {
		if strconv.FormatUint(uint64(n.ID), 10) == ref || strings.EqualFold(n.Name, ref) || (n.Nickname != "" && strings.EqualFold(n.Nickname, ref)) {
			return n, nil
		}
	}
	if ref == "" && len(nodes) > 0 {
		return nodes[0], nil
	}
	return nil, ErrNodeNotFound
}

func memberNode(inv *Inventory, serverID string) (uint, bool) {
	for _, m := range inv.Members {
		if m.ServerID == serverID {
			return m.NodeID, true
		}
	}
	return 0, false
}

func (s *spinUpResolved) proxyNode(inv *Inventory, p ProxyView) uint {
	n, _ := memberNode(inv, p.ServerID)
	return n
}

func resolveSpinUp(ctx context.Context, env *Env, inv *Inventory, req SpinUpRequest) (*spinUpResolved, []string, error) {
	var warnings []string
	r := &spinUpResolved{req: req}
	req.Name = strings.TrimSpace(req.Name)
	r.req.Name = req.Name
	if !proxyNamePattern.MatchString(req.Name) {
		return nil, nil, Invalid("name must be 1-64 characters of a-z, 0-9, _ and -")
	}
	if err := ValidateVariables(req.Variables); err != nil {
		return nil, nil, err
	}
	var base *SpinUpSpec
	if req.BlueprintID != nil {
		b, err := LoadSpinUpBlueprint(ctx, env, *req.BlueprintID, SpinUpArgs{Inputs: req.Inputs, Variables: req.Variables})
		if err != nil {
			return nil, nil, err
		}
		base = b
	} else if req.Spec == nil {
		return nil, nil, Invalid("give a blueprintId or a spec")
	} else if len(req.Inputs) > 0 {
		return nil, nil, Invalid("inputs need a blueprintId (use variables with an inline spec)")
	}
	r.spec = mergeSpec(base, req.Spec)
	if base != nil {
		r.spec.Inputs, r.spec.inputNotes = base.Inputs, base.inputNotes
	}
	if len(req.Variables) > 0 {
		vars := map[string]string{}
		for k, v := range r.spec.Vars {
			vars[k] = v
		}
		for k, v := range req.Variables {
			vars[k] = v
		}
		r.spec.Vars = vars
	}
	// blueprint defaults for request fields
	if !req.Try && r.spec.Try {
		req.Try, r.req.Try = true, true
	}
	if len(req.ForcedHosts) == 0 && len(r.spec.ForcedHosts) > 0 {
		req.ForcedHosts, r.req.ForcedHosts = r.spec.ForcedHosts, r.spec.ForcedHosts
	}
	if req.Temporary == nil && r.spec.Temporary != nil {
		req.Temporary, r.req.Temporary = r.spec.Temporary, r.spec.Temporary
	}
	if r.req.Temporary != nil {
		t := *r.req.Temporary
		if err := t.resolve(); err != nil {
			return nil, nil, err
		}
		req.Temporary, r.req.Temporary = &t, &t
	}
	sw := &r.spec.Software
	sw.Type = strings.ToLower(sw.Type)
	if sw.Type == "" {
		sw.Type = SoftwarePaper
	}
	switch sw.Type {
	case SoftwarePaper, SoftwareFolia, SoftwarePurpur, SoftwareVanilla, SoftwareFabric:
	default:
		return nil, nil, Invalid("software %q cannot be spun up (paper, folia, purpur, vanilla or fabric)", sw.Type)
	}
	if sw.Version == "" {
		sw.Version = "latest"
	}
	if sw.Build == "" {
		sw.Build = "latest"
	}
	if (sw.Type == SoftwarePaper || sw.Type == SoftwareFolia) && (sw.Version == "latest" || sw.Build == "latest") {
		// pin "latest" to a concrete stable build now: the installer's "latest" would take the newest build of the
		// newest version, an alpha for weeks after a Minecraft release, and the plan would not say what it installs
		latestVersion := sw.Version == "latest"
		if b, err := CatalogFor(env).ResolveBuild(ctx, sw.Type, sw.Version, sw.Build); err == nil {
			sw.Version, sw.Build = b.Version, b.Build
			if !IsStableChannel(b.Channel) {
				warnings = append(warnings, fmt.Sprintf("%s %s has no stable build yet; build %s is %s", sw.Type, b.Version, b.Build, b.Channel))
			}
		} else if latestVersion {
			// an explicitly chosen version keeps "latest" as its build without a warning; only "latest" can land on
			// a Minecraft version that has no stable build yet
			warnings = append(warnings, fmt.Sprintf("could not look up the newest stable %s build (%s); the installer picks the newest build", sw.Type, err))
		}
	}
	if (sw.Type == SoftwarePurpur || sw.Type == SoftwareFabric) && sw.Version == "latest" {
		return nil, nil, Invalid("%s needs an explicit Minecraft version", sw.Type)
	}
	if sw.Type == SoftwareFabric && strings.Count(sw.Build, "/") != 1 {
		return nil, nil, Invalid("fabric needs build \"<loader>/<installer>\", like 0.16.10/1.0.1")
	}
	for _, part := range []string{sw.Version, sw.Build} {
		if strings.ContainsAny(part, " ?#\\\"'") || strings.Contains(part, "..") {
			return nil, nil, Invalid("invalid version or build %q", part)
		}
	}
	if r.spec.Java == 0 {
		r.spec.Java = defaultJava(sw.Version)
	}
	if r.spec.Memory == 0 {
		r.spec.Memory = 2048
	}
	if r.spec.Memory < 256 || r.spec.Memory > 262144 {
		return nil, nil, Invalid("memory must be between 256 and 262144 MB")
	}
	if r.spec.MaxPlayers == 0 {
		r.spec.MaxPlayers = 50
	}
	for _, f := range r.spec.Files {
		if _, err := CleanPath(f.Path); err != nil {
			return nil, nil, Invalid("invalid file path %q", f.Path)
		}
	}
	for _, p := range r.spec.Patches {
		if _, err := CleanPath(p.Path); err != nil {
			return nil, nil, Invalid("invalid patch path %q", p.Path)
		}
	}
	for _, p := range r.spec.Plugins {
		if p.URL == "" && p.SHA256 == "" {
			return nil, nil, Invalid("a plugin needs a url or a sha256")
		}
		if p.URL != "" && !strings.HasPrefix(p.URL, "https://") && !strings.HasPrefix(p.URL, "http://") {
			return nil, nil, Invalid("plugin url must be http(s)")
		}
		if p.File != "" && (strings.Contains(p.File, "/") || !strings.HasSuffix(p.File, ".jar")) {
			return nil, nil, Invalid("plugin file %q must be a .jar name without folders", p.File)
		}
	}

	// the name must be free
	for _, m := range inv.Members {
		if strings.EqualFold(m.ProxyName, req.Name) || strings.EqualFold(m.Name, req.Name) {
			return nil, nil, Invalid("%s is already used by server %s", req.Name, m.ServerID)
		}
	}
	for _, p := range inv.Proxies {
		for _, e := range p.Servers {
			if strings.EqualFold(e.Name, req.Name) {
				return nil, nil, Invalid("%s is already in the server list of %s", req.Name, p.Name)
			}
		}
	}
	var count int64
	env.DB.Model(&models.NetworkMember{}).Where("proxy_name = ?", req.Name).Count(&count)
	if count > 0 {
		return nil, nil, Invalid("%s is already used by a network member", req.Name)
	}

	// proxies
	register := req.Register == nil || *req.Register
	if register {
		refs := req.Proxies
		if len(refs) == 0 {
			refs = r.spec.Proxies
		}
		ps, err := pickProxies(inv, refs, nil)
		if err != nil {
			return nil, nil, err
		}
		r.proxies = ps
		if len(ps) == 0 {
			warnings = append(warnings, "there is no proxy: the server is created standalone")
		}
	}
	switch req.RestartProxies {
	case "", "none", "restart", "when-empty":
	default:
		return nil, nil, Invalid("restartProxies must be none, restart or when-empty")
	}
	for _, h := range req.ForcedHosts {
		if h == "" || strings.ContainsAny(h, " \"'\t/") {
			return nil, nil, Invalid("invalid forced host %q", h)
		}
	}

	// node
	nodeRef := req.Node
	if nodeRef == "" {
		nodeRef = r.spec.Node
	}
	if nodeRef == "" && len(r.proxies) > 0 {
		if n, ok := memberNode(inv, r.proxies[0].ServerID); ok {
			nodeRef = strconv.FormatUint(uint64(n), 10)
		}
	}
	node, err := findNode(env.DB, nodeRef)
	if err != nil {
		return nil, nil, err
	}
	r.node = node

	// port
	used, err := usedPorts(ctx, env, inv, node.ID)
	if err != nil {
		return nil, nil, err
	}
	if req.Port != 0 {
		if req.Port < 1024 || req.Port > 65535 {
			return nil, nil, Invalid("port must be between 1024 and 65535")
		}
		if used[req.Port] {
			return nil, nil, Invalid("port %d is already used on %s", req.Port, node.Name)
		}
		r.port = req.Port
	} else {
		free, err := FreePorts(ctx, env, inv, node.ID, 1)
		if err != nil {
			return nil, nil, err
		}
		if len(free.Ports) == 0 {
			return nil, nil, Invalid("no free port in %s on %s", free.Range, node.Name)
		}
		r.port = free.Ports[0]
	}

	// bind to loopback when every proxy runs on the same node
	r.ip = "127.0.0.1"
	for _, p := range r.proxies {
		if r.proxyNode(inv, p) != node.ID {
			r.ip = "0.0.0.0"
		}
	}
	if len(r.proxies) == 0 {
		r.ip = "0.0.0.0"
	}

	r.access = req.Access
	if r.access == nil {
		r.access = r.spec.Access
	}
	r.groups = req.Groups
	if len(r.groups) == 0 {
		r.groups = r.spec.Groups
	}
	for _, g := range r.groups {
		if !proxyNamePattern.MatchString(g) {
			return nil, nil, Invalid("invalid group name %q", g)
		}
	}
	if err := renderSpinUpTemplates(r, env.DB); err != nil {
		return nil, nil, err
	}
	return r, warnings, nil
}

// buildDefinition generates the server definition of a spin-up.
func buildDefinition(r *spinUpResolved, display string) pufferpanel.Server {
	sw := r.spec.Software
	str := func(v any, disp string) pufferpanel.Variable {
		return pufferpanel.Variable{Type: pufferpanel.Type{Type: "string"}, Value: v, Display: disp, Required: true}
	}
	integer := func(v any, disp string) pufferpanel.Variable {
		return pufferpanel.Variable{Type: pufferpanel.Type{Type: "integer"}, Value: v, Display: disp, Required: true}
	}
	vars := map[string]pufferpanel.Variable{
		"version":     str(sw.Version, "Version"),
		"memory":      integer(r.spec.Memory, "Memory (MB)"),
		"ip":          str(r.ip, "IP"),
		"port":        integer(r.port, "Port"),
		"javaversion": str(strconv.Itoa(r.spec.Java), "Java Version"),
		"motd":        str(r.motd(), "MOTD"),
		"eula":        {Type: pufferpanel.Type{Type: "boolean"}, Value: true, Display: "EULA Agreement", Required: true},
	}
	op := func(m map[string]any) pufferpanel.ConditionalMetadataType {
		t := m["type"].(string)
		delete(m, "type")
		return pufferpanel.ConditionalMetadataType{MetadataType: pufferpanel.MetadataType{Type: t, Metadata: m}}
	}
	jar := "server.jar"
	install := []pufferpanel.ConditionalMetadataType{op(map[string]any{"type": "javadl", "version": "${javaversion}"})}
	switch sw.Type {
	case SoftwarePaper, SoftwareFolia:
		vars["build"] = str(sw.Build, "Build")
		install = append(install, op(map[string]any{"type": "paperdl", "project": sw.Type, "minecraftVersion": "${version}", "build": "${build}", "target": jar}))
	case SoftwareVanilla:
		install = append(install, op(map[string]any{"type": "mojangdl", "version": "${version}", "target": jar}))
	case SoftwarePurpur, SoftwareFabric:
		// the panel downloads the jar in the files step (the download operation names files after the response)
		vars["build"] = str(sw.Build, "Build")
	}
	install = append(install,
		op(map[string]any{"type": "writefile", "target": "eula.txt", "text": "eula=${eula}\n"}),
		op(map[string]any{"type": "writefile", "target": "server.properties", "text": fmt.Sprintf(
			"server-ip=${ip}\nserver-port=${port}\nmotd=${motd}\nonline-mode=%t\nmax-players=%d\nenable-query=false\n",
			len(r.proxies) == 0, r.spec.MaxPlayers)}),
	)
	return pufferpanel.Server{
		Type:           pufferpanel.Type{Type: "minecraft-java"},
		Display:        display,
		Variables:      vars,
		Installation:   install,
		Uninstallation: []pufferpanel.ConditionalMetadataType{},
		Execution: pufferpanel.Execution{
			Command:     "java${javaversion} -Xmx${memory}M -Xms${memory}M -jar " + jar + " nogui",
			StopCommand: "stop",
			PreExecution: []pufferpanel.ConditionalMetadataType{
				op(map[string]any{"type": "javadl", "version": "${javaversion}"}),
			},
		},
		Environment:           pufferpanel.MetadataType{Type: "host", Metadata: map[string]any{}},
		SupportedEnvironments: []pufferpanel.MetadataType{{Type: "host", Metadata: map[string]any{}}},
		Requirements:          pufferpanel.Requirements{OS: "linux"},
		Stats:                 pufferpanel.MetadataType{Type: "jcmd", Metadata: map[string]any{}},
		Query:                 pufferpanel.MetadataType{Type: "minecraft", Metadata: map[string]any{}},
	}
}

// jarURL is the server jar the panel downloads for software without an install operation.
func jarURL(sw SpinUpSoftware) string {
	switch sw.Type {
	case SoftwarePurpur:
		return "https://api.purpurmc.org/v2/purpur/" + sw.Version + "/" + sw.Build + "/download"
	case SoftwareFabric:
		return "https://meta.fabricmc.net/v2/versions/loader/" + sw.Version + "/" + sw.Build + "/server/jar"
	}
	return ""
}

// canonicalDefinition marshals a definition with sorted keys (MetadataType marshals its map in random order).
func canonicalDefinition(def pufferpanel.Server) (json.RawMessage, []byte, error) {
	raw, err := json.Marshal(&def)
	if err != nil {
		return nil, nil, err
	}
	var tree any
	if err := json.Unmarshal(raw, &tree); err != nil {
		return nil, nil, err
	}
	compact, err := json.Marshal(tree)
	if err != nil {
		return nil, nil, err
	}
	indented, err := json.MarshalIndent(tree, "", "  ")
	return compact, indented, err
}

func (r *spinUpResolved) motd() string {
	if r.spec.MOTD != "" {
		return r.spec.MOTD
	}
	if r.req.Display != "" {
		return r.req.Display
	}
	return r.req.Name
}

// Step specs.

type createStep struct {
	Name    string `json:"name"`
	Display string `json:"display"`
	NodeID  uint   `json:"nodeId"`
	Port    int    `json:"port"`
	// Definition is the server definition as canonical JSON (sorted keys, so plan hashes are stable).
	Definition json.RawMessage  `json:"definition"`
	Temporary  *SpinUpTemporary `json:"temporary,omitempty"`
	Blueprint  *uint            `json:"blueprintId,omitempty"`
	// Inputs and Variables are stored on the member (spin_up_args).
	Inputs    map[string]any    `json:"inputs,omitempty"`
	Variables map[string]string `json:"variables,omitempty"`
}

type createUndo struct {
	ServerID string `json:"serverId"`
}

type installStep struct {
	Name string `json:"name"`
}

type filesStep struct {
	Name string `json:"name"`
	// JarURL is downloaded by the panel to server.jar (Purpur, Fabric).
	JarURL  string         `json:"jarUrl,omitempty"`
	Plugins []SpinUpPlugin `json:"plugins,omitempty"`
	Files   []SpinUpFile   `json:"files,omitempty"`
	Patches []SpinUpPatch  `json:"patches,omitempty"`
}

type forwardingStep struct {
	Name string `json:"name"`
	// Mode is modern, legacy, bungeeguard or none; ProxyID is where the forwarding secret is read.
	Mode     string `json:"mode"`
	ProxyID  string `json:"proxyId,omitempty"`
	Software string `json:"software"`
}

type startStep struct {
	Name string `json:"name"`
}

type registerStep struct {
	Name        string   `json:"name"`
	Address     string   `json:"address"`
	Software    string   `json:"software"`
	Try         bool     `json:"try,omitempty"`
	ForcedHosts []string `json:"forcedHosts,omitempty"`
	Runtime     bool     `json:"runtime"`
	Restart     string   `json:"restart,omitempty"`
}

type registerUndo struct {
	Name     string `json:"name"`
	Software string `json:"software"`
	Runtime  bool   `json:"runtime"`
}

type groupsStep struct {
	Name   string   `json:"name"`
	Groups []string `json:"groups"`
}

type groupsUndo struct {
	ServerID string   `json:"serverId"`
	Groups   []string `json:"groups"`
	Created  []string `json:"created,omitempty"`
}

func kindData(kind string, spec any) map[string]any {
	return map[string]any{"kind": kind, "spec": spec}
}

// spinUp is the spinup action.
type spinUp struct{}

func (spinUp) Name() string { return "spinup" }

func (spinUp) Plan(ctx context.Context, env *Env, raw json.RawMessage) (*Plan, error) {
	var req SpinUpRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, Invalid("invalid request: %s", err.Error())
	}
	inv, err := BuildInventory(ctx, env)
	if err != nil {
		return nil, err
	}
	r, warnings, err := resolveSpinUp(ctx, env, inv, req)
	if err != nil {
		return nil, err
	}
	return planSpinUp(ctx, env, inv, r, warnings)
}

func planSpinUp(ctx context.Context, env *Env, inv *Inventory, r *spinUpResolved, warnings []string) (*Plan, error) {
	name := r.req.Name
	display := r.req.Display
	if display == "" {
		display = name
	}
	def, defJSON, err := canonicalDefinition(buildDefinition(r, display))
	if err != nil {
		return nil, err
	}
	sw := r.spec.Software
	plan := &Plan{Sequential: true}

	create := PlanStep{Name: fmt.Sprintf("create %s on %s, port %d", name, r.node.Name, r.port), Changes: []Change{
		{Kind: "server", Summary: fmt.Sprintf("new server %q (%s %s, Java %d, %d MB, %s:%d)", display, sw.Type, sw.Version, r.spec.Java, r.spec.Memory, r.ip, r.port)},
		{Kind: "definition", Summary: "generated server definition", After: string(defJSON)},
	}}
	if t := r.req.Temporary; t != nil {
		switch {
		case t.Until != nil:
			create.Notes = append(create.Notes, "temporary until "+t.Until.UTC().Format(time.RFC3339))
		case t.Minutes > 0:
			create.Notes = append(create.Notes, fmt.Sprintf("temporary: torn down %d minutes after the job starts", t.Minutes))
		}
		if t.TeardownWhenEmptyMinutes > 0 {
			create.Notes = append(create.Notes, fmt.Sprintf("torn down after %d minutes without players", t.TeardownWhenEmptyMinutes))
		}
	}
	if len(r.spec.inputNotes) > 0 {
		create.Changes = append(create.Changes, Change{Kind: "inputs", Summary: "inputs: " + strings.Join(r.spec.inputNotes, ", ")})
	}
	if len(r.req.Variables) > 0 {
		keys := make([]string, 0, len(r.req.Variables))
		for k := range r.req.Variables {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		create.Changes = append(create.Changes, Change{Kind: "variables", Summary: "variables: " + strings.Join(keys, ", ")})
	}
	create.Data = kindData(kindCreate, createStep{Name: name, Display: display, NodeID: r.node.ID, Port: r.port, Definition: def, Temporary: r.req.Temporary,
		Blueprint: r.req.BlueprintID, Inputs: r.spec.Inputs, Variables: r.req.Variables})
	plan.Steps = append(plan.Steps, create)

	installSummary := []string{"javadl " + strconv.Itoa(r.spec.Java)}
	switch sw.Type {
	case SoftwarePaper, SoftwareFolia:
		installSummary = append(installSummary, fmt.Sprintf("paperdl %s %s build %s", sw.Type, sw.Version, sw.Build))
	case SoftwareVanilla:
		installSummary = append(installSummary, "mojangdl "+sw.Version)
	default:
		installSummary = append(installSummary, "download "+sw.Type+" "+sw.Version)
	}
	installSummary = append(installSummary, "writefile eula.txt", "writefile server.properties")
	plan.Steps = append(plan.Steps, PlanStep{Name: "install " + sw.Type + " " + sw.Version, Changes: []Change{
		{Kind: "jar", Summary: strings.Join(installSummary, ", ")},
	}, Notes: []string{"downloads come from the node's download cache when it has them; Java is skipped when the node has it"},
		Data: kindData(kindInstall, installStep{Name: name})})

	if jar := jarURL(sw); jar != "" || len(r.spec.Plugins)+len(r.spec.Files)+len(r.spec.Patches) > 0 {
		st := PlanStep{Name: "write plugins and files", Changes: []Change{}}
		if jar != "" {
			st.Changes = append(st.Changes, Change{Kind: "jar", Path: "server.jar", Summary: "from " + jar})
		}
		for _, p := range r.spec.Plugins {
			st.Changes = append(st.Changes, Change{Kind: "plugin", Path: "plugins/" + pluginFileName(p), Summary: pluginSource(p)})
		}
		for _, f := range r.spec.Files {
			st.Changes = append(st.Changes, Change{Kind: "file", Path: f.Path, Summary: "write", After: truncate(f.Content, maxDiffText)})
		}
		for _, p := range r.spec.Patches {
			st.Changes = append(st.Changes, Change{Kind: "file", Path: p.Path, Summary: fmt.Sprintf("%d patch(es)", len(p.Patches))})
		}
		st.Data = kindData(kindFiles, filesStep{Name: name, JarURL: jar, Plugins: r.spec.Plugins, Files: r.spec.Files, Patches: r.spec.Patches})
		plan.Steps = append(plan.Steps, st)
	}

	// forwarding: from the first proxy that has a mode
	fwd := forwardingStep{Name: name, Mode: "none", Software: sw.Type}
	for _, p := range r.proxies {
		switch p.Software {
		case SoftwareVelocity:
			_, cfg, err := readVelocity(ctx, env, p.ServerID)
			if err != nil {
				return nil, fmt.Errorf("reading velocity.toml of %s: %w", p.Name, err)
			}
			mode := cfg.ForwardingMode
			if mode == "" {
				mode = "none"
			}
			if fwd.ProxyID == "" {
				fwd.Mode, fwd.ProxyID = mode, p.ServerID
			} else if mode != fwd.Mode {
				warnings = append(warnings, fmt.Sprintf("%s forwards with %s, the first proxy with %s: the server uses %s", p.Name, mode, fwd.Mode, fwd.Mode))
			}
		case SoftwareBungeeCord, SoftwareWaterfall:
			if fwd.ProxyID == "" {
				fwd.Mode, fwd.ProxyID = "legacy", p.ServerID
			}
		}
	}
	if len(r.proxies) > 0 {
		st := PlanStep{Name: "configure proxy forwarding (" + fwd.Mode + ")", Changes: forwardingChanges(fwd)}
		if fwd.Mode == "none" {
			st.Notes = append(st.Notes, "the proxy does not forward player info: players get offline-mode UUIDs")
		}
		st.Data = kindData(kindForwarding, fwd)
		plan.Steps = append(plan.Steps, st)
	}

	plan.Steps = append(plan.Steps, PlanStep{Name: "start and wait until it answers", Changes: []Change{{Kind: "power", Summary: "start"}},
		Notes: []string{fmt.Sprintf("waits up to %s for the status ping", queryTimeout)}, Data: kindData(kindStart, startStep{Name: name})})

	for _, p := range r.proxies {
		st, w, err := planRegister(ctx, env, inv, r, p)
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, w...)
		plan.Steps = append(plan.Steps, st)
	}

	if r.access != nil && r.access.Mode != "" {
		e := AccessEntryRequest{Name: name, Mode: r.access.Mode, Permission: r.access.Permission, Groups: r.access.Groups}
		warn, err := e.normalize()
		if err != nil {
			return nil, err
		}
		if warn != "" {
			warnings = append(warnings, warn)
		}
		var refs []string
		for _, p := range r.proxies {
			if p.BeaconLabs != nil {
				refs = append(refs, p.ServerID)
			}
		}
		if len(refs) == 0 {
			warnings = append(warnings, "no target proxy has BeaconLabsVelocity: the access rule is not applied")
		} else {
			steps, w, err := planAccess(ctx, env, inv, []AccessEntryRequest{e}, refs, "")
			if err != nil {
				return nil, err
			}
			warnings = append(warnings, w...)
			plan.Steps = append(plan.Steps, steps...)
		}
	}

	if len(r.groups) > 0 {
		plan.Steps = append(plan.Steps, PlanStep{Name: "add to groups " + strings.Join(r.groups, ", "),
			Changes: []Change{{Kind: "server", Summary: "groups: " + strings.Join(r.groups, ", ")}},
			Data:    kindData(kindGroups, groupsStep{Name: name, Groups: r.groups})})
	}
	plan.Warnings = warnings
	return plan, nil
}

func forwardingChanges(f forwardingStep) []Change {
	switch {
	case f.Software == SoftwareFabric && f.Mode == "modern":
		return []Change{{Kind: "file", Path: "config/FabricProxy-Lite.toml", Summary: "hackOnlineMode = true, secret = the proxy's forwarding secret (needs the FabricProxy-Lite mod)"}}
	case f.Mode == "modern":
		return []Change{{Kind: "file", Path: "config/paper-global.yml", Summary: "proxies.velocity.enabled = true, online-mode = true, secret = the proxy's forwarding secret"}}
	case f.Mode == "legacy" || f.Mode == "bungeeguard":
		return []Change{{Kind: "file", Path: "spigot.yml", Summary: "settings.bungeecord = true"}}
	}
	return []Change{{Kind: "file", Path: "server.properties", Summary: "online-mode = false"}}
}

func planRegister(ctx context.Context, env *Env, inv *Inventory, r *spinUpResolved, p ProxyView) (PlanStep, []string, error) {
	var warnings []string
	bh := addressBookFor(ctx, env, inv).BackendAddress(r.proxyNode(inv, p), r.node, r.port)
	addr := bh.Address
	if bh.Guess {
		warnings = append(warnings, fmt.Sprintf("%s: no address is known for reaching %s from the proxy's node, %s is a guess; "+
			"set the node's addresses (PUT /api/network/nodes/%d/addresses)", p.Name, r.node.Name, addr, r.node.ID))
	}
	spec := registerStep{Name: r.req.Name, Address: addr, Software: p.Software, Try: r.req.Try, ForcedHosts: r.req.ForcedHosts, Restart: r.req.RestartProxies}
	st, w, err := planRegisterEntry(ctx, env, p, spec)
	if err != nil {
		return st, nil, err
	}
	if bh.Source != AddrSourceLoopback {
		st.Notes = append([]string{fmt.Sprintf("%s reaches %s at %s (%s)", p.Name, r.node.Name, addr, bh.Source)}, st.Notes...)
	}
	return st, append(warnings, w...), nil
}

// planRegisterEntry plans adding spec.Name at spec.Address to a proxy's server list (spin-up, proxy-register):
// the file change, and the runtime register command or the restart the proxy needs.
func planRegisterEntry(ctx context.Context, env *Env, p ProxyView, spec registerStep) (PlanStep, []string, error) {
	var warnings []string
	st := PlanStep{ServerID: p.ServerID, Name: "register on " + p.Name, Changes: []Change{}}
	switch p.Software {
	case SoftwareVelocity:
		data, _, err := readVelocity(ctx, env, p.ServerID)
		if err != nil {
			return st, nil, fmt.Errorf("reading velocity.toml of %s: %w", p.Name, err)
		}
		after, notes := VelocityRegister(data, spec.Name, spec.Address, spec.Try, spec.ForcedHosts)
		st.Changes = append(st.Changes, diffChange(velocityToml, strings.Join(notes, "; "), data, after))
		spec.Runtime = p.BeaconLabs != nil && p.BeaconLabs.RuntimeRegister
		if spec.Try || len(spec.ForcedHosts) > 0 {
			st.Notes = append(st.Notes, "the try list and forced hosts apply after the proxy restarts (Velocity cannot change them at runtime)")
		}
	case SoftwareBungeeCord, SoftwareWaterfall:
		st.Changes = append(st.Changes, Change{Kind: "file", Path: "config.yml", Summary: fmt.Sprintf("servers.%s.address = %s", spec.Name, spec.Address)})
	default:
		return st, nil, Invalid("%s is not a Velocity or BungeeCord proxy", p.Name)
	}
	switch {
	case spec.Runtime && p.Running:
		st.Commands = append(st.Commands, fmt.Sprintf("labsvelocity servers register %s %s", spec.Name, spec.Address))
	case !p.Running:
		st.Notes = append(st.Notes, "the proxy is stopped: the server is joinable once it starts")
	case spec.Restart == "restart":
		st.Changes = append(st.Changes, Change{Kind: "power", Summary: "restart " + p.Name})
		st.Notes = append(st.Notes, "the proxy cannot register servers at runtime (BeaconLabsVelocity 1.9.0+ can): it is restarted, players on it are disconnected")
	case spec.Restart == "when-empty":
		st.Changes = append(st.Changes, Change{Kind: "power", Summary: "restart " + p.Name + " when it is empty"})
		st.Notes = append(st.Notes, "the proxy cannot register servers at runtime: it is restarted once no player is online (max 1 h)")
	default:
		st.Notes = append(st.Notes, "joinable through "+p.Name+" after the proxy restarts (it cannot register servers at runtime; BeaconLabsVelocity 1.9.0+ can)")
		warnings = append(warnings, p.Name+" needs a restart before the server is joinable through it")
	}
	st.Data = kindData(kindRegister, spec)
	return st, warnings, nil
}

func (spinUp) RunStep(ctx context.Context, env *Env, run *StepRun) (json.RawMessage, error) {
	return runKindStep(ctx, env, run)
}

func (spinUp) UndoStep(ctx context.Context, env *Env, run *StepRun, undo json.RawMessage) error {
	return undoKindStep(ctx, env, run, undo)
}

// spinUpServerID finds the server a spin-up created by its proxy name.
func spinUpServerID(db *gorm.DB, name string) (string, error) {
	var m models.NetworkMember
	err := db.Where("proxy_name = ? AND created_by_network = ?", name, true).Order("created_at DESC").First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", fmt.Errorf("the server %s was not created (the create step did not run)", name)
	}
	return m.ServerID, err
}

func jobOwner(db *gorm.DB, jobID uint) uint {
	var job models.NetworkJob
	if db.Select("created_by").First(&job, jobID).Error != nil {
		return 0
	}
	return job.CreatedBy
}

func runCreateStep(ctx context.Context, env *Env, run *StepRun, s createStep) (any, error) {
	release, ok := reservePort(s.NodeID, s.Port)
	if !ok {
		return nil, fmt.Errorf("port %d is being used by another spin-up", s.Port)
	}
	defer release()
	all, err := env.Servers.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, sv := range all {
		if NodeIDOf(sv) == s.NodeID && int(sv.Port) == s.Port {
			return nil, fmt.Errorf("port %d was taken by %s since the plan was made", s.Port, sv.Name)
		}
	}
	var def pufferpanel.Server
	if err := json.Unmarshal(s.Definition, &def); err != nil {
		return nil, fmt.Errorf("invalid definition: %w", err)
	}
	owner := jobOwner(env.DB, run.JobID)
	id, err := env.Servers.Create(ctx, CreateServerRequest{Name: s.Display, NodeID: s.NodeID, OwnerID: owner, Definition: def})
	if err != nil {
		return nil, err
	}
	run.Logf("created server %s (owner %d)", id, owner)
	member := models.NetworkMember{ServerID: id, Role: RoleBackend, ProxyName: s.Name, CreatedByNetwork: true, BlueprintID: s.Blueprint}
	if len(s.Inputs) > 0 || len(s.Variables) > 0 {
		raw, err := json.Marshal(SpinUpArgs{Inputs: s.Inputs, Variables: s.Variables})
		if err == nil && len(raw) <= 65536 {
			member.RawSpinUpArgs = string(raw)
		}
	}
	if t := s.Temporary; t != nil {
		switch {
		case t.Until != nil:
			u := t.Until.UTC()
			member.TemporaryUntil = &u
		case t.Minutes > 0:
			u := env.now().Add(time.Duration(t.Minutes) * time.Minute).UTC()
			member.TemporaryUntil = &u
		}
		member.TeardownWhenEmptyMinutes = t.TeardownWhenEmptyMinutes
		if member.TemporaryUntil != nil {
			run.Logf("temporary until %s", member.TemporaryUntil.Format(time.RFC3339))
		}
	}
	if err := env.DB.Create(&member).Error; err != nil {
		return createUndo{ServerID: id}, fmt.Errorf("recording the network member: %w", err)
	}
	return createUndo{ServerID: id}, nil
}

func undoCreateStep(ctx context.Context, env *Env, run *StepRun, u createUndo) error {
	if err := stopIfRunning(ctx, env, run, u.ServerID); err != nil && !errors.Is(err, pufferpanel.ErrServerNotFound) {
		run.Logf("stopping failed: %s", err)
	}
	if err := env.Servers.Delete(ctx, u.ServerID); err != nil && !errors.Is(err, pufferpanel.ErrServerNotFound) {
		return err
	}
	run.Logf("deleted server %s", u.ServerID)
	return env.DB.Where("server_id = ?", u.ServerID).Delete(&models.NetworkMember{}).Error
}

func runInstallStep(ctx context.Context, env *Env, run *StepRun, s installStep) (any, error) {
	id, err := spinUpServerID(env.DB, s.Name)
	if err != nil {
		return nil, err
	}
	run.Logf("installing %s", id)
	if err := env.Servers.Install(ctx, id); err != nil {
		return nil, fmt.Errorf("install failed: %w (see the server console)", err)
	}
	return nil, nil
}

func pluginFileName(p SpinUpPlugin) string {
	if p.File != "" {
		return p.File
	}
	if p.URL != "" {
		base := path.Base(strings.SplitN(p.URL, "?", 2)[0])
		if strings.HasSuffix(base, ".jar") && !strings.ContainsAny(base, "/\\") {
			return base
		}
	}
	if len(p.SHA256) >= 12 {
		return p.SHA256[:12] + ".jar"
	}
	return "plugin.jar"
}

func pluginSource(p SpinUpPlugin) string {
	if p.URL != "" {
		return "from " + p.URL
	}
	return "artifact " + p.SHA256
}

// fetchPlugin returns a plugin jar from the panel artifact cache, downloading (and caching) a URL first.
func fetchPlugin(ctx context.Context, env *Env, p SpinUpPlugin) ([]byte, error) {
	store := ArtifactsFor(env)
	sha := p.SHA256
	if p.URL != "" {
		a, err := store.Fetch(ctx, p.URL, ArtifactMeta{Source: "url", SourceRef: p.URL, FileName: pluginFileName(p)}, Checksums{SHA256: p.SHA256})
		if err != nil {
			return nil, fmt.Errorf("downloading %s: %w", p.URL, err)
		}
		sha = a.SHA256
	}
	f, _, err := store.Open(sha)
	if err != nil {
		return nil, fmt.Errorf("artifact %s: %w", sha, err)
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 256<<20))
}

// downloadJar downloads a server jar (Purpur, Fabric) without caching: "latest" URLs change.
func downloadJar(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", pufferpanel.Display)
	res, err := pluginClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("downloading %s: HTTP %d", rawURL, res.StatusCode)
	}
	return io.ReadAll(io.LimitReader(res.Body, 256<<20))
}

func runFilesStep(ctx context.Context, env *Env, run *StepRun, s filesStep) (any, error) {
	id, err := spinUpServerID(env.DB, s.Name)
	if err != nil {
		return nil, err
	}
	if s.JarURL != "" {
		data, err := downloadJar(ctx, s.JarURL)
		if err != nil {
			return nil, err
		}
		if err := env.Files.WriteFile(ctx, id, "server.jar", bytes.NewReader(data), int64(len(data))); err != nil {
			return nil, err
		}
		run.Logf("wrote server.jar (%d bytes) from %s", len(data), s.JarURL)
	}
	for _, p := range s.Plugins {
		data, err := fetchPlugin(ctx, env, p)
		if err != nil {
			return nil, err
		}
		target := "plugins/" + pluginFileName(p)
		if err := env.Files.WriteFile(ctx, id, target, bytes.NewReader(data), int64(len(data))); err != nil {
			return nil, err
		}
		run.Logf("wrote %s (%d bytes)", target, len(data))
	}
	for _, f := range s.Files {
		content, err := resolveSecretText(env.DB, f.Content)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Path, err)
		}
		f.Content = content
		if err := env.Files.WriteFile(ctx, id, f.Path, strings.NewReader(f.Content), int64(len(f.Content))); err != nil {
			return nil, err
		}
		run.Logf("wrote %s", f.Path)
	}
	for _, p := range s.Patches {
		format := p.Format
		if format == "" {
			format = FormatForPath(p.Path)
		}
		if format == "" {
			return nil, fmt.Errorf("unknown format of %s", p.Path)
		}
		data, err := env.Files.ReadFile(ctx, id, p.Path, MaxTextFile)
		if err != nil && !IsNotFound(err) {
			return nil, err
		}
		patches := make([]Patch, len(p.Patches))
		for i, x := range p.Patches {
			v, err := resolveSecretPlaceholders(env.DB, x.Value)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", p.Path, err)
			}
			x.Value = v
			patches[i] = x
		}
		out, err := PatchFile(format, data, patches)
		if err != nil {
			return nil, fmt.Errorf("patching %s: %w", p.Path, err)
		}
		if err := env.Files.WriteFile(ctx, id, p.Path, bytes.NewReader(out), int64(len(out))); err != nil {
			return nil, err
		}
		run.Logf("patched %s (%d patch(es))", p.Path, len(p.Patches))
	}
	return nil, nil
}

// forwardingSecret reads a Velocity proxy's forwarding secret (file or inline).
func forwardingSecret(ctx context.Context, env *Env, proxyID string) (string, error) {
	_, cfg, err := readVelocity(ctx, env, proxyID)
	if err != nil {
		return "", err
	}
	file := cfg.ForwardingSecretFile
	if file == "" {
		file = "forwarding.secret"
	}
	p, err := CleanPath(file)
	if err != nil {
		return "", fmt.Errorf("forwarding-secret-file %q is outside the proxy folder", file)
	}
	data, err := env.Files.ReadFile(ctx, proxyID, p, 64*1024)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", p, err)
	}
	if s := strings.TrimSpace(string(data)); s != "" {
		return s, nil
	}
	return "", errors.New("the proxy's forwarding secret is empty")
}

// writeYAMLKeys sets nested keys in a YAML file: patched with PatchFile when it exists, written fresh otherwise
// (Paper and Spigot fill in their defaults on first start).
func writeYAMLKeys(ctx context.Context, env *Env, serverID, p string, values map[string]any) error {
	data, err := env.Files.ReadFile(ctx, serverID, p, MaxTextFile)
	var out []byte
	switch {
	case IsNotFound(err):
		tree := map[string]any{}
		for k, v := range values {
			cur := tree
			parts := strings.Split(k, ".")
			for _, part := range parts[:len(parts)-1] {
				next, ok := cur[part].(map[string]any)
				if !ok {
					next = map[string]any{}
					cur[part] = next
				}
				cur = next
			}
			cur[parts[len(parts)-1]] = v
		}
		if out, err = yaml.Marshal(tree); err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		var patches []Patch
		for k, v := range values {
			patches = append(patches, Patch{Op: PatchSet, Path: k, Value: v})
		}
		if out, err = PatchFile(FormatYAML, data, patches); err != nil {
			return fmt.Errorf("patching %s: %w", p, err)
		}
	}
	return env.Files.WriteFile(ctx, serverID, p, bytes.NewReader(out), int64(len(out)))
}

func runForwardingStep(ctx context.Context, env *Env, run *StepRun, s forwardingStep) (any, error) {
	id, err := spinUpServerID(env.DB, s.Name)
	if err != nil {
		return nil, err
	}
	switch s.Mode {
	case "modern", "bungeeguard":
		secret, err := forwardingSecret(ctx, env, s.ProxyID)
		if err != nil {
			return nil, err
		}
		if s.Software == SoftwareFabric {
			content := "hackOnlineMode = true\nhackEarlySend = false\nhackMessageChain = true\ndisconnectMessage = \"This server requires you to connect with Velocity.\"\nsecret = " + quoteToml(secret) + "\n"
			if err := env.Files.WriteFile(ctx, id, "config/FabricProxy-Lite.toml", strings.NewReader(content), int64(len(content))); err != nil {
				return nil, err
			}
			run.Logf("wrote config/FabricProxy-Lite.toml (install the FabricProxy-Lite mod)")
			return nil, nil
		}
		if s.Mode == "bungeeguard" {
			run.Logf("bungeeguard forwarding: install the BungeeGuard plugin and give it the proxy's token")
			if err := writeYAMLKeys(ctx, env, id, "spigot.yml", map[string]any{"settings.bungeecord": true}); err != nil {
				return nil, err
			}
			return nil, nil
		}
		if err := writeYAMLKeys(ctx, env, id, "config/paper-global.yml", map[string]any{
			"proxies.velocity.enabled": true, "proxies.velocity.online-mode": true, "proxies.velocity.secret": secret,
		}); err != nil {
			return nil, err
		}
		run.Logf("set proxies.velocity in config/paper-global.yml (secret from the proxy)")
	case "legacy":
		if err := writeYAMLKeys(ctx, env, id, "spigot.yml", map[string]any{"settings.bungeecord": true}); err != nil {
			return nil, err
		}
		run.Logf("set settings.bungeecord in spigot.yml")
	default:
		run.Logf("no forwarding")
	}
	return nil, nil
}

func runStartStep(ctx context.Context, env *Env, run *StepRun, s startStep) (any, error) {
	id, err := spinUpServerID(env.DB, s.Name)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	if err := env.Servers.Power(ctx, id, "start"); err != nil {
		return nil, err
	}
	q, err := waitQuery(ctx, env, id, queryTimeout)
	if err != nil {
		return nil, err
	}
	run.Logf("answering after %s (%d/%d players)", time.Since(start).Round(100*time.Millisecond), q.Players, q.MaxPlayers)
	return nil, nil
}

// bungeePatches registers or unregisters a server in a BungeeCord config.yml.
func bungeePatches(name, addr string, try bool, remove bool) []Patch {
	key := "servers." + escapeKey(name)
	if remove {
		return []Patch{{Op: PatchUnset, Path: key}, {Op: PatchRemove, Path: "listeners[0].priorities", Value: name}}
	}
	out := []Patch{{Op: PatchSet, Path: key, Value: map[string]any{"motd": name, "address": addr, "restricted": false}}}
	if try {
		out = append(out, Patch{Op: PatchAppend, Path: "listeners[0].priorities", Value: name})
	}
	return out
}

func editProxyFile(ctx context.Context, env *Env, proxyID, p string, edit func([]byte) ([]byte, error)) (bool, error) {
	unlock := lockFile(proxyID, p)
	defer unlock()
	data, err := env.Files.ReadFile(ctx, proxyID, p, MaxTextFile)
	if err != nil {
		return false, fmt.Errorf("reading %s: %w", p, err)
	}
	out, err := edit(data)
	if err != nil {
		return false, err
	}
	if bytes.Equal(out, data) {
		return false, nil
	}
	return true, env.Files.WriteFile(ctx, proxyID, p, bytes.NewReader(out), int64(len(out)))
}

func runRegisterStep(ctx context.Context, env *Env, run *StepRun, s registerStep) (any, error) {
	proxy := run.Step.ServerID
	undo := registerUndo{Name: s.Name, Software: s.Software}
	switch s.Software {
	case SoftwareVelocity:
		var notes []string
		changed, err := editProxyFile(ctx, env, proxy, velocityToml, func(data []byte) ([]byte, error) {
			out, n := VelocityRegister(data, s.Name, s.Address, s.Try, s.ForcedHosts)
			notes = n
			return out, nil
		})
		if err != nil {
			return nil, err
		}
		if changed {
			run.Logf("velocity.toml: %s", strings.Join(notes, "; "))
		} else {
			run.Logf("velocity.toml already has %s", s.Name)
		}
	default:
		changed, err := editProxyFile(ctx, env, proxy, "config.yml", func(data []byte) ([]byte, error) {
			return PatchFile(FormatYAML, data, bungeePatches(s.Name, s.Address, s.Try, false))
		})
		if err != nil {
			return nil, err
		}
		if changed {
			run.Logf("config.yml: servers.%s = %s", s.Name, s.Address)
		}
	}
	running, err := env.Servers.Running(ctx, proxy)
	if err != nil {
		return undo, err
	}
	if !running {
		run.Logf("the proxy is stopped: joinable once it starts")
		return undo, nil
	}
	if s.Runtime {
		err := runLogged(ctx, env, run, proxy, fmt.Sprintf("labsvelocity servers register %s %s", s.Name, s.Address),
			"BeaconLabs servers: registered "+s.Name, "BeaconLabs servers: error")
		if err != nil {
			return undo, err
		}
		undo.Runtime = true
		run.Logf("joinable now")
		return undo, nil
	}
	switch s.Restart {
	case "restart", "when-empty":
		if s.Restart == "when-empty" {
			if err := waitEmpty(ctx, env, run, proxy, time.Hour); err != nil {
				return undo, err
			}
		}
		run.Logf("restarting the proxy")
		if err := restartServer(ctx, env, run, proxy); err != nil {
			return undo, err
		}
		if _, err := waitQuery(ctx, env, proxy, queryTimeout); err != nil {
			return undo, err
		}
		run.Logf("the proxy is back: joinable now")
	default:
		run.Logf("joinable after the proxy restarts")
	}
	return undo, nil
}

// unregisterFromProxy removes a server from a proxy: runtime unregister (when the proxy runs and can), the
// velocity.toml entry, try list and forced hosts (or the BungeeCord config.yml entry).
func unregisterFromProxy(ctx context.Context, env *Env, run *StepRun, proxy, software, name string, runtime bool) error {
	if runtime {
		if running, _ := env.Servers.Running(ctx, proxy); running {
			if err := runLogged(ctx, env, run, proxy, "labsvelocity servers unregister "+name,
				"BeaconLabs servers: unregistered "+name, "BeaconLabs servers: error"); err != nil {
				run.Logf("runtime unregister failed (continuing): %s", err)
			}
		}
	}
	switch software {
	case SoftwareVelocity:
		var notes []string
		changed, err := editProxyFile(ctx, env, proxy, velocityToml, func(data []byte) ([]byte, error) {
			out, n := VelocityUnregister(data, name)
			notes = n
			return out, nil
		})
		if err != nil {
			return err
		}
		if changed {
			run.Logf("velocity.toml: %s", strings.Join(notes, "; "))
		}
	default:
		changed, err := editProxyFile(ctx, env, proxy, "config.yml", func(data []byte) ([]byte, error) {
			return PatchFile(FormatYAML, data, bungeePatches(name, "", false, true))
		})
		if err != nil {
			return err
		}
		if changed {
			run.Logf("config.yml: servers.%s removed", name)
		}
	}
	return nil
}

func undoRegisterStep(ctx context.Context, env *Env, run *StepRun, u registerUndo) error {
	return unregisterFromProxy(ctx, env, run, run.Step.ServerID, u.Software, u.Name, u.Runtime)
}

func runGroupsStep(ctx context.Context, env *Env, run *StepRun, s groupsStep) (any, error) {
	id, err := spinUpServerID(env.DB, s.Name)
	if err != nil {
		return nil, err
	}
	undo := groupsUndo{ServerID: id}
	for _, g := range s.Groups {
		var row models.NetworkGroup
		err := env.DB.Where("name = ?", g).First(&row).Error
		var spec GroupSpec
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			spec.Servers = []string{id}
			raw, _ := json.Marshal(spec)
			row = models.NetworkGroup{Name: g, RawSpec: string(raw)}
			if err := env.DB.Create(&row).Error; err != nil {
				return undo, err
			}
			undo.Created = append(undo.Created, g)
			run.Logf("created group %s", g)
		case err != nil:
			return undo, err
		default:
			_ = json.Unmarshal([]byte(row.RawSpec), &spec)
			if containsFold(spec.Servers, id) {
				continue
			}
			spec.Servers = append(spec.Servers, id)
			raw, _ := json.Marshal(spec)
			if err := env.DB.Model(&row).Update("spec", string(raw)).Error; err != nil {
				return undo, err
			}
			run.Logf("added to group %s", g)
		}
		undo.Groups = append(undo.Groups, g)
	}
	return undo, nil
}

// removeFromGroups drops a server from the explicit servers of groups (all groups when names is nil) and
// deletes groups in drop that end up empty.
func removeFromGroups(db *gorm.DB, serverID string, names []string, drop []string) error {
	var rows []models.NetworkGroup
	q := db
	if names != nil {
		q = q.Where("name IN ?", names)
	}
	if err := q.Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		var spec GroupSpec
		_ = json.Unmarshal([]byte(row.RawSpec), &spec)
		kept := spec.Servers[:0]
		for _, s := range spec.Servers {
			if s != serverID {
				kept = append(kept, s)
			}
		}
		if len(kept) == len(spec.Servers) {
			continue
		}
		spec.Servers = kept
		if len(kept) == 0 && spec.Match.IsEmpty() && containsFold(drop, row.Name) {
			if err := db.Delete(&row).Error; err != nil {
				return err
			}
			continue
		}
		raw, _ := json.Marshal(spec)
		if err := db.Model(&row).Update("spec", string(raw)).Error; err != nil {
			return err
		}
	}
	return nil
}

func undoGroupsStep(_ context.Context, env *Env, run *StepRun, u groupsUndo) error {
	run.Logf("removing %s from %s", u.ServerID, strings.Join(u.Groups, ", "))
	return removeFromGroups(env.DB, u.ServerID, u.Groups, u.Created)
}

func init() {
	RegisterAction(spinUp{})
}
