package check

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"path/filepath"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun"

	"go.saifmahmud.name/pkg/tools/release/internal/git"
	"go.saifmahmud.name/pkg/tools/release/internal/gorelease"
	"go.saifmahmud.name/pkg/tools/release/internal/licence"
	"go.saifmahmud.name/pkg/tools/release/internal/parallel"
	"go.saifmahmud.name/pkg/tools/release/internal/report"
	"go.saifmahmud.name/pkg/tools/release/internal/workspace"
)

// DefaultRunnerName is the runner [ProvideRunner] registers.
const DefaultRunnerName = "check"

// Request is what one run does, supplied by the check command from its flags.
type Request struct {
	// Base is the pull request's base branch, such as origin/main.
	Base string

	// Gorelease is the gorelease executable: a name looked up on PATH, or a path.
	Gorelease string

	// GoreleaseMemoryMiB caps each gorelease run's resident memory, in MiB. The flag only takes values from 1 up.
	GoreleaseMemoryMiB int

	// Jobs is how many modules to check at once.
	Jobs int

	// Out receives the report and, in GitHub Actions, the annotations.
	Out io.Writer

	// Getenv reads the environment, where go-githubactions learns whether it runs in GitHub Actions and where the job
	// summary goes.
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
	Logger  *slog.Logger
}

// ProvideRunner opts a command in to checking a pull request. The runner opens the repository in the working
// directory, prints the report, and returns [ErrFailed] when a rule is broken, which ends the app. It's a one-shot
// runner, so a run the caller's context interrupts fails with [kernelrun.ErrInterrupted].
func ProvideRunner() fx.Option {
	return kernelrun.ProvideOneShot(DefaultRunnerName, newRunner)
}

func newRunner(p RunnerParams) kernelrun.Func {
	return func(ctx context.Context) error {
		err := run(ctx, p.Request)

		// A panic in a worker reaches the runner as an error, whose message leaves the stack out.
		parallel.LogPanics(ctx, p.Logger, slog.LevelError, err)

		return err
	}
}

func run(ctx context.Context, req Request) error {
	repo, err := git.Open(ctx, ".")
	if err != nil {
		return err
	}

	ws, err := workspace.Load(repo.Root)
	if err != nil {
		return err
	}

	r, err := Run(ctx, Options{
		Repo:      repo,
		Workspace: ws,
		Base:      req.Base,
		Jobs:      req.Jobs,
		Gorelease: goreleaseRunner(req.Gorelease, req.GoreleaseMemoryMiB),
		Licences:  licence.GoList{}.List,
	})
	if err != nil {
		return err
	}

	w := report.New(req.Out, req.Getenv)
	w.Summary(r.Markdown())
	w.Errors(r.Problems)

	if r.Failed() {
		return ErrFailed
	}

	return nil
}

// goreleaseRunner returns [Options.Gorelease]: a [gorelease.Runner] for the gorelease executable named by path, a name
// looked up on PATH or a path, capped at memoryMiB. The path is made absolute, since gorelease runs in each module's
// directory.
func goreleaseRunner(path string, memoryMiB int) func(context.Context) (gorelease.Runner, error) {
	return func(context.Context) (gorelease.Runner, error) {
		bin, err := exec.LookPath(path)
		if err != nil {
			return gorelease.Runner{}, fmt.Errorf("finding gorelease: %w", err)
		}

		if bin, err = filepath.Abs(bin); err != nil {
			return gorelease.Runner{}, fmt.Errorf("resolving gorelease: %w", err)
		}

		return gorelease.Runner{
			Path:        bin,
			MemoryLimit: uint64(memoryMiB) << 20, //nolint:gosec // The flag only takes values from 1 up.
		}, nil
	}
}
