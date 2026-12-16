package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/updatecheck"
	"github.com/spf13/cobra"
)

var updateCmd = &cobra.Command{
	Use:   "update",
	Short: "Update Fugu to the latest release",
	Long: `Update Fugu with the official install script, the same as running
  curl -fsSL ` + updatecheck.InstallScriptURL + ` | sudo bash

The script upgrades the fugu package through the Fugu apt/dnf repository or,
if that is not reachable, from the GitHub release (checked against its
SHA256SUMS). Data, config and the running service are kept; an upgrade
restarts Fugu if it was running. Needs root.

With --check, only ask GitHub whether a newer release is out (like
"fugu version --check"); nothing is installed and root is not needed.`,
	Args:        cobra.NoArgs,
	Run:         runUpdate,
	Annotations: map[string]string{skipConfigLoadAnnotation: "true"},
}

// installScriptURLEnv overrides the install script URL (tests, mirrors).
const installScriptURLEnv = "FUGU_INSTALL_SCRIPT_URL"

// maxInstallScriptSize bounds the download: the script is a few dozen KiB.
const maxInstallScriptSize = 1 << 20

type updateSettings struct {
	check, dryRun, yes bool
	version            string
	timeout            time.Duration
}

var updateOpts updateSettings

func init() {
	f := updateCmd.Flags()
	f.BoolVar(&updateOpts.check, "check", false, "only check for a newer release, install nothing")
	f.BoolVar(&updateOpts.dryRun, "dry-run", false, "show what the install script would do, change nothing")
	f.BoolVarP(&updateOpts.yes, "yes", "y", false, "do not ask questions (an offered PufferPanel migration is skipped)")
	f.StringVar(&updateOpts.version, "version", "", "install this version instead of the latest, e.g. 0.1.2")
	f.DurationVar(&updateOpts.timeout, "timeout", 30*time.Second, "how long to wait for the download of the install script")
}

func runUpdate(cmd *cobra.Command, args []string) {
	if updateOpts.check {
		res, err := updatecheck.Check(context.Background(), nil, updatecheck.URL(), pufferpanel.Version, updatecheck.DefaultTimeout)
		if err != nil {
			fail("could not check for updates: %s", err)
		}
		printCheckResult(cmd.OutOrStdout(), res, updatecheck.DetectInstallation(""))
		return
	}
	if updatecheck.DetectInstallation("") == updatecheck.InstallDocker {
		fail("this Fugu runs in a container: pull the new image and recreate the container instead (docker pull ghcr.io/thebeaconcrafter/fugu:latest)")
	}
	requireRoot(cmd)

	url := os.Getenv(installScriptURLEnv)
	if url == "" {
		url = updatecheck.InstallScriptURL
	}
	fmt.Printf("==> downloading the install script: %s\n", url)
	script, err := fetchInstallScript(context.Background(), nil, url, updateOpts.timeout)
	if err != nil {
		fail("%s", err)
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		fail("bash not found: %s", err)
	}
	err = syscall.Exec(bash, updateArgs(script, updateOpts), os.Environ())
	fail("cannot run the install script: %s", fmt.Sprint(err))
}

// updateArgs builds the argv that runs the install script with bash; options are passed
// as separate arguments, never pasted into the script text.
func updateArgs(script string, o updateSettings) []string {
	args := []string{"bash", "-c", script, "fugu-install.sh"}
	if o.version != "" {
		args = append(args, "--version", o.version)
	}
	if o.dryRun {
		args = append(args, "--dry-run")
	}
	if o.yes {
		args = append(args, "--yes")
	}
	return args
}

// fetchInstallScript downloads the install script and checks that it looks like one, so
// an error page or a captive portal is never handed to bash.
func fetchInstallScript(ctx context.Context, client *http.Client, url string, timeout time.Duration) (string, error) {
	var c http.Client
	if client != nil {
		c = *client
	}
	origCheckRedirect := c.CheckRedirect
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > 0 && strings.EqualFold(via[0].URL.Scheme, "https") && !strings.EqualFold(req.URL.Scheme, "https") {
			return errors.New("refusing to follow redirect from https to plain http")
		}
		if origCheckRedirect != nil {
			return origCheckRedirect(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	if !strings.HasPrefix(url, "https://") && os.Getenv(installScriptURLEnv) == "" {
		return "", fmt.Errorf("refusing to download the install script over plain http: %s", url)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "fugu/"+pufferpanel.Version)
	resp, err := c.Do(req)
	if err != nil {
		return "", fmt.Errorf("could not download the install script: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("could not download the install script: %s returned %s", url, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxInstallScriptSize+1))
	if err != nil {
		return "", fmt.Errorf("could not download the install script: %w", err)
	}
	if len(data) > maxInstallScriptSize {
		return "", errors.New("the downloaded install script is too large, refusing to run it")
	}
	if !bytes.HasPrefix(data, []byte("#!")) || !bytes.Contains(data, []byte("Fugu installer")) {
		return "", fmt.Errorf("%s did not return the Fugu install script, refusing to run it", url)
	}
	return string(data), nil
}

// requireRoot stops commands that change the system with a hint to use sudo, instead of
// failing halfway (or with "command not found" for sudo-less PATHs).
func requireRoot(cmd *cobra.Command) {
	if os.Geteuid() != 0 {
		fail("%s needs root, run it with sudo: sudo %s", cmd.CommandPath(), strings.Join(append([]string{"fugu"}, os.Args[1:]...), " "))
	}
}
