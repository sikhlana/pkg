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
| cmd/pkg/README.md               | The released pkg command: pkg new writes the create-go-project scaffold, pkg docs prints module recipes, pkg readme checks READMEs  |
| cmd/release/README.md           | The released release command: what plan, check and publish enforce, its weekly vulncheck scan, and running it in another repository |
| skills/<name>/SKILL.md          | An agent skill, with every file it has an agent write inlined or written by a released command; not a module, never released        |

## Making a change

Changes go through OpenSpec: `/opsx:propose`, then `/opsx:apply`, `/opsx:verify` and `/opsx:archive`. Use `/opsx:explore` to think something through first. Lint config, workflow plumbing and doc tweaks that change no behaviour a spec describes skip OpenSpec and go straight to a pull request. OpenSpec injects the constitution into every artifact, and its `rules` block says what each proposal, design, task list and spec must contain.

A skill is verified by running it, not by reading it: scaffold each variant and layout it offers into `.scratch/` from its `SKILL.md` alone, run the scaffold's own gates, and fix the `SKILL.md` and repeat until a run from the final text passes. The templates `pkg new` writes are checked by `make check-scaffold`, which builds and tests every scaffold against the modules' sources; running the skill checks its text.

## Build and test

Every tool is pinned in `mise.toml` (Go in `.go-version`); run `mise install` once. There's no root `go.mod`, so `go test ./...` fails at the repo root; each module has a Makefile including `make/module.mk`, whose targets run the pinned tools with `GOWORK=off`, as CI does; a `GOWORK` exported in your shell wins over that default, so unset it to match CI. `fix` and `lint` tidy go.mod and go.sum only with `GOWORK` off: `go mod tidy` ignores `go.work`, so in workspace mode they skip it and say so. A change is done when the constitution's verification chain passes. On each module you touched:

```bash
make -C <module> generate    # only if a mocked interface changed
make -C <module> fix         # go mod tidy, modernize -fix, golangci-lint run --fix, then go mod tidy again
make -C <module> lint        # the no-fix run is the source of truth; also fails on an untidy go.mod or go.sum
make -C <module> test
make -C <module> vulncheck
```

Then the short sweep across every module in `go.work`, in workspace mode:

```bash
make sweep
```

Each module's `make lint` also checks its README against the outline with `cmd/pkg`'s `readme lint`; `make check-readmes` checks every module's README at once, so run it after changing the outline in `cmd/pkg/internal/readme`. Touching `cmd/pkg`'s templates adds `make check-scaffold`, which needs the network.

Adding or removing a module adds `make gowork`, which rewrites `go.work` and regenerates `cmd/pkg`'s baked values. So does anything else those values come from: editing a module README's overview paragraph, or changing `.go-version` or the golangci-lint, modernize, mockgen or govulncheck pin in `mise.toml`. Each of these also bumps `cmd/pkg/VERSION` by a patch, except for a command under `cmd/`, which the baked index leaves out; `make check-generated` fails on stale values. Touching a `.proto`, a `buf.gen.yaml` or generated code adds `make check-generated`; touching `.github/` or a shell script adds `make lint-ci`. `cmd/release`'s gorelease-backed tests skip under `-short`, so the sweep leaves them out; `make -C cmd/release test` runs them, and fails without mise's gorelease.
