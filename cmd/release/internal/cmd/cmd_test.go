package cmd_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/testing/httpclienttest"

	"go.saifmahmud.name/pkg/cmd/release/internal/cmd"
	"go.saifmahmud.name/pkg/cmd/release/internal/fixture"
	"go.saifmahmud.name/pkg/cmd/release/internal/publish"
	"go.saifmahmud.name/pkg/cmd/release/internal/workspace"
)

// TestCommandsNeedAModulePath runs each command that checks or scans modules where no module path is declared. None
// prints a report, so none got as far as its work.
func TestCommandsNeedAModulePath(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.Remove(".module-path")
	f.Commit("Add logger (#1)")
	t.Chdir(f.Root)

	for _, args := range [][]string{
		{"plan", "--base", "HEAD"},
		{"check", "--base", "HEAD"},
		{"vulncheck", "--dry-run"},
	} {
		t.Run(args[0], func(t *testing.T) {
			var out bytes.Buffer

			root := cmd.Root()
			root.SetOut(&out)
			root.SetArgs(args)

			err := root.ExecuteContext(t.Context())
			require.ErrorIs(t, err, workspace.ErrModulePath)
			require.ErrorContains(t, err, ".module-path")
			assert.Empty(t, out.String())
		})
	}
}

// TestPublishNeedsAModulePath runs publish where no module path is declared, with a fake that fails the test on any
// request, so neither GitHub nor the proxy hears from it.
func TestPublishNeedsAModulePath(t *testing.T) {
	f, _ := publishFixture(t)
	f.Remove(".module-path")
	f.Commit("Drop .module-path")
	t.Setenv("RELEASE_GITHUB_TOKEN", "t0ken")
	t.Setenv("RELEASE_GITHUB_REPOSITORY", "sikhlana/pkg")

	var out bytes.Buffer

	err := runWired(t, httpclienttest.New(t), cmd.PublishRunners(publish.Request{Jobs: 1, Out: &out, Getenv: noEnv}))
	require.ErrorIs(t, err, workspace.ErrModulePath)
	require.ErrorContains(t, err, ".module-path")
	assert.Empty(t, out.String())
}

// TestCheckReadsTheModulePathFromTheRoot runs check inside a module whose own .module-path would fail it.
func TestCheckReadsTheModulePathFromTheRoot(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.Write("logger/.module-path", "example.com/decoy\n")
	f.Commit("Add logger (#1)")
	t.Chdir(filepath.Join(f.Root, "logger"))

	var out bytes.Buffer

	root := cmd.Root()
	root.SetOut(&out)
	root.SetArgs([]string{"check", "--base", "HEAD"})
	require.NoError(t, root.ExecuteContext(t.Context()))

	assert.Contains(t, out.String(), "No library module changed.")
}

// TestTestsLeaveTheJobSummaryAlone runs a test whose command prints a report as a GitHub Actions job would run it. A
// command run through Root reads the real environment, where the job's summary and step outputs are.
func TestTestsLeaveTheJobSummaryAlone(t *testing.T) {
	const reporting = "TestCheckReadsTheModulePathFromTheRoot"

	self, err := os.Executable()
	require.NoError(t, err)

	summary := filepath.Join(t.TempDir(), "summary")
	output := filepath.Join(t.TempDir(), "output")

	for _, file := range []string{summary, output} {
		require.NoError(t, os.WriteFile(file, nil, 0o600))
	}

	run := exec.CommandContext(t.Context(), self, "-test.v", "-test.run=^"+reporting+"$")

	run.Env = append(os.Environ(), "GITHUB_ACTIONS=true", "GITHUB_STEP_SUMMARY="+summary, "GITHUB_OUTPUT="+output)

	out, err := run.CombinedOutput()
	require.NoError(t, err, "%s", out)
	require.Contains(t, string(out), "--- PASS: "+reporting)

	for _, file := range []string{summary, output} {
		data, readErr := os.ReadFile(file)
		require.NoError(t, readErr)
		assert.Empty(t, string(data))
	}
}
