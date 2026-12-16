package restic

import (
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Draft is a profile drafted from a backup script. Fields the script does not set stay empty.
type Draft struct {
	Name         string            `json:"name"`
	Repository   string            `json:"repository"`
	Password     string            `json:"password,omitempty"`
	Env          map[string]string `json:"env,omitempty"`
	Host         string            `json:"host"`
	Tags         []string          `json:"tags"`
	Paths        []string          `json:"paths"`
	AllowedRoots []string          `json:"allowedRoots"`
	Excludes     []string          `json:"excludes"`
	Flags        []string          `json:"flags"`
	InitRepo     bool              `json:"initRepo"`
	Retention
}

// Note is something the importer could not map, or wants the user to check.
type Note struct {
	// Level is info or warning.
	Level   string `json:"level"`
	Line    int    `json:"line,omitempty"`
	Message string `json:"message"`
}

// ImportResult is the answer of POST /api/restic/import-script.
type ImportResult struct {
	Profile Draft  `json:"profile"`
	Notes   []Note `json:"notes"`
}

// DefaultServersFolders are where PufferPanel and Fugu keep servers by default. Imported paths outside them are
// added to the draft's allowed roots (with a warning), because Fugu only backs up the servers folder unless told.
var DefaultServersFolders = []string{"/var/lib/pufferpanel/servers", "/var/lib/fugu/servers"}

// MaxScript is the largest script the importer reads.
const MaxScript = 256 * 1024

var assignPattern = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)(\+?)=(.*)$`)

type scriptParser struct {
	vars   map[string][]string
	arrays map[string]bool
	notes  []Note
	draft  Draft
	line   int
	found  bool
}

// ParseScript reads a bash backup script and drafts a profile from its variables, exports and restic commands.
// The script is never executed: only assignments, export and restic invocations are understood, everything else
// is reported in the notes.
func ParseScript(script string) ImportResult {
	p := &scriptParser{vars: map[string][]string{}, arrays: map[string]bool{}}
	p.draft.Env = map[string]string{}
	if len(script) > MaxScript {
		p.note("warning", "the script is larger than 256 KB; only the beginning was read")
		script = script[:MaxScript]
	}
	for _, stmt := range splitStatements(script) {
		p.line = stmt.line
		p.statement(stmt.text)
	}
	if !p.found {
		p.note("warning", "no restic backup command found")
	}
	d := &p.draft
	if d.Repository == "" {
		p.note("warning", "no repository found (-r/--repo or RESTIC_REPOSITORY); enter it")
	}
	if d.Password == "" {
		p.note("info", "paste the repository password: Fugu stores it encrypted")
	}
	if len(d.Env) == 0 {
		d.Env = nil
	}
	for _, pth := range d.Paths {
		inDefault := false
		for _, f := range DefaultServersFolders {
			inDefault = inDefault || Within(pth, f)
		}
		if !inDefault && !containsString(d.AllowedRoots, pth) {
			d.AllowedRoots = append(d.AllowedRoots, pth)
			p.note("warning", fmt.Sprintf("%s is outside the servers folder; it was added to the allowed roots, check that Fugu's service user can read it", pth))
		}
	}
	if d.Name == "" {
		d.Name = "imported"
		if d.Host != "" {
			d.Name = d.Host
		}
	}
	if d.Tags == nil {
		d.Tags = []string{}
	}
	if d.Paths == nil {
		d.Paths = []string{}
	}
	if d.AllowedRoots == nil {
		d.AllowedRoots = []string{}
	}
	if d.Excludes == nil {
		d.Excludes = []string{}
	}
	if d.Flags == nil {
		d.Flags = []string{}
	}
	if p.notes == nil {
		p.notes = []Note{}
	}
	return ImportResult{Profile: *d, Notes: p.notes}
}

func containsString(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func (p *scriptParser) note(level, msg string) {
	p.notes = append(p.notes, Note{Level: level, Line: p.line, Message: msg})
}

type statement struct {
	line int
	text string
}

// splitStatements joins continued lines and multi-line arrays, drops comments, and splits on newlines and ';'.
func splitStatements(script string) []statement {
	var out []statement
	var cur strings.Builder
	startLine := 0
	inSingle, inDouble, escaped := false, false, false
	parens := 0
	inComment := false
	lineNo := 1
	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			out = append(out, statement{line: startLine, text: s})
		}
		cur.Reset()
		startLine = 0
	}
	for _, r := range script {
		if inComment {
			if r == '\n' {
				inComment = false
			} else {
				continue
			}
		}
		if startLine == 0 && r != '\n' && r != ' ' && r != '\t' {
			startLine = lineNo
		}
		switch {
		case escaped:
			escaped = false
			if r == '\n' {
				// line continuation: drop the backslash
				s := cur.String()
				cur.Reset()
				cur.WriteString(strings.TrimSuffix(s, "\\"))
				cur.WriteRune(' ')
				lineNo++
				continue
			}
			cur.WriteRune(r)
			continue
		case r == '\\' && !inSingle:
			escaped = true
			cur.WriteRune(r)
			continue
		case r == '\'' && !inDouble:
			inSingle = !inSingle
		case r == '"' && !inSingle:
			inDouble = !inDouble
		case r == '#' && !inSingle && !inDouble && (cur.Len() == 0 || endsWithSpace(cur.String())):
			inComment = true
			continue
		case r == '(' && !inSingle && !inDouble:
			parens++
		case r == ')' && !inSingle && !inDouble && parens > 0:
			parens--
		}
		if r == '\n' {
			lineNo++
			if inSingle || inDouble || parens > 0 {
				cur.WriteRune(' ')
				continue
			}
			flush()
			continue
		}
		if r == ';' && !inSingle && !inDouble && parens == 0 {
			flush()
			continue
		}
		cur.WriteRune(r)
	}
	flush()
	return out
}

func endsWithSpace(s string) bool {
	return strings.HasSuffix(s, " ") || strings.HasSuffix(s, "\t") || strings.HasSuffix(s, "(")
}

// word is a shell word after expansion. quotedArray marks "${ARR[@]}" expansions (one word per element).
func (p *scriptParser) words(text string) ([]string, bool) {
	var out []string
	var cur strings.Builder
	has := false
	inSingle, inDouble := false, false
	ok := true
	rs := []rune(text)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == '\\' && !inSingle && i+1 < len(rs):
			i++
			cur.WriteRune(rs[i])
			has = true
		case r == '\'' && !inDouble:
			inSingle = !inSingle
			has = true
		case r == '"' && !inSingle:
			inDouble = !inDouble
			has = true
		case r == '$' && !inSingle:
			name, consumed, isArray, unknown := p.varRef(rs[i:])
			if consumed == 0 {
				cur.WriteRune(r)
				has = true
				continue
			}
			i += consumed - 1
			vals, known := p.vars[name]
			if unknown || (!known && name != "") {
				ok = false
				p.note("warning", fmt.Sprintf("$%s is not set in the script; left as it is", name))
				cur.WriteString("$" + name)
				has = true
				continue
			}
			if isArray && len(vals) != 1 {
				// "${ARR[@]}": each element is a word
				if has || cur.Len() > 0 {
					out = append(out, cur.String())
					cur.Reset()
					has = false
				}
				out = append(out, vals...)
				continue
			}
			cur.WriteString(strings.Join(vals, " "))
			has = true
		case (r == ' ' || r == '\t') && !inSingle && !inDouble:
			if has || cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
				has = false
			}
		default:
			cur.WriteRune(r)
			has = true
		}
	}
	if has || cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out, ok
}

var (
	bracedVar = regexp.MustCompile(`^\$\{([A-Za-z_][A-Za-z0-9_]*)(\[[@*0-9]+\])?\}`)
	plainVar  = regexp.MustCompile(`^\$([A-Za-z_][A-Za-z0-9_]*)`)
)

// varRef reads a variable reference at the start of rs.
func (p *scriptParser) varRef(rs []rune) (name string, consumed int, isArray bool, unknown bool) {
	s := string(rs)
	if m := bracedVar.FindStringSubmatch(s); m != nil {
		idx := m[2]
		isArray = idx == "[@]" || idx == "[*]"
		if idx != "" && !isArray {
			n, _ := strconv.Atoi(strings.Trim(idx, "[]"))
			vals := p.vars[m[1]]
			if n < len(vals) {
				p.vars["\x00idx"] = []string{vals[n]}
				return "\x00idx", len([]rune(m[0])), false, false
			}
			return m[1], len([]rune(m[0])), false, true
		}
		return m[1], len([]rune(m[0])), isArray, false
	}
	if m := plainVar.FindStringSubmatch(s); m != nil {
		return m[1], len([]rune(m[0])), false, false
	}
	if strings.HasPrefix(s, "${") || strings.HasPrefix(s, "$(") {
		end := strings.IndexAny(s, "})")
		if end < 0 {
			end = len(s) - 1
		}
		return strings.TrimLeft(s[:end+1], "${("), end + 1, false, true
	}
	return "", 0, false, false
}

func (p *scriptParser) statement(text string) {
	text = strings.TrimSpace(text)
	switch {
	case strings.HasPrefix(text, "#!"), text == "set -e", strings.HasPrefix(text, "set "):
		return
	case strings.HasPrefix(text, "export "):
		for _, part := range splitAssignments(strings.TrimSpace(text[len("export "):])) {
			if m := assignPattern.FindStringSubmatch(part); m != nil {
				p.assign(m[1], m[3], m[2] == "+")
				continue
			}
			p.exported(part)
		}
		return
	}
	if m := assignPattern.FindStringSubmatch(text); m != nil && !strings.Contains(strings.SplitN(text, "=", 2)[0], " ") {
		// VAR=value, or VAR=value cmd ...: only plain assignments are read
		rest := strings.TrimSpace(m[3])
		if !strings.HasPrefix(rest, "(") {
			if ws, _ := p.words(rest); len(ws) > 1 {
				p.command(text)
				return
			}
		}
		p.assign(m[1], m[3], m[2] == "+")
		return
	}
	p.command(text)
}

// splitAssignments splits "A=1 B=2" (export with several names) on unquoted spaces.
func splitAssignments(s string) []string {
	var out []string
	var cur strings.Builder
	inS, inD, parens := false, false, 0
	for _, r := range s {
		switch {
		case r == '\'' && !inD:
			inS = !inS
		case r == '"' && !inS:
			inD = !inD
		case r == '(' && !inS && !inD:
			parens++
		case r == ')' && !inS && !inD:
			parens--
		case r == ' ' && !inS && !inD && parens == 0:
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteRune(r)
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func (p *scriptParser) assign(name, raw string, appendTo bool) {
	raw = strings.TrimSpace(raw)
	var vals []string
	if strings.HasPrefix(raw, "(") && strings.HasSuffix(raw, ")") {
		vals, _ = p.words(raw[1 : len(raw)-1])
		p.arrays[name] = true
	} else {
		if strings.Contains(raw, "$(") || strings.Contains(raw, "`") {
			p.note("warning", fmt.Sprintf("%s is set by a command substitution, which Fugu does not run", name))
		}
		ws, _ := p.words(raw)
		vals = []string{strings.Join(ws, " ")}
	}
	if appendTo {
		vals = append(append([]string{}, p.vars[name]...), vals...)
	}
	p.vars[name] = vals
	p.envVar(name, vals)
}

// exported handles variables restic reads from the environment.
func (p *scriptParser) exported(name string) {
	if vals, ok := p.vars[name]; ok {
		p.envVar(name, vals)
	}
}

func (p *scriptParser) envVar(name string, vals []string) {
	val := strings.Join(vals, " ")
	switch name {
	case "RESTIC_REPOSITORY":
		p.draft.Repository = val
	case "RESTIC_PASSWORD":
		p.draft.Password = val
		p.note("warning", "the script contains the repository password in plain text; it was put in the draft, remove it from the script")
	case "RESTIC_PASSWORD_FILE":
		p.passwordFile(val)
	case "RESTIC_PASSWORD_COMMAND":
		p.note("warning", "the password comes from a command (RESTIC_PASSWORD_COMMAND); Fugu does not run it, paste the password")
	case "RESTIC_REPOSITORY_FILE":
		p.note("warning", fmt.Sprintf("the repository is read from %s; enter it", val))
	case "RCLONE_CONFIG":
		p.note("info", fmt.Sprintf("rclone reads its config from %s; paste the content of that file (the remotes the repository uses) into the profile's rclone config", val))
	case "RESTIC_HOST", "RESTIC_CACHE_DIR", "RESTIC_COMPRESSION", "RESTIC_PACK_SIZE", "RESTIC_READ_CONCURRENCY":
		if name == "RESTIC_COMPRESSION" {
			if f, err := NormalizeFlags([]string{"--compression=" + val}); err == nil {
				p.addFlags(f)
				return
			}
		}
		p.note("info", fmt.Sprintf("%s is not used by Fugu profiles", name))
	default:
		if isBackendEnv(name) {
			p.draft.Env[name] = val
			p.note("info", fmt.Sprintf("%s was added to the profile's environment (stored encrypted)", name))
		}
	}
}

// isBackendEnv reports whether a variable configures a restic backend (S3, B2, Azure, GCS, Swift, rclone).
func isBackendEnv(name string) bool {
	for _, prefix := range []string{"AWS_", "B2_", "AZURE_", "GOOGLE_", "OS_", "ST_", "RCLONE_", "RESTIC_REST_"} {
		if strings.HasPrefix(name, prefix) {
			return name != "RCLONE_CONFIG"
		}
	}
	return false
}

func (p *scriptParser) passwordFile(file string) {
	if file == "" {
		return
	}
	p.note("warning", fmt.Sprintf("the password is read from %s; Fugu cannot read that file, paste the password (for example: sudo cat %s)", file, file))
}

func (p *scriptParser) addFlags(flags []string) {
	merged, err := NormalizeFlags(append(append([]string{}, p.draft.Flags...), flags...))
	if err == nil {
		p.draft.Flags = merged
	}
}

func (p *scriptParser) command(text string) {
	words, _ := p.words(text)
	// leading VAR=value assignments of the command
	for len(words) > 0 {
		if m := assignPattern.FindStringSubmatch(words[0]); m != nil {
			p.vars[m[1]] = []string{m[3]}
			p.envVar(m[1], []string{m[3]})
			words = words[1:]
			continue
		}
		break
	}
	for len(words) > 0 && (words[0] == "sudo" || words[0] == "exec" || words[0] == "nice" || words[0] == "ionice" || words[0] == "command" || words[0] == "time") {
		words = words[1:]
		for len(words) > 0 && strings.HasPrefix(words[0], "-") {
			words = words[1:]
		}
	}
	if len(words) == 0 {
		return
	}
	if path.Base(words[0]) != "restic" {
		if !isHarmless(words[0]) {
			p.note("info", fmt.Sprintf("ignored: %s", truncateNote(text)))
		}
		return
	}
	p.restic(words[1:])
}

func isHarmless(cmd string) bool {
	switch cmd {
	case "echo", "printf", "date", "exit", "fi", "then", "else", "done", "do", "true", "false", "unset", "local", "readonly", "declare":
		return true
	}
	return false
}

func truncateNote(s string) string {
	if len(s) > 120 {
		return s[:120] + "…"
	}
	return s
}

// valueFlags are restic flags that take a value as the next word.
var valueFlags = map[string]bool{
	"-r": true, "--repo": true, "--repository": true, "--repository-file": true, "-p": true, "--password-file": true,
	"--password-command": true, "-o": true, "--option": true, "--cache-dir": true, "--limit-upload": true,
	"--limit-download": true, "--pack-size": true, "--compression": true, "--read-concurrency": true,
	"--tls-client-cert": true, "--cacert": true, "--key-hint": true,
}

// restic reads one restic invocation.
func (p *scriptParser) restic(args []string) {
	sub := ""
	var rest []string
	// global flags (some with a value) may come before the subcommand
	for i := 0; i < len(args); i++ {
		a := args[i]
		if sub == "" && !strings.HasPrefix(a, "-") {
			sub = a
			continue
		}
		rest = append(rest, a)
		if sub == "" && valueFlags[a] && i+1 < len(args) {
			i++
			rest = append(rest, args[i])
		}
	}
	value := func(i *int, a string) (string, bool) {
		if _, v, ok := strings.Cut(a, "="); ok && strings.HasPrefix(a, "--") {
			return v, true
		}
		if *i+1 < len(rest) {
			*i++
			return rest[*i], true
		}
		return "", false
	}
	var positional []string
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		name := a
		if strings.HasPrefix(a, "--") {
			name, _, _ = strings.Cut(a, "=")
		}
		switch name {
		case "--":
			positional = append(positional, rest[i+1:]...)
			i = len(rest)
		case "-r", "--repo", "--repository":
			if v, ok := value(&i, a); ok {
				p.draft.Repository = v
			}
		case "--repository-file":
			if v, ok := value(&i, a); ok {
				p.note("warning", fmt.Sprintf("the repository is read from %s; enter it", v))
			}
		case "-p", "--password-file":
			if v, ok := value(&i, a); ok {
				p.passwordFile(v)
			}
		case "--password-command":
			value(&i, a)
			p.note("warning", "the password comes from a command (--password-command); Fugu does not run it, paste the password")
		case "--host", "-H":
			if v, ok := value(&i, a); ok && sub == "backup" {
				p.draft.Host = v
			}
		case "--tag":
			if v, ok := value(&i, a); ok && sub == "backup" {
				for _, t := range strings.Split(v, ",") {
					if t = strings.TrimSpace(t); t != "" && !containsString(p.draft.Tags, t) {
						p.draft.Tags = append(p.draft.Tags, t)
					}
				}
			}
		case "-e", "--exclude":
			if v, ok := value(&i, a); ok {
				p.draft.Excludes = append(p.draft.Excludes, v)
			}
		case "--exclude-file", "--iexclude", "--iexclude-file", "--files-from", "--files-from-raw", "--files-from-verbatim":
			v, _ := value(&i, a)
			p.note("warning", fmt.Sprintf("%s %s is not supported; add the patterns or paths to the profile", name, v))
		case "-x", "--one-file-system", "--exclude-caches":
			p.addFlags([]string{name})
		case "--compression":
			if v, ok := value(&i, a); ok {
				if f, err := NormalizeFlags([]string{"--compression=" + v}); err == nil {
					p.addFlags(f)
				} else {
					p.note("warning", err.Error())
				}
			}
		case "-l", "--keep-last":
			p.keep(&i, a, value, &p.draft.KeepLast)
		case "-d", "--keep-daily":
			p.keep(&i, a, value, &p.draft.KeepDaily)
		case "-w", "--keep-weekly":
			p.keep(&i, a, value, &p.draft.KeepWeekly)
		case "-m", "--keep-monthly":
			p.keep(&i, a, value, &p.draft.KeepMonthly)
		case "--prune", "--json", "-q", "--quiet", "-v", "--verbose", "--no-scan":
		case "-o", "--option", "--cache-dir", "--limit-upload", "--limit-download", "--keep-yearly", "-y", "--keep-hourly",
			"--keep-within", "--keep-tag", "--group-by", "--exclude-larger-than", "--pack-size", "--read-concurrency":
			v, _ := value(&i, a)
			p.note("warning", fmt.Sprintf("%s %s cannot be set in a Fugu profile", name, v))
		default:
			if strings.HasPrefix(a, "-") {
				p.note("warning", fmt.Sprintf("restic flag %s cannot be set in a Fugu profile", a))
				continue
			}
			positional = append(positional, a)
		}
	}
	switch sub {
	case "backup":
		p.found = true
		for _, pth := range positional {
			c, err := CleanAbs(pth, "path")
			if err != nil {
				p.note("warning", fmt.Sprintf("path %q was skipped: %s", pth, err.Error()))
				continue
			}
			if !containsString(p.draft.Paths, c) {
				p.draft.Paths = append(p.draft.Paths, c)
			}
		}
	case "forget":
		if len(positional) > 0 {
			p.note("info", "forget of single snapshots is not imported")
		}
	case "prune", "check", "unlock", "snapshots", "stats", "cache":
		p.note("info", fmt.Sprintf("restic %s is not imported (Fugu prunes when a retention is set)", sub))
	case "init":
		p.draft.InitRepo = true
		p.note("info", "the script initializes the repository; the draft asks Fugu to initialize it when it does not exist")
	default:
		p.note("info", fmt.Sprintf("restic %s is not imported", sub))
	}
}

func (p *scriptParser) keep(i *int, a string, value func(*int, string) (string, bool), dst *int) {
	v, ok := value(i, a)
	if !ok {
		return
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		p.note("warning", fmt.Sprintf("%s %s is not a number", a, v))
		return
	}
	*dst = n
}
