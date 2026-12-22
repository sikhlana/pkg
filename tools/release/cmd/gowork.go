package cmd

import (
	"github.com/spf13/cobra"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernel"

	"go.saifmahmud.name/pkg/tools/release/internal/workspace"
)

func newGoworkCommand(k kernel.App) *cobra.Command {
	return &cobra.Command{
		Use:   "gowork",
		Short: "Write go.work from .go-version and every go.mod directory outside tools/",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return k.Run(cmd, goworkRunners(workspace.Request{Out: cmd.OutOrStdout()}))
		},
	}
}

// goworkRunners opts gowork in to writing go.work. The graph test runs the same set.
func goworkRunners(req workspace.Request) fx.Option {
	return fx.Options(
		workspace.WithRequest(req),
		workspace.ProvideRunner(),
	)
}
