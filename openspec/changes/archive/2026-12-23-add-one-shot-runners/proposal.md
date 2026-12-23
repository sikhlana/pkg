# Proposal

## Why

A runner that returns its context's error counts as clean once that context is done, so a command whose one-shot work a signal interrupts exits 0 with nothing logged. That's right for a server shutting down on SIGTERM, and wrong for work that only succeeds by finishing: the release tool's `publish`, `check` and `vulncheck` fail when interrupted today and would stop failing once rebuilt on kernel (rebuild-release-tool-on-modules, task 6.1, waits for this).

## What Changes

- kernelrun gains one-shot runners, registered with `WithOneShot` or `ProvideOneShot` beside `WithRunner` and `ProvideRunner`. A one-shot runner is clean when it returns nil, or when another runner's return stopped it. When the caller's context (a signal, a deadline) ends it first, it crashes with a new `ErrInterrupted`, whose error also carries the context's cause, and the crash is logged like any other.
- A start the caller's context ends, which returns nil today, fails with `ErrInterrupted` when the app registers a one-shot runner, since its work never ran.
- cli's `Execute` returns 128 plus the signal's number for an error whose chain holds a `*cli.SignalError` and no exit error: 130 for SIGINT, 143 for SIGTERM, the shell's convention. An exit error still wins, and any other error still exits 1.
- kernel's README says an interrupted one-shot command exits with the signal's code, not 1.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `kernelrun`: one-shot runners fail when the caller interrupts them, during their run or the app's start; ordinary runners keep today's clean ending.
- `cli`: `Execute` turns an error caused by a signal into 128 plus the signal's number.

## Impact

- `kernelrun`: exported API grows (`WithOneShot`, `ProvideOneShot`, `Runner.OneShot`, `ErrInterrupted`); an ordinary runner behaves as before. Minor bump.
- `cli`: no exported API change; `Execute` returns a different code for an error that wraps a signal's cause: one from a one-shot runner the signal interrupted, or from any command that returns `context.Cause(ctx)` wrapped. Minor bump, for the behaviour change.
- `kernel`: README only, its exit-code sentence. Patch bump.
- `docs/kernel.md`: its "Clean or crash" section and its exit-code line gain the one-shot exception and the signal codes.
- Services, carried by `kernel`'s serve commands and their plain runners, are unaffected: SIGTERM still ends them cleanly with exit 0.
- `pkg new`'s cli-tool scaffold still runs its command as a plain runner, and `pkg docs layout` still recommends `ProvideRunner` for a one-shot command; switching both to one-shot runners is a follow-up (Saif's call), not this change.
- The release tool rebuild (rebuild-release-tool-on-modules) consumes this once released.
