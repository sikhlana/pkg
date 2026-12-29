# The kernel

[kernelrun/README.md](../kernelrun/README.md) and [kernel/README.md](../kernel/README.md) say how to register runners, run an app and build a program's commands. This page says why they're shaped that way. The full discussion, including the alternatives rejected, is in the archived [add-kernel](../openspec/changes/archive/2026-10-17-add-kernel/design.md) change.

## Two modules, so loop modules stay small

```
kernelrun   fx, dig             runners, the lifecycle, kernelrun/runerr
   ▲   ▲
   │   └──── loop modules register through kernelrun.ProvideRunner
   │
kernel      cobra, cli, log, log/tint, kernelrun
   ▲
  app
```

Every server and receiver registers a runner, so whatever holds the runner contract is imported by all of them. If the contract sat in the same module as everything else the kernel does, that import would pull cobra, viper and log into every loop module. So the contract and the lifecycle live in `kernelrun`, which needs only fx. The wiring of flags and logging lives in `kernel`, which only apps import, and which changes whenever `cli` or `log` do.

The run's outcome, `kernelrun/runerr`, is a package inside `kernelrun` rather than a module of its own. Its readers are OnStop hooks, which already depend on fx, and the lifecycle that writes it lives beside it.

## Config loading is the program's, given the path

`kernel` owns `--config` but not the loader. `Options.Config` is a function the kernel calls with `--config`'s path, empty when the operator passed none, and the fx option it returns joins every command's app after the logger's wiring and ahead of `Options.Shared`, so the loader reports through the app's logger and the shared modules can take the config. A program that leaves it nil loads no config: its root doesn't take `--config`, and nothing of config loading is built into it.

Calling `configloader` from the kernel would have built viper's tree into every app, config or not. Making the kernel generic over the config type would have tied every program, even one without config, to `configloader`'s options through the kernel's signature. A function of the path keeps the import in the program, at the cost that a closure ignoring the path silently ignores `--config`. The full discussion, including the three-step release that moved the flag out of `cli`, is in the archived [move-config-flag-to-kernel](../openspec/changes/archive/2026-10-17-move-config-flag-to-kernel/design.md) change.

## A command is described with cobra's own struct

`CommandFrom` takes a `*cobra.Command`, sets its `RunE` to run the app, and returns the same command. A `Spec` struct of the kernel's own was rejected: it would copy over thirty fields, each needing its documentation and a line that copies it, and fall behind cobra whenever a release adds one. A shorter `Spec` would only move the point where a program goes back to writing `RunE` by hand. `Command` is the short form, for a use line and a short description.

A `Spec` could have left out `Run` and `RunE`, so setting them wouldn't compile. `CommandFrom` panics instead when either is set. The likely case is a hand-written command converted with its `RunE` still in place: replacing it would lose its work, and keeping it would lose the app, both without a word. Only a code change can fix it, so the program fails as it builds its commands, as `New` does for an invalid default format.

The app's options are fixed when the command is made, before its flags are parsed. That leaves one reason to write a `RunE`: the options depend on the command's arguments or flags. It then calls `App.Run`, never `kernelrun.Run`, since a command that runs its app any other way gets none of the kernel's logging flags, logger, config loading or failure reporting. The root comes from `App.RootCommand` for the same reason: `Run` reads the kernel's flags from it, and fails with `ErrMissingFlag` on a root from `cli.NewRootCommand` alone rather than fall back to defaults that would hide the mistake.

The full discussion is in the archived [add-command-from](../openspec/changes/archive/2026-12-25-add-command-from/design.md) change.

## One way to end an app: a runner returns

`Run` starts every runner once the OnStart hooks have finished. The first runner to return, whatever it returns, cancels the others, and `Run` waits for all of them before stopping the app. errgroup stops only on an error, so a server that exited cleanly but unexpectedly would have left the rest running. A runner that ignores cancellation is left to the caller's second signal.

`fx.Shutdowner` is banned instead of supported. fx delivers its requests only to `app.Done` and `app.Wait`, and calling either subscribes fx to SIGINT and SIGTERM, which would take the second Ctrl-C away from `cli`. A runner returning already ends the app, with an error when there is one.

## Clean or crash

An ordinary runner's ending is clean only when it reports the context's own ending: nil, or the runner's context error once that context is done, whether the first return cancelled it, the caller cancelled it, or the caller's deadline passed. The caller chose the deadline, so reaching it is a planned stop. The same error returned while the context is live is a crash, which treating every `context.Canceled` as clean would hide.

A one-shot runner is the exception, since its work only succeeds by finishing: a `publish` that a signal cuts short hasn't published, and exiting 0 would say it had. Who stopped it decides. When the caller's context ended first, by a signal, a cancel or a deadline, anything but nil is a crash matching `ErrInterrupted`. When another runner's return stopped it, the ordinary rule applies, so one returning its context's error after a sibling finished stays clean. `Run` tells the two apart by the cause it cancels the runners' context with: a sibling's return sets a cause of an unexported type, and any other cause came from the caller, since a child context reports its parent's. Checking that cause, rather than whether the caller's context is done, keeps a signal that lands while the rest wind down from turning a sibling-stopped runner into an interrupted one. A panic or a `runtime.Goexit` in an interrupted one-shot runner stays a plain crash: it's a bug, not an interruption, and shouldn't take the signal's exit code.

One-shot is a property of each runner, registered with `WithOneShot` or `ProvideOneShot`, not a switch on `Run`: a program's serve and one-shot commands share `kernel.Options`, and a server must still end cleanly on SIGTERM. Leaving each one-shot runner to hide its context's error from the clean rule was rejected too, since every one would need the same trick and could get it subtly wrong. The interrupted crash wraps the context's cause beside the runner's own error, so a `*cli.SignalError` reaches `cli.Execute`, which exits 128 plus the signal's number, as a shell reports a process a signal ended.

The same rule judges a failed start: a start cut short by the caller's context ending is clean, unless the app registers a one-shot runner, whose work then never ran, so the start fails with `ErrInterrupted` and the context's cause. Any other start failure is reported, even if the context has ended since.

Every crash still stops the app through its OnStop hooks. A panic is recovered into a crash, and so is a runner that exits through `runtime.Goexit`. The process fails, but only after it has shut down cleanly.

## What OnStop hooks see

The OnStop hooks run on a context that keeps the caller's values without its cancellation, so a signal doesn't cut their cleanup short, bounded by the stop timeout. It carries the run's outcome for `runerr.From`: nil after a clean run, the crash errors after a crash.

A start that ends early is stopped the same way, with the outcome `runerr.ErrNotStarted`, so a hook taking its clean path only on nil never mistakes a failed start for a clean run.

fx alone doesn't do that. It rolls a failed start back on the context the OnStart hooks ran on, and it runs no OnStop hook once that context has ended. A signal or the start timeout ends exactly that context, so nothing that had started was stopped: no telemetry flushed, no pool closed. Calling `app.Stop` afterwards doesn't help, since the abandoned rollback has already marked the app stopped. So `Run` gives the two kinds of hook a context each. OnStart hooks get one that ends with the caller's or at the start timeout; fx itself, and the OnStop hooks it rolls back with, get one that goes on for the stop timeout after that. An OnStart hook that ignores its context uses up the same stop timeout, so a start that ends early is over within it.

fx passes hooks the context the app was started with, so the only way to swap it is to wrap each hook, which `Run` does by decorating `fx.Lifecycle`. The price is in fx's log lines: a hook's caller is always `kernelrun`, and so is its callee for a hook given as an `fx.Hook` struct, while `fx.StartStopHook` and its siblings record the function's own name first. The error a hook fails with is unchanged. Leaving the start to fx would keep the names, but a start ended by a signal or its timeout would then stop nothing.

## The lifecycle rule for loop modules

A loop module prepares in OnStart (binding its listener, opening its subscription), serves in its runner until the runner's context ends, and releases in OnStop what OnStart acquired. A setup failure is then a startup failure, reported before any runner starts, and a finished `Start` means everything is ready. It also makes a cancelled start simple to undo: nothing is serving yet, and what OnStart acquired is released by the OnStop hooks.

## Named instances register through ProvideRunner too

`ProvideRunner` annotates its constructor with its own result tag, and fx can't annotate a constructor twice. A module with named instances (one runner per named server) needs the instance's tag on the constructor's parameters, built from a name that's only known at wiring time, so a struct tag can't spell it. Before kernelrun 0.3.0 that meant a private adapter type resolving the tag first, which every such module would have copied. `ProvideRunner` now takes `anns ...fx.Annotation` and applies them after its own, for the constructor's inputs and hooks; one that repeats its result tag fails startup with fx's error.

Forwarding is only for helpers like this one, whose callers may need tags built at wiring time. It was briefly added to every helper that annotates a constructor, `log.ProvideMiddleware` and the `AsX` annotators included, and reverted: a constructor with fixed dependencies already takes tagged ones through an `fx.In` struct with static tags, so the variadic would only add surface. Bypassing `ProvideRunner` by providing a `Runner` into `RunnerGroup` directly was rejected too: it works without changing kernelrun, but each named-instance module would re-implement the helper. The full discussion is in the archived [forward-fx-annotations](../openspec/changes/archive/2026-10-20-forward-fx-annotations/design.md) change.

The tag that pairs a built `Func` with its name is `kernelrun:runner::built`: a segment naming an action done to the value is set off by a double colon, so no tag built from an instance name, which can't contain `:`, can equal it.

## Every failure reported once, in the log's format

A JSON service shouldn't end its log stream with a plain-text line, and a failure shouldn't be reported twice. Each phase therefore has one reporter:

| Phase | Reported by |
|---|---|
| flags, and a root without the kernel's flags | cobra, since no logger exists yet |
| building and starting the app | fx's event logger, with the full error chain, at Error |
| `kernelrun`'s checks on the runners | `kernel`, at Error |
| running and stopping | `kernelrun`, at Error, per runner |

Once the app has been built, `kernel` silences cobra's own printing of the error but still returns it, so the exit code a runner chose (`cli.Exit(3, err)`) reaches `cli.Execute`, and so does the signal behind an interrupted one-shot runner, which `cli.Execute` turns into 130 for SIGINT and 143 for SIGTERM. Because the event logger logs the full chain, the returned startup error is always just its root cause, without the dependency-injection layers around it.

## slog's default while an app runs

Third-party code logs through slog's default logger or the standard `log` package, so `kernel` makes the app's logger slog's default while the app runs. Three details make that work:

- **It's set from a module listed first.** fx runs every module's invokes before the root's own, so a root-level invoke would have let other modules' invokes log in the old format.
- **The `log` package writes at Warn.** It has no levels, and what libraries write through it is mostly error reports, so they survive `--quiet`.
- **Everything is restored outside the graph, when the command returns.** That covers slog's default, the `log` package's output and flags, and its level. An OnStop hook wouldn't run if construction failed, and tests that run several apps would leak into each other.
