package cmd_test

import (
	"bytes"
	"runtime"
	"strconv"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cmd/release/internal/cmd"
	"go.saifmahmud.name/pkg/cmd/release/internal/vulncheck"
)

func TestJobsBelowOneIsRejectedBeforeAnyWork(t *testing.T) {
	for _, command := range []string{"check", "publish", "vulncheck"} {
		t.Run(command, func(t *testing.T) {
			// Outside a repository, any work would fail on opening it first.
			t.Chdir(t.TempDir())

			root := cmd.Root()
			root.SetArgs([]string{command, "--jobs", "0"})

			err := root.ExecuteContext(t.Context())
			require.ErrorIs(t, err, cmd.ErrJobs)
			require.ErrorContains(t, err, "--jobs must be at least 1: 0")
		})
	}
}

func TestJobsMustBeANumber(t *testing.T) {
	t.Chdir(t.TempDir())

	root := cmd.Root()
	root.SetArgs([]string{"check", "--jobs", "many"})

	err := root.ExecuteContext(t.Context())
	require.ErrorIs(t, err, cmd.ErrJobs)
	require.ErrorContains(t, err, `--jobs must be at least 1: "many"`)
}

func TestJobsDefaultsToGOMAXPROCS(t *testing.T) {
	probe := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error { return nil }}
	jobs := cmd.JobsFlag(probe, "how many")

	probe.SetArgs(nil)
	require.NoError(t, probe.ExecuteContext(t.Context()))

	assert.Equal(t, runtime.GOMAXPROCS(0), *jobs)
	assert.Equal(t, strconv.Itoa(runtime.GOMAXPROCS(0)), probe.Flags().Lookup("jobs").DefValue)
}

func TestGoreleaseMemoryBelowOneIsRejectedBeforeAnyWork(t *testing.T) {
	for _, value := range []string{"0", "-1"} {
		t.Run(value, func(t *testing.T) {
			// Outside a repository, any work would fail on opening it first.
			t.Chdir(t.TempDir())

			root := cmd.Root()
			root.SetArgs([]string{"check", "--gorelease-memory-mib=" + value})

			err := root.ExecuteContext(t.Context())
			require.ErrorIs(t, err, cmd.ErrGoreleaseMemory)
			require.ErrorContains(t, err, "--gorelease-memory-mib must be at least 1: "+value)
		})
	}
}

func TestGoreleaseMemoryHelpShowsTheDefault(t *testing.T) {
	var out bytes.Buffer

	root := cmd.Root()
	root.SetOut(&out)
	root.SetArgs([]string{"check", "--help"})

	require.NoError(t, root.ExecuteContext(t.Context()))
	assert.Regexp(t, `--gorelease-memory-mib int +.*\(default 2048\)`, out.String())
}

func TestBinaryMalformedIsRejectedBeforeAnyWork(t *testing.T) {
	for _, args := range [][]string{
		{"--binary=buf"},
		{"--binary==/bin/buf"},
		{"--binary=buf="},
		{"--binary=buf=/a", "--binary=buf=/b"},
	} {
		t.Run(args[len(args)-1], func(t *testing.T) {
			t.Chdir(t.TempDir())

			root := cmd.Root()
			root.SetArgs(append([]string{"vulncheck", "--dry-run"}, args...))

			err := root.ExecuteContext(t.Context())
			require.ErrorIs(t, err, cmd.ErrBinary)
		})
	}
}

func TestBinaryCollectsEachPair(t *testing.T) {
	probe := &cobra.Command{}
	binaries := cmd.BinaryFlag(probe, "")

	require.NoError(t, probe.ParseFlags([]string{"--binary=buf=/bin/buf", "--binary", "mockgen=/bin/mockgen"}))

	assert.Equal(t, []vulncheck.Binary{{Name: "buf", Path: "/bin/buf"}, {Name: "mockgen", Path: "/bin/mockgen"}},
		*binaries)
}
