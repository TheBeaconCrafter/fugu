// Package restic runs restic backups for Fugu (docs/features/network.md, "Restic"). The daemon side (Manager)
// runs restic over a RunRequest the panel sends to POST /daemon/restic/runs; the panel side (restic/panel)
// stores profiles, schedules and records runs. Nothing here works with upstream PufferPanel daemons: the panel
// checks the daemon feature FeatureRestic first.
package restic

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/pufferpanel/pufferpanel/v3"
)

// FeatureRestic is listed in GET /daemon/features by daemons that answer /daemon/restic/*.
const FeatureRestic = "fugu-restic"

// Errors (upstream error format, codes ErrRestic*).
var (
	ErrInvalid         = pufferpanel.CreateError("invalid restic settings", "ErrResticInvalid")
	ErrRunNotFound     = pufferpanel.CreateError("restic run not found", "ErrResticRunNotFound")
	ErrRunning         = pufferpanel.CreateError("a restic run of this repository is already running on the node", "ErrResticRunning")
	ErrNotRunning      = pufferpanel.CreateError("the restic run is not running", "ErrResticNotRunning")
	ErrResticMissing   = pufferpanel.CreateError("restic is not installed on the node (not found on the PATH of the fugu service)", "ErrResticMissing")
	ErrNodeUnsupported = pufferpanel.CreateError("the node does not support restic backups: it runs an upstream PufferPanel daemon or an older Fugu (feature fugu-restic missing), update it to Fugu 0.2 or newer", "ErrResticNodeUnsupported")
)

// Invalid returns a validation error with a message for the user.
func Invalid(format string, args ...any) error {
	return pufferpanel.CreateError(fmt.Sprintf(format, args...), ErrInvalid.Code)
}

// AllowedFlags are the extra restic backup flags a profile may set. --compression takes a value.
var AllowedFlags = []string{"--one-file-system", "--exclude-caches", "--compression"}

// CompressionModes are the values of --compression.
var CompressionModes = []string{"auto", "off", "max"}

// Retention is restic forget's keep policy. All zero means no forget.
type Retention struct {
	KeepLast    int `json:"keepLast"`
	KeepDaily   int `json:"keepDaily"`
	KeepWeekly  int `json:"keepWeekly"`
	KeepMonthly int `json:"keepMonthly"`
}

// IsZero reports whether the retention keeps everything (no forget).
func (r Retention) IsZero() bool {
	return r.KeepLast <= 0 && r.KeepDaily <= 0 && r.KeepWeekly <= 0 && r.KeepMonthly <= 0
}

// Spec is the part of a profile restic needs, shared by the panel (validation) and the daemon (run).
type Spec struct {
	Repository string `json:"repository"`
	Host       string `json:"host"`
	// Paths are absolute folders on the node. Empty means the node's servers folder.
	Paths []string `json:"paths"`
	// AllowedRoots are folders outside the node's servers folder that Paths may be in (explicit opt-in).
	AllowedRoots []string `json:"allowedRoots"`
	Excludes     []string `json:"excludes"`
	Tags         []string `json:"tags"`
	// Flags are extra backup flags from AllowedFlags ("--compression=max").
	Flags []string `json:"flags"`
}

var (
	hostPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,199}$`)
	tagPattern  = regexp.MustCompile(`^[A-Za-z0-9._:@/+=-]{1,100}$`)
	envPattern  = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,99}$`)
	repoPrefix  = regexp.MustCompile(`^(local|sftp|rest|s3|swift|b2|azure|gs|rclone):`)
)

// reservedEnv are variables a profile's environment cannot set: Fugu sets them itself, or they change how the
// process runs.
var reservedEnv = map[string]bool{
	"RESTIC_PASSWORD": true, "RESTIC_PASSWORD_FILE": true, "RESTIC_PASSWORD_COMMAND": true,
	"RESTIC_REPOSITORY": true, "RESTIC_REPOSITORY_FILE": true, "RCLONE_CONFIG": true,
	"PATH": true, "HOME": true, "SHELL": true, "IFS": true,
}

// ValidateEnv checks the names of a profile's extra environment variables.
func ValidateEnv(env map[string]string) error {
	for k, v := range env {
		if !envPattern.MatchString(k) {
			return Invalid("environment variable %q: use upper case letters, digits and _", k)
		}
		if reservedEnv[k] || strings.HasPrefix(k, "LD_") {
			return Invalid("environment variable %s cannot be set in a profile", k)
		}
		if strings.ContainsAny(v, "\x00\n") {
			return Invalid("environment variable %s: the value has a line break", k)
		}
	}
	return nil
}

// CleanAbs checks that p is an absolute, clean path without "..".
func CleanAbs(p, what string) (string, error) {
	if p == "" {
		return "", Invalid("%s: empty path", what)
	}
	if strings.ContainsAny(p, "\x00\n\r") {
		return "", Invalid("%s %q: invalid characters", what, p)
	}
	if !strings.HasPrefix(p, "/") {
		return "", Invalid("%s %q: must be an absolute path", what, p)
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".." {
			return "", Invalid("%s %q: must not contain ..", what, p)
		}
	}
	c := filepath.Clean(p)
	return c, nil
}

// Within reports whether p is root or inside it (both clean and absolute).
func Within(p, root string) bool {
	if root == "/" {
		return true
	}
	return p == root || strings.HasPrefix(p, root+"/")
}

// Normalize validates a spec and returns it cleaned (paths cleaned, lists deduplicated, flags normalized).
func (s Spec) Normalize() (Spec, error) {
	out := Spec{Repository: strings.TrimSpace(s.Repository), Host: strings.TrimSpace(s.Host)}
	if out.Repository == "" {
		return out, Invalid("repository is required")
	}
	if len(out.Repository) > 1000 || strings.ContainsAny(out.Repository, "\x00\n\r") {
		return out, Invalid("repository: too long or invalid characters")
	}
	if strings.HasPrefix(out.Repository, "-") {
		return out, Invalid("repository must not start with -")
	}
	if !repoPrefix.MatchString(out.Repository) && !strings.HasPrefix(out.Repository, "/") {
		return out, Invalid("repository %q: use a backend prefix (rclone:, s3:, sftp:, rest:, b2:, azure:, gs:, swift:, local:) or an absolute path", out.Repository)
	}
	if out.Host != "" && !hostPattern.MatchString(out.Host) {
		return out, Invalid("host %q: letters, digits, '.', '_' and '-' only", out.Host)
	}

	seen := map[string]bool{}
	for _, r := range s.AllowedRoots {
		c, err := CleanAbs(strings.TrimSpace(r), "allowed root")
		if err != nil {
			return out, err
		}
		if c == "/" {
			return out, Invalid("allowed root /: pick the folders to back up instead of the whole file system")
		}
		if !seen[c] {
			seen[c] = true
			out.AllowedRoots = append(out.AllowedRoots, c)
		}
	}
	seen = map[string]bool{}
	for _, p := range s.Paths {
		c, err := CleanAbs(strings.TrimSpace(p), "path")
		if err != nil {
			return out, err
		}
		if !seen[c] {
			seen[c] = true
			out.Paths = append(out.Paths, c)
		}
	}
	if len(out.Paths) > 100 {
		return out, Invalid("at most 100 paths")
	}
	for _, e := range s.Excludes {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		if len(e) > 1000 || strings.ContainsAny(e, "\x00\n\r") {
			return out, Invalid("exclude %q: too long or invalid characters", e)
		}
		out.Excludes = append(out.Excludes, e)
	}
	if len(out.Excludes) > 200 {
		return out, Invalid("at most 200 excludes")
	}
	seen = map[string]bool{}
	for _, t := range s.Tags {
		t = strings.TrimSpace(t)
		if t == "" || seen[t] {
			continue
		}
		if !tagPattern.MatchString(t) {
			return out, Invalid("tag %q: letters, digits and ._:@/+=- only", t)
		}
		seen[t] = true
		out.Tags = append(out.Tags, t)
	}
	flags, err := NormalizeFlags(s.Flags)
	if err != nil {
		return out, err
	}
	out.Flags = flags
	if out.Paths == nil {
		out.Paths = []string{}
	}
	if out.AllowedRoots == nil {
		out.AllowedRoots = []string{}
	}
	if out.Excludes == nil {
		out.Excludes = []string{}
	}
	if out.Tags == nil {
		out.Tags = []string{}
	}
	return out, nil
}

// NormalizeFlags checks flags against AllowedFlags and returns them as "--flag" or "--flag=value", sorted.
func NormalizeFlags(in []string) ([]string, error) {
	set := map[string]string{}
	for _, f := range in {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		name, value, hasValue := strings.Cut(f, "=")
		if !hasValue {
			if n, v, ok := strings.Cut(f, " "); ok {
				name, value, hasValue = n, strings.TrimSpace(v), true
			}
		}
		switch name {
		case "--one-file-system", "-x":
			if hasValue {
				return nil, Invalid("flag %s takes no value", name)
			}
			set["--one-file-system"] = "--one-file-system"
		case "--exclude-caches":
			if hasValue {
				return nil, Invalid("flag %s takes no value", name)
			}
			set[name] = name
		case "--compression":
			ok := false
			for _, m := range CompressionModes {
				ok = ok || m == value
			}
			if !ok {
				return nil, Invalid("--compression must be auto, off or max")
			}
			set[name] = name + "=" + value
		default:
			return nil, Invalid("flag %q is not allowed (allowed: %s)", f, strings.Join(AllowedFlags, ", "))
		}
	}
	out := make([]string, 0, len(set))
	for _, v := range set {
		out = append(out, v)
	}
	sort.Strings(out)
	return out, nil
}

// ValidateRetention checks keep values.
func ValidateRetention(r Retention) error {
	for _, v := range []int{r.KeepLast, r.KeepDaily, r.KeepWeekly, r.KeepMonthly} {
		if v < 0 || v > 100000 {
			return Invalid("keep values must be between 0 and 100000")
		}
	}
	return nil
}

// OutsideDefault returns the paths that are in one of the allowed roots, for the warning that they are outside
// the servers folder.
func (s Spec) OutsideDefault() []string {
	var out []string
	for _, p := range s.Paths {
		for _, r := range s.AllowedRoots {
			if Within(p, r) {
				out = append(out, p)
				break
			}
		}
	}
	return out
}

// CheckPaths checks that every path is in serversFolder or one of the allowed roots (daemon side).
func (s Spec) CheckPaths(serversFolder string) error {
	for _, p := range s.Paths {
		if Within(p, serversFolder) {
			continue
		}
		ok := false
		for _, r := range s.AllowedRoots {
			ok = ok || Within(p, r)
		}
		if !ok {
			return Invalid("path %s is outside the node's servers folder (%s); add its folder to the profile's allowed roots to back it up", p, serversFolder)
		}
	}
	return nil
}
