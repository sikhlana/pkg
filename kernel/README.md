# kernel

Turns cobra commands into running fx apps: a root command with the logging flags, and commands that build each app from those flags, the program's shared modules and their own, then run it with `kernelrun`. Failures are reported once, in the log's format, with their exit code intact.

## Configuration

None. `Options` holds the program's developer settings, fixed in code: how it loads config, the default log format, the text handler, the start and stop timeouts and the modules every command shares. The root command's flags are the operator's per-run choices; see Flags under Usage.

## Exported Members

| Name | Description |
|------|-------------|
| New | Returns an App with the program's Options. Panics, with an error matching log.ErrUnknownFormat, when Options.Format is neither json nor text. |
| Options | The program's developer settings, shared by every command. |
| Options.Config | Returns the program's config loading as an fx option, given --config's path, empty when the operator passed none. Nil means the program loads no config: no --config flag and nothing in the graph. |
| Options.Format | The default of --format: log.FormatJSON for a service, log.FormatText for an operator tool. |
| Options.TextHandler | Renders text records. Nil means tint.New. |
| Options.StartTimeout | Bounds the OnStart hooks. Zero means kernelrun's default. |
| Options.StopTimeout | Bounds the OnStop hooks. Zero means kernelrun's default. |
| Options.Shared | Part of every command's app, ahead of the command's own options. Nil means nothing. |
| App | Builds the program's commands and runs their apps. A small value, passed by value. |
| App.RootCommand | Returns cli.NewRootCommand's root with --debug, --quiet and --format added as persistent flags, with --debug and --quiet mutually exclusive, and --config too when Options.Config is set. |
| App.Command | Returns a command that takes no arguments and runs the app built from its options. The short form of App.CommandFrom, for a use line and a short description. |
| App.CommandFrom | Makes a cobra command the program described run the app built from its options, and returns the same command. Without Args of its own, it takes no arguments. Panics, with an error matching ErrRunSet, when it already has a Run or RunE. |
| App.Run | Builds a command's app from the root's flags, Options.Shared and its options, and runs it with kernelrun.Run on the command's context. For a command whose options depend on its arguments or flags, called from its RunE. |
| DebugFlag | The name of the --debug flag. |
| QuietFlag | The name of the --quiet flag. |
| FormatFlag | The name of the --format flag. |
| ConfigFlag | The name of the --config flag. |
| ErrMissingFlag | Returned by App.Run, naming the flag, for a command whose root wasn't built by App.RootCommand. |
| ErrRunSet | The error App.CommandFrom panics with, naming the command, for one that already has a Run or RunE. |

## Usage

### Standalone

`kernel` has no use outside cobra and fx: it exists to build cobra commands that run fx apps. A program without cobra calls `kernelrun.Run` directly and wires `log` itself.

### With fx

Build one `App` for the program, its root with `RootCommand`, and each command that runs an app with `CommandFrom`, or `Command` when a use line and a short description are enough. Write a command by hand only when its options depend on its arguments or flags, and call `Run` from its `RunE`, never `kernelrun.Run` or fx directly: a command that calls those itself gets none of the kernel's logging flags, logger, config loading or failure reporting, and has to wire each one again.

`RootCommand` calls `cli.NewRootCommand` and adds the kernel's flags. Don't pair `App` with a root from `cli.NewRootCommand` itself: every command that runs an app under it fails with `ErrMissingFlag`. The rest of `cli`, such as `Main` and `NewVersionCommand`, is used alongside `App` as usual.

Config loading goes in `Options.Config`, which passes `--config`'s path on as the loader's `Filename`, and other shared modules in `Options.Shared`:

```go
package main

import (
	"context"

	"github.com/spf13/cobra"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/cli"
	"go.saifmahmud.name/pkg/config/configloader"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/kernel"
	"go.saifmahmud.name/pkg/kernelrun"
	"go.saifmahmud.name/pkg/log"
)

func main() {
	cli.Main(root)
}

func root() *cobra.Command {
	app := kernel.New(kernel.Options{
		Format: log.FormatText,
		Config: func(path string) fx.Option {
			return configloader.Provide(configloader.Options[Config]{Name: "mytool", Filename: path})
		},
		Shared: fx.Options(httpserver.Module, httpserver.ProvideServer("api", newAPIServer)),
	})

	cmd := app.RootCommand("mytool", "Does my thing")

	cmd.AddCommand(
		cli.NewVersionCommand(),
		app.CommandFrom(&cobra.Command{
			Use:     "serve",
			Aliases: []string{"server"},
			Short:   "Serve the API",
			Long:    "Serve the API until a signal stops it.",
		}, httpserver.ProvideRunner("api")),
		app.Command("check", "Check the config", kernelrun.WithRunner("check", func(context.Context) error {
			return nil
		})),
		&cobra.Command{
			Use:   "import <file>",
			Short: "Import a file",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return app.Run(cmd, fx.Supply(ImportPath(args[0])), importer.ProvideRunner())
			},
		},
	)

	return cmd
}
```

#### Which method builds a command

| Method | When |
|--------|------|
| Command | The app is fixed, and a use line and a short description are enough, as for check above. |
| CommandFrom | The app is fixed, and the command needs anything else cobra offers, such as a long description, examples or aliases, as for serve. |
| Run | The app's options depend on the command's arguments or flags, as for import. |

`Command` and `CommandFrom` fix the app's options before the command's flags are parsed. `fx.Supply(req)` given to either copies a `req` whose flags aren't set yet, so the app gets their defaults whatever the operator passed; supply it from a `RunE` that calls `Run` instead.

A program with one job needs no subcommand for it. Give `CommandFrom` its root:

```go
app.CommandFrom(app.RootCommand("myserver", "Serves the API"), httpserver.ProvideRunner("api"))
```

#### Flags

| Flag | Description |
|------|-------------|
| --debug | Logs from Debug up, fx's own events included. Can't be combined with --quiet. |
| --quiet, -q | Logs from Warn up. Can't be combined with --debug. |
| --format | json or text. Defaults to Options.Format; any other value fails before an app is built. |
| --config | The config file, given to Options.Config. Present only when Options.Config is set. |

#### What each app gets

In order:

- fx's events through `log.NewEventLogger`, at Debug, with its failures at Error;
- a module of its own whose invoke makes the app's logger slog's default, so third-party `slog` and standard `log` output share its format. fx runs a module's invokes before its parent's, in the order modules are listed, so this one runs before any other module's invokes;
- `log.Module`, with the level and format from the flags, and `Options.TextHandler` or tint for text;
- `Options.Config`, given `--config`'s path, when the program loads config, so the loader reports through the app's logger and the shared modules can take the config;
- `Options.Shared`, then the command's own options.

While the app runs, the `log` package writes into its logger at Warn. The `log` package has no levels, and what libraries write through it is mostly error reports, net/http's ErrorLog for one, so they survive `--quiet`. When the command returns, for any reason, slog's default, the `log` package's output and flags, and that level are put back.

A command checks its config by registering a runner that returns once the config has loaded, as `check` does above: an app needs a runner to run.

#### How failures are reported

| Phase | Fails with | Reported by | Printed by cobra |
|-------|------------|-------------|------------------|
| flags | a parse error, an unknown --format, --debug with --quiet | cobra | yes |
| the kernel's wiring | ErrMissingFlag | cobra | yes |
| building and starting | the root cause | fx's event logger, with the full chain, at Error | no |
| runner checks | kernelrun.ErrCheck, with ErrNoRunners, ErrDuplicateRunner or ErrInvalidRunner | the kernel, at Error | no |
| run and stop | the crash and stop errors | kernelrun, at Error, per runner | no |

Once an app has been built, `Run` sets the command's `SilenceErrors` on any failure, so a JSON service never ends its log stream with a plain-text line and nothing is reported twice. The error is still returned, so `cli.Execute` exits with the code it picks: an exit error's own, so a runner returning `cli.Exit(3, err)` exits 3; for a failure a signal caused, such as a one-shot runner the signal interrupted, 128 plus the signal's number; and 1 otherwise. If the logger itself can't be built, fx falls back to its console logger, which still prints the failure.
