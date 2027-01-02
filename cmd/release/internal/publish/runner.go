package publish

import (
	"context"
	"io"
	"log/slog"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun"

	"go.saifmahmud.name/pkg/cmd/release/internal/git"
	"go.saifmahmud.name/pkg/cmd/release/internal/parallel"
	"go.saifmahmud.name/pkg/cmd/release/internal/report"
	"go.saifmahmud.name/pkg/cmd/release/internal/workspace"
)

// DefaultRunnerName is the runner [ProvideRunner] registers.
const DefaultRunnerName = "publish"

// Request is what one run does, supplied by the publish command from its flags.
type Request struct {
	// Jobs is how many modules to read, and versions to announce, at once.
	Jobs int

	// Out receives the report and, in GitHub Actions, the warnings.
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

	Request   Request
	Releases  Releases
	Announcer Announcer
	Logger    *slog.Logger
}

// ProvideRunner opts a command in to publishing releases with [Run], on HEAD of the repository holding the working
// directory. The runner refuses a working tree with [ErrDirtyTree], prints the report and a warning for each skipped
// version and failed announcement, and one when it couldn't learn whether to announce, and returns Run's error, which
// ends the app. It's a one-shot runner, so a run the caller's context interrupts fails with
// [kernelrun.ErrInterrupted].
func ProvideRunner() fx.Option {
	return kernelrun.ProvideOneShot(DefaultRunnerName, newRunner)
}

func newRunner(p RunnerParams) kernelrun.Func {
	return func(ctx context.Context) error {
		err := p.run(ctx)

		// A panic in a worker reaches the runner as an error, whose message leaves the stack out.
		parallel.LogPanics(ctx, p.Logger, slog.LevelError, err)

		return err
	}
}

func (p RunnerParams) run(ctx context.Context) error {
	repo, err := git.Open(ctx, ".")
	if err != nil {
		return err
	}

	ws, err := workspace.Load(repo.Root)
	if err != nil {
		return err
	}

	// VERSION files come from the working tree, and new tags go on HEAD, so the two must agree.
	clean, err := repo.Clean(ctx)
	if err != nil {
		return err
	}

	if !clean {
		return ErrDirtyTree
	}

	commit, err := repo.Commit(ctx, "HEAD")
	if err != nil {
		return err
	}

	published, err := Run(ctx, Options{
		Repo:      repo,
		Workspace: ws,
		SHA:       commit,
		Releases:  p.Releases,
		Proxy:     p.Announcer,
		Jobs:      p.Request.Jobs,
	})

	w := report.New(p.Request.Out, p.Request.Getenv)
	w.Summary(published.Markdown())

	for _, o := range published.Outcomes {
		if warning := o.SkippedWarning(); warning != "" {
			w.Warning(warning)
		}

		if o.ProxyErr != nil {
			w.Warning(o.ProxyErr.Error())
			parallel.LogPanics(ctx, p.Logger, slog.LevelWarn, o.ProxyErr)
		}
	}

	// A repository that isn't public is never announced, which is nothing to warn about; one GitHub wouldn't describe is.
	if published.VisibilityErr != nil {
		w.Warning(published.Unannounced())
	}

	return err
}
