# Tasks

Two tiers (design Migration Plan). Groups 1 to 4 are pull request 1, `http/httpserver` alone. Groups 5 to 9 are pull request 2 and wait for `http/httpserver/v0.6.0` to publish. httphealth is new, so it starts at 0.1.0 with no bump task. No mocked interface is involved, so there's no go generate task.

## 1. httpserver: the drain delay

- [ ] 1.1 Per design Decisions 1 and 2: `WithDrainDelay(d)` in `options.go`; `ErrNegativeDrainDelay` in `errors.go`, returned by the Provider for a negative delay; in `server.go`, `stateDraining` entered as soon as the serve context ends, then a wait of the drain delay that a listener failure ends early (the wait selects on the timer and on a signal that serve has returned, since otherwise the `<-drained` Serve reaches after `stopDrain()` reports the drain already started blocks for the whole delay), then today's `drain`, with the shutdown timeout starting after the delay. Done when `go build ./...` passes in `http/httpserver`.
- [ ] 1.2 Tests in `server_test.go` and `provider_test.go` for the spec's "Shutdown drains within the drain delay and shutdown_timeout" scenarios (the removed "Graceful shutdown bounded by shutdown_timeout" requirement's drain and timeout scenarios plus the drain-delay ones; rename existing tests' references if they cite the old name), the "Requests outlive the serve context" and "A failure while serving stops the command" scenarios split out of it (their "Requests see the serve context's values" and "One server failing stops the other" scenarios moved with them, so existing tests cover them; "Serve returns the listener's failure" may need a new assertion), (connections accepted through the delay, none without one, the existing four unchanged) and "The drain delay is developer wiring" (set at build, through a Provider decoration under `fxtest.New`, `drain_delay` in a config file failing as an unknown key, a negative delay), plus the spec's "A listener failure ends the drain delay" scenario: Serve returns the listener's failure well before the 2s delay ends. Done when `go test -run 'TestServe|TestDrain|TestProvider' -v ./...` passes.
- [ ] 1.3 README: a WithDrainDelay row in Exported Members, ErrNegativeDrainDelay in the sentinels, and the Shutdown note extended: the delay comes before the drain, the server keeps accepting through it however its context ended, including when another runner crashed at start (so a crashloop is slowed by the delay), and drain delay plus shutdown_timeout must stay under the orchestrator's grace period, which makes a preStop sleep unnecessary. Done when the rows exist and the tables pass the constitution's table rules.

## 2. httpserver: Ready and Done

- [ ] 2.1 Per design Decision 3: `Server.Ready() error` (nil only while serving, `ErrDraining` from the serve context ending until Serve returns, `ErrNotServing` otherwise) and `Server.Done() <-chan struct{}` (made at build, closed once on reaching `stateClosed`, by Serve returning or Close releasing an unserved listener), with both sentinels in `errors.go`. Done when the package builds.
- [ ] 2.2 Tests in `server_test.go` for the spec's "A server reports whether it's ready" and "A server signals when it's done" scenarios, including Ready during the delay and the drain while a request is in flight, after a listener failure, and after a drain, Done for an unserved Close, Done not firing within the delay, and Done not firing for a server built and closed without Listen. Run with `-race`. Done when `go test -race -run 'TestReady|TestDone' -v ./...` passes.
- [ ] 2.3 README: rows for Server.Ready, Server.Done, ErrNotServing and ErrDraining. Done when the rows exist and the tables pass the table rules.

## 3. httpserver: the running group

- [ ] 3.1 Per design Decision 4: `RunningGroup` and `Running{Name, Server}` in `runner.go`, and `ProvideRunner(name)` adding the server's `Running` to the group, its server param optional and a missing server failing with `ErrUnknownServer`. The godoc says only `ProvideRunner` adds to the group. Done when the package builds.
- [ ] 3.2 Tests in `runner_test.go` under `fxtest.New` for the spec's "Servers a command runs join a group" scenarios (two servers provided, one run; none run), injecting the group through an `fx.In` struct with the literal group tag, plus an httprouter-style server run through `ProvideRunner` joining it. Done when `go test -run TestRunning -v ./...` passes.
- [ ] 3.3 README: rows for RunningGroup, Running, Running.Name and Running.Server, and a With fx note that the group lists the servers the command runs, for modules like httphealth. Done when the rows exist and the tables pass the table rules.

## 4. httpserver: release and verification

- [ ] 4.1 Bump `http/httpserver/VERSION` from 0.5.0 to 0.6.0 (minor: new exports). Done when the file reads 0.6.0.
- [ ] 4.2 Run the constitution's chain in `http/httpserver`: `modernize -fix ./...`, `golangci-lint run --fix ./...` (again without `--fix` if it changed files), `go test ./...`, `govulncheck ./...`. Done when each passes.
- [ ] 4.3 Run `go test -short ./...` across every module in `go.work`. If it fails, fix and repeat 4.2 and 4.3 until both pass.

## 5. httphealth: scaffold

- [ ] 5.1 Waits for `http/httpserver/v0.6.0` to publish. Create `http/httphealth/` with a `go.mod` for `github.com/sikhlana/pkg/http/httphealth` (the go directive from `.go-version`; requiring `http/httpserver` v0.6.0, `github.com/hellofresh/health-go/v5` at its latest release, OpenTelemetry's trace API at telemetry's version, and fx and testify at the versions httpserver uses), a `VERSION` of `0.1.0`, a `README.md` with the constitution's sections, and the package laid out per the constitution: `httphealth.go` (package doc), `config.go`, `check.go`, `checker.go`, `handler.go`, `module.go`, `runner.go`, `errors.go`. Register `./http/httphealth` in `go.work` and add its row to the root README's Modules table, alphabetically. Done when `go build ./...` passes in the module and `go list -deps ./...` lists no health-go `checks` package.

## 6. httphealth: checks and the checker

- [ ] 6.1 Per design Decisions 6, 8 and 9: `CheckFunc`, `Check`, `CheckGroup`, `CheckNameTag`, `DefaultCheckTimeout` (5s), `CheckOption`, `WithCheckTimeout` and `ProvideCheck` in `check.go`, checking names with the instance-name rule (`ErrInvalidName`); `Checker` from `New(Params)` in `checker.go`, building health-go with system info, `WithMaxConcurrent(1)` and the component, registering every non-nil group check and one `httpserver:<name>` check per `Running` member backed by `Server.Ready`, each run under `context.WithTimeout` of its own timeout; the component and tracing `AsX`/`WithX` pairs in `module.go`, and `ErrNoTracerProvider` when tracing is on with no tracer provider. Done when the package builds.
- [ ] 6.2 Tests in `check_test.go` and `checker_test.go` for the spec's "Each check runs within its timeout", "Checks are added by name", "Readiness follows every server the command runs" (driving real httpserver servers through serving and a drain delay), "Component identity is developer wiring" and "Tracing of checks is opt-in" scenarios, including a check honouring its context stopping at its timeout, under `fxtest.New` with the real Module. Done when `go test -run 'TestCheck|TestChecker|TestTracing|TestComponent' -v ./...` passes.
- [ ] 6.3 README: rows for every export of this group, and With fx usage showing `ProvideCheck` from a client's ping, `WithComponentName`, `WithComponentVersion` and `WithTracing`, with a note to keep check timeouts short, since checks run one at a time and the kubelet's probe timeout bounds them all. Done when every export has a row and the tables pass the table rules.

## 7. httphealth: the handler

- [ ] 7.1 `Handler` from `NewHandler(HandlerParams)` in `handler.go`, per design Decision 5: `GET /healthz` answering 200 `OK` with no checks run, `GET /readyz` serving health-go's handler. Done when the package builds.
- [ ] 7.2 Tests in `handler_test.go` for the spec's "Liveness answers without running checks", "Readiness runs every check on each request" (status codes and the JSON body's status, failures, system and component) and "Usable without fx" scenarios, with `httptest`. Done when `go test -run TestHandler -v ./...` passes.
- [ ] 7.3 README: rows for Handler and NewHandler, and Standalone usage (a Checker and Handler mounted on a server built without fx, as an `Example` test). Done when the Example passes and the tables pass the table rules.

## 8. httphealth: the server, the Module and the runner

- [ ] 8.1 Per design Decisions 5 and 7: `Config` embedding `httpserver.Config` with `mapstructure:",squash"` in `config.go`; `Module` (fx name `httphealth`) providing the Checker, the Handler and the server, built through `httpserver.NewProvider` constructed on the spot with `WithName("httphealth")`, not the graph's Provider; `ProvideRunner()` and `DefaultRunnerName` (`httphealth`) in `runner.go`, binding in OnStart, closing in OnStop, and serving on a context that ends only once the runner's context has ended and every `Running` member is done. Done when the package builds.
- [ ] 8.2 Tests in `module_test.go`, `runner_test.go` and `httphealth_test.go` for the spec's "The health server is the module's own" (including a root Provider decoration not reaching it), "The health server runs only where a command opts in" and "The health server stops last" scenarios, the last through `kernelrun.Run` with an httpserver server built with a drain delay, asserting `/readyz` answers 503 during the delay and the health runner returns after the other server's Done. Servers bind `127.0.0.1:0`. Run with `-race`. Done when `go test -race -run 'TestModule|TestRunner|TestRun' -v ./...` passes.
- [ ] 8.3 README: the Configuration table (the embedded httpserver fields, pointing to httpserver's README), rows for Config, Module, ProvideRunner and DefaultRunnerName, and With fx usage listing the Module, a Config, ProvideRunner in the serving command, and the httpserver drain delay set through a Provider decoration, noting that ProvideMiddleware can't target the health server. Done when every export has a row and the tables pass the table rules.

## 9. Docs and verification

- [ ] 9.1 `docs/http.md`: a "Health probes and drain" section from design Decisions 1, 4, 5 and 7, saying that on Kubernetes the drain delay, not readiness, closes the refused-connection gap (a terminating pod's endpoint is marked not ready by deletion itself), so the delay mustn't be dropped, and a link to it from the page's opening paragraph. Done when the section exists and its links resolve.
- [ ] 9.2 Run the constitution's chain in `http/httphealth`: `modernize -fix ./...`, `golangci-lint run --fix ./...` (again without `--fix` if it changed files), `go test ./...`, `govulncheck ./...`. Done when each passes.
- [ ] 9.3 Run `go test -short ./...` across every module in `go.work`. If it fails, fix and repeat 9.2 and 9.3 until both pass.

## Workflow follow-up

- Pull request 1 carries groups 1 to 4; pull request 2 carries groups 5 to 9 and archives this change on the same branch, recording in design.md what actually happened.
- After publishing, replace the create-go-project skill's `internal/health` with httphealth.
