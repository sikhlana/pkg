package main

import (
	"bytes"
	"runtime"
	"strconv"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/tools/release/vulncheck"
)

func TestJobsBelowOneIsRejectedBeforeAnyWork(t *testing.T) {
	for _, command := range []string{"check", "publish", "vulncheck"} {
		t.Run(command, func(t *testing.T) {
			// Outside a repository, any work would fail on opening it first.
			t.Chdir(t.TempDir())

			root := newRootCommand()
			root.SetArgs([]string{command, "--jobs", "0"})

			err := root.ExecuteContext(t.Context())
			require.ErrorIs(t, err, errJobs)
			require.ErrorContains(t, err, "--jobs must be at least 1, not 0")
		})
	}
}

func TestJobsMustBeANumber(t *testing.T) {
	t.Chdir(t.TempDir())

	root := newRootCommand()
	root.SetArgs([]string{"check", "--jobs", "many"})

	err := root.ExecuteContext(t.Context())
	require.ErrorIs(t, err, errJobs)
	require.ErrorContains(t, err, `--jobs must be at least 1, not "many"`)
}

func TestJobsDefaultsToGOMAXPROCS(t *testing.T) {
	cmd := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error { return nil }}
	jobs := jobsFlag(cmd, "how many")

	cmd.SetArgs(nil)
	require.NoError(t, cmd.ExecuteContext(t.Context()))

	assert.Equal(t, runtime.GOMAXPROCS(0), *jobs)
	assert.Equal(t, strconv.Itoa(runtime.GOMAXPROCS(0)), cmd.Flags().Lookup("jobs").DefValue)
}

func TestGoreleaseMemoryBelowOneIsRejectedBeforeAnyWork(t *testing.T) {
	for _, value := range []string{"0", "-1"} {
		t.Run(value, func(t *testing.T) {
			// Outside a repository, any work would fail on opening it first.
			t.Chdir(t.TempDir())

			root := newRootCommand()
			root.SetArgs([]string{"check", "--gorelease-memory-mib=" + value})

			err := root.ExecuteContext(t.Context())
			require.ErrorIs(t, err, errGoreleaseMemory)
			require.ErrorContains(t, err, "--gorelease-memory-mib must be at least 1, not "+value)
		})
	}
}

func TestGoreleaseMemoryHelpShowsTheDefault(t *testing.T) {
	var out bytes.Buffer

	root := newRootCommand()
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

			root := newRootCommand()
			root.SetArgs(append([]string{"vulncheck", "--dry-run"}, args...))

			err := root.ExecuteContext(t.Context())
			require.ErrorIs(t, err, errBinary)
		})
	}
}

func TestBinaryCollectsEachPair(t *testing.T) {
	cmd := &cobra.Command{}
	binaries := binaryFlag(cmd, "")

	require.NoError(t, cmd.ParseFlags([]string{"--binary=buf=/bin/buf", "--binary", "mockgen=/bin/mockgen"}))

	assert.Equal(t, []vulncheck.Binary{{Name: "buf", Path: "/bin/buf"}, {Name: "mockgen", Path: "/bin/mockgen"}},
		*binaries)
}
