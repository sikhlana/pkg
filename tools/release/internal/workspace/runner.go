package workspace

import (
	"context"
	"fmt"
	"io"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun"

	"go.saifmahmud.name/pkg/tools/release/internal/git"
)

// DefaultRunnerName is the runner [ProvideRunner] registers.
const DefaultRunnerName = "gowork"

// Request is what one run does, supplied by the gowork command.
type Request struct {
	// Out receives the line naming go.work when it's written.
	Out io.Writer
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

// ProvideRunner opts a command in to writing go.work, with [WriteGoWork], at the root of the repository holding the
// working directory. The runner never loads the workspace, so it repairs a go.work that doesn't parse, and returns once
// it's written, which ends the app.
func ProvideRunner() fx.Option {
	return kernelrun.ProvideRunner(DefaultRunnerName, newRunner)
}

func newRunner(p RunnerParams) kernelrun.Func {
	return func(ctx context.Context) error {
		repo, err := git.Open(ctx, ".")
		if err != nil {
			return err
		}

		changed, err := WriteGoWork(repo.Root)
		if err != nil {
			return err
		}

		if changed {
			_, _ = fmt.Fprintf(p.Request.Out, "wrote %s\n", GoWorkFile)
		}

		return nil
	}
}
