## ADDED Requirements

### Requirement: Module files are tidy

CI SHALL fail a selected library module's lint job, and `tools/release`'s, when its go.mod or go.sum differs from what `go mod tidy` would write, resolving siblings at their published versions, and SHALL show the difference. The same lint a developer runs locally SHALL fail the same way, and the repository's fix step SHALL tidy the module files.

#### Scenario: A requirement no longer used
- **WHEN** a pull request removes `logger`'s last import of a dependency but leaves it in `logger/go.mod`
- **THEN** `logger`'s lint job fails, showing the line `go mod tidy` would remove

#### Scenario: A missing go.sum entry
- **WHEN** `logger/go.sum` lacks a checksum `go mod tidy` would add
- **THEN** `logger`'s lint job fails

#### Scenario: Tidy files
- **WHEN** `logger`'s go.mod and go.sum are what `go mod tidy` writes
- **THEN** the tidy check passes

### Requirement: Dependencies carry an accepted licence

On every pull request, the release check SHALL fail when a dependency that a changed library module or `tools/release` builds, on Linux, macOS or Windows, has a licence outside MIT, BSD-2-Clause, BSD-3-Clause, 0BSD, ISC, Apache-2.0, Zlib, Unlicense, CC0-1.0 and MPL-2.0, or none that can be recognised. It SHALL name the dependency, its version and its licence against the module's go.mod. Test-only dependencies and the repository's own modules SHALL NOT be classified.

#### Scenario: A copyleft dependency
- **WHEN** a pull request makes `logger` import a package from a module licensed GPL-3.0
- **THEN** the release check fails, naming that module, its version and GPL-3.0 against `logger/go.mod`

#### Scenario: A restrictive licence that isn't copyleft
- **WHEN** a changed module builds a dependency licensed under the Commons Clause or PolyForm Noncommercial
- **THEN** the release check fails, naming the licence as not accepted

#### Scenario: A dependency with no recognisable licence
- **WHEN** a changed module builds a dependency whose module has no licence file, or one that matches no known licence
- **THEN** the release check fails, naming the dependency as unrecognised

#### Scenario: Accepted dependencies
- **WHEN** every dependency a changed module builds is licensed MIT, BSD-3-Clause, Apache-2.0 or MPL-2.0
- **THEN** the licence check passes for that module

#### Scenario: A platform-specific dependency
- **WHEN** `tools/release` builds a dependency only on Windows, and that dependency is licensed GPL-3.0
- **THEN** the release check fails on it, though CI runs on Linux

#### Scenario: A sibling module
- **WHEN** `httprouter` builds `httpserver`, a library module of this repository with no licence file in its own directory
- **THEN** `httpserver` isn't classified, and the check doesn't fail on it

#### Scenario: A test-only dependency
- **WHEN** a module licensed GPL-3.0 is imported only by `logger`'s tests
- **THEN** the licence check passes, since consumers never build it

#### Scenario: An unchanged module
- **WHEN** a pull request changes only `logger`, and `metrics` builds a GPL-3.0 dependency
- **THEN** `metrics` isn't classified, and the pull request isn't blocked by it

#### Scenario: Dependencies that can't be listed
- **WHEN** a changed module's dependencies can't be listed, because it requires an unpublished sibling version or the module proxy fails
- **THEN** the release check reports a problem against that module's go.mod with the go command's output, and still reports every other module's results

### Requirement: go.work can be regenerated

The repository SHALL provide a command that writes the whole of go.work: a go directive, the highest of `.go-version`'s Go version and the listed go.mod go directives sharing its language version, then one `use` block listing, as `./<dir>`, exactly the directories outside `tools/` with a go.mod, sorted. Its go.work SHALL pass the go.work and Go version invariants, and rerunning it SHALL leave an up-to-date go.work unchanged.

#### Scenario: A new module
- **WHEN** `cache/go.mod` is added and the command runs
- **THEN** go.work lists `./cache` in its sorted place, and the go.work invariant passes

#### Scenario: A removed module
- **WHEN** `old/go.mod` is deleted and the command runs
- **THEN** go.work no longer lists `./old`

#### Scenario: Nothing changed
- **WHEN** go.work already lists every module directory, sorted, with the go directive the command would write
- **THEN** the command leaves go.work byte for byte as it was

#### Scenario: A module at a patch release
- **WHEN** `.go-version` holds 1.27, `logger/go.mod` declares go 1.27.1, and the command runs
- **THEN** go.work's go directive is 1.27.1, and the go.work and Go version invariants pass

#### Scenario: A broken go.work
- **WHEN** go.work doesn't parse, such as after a merge conflict, and the command runs
- **THEN** it writes a valid go.work listing every module directory

#### Scenario: Tooling isn't registered
- **WHEN** `tools/release/go.mod` exists and the command runs
- **THEN** go.work doesn't list `./tools/release`
