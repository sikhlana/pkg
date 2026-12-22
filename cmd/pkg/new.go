package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"go.saifmahmud.name/pkg/cmd/pkg/internal/scaffold"
)

func newNewCommand() *cobra.Command {
	var (
		o      scaffold.Options
		asJSON bool
	)

	cmd := &cobra.Command{
		Use:   "new",
		Short: "Write a create-go-project scaffold and report what's left to do",
		Long: "Write a create-go-project scaffold, an HTTP service or a command-line tool, as its own repository or as " +
			"a unit in a monorepo, from the templates in this release. Every input is checked before anything is " +
			"written, an existing file is never replaced, and the report lists the files written and skipped, the " +
			"lines a unit adds to the repository's root files, and the steps that fetch, generate, fix, lint, build, " +
			"test, scan and smoke-test the scaffold.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cwd, err := os.Getwd()
			if err != nil {
				return fmt.Errorf("finding the working directory: %w", err)
			}

			plan, err := scaffold.NewPlan(cmd.Context(), o, cwd)
			if err != nil {
				return err
			}

			result, err := plan.Write()
			if err != nil {
				return err
			}

			report := plan.Report(result)

			if !asJSON {
				return report.WriteText(cmd.OutOrStdout())
			}

			enc := json.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent("", "  ")

			if err = enc.Encode(report); err != nil {
				return fmt.Errorf("writing the report: %w", err)
			}

			return nil
		},
	}

	flags := cmd.Flags()
	flags.StringVar(&o.Type, "type", "", "the variant: http-service or cli-tool")
	flags.StringVar(&o.Layout, "layout", string(scaffold.Standalone),
		"standalone, its own repository, or unit, a unit in a monorepo")
	flags.StringVar(&o.Name, "name", "",
		"the project's name: lowercase letters, digits and -, starting with a letter and ending with a letter or digit")
	flags.StringVar(&o.Module, "module", "", "the Go module path")
	flags.StringVar(&o.Dir, "dir", "",
		"the target directory: the current one for a standalone scaffold, services/<name> under the repository root "+
			"for a unit")
	flags.StringVar(&o.Description, "description", "", "what the project does, in place of the templates' TODO text")
	flags.BoolVar(&asJSON, "json", false, "print the report as one JSON document")

	for _, required := range []string{"type", "name", "module"} {
		_ = cmd.MarkFlagRequired(required)
	}

	return cmd
}
