package plan

import (
	"context"
	"io"
	"strconv"
	"strings"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun"

	"go.saifmahmud.name/pkg/tools/release/internal/git"
	"go.saifmahmud.name/pkg/tools/release/internal/report"
	"go.saifmahmud.name/pkg/tools/release/internal/workspace"
)

// DefaultRunnerName is the runner [ProvideRunner] registers.
const DefaultRunnerName = "plan"

// Request is what one run does, supplied by the plan command from its flags.
type Request struct {
	// Base is the pull request's base branch, such as origin/main.
	Base string

	// Out receives the lists and, in GitHub Actions, the step outputs.
	Out io.Writer

	// Getenv reads the environment, where go-githubactions learns whether it runs in GitHub Actions and where the step
	// outputs go.
	Getenv func(string) string
}

// WithRequest supplies the [Request] the runner serves.
func WithRequest(r Request) fx.Option {
	return fx.Supply(r)
}

// RunnerParams is what the runner takes from the graph.
type RunnerParams struct {
	fx.In

	Request Request
}

// ProvideRunner opts a command in to listing the modules and tools a pull request covers. The runner opens the
// repository in the working directory and returns once it has printed the lists, which ends the app.
func ProvideRunner() fx.Option {
	return kernelrun.ProvideRunner(DefaultRunnerName, newRunner)
}

func newRunner(p RunnerParams) kernelrun.Func {
	return func(ctx context.Context) error {
		repo, err := git.Open(ctx, ".")
		if err != nil {
			return err
		}

		ws, err := workspace.Load(repo.Root)
		if err != nil {
			return err
		}

		files, err := Diff(ctx, repo, p.Request.Base)
		if err != nil {
			return err
		}

		selected := Select(ws, files)

		tools, err := Tools(ctx, repo, files)
		if err != nil {
			return err
		}

		matrix, err := Matrix(selected)
		if err != nil {
			return err
		}

		w := report.New(p.Request.Out, p.Request.Getenv)
		w.Output("modules", matrix)
		w.Output("empty", strconv.FormatBool(len(selected) == 0))
		w.Output("tools", strings.Join(tools, " "))

		return nil
	}
}
