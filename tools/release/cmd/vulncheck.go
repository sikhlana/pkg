package cmd

import (
	"os"

	"github.com/spf13/cobra"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernel"

	"go.saifmahmud.name/pkg/tools/release/internal/vulncheck"
)

func newVulncheckCommand(k kernel.App) *cobra.Command {
	var (
		dryRun   bool
		jobs     *int
		binaries *[]vulncheck.Binary
	)

	req := vulncheck.Request{Getenv: os.Getenv}

	cmd := &cobra.Command{
		Use:   "vulncheck",
		Short: "Scan every library module, tool and given binary, and keep the govulncheck issue in step",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			req.Out = cmd.OutOrStdout()
			req.Jobs = *jobs
			req.Binaries = *binaries

			if dryRun {
				return k.Run(cmd, vulncheckDryRunRunners(req))
			}

			return k.Run(cmd, vulncheckRunners(req))
		},
	}

	cmd.Flags().StringVar(&req.Govulncheck, "govulncheck", "govulncheck",
		"the govulncheck binary, by default the one on PATH")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "write the report but leave the issue alone; needs no token")

	jobs = jobsFlag(cmd, "how many modules and tools to scan at once")
	binaries = binaryFlag(cmd, "a tool's Go executable to scan for linked vulnerable symbols, reported by name; "+
		"repeatable")

	return cmd
}

// vulncheckRunners opts vulncheck in to loading the settings, scanning and keeping the issue in step. The graph and
// wiring tests run the same set.
func vulncheckRunners(req vulncheck.Request) fx.Option {
	return fx.Options(
		loadSettings(),
		vulncheck.WithRequest(req),
		vulncheck.ProvideRunner(),
	)
}

// vulncheckDryRunRunners opts vulncheck --dry-run in to scanning alone, with no settings to load. The graph test runs
// the same set.
func vulncheckDryRunRunners(req vulncheck.Request) fx.Option {
	return fx.Options(
		vulncheck.WithRequest(req),
		vulncheck.ProvideDryRunRunner(),
	)
}
