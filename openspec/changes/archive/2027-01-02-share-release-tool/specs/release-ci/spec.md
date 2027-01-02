# Spec Delta

## MODIFIED Requirements

### Requirement: Library modules are the directories listed in go.work

CI SHALL treat exactly the directories listed in the root go.work as library modules. Directories under `tools/` SHALL NOT be library modules, even when they contain a go.mod. Commands under `cmd/` are listed in go.work and SHALL be library modules for every rule CI applies, versioned, tagged and released the same way.

#### Scenario: Tooling is not a library module
- **WHEN** `tools/gen` contains a go.mod and go.work lists only `logger`
- **THEN** CI treats `logger` as the only library module, and never versions, tags or releases `tools/gen`

#### Scenario: A command is released like a library module
- **WHEN** go.work lists `cmd/release`, the command CI runs these checks with, and a pull request changes it
- **THEN** CI checks its VERSION, tag, API minimum, licences and vulnerabilities as it does any library module's, and a push to main releases it

### Requirement: Pull request titles are Conventional Commits

CI SHALL fail a pull request whose title isn't a Conventional Commits 1.0 header with one of the types feat, fix, perf, refactor, test, docs, build, ci, chore or revert. A header's scope and `!` breaking marker are optional. CI SHALL also fail a title whose description starts with an uppercase letter or ends with a period. The check SHALL run again whenever the title is edited or new commits are pushed, so the result always reflects the current title on the current head commit.

#### Scenario: Conventional title passes
- **WHEN** a pull request is titled `feat(cli): add Main and CommandFunc`
- **THEN** the title check passes

#### Scenario: Breaking marker passes
- **WHEN** a pull request is titled `feat(cli)!: drop Exitf`
- **THEN** the title check passes

#### Scenario: Free-form title fails
- **WHEN** a pull request is titled `Add cli.Main and CommandFunc`
- **THEN** the title check fails

#### Scenario: Unknown type fails
- **WHEN** a pull request is titled `feature(cli): add Main`
- **THEN** the title check fails

#### Scenario: Capitalised or punctuated description fails
- **WHEN** a pull request is titled `fix(cli): Handle nil errors.`
- **THEN** the title check fails

#### Scenario: Fixing the title clears the failure
- **WHEN** a pull request whose title check failed is retitled `fix(cli): handle nil errors`
- **THEN** the title check runs again and passes, without a new commit

#### Scenario: Dependabot titles pass
- **WHEN** Dependabot opens a pull request bumping an action a workflow uses
- **THEN** its title starts with `ci(deps): ` and the title check passes

### Requirement: Pull requests scan their modules for known vulnerabilities

CI SHALL scan every library module it selects for lint and test for known vulnerabilities in the code it builds, using the scanner `mise.toml` pins, and SHALL fail that module's job when a vulnerability is reachable from the module's code. A vulnerability in a dependency the module never calls SHALL NOT fail it. The scan SHALL roll into the pull request's overall status like lint and test, and SHALL be skipped, counting as passing, when no module is selected.

#### Scenario: A reachable vulnerability in a changed module
- **WHEN** a pull request changes `logger`, and `logger` calls a function in a dependency version with a known vulnerability
- **THEN** `logger`'s vulnerability job fails, and the overall status fails

#### Scenario: An unreachable vulnerability
- **WHEN** a changed module requires a dependency version with a known vulnerability in a function the module never calls
- **THEN** its vulnerability job passes

#### Scenario: An unchanged module
- **WHEN** a pull request changes only `logger`, and `metrics` has a reachable vulnerability
- **THEN** `metrics` isn't scanned, and the pull request isn't blocked by it

#### Scenario: Root configuration changes
- **WHEN** a pull request edits `.go-version`
- **THEN** every library module is scanned

### Requirement: New versions are announced to the module proxy

After creating a release in a public repository, CI SHALL request the new version from the public Go module proxy, so it resolves straight away. A failed request SHALL be reported as a warning and SHALL NOT fail the publish.

#### Scenario: Proxy unavailable
- **WHEN** the proxy request for `logger@v0.4.0` fails
- **THEN** the release still exists, and the run reports a warning, not a failure

### Requirement: Module files are tidy

CI SHALL fail a selected library module's lint job when its go.mod or go.sum differs from what `go mod tidy` would write, resolving siblings at their published versions, and SHALL show the difference. The same lint a developer runs locally SHALL fail the same way, and the repository's fix step SHALL tidy the module files.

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

On every pull request, the release check SHALL fail when a dependency that a changed library module, or any module directly under `tools/`, builds, on Linux, macOS or Windows, has a licence outside MIT, BSD-2-Clause, BSD-3-Clause, 0BSD, ISC, Apache-2.0, Zlib, Unlicense, CC0-1.0 and MPL-2.0, or none that can be recognised. It SHALL name the dependency, its version and its licence against the module's go.mod. Test-only dependencies and the repository's own modules SHALL NOT be classified.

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
- **WHEN** a changed module builds a dependency only on Windows, and that dependency is licensed GPL-3.0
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

#### Scenario: A tool under tools/
- **WHEN** `tools/gen` has a go.mod and builds a GPL-3.0 dependency, and a pull request changes only `logger`
- **THEN** the release check fails, naming that dependency against `tools/gen/go.mod`

#### Scenario: No tools
- **WHEN** the repository has no `tools/` directory
- **THEN** only the changed modules' dependencies are classified, and the check doesn't fail for the missing directory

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
- **WHEN** `tools/gen/go.mod` exists and the command runs
- **THEN** go.work doesn't list `./tools/gen`
