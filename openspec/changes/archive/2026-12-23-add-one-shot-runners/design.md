# Design

## Context

See proposal.md for why. `kernelrun.runAll` runs every runner on `runCtx`, a child of the caller's context made with `context.WithCancelCause`. When a runner returns, `classify` judges it before `runAll` cancels `runCtx` with its own cause, "runner X returned", so the first runner to return is judged on a context only the caller could have ended. A return is clean when it's nil, or when `runCtx` is done and the error matches `runCtx.Err()` (`endedBy`). `cli.SignalError` matches `context.Canceled`, so an error carrying a signal's cause matches too.

`Run` checks the runners before the start, so it knows them when a start fails. A start the caller's context ends returns nil.

`cli.Execute` returns 0 for no error, an exit error's code (1 outside 1 to 255) when the chain holds one, and 1 otherwise.

Constraint: a module tests against its siblings' released versions (`GOWORK=off`), so kernel can't test behaviour that needs the new kernelrun or cli until they're released.

## Goals / Non-Goals

**Goals:**

- A command whose one-shot work a signal interrupts fails, logs the interruption, and exits 130 for SIGINT and 143 for SIGTERM.
- A plain runner, and so every service, behaves exactly as today.

**Non-Goals:**

- Switching `pkg new`'s cli-tool scaffold to a one-shot runner: a follow-up (Saif's call).
- Changing how startup failures are logged. fx's event logger logs one twice (rebuild-release-tool-on-modules, design.md's Open follow-ups); that's separate.
- Raising kernel's requirements on kernelrun or cli.

## Decisions

### 1. One-shot is a property of the runner

`Runner` gains `OneShot bool`. `WithOneShot(name, f)` and `ProvideOneShot(name, constructor, anns...)` register like `WithRunner` and `ProvideRunner`, setting it; `ProvideOneShot` shares `ProvideRunner`'s private-module wiring, so its annotations behave the same. `RunnerGroup` collects both kinds, and the runner check treats them alike.

Alternatives: a switch in `kernelrun.Options` for every runner in the app, rejected (Saif) since a program's serve and one-shot commands share `kernel.Options`; and leaving each runner to hide its context's error from `endedBy`, rejected since every one-shot runner would need the same trick and get it subtly wrong.

### 2. Who stopped the runner decides

`runAll` cancels `runCtx` with a cause of an unexported error type, modelled on `cli.SignalError`: its message stays today's "runner X returned: context canceled" and it matches `context.Canceled`, so a runner returning `context.Cause(ctx)` after a sibling's return stays clean, as it is today, and the lifecycle log reads the same. A one-shot runner returning anything but nil was interrupted when `runCtx` is done and `context.Cause(runCtx)` isn't of that type: the caller's context ended it first, by a signal, a cancel or a deadline, since `context.Cause` on a child reports the parent's cause. Otherwise the ordinary rules apply, so a one-shot runner a sibling stopped is clean on its context's error, and one returning an error while `runCtx` is live crashes as any runner would.

The interrupted crash's error matches `ErrInterrupted`, the context's cause and the runner's own error with `errors.Is`, and is wrapped with the runner's name like any crash: `running publish: interrupted (interrupt signal received): publishing interrupted: ...`. It's logged as a crash, at Error with the runner's name and that interrupted error, not the runner's raw one, so the cause shows in the log. A panic or `runtime.Goexit` in an interrupted one-shot runner stays a plain crash (`ErrPanicked`, `ErrExited`), since it isn't a return: a bug shouldn't read as an interruption or take the signal's exit code.

Checking `runCtx`'s cause rather than the caller's `ctx.Err()` keeps a signal that lands after a sibling's return, while the rest wind down, from turning a sibling-stopped runner into an interrupted one.

### 3. An interrupted start fails when one-shot work was waiting

When `start` fails because the caller's context ended and any checked runner is one-shot, `Run` returns `ErrInterrupted` wrapping `context.Cause(ctx)`, not nil, prefixed as other start failures are: `starting the app: interrupted (interrupt signal received)`, reading like the runner form. kernelrun still doesn't log startup failures (its spec); kernel's event logger reports the failed start.

### 4. cli maps a signal's cause to 128 plus its number

After the exit error check, `Execute` looks for a `*SignalError` with `errors.AsType`. When its `Signal` is a `syscall.Signal`, it returns 128 plus that number, else 1. `SignalContext` only ever builds SIGINT and SIGTERM, which are `syscall.Signal` values on every platform Go supports, Windows included, so the else is only for a `SignalError` a caller builds by hand. An exit error still wins: a runner that chose its code keeps it.

Before this, only an error that wraps the signal's cause reaches `Execute`, and kernelrun counts those runners clean, so a service that exits cleanly on SIGTERM still exits 0. A plain cobra command that returns an error wrapping `context.Cause` now exits 130 instead of 1, which is the shell's convention and the point; hence a minor bump.

### 5. kernel's README defers to cli

kernel's README says "any other failure exits 1". It becomes: the error is still returned, so `cli.Execute` exits with the code it picks, an exit error's own or, for a failure a signal caused, 128 plus the signal's number, and 1 otherwise. Nothing in kernel's code or requirements changes, so kernel takes a patch bump and lands with the rest; its tests can't see the new versions yet anyway (Context).

### 6. Splitting the two long requirements

The two long requirements this change has to modify sat within 10 characters of the 500-character limit `openspec validate --strict` enforces. Saif chose OpenSpec's split in this change: kernelrun's outcome requirement keeps its header and scenarios with the classification alone, and "A crash's error names the runner, and the result joins every crash" takes the result's shape; cli's exit-code requirement keeps its header and scenarios with the mapping alone, and "Execute runs the command tree under the caller's context" takes the context rule. Three of the exit-code requirement's scenarios ("Context reaches commands", "Reused command tree", "Given a subcommand") test the context rule, but stay where they are: `openspec validate` refuses a MODIFIED block that drops a scenario, since archive can't remove one. Moving them is a direct spec edit after archive, if wanted. No behaviour moved besides the one-shot and signal additions.

## Risks / Trade-offs

- [A runner registered one-shot by mistake turns a clean SIGTERM into a crash] → One-shot is opt-in per registration, and the README says it's for work that only succeeds by finishing; servers keep `ProvideRunner`.
- [A program relying on exit 1 after a signal now sees 130 or 143] → Only an error wrapping the signal's cause changes code, which is what a shell reports for a signalled process anyway; cli's README and minor bump say so.
- [kernel's README describes behaviour its own requirements don't pin] → It defers to cli rather than restating codes, so it stays true whichever cli a consumer builds.

## Migration Plan

- One pull request: kernelrun 0.7.0, cli 0.6.0 and kernel 0.6.1, released together on merge.
- rebuild-release-tool-on-modules' task 6.1 then requires them and switches `publish`, `check` and `vulncheck` to `ProvideOneShot`.

Follow-ups: switch `pkg new`'s cli-tool scaffold to `ProvideOneShot`, with `cmd/pkg/internal/docs/layout.md`'s one-shot recommendation, so `pkg docs layout` agrees (cmd/pkg templates, a cmd/pkg patch bump, `make check-scaffold`).

At archive, roll the rationale into `docs/kernel.md`'s "Clean or crash" section: who stopped the runner decides, why one-shot is per runner and not per app, and why the crash carries the cause for cli. kernelrun's README keeps the how-to.

## What happened

Implemented as designed, in one pull request with kernelrun 0.7.0, cli 0.6.0 and kernel 0.6.1.

Deviations:

- kernelrun's private `call` helper is gone: the `recover` moved into the runner goroutine's deferred function, beside the Goexit check, so `runAll` knows whether a runner returned. Only a return can be interrupted (Decision 2), and a panic or Goexit stays a plain crash. The existing panic and Goexit tests pass unchanged.
- cli gained a test for a `SignalError` whose signal has no number exiting 1, which the spec requires and tasks.md didn't list.

Review fixes: the proposal review took two rounds; ten of its eleven findings were fixed and one pushed back, since `openspec validate` refuses a MODIFIED block that drops scenarios (Decision 6). The implementation review, `openspec-verify-change` and `/code-review high`, found nothing.

Open follow-ups:

- Switch `pkg new`'s cli-tool scaffold and `cmd/pkg/internal/docs/layout.md`'s one-shot recommendation to `ProvideOneShot`.
- Move cli's "Context reaches commands", "Reused command tree" and "Given a subcommand" scenarios under "Execute runs the command tree under the caller's context", by a direct spec edit, if wanted.
- rebuild-release-tool-on-modules' task 6.1 requires these releases and switches the release tool's one-shot commands to `ProvideOneShot`.
