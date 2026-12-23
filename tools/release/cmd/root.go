// Package cmd wires the command tree. Commands only pick the runners, requests and config their app runs; behaviour
// lives in internal/.
package cmd

import (
	"github.com/spf13/cobra"

	"go.saifmahmud.name/pkg/cli"

	"go.saifmahmud.name/pkg/tools/release/internal/app"
)

// Root returns the program's command tree.
func Root() *cobra.Command {
	k := app.New()

	root := k.RootCommand(app.Name, "Plan, check and publish library module releases, and scan for vulnerabilities")
	root.CompletionOptions.DisableDefaultCmd = true
	root.AddCommand(
		cli.NewVersionCommand(),
		newPlanCommand(k),
		newCheckCommand(k),
		newPublishCommand(k),
		newVulncheckCommand(k),
		newToolsCommand(k),
		newGoworkCommand(k),
	)

	return root
}
