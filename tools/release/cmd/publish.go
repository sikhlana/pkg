package cmd

import (
	"os"

	"github.com/spf13/cobra"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernel"

	"go.saifmahmud.name/pkg/tools/release/internal/publish"
)

func newPublishCommand(k kernel.App) *cobra.Command {
	var jobs *int

	req := publish.Request{Getenv: os.Getenv}

	cmd := &cobra.Command{
		Use:   "publish",
		Short: "Create a release, on HEAD, for every module version that has none",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			req.Out = cmd.OutOrStdout()
			req.Jobs = *jobs

			return k.Run(cmd, publishRunners(req))
		},
	}

	jobs = jobsFlag(
		cmd,
		"how many modules to read, and versions to announce, at once; releases are created one at a time",
	)

	return cmd
}

// publishRunners opts publish in to loading the settings and publishing releases. The graph and wiring tests run the
// same set.
func publishRunners(req publish.Request) fx.Option {
	return fx.Options(
		loadSettings(),
		publish.WithRequest(req),
		publish.ProvideRunner(),
	)
}
