package vulncheck

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun"

	"go.saifmahmud.name/pkg/tools/release/internal/git"
	"go.saifmahmud.name/pkg/tools/release/internal/githubclient"
	"go.saifmahmud.name/pkg/tools/release/internal/parallel"
	"go.saifmahmud.name/pkg/tools/release/internal/report"
	"go.saifmahmud.name/pkg/tools/release/internal/workspace"
)

// DefaultRunnerName is the runner [ProvideRunner] and [ProvideDryRunRunner] register.
const DefaultRunnerName = "vulncheck"

// Request is what one run does, supplied by the vulncheck command from its flags.
type Request struct {
	// Govulncheck is the govulncheck executable: a name looked up on PATH, or a path.
	Govulncheck string

	// Binaries are the tool executables to scan beside the modules.
	Binaries []Binary

	// Jobs is how many modules and tools to scan at once.
	Jobs int

	// Out receives the report and the issue's outcome.
	Out io.Writer

	// Getenv reads the environment, where go-githubactions learns whether it runs in GitHub Actions and where the job
	// summary goes.
	Getenv func(string) string
}

// WithRequest supplies the [Request] the runner serves.
func WithRequest(r Request) fx.Option {
	return fx.Supply(r)
}

// RunnerParams is what the runner [ProvideRunner] registers takes from the graph. The Tracker is required, so a graph
// without one fails to build rather than scanning without keeping the issue, the only alert the scan raises.
type RunnerParams struct {
	fx.In

	Request Request
	Tracker Tracker
	Config  githubclient.Config
	Logger  *slog.Logger
}

// DryRunRunnerParams is what the runner [ProvideDryRunRunner] registers takes from the graph: no Tracker, and so no
// token.
type DryRunRunnerParams struct {
	fx.In

	Request Request
	Logger  *slog.Logger
}

// ProvideRunner opts a command in to scanning with [Run] and keeping the issue in step with the findings, linking the
// run [RunURL] names. The runner scans the workspace of the repository holding the working directory, prints the
// report and what it did to the issue, and returns once it has, which ends the app. It's a one-shot runner, so a run
// the caller's context interrupts fails with [kernelrun.ErrInterrupted].
func ProvideRunner() fx.Option {
	return kernelrun.ProvideOneShot(DefaultRunnerName, newRunner)
}

// ProvideDryRunRunner opts a command in to scanning as [ProvideRunner]'s runner does, but leaving the issue alone. It's
// a one-shot runner too.
func ProvideDryRunRunner() fx.Option {
	return kernelrun.ProvideOneShot(DefaultRunnerName, newDryRunRunner)
}

func newRunner(p RunnerParams) kernelrun.Func {
	return runner(p.Request, p.Logger, p.Tracker, RunURL(p.Config))
}

func newDryRunRunner(p DryRunRunnerParams) kernelrun.Func {
	return runner(p.Request, p.Logger, nil, "")
}

// runner returns the run both registrations share; a nil tracker leaves the issue alone.
func runner(req Request, logger *slog.Logger, tracker Tracker, runURL string) kernelrun.Func {
	return func(ctx context.Context) error {
		err := execute(ctx, req, tracker, runURL)

		// A panic in a worker reaches the runner as an error, whose message leaves the stack out.
		parallel.LogPanics(ctx, logger, slog.LevelError, err)

		return err
	}
}

func execute(ctx context.Context, req Request, tracker Tracker, runURL string) error {
	repo, err := git.Open(ctx, ".")
	if err != nil {
		return err
	}

	ws, err := workspace.Load(repo.Root)
	if err != nil {
		return err
	}

	// Found before minutes of scanning, not after them.
	scanner, err := NewGovulncheck(req.Govulncheck)
	if err != nil {
		return err
	}

	results, outcome, err := Run(ctx, Options{
		Workspace: ws,
		Run:       scanner.Run,
		Binaries:  req.Binaries,
		RunBinary: scanner.RunBinary,
		Tracker:   tracker,
		RunURL:    runURL,
		Jobs:      req.Jobs,
	})

	w := report.New(req.Out, req.Getenv)

	switch {
	case errors.Is(err, ErrIncomplete):
		w.Summary(
			"> [!WARNING]\n> Some modules or tools couldn't be scanned (see the log), so this report is " +
				"incomplete and the issue was left alone.\n\n" + Markdown(results),
		)
	case results != nil:
		w.Summary(Markdown(results))
	}

	if err != nil {
		return err
	}

	if tracker != nil {
		_, _ = fmt.Fprintf(req.Out, "issue: %s %s\n", outcome.Action, issueRef(outcome.Issue))
	}

	return nil
}

func issueRef(number int) string {
	if number == 0 {
		return ""
	}

	return "#" + strconv.Itoa(number)
}
