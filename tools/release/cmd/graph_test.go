package cmd_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun"
	"go.saifmahmud.name/pkg/log"

	"go.saifmahmud.name/pkg/tools/release/cmd"
	"go.saifmahmud.name/pkg/tools/release/internal/app"
	"go.saifmahmud.name/pkg/tools/release/internal/check"
	"go.saifmahmud.name/pkg/tools/release/internal/mise"
	"go.saifmahmud.name/pkg/tools/release/internal/plan"
	"go.saifmahmud.name/pkg/tools/release/internal/publish"
	"go.saifmahmud.name/pkg/tools/release/internal/vulncheck"
	"go.saifmahmud.name/pkg/tools/release/internal/workspace"
)

// noEnv is an environment with nothing set, so a test running in GitHub Actions never writes into the job's summary,
// annotations or step outputs.
func noEnv(string) string { return "" }

// validate resolves a command's whole graph, the app's tiers and its own runner set, without running it, so a missing
// provider fails here rather than when CI runs the command.
func validate(t *testing.T, runners fx.Option) {
	t.Helper()

	err := fx.ValidateApp(
		log.Module,
		app.Modules(),
		runners,
		fx.Invoke(fx.Annotate(func([]kernelrun.Runner) {}, fx.ParamTags(kernelrun.RunnerGroup))),
	)
	require.NoError(t, err)
}

func TestPlanGraph(t *testing.T) {
	validate(t, cmd.PlanRunners(plan.Request{Out: &bytes.Buffer{}, Getenv: noEnv}))
}

func TestCheckGraph(t *testing.T) {
	validate(t, cmd.CheckRunners(check.Request{Out: &bytes.Buffer{}, Getenv: noEnv}))
}

func TestGoworkGraph(t *testing.T) {
	validate(t, cmd.GoworkRunners(workspace.Request{Out: &bytes.Buffer{}}))
}

func TestToolsGraph(t *testing.T) {
	validate(t, cmd.ToolsRunners(mise.Request{Out: &bytes.Buffer{}}))
}

func TestPublishGraph(t *testing.T) {
	validate(t, cmd.PublishRunners(publish.Request{Out: &bytes.Buffer{}, Getenv: noEnv}))
}

func TestVulncheckGraph(t *testing.T) {
	validate(t, cmd.VulncheckRunners(vulncheck.Request{Out: &bytes.Buffer{}, Getenv: noEnv}))
}

func TestVulncheckDryRunGraph(t *testing.T) {
	validate(t, cmd.VulncheckDryRunRunners(vulncheck.Request{Out: &bytes.Buffer{}, Getenv: noEnv}))
}
