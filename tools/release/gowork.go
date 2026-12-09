package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"go.saifmahmud.name/pkg/tools/release/git"
	"go.saifmahmud.name/pkg/tools/release/workspace"
)

func newGoworkCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "gowork",
		Short: "Write go.work from .go-version and every go.mod directory outside tools/",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			repo, err := git.Open(cmd.Context(), ".")
			if err != nil {
				return err
			}

			changed, err := workspace.WriteGoWork(repo.Root)
			if err != nil {
				return err
			}

			if changed {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "wrote %s\n", workspace.GoWorkFile)
			}

			return nil
		},
	}
}
