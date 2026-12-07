package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"go.saifmahmud.name/pkg/tools/release/git"
	"go.saifmahmud.name/pkg/tools/release/mise"
)

func newToolsCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "tools",
		Short: "Print name=path for every Go-built tool mise.toml pins, the binaries vulncheck --binary scans",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			repo, err := git.Open(cmd.Context(), ".")
			if err != nil {
				return err
			}

			data, err := os.ReadFile(filepath.Join(repo.Root, mise.File))
			if err != nil {
				return fmt.Errorf("reading %s: %w", mise.File, err)
			}

			pins, err := mise.Pins(data)
			if err != nil {
				return err
			}

			binaries, err := mise.GoBinaries(cmd.Context(), pins, mise.Which(repo.Root))
			if err != nil {
				return err
			}

			for _, b := range binaries {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s=%s\n", b.Name, b.Path)
			}

			return nil
		},
	}
}
