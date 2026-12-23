package cmd

import (
	"github.com/spf13/cobra"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernel"

	"go.saifmahmud.name/pkg/tools/release/internal/mise"
)

func newToolsCommand(k kernel.App) *cobra.Command {
	return &cobra.Command{
		Use:   "tools",
		Short: "Print name=path for every Go-built tool mise.toml pins, the binaries vulncheck --binary scans",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return k.Run(cmd, toolsRunners(mise.Request{Out: cmd.OutOrStdout()}))
		},
	}
}

// toolsRunners opts tools in to listing the Go-built tools mise.toml pins. The graph test runs the same set.
func toolsRunners(req mise.Request) fx.Option {
	return fx.Options(
		mise.WithRequest(req),
		mise.ProvideRunner(),
	)
}
