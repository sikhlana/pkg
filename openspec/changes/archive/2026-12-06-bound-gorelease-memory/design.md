## Context

See proposal.md for why. `tools/release/gorelease.Runner.Run` starts the gorelease binary with `exec.CommandContext` under a `context.WithTimeout` (`DefaultTimeout`, 10 minutes), with `WaitDelay` so gorelease's own go commands can't hold the pipes after it's killed. Nothing bounds gorelease's memory.

On origin/main an error from `Run` doesn't reach the pull request's summary: `apiMinimum` returns it, `check.Run` (`check/check.go:82-84`) returns an empty `Report` with every module's error joined, and the command (`check.go:69-71`) returns before writing the summary or annotations. The author sees only a joined error in the job log, and the passing modules get no rows.

The runaway is reproduced in `.scratch/2026-12-06-gorelease-generic-methods/` (finding 01): `x/exp/apidiff`'s correspondence check walks a generic type's method set, and a generic method returning that type instantiated with its own type parameter yields a fresh instantiation at every level, which the comparison cache never matches. gorelease's resident memory grows by roughly 6 GB a second; an ordinary comparison peaks near 330 MB.

## Goals / Non-Goals

**Goals:**
- A runaway comparison is stopped within a fraction of a second past the cap, on the CI runner and on a developer's Mac.
- It fails its module as a problem in the summary and annotations, naming the bound, the known cause and the remedy, beside the other modules' rows.
- Ordinary comparisons are untouched.

**Non-Goals:**
- Fixing apidiff. The upstream issue is a follow-up, recorded at archive.
- Letting a module that needs the shape pass. A module whose code (or highest release) has a cycle of generic methods can't pass the check until apidiff is fixed; the remedy is to avoid the shape, as httppagination 0.2.0 did by dropping its paginators' `Map` methods. No per-module skip: that would weaken the version floor for the module.
- Bounding gorelease's child go commands, which stay small; the type data grows in gorelease's own process.
- Changing the 10-minute timeout.

## Decisions

### 1. Poll gorelease's resident memory and cancel past the cap

`Run` moves from `cmd.Run` to `cmd.Start` and `cmd.Wait`, to get gorelease's process ID. Between the two, a goroutine reads gorelease's resident set size every 100 ms until it exits. Past the cap, the goroutine cancels the run's context with a cause wrapping `ErrMemoryLimit` (`context.WithCancelCause`), which kills gorelease as the timeout does. `Run` then tells the three ends apart with `context.Cause`: the memory cause, the timeout's deadline, or a parent cancellation such as Ctrl-C, which is reported as the parent's error and never as a memory breach.

At the measured growth rate, 100 ms means an overshoot of about 0.6 GB before the kill: a 2 GiB cap peaks near 2.6 GB per process. `check` runs up to `--jobs` (GOMAXPROCS) comparisons at once, so several runaway modules in one pull request could reach jobs times that; several such modules at once is unlikely enough to note rather than guard.

Alternatives:
- `GOMEMLIMIT` in gorelease's environment. Rejected: it's a soft limit. When live memory passes it, as in unbounded recursion, the runtime keeps growing and only spends more time collecting, so it slows the runaway without stopping it.
- `RLIMIT_AS` or `RLIMIT_DATA` on the child. Rejected: os/exec can't set a limit for the child alone, Go reserves large address ranges, so a cap on address space misfires, and macOS enforces neither reliably.
- Timeout only, shortened. Rejected: on #76 the comparison exhausted the runner's memory within seconds, so no reasonable timeout fires in time; a short one would also cut off slow base downloads.

### 2. gopsutil for resident memory

`github.com/shirou/gopsutil/v4/process` reads a process's resident memory on Linux (`/proc/<pid>/statm`) and macOS (the kernel's task info), the two places the check runs. It's a maintained library (monthly releases, about 12k stars, 30 contributors), BSD-3-Clause, with no install scripts. On Linux it builds `tklauser/go-sysconf` and `tklauser/numcpus`, on macOS `ebitengine/purego`; its Windows and Plan 9 modules are listed in go.mod but never built here. It's required by `tools/release` only, which is never released, so no library module carries it.

Alternative: read `/proc/<pid>/status` on Linux and shell out to `ps -o rss=` on macOS. Rejected: two hand-rolled readers, one parsing another program's output, for a problem a maintained library solves, against the constitution's rule for solved problems.

A failure to read the memory (the process already exited, or a platform gopsutil can't read) stops the polling and leaves the run to finish or time out; it never fails the module by itself.

The watchdog lives in its own file, `gorelease/memory.go`, so the package's sentinels (`ErrTimeout`, `ErrMemoryLimit`) move into `gorelease/errors.go`, as the constitution requires once a package has more than one file.

### 3. Cap in MiB, set by a validated flag

`Runner` gains `MemoryLimit`, in bytes, with `DefaultMemoryLimit` (2 GiB) when zero, beside `Timeout` and `DefaultTimeout`. `check` gains `--gorelease-memory-mib`, default 2048, a positive-integer `pflag.Value` built like `jobsValue` in `flags.go`, rejecting 0 and negatives as the flag is parsed with a new `errGoreleaseMemory` sentinel in the command's `errors.go`. Zero would otherwise silently mean the default, and a negative cap would kill every run at its first poll. MiB as an integer avoids parsing size suffixes, for which the module has no library and wants none.

The default sits about six times above an ordinary comparison's peak, so real modules don't trip it, and far enough below a runner's memory that the kill happens while the machine still responds. CI's `release-check` job (`ci.yaml`) keeps the default and needs no change.

### 4. A bound hit is a problem in the report, not an unchecked module

`apiMinimum` turns a `Run` error wrapping `ErrMemoryLimit` or `ErrTimeout` into a `report.Problem` on the module's `go.mod`, failing the module: the message names the bound, and the problem's detail carries gorelease's output so far. The module's row and annotation then appear in the summary beside the other modules, and the command fails through `Report.Failed`, as for any broken rule. Any other `Run` error (gorelease missing, git failing) stays an error, as today: those mean the tool couldn't run, not that the module broke a rule.

- `ErrMemoryLimit` (`gorelease exceeded its memory limit`): the message names the cap, then the cause and remedy: `x/exp/apidiff recurses on a cycle of generic methods, such as a generic method returning its own type instantiated with the method's type parameter; avoid that shape until apidiff is fixed`.
- `ErrTimeout`: the message names the time limit and its two known causes, a stalled download of the base version, or the same apidiff recursion growing slowly.

Alternative: keep both as `Run` errors, which `check` reports as unchecked modules. Rejected: on origin/main that path drops the whole summary, so the author would never see the message this change exists to give.

### 5. Tests

- The watchdog is tested in `gorelease_test` with the test binary itself standing in for gorelease (the re-exec helper pattern). `TestMain` checks an environment variable before `m.Run`, since the child receives gorelease's `-base=...` argument, which the test binary's flag parsing would reject; under it, the process allocates steadily and prints as it goes. One test sets a small `MemoryLimit` and expects `ErrMemoryLimit` within a few seconds, with the message naming the cap; one allocates below the cap and expects a normal result; one cancels the parent context and expects that error, not `ErrMemoryLimit`. A shell script can't allocate on purpose, which is why the existing fake doesn't serve here.
- The check-level behaviour is a subtest of `TestAPIMinimum`, skipped under `-short` with it, using its existing released-base fixture (`released(...)`, as `docs/release.md` describes) and the pinned gorelease: a pull request changing `logger`, which has the recursing shape against its release, and `kernel`, which passes, with the runner's `MemoryLimit` set to 256 MiB so the test stays small on CI and laptops. It expects `kernel`'s passing row and `logger`'s problem naming the cap.

## Risks / Trade-offs

- [A legitimately large module exceeds 2 GiB] → No module here comes close (the largest peaks near 330 MB); `--gorelease-memory-mib` raises it for one run, as the README's check section says.
- [Polling misses a spike faster than 100 ms] → At 6 GB a second the overshoot is about 0.6 GB per process, which a 16 GB runner absorbs; the cap is not a hard guarantee and the design doesn't claim one.
- [gopsutil can't read memory on some platform] → Polling stops and the timeout still bounds the run, as today.
- [A module needing the shape is blocked] → Accepted (Non-Goals); the message names the remedy.

## Migration Plan

`tools/release` isn't released: merging the pull request is the rollout, and the next release check builds the new tool, since the release-tool action's cache key hashes this module's go.mod and non-test Go files. Rolling back is reverting the PR.

At archive, record the upstream apidiff issue as a follow-up, and consider rolling Decision 1's rationale (memory, not time, is what runs away) into `docs/release.md`.

## Review fixes

Round 1 (2026-12-06):

- **Problem messages name the module, not the checkout.** `Run`'s memory and timeout errors name the bound, base and cause but neither the directory nor gorelease's output, which `Result.Output` carries alongside the error. `apiMinimum` builds the message from the module's directory and that error (`logger's API comparison was stopped: ...`), with the output as the detail; no unwrapping.
- **A failed memory read no longer ends the watch (changes Decision 2).** Decision 2 said a failed read stops the polling; one transient failure would then leave only the timeout, which can't stop the runaway in time. The watchdog now skips a failed read and polls again until the run's context ends, which happens once gorelease exits. Failing to find the process at the start still ends the watch without failing the run.
- **Tests added:** a check-level subtest for a timeout becoming a problem while another module is still reported, and a unit test that `--gorelease-memory-mib` reaches `Runner.MemoryLimit`.
- **Empty-lines rule:** `apiMinimum`'s `if err != nil` sits directly under the `Run` call, with the bound branch inside it.
