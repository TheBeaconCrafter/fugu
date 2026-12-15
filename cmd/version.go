package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/updatecheck"
	"github.com/spf13/cobra"
)

var (
	versionCheck        bool
	versionCheckTimeout time.Duration
)

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print the version number of Fugu",
	Long: "Print the version number of Fugu.\n\n" +
		"With --check, also ask GitHub for the latest release and print the command that\n" +
		"updates this installation. Fugu never updates itself; the package manager does.",
	Annotations: map[string]string{skipConfigLoadAnnotation: "true"},
	Run:         executeVersion,
}

func init() {
	versionCmd.Flags().BoolVar(&versionCheck, "check", false, "check GitHub for a newer release (network access, nothing is installed)")
	versionCmd.Flags().DurationVar(&versionCheckTimeout, "timeout", updatecheck.DefaultTimeout, "how long --check waits for GitHub")
}

func executeVersion(cmd *cobra.Command, args []string) {
	out := cmd.OutOrStdout()
	_, _ = fmt.Fprintln(out, pufferpanel.Display)
	if !versionCheck {
		return
	}

	res, err := updatecheck.Check(context.Background(), nil, updatecheck.URL(), pufferpanel.Version, versionCheckTimeout)
	if err != nil {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Could not check for updates: %s\n", err)
		// Execute() does not turn errors into an exit status; scripts need one here.
		os.Exit(1)
	}
	printCheckResult(out, res, updatecheck.DetectInstallation(""))
}

func printCheckResult(out io.Writer, res updatecheck.Result, inst updatecheck.Installation) {
	latest := res.Latest.Version()
	switch {
	case !res.Comparable:
		_, _ = fmt.Fprintf(out, "This is a development build (%s). The latest release is %s.\n", res.Current, latest)
	case res.UpdateAvailable:
		_, _ = fmt.Fprintf(out, "Update available: %s (installed: %s).\n", latest, res.Current)
	default:
		_, _ = fmt.Fprintf(out, "Fugu is up to date (latest release: %s).\n", latest)
		return
	}
	if res.Latest.HTMLURL != "" {
		_, _ = fmt.Fprintf(out, "Release notes: %s\n", res.Latest.HTMLURL)
	}
	_, _ = fmt.Fprintf(out, "Update with:\n  %s\n", updatecheck.UpdateCommand(inst, latest))
}
