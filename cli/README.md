# cli

Cobra scaffolding for a program's `main`: a context that a signal cancels, exit codes that commands return instead of calling `os.Exit`, consistent root and version commands, and build information that works with or without link-time flags.

## Configuration

None. `cli` runs in `main`, before any configuration is loaded.

## Exported Members

| Name | Description |
|------|-------------|
| SignalContext | Returns a copy of a parent context that the first SIGINT or SIGTERM cancels, with a SignalError as its cause. A second signal ends the process. |
| SignalError | The cause of a context that SignalContext cancelled; errors.Is matches it against context.Canceled. |
| SignalError.Signal | The signal that cancelled the context. |
| SignalError.Error | Returns the signal's name followed by signal received, such as interrupt signal received. |
| SignalError.Is | Reports whether the target is context.Canceled. |
| Main | Runs a program: starts SignalContext, builds the command tree, runs it with Execute and exits with its code. Never returns. |
| CommandFunc | A function returning a program's root command, as Main takes it. |
| Execute | Runs a command tree's root with a context, given to every command in the tree, and returns the process exit code for its result. |
| ExitError | An error that chooses the process exit code, returned from a command directly or wrapped. |
| ExitError.Code | The exit code. Codes outside 1 to 255 exit 1. |
| ExitError.Err | The underlying error, or nil. |
| ExitError.Error | Returns the underlying error's message, or exit status N, the code the process exits with, when Err is nil. |
| ExitError.Unwrap | Returns the underlying error. |
| Exit | Returns an error, always an ExitError, with a code and an underlying error, which may be nil. |
| NewRootCommand | Returns a root command with no flags of its own beyond cobra's --help and --version, and no usage text on errors. |
| NewVersionCommand | Returns a version subcommand that prints the root's name and Version, the same line as --version. |
| Version | The version, set at link time. Empty unless the build sets it. |
| Revision | The version-control revision, set at link time. Empty unless the build sets it. |
| Time | The time of the revision, set at link time. Empty unless the build sets it. |
| BuildInfo | How the running program was built. |
| BuildInfo.Version | The version; dev when nothing set or stamped one. |
| BuildInfo.Revision | The version-control revision, or empty when unknown. |
| BuildInfo.Time | The time of the revision, or empty when unknown. |
| BuildInfo.Modified | Whether the go command recorded uncommitted changes at build time. |
| BuildInfo.String | Renders the version line, such as v1.2.3 (abc123, 2026-10-16T09:00:00Z, modified). |
| ReadBuildInfo | Resolves the running program's BuildInfo from link-time values, then from what the go command stamped. |

## Usage

### Standalone

`main` hands `Main` the function that builds the command tree:

```go
package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"go.saifmahmud.name/pkg/cli"
)

func main() {
	cli.Main(newRoot)
}

func newRoot() *cobra.Command {
	root := cli.NewRootCommand("myapp", "Does my thing")
	root.AddCommand(cli.NewVersionCommand(), newServeCommand())

	return root
}

func newServeCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "Serve requests",
		RunE: func(cmd *cobra.Command, _ []string) error {
			fmt.Fprintln(cmd.OutOrStdout(), "serving")

			<-cmd.Context().Done()

			return nil
		},
	}
}
```

`Main` installs the signal handler before calling `newRoot`, runs the tree under the signal-aware context, releases the handler and only then calls `os.Exit`, which would skip it if deferred. A program that needs something else between those steps uses the parts directly, keeping `os.Exit` out of the function that defers `stop`:

```go
func main() {
	os.Exit(run())
}

func run() int {
	ctx, stop := cli.SignalContext(context.Background())
	defer stop()

	return cli.Execute(ctx, newRoot())
}
```

A failing command prints `Error: <message>` on standard error and exits with the code [Exit codes](#exit-codes) describes: 1, unless the command chose another or a signal caused the failure. The usage text isn't printed for any failure, flag errors included; `--help` still prints it.

#### Signals

The first Ctrl-C (SIGINT) or SIGTERM cancels the context every command receives, and `context.Cause(ctx)` is a `*cli.SignalError` naming the signal. The program then shuts down at its own pace, and exits 0 if it shuts down cleanly. A command whose failure the signal caused, by returning an error that wraps `context.Cause(ctx)`, exits 128 plus the signal's number instead: 130 for SIGINT, 143 for SIGTERM (see [Exit codes](#exit-codes)). A second Ctrl-C ends the process straight away, with the operating system's usual status (130 in a shell).

The handler is released before the context is cancelled, so the second signal gets whatever action the process started with. That's normally the default, which ends the process, with two exceptions:

- A process started with the signal ignored, such as a background job in a script (`myapp &`), ignores it again. SIGTERM still ends it.
- Anything else in the program that subscribes to SIGINT or SIGTERM with `signal.Notify` keeps receiving it, so the process carries on.

#### Exit codes

Return an `ExitError` to choose the exit code. It can be wrapped like any other error:

```go
return cli.Exit(2, fmt.Errorf("reading %s: %w", path, err))

return fmt.Errorf("serving: %w", cli.Exit(3, err))
```

A code outside 1 to 255 exits 1, so a failed command never reports success: Unix keeps only the low 8 bits of an exit code, so 256 would otherwise exit 0.

An error that wraps a `*cli.SignalError` and no `ExitError` exits 128 plus the signal's number, as a shell reports a process the signal ended: 130 for SIGINT, 143 for SIGTERM. That's the error a command returns when it gives up because the signal cancelled its context:

```go
case <-ctx.Done():
	return fmt.Errorf("waiting for the upload: %w", context.Cause(ctx))
```

An `ExitError` still wins, so a command that chose its code keeps it. Any other error exits 1.

#### Quiet exits

A command that reports through its exit code alone, as `grep` and `diff` do, silences cobra's error output and returns an `ExitError` with no underlying error:

```go
RunE: func(cmd *cobra.Command, _ []string) error {
	if !found {
		cmd.SilenceErrors = true

		return cli.Exit(1, nil)
	}

	return nil
},
```

#### Version information

`myapp --version` and `myapp version` print the same line. A plain `go build` from a clean checkout tagged `v1.2.3` prints:

```text
myapp v1.2.3 (9b1c2d3e4f5a6b7c8d9e0f1a2b3c4d5e6f7a8b9c, 2026-10-16T09:00:00Z)
```

The revision and commit time come from version control, as the go command stamps them. With uncommitted changes the version gains `+dirty` and the list ends in `modified`. With nothing to go on, such as a `-buildvcs=false` build, the line is `myapp dev`.

A build without the `.git` directory, such as a Docker build that excludes it, sets the values at link time instead:

```bash
go build -ldflags "\
  -X 'go.saifmahmud.name/pkg/cli.Version=${VERSION}' \
  -X 'go.saifmahmud.name/pkg/cli.Revision=${REVISION}' \
  -X 'go.saifmahmud.name/pkg/cli.Time=${COMMIT_TIME}'" \
  ./cmd/myapp
```

The single quotes keep a value with spaces in one piece. `Time` takes any format, but the one the go command stamps is the commit time in UTC, RFC 3339, which git prints with:

```bash
COMMIT_TIME=$(TZ=UTC git log -1 --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ)
```

Each value set at link time wins, and each one left unset still comes from version control, so a CI job can set `Version` alone. `ReadBuildInfo` returns the same values as a `BuildInfo`, for a program that also wants them elsewhere, such as a log attribute.

### With fx

Build the commands of a program that runs fx apps with the `App` of [kernel](../kernel/README.md): the root with `RootCommand`, and each command that runs an app with `CommandFrom`, or `Command` when a use line and a short description are enough. Write one by hand only when its options depend on its arguments or flags, and call `App.Run` from its `RunE`. A command that calls `kernelrun.Run` itself gets none of the kernel's logging flags, logger, config loading or failure reporting, and has to wire each one again.

`App.RootCommand` calls `NewRootCommand` and adds the kernel's flags. Don't pair `App` with a root from `NewRootCommand` itself: every command that runs an app under it fails with `kernel.ErrMissingFlag`. The rest of `cli`, such as `Main` and `NewVersionCommand`, is used alongside `App` as usual.

`cli` doesn't provide an fx module: it runs before any fx app exists. In a program without `kernel`, a command runs the app under its own context with [kernelrun](../kernelrun)'s `Run`, which starts it, runs its runners until the first returns or the context ends, and stops it:

```go
func newServeCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "Serve requests",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return kernelrun.Run(cmd.Context(), kernelrun.Options{},
				// The modules this command needs, and the runners it runs, such as httpserver.ProvideRunner(name).
			)
		},
	}
}
```

`Run` waits on the context rather than calling `app.Run`, `app.Done` or `app.Wait`. Those subscribe to SIGINT and SIGTERM themselves, which would stop a second Ctrl-C from ending a hung shutdown.
