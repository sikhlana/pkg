# Proposal

## Why

Three repo rules have no gate behind them. A go.mod or go.sum left untidy goes unnoticed until a consumer's `go mod tidy` or the next contributor's diff shows it. Nothing checks the licences of the dependencies a module pulls in, though a copyleft dependency in a library changes what every consumer can ship. And go.work is edited by hand when a module is added, so its order and contents depend on whoever edited it last; the release check catches a missing or stale entry, but nothing writes the file. Four conventions the code already follows, or should from now on, also aren't written into the constitution.

## What Changes

- **Tidy module files.** `make lint` also runs `go mod tidy -diff`, so CI's lint job fails on a library module or `tools/release` whose go.mod or go.sum isn't tidy, printing the diff. `make fix` runs `go mod tidy` before and after the autofixes, so the fix is one command. Every module is tidy today, so nothing needs fixing to turn this on.
- **A licence gate.** `release check` also classifies the licences of the dependencies each changed library module builds, and of `tools/release`'s, with `github.com/google/licensecheck`. Only an accepted licence passes: MIT, BSD-2-Clause, BSD-3-Clause, 0BSD, ISC, Apache-2.0, Zlib, Unlicense, CC0-1.0 and MPL-2.0 (Saif's choice: an allowlist, so restrictive licences that aren't copyleft, such as the Commons Clause, fail too). Any other licence, or one that can't be recognised, fails the check, reported against the module's go.mod. The repository's own modules are skipped: their single root LICENSE is MIT.
- **A generated go.work.** A new `release gowork` command, run by `make gowork`, writes go.work from the same module discovery the release check's invariant uses: every directory outside `tools/` with a go.mod, sorted, as `./<dir>` entries in one `use` block, with the go directive from `.go-version`. The command owns the whole file. The README's "Adding a module" runs it instead of a hand edit.
- **Four constitution lines** (Saif's choice):
  - the verification chain starts with `make generate` when a mocked interface changed;
  - a `net/http` decorator (taking an `http.Handler` or `http.RoundTripper` and returning one wrapping it) returns a small unexported struct implementing `ServeHTTP` or `RoundTrip` with pointer receivers, never a closure in `http.HandlerFunc` or a func adapter; Echo middleware, whose framework type is a func, is exempt;
  - a module declares and exports the interfaces it consumes, rather than importing an implementation's module for them; a contract module whose purpose is the interface (codec) is the exception (Saif's choice);
  - godoc links the symbols it mentions with `[Name]`, in new and touched code.
- **The written rules follow:** the constitution's Tooling and Code standards, AGENTS.md, the root README, `docs/release.md`, `docs/middleware.md` and `tools/release/README.md`.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `release-ci`: lint also fails on untidy module files; the release check also fails on dependencies whose licence isn't on the accepted list or can't be recognised, and names a module whose dependencies can't be listed; go.work can be regenerated from the module directories, agreeing with the invariant that checks it.

## Impact

- Library modules: none touched. No Go code, go.mod, exported API or VERSION changes, so nothing is released. Changing `make/module.mk` makes CI lint and test every module once.
- `tools/release` (not a library module, never released): gains the `gowork` command and a licence pass in `check`; go.mod gains `github.com/google/licensecheck`.
- `make/module.mk` (`fix`, `lint`) and the root `Makefile` (`gowork`).
- `openspec/config.yaml`, `AGENTS.md`, `README.md`, `docs/release.md`, `docs/middleware.md`, `tools/release/README.md`.
- `.github/workflows/ci.yaml`: the lint and release-check jobs already run these targets and commands; two steps are renamed to say what they now check, "Run golangci-lint and Check Tidiness" and "Check Versions, Licences and Repo Invariants" (Saif approved).
