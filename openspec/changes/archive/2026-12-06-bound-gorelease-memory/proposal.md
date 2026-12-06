## Why

The release check's API comparison (gorelease, built on `golang.org/x/exp/apidiff`) recurses without bound on a cycle of generic methods, such as a generic method returning its own type instantiated with the method's type parameter, a shape Go 1.27 made writable. A local repro passed 6 GB within a second; on PR #76 the Release check never finished its gorelease step, though gorelease already has a 10-minute timeout, and was cancelled half an hour later by a newer push; the comparison had outgrown the runner's memory within seconds, long before the timer could fire. Run locally, the same check took the developer's machine down with it. Memory, not time, is what runs away, and nothing bounds it.

## What Changes

- **Memory cap on each gorelease run:** `tools/release check` watches the resident memory of each gorelease process it starts and kills it past a cap, 2 GiB by default, settable with a `--gorelease-memory-mib` flag. The module then fails the check as a problem naming the cap, and the other modules are still checked.
- **Failures are reported, with cause and remedy:** a gorelease run killed by the memory cap or the existing timeout fails its module as a problem in the check summary and annotations, beside the other modules' rows, naming the bound it hit, the known cause (x/exp/apidiff recursing on a cycle of generic methods) and the remedy (avoid that shape). Today such an error drops the whole summary and leaves only a joined error in the job log.
- **A module needing the shape stays blocked:** until apidiff is fixed upstream, a module with a cycle of generic methods can't pass the check; there's no per-module skip, so the version floor holds for every module. The upstream issue is a follow-up.
- **The timeout stays:** the 10-minute timeout still guards stalled downloads of base versions.
- **New dependency in `tools/release` only:** `github.com/shirou/gopsutil/v4` reads a process's resident memory on Linux, where CI runs, and on macOS, where people run the check locally. tools/release is never released, so no library module requires it.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `release-ci`: adds that the API comparison is bounded in memory and time, and that exceeding a bound fails that module with the bound and likely cause named while the other modules are still checked.

## Impact

- **`tools/release`:** the `gorelease` package's `Runner` gains a memory cap and a new `ErrMemoryLimit` sentinel; `check` gains the validated `--gorelease-memory-mib` flag, and reports a bound hit as a module problem instead of dropping the report. Not a library module: no `VERSION`, never released, so no version bump. CI's `release-check` job needs no change, since the default applies.
- **Library modules:** none touched.
- **New dependencies:** `github.com/shirou/gopsutil/v4` (BSD-3-Clause, maintained: monthly releases, about 12k stars, 30 contributors), in `tools/release/go.mod` only. It brings `github.com/tklauser/go-sysconf` and `github.com/tklauser/numcpus` on Linux and `github.com/ebitengine/purego` on macOS, plus Windows- and Plan 9-only modules listed in go.mod but never built here. No install scripts (Go modules have none).
- **Docs:** `tools/release/README.md`'s check section names the memory cap, its flag and the failure message; `docs/release.md` says why memory is bounded and not only time.
