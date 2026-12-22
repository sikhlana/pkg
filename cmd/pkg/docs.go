package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"go.saifmahmud.name/pkg/cmd/pkg/internal/baked"
	"go.saifmahmud.name/pkg/cmd/pkg/internal/docs"
)

func newDocsCommand() *cobra.Command {
	var section string

	cmd := &cobra.Command{
		Use:   "docs [module [topic]]",
		Short: "Print a module's recipes at the version the current project uses",
		Long: "Print a module's README Usage section, or one topic under it, read from the Go module cache at the " +
			"version the current project resolves, or the newest release outside a project, followed by where its " +
			"wiring goes in a pkg new scaffold. A module is named by its package name or module path; --section " +
			"prints its Configuration, Exported Members or Test Helpers section instead. With no module, it lists " +
			"the modules; pkg docs layout prints the layout of a pkg new scaffold.",
		Args: cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()

			switch {
			case len(args) == 0:
				return docs.List(out, baked.Modules())
			case len(args) == 1 && args[0] == docs.LayoutTopic && section == "":
				return docs.Layout(out)
			}

			m, err := docs.Lookup(baked.Modules(), args[0])
			if err != nil {
				return err
			}

			cwd, err := os.Getwd()
			if err != nil {
				return fmt.Errorf("finding the working directory: %w", err)
			}

			source, err := docs.Resolve(cmd.Context(), cwd, m.Path)
			if err != nil {
				return err
			}

			text, err := docs.ReadReadme(source)
			if err != nil {
				return err
			}

			topic := ""

			if len(args) == 2 {
				topic = args[1]
			}

			usage, err := docs.Print(out, text, topic, section)

			if err != nil || !usage {
				return err
			}

			return docs.WritePlacement(out, m.Package)
		},
	}

	cmd.Flags().StringVar(&section, "section", "",
		"print the configuration, exported-members or test-helpers section instead of Usage")

	return cmd
}
