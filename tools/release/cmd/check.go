package cmd

import (
	"os"

	"github.com/spf13/cobra"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernel"

	"go.saifmahmud.name/pkg/tools/release/internal/check"
)

func newCheckCommand(k kernel.App) *cobra.Command {
	var jobs, goreleaseMiB *int

	req := check.Request{Getenv: os.Getenv}

	cmd := &cobra.Command{
		Use:   "check",
		Short: "Check changed modules' versions, their dependencies' licences and the repository invariants",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			req.Out = cmd.OutOrStdout()
			req.Jobs = *jobs
			req.GoreleaseMemoryMiB = *goreleaseMiB

			return k.Run(cmd, checkRunners(req))
		},
	}

	cmd.Flags().StringVar(&req.Base, "base", "origin/main", "the pull request's base branch")
	cmd.Flags().StringVar(&req.Gorelease, "gorelease", "gorelease",
		"the gorelease binary, by default the one on PATH, which mise.toml pins")

	jobs = jobsFlag(cmd, "how many modules to check at once")
	goreleaseMiB = goreleaseMemoryFlag(cmd, "the resident memory, in MiB, past which a module's gorelease run is "+
		"stopped and the module fails")

	return cmd
}

// checkRunners opts check in to checking a pull request. The graph test runs the same set.
func checkRunners(req check.Request) fx.Option {
	return fx.Options(
		check.WithRequest(req),
		check.ProvideRunner(),
	)
}
