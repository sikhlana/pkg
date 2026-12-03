// Package cli is the cobra scaffolding for a program's main: a context that a signal cancels, exit codes that commands
// return instead of calling os.Exit, consistent root and version commands, and build information that works with or
// without link-time flags.
package cli

import (
	"context"
	"os"

	"github.com/spf13/cobra"
)

// CommandFunc returns a program's root command with its subcommands added. Main calls it once.
type CommandFunc func() *cobra.Command

// Main runs the command tree root builds under SignalContext and ends the process with Execute's exit code; it never
// returns.
//
// root is called after the signal handler is installed, so a signal that arrives while the tree is being built
// cancels the context the commands run with instead of killing the process.
func Main(root CommandFunc) {
	os.Exit(run(root))
}

// run is Main without the exit. os.Exit skips deferred calls, so stop has to run here, before Main exits.
func run(root CommandFunc) int {
	ctx, stop := SignalContext(context.Background())
	defer stop()

	return Execute(ctx, root())
}
