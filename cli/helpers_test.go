package cli_test

import (
	"os"
	"os/exec"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

// reexec returns a command that runs the current test again in a child process, with env set so the test takes its
// child branch.
func reexec(t *testing.T, env string) *exec.Cmd {
	t.Helper()

	exe, err := os.Executable()
	require.NoError(t, err)

	child := exec.CommandContext(t.Context(), exe, "-test.run=^"+t.Name()+"$")

	child.Env = append(os.Environ(), env+"=1")

	return child
}

// quietCommand returns a root command that runs runE with no arguments and leaves error printing to the test.
func quietCommand(runE func(*cobra.Command, []string) error) *cobra.Command {
	cmd := &cobra.Command{
		Use:           "myapp",
		RunE:          runE,
		SilenceErrors: true,
	}

	// A nil slice makes cobra parse the test binary's own arguments.
	cmd.SetArgs([]string{})

	return cmd
}
