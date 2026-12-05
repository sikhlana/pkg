# pkg

A personal library of reusable Go modules, wired through [Uber fx](https://uber-go.github.io/fx/). Each subdirectory with a `go.mod` is its own module, versioned and tagged on its own (`<module>/v<version>`). There's no root `go.mod`; the committed `go.work` ties the modules together locally.

## Read these first

| File                            | Owns                                                                                                                                |
|---------------------------------|-------------------------------------------------------------------------------------------------------------------------------------|
| openspec/config.yaml            | The constitution: fx patterns, config vs wiring, code and test standards, tooling, versioning, commit messages, docs and spec rules |
| .golangci.yml                   | Lint and format rules, including the bans the constitution calls for                                                                |
| README.md                       | The human entry point: module table, install, release flow, adding a module                                                         |
| <module>/README.md              | One module's Configuration, Exported Members and Usage                                                                              |
| openspec/specs/<module>/spec.md | The behavioural guarantees a module makes to consumers                                                                              |
| docs/<topic>.md                 | Why a cross-module pattern or trade-off is shaped the way it is                                                                     |
| tools/release/README.md         | The release CI tool: what plan, check and publish enforce on pull requests and main, and the weekly vulncheck scan and its issue    |
| skills/<name>/SKILL.md          | An agent skill, with every file it has an agent write inlined; not a module, never released                                         |

## Making a change

Changes go through OpenSpec: `/opsx:propose`, then `/opsx:apply`, `/opsx:verify` and `/opsx:archive`. Use `/opsx:explore` to think something through first. Lint config, workflow plumbing and doc tweaks that change no behaviour a spec describes skip OpenSpec and go straight to a pull request. OpenSpec injects the constitution into every artifact, and its `rules` block says what each proposal, design, task list and spec must contain.

A skill's scaffold is verified by running it, not by reading it: scaffold each variant and layout it offers into `.scratch/` from its `SKILL.md` alone, run the scaffold's own gates, and fix the `SKILL.md` and repeat until a run from the final text passes.

## Build and test

There's no root `go.mod`, so `go test ./...` fails at the repo root; run Go commands from a module's directory. A change is done when the constitution's verification chain passes. On each module you touched:

```bash
go generate ./...              # only if a mocked interface changed
modernize -fix ./...
golangci-lint run --fix ./...  # re-run without --fix if it changed files
go test ./...
govulncheck ./...
```

Use the govulncheck CI uses, pinned by `tools/release/go.mod`'s tool directive: `cd tools/release && GOWORK=off go install golang.org/x/vuln/cmd/govulncheck` installs that version.

Then the short sweep across every module in `go.work`:

```bash
go list -m -f '{{.Dir}}' | while IFS= read -r mod; do (cd "$mod" && go test -short ./...); done
```

`tools/release` sits outside `go.work`, so the sweep skips it. When you touch it, run the same chain from its directory with `GOWORK=off`:

```bash
cd tools/release
GOWORK=off go generate ./...              # only if publish.Releases or vulncheck.Tracker changed
GOWORK=off modernize -fix ./...
GOWORK=off golangci-lint run --fix ./...  # re-run without --fix if it changed files
GOWORK=off go test ./...                  # -short skips the gorelease-backed tests
GOWORK=off go tool govulncheck ./...
```
