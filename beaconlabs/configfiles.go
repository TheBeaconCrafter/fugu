package beaconlabs

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/pufferpanel/pufferpanel/v3"
	"go.yaml.in/yaml/v3"
)

// ConfigFile describes one of the plugin's YAML files in its data folder.
type ConfigFile struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Reload says how changes take effect.
	Reload string `json:"reload"`
}

// ConfigFiles is the allowlist of editable files. Only these names are
// accepted by the API, so no caller-supplied path ever reaches the daemon.
var ConfigFiles = []ConfigFile{
	{Name: "config.yml", Description: "Main configuration: prefix, lobby/limbo, MOTD, database, maintenance, whitelist, reports, joinme, Feather, Redis cross-proxy, legal, F3 brand", Reload: "restart (prefix and f3-brand also on 'velocity reload')"},
	{Name: "punishments.yml", Description: "Punishment messages and predefined reasons (used by /warn)", Reload: "restart"},
	{Name: "badwords.yml", Description: "Chat filter word list", Reload: "restart"},
	{Name: "servers.yml", Description: "Server guard: default action, always-allowed servers, server permissions", Reload: "serverGuardReload action ('serverguard reload')"},
	{Name: "abuse.yml", Description: "Anti-abuse module: defense mode, screening, AbuseIPDB AntiBot, Discord webhook", Reload: "restart (defense mode can be changed live with the antiAbuseMode action)"},
}

// FindConfigFile returns the allowlisted file with that name.
func FindConfigFile(name string) (ConfigFile, bool) {
	for _, f := range ConfigFiles {
		if f.Name == name {
			return f, true
		}
	}
	return ConfigFile{}, false
}

// RedactedValue replaces secret values in API responses. Sending it back
// unchanged in an edit keeps the stored secret.
const RedactedValue = "********"

// secretPaths are the keys holding credentials in each file.
var secretPaths = map[string][][]string{
	"config.yml": {{"database", "password"}, {"redis", "password"}, {"redis", "shared-secret"}},
	"abuse.yml":  {{"abuse", "antibot", "api-key"}, {"abuse", "antibot", "webhook-url"}},
}

// parseDoc parses a plugin file the way SnakeYAML reads it (see
// yamlcompat.go). Duplicate keys are kept so every occurrence can be redacted;
// lookup returns the last one, which is the value the plugin uses.
func parseDoc(content []byte) (*yaml.Node, error) {
	doc, err := parseYAMLPositions(content)
	if err != nil {
		return nil, pufferpanel.CreateError(ErrInvalidYAML.Message+": "+err.Error(), ErrInvalidYAML.Code)
	}
	if len(doc.Content) == 0 {
		return &yaml.Node{Kind: yaml.MappingNode}, nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, pufferpanel.CreateError(ErrInvalidYAML.Message+": top level must be a mapping", ErrInvalidYAML.Code)
	}
	return root, nil
}

func lookup(n *yaml.Node, path ...string) *yaml.Node {
	for _, key := range path {
		if n == nil || n.Kind != yaml.MappingNode {
			return nil
		}
		var next *yaml.Node
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == key {
				next = n.Content[i+1]
			}
		}
		n = next
	}
	return n
}

func resolveAlias(n *yaml.Node) *yaml.Node {
	seen := map[*yaml.Node]bool{}
	for n != nil && n.Kind == yaml.AliasNode {
		if seen[n] {
			return nil
		}
		seen[n] = true
		n = n.Alias
	}
	return n
}

// lookupAll is lookup over every duplicate key on the way, following YAML aliases and !!merge keys.
func lookupAll(n *yaml.Node, path ...string) []*yaml.Node {
	return lookupAllVisited(n, path, map[*yaml.Node]bool{})
}

func lookupAllVisited(n *yaml.Node, path []string, visited map[*yaml.Node]bool) []*yaml.Node {
	n = resolveAlias(n)
	if n == nil {
		return nil
	}
	if len(path) == 0 {
		return []*yaml.Node{n}
	}
	if n.Kind != yaml.MappingNode || visited[n] {
		return nil
	}
	visited[n] = true
	defer delete(visited, n)

	var out []*yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		key := n.Content[i]
		val := n.Content[i+1]
		if key.Tag == "!!merge" {
			target := resolveAlias(val)
			if target == nil {
				continue
			}
			if target.Kind == yaml.MappingNode {
				out = append(out, lookupAllVisited(target, path, visited)...)
			} else if target.Kind == yaml.SequenceNode {
				for _, elem := range target.Content {
					out = append(out, lookupAllVisited(elem, path, visited)...)
				}
			}
			continue
		}
		if key.Value == path[0] {
			out = append(out, lookupAllVisited(val, path[1:], visited)...)
		}
	}
	return out
}

// replaceScalar rewrites a single-line scalar token in the raw text, keeping
// comments and formatting of everything else.
func replaceScalar(lines []string, n *yaml.Node, replacement string) bool {
	if n == nil || n.Kind != yaml.ScalarNode || n.Line < 1 || n.Line > len(lines) {
		return false
	}
	line := lines[n.Line-1]
	// yaml.v3 columns count characters, not bytes
	runes := []rune(line)
	if n.Column-1 < 0 || n.Column-1 > len(runes) {
		return false
	}
	start := len(string(runes[:n.Column-1]))
	end := len(line)
	rest := line[start:]
	switch n.Style {
	case yaml.DoubleQuotedStyle:
		i := 1
		for i < len(rest) {
			if rest[i] == '\\' {
				i += 2
				continue
			}
			if rest[i] == '"' {
				break
			}
			i++
		}
		if i >= len(rest) {
			return false
		}
		end = start + i + 1
	case yaml.SingleQuotedStyle:
		i := 1
		for i < len(rest) {
			if rest[i] == '\'' {
				if i+1 < len(rest) && rest[i+1] == '\'' {
					i += 2
					continue
				}
				break
			}
			i++
		}
		if i >= len(rest) {
			return false
		}
		end = start + i + 1
	case 0:
		// a plain scalar is its value verbatim; this also ends it before a
		// flow indicator like "}" or ","
		if n.Value != "" && strings.HasPrefix(rest, n.Value) {
			end = start + len(n.Value)
			break
		}
		if idx := strings.Index(rest, " #"); idx >= 0 {
			end = start + idx
		}
		end = start + len(strings.TrimRight(line[start:end], " \t"))
	default:
		// block scalars (| >) span lines; leave them alone
		return false
	}
	lines[n.Line-1] = line[:start] + replacement + line[end:]
	return true
}

func quoteYAML(v string) string {
	// yaml.Marshal targets block style and leaves flow indicators (,[]:{}) unquoted;
	// whenever v contains any of those or newlines, emit a JSON/YAML double-quoted scalar.
	if strings.ContainsAny(v, ",[]{}:#\r\n") {
		return doubleQuoteYAML(v)
	}
	out, err := yaml.Marshal(v)
	if err != nil {
		return `""`
	}
	s := strings.TrimSuffix(string(out), "\n")
	if strings.Contains(s, "\n") {
		return doubleQuoteYAML(v)
	}
	return s
}

func doubleQuoteYAML(v string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return `""`
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

// RedactConfig replaces credentials in a config file with RedactedValue and
// returns the list of redacted keys (dotted).
func RedactConfig(name string, content []byte) ([]byte, []string, error) {
	paths := secretPaths[name]
	if len(paths) == 0 {
		return content, []string{}, nil
	}
	root, err := parseDoc(content)
	if err != nil {
		// not valid YAML: never risk returning the raw secrets
		return nil, nil, err
	}
	lines := strings.Split(string(content), "\n")
	redacted := []string{}
	type target struct {
		n    *yaml.Node
		path []string
	}
	type pos struct{ line, col int }
	seenPos := map[pos]bool{}
	var targets []target
	for _, p := range paths {
		found := false
		// every occurrence, so a duplicate key, alias, or merge cannot leak a secret
		for _, n := range lookupAll(root, p...) {
			if n == nil {
				continue
			}
			if n.Kind != yaml.ScalarNode {
				// non-scalar value under a secret key: fail closed instead of leaking
				return nil, nil, pufferpanel.CreateError("cannot redact "+strings.Join(p, ".")+" (use a single-line scalar value)", ErrInvalidYAML.Code)
			}
			if n.Value == "" {
				continue
			}
			if n.Anchor != "" {
				// anchored secret node cannot be safely rewritten in place without disturbing anchor syntax
				return nil, nil, pufferpanel.CreateError("cannot redact anchored secret "+strings.Join(p, "."), ErrInvalidYAML.Code)
			}
			found = true
			key := pos{n.Line, n.Column}
			if seenPos[key] {
				continue
			}
			seenPos[key] = true
			targets = append(targets, target{n, p})
		}
		if found {
			redacted = append(redacted, strings.Join(p, "."))
		}
	}
	// bottom up, right to left, so earlier positions stay valid
	sort.Slice(targets, func(i, j int) bool {
		if targets[i].n.Line != targets[j].n.Line {
			return targets[i].n.Line > targets[j].n.Line
		}
		return targets[i].n.Column > targets[j].n.Column
	})
	for _, tg := range targets {
		if !replaceScalar(lines, tg.n, `"`+RedactedValue+`"`) {
			return nil, nil, pufferpanel.CreateError("cannot redact "+strings.Join(tg.path, ".")+" (use a single-line value)", ErrInvalidYAML.Code)
		}
	}
	return []byte(strings.Join(lines, "\n")), redacted, nil
}

// secretHostGuard maps a secret key in config.yml to the host key whose destination
// must not change while keeping the redacted placeholder.
var secretHostGuard = map[string][]string{
	"database.password":   {"database", "host"},
	"redis.password":      {"redis", "host"},
	"redis.shared-secret": {"redis", "host"},
}

func scalarString(root *yaml.Node, path ...string) string {
	n := resolveAlias(lookup(root, path...))
	if n == nil || n.Kind != yaml.ScalarNode {
		return ""
	}
	return strings.TrimSpace(n.Value)
}

// RestoreSecrets puts the stored secrets back where the edited content still
// carries RedactedValue.
func RestoreSecrets(name string, edited, original []byte) ([]byte, error) {
	paths := secretPaths[name]
	if len(paths) == 0 {
		return edited, nil
	}
	newRoot, err := parseDoc(edited)
	if err != nil {
		return nil, err
	}
	var oldRoot *yaml.Node
	if len(original) > 0 {
		oldRoot, _ = parseDoc(original)
	}
	lines := strings.Split(string(edited), "\n")
	// replace from the bottom up so earlier line/column positions stay valid
	type rep struct {
		n *yaml.Node
		v string
	}
	type pos struct{ line, col int }
	seenPos := map[pos]bool{}
	var reps []rep
	for _, p := range paths {
		dotted := strings.Join(p, ".")
		olds := lookupAll(oldRoot, p...)
		for i, n := range lookupAll(newRoot, p...) {
			if n == nil || n.Kind != yaml.ScalarNode || n.Value != RedactedValue {
				continue
			}
			// the same occurrence of a duplicate key, else the effective (last) one
			old := ""
			o := resolveAlias(lookup(oldRoot, p...))
			if i < len(olds) {
				o = olds[i]
			}
			if o != nil && o.Kind == yaml.ScalarNode {
				old = o.Value
			}
			if name == "config.yml" && old != "" {
				if hostPath, guarded := secretHostGuard[dotted]; guarded {
					oldHost := scalarString(oldRoot, hostPath...)
					newHost := scalarString(newRoot, hostPath...)
					if oldHost != "" && !strings.EqualFold(oldHost, newHost) {
						return nil, pufferpanel.CreateError("changing "+strings.Join(hostPath, ".")+" requires re-entering "+dotted, ErrInvalidYAML.Code)
					}
				}
			}
			key := pos{n.Line, n.Column}
			if seenPos[key] {
				continue
			}
			seenPos[key] = true
			reps = append(reps, rep{n, old})
		}
	}
	sort.Slice(reps, func(i, j int) bool {
		if reps[i].n.Line != reps[j].n.Line {
			return reps[i].n.Line < reps[j].n.Line
		}
		return reps[i].n.Column < reps[j].n.Column
	})
	for i := len(reps) - 1; i >= 0; i-- {
		if !replaceScalar(lines, reps[i].n, quoteYAML(reps[i].v)) {
			return nil, ErrInvalidYAML
		}
	}
	return []byte(strings.Join(lines, "\n")), nil
}

// ParseConfig decodes a config file into JSON-friendly data with secrets redacted.
func ParseConfig(name string, content []byte) (map[string]any, error) {
	redacted, _, err := RedactConfig(name, content)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	if err = decodeYAML(redacted, &out); err != nil {
		return nil, pufferpanel.CreateError(ErrInvalidYAML.Message+": "+err.Error(), ErrInvalidYAML.Code)
	}
	return out, nil
}

// kind checks used by ValidateConfig
type kind int

const (
	kBool kind = iota
	kInt
	kString
	kSeq
	kMap
)

func checkKind(root *yaml.Node, k kind, path ...string) error {
	n := lookup(root, path...)
	if n == nil {
		return nil
	}
	if n.Kind == yaml.ScalarNode && n.Tag == "!!null" {
		return nil
	}
	ok := false
	switch k {
	case kBool:
		ok = n.Kind == yaml.ScalarNode && n.Tag == "!!bool"
	case kInt:
		ok = n.Kind == yaml.ScalarNode && n.Tag == "!!int"
	case kString:
		ok = n.Kind == yaml.ScalarNode
	case kSeq:
		ok = n.Kind == yaml.SequenceNode
	case kMap:
		ok = n.Kind == yaml.MappingNode
	}
	if !ok {
		names := map[kind]string{kBool: "a boolean", kInt: "an integer", kString: "a string", kSeq: "a list", kMap: "a mapping"}
		return pufferpanel.CreateError(fmt.Sprintf("%s must be %s (line %d)", strings.Join(path, "."), names[k], n.Line), ErrInvalidYAML.Code)
	}
	return nil
}

type check struct {
	k    kind
	path []string
}

func c(k kind, path ...string) check { return check{k, path} }

var fileChecks = map[string][]check{
	"config.yml": {
		c(kString, "prefix"), c(kString, "lobby-server"), c(kString, "limbo-server"),
		c(kMap, "motd"), c(kInt, "motd", "max-players"), c(kInt, "motd", "version-protocol"), c(kMap, "motd", "hosts"),
		c(kMap, "database"), c(kBool, "database", "enabled"), c(kString, "database", "host"), c(kInt, "database", "port"),
		c(kString, "database", "database"), c(kString, "database", "username"), c(kInt, "database", "pool-size"),
		c(kMap, "maintenance"), c(kBool, "maintenance", "enabled"), c(kString, "maintenance", "kick-message"),
		c(kMap, "whitelist"), c(kBool, "whitelist", "enabled"),
		c(kMap, "reports"), c(kInt, "reports", "cooldown-seconds"),
		c(kMap, "joinme"), c(kInt, "joinme", "cooldown-seconds"),
		c(kMap, "feather"), c(kBool, "feather", "enabled"), c(kMap, "feather", "discord"), c(kBool, "feather", "discord", "enabled"),
		c(kMap, "redis"), c(kBool, "redis", "enabled"), c(kInt, "redis", "port"), c(kString, "redis", "proxy-id"),
		c(kBool, "redis", "allow-double-join"), c(kInt, "redis", "connect-timeout-ms"), c(kInt, "redis", "reconnect-interval-ms"),
		c(kMap, "legal"), c(kBool, "legal", "enabled"), c(kBool, "legal", "show-on-first-join"), c(kBool, "legal", "enforce-accept"),
		c(kMap, "legal", "tos"), c(kBool, "legal", "tos", "enabled"), c(kMap, "legal", "privacy"), c(kBool, "legal", "privacy", "enabled"),
		c(kMap, "f3-brand"), c(kInt, "f3-brand", "delay-ms"),
	},
	"punishments.yml": {c(kMap, "messages"), c(kMap, "predefined-reasons")},
	"badwords.yml":    {c(kSeq, "badwords")},
	"servers.yml":     {c(kString, "default-action"), c(kSeq, "always-allowed"), c(kMap, "permissions")},
	"abuse.yml": {
		c(kMap, "abuse"), c(kBool, "abuse", "module-enabled"), c(kString, "abuse", "defense-mode"), c(kString, "abuse", "screening-server"),
		c(kInt, "abuse", "screening-timeout"), c(kMap, "abuse", "antibot"), c(kInt, "abuse", "antibot", "daily-limit"),
		c(kInt, "abuse", "antibot", "min-confidence-score"), c(kInt, "abuse", "antibot", "force-ban-score"),
		c(kInt, "abuse", "antibot", "screening-score"), c(kBool, "abuse", "antibot", "screen-data-centers"),
		c(kSeq, "abuse", "antibot", "screen-countries"), c(kInt, "abuse", "antibot", "webhook-cooldown-minutes"),
	},
}

// ValidateConfig checks that content is a YAML mapping with the value types
// the plugin expects for the given file.
func ValidateConfig(name string, content []byte) error {
	if _, ok := FindConfigFile(name); !ok {
		return ErrUnknownFile
	}
	if len(content) > MaxFileSize {
		return ErrTooLarge
	}
	root, err := parseDoc(content)
	if err != nil {
		return err
	}
	for _, ch := range fileChecks[name] {
		if err = checkKind(root, ch.k, ch.path...); err != nil {
			return err
		}
	}

	invalid := func(msg string) error { return pufferpanel.CreateError(msg, ErrInvalidYAML.Code) }

	switch name {
	case "config.yml":
		if n := lookup(root, "database", "port"); n != nil && n.Tag == "!!int" {
			var p int
			if n.Decode(&p) != nil || p < 1 || p > 65535 {
				return invalid("database.port must be between 1 and 65535")
			}
		}
	case "servers.yml":
		if n := lookup(root, "default-action"); n != nil && n.Kind == yaml.ScalarNode {
			if v := strings.ToUpper(n.Value); v != "ALLOW" && v != "BLOCK" {
				return invalid("default-action must be ALLOW or BLOCK")
			}
		}
		if n := lookup(root, "permissions"); n != nil {
			for i := 0; i+1 < len(n.Content); i += 2 {
				if n.Content[i+1].Kind != yaml.ScalarNode {
					return invalid("permissions." + n.Content[i].Value + " must be a permission string")
				}
			}
		}
	case "badwords.yml":
		if n := lookup(root, "badwords"); n != nil {
			for _, w := range n.Content {
				if w.Kind != yaml.ScalarNode {
					return invalid(fmt.Sprintf("badwords entries must be strings (line %d)", w.Line))
				}
			}
		}
	case "abuse.yml":
		if n := lookup(root, "abuse", "defense-mode"); n != nil && n.Kind == yaml.ScalarNode {
			if _, err := NormalizeDefenseMode(n.Value); err != nil {
				return err
			}
		}
	case "punishments.yml":
		if n := lookup(root, "predefined-reasons"); n != nil {
			for i := 0; i+1 < len(n.Content); i += 2 {
				key, v := n.Content[i].Value, n.Content[i+1]
				if v.Kind != yaml.MappingNode {
					return invalid("predefined-reasons." + key + " must be a mapping")
				}
				if t := lookup(v, "type"); t != nil {
					if _, err := NormalizePunishmentType(t.Value); err != nil {
						return invalid("predefined-reasons." + key + ".type must be ban, mute, kick or warn")
					}
				}
				if d := lookup(v, "duration"); d != nil && d.Value != "0" && d.Value != "" {
					if _, err := NormalizeDuration(d.Value); err != nil {
						return invalid("predefined-reasons." + key + ".duration: " + err.Error())
					}
				}
			}
		}
	}
	return nil
}

// PluginDBConfig is the database section of the plugin's config.yml.
type PluginDBConfig struct {
	Enabled  bool   `json:"enabled"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Database string `json:"database"`
	Username string `json:"username"`
	Password string `json:"-"`
	// Path is the file that was read (relative to the server root).
	Path string `json:"path,omitempty"`
	// Warning is set when the rest of config.yml did not parse and only the
	// database section was read.
	Warning string `json:"warning,omitempty"`
}

type pluginDBSection struct {
	Enabled  bool   `yaml:"enabled"`
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	Database string `yaml:"database"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

// ReadPluginDBConfig extracts the database section of config.yml. It reads
// what SnakeYAML (the plugin's parser) accepts; when another part of the
// file is broken it still reads the database section on its own and sets
// Warning.
func ReadPluginDBConfig(content []byte) (PluginDBConfig, error) {
	var cfg struct {
		Database pluginDBSection `yaml:"database"`
	}
	warning := ""
	err := decodeYAML(content, &cfg)
	if err != nil {
		warning = "only the database section was read, the rest of config.yml has an error: " + err.Error()
		cfg.Database = pluginDBSection{}
		section := extractSection(content, "database")
		if section == nil {
			return PluginDBConfig{}, pufferpanel.CreateError(ErrInvalidYAML.Message+": "+err.Error(), ErrInvalidYAML.Code)
		}
		if serr := decodeYAML(section, &cfg); serr != nil {
			// last resort: plain "key: value" lines
			v := scrapeSection(content, "database")
			if v["host"] == "" && v["database"] == "" && v["username"] == "" {
				return PluginDBConfig{}, pufferpanel.CreateError(ErrInvalidYAML.Message+": "+err.Error(), ErrInvalidYAML.Code)
			}
			port, _ := strconv.Atoi(v["port"])
			cfg.Database = pluginDBSection{
				Enabled: strings.EqualFold(v["enabled"], "true"), Host: v["host"], Port: port,
				Database: v["database"], Username: v["username"], Password: v["password"],
			}
		}
	}
	d := cfg.Database
	out := PluginDBConfig{Enabled: d.Enabled, Host: d.Host, Port: d.Port, Database: d.Database, Username: d.Username, Password: d.Password, Warning: warning}
	if out.Host == "" {
		out.Host = "localhost"
	}
	if out.Port == 0 {
		out.Port = 3306
	}
	return out, nil
}

// PluginState is the live-ish state that lives in the plugin's YAML files.
type PluginState struct {
	DatabaseEnabled    bool               `json:"databaseEnabled"`
	MaintenanceEnabled bool               `json:"maintenanceEnabled"`
	WhitelistEnabled   bool               `json:"whitelistEnabled"`
	LegalEnabled       bool               `json:"legalEnabled"`
	FeatherEnabled     bool               `json:"featherEnabled"`
	RedisEnabled       bool               `json:"redisEnabled"`
	ProxyID            string             `json:"proxyId"`
	LobbyServer        string             `json:"lobbyServer"`
	LimboServer        string             `json:"limboServer"`
	AbuseModuleEnabled bool               `json:"abuseModuleEnabled"`
	DefenseMode        string             `json:"defenseMode"`
	MinConfidenceScore int64              `json:"minConfidenceScore"`
	PredefinedReasons  []PredefinedReason `json:"predefinedReasons"`
}

// PredefinedReason is an entry of punishments.yml predefined-reasons (the
// reason keys /warn accepts).
type PredefinedReason struct {
	Key      string `json:"key"`
	Type     string `json:"type"`
	Duration string `json:"duration"`
	Reason   string `json:"reason"`
}

// ReadPluginState merges what the UI needs from config.yml, abuse.yml and
// punishments.yml (any of them may be nil when missing).
func ReadPluginState(configYml, abuseYml, punishmentsYml []byte) PluginState {
	st := PluginState{DefenseMode: "normal", MinConfidenceScore: 90, PredefinedReasons: []PredefinedReason{}}
	var cfg struct {
		Lobby    string `yaml:"lobby-server"`
		Limbo    string `yaml:"limbo-server"`
		Database struct {
			Enabled bool `yaml:"enabled"`
		} `yaml:"database"`
		Maintenance struct {
			Enabled bool `yaml:"enabled"`
		} `yaml:"maintenance"`
		Whitelist struct {
			Enabled bool `yaml:"enabled"`
		} `yaml:"whitelist"`
		Legal struct {
			Enabled bool `yaml:"enabled"`
		} `yaml:"legal"`
		Feather struct {
			Enabled bool `yaml:"enabled"`
		} `yaml:"feather"`
		Redis struct {
			Enabled bool   `yaml:"enabled"`
			ProxyID string `yaml:"proxy-id"`
		} `yaml:"redis"`
	}
	if configYml != nil {
		// a broken section elsewhere (e.g. the MOTD) must not hide the toggles
		_ = decodeYAMLSections(configYml, &cfg, "lobby-server", "limbo-server", "database", "maintenance", "whitelist", "legal", "feather", "redis")
		st.DatabaseEnabled = cfg.Database.Enabled
		st.MaintenanceEnabled = cfg.Maintenance.Enabled
		st.WhitelistEnabled = cfg.Whitelist.Enabled
		st.LegalEnabled = cfg.Legal.Enabled
		st.FeatherEnabled = cfg.Feather.Enabled
		st.RedisEnabled = cfg.Redis.Enabled
		st.ProxyID = cfg.Redis.ProxyID
		st.LobbyServer = cfg.Lobby
		st.LimboServer = cfg.Limbo
	}
	var abuse struct {
		Abuse struct {
			ModuleEnabled *bool  `yaml:"module-enabled"`
			DefenseMode   string `yaml:"defense-mode"`
			AntiBot       struct {
				MinConfidence *int64 `yaml:"min-confidence-score"`
			} `yaml:"antibot"`
		} `yaml:"abuse"`
	}
	if abuseYml != nil && decodeYAML(abuseYml, &abuse) == nil {
		st.AbuseModuleEnabled = abuse.Abuse.ModuleEnabled == nil || *abuse.Abuse.ModuleEnabled
		if abuse.Abuse.DefenseMode != "" {
			st.DefenseMode = strings.ToLower(abuse.Abuse.DefenseMode)
		}
		if abuse.Abuse.AntiBot.MinConfidence != nil {
			st.MinConfidenceScore = *abuse.Abuse.AntiBot.MinConfidence
		}
	}
	if punishmentsYml != nil {
		if root, err := parseDoc(punishmentsYml); err == nil {
			if n := lookup(root, "predefined-reasons"); n != nil && n.Kind == yaml.MappingNode {
				for i := 0; i+1 < len(n.Content); i += 2 {
					var pr PredefinedReason
					_ = n.Content[i+1].Decode(&struct {
						Type     *string `yaml:"type"`
						Duration *string `yaml:"duration"`
						Reason   *string `yaml:"reason"`
					}{&pr.Type, &pr.Duration, &pr.Reason})
					pr.Key = strings.ToLower(n.Content[i].Value)
					st.PredefinedReasons = append(st.PredefinedReasons, pr)
				}
			}
		}
	}
	return st
}

// BuildBadwords renders badwords.yml from a word list.
func BuildBadwords(words []string) ([]byte, error) {
	clean := []string{}
	seen := map[string]bool{}
	for _, w := range words {
		w = strings.TrimSpace(w)
		if w == "" || seen[strings.ToLower(w)] {
			continue
		}
		if _, err := CleanText(w, true); err != nil {
			return nil, err
		}
		seen[strings.ToLower(w)] = true
		clean = append(clean, w)
	}
	out, err := yaml.Marshal(map[string][]string{"badwords": clean})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ReadBadwords returns the word list of badwords.yml.
func ReadBadwords(content []byte) ([]string, error) {
	var v struct {
		Badwords []string `yaml:"badwords"`
	}
	if err := decodeYAML(content, &v); err != nil {
		return nil, pufferpanel.CreateError(ErrInvalidYAML.Message+": "+err.Error(), ErrInvalidYAML.Code)
	}
	if v.Badwords == nil {
		v.Badwords = []string{}
	}
	return v.Badwords, nil
}
