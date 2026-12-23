# Tasks

One pull request (design, Migration Plan): kernelrun, cli and kernel, released together. No module this change touches
gains or changes a mocked interface, so it owes no `go generate` task. No README overview paragraph changes, so
`cmd/pkg`'s baked index stays as it is (checked in 5.2).

## 1. kernelrun: one-shot runners

- [x] 1.1 Add `Runner.OneShot`, `WithOneShot`, `ProvideOneShot` (sharing `ProvideRunner`'s wiring and annotations) and
  `ErrInterrupted` (design Decision 1). Done when a test registers a one-shot runner each way and sees it run with
  `OneShot` set, and `ProvideOneShot` with `fx.ParamTags` takes a tagged dependency as `ProvideRunner`'s test does.
- [x] 1.2 Classify an interrupted one-shot runner (design Decision 2): `runAll` cancels `runCtx` with a cause of an
  unexported error type whose message stays "runner X returned: context canceled" and which matches
  `context.Canceled`, and a one-shot runner returning anything but nil on a `runCtx` the caller ended crashes with an
  error matching `ErrInterrupted`, the context's cause and its own error, named like any crash and logged with that
  interrupted error; a panic or Goexit stays a plain crash. Add a test per scenario of the spec's "A one-shot runner
  fails when the caller interrupts it" (interrupted by the caller, with the log record naming the cause; the caller's
  deadline; its own error; finished anyway; stopped by another runner; stopped by another runner, returning the cause,
  for a one-shot and a plain runner; a panic during an interruption; a plain runner unchanged), each under `-race`.
  Done when those tests pass and the existing outcome tests, `TestLogsTheLifecycle` included, pass unchanged.
- [x] 1.3 Fail an interrupted start when a one-shot runner is registered, with the `starting the app: interrupted
  (<cause>)` message (design Decision 3), and update `Run`'s godoc, which calls a start ended by ctx a clean exit.
  Done when a test for the spec's "Cancelled during start with a one-shot runner" passes, and "Cancelled during start"
  and "The caller's deadline during start" still return nil for plain runners.
- [x] 1.4 Add a test for the spec's "Two crashes" (the split-out "A crash's error names the runner, and the result
  joins every crash"). Done when it passes.
- [x] 1.5 Update kernelrun's README and godoc: Exported Members rows for `WithOneShot`, `ProvideOneShot`,
  `Runner.OneShot` and `ErrInterrupted`; the `Func` row and `Func`'s godoc saying a one-shot runner the caller stops
  crashes; the `RunnerGroup` row and godoc naming the one-shot registrations too; the Usage section's "Clean or crash"
  and "Startup failures" bullets gaining the one-shot exceptions; and its one-shot command example, which registers
  with `ProvideRunner`, rewritten to use `ProvideOneShot` and say when work is one-shot. Done when
  `make -C kernelrun lint` passes its README check and no sentence in the README or godoc still calls an interrupted
  one-shot runner or start clean.
- [x] 1.6 Bump `kernelrun/VERSION` to 0.7.0 (minor: new exports).

## 2. cli: exit codes for a signal

- [x] 2.1 Have `Execute` return 128 plus the signal's number for an error chain holding a `*SignalError` whose `Signal`
  is a `syscall.Signal` and no exit error, and 1 otherwise (design Decision 4), and update `Execute`'s godoc. Add tests
  for the spec's "Interrupted by SIGINT" (130), "Stopped by SIGTERM" (143) and "An exit code wins over a signal" (3),
  and for the split-out "Cancellation reaches commands". Done when those and the existing `Execute` tests pass.
- [x] 2.2 Update cli's README: the Exit codes section gains the signal rule, the Signals section says a command whose
  failure a signal caused exits 128 plus the signal's number while a clean shutdown still exits 0, and the line saying a
  failing command exits 1 points at the exit codes. Done when `make -C cli lint` passes its README check.
- [x] 2.3 Bump `cli/VERSION` to 0.6.0 (minor: `Execute`'s exit code changes for errors a signal caused).

## 3. kernel: README

- [x] 3.1 Reword kernel's README sentence on exit codes to defer to `cli.Execute` (design Decision 5). Done when
  `make -C kernel lint` passes its README check.
- [x] 3.2 Bump `kernel/VERSION` to 0.6.1 (patch: README only).

## 4. docs

- [x] 4.1 Amend `docs/kernel.md`: the "Clean or crash" section gains the one-shot exception for a runner and for a
  start, with the reasons design Decisions 1 to 3 give, and the exit-code line names the signal codes cli now
  returns. Done when no sentence there still calls an interrupted one-shot runner or start clean.

## 5. Verification

- [x] 5.1 Run the constitution's chain on each of kernelrun, cli and kernel: `make -C <module> fix`, `lint` (rerun
  without fixes if files changed), `test` (the full suite under `-race`) and `vulncheck`. Done when each passes;
  failures are fixed and the chain rerun from `fix`.
- [x] 5.2 Run `make check-generated`, so `cmd/pkg`'s baked index is confirmed unchanged. Done when it passes.
- [x] 5.3 Run `make sweep` from the repository root, which runs every module's short tests against these sources. If
  it fails, fix it and repeat 5.1 and 5.3 until both pass.

## Workflow follow-up

- Before opening the pull request, archive the change on the branch, recording in design.md what actually happened
  and rolling its rationale into `docs/kernel.md`.
- After merge and release: rebuild-release-tool-on-modules' task 6.1 requires kernelrun 0.7.0 and cli 0.6.0 and
  switches its one-shot commands to `ProvideOneShot`.
- Follow-up change: switch `pkg new`'s cli-tool scaffold and `pkg docs layout`'s one-shot recommendation to
  `ProvideOneShot`.
