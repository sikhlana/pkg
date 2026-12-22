package mise

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun"

	"go.saifmahmud.name/pkg/tools/release/internal/git"
)

// DefaultRunnerName is the runner [ProvideRunner] registers.
const DefaultRunnerName = "tools"

// Request is what one run does, supplied by the tools command.
type Request struct {
	// Out receives a name=path line for each Go-built tool.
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

// ProvideRunner opts a command in to listing the Go-built tools [File] pins, as [GoBinaries] finds them, in the
// repository holding the working directory. The runner never loads the workspace, and returns once it has printed the
// list, which ends the app.
func ProvideRunner() fx.Option {
	return kernelrun.ProvideRunner(DefaultRunnerName, newRunner)
}

func newRunner(p RunnerParams) kernelrun.Func {
	return func(ctx context.Context) error {
		repo, err := git.Open(ctx, ".")
		if err != nil {
			return err
		}

		data, err := os.ReadFile(filepath.Join(repo.Root, File))
		if err != nil {
			return fmt.Errorf("reading %s: %w", File, err)
		}

		pins, err := Pins(data)
		if err != nil {
			return err
		}

		binaries, err := GoBinaries(ctx, pins, Which(repo.Root))
		if err != nil {
			return err
		}

		for _, b := range binaries {
			_, _ = fmt.Fprintf(p.Request.Out, "%s=%s\n", b.Name, b.Path)
		}

		return nil
	}
}
