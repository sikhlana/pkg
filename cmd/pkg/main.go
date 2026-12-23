// Command pkg writes create-go-project scaffolds, prints this repository's module recipes at the version a project
// uses, and checks module READMEs against their outline.
package main

//go:generate go run ./internal/gen

import (
	"github.com/spf13/cobra"

	"go.saifmahmud.name/pkg/cli"
)

func main() {
	cli.Main(newRoot)
}

// newRoot returns pkg's command tree.
func newRoot() *cobra.Command {
	root := cli.NewRootCommand("pkg", "Scaffold Go projects on go.saifmahmud.name/pkg and read its modules' recipes")
	root.AddCommand(cli.NewVersionCommand(), newNewCommand(), newDocsCommand(), newReadmeCommand())

	return root
}
