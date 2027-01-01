package kernel_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"syscall"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/cli"
	"go.saifmahmud.name/pkg/kernel"
	"go.saifmahmud.name/pkg/kernelrun"
	"go.saifmahmud.name/pkg/log"
)

func TestDebugAndQuietExclusiveOnASubcommand(t *testing.T) {
	var ran bool

	root, _ := program(kernel.Options{}, flagRunner(&ran))

	code, stderr := execute(t, root, "run", "--debug", "--quiet")

	assert.Equal(t, 1, code)
	assert.Contains(t, stderr, "[debug quiet]")
	assert.False(t, ran, "the app ran")
}

func TestQuietOnASubcommand(t *testing.T) {
	root, out := program(kernel.Options{}, levelRunner())

	code, _ := execute(t, root, "run", "-q")

	require.Equal(t, 0, code)
	assert.Equal(t, []string{"warn record"}, out.messages(t, ""))
}

func TestUnknownFormat(t *testing.T) {
	var ran bool

	root, _ := program(kernel.Options{}, flagRunner(&ran))

	code, stderr := execute(t, root, "run", "--format", "yaml")

	assert.Equal(t, 1, code)
	assert.Contains(t, stderr, "unknown log format")
	assert.False(t, ran, "the app ran")
}

func TestHelp(t *testing.T) {
	withConfig := kernel.Options{Config: func(string) fx.Option { return fx.Options() }}

	tests := []struct {
		name    string
		options kernel.Options
		check   func(t *testing.T, help string)
	}{
		{
			name:  "--format shows a placeholder",
			check: func(t *testing.T, help string) { assert.Contains(t, help, "--format format") },
		},
		{
			name:    "--config shows a placeholder",
			options: withConfig,
			check:   func(t *testing.T, help string) { assert.Regexp(t, `--config file\s`, help) },
		},
		{
			name:  "without config, no --config",
			check: func(t *testing.T, help string) { assert.NotContains(t, help, "--config") },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, _ := program(tt.options)

			var help bytes.Buffer

			root.SetOut(&help)
			root.SetErr(&bytes.Buffer{})
			root.SetArgs([]string{"run", "--help"})

			require.Equal(t, 0, cli.Execute(t.Context(), root))
			tt.check(t, help.String())
		})
	}
}

func TestNewPanicsOnAnUnknownFormat(t *testing.T) {
	defer func() {
		err, ok := recover().(error)
		require.True(t, ok, "New panicked with an error")
		require.ErrorIs(t, err, log.ErrUnknownFormat)
		assert.EqualError(t, err, "kernel: New: Options.Format: unknown log format: Format(5)")
	}()

	kernel.New(kernel.Options{Format: log.Format(5)})
}

func TestProgramDefaultFormatWithTint(t *testing.T) {
	t.Setenv("NO_COLOR", "1")

	root, out := program(kernel.Options{Format: log.FormatText}, levelRunner())

	code, _ := execute(t, root, "run")

	require.Equal(t, 0, code)
	assert.Contains(t, out.String(), "INF info record")
	assert.NotContains(t, out.String(), "{")
}

func TestProgramTextHandler(t *testing.T) {
	custom := func(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
		return slog.NewTextHandler(w, &slog.HandlerOptions{
			Level: opts.Level,
			ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
				if a.Key == slog.MessageKey {
					a.Key = "custom_msg"
				}

				return a
			},
		})
	}

	root, out := program(kernel.Options{TextHandler: custom}, levelRunner())

	code, _ := execute(t, root, "run", "--format", "text")

	require.Equal(t, 0, code)
	assert.Contains(t, out.String(), `custom_msg="info record"`)
}

func TestDebugLevelAndFxEvents(t *testing.T) {
	hook := fx.Invoke(func(lc fx.Lifecycle) {
		lc.Append(fx.StartHook(func() {}))
	})

	root, out := program(kernel.Options{}, levelRunner(), hook)

	code, _ := execute(t, root, "run", "--debug")

	require.Equal(t, 0, code)

	messages := out.messages(t, "")

	assert.Contains(t, messages, "debug record")
	assert.Contains(t, messages, "provided")
	assert.Contains(t, messages, "invoking")
	assert.Contains(t, messages, "OnStart hook executed")
}

func TestConfigGivenThePath(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "with --config", args: []string{"run", "--config", "./app.yaml"}, want: "./app.yaml"},
		{name: "without --config", args: []string{"run"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var (
				called bool
				got    string
			)

			config := func(path string) fx.Option {
				called, got = true, path

				return fx.Options()
			}

			root, _ := program(kernel.Options{Config: config}, kernelrun.WithRunner("app", returnNil))

			code, _ := execute(t, root, tt.args...)

			require.Equal(t, 0, code)
			assert.True(t, called, "Config wasn't called")
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestConfigIsPartOfTheApp(t *testing.T) {
	type config string

	var got config

	root, _ := program(
		kernel.Options{Config: func(path string) fx.Option { return fx.Supply(config(path)) }},
		kernelrun.ProvideRunner("app", func(c config) kernelrun.Func {
			return func(context.Context) error {
				got = c

				return nil
			}
		}),
	)

	code, _ := execute(t, root, "run", "--config", "./app.yaml")

	require.Equal(t, 0, code)
	assert.Equal(t, config("./app.yaml"), got)
}

func TestWithoutConfigTheFlagIsUnknown(t *testing.T) {
	var ran bool

	root, _ := program(kernel.Options{}, flagRunner(&ran))

	code, stderr := execute(t, root, "run", "--config", "./app.yaml")

	assert.Equal(t, 1, code)
	assert.Contains(t, stderr, "--config")
	assert.False(t, ran, "the app ran")
}

func TestConfigReturningNil(t *testing.T) {
	var ran bool

	root, _ := program(kernel.Options{Config: func(string) fx.Option { return nil }}, flagRunner(&ran))

	code, stderr := execute(t, root, "run")

	require.Equal(t, 0, code, stderr)
	assert.True(t, ran, "the app didn't run")
}

func TestWithoutConfigNoConfigFlagLookedFor(t *testing.T) {
	var ran bool

	app := kernel.New(kernel.Options{Shared: log.WithDestination(io.Discard)})

	root := kernelFlagsRoot()
	root.AddCommand(app.Command("run", "Runs the app", flagRunner(&ran)))

	code, stderr := execute(t, root, "run")

	require.Equal(t, 0, code, stderr)
	assert.True(t, ran, "the app didn't run")
}

func TestConfigFlagMissing(t *testing.T) {
	var (
		ran bool
		err error
	)

	app := kernel.New(kernel.Options{Config: func(string) fx.Option { return fx.Options() }})

	root := kernelFlagsRoot()
	root.AddCommand(&cobra.Command{
		Use: "run",
		RunE: func(cmd *cobra.Command, _ []string) error {
			err = app.Run(cmd, flagRunner(&ran))

			return err
		},
	})

	code, _ := execute(t, root, "run")

	assert.Equal(t, 1, code)
	require.ErrorIs(t, err, kernel.ErrMissingFlag)
	require.EqualError(t, err, "missing kernel flag: config")
	assert.False(t, ran, "the app ran")
}

func TestSharedAndOwnOptions(t *testing.T) {
	type shared string

	var got shared

	root, _ := program(
		kernel.Options{Shared: fx.Supply(shared("from the program"))},
		kernelrun.ProvideRunner("app", func(s shared) kernelrun.Func {
			return func(context.Context) error {
				got = s

				return nil
			}
		}),
	)

	code, _ := execute(t, root, "run")

	require.Equal(t, 0, code)
	assert.Equal(t, shared("from the program"), got)
}

func TestRootWithoutTheKernelsFlags(t *testing.T) {
	var (
		ran bool
		err error
	)

	app := kernel.New(kernel.Options{})

	root := cli.NewRootCommand("myapp", "A test program")
	root.AddCommand(&cobra.Command{
		Use: "run",
		RunE: func(cmd *cobra.Command, _ []string) error {
			err = app.Run(cmd, flagRunner(&ran))

			return err
		},
	})

	code, _ := execute(t, root, "run")

	assert.Equal(t, 1, code)
	require.ErrorIs(t, err, kernel.ErrMissingFlag)
	require.EqualError(t, err, "missing kernel flag: debug")
	assert.False(t, ran, "the app ran")
}

func TestCommandTakesNoArguments(t *testing.T) {
	var ran bool

	root, _ := program(kernel.Options{}, flagRunner(&ran))

	code, stderr := execute(t, root, "run", "extra")

	assert.Equal(t, 1, code)
	assert.Contains(t, stderr, `unknown command "extra"`)
	assert.False(t, ran, "the app ran")
}

func TestCommandFromReturnsTheCommandItWasGiven(t *testing.T) {
	cmd := &cobra.Command{Use: "run"}

	assert.Same(t, cmd, kernel.New(kernel.Options{}).CommandFrom(cmd))
}

func TestCommandFromRunsTheApp(t *testing.T) {
	type shared string

	var got shared

	root, out := describedProgram(
		kernel.Options{Shared: fx.Supply(shared("from the program"))},
		&cobra.Command{Use: "run"},
		kernelrun.ProvideRunner("app", func(s shared, logger *slog.Logger) kernelrun.Func {
			return func(ctx context.Context) error {
				got = s

				logger.InfoContext(ctx, "info record")
				logger.WarnContext(ctx, "warn record")

				return nil
			}
		}),
	)

	code, _ := execute(t, root, "run", "-q")

	require.Equal(t, 0, code)
	assert.Equal(t, shared("from the program"), got)
	assert.Equal(t, []string{"warn record"}, out.messages(t, ""))
}

func TestCommandFromKeepsTheDescription(t *testing.T) {
	var ran bool

	root, _ := describedProgram(kernel.Options{}, &cobra.Command{
		Use:     "run",
		Aliases: []string{"start"},
		Short:   "Runs the app",
		Long:    "Runs the app until a signal stops it.",
		Example: "  myapp run --debug",
	}, flagRunner(&ran))

	var help bytes.Buffer

	root.SetOut(&help)
	root.SetArgs([]string{"help", "run"})

	require.Equal(t, 0, cli.Execute(t.Context(), root))
	assert.Contains(t, help.String(), "Runs the app until a signal stops it.")
	assert.Contains(t, help.String(), "myapp run --debug")
	assert.Contains(t, help.String(), "run, start")
	assert.False(t, ran, "printing the help ran the app")

	code, stderr := execute(t, root, "start")

	require.Equal(t, 0, code, stderr)
	assert.True(t, ran, "the app didn't run")
}

func TestCommandFromKeepsAFlagAddedBeforehand(t *testing.T) {
	var ran, dryRun bool

	cmd := &cobra.Command{Use: "run"}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "change nothing")

	root, _ := describedProgram(kernel.Options{}, cmd, flagRunner(&ran))

	code, stderr := execute(t, root, "run", "--dry-run")

	require.Equal(t, 0, code, stderr)
	assert.True(t, dryRun, "the flag wasn't parsed")
	assert.True(t, ran, "the app didn't run")
}

func TestCommandFromOnARootWithASubcommand(t *testing.T) {
	var rootRan, subRan bool

	app, _ := loggedApp(kernel.Options{})

	root := app.RootCommand("myapp", "A test program")
	root.AddCommand(app.Command("sub", "Runs another app", flagRunner(&subRan)))
	app.CommandFrom(root, flagRunner(&rootRan))

	code, stderr := execute(t, root)

	require.Equal(t, 0, code, stderr)
	assert.True(t, rootRan, "the root's app didn't run")
	assert.False(t, subRan, "the subcommand's app ran without being named")

	rootRan = false

	code, stderr = execute(t, root, "sub")

	require.Equal(t, 0, code, stderr)
	assert.False(t, rootRan, "the root's app ran for its subcommand")
	assert.True(t, subRan, "the subcommand's app didn't run")
}

func TestCommandFromWithoutAnArgumentRule(t *testing.T) {
	var ran bool

	root, _ := describedProgram(kernel.Options{}, &cobra.Command{Use: "run"}, flagRunner(&ran))

	code, stderr := execute(t, root, "run", "extra")

	assert.Equal(t, 1, code)
	assert.Contains(t, stderr, `unknown command "extra"`)
	assert.False(t, ran, "the app ran")
}

func TestCommandFromWithAnArgumentRule(t *testing.T) {
	var ran bool

	root, _ := describedProgram(
		kernel.Options{},
		&cobra.Command{Use: "run <file>", Args: cobra.ExactArgs(1)},
		flagRunner(&ran),
	)

	code, stderr := execute(t, root, "run", "one")

	require.Equal(t, 0, code, stderr)
	assert.True(t, ran, "the app didn't run")

	ran = false

	code, stderr = execute(t, root, "run", "one", "two")

	assert.Equal(t, 1, code)
	assert.Contains(t, stderr, "accepts 1 arg(s), received 2")
	assert.False(t, ran, "the app ran")
}

func TestCommandFromPanicsOnACommandThatRunsSomething(t *testing.T) {
	tests := []struct {
		name string
		cmd  *cobra.Command
	}{
		{name: "Run", cmd: &cobra.Command{Use: "serve <addr>", Run: func(*cobra.Command, []string) {}}},
		{
			name: "RunE",
			cmd:  &cobra.Command{Use: "serve <addr>", RunE: func(*cobra.Command, []string) error { return nil }},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				err, ok := recover().(error)
				require.True(t, ok, "CommandFrom panicked with an error")
				require.ErrorIs(t, err, kernel.ErrRunSet)
				assert.EqualError(t, err, "kernel: CommandFrom: command already has a Run or RunE: serve")
			}()

			kernel.New(kernel.Options{}).CommandFrom(tt.cmd)
		})
	}
}

func TestCrashPrintsNothing(t *testing.T) {
	root, out := program(kernel.Options{}, kernelrun.WithRunner("app", func(context.Context) error {
		return errors.New("crashed")
	}))

	code, stderr := execute(t, root, "run")

	assert.Equal(t, 1, code)
	assert.Empty(t, stderr)
	assert.Contains(t, out.messages(t, "ERROR"), "runner crashed")
}

func TestExitCodeSurvives(t *testing.T) {
	root, _ := program(kernel.Options{}, kernelrun.WithRunner("app", func(context.Context) error {
		return cli.Exit(3, errors.New("partial failure"))
	}))

	code, stderr := execute(t, root, "run")

	assert.Equal(t, 3, code)
	assert.Empty(t, stderr)
}

func TestInterruptedOneShotRunnerExitsWithTheSignalsCode(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())

	root, _ := program(kernel.Options{}, kernelrun.WithOneShot("work", func(ctx context.Context) error {
		cancel(&cli.SignalError{Signal: syscall.SIGTERM})
		<-ctx.Done()

		return ctx.Err()
	}))

	code, stderr := executeContext(ctx, root, "run")

	assert.Equal(t, 143, code, "128 plus SIGTERM's number")
	assert.Empty(t, stderr)
}

func TestStartupFailurePrintsNothing(t *testing.T) {
	root, out := program(kernel.Options{}, failingConstructor())

	code, stderr := execute(t, root, "run")

	assert.Equal(t, 1, code)
	assert.Empty(t, stderr)
	assert.Contains(t, out.String(), "validating config: port required")
	assert.NotEmpty(t, out.messages(t, "ERROR"))
}

func TestRunnerCheckFailureIsLogged(t *testing.T) {
	root, out := program(kernel.Options{})

	code, stderr := execute(t, root, "run")

	assert.Equal(t, 1, code)
	assert.Empty(t, stderr)

	var failure map[string]any

	for _, rec := range out.records(t) {
		if rec["msg"] == "checking runners failed" {
			failure = rec
		}
	}

	require.NotNil(t, failure, "no record of the check failure in %s", out)
	assert.Equal(t, "ERROR", failure["level"])
	assert.Equal(t, "checking runners: no runners", failure["error"])
}

func TestStartTimeoutReachesKernelrun(t *testing.T) {
	root, out := program(kernel.Options{StartTimeout: 50 * time.Millisecond},
		kernelrun.WithRunner("app", returnNil),
		lifecycle(fx.Hook{OnStart: waitDone}),
	)

	begin := time.Now()
	code, _ := execute(t, root, "run")

	assert.Equal(t, 1, code)
	assert.Less(t, time.Since(begin), 5*time.Second, "the start timeout didn't apply")
	assert.Contains(t, out.String(), "context deadline exceeded")
}

func TestStopTimeoutReachesKernelrun(t *testing.T) {
	root, out := program(kernel.Options{StopTimeout: 50 * time.Millisecond},
		kernelrun.WithRunner("app", returnNil),
		lifecycle(fx.Hook{OnStop: waitDone}),
	)

	begin := time.Now()
	code, _ := execute(t, root, "run")

	assert.Equal(t, 1, code)
	assert.Less(t, time.Since(begin), 5*time.Second, "the stop timeout didn't apply")
	assert.Contains(t, out.messages(t, "ERROR"), "stopping the app failed")
}

func TestUnknownFlagPrinted(t *testing.T) {
	var ran bool

	root, _ := program(kernel.Options{}, flagRunner(&ran))

	code, stderr := execute(t, root, "run", "--verbose")

	assert.Equal(t, 1, code)
	assert.Contains(t, stderr, "unknown flag: --verbose")
	assert.False(t, ran, "the app ran")
}

// failingConstructor is a runner whose constructor's dependency fails to build.
func failingConstructor() fx.Option {
	type config struct{}

	return fx.Options(
		fx.Provide(func() (config, error) { return config{}, errors.New("validating config: port required") }),
		kernelrun.ProvideRunner("app", func(config) kernelrun.Func { return returnNil }),
	)
}

func returnNil(context.Context) error {
	return nil
}

func waitDone(ctx context.Context) error {
	<-ctx.Done()

	return ctx.Err()
}

func lifecycle(hook fx.Hook) fx.Option {
	return fx.Invoke(func(lc fx.Lifecycle) {
		lc.Append(hook)
	})
}
