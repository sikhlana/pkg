package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"go.saifmahmud.name/pkg/cli"
	"go.saifmahmud.name/pkg/cmd/pkg/internal/readme"
)

func newReadmeCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "readme",
		Short: "Check module READMEs against their outline, or write a new one's skeleton",
		Args:  cobra.NoArgs,
	}

	cmd.AddCommand(newReadmeLintCommand(), newReadmeNewCommand())

	return cmd
}

func newReadmeLintCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "lint <dir>...",
		Short: "Report each way a module's README departs from the outline for its place",
		Long: "Report each way a module's README departs from the outline for its place, as " +
			"<absolute path>:<line>:<column>: <message>, and exit 1 when there's any. A directory under tools/ has no " +
			"outline, one under cmd/ takes the command outline, and any other holding a go.mod the library outline.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			count := 0

			for _, dir := range args {
				n, err := lintReadme(cmd.OutOrStdout(), dir)
				if err != nil {
					return err
				}

				count += n
			}

			if count > 0 {
				return cli.Exit(1, fmt.Errorf("%w: %d", errReadmeProblems, count))
			}

			return nil
		},
	}
}

// lintReadme prints the problems with dir's README, one line each, and returns how many it printed.
func lintReadme(w io.Writer, dir string) (int, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return 0, fmt.Errorf("resolving %s: %w", dir, err)
	}

	path := filepath.Join(abs, readme.File)

	place, err := readme.Locate(abs)

	switch {
	case errors.Is(err, readme.ErrNoModule):
		return printProblems(w, path, []readme.Problem{{Line: 1, Column: 1, Message: err.Error()}})
	case err != nil:
		return 0, err
	case place.Outline == readme.None:
		return 0, nil
	}

	source, err := os.ReadFile(path)

	switch {
	case errors.Is(err, fs.ErrNotExist):
		return printProblems(
			w,
			path,
			[]readme.Problem{{Line: 1, Column: 1, Message: place.Rel + " has no " + readme.File}},
		)
	case err != nil:
		return 0, fmt.Errorf("reading %s: %w", path, err)
	}

	return printProblems(w, path, readme.Lint(readme.Parse(source), place))
}

func printProblems(w io.Writer, path string, problems []readme.Problem) (int, error) {
	for _, p := range problems {
		if _, err := fmt.Fprintf(w, "%s:%d:%d: %s\n", path, p.Line, p.Column, p.Message); err != nil {
			return 0, fmt.Errorf("printing problems: %w", err)
		}
	}

	return len(problems), nil
}

func newReadmeNewCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "new <dir>",
		Short: "Write the README skeleton of the outline for a module's place, titled with its path",
		Long: "Write the README skeleton of the outline for a module's place, titled with its directory's path from " +
			"the repository root, with Test Helpers when testing/<package>test holds a module. It never replaces a " +
			"README that's there.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			place, err := readme.Locate(args[0])
			if err != nil {
				return err
			}

			path, err := readme.Write(place)
			if err != nil {
				return err
			}

			if _, err = fmt.Fprintf(cmd.OutOrStdout(), "wrote %s\n", path); err != nil {
				return fmt.Errorf("printing the result: %w", err)
			}

			return nil
		},
	}
}
