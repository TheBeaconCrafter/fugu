package network

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"go.yaml.in/yaml/v3"
	"gorm.io/gorm"
)

// The declarative file fugu-network.yaml describes groups, member settings, blueprints, config sets and the
// names of the secrets they need. A section that is present is authoritative (objects missing from it are
// deleted, member settings missing from it are cleared); an absent section is left alone. Secrets are only
// referenced by name.

// Declarative file identifiers.
const (
	DeclarativeAPIVersion = "fugu.network/v1"
	DeclarativeKind       = "Network"
)

// DeclarativeFile is fugu-network.yaml.
type DeclarativeFile struct {
	APIVersion string                           `yaml:"apiVersion"`
	Kind       string                           `yaml:"kind"`
	Groups     *map[string]DeclarativeGroup     `yaml:"groups,omitempty"`
	Servers    *map[string]DeclarativeServer    `yaml:"servers,omitempty"`
	Blueprints *map[string]DeclarativeBlueprint `yaml:"blueprints,omitempty"`
	ConfigSets *map[string]DeclarativeConfigSet `yaml:"configSets,omitempty"`
	// Secrets are the names of secrets the file expects to exist (values are never exported).
	Secrets []string `yaml:"secrets,omitempty"`
}

// DeclarativeGroup is a group. Servers lists explicit members (server ids or names); members can also name
// their groups under servers.
type DeclarativeGroup struct {
	Display     string            `yaml:"display,omitempty"`
	Description string            `yaml:"description,omitempty"`
	Color       string            `yaml:"color,omitempty"`
	Servers     []string          `yaml:"servers,omitempty"`
	Match       *Match            `yaml:"match,omitempty"`
	Vars        map[string]string `yaml:"vars,omitempty"`
}

// DeclarativeServer is a member's settings. Server is the Fugu server id (or name).
type DeclarativeServer struct {
	Server    string   `yaml:"server"`
	Role      string   `yaml:"role,omitempty"`
	ProxyName string   `yaml:"proxyName,omitempty"`
	Software  string   `yaml:"software,omitempty"`
	Notes     string   `yaml:"notes,omitempty"`
	Groups    []string `yaml:"groups,omitempty"`
}

// DeclarativeBlueprint is a blueprint: its spec fields inline, plus files.
type DeclarativeBlueprint struct {
	Display       string `yaml:"display,omitempty"`
	Description   string `yaml:"description,omitempty"`
	BlueprintSpec `yaml:",inline"`
	Files         []BlueprintFileView `yaml:"files,omitempty"`
}

// DeclarativeConfigSet is a config set.
type DeclarativeConfigSet struct {
	Description   string `yaml:"description,omitempty"`
	ConfigSetSpec `yaml:",inline"`
}

// DeclarativeChange is one database change of a declarative plan.
type DeclarativeChange struct {
	// Kind is group, member, blueprint, configSet or secret.
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Op is create, update, delete or missing (a secret that is not set).
	Op string `json:"op"`
	// Summary is a one-line description, e.g. "create group hub".
	Summary string `json:"summary"`
	// Before and After are the old and new state as YAML text (empty for create and delete).
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

// DeclarativeConfigPlan is the config-apply plan of one config set of the file.
type DeclarativeConfigPlan struct {
	ConfigSet string `json:"configSet"`
	Plan      *Plan  `json:"plan"`
}

// DeclarativePlan is what applying a file would change.
type DeclarativePlan struct {
	Hash        string                  `json:"hash"`
	Changes     []DeclarativeChange     `json:"changes"`
	ConfigApply []DeclarativeConfigPlan `json:"configApply"`
	Warnings    []string                `json:"warnings,omitempty"`
	// NoOp is set when applying changes nothing (no database change and no file to write).
	NoOp bool `json:"noop"`
}

// DeclarativeResult is what apply did.
type DeclarativeResult struct {
	Plan *DeclarativePlan `json:"plan"`
	// Jobs are the config-apply jobs started for file changes.
	Jobs []JobView `json:"jobs"`
}

// ParseDeclarative decodes a file strictly: unknown keys are errors with their line.
func ParseDeclarative(data []byte) (*DeclarativeFile, error) {
	if len(data) > MaxTextFile {
		return nil, ErrFileTooLarge
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	f := &DeclarativeFile{}
	if err := dec.Decode(f); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, Invalid("the file is empty")
		}
		return nil, Invalid("%s", strings.TrimPrefix(err.Error(), "yaml: "))
	}
	var extra any
	if err := dec.Decode(&extra); err == nil {
		return nil, Invalid("the file holds more than one YAML document")
	}
	if f.APIVersion != DeclarativeAPIVersion {
		return nil, Invalid("apiVersion must be %s", DeclarativeAPIVersion)
	}
	if f.Kind != DeclarativeKind {
		return nil, Invalid("kind must be %s", DeclarativeKind)
	}
	return f, nil
}

// state is the normalized database state the declarative file manages.
type declState struct {
	groups     map[string]models.NetworkGroup
	members    map[string]models.NetworkMember
	blueprints map[string]declBlueprintState
	configSets map[string]models.NetworkConfigSet
	// excluded are the servers excluded from the network screen: the file neither exports nor changes them.
	excluded map[string]bool
}

type declBlueprintState struct {
	row   models.NetworkBlueprint
	files []models.NetworkBlueprintFile
}

func loadDeclState(db *gorm.DB) (*declState, error) {
	s := &declState{groups: map[string]models.NetworkGroup{}, members: map[string]models.NetworkMember{},
		blueprints: map[string]declBlueprintState{}, configSets: map[string]models.NetworkConfigSet{}, excluded: map[string]bool{}}
	var groups []models.NetworkGroup
	if err := db.Find(&groups).Error; err != nil {
		return nil, err
	}
	for _, g := range groups {
		s.groups[g.Name] = g
	}
	var members []models.NetworkMember
	if err := db.Find(&members).Error; err != nil {
		return nil, err
	}
	for _, m := range members {
		if m.Excluded {
			s.excluded[m.ServerID] = true
			continue
		}
		s.members[m.ServerID] = m
	}
	var bps []models.NetworkBlueprint
	if err := db.Find(&bps).Error; err != nil {
		return nil, err
	}
	var files []models.NetworkBlueprintFile
	if err := db.Order("path").Find(&files).Error; err != nil {
		return nil, err
	}
	for _, b := range bps {
		st := declBlueprintState{row: b}
		for _, f := range files {
			if f.BlueprintID == b.ID {
				st.files = append(st.files, f)
			}
		}
		s.blueprints[b.Name] = st
	}
	var sets []models.NetworkConfigSet
	if err := db.Find(&sets).Error; err != nil {
		return nil, err
	}
	for _, c := range sets {
		s.configSets[c.Name] = c
	}
	return s, nil
}

func groupSpecOf(g models.NetworkGroup) GroupSpec {
	return ParseGroupSpec(g.RawSpec)
}

// ExportDeclarative writes the current state as fugu-network.yaml.
func ExportDeclarative(ctx context.Context, env *Env) ([]byte, error) {
	st, err := loadDeclState(env.DB)
	if err != nil {
		return nil, err
	}
	inv, invErr := BuildInventory(ctx, env)
	if invErr != nil {
		inv = nil
	}
	f := DeclarativeFile{APIVersion: DeclarativeAPIVersion, Kind: DeclarativeKind}

	groups := map[string]DeclarativeGroup{}
	memberGroups := map[string][]string{}
	for name, g := range st.groups {
		spec := groupSpecOf(g)
		groups[name] = DeclarativeGroup{Display: g.Display, Description: g.Description, Color: g.Color, Match: emptyMatchNil(spec.Match), Vars: emptyMapNil(spec.Vars)}
		for _, id := range spec.Servers {
			if st.excluded[id] {
				continue
			}
			memberGroups[id] = append(memberGroups[id], name)
		}
	}
	f.Groups = &groups

	servers := map[string]DeclarativeServer{}
	ids := map[string]bool{}
	for id, m := range st.members {
		if m.Role != "" || m.ProxyName != "" || m.Software != "" || m.Notes != "" {
			ids[id] = true
		}
	}
	for id := range memberGroups {
		ids[id] = true
	}
	used := map[string]bool{}
	for _, id := range sortedKeys(ids) {
		m := st.members[id]
		gs := memberGroups[id]
		sort.Strings(gs)
		key := declServerKey(inv, id, m)
		if used[key] {
			key = key + "-" + id
		}
		used[key] = true
		servers[key] = DeclarativeServer{Server: id, Role: m.Role, ProxyName: m.ProxyName, Software: m.Software, Notes: m.Notes, Groups: gs}
	}
	f.Servers = &servers

	blueprints := map[string]DeclarativeBlueprint{}
	for name, b := range st.blueprints {
		v, err := blueprintView(&b.row, b.files, true)
		if err != nil {
			return nil, err
		}
		for i := range v.Files {
			v.Files[i].Size = 0
		}
		db := DeclarativeBlueprint{Display: v.Display, Description: v.Description, BlueprintSpec: v.Spec, Files: v.Files}
		if len(db.Files) == 0 {
			db.Files = nil
		}
		blueprints[name] = db
	}
	f.Blueprints = &blueprints

	sets := map[string]DeclarativeConfigSet{}
	for name, c := range st.configSets {
		v, err := configSetView(&c)
		if err != nil {
			return nil, err
		}
		sets[name] = DeclarativeConfigSet{Description: v.Description, ConfigSetSpec: v.ConfigSetSpec}
	}
	f.ConfigSets = &sets

	secrets, err := ListSecrets(env.DB)
	if err != nil {
		return nil, err
	}
	for _, s := range secrets {
		f.Secrets = append(f.Secrets, s.Name)
	}

	var buf bytes.Buffer
	buf.WriteString("# Fugu network, exported by the panel. Secrets are listed by name only.\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(f); err != nil {
		return nil, err
	}
	_ = enc.Close()
	return buf.Bytes(), nil
}

func emptyMatchNil(m *Match) *Match {
	if m.IsEmpty() {
		return nil
	}
	return m
}

func emptyMapNil(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	return m
}

func declServerKey(inv *Inventory, id string, m models.NetworkMember) string {
	if m.ProxyName != "" {
		return strings.ToLower(m.ProxyName)
	}
	if mv := inv.Member(id); mv != nil {
		if mv.ProxyName != "" {
			return strings.ToLower(mv.ProxyName)
		}
		if mv.Name != "" {
			return strings.ToLower(strings.ReplaceAll(mv.Name, " ", "-"))
		}
	}
	return id
}

// resolveServer turns a server reference into an id (inventory, then the servers table, else as given).
func resolveServer(db *gorm.DB, inv *Inventory, ref string) (string, bool) {
	if m := inv.Member(ref); m != nil {
		return m.ServerID, true
	}
	var s models.Server
	if db.Where("identifier = ?", ref).First(&s).Error == nil {
		return s.Identifier, true
	}
	return ref, false
}

// desired is the database state a file asks for (only sections that are present).
type declDesired struct {
	groups     map[string]models.NetworkGroup
	members    map[string]models.NetworkMember
	blueprints map[string]declBlueprintState
	configSets map[string]models.NetworkConfigSet
}

func buildDesired(env *Env, inv *Inventory, f *DeclarativeFile, cur *declState) (*declDesired, []string, error) {
	var warnings []string
	d := &declDesired{}
	refs := map[string]string{}
	resolve := func(ref string) string {
		if id, ok := refs[ref]; ok {
			return id
		}
		id, ok := resolveServer(env.DB, inv, ref)
		if !ok {
			warnings = append(warnings, fmt.Sprintf("server %s is not known to the panel", ref))
		}
		refs[ref] = id
		return id
	}

	if f.Groups != nil {
		d.groups = map[string]models.NetworkGroup{}
		members := map[string]map[string]bool{}
		for name, g := range *f.Groups {
			if !objectNamePattern.MatchString(name) {
				return nil, nil, Invalid("groups.%s: names use letters, digits, '.', '_' and '-'", name)
			}
			set := map[string]bool{}
			for _, ref := range g.Servers {
				set[resolve(ref)] = true
			}
			// excluded servers keep their explicit group memberships (the file does not see them)
			if c, ok := cur.groups[name]; ok {
				for _, id := range groupSpecOf(c).Servers {
					if cur.excluded[id] {
						set[id] = true
					}
				}
			}
			members[name] = set
		}
		if f.Servers != nil {
			for key, s := range *f.Servers {
				for _, gname := range s.Groups {
					set, ok := members[gname]
					if !ok {
						return nil, nil, Invalid("servers.%s: group %s is not in groups", key, gname)
					}
					set[resolve(s.Server)] = true
				}
			}
		}
		for name, g := range *f.Groups {
			spec := GroupSpec{Servers: sortedKeys(members[name]), Match: emptyMatchNil(g.Match), Vars: emptyMapNil(g.Vars)}
			raw, _ := json.Marshal(spec)
			row := models.NetworkGroup{Name: name, Display: g.Display, Description: g.Description, Color: g.Color, RawSpec: string(raw)}
			if c, ok := cur.groups[name]; ok {
				row.ID = c.ID
			}
			d.groups[name] = row
		}
	} else if f.Servers != nil {
		for key, s := range *f.Servers {
			if len(s.Groups) > 0 {
				return nil, nil, Invalid("servers.%s: groups need the groups section", key)
			}
		}
	}

	if f.Servers != nil {
		d.members = map[string]models.NetworkMember{}
		for key, s := range *f.Servers {
			if s.Server == "" {
				return nil, nil, Invalid("servers.%s: server is required", key)
			}
			switch s.Role {
			case "", RoleProxy, RoleBackend, RoleLimbo, RoleStandalone:
			default:
				return nil, nil, Invalid("servers.%s: unknown role %q", key, s.Role)
			}
			id := resolve(s.Server)
			if cur.excluded[id] {
				warnings = append(warnings, fmt.Sprintf("servers.%s: %s is excluded from the network screen and is ignored", key, id))
				continue
			}
			if _, dup := d.members[id]; dup {
				return nil, nil, Invalid("servers.%s: server %s is listed twice", key, id)
			}
			row := cur.members[id]
			row.ServerID = id
			row.Role, row.ProxyName, row.Software, row.Notes = s.Role, s.ProxyName, s.Software, s.Notes
			d.members[id] = row
		}
	}

	if f.Blueprints != nil {
		d.blueprints = map[string]declBlueprintState{}
		for name, b := range *f.Blueprints {
			if err := validateBlueprintName(name); err != nil {
				return nil, nil, Invalid("blueprints.%s: %s", name, err.Error())
			}
			spec := b.BlueprintSpec
			if err := spec.Validate(); err != nil {
				return nil, nil, Invalid("blueprints.%s: %s", name, err.Error())
			}
			files, err := decodeBlueprintFiles(b.Files)
			if err != nil {
				return nil, nil, Invalid("blueprints.%s: %s", name, err.Error())
			}
			sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
			raw, _ := json.Marshal(spec)
			st := declBlueprintState{row: models.NetworkBlueprint{Name: name, Display: b.Display, Description: b.Description, RawSpec: string(raw)}}
			if c, ok := cur.blueprints[name]; ok {
				st.row.ID = c.row.ID
			}
			for _, f := range files {
				st.files = append(st.files, models.NetworkBlueprintFile{Path: f.Path, Content: f.Content, Template: f.Template})
			}
			d.blueprints[name] = st
		}
	}

	if f.ConfigSets != nil {
		d.configSets = map[string]models.NetworkConfigSet{}
		for name, c := range *f.ConfigSets {
			v := ConfigSetView{Name: name, Description: c.Description, ConfigSetSpec: c.ConfigSetSpec}
			if err := v.Validate(); err != nil {
				return nil, nil, Invalid("configSets.%s: %s", name, err.Error())
			}
			raw, _ := json.Marshal(v.ConfigSetSpec)
			row := models.NetworkConfigSet{Name: name, Description: c.Description, RawSpec: string(raw)}
			if cs, ok := cur.configSets[name]; ok {
				row.ID = cs.ID
			}
			d.configSets[name] = row
		}
	}
	return d, warnings, nil
}

// canonical returns a comparable JSON form of a stored object.
func canonicalGroup(g models.NetworkGroup) string {
	spec := groupSpecOf(g)
	sort.Strings(spec.Servers)
	if len(spec.Servers) == 0 {
		spec.Servers = nil
	}
	spec.Match = emptyMatchNil(spec.Match)
	spec.Vars = emptyMapNil(spec.Vars)
	b, _ := json.Marshal([]any{g.Display, g.Description, g.Color, spec})
	return string(b)
}

func canonicalMember(m models.NetworkMember) string {
	b, _ := json.Marshal([]string{m.Role, m.ProxyName, m.Software, m.Notes})
	return string(b)
}

func emptyMember(m models.NetworkMember) bool {
	return m.Role == "" && m.ProxyName == "" && m.Software == "" && m.Notes == ""
}

func canonicalBlueprint(b declBlueprintState) string {
	var spec BlueprintSpec
	_ = json.Unmarshal([]byte(b.row.RawSpec), &spec)
	files := make([][]any, len(b.files))
	for i, f := range b.files {
		files[i] = []any{f.Path, f.Template, hashBytes(f.Content)}
	}
	sort.Slice(files, func(i, j int) bool { return files[i][0].(string) < files[j][0].(string) })
	data, _ := json.Marshal([]any{b.row.Display, b.row.Description, spec, files})
	return string(data)
}

func canonicalConfigSet(c models.NetworkConfigSet) string {
	var spec ConfigSetSpec
	_ = json.Unmarshal([]byte(c.RawSpec), &spec)
	data, _ := json.Marshal([]any{c.Description, spec})
	return string(data)
}

func summarizeGroup(g models.NetworkGroup) string {
	spec := groupSpecOf(g)
	return yamlText(DeclarativeGroup{Display: g.Display, Description: g.Description, Color: g.Color, Servers: spec.Servers, Match: spec.Match, Vars: spec.Vars})
}

func summarizeMember(m models.NetworkMember) string {
	return yamlText(map[string]any{"role": m.Role, "proxyName": m.ProxyName, "software": m.Software, "notes": m.Notes})
}

func summarizeBlueprint(b declBlueprintState) string {
	var spec BlueprintSpec
	_ = json.Unmarshal([]byte(b.row.RawSpec), &spec)
	paths := make([]string, len(b.files))
	for i, f := range b.files {
		paths[i] = f.Path
	}
	return yamlText(map[string]any{"display": b.row.Display, "description": b.row.Description, "spec": spec, "files": paths})
}

func summarizeConfigSet(c models.NetworkConfigSet) string {
	var spec ConfigSetSpec
	_ = json.Unmarshal([]byte(c.RawSpec), &spec)
	return yamlText(DeclarativeConfigSet{Description: c.Description, ConfigSetSpec: spec})
}

// yamlText renders a plan state as YAML for the before/after diff.
func yamlText(v any) string {
	data, err := yaml.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(data)
}

// PlanDeclarative computes what applying a file would change, without changing anything.
func PlanDeclarative(ctx context.Context, env *Env, data []byte) (*DeclarativePlan, error) {
	p, _, err := planDeclarative(ctx, env, data)
	return p, err
}

func planDeclarative(ctx context.Context, env *Env, data []byte) (*DeclarativePlan, *declDesired, error) {
	f, err := ParseDeclarative(data)
	if err != nil {
		return nil, nil, err
	}
	cur, err := loadDeclState(env.DB)
	if err != nil {
		return nil, nil, err
	}
	plan := &DeclarativePlan{Changes: []DeclarativeChange{}, ConfigApply: []DeclarativeConfigPlan{}}
	inv, invErr := BuildInventory(ctx, env)
	if invErr != nil {
		inv = nil
		plan.Warnings = append(plan.Warnings, "the servers could not be read, so file changes are not planned: "+invErr.Error())
	}
	desired, warnings, err := buildDesired(env, inv, f, cur)
	if err != nil {
		return nil, nil, err
	}
	plan.Warnings = append(plan.Warnings, warnings...)

	if desired.groups != nil {
		for _, name := range unionKeys(cur.groups, desired.groups) {
			c, inCur := cur.groups[name]
			d, inDes := desired.groups[name]
			switch {
			case !inDes:
				plan.Changes = append(plan.Changes, DeclarativeChange{Kind: "group", Name: name, Op: "delete", Before: summarizeGroup(c)})
			case !inCur:
				plan.Changes = append(plan.Changes, DeclarativeChange{Kind: "group", Name: name, Op: "create", After: summarizeGroup(d)})
			case canonicalGroup(c) != canonicalGroup(d):
				plan.Changes = append(plan.Changes, DeclarativeChange{Kind: "group", Name: name, Op: "update", Before: summarizeGroup(c), After: summarizeGroup(d)})
			}
		}
	}
	if desired.members != nil {
		for _, id := range unionKeys(cur.members, desired.members) {
			c, inCur := cur.members[id]
			d, inDes := desired.members[id]
			if !inDes {
				d = c
				d.Role, d.ProxyName, d.Software, d.Notes = "", "", "", ""
			}
			if !inCur {
				c = models.NetworkMember{ServerID: id}
			}
			if canonicalMember(c) == canonicalMember(d) {
				continue
			}
			op := "update"
			if !inCur {
				op = "create"
			}
			plan.Changes = append(plan.Changes, DeclarativeChange{Kind: "member", Name: id, Op: op, Before: summarizeMember(c), After: summarizeMember(d)})
		}
	}
	if desired.blueprints != nil {
		for _, name := range unionKeys(cur.blueprints, desired.blueprints) {
			c, inCur := cur.blueprints[name]
			d, inDes := desired.blueprints[name]
			switch {
			case !inDes:
				plan.Changes = append(plan.Changes, DeclarativeChange{Kind: "blueprint", Name: name, Op: "delete", Before: summarizeBlueprint(c)})
			case !inCur:
				plan.Changes = append(plan.Changes, DeclarativeChange{Kind: "blueprint", Name: name, Op: "create", After: summarizeBlueprint(d)})
			case canonicalBlueprint(c) != canonicalBlueprint(d):
				plan.Changes = append(plan.Changes, DeclarativeChange{Kind: "blueprint", Name: name, Op: "update", Before: summarizeBlueprint(c), After: summarizeBlueprint(d)})
			}
		}
	}
	if desired.configSets != nil {
		for _, name := range unionKeys(cur.configSets, desired.configSets) {
			c, inCur := cur.configSets[name]
			d, inDes := desired.configSets[name]
			switch {
			case !inDes:
				plan.Changes = append(plan.Changes, DeclarativeChange{Kind: "configSet", Name: name, Op: "delete", Before: summarizeConfigSet(c)})
			case !inCur:
				plan.Changes = append(plan.Changes, DeclarativeChange{Kind: "configSet", Name: name, Op: "create", After: summarizeConfigSet(d)})
			case canonicalConfigSet(c) != canonicalConfigSet(d):
				plan.Changes = append(plan.Changes, DeclarativeChange{Kind: "configSet", Name: name, Op: "update", Before: summarizeConfigSet(c), After: summarizeConfigSet(d)})
			}
		}
		if inv != nil {
			// file changes the config sets would make, computed with the file's (new) specs and groups
			planInv := inventoryWithGroups(inv, desired)
			for _, name := range sortedMapKeys(desired.configSets) {
				var spec ConfigSetSpec
				_ = json.Unmarshal([]byte(desired.configSets[name].RawSpec), &spec)
				cp, err := planConfigApply(ctx, env, planInv, spec, RestartNone)
				if err != nil {
					return nil, nil, err
				}
				cp.Action = ActionConfigApply
				cp.Hash = HashPlan(cp)
				plan.ConfigApply = append(plan.ConfigApply, DeclarativeConfigPlan{ConfigSet: name, Plan: cp})
			}
		}
	}
	existing := map[string]bool{}
	secrets, err := ListSecrets(env.DB)
	if err != nil {
		return nil, nil, err
	}
	for _, s := range secrets {
		existing[s.Name] = true
	}
	for _, name := range f.Secrets {
		if !existing[name] {
			plan.Changes = append(plan.Changes, DeclarativeChange{Kind: "secret", Name: name, Op: "missing"})
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("secret %s is not set; set it on the secrets page (values are never imported)", name))
		}
	}

	for i := range plan.Changes {
		c := &plan.Changes[i]
		c.Summary = c.Op + " " + c.Kind + " " + c.Name
		if c.Op == "missing" {
			c.Summary = c.Kind + " " + c.Name + " is not set"
		}
	}
	plan.NoOp = true
	for _, c := range plan.Changes {
		if c.Op != "missing" {
			plan.NoOp = false
		}
	}
	for _, cp := range plan.ConfigApply {
		for _, s := range cp.Plan.Steps {
			if !s.Skip {
				plan.NoOp = false
			}
		}
	}
	hashInput, _ := json.Marshal(struct {
		C []DeclarativeChange     `json:"c"`
		P []DeclarativeConfigPlan `json:"p"`
	}{plan.Changes, plan.ConfigApply})
	sum := sha256.Sum256(hashInput)
	plan.Hash = hex.EncodeToString(sum[:16])
	return plan, desired, nil
}

// inventoryWithGroups returns the inventory with groups (and member group lists) as the file wants them, so
// config set plans use the new groups.
func inventoryWithGroups(inv *Inventory, d *declDesired) *Inventory {
	if d.groups == nil {
		return inv
	}
	out := *inv
	out.Members = append([]MemberView{}, inv.Members...)
	out.Groups = nil
	byServer := map[string][]string{}
	for _, name := range sortedMapKeys(d.groups) {
		spec := groupSpecOf(d.groups[name])
		members := ResolveGroup(spec, inv.Members)
		g := d.groups[name]
		out.Groups = append(out.Groups, GroupView{Name: name, Display: g.Display, Description: g.Description, Color: g.Color,
			Servers: spec.Servers, Match: spec.Match, Vars: spec.Vars, Members: members})
		for _, id := range members {
			byServer[id] = append(byServer[id], name)
		}
	}
	for i := range out.Members {
		out.Members[i].Groups = byServer[out.Members[i].ServerID]
		if d.members != nil {
			if m, ok := d.members[out.Members[i].ServerID]; ok {
				if m.ProxyName != "" {
					out.Members[i].ProxyName = m.ProxyName
				}
				if m.Role != "" {
					out.Members[i].Role = m.Role
				}
			}
		}
	}
	return &out
}

func unionKeys[A, B any](a map[string]A, b map[string]B) []string {
	set := map[string]bool{}
	for k := range a {
		set[k] = true
	}
	for k := range b {
		set[k] = true
	}
	return sortedKeys(set)
}

// ErrDeclarativeChanged is returned by apply when the plan hash no longer matches.
var ErrDeclarativeChanged = ErrPlanChanged

// ApplyDeclarative plans the file again, refuses it when planHash is given and differs, applies the database
// changes in one transaction and starts a config-apply job for every config set with file changes (unless
// skipFiles).
func ApplyDeclarative(ctx context.Context, r *Runner, data []byte, planHash string, userID uint, skipFiles bool) (*DeclarativeResult, error) {
	env := r.Env
	plan, desired, err := planDeclarative(ctx, env, data)
	if err != nil {
		return nil, err
	}
	if planHash != "" && plan.Hash != planHash {
		return nil, ErrPlanChanged
	}
	err = env.DB.Transaction(func(tx *gorm.DB) error {
		for _, c := range plan.Changes {
			var err error
			switch c.Kind {
			case "group":
				err = applyGroup(tx, c, desired)
			case "member":
				err = applyMember(tx, c, desired)
			case "blueprint":
				err = applyBlueprint(tx, c, desired)
			case "configSet":
				err = applyConfigSet(tx, c, desired)
			}
			if err != nil {
				return fmt.Errorf("%s %s: %w", c.Kind, c.Name, err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	res := &DeclarativeResult{Plan: plan, Jobs: []JobView{}}
	if skipFiles {
		return res, nil
	}
	for _, cp := range plan.ConfigApply {
		todo := false
		for _, s := range cp.Plan.Steps {
			todo = todo || !s.Skip
		}
		if !todo {
			continue
		}
		req, _ := json.Marshal(ConfigApplyRequest{ConfigSet: cp.ConfigSet})
		job, err := r.Start(ctx, ActionConfigApply, req, "", userID, "declarative: config set "+cp.ConfigSet)
		if err != nil {
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("config set %s: %s", cp.ConfigSet, err))
			continue
		}
		if v, err := r.View(job.ID, false); err == nil {
			res.Jobs = append(res.Jobs, *v)
		}
	}
	return res, nil
}

func applyGroup(tx *gorm.DB, c DeclarativeChange, d *declDesired) error {
	if c.Op == "delete" {
		return tx.Where("name = ?", c.Name).Delete(&models.NetworkGroup{}).Error
	}
	row := d.groups[c.Name]
	if row.ID != 0 {
		var cur models.NetworkGroup
		if err := tx.First(&cur, row.ID).Error; err == nil {
			row.CreatedAt = cur.CreatedAt
		}
	}
	return tx.Save(&row).Error
}

func applyMember(tx *gorm.DB, c DeclarativeChange, d *declDesired) error {
	row, ok := d.members[c.Name]
	if !ok {
		return tx.Model(&models.NetworkMember{}).Where("server_id = ?", c.Name).
			Updates(map[string]any{"role": "", "proxy_name": "", "software": "", "notes": ""}).Error
	}
	var cur models.NetworkMember
	if err := tx.Where("server_id = ?", c.Name).First(&cur).Error; err == nil {
		return tx.Model(&models.NetworkMember{}).Where("server_id = ?", c.Name).
			Updates(map[string]any{"role": row.Role, "proxy_name": row.ProxyName, "software": row.Software, "notes": row.Notes}).Error
	}
	if emptyMember(row) {
		return nil
	}
	return tx.Create(&row).Error
}

func applyBlueprint(tx *gorm.DB, c DeclarativeChange, d *declDesired) error {
	if c.Op == "delete" {
		var row models.NetworkBlueprint
		if err := tx.Where("name = ?", c.Name).First(&row).Error; err != nil {
			return err
		}
		if err := tx.Where("blueprint_id = ?", row.ID).Delete(&models.NetworkBlueprintFile{}).Error; err != nil {
			return err
		}
		return tx.Delete(&row).Error
	}
	st := d.blueprints[c.Name]
	row := st.row
	if row.ID != 0 {
		var cur models.NetworkBlueprint
		if err := tx.First(&cur, row.ID).Error; err == nil {
			row.CreatedAt = cur.CreatedAt
		}
	}
	if err := tx.Save(&row).Error; err != nil {
		return err
	}
	if err := tx.Where("blueprint_id = ?", row.ID).Delete(&models.NetworkBlueprintFile{}).Error; err != nil {
		return err
	}
	for _, f := range st.files {
		f.ID = 0
		f.BlueprintID = row.ID
		if err := tx.Create(&f).Error; err != nil {
			return err
		}
	}
	return nil
}

func applyConfigSet(tx *gorm.DB, c DeclarativeChange, d *declDesired) error {
	if c.Op == "delete" {
		return tx.Where("name = ?", c.Name).Delete(&models.NetworkConfigSet{}).Error
	}
	row := d.configSets[c.Name]
	if row.ID != 0 {
		var cur models.NetworkConfigSet
		if err := tx.First(&cur, row.ID).Error; err == nil {
			row.CreatedAt = cur.CreatedAt
		}
	}
	return tx.Save(&row).Error
}
