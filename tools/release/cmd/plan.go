package cmd

import (
	"os"

	"github.com/spf13/cobra"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernel"

	"go.saifmahmud.name/pkg/tools/release/internal/plan"
)

func newPlanCommand(k kernel.App) *cobra.Command {
	req := plan.Request{Getenv: os.Getenv}

	cmd := &cobra.Command{
		Use:   "plan",
		Short: "List the library modules a pull request lints and tests, and the pinned tools it scans",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			req.Out = cmd.OutOrStdout()

			return k.Run(cmd, planRunners(req))
		},
	}

	cmd.Flags().StringVar(&req.Base, "base", "origin/main", "the pull request's base branch")

	return cmd
}

// planRunners opts plan in to listing what a pull request covers. The graph test runs the same set.
func planRunners(req plan.Request) fx.Option {
	return fx.Options(
		plan.WithRequest(req),
		plan.ProvideRunner(),
	)
}
