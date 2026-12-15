// Package updatecheck asks the GitHub releases API for the newest Fugu release and
// compares it with the running version. It only reads: updates are done by the package
// manager (or the install script), never by the binary itself. Nothing calls it at
// startup; it runs only for `fugu version --check`.
package updatecheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// Repository is the GitHub repository Fugu releases are published in.
const Repository = "TheBeaconCrafter/pufferpanel"

// DefaultURL is the GitHub API endpoint for the latest (non pre-release) release.
const DefaultURL = "https://api.github.com/repos/" + Repository + "/releases/latest"

// InstallScriptURL is the install script, which also upgrades an existing install.
const InstallScriptURL = "https://raw.githubusercontent.com/" + Repository + "/v3/scripts/install.sh"

// DefaultTimeout bounds the whole request, so a slow or unreachable network never
// hangs the command for long.
const DefaultTimeout = 5 * time.Second

// URLEnv overrides DefaultURL (mirrors, tests).
const URLEnv = "FUGU_UPDATE_CHECK_URL"

// Release is the part of the GitHub release object we use.
type Release struct {
	TagName string `json:"tag_name"`
	HTMLURL string `json:"html_url"`
}

// Version returns the release version without the leading "v".
func (r Release) Version() string {
	return strings.TrimPrefix(strings.TrimSpace(r.TagName), "v")
}

// Result of a check.
type Result struct {
	Current string
	Latest  Release
	// UpdateAvailable is true when Latest is newer than Current.
	UpdateAvailable bool
	// Comparable is false when Current is not a release version (e.g. "nightly"),
	// in which case UpdateAvailable is false and the caller should just show Latest.
	Comparable bool
}

// URL returns the endpoint to query: $FUGU_UPDATE_CHECK_URL or DefaultURL.
func URL() string {
	if u := strings.TrimSpace(os.Getenv(URLEnv)); u != "" {
		return u
	}
	return DefaultURL
}

// Check fetches the latest release from url and compares it with current.
// The request is bounded by timeout (DefaultTimeout when <= 0).
func Check(ctx context.Context, client *http.Client, url, current string, timeout time.Duration) (Result, error) {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if client == nil {
		client = &http.Client{}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "fugu-update-check")

	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return Result{}, fmt.Errorf("no answer from %s within %s", url, timeout)
		}
		return Result{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return Result{}, fmt.Errorf("%s answered %s", url, resp.Status)
	}

	var rel Release
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return Result{}, fmt.Errorf("reading release from %s: %w", url, err)
	}
	if rel.Version() == "" {
		return Result{}, fmt.Errorf("%s returned a release without tag_name", url)
	}

	res := Result{Current: current, Latest: rel}
	cmp, ok := Compare(current, rel.Version())
	res.Comparable = ok
	res.UpdateAvailable = ok && cmp < 0
	return res, nil
}

// Compare compares two semantic versions (an optional leading "v" is ignored).
// It returns -1, 0 or 1 and ok=false when either is not a version.
//
// Pre-releases sort before their release (3.1.0-rc1 < 3.1.0). Build metadata after "+"
// is ignored, except that a "+git" build of the package scheme (3.1.0+git12.abc, a
// commit after the v3.1.0 tag, see packaging/version.sh) counts as newer than 3.1.0, so
// development builds are not told to "update" to the release they are based on.
func Compare(a, b string) (int, bool) {
	va, ok := parse(a)
	if !ok {
		return 0, false
	}
	vb, ok := parse(b)
	if !ok {
		return 0, false
	}
	for i := 0; i < 3; i++ {
		if va.nums[i] != vb.nums[i] {
			return sign(va.nums[i] - vb.nums[i]), true
		}
	}
	if c := comparePre(va.pre, vb.pre); c != 0 {
		return c, true
	}
	switch {
	case va.postRelease && !vb.postRelease:
		return 1, true
	case !va.postRelease && vb.postRelease:
		return -1, true
	}
	return 0, true
}

type version struct {
	nums        [3]int
	pre         []string
	postRelease bool
}

func parse(s string) (version, bool) {
	var v version
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	if s == "" {
		return v, false
	}
	if i := strings.IndexByte(s, '+'); i >= 0 {
		v.postRelease = strings.HasPrefix(s[i+1:], "git")
		s = s[:i]
	}
	if i := strings.IndexByte(s, '-'); i >= 0 {
		if s[i+1:] == "" {
			return v, false
		}
		v.pre = strings.Split(s[i+1:], ".")
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || p == "" {
			return v, false
		}
		v.nums[i] = n
	}
	return v, true
}

func comparePre(a, b []string) int {
	switch {
	case len(a) == 0 && len(b) == 0:
		return 0
	case len(a) == 0:
		return 1
	case len(b) == 0:
		return -1
	}
	for i := 0; i < len(a) && i < len(b); i++ {
		na, errA := strconv.Atoi(a[i])
		nb, errB := strconv.Atoi(b[i])
		switch {
		case errA == nil && errB == nil:
			if na != nb {
				return sign(na - nb)
			}
		case errA == nil:
			return -1
		case errB == nil:
			return 1
		default:
			if c := strings.Compare(a[i], b[i]); c != 0 {
				return c
			}
		}
	}
	return sign(len(a) - len(b))
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}

// Installation describes how this machine got Fugu, which decides the update command.
type Installation int

const (
	InstallUnknown Installation = iota
	InstallDeb
	InstallRPM
	InstallDocker
)

// DetectInstallation guesses how Fugu was installed from files on the machine.
// root is prepended to every path (tests); pass "" for the real system.
func DetectInstallation(root string) Installation {
	exists := func(p string) bool {
		_, err := os.Stat(root + p)
		return err == nil
	}
	packaged := exists("/usr/sbin/fugu")
	switch {
	case exists("/var/lib/dpkg/info/fugu.list"):
		return InstallDeb
	case packaged && exists("/usr/bin/rpm") && (exists("/usr/bin/dnf") || exists("/usr/bin/yum")):
		return InstallRPM
	case !packaged && (exists("/.dockerenv") || exists("/run/.containerenv")):
		return InstallDocker
	}
	return InstallUnknown
}

// UpdateCommand returns the shell command that updates Fugu for the given installation.
func UpdateCommand(inst Installation, version string) string {
	switch inst {
	case InstallDeb:
		return "sudo apt-get update && sudo apt-get install --only-upgrade fugu" +
			"\n  (without the Fugu apt repository: curl -fsSL " + InstallScriptURL + " | sudo bash)"
	case InstallRPM:
		return "sudo dnf upgrade --refresh fugu" +
			"\n  (without the Fugu dnf repository: curl -fsSL " + InstallScriptURL + " | sudo bash)"
	case InstallDocker:
		return "docker pull ghcr.io/thebeaconcrafter/pufferpanel:" + version + " and recreate the container"
	}
	return "curl -fsSL " + InstallScriptURL + " | sudo bash"
}
