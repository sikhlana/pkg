# Design

## Context

See proposal.md for why. The skill today is one 1,872-line `SKILL.md` at `~/.ai/skills/create-go-project/`, symlinked into the author's Claude Code skills directory. It reaches outside itself in three ways:

- A "Rules this encodes" table pointing at five hub files (Go conventions, housekeeping, workflow, infra tooling, a monorepo playbook), and Step 1's pointer to an OpenSpec setup playbook.
- Step 3 runs `~/.ai/scripts/ai-init-repo` for `AGENTS.md`, `CLAUDE.md`, `.editorconfig`, `.gitattributes`, `.gitignore` and `.dockerignore`, and copies `make/common.mk`, `make/service.mk`, `Makefile.unit`, the CI workflows, `dependabot.yaml`, `actionlint.yaml` and the Dockerfile from `~/.ai/examples/`. Step 5 ends with the hub's done gates and `go_verify.py`.
- The private organisation's module path in the introduction, the `.envrc.example` comments and Step 7.

Its servers come from `internal/api`: three `httpserver.ProvideServer` calls (public, internal, health) whose handlers arrive through `api.ProvideHandler(surface, ...)` groups that any package can add to, routed by a hand-built Echo router with Echo's problem handler. `internal/health` answers 204 on both probes. Its versions table was last verified against httpserver v0.2.0, before httprouter and httphealth existed, and under the modules' old `github.com/sikhlana/pkg` path; the modules now live at `go.saifmahmud.name/pkg`. Task 4.1 resolves current versions at apply time.

The skills CLI discovers `SKILL.md` files under `skills/` (and the repository root, and about 50 agent-specific directories) up to three levels deep, copies the skill's whole directory, and installs a named one with `--skill`; `--list` shows what a repository offers; a local path works as a source.

## Goals / Non-Goals

**Goals:**

- One copy of the skill, in this repository, that anyone can install and follow on a bare machine.
- A scaffold that uses the modules the way their READMEs say: routes declared with their server, probes through httphealth, a drain delay before shutdown.
- Verified by running it, not by reading it: both variants and the monorepo layout scaffolded and their gates run.

**Non-Goals:**

- A second skill, or a skills catalogue with categories.
- A Claude Code plugin marketplace manifest (`.claude-plugin/`): the skills CLI covers Claude Code and other agents without one.
- Rules that keep the skill in step with module releases automatically (a CI job scaffolding on every PR). The skill resolves versions at scaffold time and tells the agent to fix and report a drifted template.
- Changes to any module.

## Decisions

### 1. `skills/create-go-project/SKILL.md`, a directory the CLI searches by default

`skills/` is the first container the skills CLI searches, so `npx skills add sikhlana/pkg --skill create-go-project` works with no `skills.sh.json`. It sits beside `tools/`, `docs/` and `openspec/`, outside `go.work`; release CI reads only `go.mod` directories, so it never sees it.

Alternatives: `.claude/skills/` is searched too, but would also load the skill into every Claude Code session in this repository and reads as Claude-only. A plugin manifest adds a file for no install path the CLI doesn't already have. The repository root is reserved for a single-skill repository.

### 2. Everything inlined, per Saif's call

Every template is a fenced block in `SKILL.md`, as the scaffold's Go files already are: agents follow inline text and skip or improvise referenced files, and an installed skill's directory path differs per agent, so "copy `templates/x` from beside this file" isn't something every agent can do. `SKILL.md` grows by roughly 600 lines to about 2,400.

What each hub reference becomes:

| Today | Published |
|-------|-----------|
| Rules table (five hub files) | Removed. The "shape in one breath" paragraph stays as the scaffold's conventions; a target repository's own AGENTS.md still wins. |
| OpenSpec setup playbook (Step 1) | Removed. |
| ai-init-repo and the hub's templates directory | Inlined templates: AGENTS.md, .editorconfig, .gitattributes, .gitignore and .dockerignore, with the project lines already in them, and a step linking CLAUDE.md to AGENTS.md. |
| The hub's make examples | Inlined make/common.mk, make/service.mk and the monorepo unit Makefile. |
| The hub's GitHub examples | Inlined ci.yaml, pr-title.yaml, vulncheck.yaml, dependabot.yaml and actionlint.yaml. image.yaml isn't part of today's scaffold and stays out. |
| The hub's Go service Dockerfile | Already inlined; its provenance sentence goes. |
| Monorepo playbook (compose, catalog) | The unit instructions stay; the compose and catalog pointer goes. |
| Hub done gates and go_verify.py | Step 5's own list, which already runs the same make targets. |

Inlined copies are taken from the hub at the time of the change and adjusted only where they name the hub or the private organisation, with these exceptions, each fixing a defect verification or review found or following Saif's call:

- make/common.mk's GO_RUN sets GOFLAGS=-mod=readonly where the hub has -mod=mod. Go refuses -mod=mod in go.work workspace mode, and Step 3 registers a monorepo unit in go.work, so with the hub's value every offline target of a unit failed.
- The Dockerfile's download step writes the module cache into its layer, with no cache mount, and the offline build step reads it from there; only the build cache stays a cache mount. Cache-mount contents are part of no layer, so once BuildKit pruned its cache but kept the download layer (docker builder prune, or CI restoring layers with --cache-from), the build would fail with "module lookup disabled by GOPROXY=off".
- .gitignore anchors /build/, /dist/, /out/ and /tmp/ to the root where the hub ignores them at any depth, which silently left a Go package such as internal/build out of commits.
- .dockerignore anchors /dist/ and /build/ to the root for the same reason: at any depth they dropped such a package from the image's build context, so the image build would fail.
- No Git credentials anywhere (Decision 3): make/common.mk drops NO_CREDS and GO_FETCH's GITHUB_TOKEN-to-GIT_CONFIG_* rewrite, and its comments about them; the Dockerfile drops the github_token secret mount and its GIT_CONFIG_* variables; the Makefile's image target drops the secret; .envrc.example drops the GOPRIVATE and GITHUB_TOKEN lines.

### 3. Private references dropped, and no private-module support

The private organisation's module path, its integrations and `GOPRIVATE` value go, per Saif's call. So does every trace of private-module support: this repository and every dependency the scaffold pulls are public, so the scaffold carries no Git token, no `GOPRIVATE` and no `GIT_CONFIG_*` rewrite in its Dockerfile, make includes or `.envrc.example`. The fetch step, with `make vulncheck`, is the only one with network, and nothing in the scaffold handles a credential. A service that later takes a private dependency adds its own fetch credentials. This revises the earlier choice to keep a generic token secret and a commented `GOPRIVATE` line, per Saif's call after review.

### 4. Servers through httprouter, each in a package of its own

Each server lives in its own package, as the modules' READMEs show a module that serves HTTP owning its server. The package holds the server's `Name` constant, its `Config`, its `DefaultPort`, its otelhttp tracing middleware, its `httprouter.ProvideServer` call listing every handler it serves, and its tests. The scaffold's two are `internal/public` (server `public`, port 8080) and `internal/private` (server `private`, port 8090); the skill says either can be renamed to what it serves, and never to `internal/internal`.

```go
var Module = fx.Module("public",
	httprouter.ProvideServer(Name, func(c Config) httprouter.Config { return c.Config },
		hello.NewHandler,
	),
	httpserver.ProvideMiddleware(Name, newTracing),
)
```

A server's `Config` is a struct of its own embedding `httprouter.Config`, squashed, rather than `httprouter.Config` itself: `internal/config.Config` hands each section to its module through `fx.Out`, and two fields of one type would collide there. Embedding keeps `httprouter.Config`'s `Validate`, which a defined type would lose. Each is its own section of the operator config (`public`, `private`), so env names follow (`{{ENV}}_PUBLIC_PORT`).

`Surface`, `api.Handler`, `HandlerGroup`, `ProvideHandler`, `router.go` and the health surface go. Routes are listed with their server, as add-httprouter decided, so a server package imports the handler packages it serves and sits in the service tier. A handler package exports a constructor returning `httprouter.Handler` that takes one `fx.In` struct, as the constitution has constructors handed to `httprouter.ProvideServer` do (`hello.NewHandler(p HandlerParams)`, its `Greeter` a field), and its `Module` keeps only its own bindings (hello's `Greeter`). Tracing is a named `newTracing` constructor per server, returning `httpserver.Ordered(-900, ...)` around otelhttp, as httprouter's README shows, and httprouter names the span. `httprouter.Module`, `httpnegotiation.Module` and `httpvalidation.Module` join the infrastructure tier, so handlers bind, respond and validate through the chain.

`internal/app` builds the graph from three functions, `InfrastructureModules()`, `DomainModules()` and `ServiceModules()`, each returning its tier's options, and `Modules()` combines them, so a tier reads as a unit and Step 7 names the function a new module joins.

Alternative: one umbrella package declaring every server, so one file lists every route. Dropped per Saif's call: it isn't how the modules' READMEs shape a server, and it makes one package depend on every handler package of every server.

### 5. Probes through httphealth

The infrastructure tier lists `httphealth.Module`, `serve` adds `httphealth.ProvideRunner()`, and `internal/config.Config` gains `Health httphealth.Config `mapstructure:"health"`` defaulting to port 9090. The no-shared-port check moves to a `Validate` on `internal/config.Config`, since the three ports live in three sections (`public`, `private`, `health`), returning the same `ErrSharedPort` under the later key, and skipping port 0 as today.

configvalidator calls only the outermost `Validate` in each branch, and a method on the root config is the outermost for the whole tree, so it switches off every section's own checks (httprouter's CORS and CSRF, httpserver's timeouts and TLS behind each server's and `httphealth.Config`, telemetry's and trace's) unless it runs them itself. The root `Validate` therefore joins `configvalidator.ValidateField(&c, &c.Public)`, `&c.Private`, `&c.Health`, `&c.Telemetry` and `&c.Trace` with the shared-port errors, and its godoc says it owns the tree, so a section added to `Config` is listed there too. Each server's `Validate` is `httprouter.Config`'s, promoted through the embedding, and runs beneath its `ValidateField`. The config test covers a nested check still firing through the root, `public.cors.enabled` with no origins reporting `public.cors.allow_origins`, as well as the port clash.

`internal/app` adds, as developer wiring:

- `httphealth.WithComponentName(Name)` and `WithComponentVersion` from the build info.
- A drain delay through a decoration of the httpserver Provider, a `DrainDelay` constant of 5s: with httpserver's default 10s shutdown timeout it stays under Kubernetes' 30s grace period, and the README's deploy note says so.
- One example check, `httphealth.ProvideCheck("greeting", ...)`, backed by a `Ready(context.Context) error` on the domain example, with a comment to replace it with a real dependency's ping. It shows that the app wires a module's check, not the module.

`internal/health` goes. The smoke test expects 200 from both probes on 9090. The drain is covered by a test, not by hand: `cmd/serve_test.go` gains `TestServeDrains` beside `TestServeGraph`, both reading `serveRunners` through `cmd/export_test.go`, so the test runs exactly what `serve` runs. It runs `log.Module`, `app.Config("")`, `app.Modules()` and those runners under `kernelrun.Run`, the same graph `TestServeGraph` validates, cancels the run, and asserts that `/readyz` answers 503 naming `httpserver:public` while the public listener still accepts, and that the run then returns nil. `TestServeGraph` stays an `fx.ValidateApp` check, now covering httphealth's runner. `internal/app/app_test.go`, which served the old health surface by hand, goes: `TestServeDrains` covers the same ground through the real runners. The test runs for the drain delay, so it skips under `-short`.

The test binds no fixed port. Config reaches the graph through `app.Config`, not `app.Modules()`, so rather than supplying each section by hand it loads the real config with `t.Setenv` setting every listener's host to `127.0.0.1` and port to 0 (`{{ENV}}_PUBLIC_HOST`, `{{ENV}}_PUBLIC_PORT`, and the same for `PRIVATE` and `HEALTH`). That also runs the loader and the root `Validate`, whose shared-port check skips port 0. httpserver accepts port 0 (it picks a free port), and the test reads the public server's bound address with `Server.Addr()`, injected under `httpserver.NameTag("public")`. httphealth provides its server only under an unexported name tag, so the test can't read the health server's address. It measures readiness through the exported `*httphealth.Handler` instead, served in-process with `httptest`; the Handler and the health server share the one Checker, so what it reports is what the probe listener would. Picking free ports up front was rejected: another process can take a port between the pick and the bind.

### 6. Verified by scaffolding, in `.scratch/`

Verification follows the skill literally, from a fresh agent's point of view, into `.scratch/<date>-publish-create-go-project/runs/`: an http-service and a cli-tool as standalone repositories, and an http-service as a unit inside a scratch monorepo built from the standalone service's root files. Each runs Step 5 (fetch, generate, fix, lint, build, test, vulncheck, tidy) and the service runs the smoke test. Any template that needed a change is fixed in `SKILL.md` and the run repeated, so the final runs come from the final text. `npx skills add . --list` from the repository root, and a project-local install into a scratch directory, check discovery.

### 7. Repo rules for `skills/`

`openspec/config.yaml` gains, beside the `tools/` rule: `skills/` holds agent skills, one directory each with a `SKILL.md` named for the skill; a skill isn't a module (no `go.mod`, no `VERSION`, never released) and every file it has an agent write is inlined in its `SKILL.md`; the module layout, README, VERSION and spec-per-module rules don't apply to it. A skill's Go templates are application code for the projects it scaffolds, not library code, so the library-only rules don't bind them either: they use `internal/`, which the constitution's "No internal/ directories" bans for libraries. The rest of the code and test standards do bind them: one `fx.In` Params struct per named, provided constructor, errors, logging through an injected logger with typed attributes, godoc, empty lines, testify, gomock and `t.Context()`. Their mocks come from mockgen pinned by a go.mod tool directive and run as `go tool mockgen`, so a scaffold carries its own version; the constitution's rule that mockgen comes from PATH is for this repository's modules and doesn't cover them. Inline adapter functions passed to `fx.Provide` or `httphealth.ProvideCheck`, such as hello's one-line `func(s *greeting.Service) Greeter { return s }` binding, are exempt from the Params rule, as they are in the modules' own READMEs. With that exemption the scaffold already follows these, so the rule records what it does rather than changing it. The commit scope for a change to one skill is its directory, `skills/create-go-project`, as `tools/release` is a tool's. The skill's own behaviour is specced as `go-project-scaffolding`, a kebab-case spec for something that isn't a module. `README.md` gets a Skills section with the install command; `CLAUDE.md`, this repository's agent entry point, a "Read these first" row for `skills/<name>/SKILL.md`.

## Risks / Trade-offs

- [`SKILL.md` near 2,400 lines costs every agent that loads it context] → it's loaded only when scaffolding; sections stay in the order the agent writes files, so it reads top to bottom once.
- [The inlined make, CI and dotfile copies drift from the author's hub] → accepted: the published copy is now the reference for scaffolds, and the hub's copy serves the author's other projects.
- [A module release breaks a template between skill updates] → Step 2 resolves current versions and Step 5 tells the agent to fix the template and say which drifted; the verified-versions table records the last verified set.
- [Server packages in the service tier change the scaffold's documented tiers] → the "shape in one breath" paragraph and Step 7's "A handler" and "A server" entries say where each goes.
- [httphealth's checks build only where probes are served, so a check wired in `internal/app` costs nothing in a one-shot command] → none; noted because it's why the example check lives in `internal/app`.

## Migration Plan

0. Order: add-vanity and the module rename (#66 to #71) have landed, so the modules live at `go.saifmahmud.name/pkg/...` and the skill uses that path everywhere it names a module: its description, introduction, templates, verified-versions table and Step 7's prose. Only the URLs that read the GitHub repository itself (Step 2's tag list and raw `.go-version`, Step 7's README links) keep `github.com/sikhlana/pkg`, and so does the install command, `npx skills add sikhlana/pkg`, which names the repository, not the module path.
1. One pull request: `skills/create-go-project/SKILL.md`, the constitution, `README.md` and `CLAUDE.md`, `docs/skills.md`, and this change archived on the same branch. No module is released.
2. After merge, outside the repository: re-point `~/.claude/skills/create-go-project` at the checkout's `skills/create-go-project`, delete `~/.ai/skills/create-go-project`, and check the skill still loads.
3. Rollback: revert the pull request and restore the hub copy from its own history.

## Review fixes

### 2026-12-04, planning review at 1b453a4

1. Drain coverage: Decision 5 said a graph test covered the 503 while draining, but task 3.3 only checked a 200. Kept the test, not a hand check: `TestServeDrains` in `cmd/serve_test.go` asserts the 503 naming `httpserver:public` while the public listener still accepts, then a clean return, and skips under `-short`. Task 3.3 and Decision 5 say so. While fixing it, the test moved from `internal/app/app_test.go` to `cmd/serve_test.go`: `cmd.ServeRunners` comes from `cmd/export_test.go`, which only `cmd`'s tests see. `app_test.go` goes, and tasks 2.3 and 2.4 drop it.
2. Fixed ports (checked first): httpserver accepts port 0 and `Server.Addr()` reports the bound port, but httphealth provides its server only under an unexported name tag. The test therefore binds every listener to `127.0.0.1:0`, reads the public address through `httpserver.NameTag("public")`, and measures readiness through the exported `*httphealth.Handler`, which shares the health server's Checker. Decision 5 says so.
3. Rename order: no decision yet; Migration Plan step 0 still covers either order.
4. The change directory is untracked; committing is Saif's call.
5. Found while checking tables: Decision 2's table had backticks in six rows, against the repo's table rule. Rewritten without them.

### 2026-12-05, proposal review at f66206f (origin/main merged)

- Root `Validate`: configvalidator calls only the outermost `Validate` per branch, so the root method would have switched off every section's own checks. It now joins `ValidateField` for each section, and the config test proves a nested CORS check still fires (Decision 5, task 3.1).
- `TestServeDrains` loads the real config through `app.Config("")` with `t.Setenv` for hosts and ports, with `log.Module`, the graph `TestServeGraph` validates (Decision 5, task 3.3).
- The rename has landed, settling the earlier item 3: the skill names `go.saifmahmud.name/pkg` everywhere but the URLs that read the GitHub repository, including its description and introduction (Migration Plan step 0, task 4.1).
- Task 1.1's verbatim copy stays uncommitted until task 1.5's grep is clean, so the private references never reach the public history; the grep matches the organisation's full module path rather than its bare name, which also matched mise's keys.
- The spec states the real prerequisites (mise, git, curl, make) and the public sources reached.
- Decision 7 says which constitution rules bind a skill's Go templates: not the library-only ones (`internal/` is allowed), the rest of the code and test standards yes.
- `Public` and `Internal` become untyped string constants; `hello.NewHandler` takes an `fx.In` struct; the proposal keeps the otelhttp middleware; stale version numbers and the duplicate post-merge steps are gone.

### 2026-12-05, apply-time verification

- Task 5.3 found the inlined make/common.mk failing in a monorepo unit: GO_RUN's GOFLAGS=-mod=mod is refused in go.work workspace mode (`go: -mod may only be set to readonly or vendor when in workspace mode`), so the unit's generate, fix, lint, build and test all failed. Per Saif's call, GO_RUN now sets GOFLAGS=-mod=readonly, the one place the inlined copy differs from the hub (Decision 2). The unit and the standalone service both pass with it. Evidence: `.scratch/2026-12-05-publish-create-go-project/findings/01-common-mk-workspace-mode.md`.

### 2026-12-05, implementation review round 1 (92b0a0c plus uncommitted changes)

1. A monorepo unit had a `Dockerfile` but no `.dockerignore`, since Step 3 had units skip the dotfiles, so `make image` from the unit's directory would send its `.envrc` and tests into the build stage. A unit now writes `.dockerignore` beside its `Dockerfile` and appends its binary and mock lines to the root `.gitignore` and `.gitattributes`, which the monorepo owns (task 8.1).
2. The README template was unmarked, so a cli-tool got the service's serve, config and Deploy text. It's now an http-service and a cli-tool template (task 8.2).
3. The config tests read defaults the caller's environment could override, and `direnv exec . make test` passes the developer's `.envrc` on: with `{{ENV}}_API_INTERNAL_PORT=8091` set, two tests failed (`.scratch/2026-12-05-publish-create-go-project/findings/02-config-tests-env-repro.txt`). An `isolate` helper unsets every key the tests assert on, each case sets its ports explicitly, and the defaults test sets the override itself to prove it's kept out (task 8.3).
4. The inlined CI headers kept the hub's "Copy to ..." sentences; dropped (task 8.4).
5. The godot `source: "TODO"` exclusion never matched, so `warn-unused` warned on every service lint run; dropped (task 8.5). The cli-tool still reports two unused rules (the defer and `_test.go` exclusions), which cover code it gains as it grows; kept.
6. The "shape in one breath" paragraph now exempts inline adapters from the Params rule, matching Decision 7 (task 8.6).

### 2026-12-05, implementation review round 2 (92b0a0c plus uncommitted changes)

1. Config-test isolation was a hand-kept list: with `{{ENV}}_API_PUBLIC_CORS_ALLOW_ORIGINS` set, the CORS case failed (`.scratch/2026-12-05-publish-create-go-project/findings/03-cors-env-repro.txt`), and `TestServeDrains` overrode only hosts and ports. A new `internal/config/configtest.Isolate` unsets every `{{ENV}}_` variable (restored by `t.Setenv`) and finds no config file; the config tests and `TestServeDrains` call it, and the config tests set a developer's port and origins first to prove they stay out. Reading `os.Environ` there carries a `//nolint:forbidigo` with its reason: it reads the environment only to keep it out (task 9.1).
2. Step 3 named a `make gowork` target no template defines. It now uses the repo's own `go.work` target when there is one (a regenerating target keeps the `use` list ordered, where `go work use` appends), otherwise `go work use`, or `go work init` with no `go.work` yet, which the 5.3 re-run found (task 9.2).
3. The unit `Makefile` comment ran make from the repo root, where direnv wouldn't load the unit's `.envrc`; it now says to run from the unit's directory (task 9.3).
4. The tree implied the cli-tool had `serve`'s tests and omitted its own. It now lists them, and the cli-tool gains `TestHelloGraph`, reading `helloRunners` through `cmd/export_test.go`, so every runner-bearing command has its graph test (task 9.4).
5. The README rows now say `make fix` runs modernize first (task 9.5).
6. `go build .` names the binary after the module path's last element, not `{{NAME}}`. Step 1 asks the user to keep the two equal and, when they don't, to use that element in the `.gitignore` binary lines (task 9.6).
7. The Dockerfile's cli-tool note now drops the ports comment with `EXPOSE` (task 9.7).

### 2026-12-05, implementation review round 3 (92b0a0c plus uncommitted changes)

1. Telemetry reads `OTEL_*` variables, which `Isolate` left in place, and `TestPublicServerAnswersProblems` didn't isolate at all: with `OTEL_TRACES_EXPORTER=bogus` set, `TestServeDrains` failed building the app (`.scratch/2026-12-05-publish-create-go-project/findings/04-round3-repros.txt`). `Isolate` now unsets every `OTEL_` variable too, every test that loads the config or runs the app's graph calls it, and `configtest.LeakDeveloperEnv`, moved there from the config tests, also sets `OTEL_TRACES_EXPORTER=bogus` before each of them isolates (task 10.1).
2. The Dockerfile's modules lived only in a BuildKit cache mount shared by the download and the offline build, so a pruned cache with a kept download layer would fail the build. Per Saif's call the download step writes them into its layer and the build reads them there; only the build cache stays a mount. A second difference from the hub, recorded in Decision 2. `make image` on the 5.1 scaffold builds, and the image runs `version` (task 10.2).
3. `Isolate`'s godoc said no config file would be found, but configloader also searches `/etc/<name>/`. Since configloader reads only the file it's given, `Isolate` now returns an empty config file that the config tests and `TestServeDrains` load, so no other file is read; the godoc and prose say what it covers (task 10.3).
4. The `skills/` rule bound gomock without saying templates run mockgen through a go.mod tool directive, which the PATH rule for this repo's modules doesn't cover. The constitution and Decision 7 now say so (task 10.4).
5. The AGENTS.md template now calls the fetch the only step with credentials, since `make vulncheck` needs network too (task 10.5).
6. `.gitignore` ignored `build/`, `dist/`, `out/` and `tmp/` at any depth, so a package such as `internal/build` was left out of commits. Per Saif's call they're anchored to the root, a third difference from the hub, recorded in Decision 2 (task 10.6).
7. The proposal's Impact now lists `docs/skills.md` (task 10.7).

8. The inlined `.dockerignore` excluded `**/dist/` and `**/build/` at any depth, so a package such as `internal/build` would also be missing from the image's build context and the image build would fail. Per Saif's call after the review cap, both are anchored to the root (`/dist/`, `/build/`), a fourth difference from the hub (task 10.8).

### 2026-12-05, Saif's changes after review

1. No umbrella package for servers: `internal/api` goes, and each server lives in a package of its own, `internal/public` and `internal/private`, holding its name, `Config` section, default port, tracing middleware, `ProvideServer` call and tests (Decision 4). The root `Config.Validate`, defaults, env names (`{{ENV}}_PUBLIC_PORT`), `serve`'s runners, `TestServeDrains`, the smoke test, the README and AGENTS.md templates and the tree follow (task 11.1).
2. The note on `tls/tlsconfig`, `url/urlmask`, `http/httpproblem` and `config/configvalue` now says the scaffold doesn't import them itself and any can be added when needed (task 11.2).
3. `internal/app` splits the graph into `InfrastructureModules()`, `DomainModules()` and `ServiceModules()`, which `Modules()` combines, for both variants (Decision 4, task 11.3).
4. No private-module or Git-credential material: the token secret, `GOPRIVATE`, `GIT_CONFIG_*`, `NO_CREDS` and the comments about them go from the Dockerfile, make includes, Makefile and `.envrc.example`, with Step 5 and Step 7 to match; Decision 3 is revised and Decision 2 lists them as differences from the hub (task 11.4).
5. configloader no longer reads `<ENV>_FILE` for every key, so the skill stops saying so; the `.envrc.example` comment and the Operator config prose say a secret is a configvalue field set to a `file:` URI, as configloader's README does (task 11.5).

## Rollup at archive

Into a new `docs/skills.md`, linked from the README's Skills section: why skills live in `skills/` and not an agent-specific directory or a plugin manifest (Decision 1), why every template is inlined (Decision 2), and why each server lives in a package of its own that declares its routes (Decision 4).

## Outcome

- Shipped in one pull request: `skills/create-go-project/SKILL.md`, the constitution's `skills/` rules and commit scope, the README's Skills section, `CLAUDE.md`'s row, `docs/skills.md`, and this change archived on the same branch. No module changed.
- Applied after add-vanity and the module rename, so the skill names `go.saifmahmud.name/pkg` throughout.
- Deviations from the reviewed plan, each Saif's call and recorded under Review fixes: the inlined templates differ from the hub in more places than "only where they name the hub" (`-mod=readonly`, the Dockerfile's layered modules, root-anchored `.gitignore` and `.dockerignore` build lines, and no private-module or Git-credential material at all); each server has its own package (`internal/public`, `internal/private`) instead of `internal/api` declaring both; and the app graph is split into `InfrastructureModules()`, `DomainModules()` and `ServiceModules()`.
- Verified by running it: an http-service and a cli-tool as standalone repositories and an http-service as a monorepo unit, each through its fix, lint, build, test, vulnerability and tidy gates, the service's smoke test and `make image`, and a local `npx skills add`. Three implementation review rounds ran, hitting the cap; every finding was fixed.
- Follow-ups outside the repository: re-point `~/.claude/skills/create-go-project` at the checkout and delete the hub copy after merge (Migration Plan); install from GitHub with `npx skills add sikhlana/pkg --skill create-go-project` to check it once merged. In the hub, `~/.ai/stack/go.md` still says one `internal/api` package owns the HTTP server, and `~/.ai/templates/gitignore/base` keeps its unanchored build lines, deliberately, for monorepos.
