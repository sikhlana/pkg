# The layout of a pkg new scaffold

The shape, in one breath: `main.go` hands `cli.Main` the command tree; `cmd/` is wiring only (each command picks
the runners its app runs); `internal/app` builds the one `kernel.App` whose shared graph has three tiers, each its own
function (`InfrastructureModules`, `DomainModules`, `ServiceModules`); each server lives in a package of its own
(`internal/public`, `internal/private`) that declares it with `httprouter.ProvideServer`, from a Spec holding its
operator Config beside its developer Settings (the drain delay among them), listing every handler it serves; probes
come from `httphealth`, which follows the servers a command runs; `Config` holds only operator-tunable values, loaded
and validated by `configloader` at startup; every named constructor provided to fx takes one `Params` struct
embedding `fx.In`, while inline adapters (hello's one-line `Greeter` binding) are exempt; run loops are opt-in per
command; tests are white-box through `export_test.go`, assert with testify, mock with gomock.

The tree (http-service; the cli-tool has `cmd/` `root.go hello.go export_test.go hello_test.go`,
`internal/hello/` `runner.go module.go export_test.go runner_test.go`, and no servers or `internal/config`):

```text
.go-version  mise.toml  .golangci.yml  .envrc.example  Dockerfile  Makefile  make/  .github/  README.md
AGENTS.md  CLAUDE.md -> AGENTS.md  .editorconfig  .gitattributes  .gitignore  .dockerignore
go.mod  main.go
cmd/                root.go  serve.go  export_test.go  serve_test.go
internal/app/       app.go                   one kernel.App, a function per tier, and the probes
internal/config/    config.go  defaults.go  errors.go  module.go  config_test.go  configtest/configtest.go
internal/public/    the public server, its settings and its routes: module.go + tests
internal/private/   the private server, its settings and its routes: module.go + tests
internal/greeting/  domain example (no HTTP), with a readiness check
internal/hello/     service example: a handler the public server lists, consumes greeting through an interface
```

`greeting` and `hello` are a worked example of the tiers, a consumer-declared interface and a gomock test. Keep them
until the first real domain module replaces them, then delete both (and their lines in `internal/app/app.go`).

## Extending

Read a module's recipe with `pkg docs <module> [topic]` before using an export the scaffold doesn't; it prints the
README at the version the project pins. Never guess an API.

- **A domain module**: `internal/<name>/` with `module.go` (fx only: `fx.Module("<name>", ...)`), its constructor
  taking one `Params` struct with `fx.In` (lifecycle field named `Lifecycle`), its own `Config` in `config.go` if
  operators tune it, added as a field of `internal/config.Config` and to `Config.Validate`'s `ValidateField` list,
  and listed in `DomainModules()`.
- **A handler**: a package exporting a constructor that takes one `fx.In` Params struct and returns an
  `httprouter.Handler`, whose `Register(g *echo.Group)` adds its routes. List the constructor in the
  `httprouter.ProvideServer` call of the server package that serves it (`internal/public/module.go` for the public
  server), and list the handler package's own `Module` (its bindings) in `ServiceModules()`. Bind with `c.Bind`,
  validate with `c.Validate` and answer with `httpnegotiation.Respond`.
- **A server**: a package of its own, as `internal/public` is: a `Name`, `DefaultPort` and `DrainDelay` constant, a
  `Config` embedding `httprouter.Config` (squashed) as a field of `internal/config.Config`, with a default in
  `defaults.go`, its key in `Config.Validate`'s `ValidateField` list and its port in the shared-port check, its
  `httprouter.ProvideServer` call with a constructor returning its `httprouter.Spec` (the Config beside the Settings
  that carry its drain delay), and its tests; set `PublicEndpoint: true` in its default when it faces clients you
  don't control. List its `Module` in `ServiceModules()` and its `httpserver.ProvideRunner(Name)` in the commands that
  serve it.
- **A command**: a file in `cmd/` added to `Root`. Make it with `k.CommandFrom(&cobra.Command{...}, runners...)`, or
  with `k.Command(use, short, runners...)`, as `serve` does, when a use line and a short description are enough. Write
  one by hand only when its options depend on its arguments or flags, as the cli-tool's `hello` does, and call `k.Run`
  from its `RunE`, never `kernelrun.Run` or fx directly: that loses the kernel's logging flags, logger, config loading
  and failure reporting. Give every runner-bearing command the graph test, reading its runners from the function the
  command uses, as `TestServeGraph` reads `serveRunners` and the cli-tool's `TestHelloGraph` reads `helloRunners`.
- **A one-shot command or a background loop**: a runner in the owning package's `runner.go` with a
  `DefaultRunnerName` constant and its own `ProvideRunner()`; the command lists it. Work that only succeeds by
  finishing, such as an import, registers with `kernelrun.ProvideOneShot(name, constructor)`, so a signal that stops
  it first fails the command with the signal's exit code. A loop registers with `kernelrun.ProvideRunner`, so a
  signal stops it cleanly; it prepares in OnStart, serves in the runner until its context ends, releases in OnStop.
  Build its hooks with `fx.StartStopHook`, `fx.StartHook` or `fx.StopHook`, never an `fx.Hook` struct, so fx's log
  lines name them. Never start goroutines from `fx.Invoke`, and never use `fx.Shutdowner`: return from the runner.
- **Request id**: an `httpserver.ProvideMiddleware` per server: keep a well-formed incoming `X-Request-Id`, else mint
  a UUIDv7; carry it on `context.Context`.
- **Operator config for a cli-tool**: copy the http-service's `internal/config` pattern (with only the sections the
  tool needs) and set `kernel.Options.Config`.
- **A new "use X, not Y" rule**: add it to `forbidigo` in `.golangci.yml` with a message naming X.
