// Package kernel turns cobra commands into running fx apps: a root command with the logging flags, and commands that
// build each app from those flags, the program's shared modules and their own, then run it with kernelrun. Failures are
// reported once, in the log's format, with their exit code intact.
package kernel

import (
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/spf13/cobra"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/cli"
	"go.saifmahmud.name/pkg/kernelrun"
	"go.saifmahmud.name/pkg/log"
	"go.saifmahmud.name/pkg/log/tint"
)

// Options holds a program's developer settings, shared by every command it builds.
type Options struct {
	// Config returns the program's config loading as an fx option, given --config's path, which is empty when the
	// operator passed none. Nil means the program loads no config: there's no --config flag and nothing in the graph.
	Config func(path string) fx.Option

	// Format is --format's default: log.FormatJSON for a service, log.FormatText for an operator tool.
	Format log.Format

	// TextHandler renders log.FormatText records. Nil means tint.New.
	TextHandler log.TextHandlerProvider

	// StartTimeout bounds the app's OnStart hooks. Zero means kernelrun.DefaultStartTimeout.
	StartTimeout time.Duration

	// StopTimeout bounds the app's OnStop hooks. Zero means kernelrun.DefaultStopTimeout.
	StopTimeout time.Duration

	// Shared is part of every command's app, ahead of the command's own options. Nil means nothing.
	Shared fx.Option
}

// App builds a program's cobra commands and runs their fx apps, with the logger wired from the root's flags.
type App struct {
	o Options
}

// New returns an App with the program's Options. It panics, with an error matching log.ErrUnknownFormat, when
// Options.Format is neither log.FormatJSON nor log.FormatText: a mistake in the program's code that every command
// would otherwise report as the operator's.
func New(o Options) App {
	if _, err := o.Format.MarshalText(); err != nil {
		panic(fmt.Errorf("kernel: New: Options.Format: %w", err))
	}

	return App{o: o}
}

// RootCommand returns cli.NewRootCommand's root with three persistent flags added: --debug, --quiet with the
// shorthand -q, and --format, a log.Format defaulting to Options.Format. --debug and --quiet are mutually exclusive,
// on the root and every command under it, and an unknown --format fails while the flags are parsed. When
// Options.Config is set, it adds --config too, without a shorthand.
func (a App) RootCommand(name, short string) *cobra.Command {
	cmd := cli.NewRootCommand(name, short)

	flags := cmd.PersistentFlags()

	flags.Bool(DebugFlag, false, "log from debug up")
	flags.BoolP(QuietFlag, "q", false, "log from warn up")
	// A backquoted word in a flag's usage is its value's placeholder in help: pflag can't name one for a TextVar, and
	// would call --config's "string".
	flags.TextVar(new(log.Format), FormatFlag, a.o.Format, "log `format`: json or text")

	if a.o.Config != nil {
		flags.String(ConfigFlag, "", "path to the config `file`")
	}

	cmd.MarkFlagsMutuallyExclusive(DebugFlag, QuietFlag)

	return cmd
}

// Command returns a command that takes no arguments and runs the app built from opts. It's the short form of
// [App.CommandFrom], for a command that needs only a use line and a short description. One whose options depend on its
// arguments or flags calls [App.Run] from its RunE instead.
func (a App) Command(use, short string, opts ...fx.Option) *cobra.Command {
	return a.CommandFrom(&cobra.Command{Use: use, Short: short}, opts...)
}

// CommandFrom makes cmd run the app built from opts, through [App.Run], and returns cmd itself, changed: it sets RunE,
// and Args to cobra.NoArgs when nil, since cobra would let a subcommand take any argument and ignore it. Everything
// else set on cmd is kept.
//
// opts are fixed when CommandFrom is called, before cmd's flags are parsed, so fx.Supply of a flag's variable supplies
// the flag's default. A command whose options depend on its arguments or flags calls [App.Run] from its RunE instead.
//
// It panics, with an error matching [ErrRunSet], when cmd already has a Run or RunE: replacing it would drop its work
// without a word.
func (a App) CommandFrom(cmd *cobra.Command, opts ...fx.Option) *cobra.Command {
	if cmd.Runnable() {
		panic(fmt.Errorf("kernel: CommandFrom: %w: %s", ErrRunSet, cmd.Name()))
	}

	if cmd.Args == nil {
		cmd.Args = cobra.NoArgs
	}

	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		return a.Run(cmd, opts...)
	}

	return cmd
}

// Run runs cmd's app with kernelrun.Run on cmd's context, with fx's events through log.NewEventLogger, log.Module set
// from the root's flags and Options.TextHandler (tint.New when nil), and Options.Config's option for --config's path.
// The app's logger becomes slog's default before any other module's invoke runs, and Options.Shared precedes opts.
//
// While the app runs, the log package writes into the app's logger at Warn, so --quiet keeps what libraries report
// through it. slog's default logger, the log package's output and flags, and that level are restored when Run returns.
// A flag the root lacks fails with ErrMissingFlag before any app is built; --config is looked for only when
// Options.Config is set.
//
// When the run fails, Run sets cmd.SilenceErrors, since the failure has already been logged, and still returns the
// error so its exit code reaches cli.Execute.
func (a App) Run(cmd *cobra.Command, opts ...fx.Option) error {
	flags, err := readFlags(cmd.Flags(), a.o.Config != nil)
	if err != nil {
		return err
	}

	textHandler := a.o.TextHandler

	if textHandler == nil {
		textHandler = tint.New
	}

	var logger *slog.Logger

	options := []fx.Option{
		fx.WithLogger(log.NewEventLogger),
		// fx runs a module's invokes before its parent's own, in the order the modules are listed, so a module listed
		// first makes the logger slog's default ahead of every other module's invokes.
		fx.Module("kernel", fx.Invoke(slog.SetDefault)),
		log.Module,
		log.WithDebug(flags.debug),
		log.WithQuiet(flags.quiet),
		log.WithFormat(flags.format),
		log.WithTextHandler(textHandler),
		fx.Populate(&logger),
	}

	if a.o.Config != nil {
		if opt := a.o.Config(flags.config); opt != nil {
			options = append(options, opt)
		}
	}

	if a.o.Shared != nil {
		options = append(options, a.o.Shared)
	}

	restoreDefaults := swapDefaults()
	defer restoreDefaults()

	err = kernelrun.Run(
		cmd.Context(),
		kernelrun.Options{StartTimeout: a.o.StartTimeout, StopTimeout: a.o.StopTimeout},
		append(options, opts...)...,
	)
	if err == nil {
		return nil
	}

	// kernelrun leaves the failures of its runner checks to its caller, and fx never sees them. The logger is in place:
	// the checks run after the app, and with it the logger, is built.
	if errors.Is(err, kernelrun.ErrCheck) {
		logger.LogAttrs(cmd.Context(), slog.LevelError, "checking runners failed", slog.Any("error", err))
	}

	cmd.SilenceErrors = true

	return err
}
