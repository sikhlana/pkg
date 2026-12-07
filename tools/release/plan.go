package main

import (
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"go.saifmahmud.name/pkg/tools/release/plan"
	"go.saifmahmud.name/pkg/tools/release/report"
)

func newPlanCommand() *cobra.Command {
	var base string

	cmd := &cobra.Command{
		Use:   "plan",
		Short: "List the library modules a pull request lints and tests, and the pinned tools it scans",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			repo, ws, err := open(cmd.Context())
			if err != nil {
				return err
			}

			files, err := plan.Diff(cmd.Context(), repo, base)
			if err != nil {
				return err
			}

			selected := plan.Select(ws, files)

			tools, err := plan.Tools(cmd.Context(), repo, files)
			if err != nil {
				return err
			}

			matrix, err := plan.Matrix(selected)
			if err != nil {
				return err
			}

			w := report.New(cmd.OutOrStdout(), os.Getenv)
			w.Output("modules", matrix)
			w.Output("empty", strconv.FormatBool(len(selected) == 0))
			w.Output("tools", strings.Join(tools, " "))

			return nil
		},
	}

	cmd.Flags().StringVar(&base, "base", "origin/main", "the pull request's base branch")

	return cmd
}
