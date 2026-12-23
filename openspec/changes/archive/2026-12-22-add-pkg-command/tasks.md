# Tasks

Two pull requests (design, Migration Plan). Tier 1, groups 1 to 9, adds the command module `cmd/pkg` at 0.1.0 and the
repository plumbing around it; no library module changes, so it owes no VERSION bump, README or go generate task
elsewhere. Tier 2, groups 10 and 11, waits for `cmd/pkg/v0.1.0` to resolve from the module proxy, then adds broadcast's
missing recipe (a patch bump), rewrites the skill, and archives the change.

## 1. Spike

- [x] 1.1 Settle design Decision 6's fetch. In `.scratch/<date>-add-pkg-command/`, write the http-service scaffold from
  `skills/create-go-project/SKILL.md`; require each of this repository's modules at its newest published version from
  the proxy (`go list -m -json <module>@latest`), with one edited locally to stand for a module the pull request changes; add the mockgen and govulncheck tool directives at
  `mise.toml`'s versions and a `go.work` using the scaffold and every module in the repository's `go.work`. With an
  empty `GOMODCACHE`, download the build list, then run the scaffold's `make generate`, `make lint` and
  `make build test` offline, and confirm the edited module's source is the one built. Done when design.md's Decision 6
  records the commands that worked, or what had to change, linking the run's log under `runs/`.

## 2. Constitution

- [x] 2.1 Amend `openspec/config.yaml` with each item of design Decision 11: the skills rule; the `cmd/` rule of
  Decision 2, with its commit scope and Commands row; the documentation rules (the outline as Decision 8 writes it,
  checked by `pkg readme lint` and written by `pkg readme new`, and the command outline); a command's spec named after
  the command; and the tooling lines (`make lint` checks the README, `check-scaffold` and `check-readmes`,
  `make check-scaffold` in the verification chain when cmd/pkg's templates change, and regenerating and bumping cmd/pkg
  when what its generator reads changes). Done when each Decision 11 item has its line and
  `openspec validate add-pkg-command --strict` passes.

## 3. The cmd/pkg module

- [x] 3.1 Create `cmd/pkg/` with a `go.mod` for `go.saifmahmud.name/pkg/cmd/pkg` (the go directive from `.go-version`,
  requiring `cli` at its published version), a `VERSION` of 0.1.0, a two-line `Makefile` including `make/module.mk`,
  and a `main.go` running `cli.Main` with a root command `pkg` and cli's `version` command (design Decision 3). Run
  `make gowork`, and add a Commands section to the root README, after Skills, with a pkg row and its `go run` line.
  Done when `go run ./cmd/pkg version` from the repository root prints a version, `go.work` lists `./cmd/pkg`, and the
  new table's rows have even columns.

## 4. README outline, lint and new

- [x] 4.1 Add `cmd/pkg/internal/readme` (design Decision 8): goldmark with its GFM table extension, sections by heading
  with their lines, the library and command outlines as Decision 8 writes them, the outline picked by the directory's
  place (under `tools/`, under `cmd/`, holding a go.mod, or neither), headings under Usage that repeat a topic, and
  problems with line and column. Add goldmark
  to cmd/pkg's go.mod. Done when tests cover each scenario of the `pkg` spec's "Readme lint checks module READMEs
  against their outline" requirement, plus a `#` comment inside a fenced shell block not being read as a heading, and
  `make -C cmd/pkg test` runs them.
- [x] 4.2 Add `pkg readme lint <dir>...`, printing `<absolute path>:<line>:<column>: <message>` per problem and exiting
  non-zero when there's any, and `.github/matchers/readme.json` matching `.md` paths, registered in the lint job's
  "Register Problem Matchers" step. Done when tests cover the exit status and output format, and
  `go run ./cmd/pkg readme lint http/httphealth` from the root prints nothing and exits 0.
- [x] 4.3 Add `pkg readme new <dir>`: the outline's skeleton, titled with the directory's path from the repository root,
  with Test Helpers exactly when `testing/<package>test` exists, refusing to replace an existing README. In the root
  README's "Adding a module" step, write the README with `go run ./cmd/pkg readme new <dir>`. Done when tests cover both
  scenarios of the "Readme new writes a README the lint accepts" requirement for a library directory not yet in
  `go.work` and for a command directory.
- [x] 4.4 Write `cmd/pkg/README.md` with `go run ./cmd/pkg readme new cmd/pkg`, then fill Running (the `go run` and
  `go install` lines, and that the skill always runs `@latest`) and Commands (`readme lint`, `readme new`). Done when
  `go run ./cmd/pkg readme lint cmd/pkg` passes.
- [x] 4.5 Run the check from `make/module.mk`'s lint target
  (`go run -C $(REPO_ROOT)/cmd/pkg . readme lint $(CURDIR)`), and add a root `check-readmes` target running it over
  every module in `go.work` and printing the count. Done when `make check-readmes` passes over every module,
  `make -C http/httphealth lint` and `make -C tools/release lint` pass, and the count matches `go.work`'s entries.

## 5. Generated tool versions and module index

- [x] 5.1 Add `cmd/pkg/internal/gen` and cmd/pkg's `//go:generate go run ./internal/gen` (design Decision 7): it reads
  `.go-version`, the golangci-lint, modernize, mockgen and govulncheck pins in `mise.toml` (go-toml v2), `go.work`'s
  `use` list (golang.org/x/mod's `modfile.ParseWork`) and each library module README's overview paragraph through
  `internal/readme`, and writes generated Go files with the "Code generated ... DO NOT EDIT." header. Done when tests
  run it against a fixture repository in `t.TempDir()`, and `make -C cmd/pkg generate` writes values matching
  `.go-version` and `mise.toml` and lists every library module in `go.work`, commands excluded, with its overview.
- [x] 5.2 Make the root `gowork` target run cmd/pkg's generator after the release tool's `gowork`, and
  `make/check-generated.sh` run it and fail on a difference, naming each file. Done when `make gowork` leaves no
  difference, `make check-generated` passes, and it fails naming the file when a generated value is edited by hand
  (then restored).

## 6. pkg new

- [x] 6.1 Move every template of SKILL.md's Steps 3 and 4 into `cmd/pkg/internal/scaffold/templates/` (design
  Decision 4): one file each, stored as `<name>.tmpl` with any leading dot dropped, unchanged except for the
  placeholders Decision 4 adds (`{{BINARY}}`, `{{GOLANGCI_LINT_VERSION}}`, `{{MODERNIZE_VERSION}}`, and `{{UNIT_DIR}}`
  and `{{ROOT_REL}}` in the unit's Makefile and root additions); embed them with `//go:embed templates`; and add the
  manifest mapping each to its real name, output path, variants and layouts, with a link entry for
  `CLAUDE.md -> AGENTS.md`. Done when a test finds every manifest entry in the embedded tree, and a one-off script in
  the scratch directory renders each variant and layout and finds every file identical to its SKILL.md block after
  substitution.
- [x] 6.2 Add `pkg new` with `--type`, `--layout`, `--name`, `--module`, `--dir` and `--description`: input checks (the
  name rule, golang.org/x/mod's `module.CheckPath`, known variant and layout) before any write; for a unit, the
  repository root from `git rev-parse --show-toplevel`, refused outside a repository, with `--dir` defaulting to
  `services/<name>`; the target directory created when missing; files created with `O_CREATE|O_EXCL` and the link with
  `os.Symlink`, an existing path skipped; output paths only from the manifest; and the binary named after the module
  path's last element less a major-version suffix. Done when tests cover each scenario of the `pkg` spec's "New writes
  the chosen scaffold", "New writes only inside its target directory", "A unit's place comes from its repository",
  "New never overwrites a file", "New refuses invalid inputs before writing" and "New names the binary after the module
  path" requirements.
- [x] 6.3 Add the report: text by default and one JSON document with `--json`, holding written files, skipped files, a
  unit's root-file additions and the steps (SKILL.md's Steps 5 and 6 for the chosen variant and layout), with the
  fetch's modules at `@latest`, mockgen and govulncheck at the baked versions, and the baked versions in `mise.toml` and
  `.go-version`. Commit a 0.1.0 JSON report fixture and the list of 0.1.0's invocations the skill uses (`new`'s flags,
  `docs`'s arguments and `--section` values, `docs layout`, `version`), and extend that list's test as group 7 adds
  them. Done when tests cover the scenarios of "New reports what's left to do", "The skill's invocations stay
  compatible" and the tool-versions scenario of "Scaffolds pin modules at fetch time and tools at release time".
- [x] 6.4 Add `new` to `cmd/pkg/README.md`'s Commands. Done when `go run ./cmd/pkg readme lint cmd/pkg` passes.

## 7. pkg docs

- [x] 7.1 Add module and version resolution (design Decision 9): a package name looked up in the index or a module
  path; inside a project (`go env GOMOD` neither empty nor `os.DevNull`, or `go env GOWORK` neither empty nor `off`),
  the directory `go list -m -e -json` reports when it reports one, else its version; `@latest` when it reports "not a
  known dependency" or outside a project; any other error printed and failing the command; downloads by `go mod download -json` from a temporary
  directory with `GOWORK=off`; an unknown name failing with a pointer at `pkg docs`. Done when tests, against a
  file-based `GOPROXY` in `t.TempDir()` holding two versions of a testdata module, a temporary `GOMODCACHE` and a
  temporary workspace, cover the scenarios of "Docs prints a module's usage at the project's version", and a docs run
  inside a project leaves its go.sum unchanged.
- [x] 7.2 Add section printing: Usage by default; a topic matched against any heading under Usage at any depth,
  ignoring case with spaces and hyphens alike, printed to the next heading at its level or above; an unknown topic
  listing the headings under Usage; `--section` for Configuration, Exported Members and Test Helpers; a README with no
  Usage section printed whole with a note; each printed as written. Done when tests cover the scenarios of "Docs prints
  one topic or section" and "Docs reads every section the lint accepts", and the README-without-Usage scenario.
- [x] 7.3 Add the listing from the index, the placement table from Step 7's layout bullets, and `pkg docs layout` (the
  skill's "shape in one breath" paragraph, the tree, Step 7's recipes for a domain module, a handler, a server and a
  command, and its request id, cli-tool operator config and lint ban recipes). Done when tests cover "Docs lists the
  modules" with `GOPROXY=off` and both scenarios of "Docs says where a module's wiring goes in a scaffold".
- [x] 7.4 Add `docs` to `cmd/pkg/README.md`'s Commands. Done when `go run ./cmd/pkg readme lint cmd/pkg` passes.

## 8. Scaffold check and CI

- [x] 8.1 Add `make check-scaffold` with its script in `make/` (design Decision 6, as task 1.1 settled it): build pkg
  from the checkout; write the four variant and layout combinations (units into a scratch git repository made from the
  standalone service's root files, with the root additions from `--json` applied); for each, fetch as Decision 6 step 1
  says (versions from the proxy, not tags), build the repository packages it depends on, tests included (`go list -deps
  -test`), and skip naming any that fail, with a `::warning::` annotation, then run its own generate, lint, build and
  test targets offline; keep going past a failing combination; print a line per combination and the count; fail at the
  end if any failed. Done when it passes printing four combinations; fails naming the combination and step
  when a template is broken on purpose; and reports skips naming the module when a sibling's source is broken on
  purpose (each then restored).
- [x] 8.2 Add a Check Scaffold job to `.github/workflows/ci.yaml`, installing Go, golangci-lint and modernize through
  mise, running `make check-scaffold` and `make check-readmes` with the README matcher registered, and add it to CI OK's
  `needs`. Done when `make lint-ci` passes.
- [x] 8.3 Update `AGENTS.md`: a "Read these first" row for `cmd/pkg/README.md`; the skill-verification paragraph saying
  templates are checked by `make check-scaffold` and the skill's text by running it; Build and test naming
  `make check-scaffold`, when cmd/pkg's templates change, and `make check-readmes`; and that adding or removing a
  module, editing a README's overview, or changing `.go-version` or the four tool pins means `make gowork` and a cmd/pkg
  patch bump. Done when every path it names exists and it copies no version or count.

## 9. Tier 1 verification

- [x] 9.1 Run the constitution's chain on cmd/pkg: `make -C cmd/pkg generate`, `fix`, `lint`, `test` and `vulncheck`.
  Done when each passes and `go test -v` shows the new tests running.
- [x] 9.2 From the root, run `make check-generated`, `make check-readmes`, `make check-scaffold` and `make lint-ci`. Done
  when each passes.
- [x] 9.3 In a throwaway worktree holding the tier 1 work as one commit on `origin/main`, run the release tool's
  `check --base origin/main` with mise's gorelease. Done when its report shows cmd/pkg passing its VERSION, API floor
  and licence checks, and the worktree is removed.
- [x] 9.4 Run `make sweep`. If it fails, fix and repeat 9.1 and 9.2 until it passes. Done when it reports every module
  in `go.work` swept with none failed.

- [x] 9.5 Review round 1, finding 1: make pkg new's name rule `^[a-z]([a-z0-9-]*[a-z0-9])?$`, in its check, error
  message and flag help, the pkg spec's "New refuses invalid inputs before writing" requirement with a scenario
  refusing `2fa-api` and `api-`, design Decision 4's Inputs bullet and cmd/pkg's README. Done when
  TestRefusesInvalidInputs refuses `2fa-api`, `api-` and `-api` with nothing written, and fails against the old rule.
- [x] 9.6 Review round 1, finding 2: make `make check-scaffold` print each broken module's build output, indented,
  under its SKIP line, a skip still never failing the check. Done when a sibling broken on purpose shows its compiler
  error under the SKIP lines (then restored), and `make lint-ci` passes.

## 10. Tier 2: module recipes

- [x] 10.1 Once `go list -m go.saifmahmud.name/pkg/cmd/pkg@latest` resolves v0.1.0 (after tier 1 merges and publishes),
  add the `broadcast.ProvideLocal()` recipe to broadcast's Usage (registering the local backend for one replica, and
  mode resolving to it when it's the only backend), and re-check every Step 7 module bullet against `pkg docs`. Record
  any further gap in design.md and fix it the same way. Done when `pkg docs` prints every Step 7 module recipe and
  `make check-readmes` passes.
- [x] 10.2 Bump broadcast's VERSION by a patch (a README-only change), and any module 10.1 also touched, adding a
  sub-bullet here for each. Done when each touched module's VERSION is one patch above `origin/main`'s.

## 11. Tier 2: the skill

- [x] 11.1 Rewrite `skills/create-go-project/SKILL.md` per design Decision 10: its description, prerequisites and
  Step 1 inputs, the name given by the rule `pkg new` checks (a leading lowercase letter, then lowercase letters, digits
  and `-`, ending in a letter or digit); every pkg invocation as
  `mise exec go@latest -- go run go.saifmahmud.name/pkg/cmd/pkg@latest ...`; `new`, then merging skipped files and
  applying a unit's root additions; running the report's steps in order; the report, including `pkg version`; and
  extending through `pkg docs <module> [topic]` and `pkg docs layout`. Done when it holds no inlined template, no
  version of this repository's modules, no versions table and no machine-local path, and Step 1 states that name rule.
- [x] 11.2 Roll the design's flagged rationale into docs: in `docs/skills.md`, replace "Why every template is inlined"
  with why a released command writes the scaffold and the alternatives rejected (Decision 1); in `docs/release.md`, add
  why the scaffold check runs on every pull request against the modules' sources and skips while a sibling doesn't
  build (Decision 6). Done when both link to the archived change and restate no version or count.
- [x] 11.3 Verify the skill by running it: from SKILL.md alone, scaffold each variant and layout into
  `.scratch/<date>-add-pkg-command/runs/`, and run every step the report prints, including tidiness, the vulnerability
  scan and the smoke test. Fix SKILL.md and repeat until a run from the final text passes; a fix pkg itself needs ships
  as its own cmd/pkg patch pull request (design, Migration Plan step 3) and this task reruns once it's released. Done
  when the runs from the final text pass, with their logs in `runs/`.
- [x] 11.4 Run the constitution's chain (`make fix`, `lint`, `test`, `vulncheck`) on broadcast and any other module 10.1
  touched, then `make sweep`. If the sweep fails, fix and repeat both. Done when every step passes.

- [x] 11.5 Review round 3: in SKILL.md, Step 4 runs all of a step's commands in one shell session in its `dir`;
  Step 2 and Step 1's table say `--dir` is relative to the current directory, so a unit's is given from the repository
  root, while leaving it out gives `services/<name>` from anywhere; Step 3 applies each root addition as its `note`
  says, naming `.golangci.yml`'s local-prefixes entry. In broadcast's "The local backend", the process's subscribers
  are called only in commands that also list `broadcast.ProvideRunner()`, which the topic shows. Done when task 11.3's
  four runs pass again from the final SKILL.md text, each step's commands in one shell, and broadcast's chain and
  `make check-readmes` pass.

- [x] 11.6 Review round 4: SKILL.md's Step 4 gives the http-service smoke as one script in place of the step's
  commands: build, start `serve` in the background keeping its PID, poll `/healthz` until it answers, check the
  answers, send SIGINT, check `/readyz` answers 503 while draining, and wait for exit 0. Step 2 says a unit needs the
  monorepo root's `.go-version`, `mise.toml` (golangci-lint and modernize), `.golangci.yml` and `make/common.mk` and
  `make/service.mk`, to check for them first and ask the user when any is missing. Done when task 11.3's four runs pass
  again from the final text, the two http-service runs running Step 4's smoke script exactly as written.

- [x] 11.7 Review round 5: in SKILL.md, the smoke script polls `/readyz`, which fails until the public and private
  servers serve, before its explicit checks; Step 4 starts each step's script with `set -e`, so a step stops at its
  first failing command; Step 3.1 shows a unit's skipped file by running the same command in a new `git init`ed
  temporary directory without `--dir`, keeping `--dir "$(mktemp -d)"` for a standalone scaffold. Done when task 11.3's
  four runs pass again from the final text, each step's script under `set -e`, the smoke script as written, and a unit
  run shows a skipped file's scaffold version the way Step 3.1 says.

## Workflow follow-up

- Commit the reviewed proposal and implement through openspec-implement.
- Open tier 1 and tier 2 as separate draft pull requests; tier 2 waits for `cmd/pkg/v0.1.0` on the module proxy, and a
  cmd/pkg fix found in 11.3 ships as its own patch pull request first.
- Archive on the tier 2 branch: record in design.md what actually happened, then trial-archive first.
- After merge, other installs of the skill reinstall once with `npx skills add sikhlana/pkg --skill create-go-project`.
