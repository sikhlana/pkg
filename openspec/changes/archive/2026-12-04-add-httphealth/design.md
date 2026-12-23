## Context

See proposal.md for why. The source is the earlier library's `healthcheck`: a health-go `HealthCheck` fed by the `healthcheck:check` group, a stdlib `Handler` serving `/healthz` and `/readyz`, and a server provided through that library's `server.ProvideServer` and run by `ProvideRunner()`. It couldn't see its sibling servers' lifecycles.

Shutdown today, per server: kernelrun cancels every runner's context at once when the caller's context ends or the first runner returns (`kernelrun/kernelrun.go`, `runAll`). httpserver's `Serve` registers `context.AfterFunc(ctx, drain)`, so the drain, `http.Server.Shutdown`, starts the moment the context ends, and new connections are refused straight away. OnStop hooks run only after every runner has returned. `Server` already has a state machine: built, listening, serving, closed.

Per-build developer settings reach fx-built servers through a decoration of the Provider (`WithTLSReloadInterval` is the precedent), and httprouter's servers go through `httpserver.ProvideServer` and `ProvideRunner`, so anything added there reaches routers too.

## Goals / Non-Goals

**Goals:**

- Readiness that fails until every server the command runs is serving, and from the moment they start draining, with no per-app wiring beyond listing the module.
- A drain window in which a server keeps accepting while the platform stops routing to it, owned by httpserver.
- Probes answered, as 503, for the whole drain, never refused while another server still serves.
- The earlier library's probe behaviour and response kept, so dashboards and probe configs carry over.

**Non-Goals:**

- A drain hook in kernelrun (a stopping signal and grace before runners are cancelled).
- Caching or background refresh of check results.
- RFC 9457 problem bodies on `/readyz`.
- Checks shipped by other modules (`<module>/health` subpackages).
- A startup probe distinct from readiness.

## Decisions

### 1. Drain is httpserver's, a delay inside Serve

When a serving server's context ends, it moves to a draining state at once, keeps accepting for its drain delay, then runs today's drain. The shutdown timeout starts after the delay. A listener failure during the delay ends the wait, so a broken server doesn't sit out its delay: the wait selects on the timer and on a signal that serve has returned, since Serve otherwise blocks on the drain's result for the rest of the delay.

Alternatives:
- A kernelrun grace period: a stopping signal fired when the caller's context ends, with runners cancelled only after a grace. Rejected: it touches every runner (queue consumers have no reason to wait), and the platform concern is HTTP endpoint propagation.
- Flipping readiness in an OnStop hook. Rejected: kernelrun runs OnStop after every runner has returned, by which time the servers have already stopped accepting.
- A `lifecycle.preStop.sleep` in the pod spec alone. It works on Kubernetes, but readiness can't report the drain, and every deployment repeats it. With the delay in httpserver, deployments need no preStop.

### 2. The delay is developer wiring, an Option

`WithDrainDelay(d time.Duration) Option`, set under fx through a decoration of the Provider, as the TLS reload interval is. The constitution's rule decides it: a borderline knob starts as wiring, since promoting it to Config later is cheap and demoting isn't. A negative delay fails the build with `ErrNegativeDrainDelay`. Zero, the default, keeps today's behaviour, so no existing server changes.

### 3. Ready and Done ride on the existing state machine

A `stateDraining` sits between serving and closed. `Server.Ready() error` returns nil only in `stateServing`, `ErrDraining` in `stateDraining`, and `ErrNotServing` in built, listening and closed. It takes the server's mutex, which no request path holds, so a probe never waits on traffic.

`Server.Done() <-chan struct{}` returns a channel made at build and closed, once, on the move to `stateClosed`, whether Serve returned or Close released an unserved listener. Close's contract is unchanged: it does nothing outside `stateListening`, so a server that never bound never signals. No caller hits that case, since a failed start means no runner runs.

Alternative: a callback hook (`OnDrain func()`) passed at build. Rejected: it's an Option a decoration would have to thread through for every server, and the watcher would have to own the state. Polling a method and selecting on a channel keeps the server the single source of truth.

### 4. ProvideRunner adds the server to a running group

`RunningGroup = group:"httpserver:running"`, with members of type `Running{Name string; Server *Server}`. `ProvideRunner(name)` adds an `fx.Provide` that takes the server by `NameTag(name)` and returns its `Running`, tagged into the group. dig builds group members only when something injects the group, so a command without httphealth pays nothing, and only servers a command runs join, so a `migrate` command's readiness never waits on an API server it doesn't serve.

The constitution says a new group ships a `ProvideX` helper. This group deliberately has none: its only producer is `ProvideRunner`, because a server added without being run would hold readiness down forever. The godoc says so. The member's server param is optional, as the runner's is, and a missing server returns `ErrUnknownServer`, so the error is the same whichever constructor dig runs first.

### 5. httphealth is a singleton with its own server, outside the app's Provider

- `New(Params) (*Checker, error)`: a health-go `*health.Health` built with the earlier library's options (system info, `WithMaxConcurrent(1)`, component), registering each check from the `httphealth:check` group. `Checker.Follow(running ...httpserver.Running) error` registers one `httpserver:<name>` check per server, through health-go's `Register`. Under fx the Checker doesn't take the running group, which would close a cycle when the probes are mounted on a server the command runs (Decision 10): the Module provides a private holder with no dependencies, an `fx.Invoke` takes the holder and the group and stores the group in it, and the Module's Checker constructor takes the holder and calls `Follow` once, on the first readiness request, through a `sync.Once`. The invoke never builds the Checker, so a command that serves no probes builds neither it nor its check constructors.
- `NewHandler(HandlerParams) *Handler`: an `http.ServeMux` with `GET /healthz` (200, `OK`) and `GET /readyz` (health-go's handler), plus `Handler.Liveness()` and `Handler.Readiness()` returning each probe as a plain `http.Handler` (Decision 10).
- The server: provided by the Module but built only when `ProvideRunner` injects it, so a command that doesn't run it never builds it and needs no `Config`. It's built from `Config`, which embeds `httpserver.Config` with `mapstructure:",squash"` as httprouter's does (the earlier library nested it under `http`; this repo squashes), through `httpserver.NewProvider(httpserver.ProviderParams{Logger: p.Logger})` constructed on the spot, with `WithName("httphealth")`. It isn't the graph's `httpserver.Provider`, so no app-wide decoration reaches it: no otelhttp span for every kubelet probe, and no app middleware that might reject a probe. It isn't provided through `httpserver.ProvideServer`, so `ProvideMiddleware("httphealth", ...)` fails with `ErrUnknownServer`, and it never joins the running group.
- `ProvideRunner()` registers the kernelrun runner `DefaultRunnerName` (`httphealth`): Listen in OnStart, Close in OnStop, and the runner of Decision 7.

httphealth imports httpserver as a layer over it, the constitution's exception, as httprouter does. It doesn't import httprouter or Echo.

### 6. health-go, as in the earlier library

`github.com/hellofresh/health-go/v5` aggregates the checks, enforces timeouts, renders the JSON body, and traces when given a tracer provider. It beats hand-rolled code because it's the shape the earlier library's consumers already probe and parse, and the timeout, concurrency limit and body are already tested there. Its root package imports only OpenTelemetry's trace API; the database drivers in its `go.mod` belong to its `checks/` subpackages, which httphealth doesn't import, so they reach go.sum but not the build. Its default tracer provider is a no-op, not OpenTelemetry's global one.

Kept from the earlier library: `WithMaxConcurrent(1)`, system info on, a 5s default timeout per check (`DefaultCheckTimeout`, overriding health-go's 2s). health-go's own timeout abandons a check without cancelling its context, so each registered check runs under `context.WithTimeout` of its own timeout, and a check that honours its context stops rather than running on until the request ends.

The body is health-go's JSON, not an RFC 9457 problem: probes and dashboards read the earlier library's shape, and a probe body has no client to hand a problem to.

### 7. The health runner stops last

```
runner(ctx):
    serveCtx, stop := context.WithCancel(context.WithoutCancel(ctx))
    go: <-ctx.Done(); wait for every Running member's Done(); stop()
    return server.Serve(serveCtx)
```

The health server has no drain delay: by the time it drains, nothing else is serving. The wait is bounded by the other servers' drain delays plus shutdown timeouts. A health server that fails while serving returns, and kernelrun stops the rest, as for any server.

The constitution has a loop serve "until the runner's context is cancelled". This runner serves past cancellation, until its siblings are done, which still lies within the runner phase, so OnStop and kernelrun's stop timeout are unaffected. The README and godoc say so.

Alternative: serving until the process exits. Rejected: it breaks the OnStart and OnStop pairing, and leaks a bound listener and a goroutine across in-process `kernelrun.Run` tests.

### 8. Checks: the earlier library's helper, names under the instance-name rule

`ProvideCheck(name, constructor, opts ...CheckOption)` provides the constructor's `CheckFunc` under `CheckNameTag(name)` (`name:"httphealth:check:<name>"`) and wraps it into a `Check{Name, Timeout, CheckFunc}` in `CheckGroup` (`group:"httphealth:check"`). A nil `CheckFunc` is skipped. A name provided twice fails startup with fx's duplicate-tag error, which names the tag, and therefore the check. Check names follow the instance-name rule (`ErrInvalidName`), so the built-in `httpserver:<name>` checks can't collide with an app's.

The earlier library's `<module>/health` subpackages aren't ported: a module doesn't import a sibling to integrate with it. A module exposes its ping, and the app wires `ProvideCheck("db", func(c *Client) httphealth.CheckFunc { return c.Ping })`.

### 9. Component and tracing: developer wiring with AsX/WithX pairs

`AsComponentName`/`WithComponentName` and `AsComponentVersion`/`WithComponentVersion`, both optional, empty when unset (the earlier library required them). `AsTracing`/`WithTracing(enabled ...bool)` opts in. With tracing on, the module passes the graph's `trace.TracerProvider` to health-go. On with none in the graph fails startup with `ErrNoTracerProvider`, rather than silently tracing nothing.

### 10. Probes on the app's servers: httprouter.Mount, listed by the app

Apps can serve the probes from their own routers as well as, or instead of, the dedicated server. httprouter's routes stay private to each server's `ProvideServer` (docs/http.md, "Handlers are private to their server"), so httphealth doesn't offer a `ProvideHandler(server, prefix)` that injects routes from outside. That would bring back the earlier library's route injection, which add-httprouter rejected because routes spread across modules and a mistyped server name contributes to a server that doesn't exist. It would also make httphealth import httprouter, and with it Echo, httpnegotiation, httpvalidation and httpproblem: a sibling import only to integrate, against the constitution.

Instead, httprouter gains two generic pieces, and the app lists the probes in each server's declaration:

- `Mount(prefix string, h http.Handler) Handler` registers `g.Any(prefix+"/*", ...)` with `http.StripPrefix(prefix, h)`, so the mounted handler sees paths relative to the prefix. The span's route is `<prefix>/*`, low-cardinality. It's not health-specific: pprof or a metrics handler mount the same way.
- `RegisterFunc func(g *echo.Group)`, implementing `Handler` by calling itself from `Register`, as `http.HandlerFunc` adapts a function through `ServeHTTP`. It's named for the interface's method, not `HandlerFunc`: in an Echo layer `echo.HandlerFunc` is a request handler, and the root-probe recipe puts this adapter next to `echo.WrapHandler`.

The prefix must be non-empty, start with `/` and not end with `/`. A generic `http.Handler` doesn't say which paths it serves, so a mount can only be a wildcard, and at the root `/*` would take every unknown path from the router: net/http's plain-text 404 instead of the router's problem, and a span named `GET /*` for every stray request. An invalid prefix panics in `Register` with `ErrInvalidPrefix`, which the router's existing recovery wraps with `%w` into `ErrRouteRegistration`, so the build fails matching both. Probes at a router's root use `Handler.Liveness()` and `Handler.Readiness()` at exact paths through `RegisterFunc` and `echo.WrapHandler`, about three lines.

Mounted on a server the command runs, readiness needs no special case: that server is in the running group, so `/readyz` answers 503 through its drain delay, then the server stops accepting. That server depends on the Handler, the Handler on the Checker, and the group on that server, so the Checker can't take the group when it's built: the Module's invoke stores the group in a private holder that depends on nothing, and the Checker follows it through `Checker.Follow` on its first readiness request. Every invoke has run before the app starts, so the group is complete by the first probe, and the invoke never builds the Checker, so a command that serves no probes builds neither it nor the `ProvideCheck` constructors. The stop-last logic is the dedicated server's alone. Every place the probes are served shares the singleton `Checker`.

What the app's server brings with it, which the README spells out: its httpserver middleware runs on the probes (auth would 401 the kubelet, otelhttp spans every probe), router middleware too, and the router's context timeout (2.5s by default) cancels checks through the request context, which reads as 503. `/readyz` reports check errors and system info, so it belongs on an internal server, not a public one.

Alternatives:
- An exported httprouter handler group with an unknown-server check, as `httpserver.ProvideMiddleware` has. Rejected: it reverses the private-routes decision for one use case.
- An httprouter route adapter taking exact method and path pairs, so an empty prefix could work through one API. Rejected: more surface for what `RegisterFunc` already covers.

## Risks / Trade-offs

- [Drain delay plus shutdown timeout exceeds the orchestrator's grace period, so the process is SIGKILLed mid-drain] → the httpserver README states the sum must stay under `terminationGracePeriodSeconds`; nothing can check it in code.
- [`WithMaxConcurrent(1)` and health-go's mutex serialise checks and probes, so slow checks add up and can exceed the kubelet's probe timeout] → kept from the earlier library by choice; the README tells apps to keep check timeouts short and set `timeoutSeconds` accordingly. A timed-out probe counts as not ready, the same outcome as a 503.
- [The state change in `Serve` regresses shutdown] → the existing shutdown scenarios stay in the spec; tests cover the delay, a listener failure during the delay, and the drain's timeout with a delay.
- [System info and check errors in the body expose runtime figures and hostnames] → the dedicated health port is internal; kept from the earlier library. Mounted on an app router, the README recommends an internal server, never a public one.
- [Probes mounted on an app router pass through its middleware and context timeout] → the README lists what runs; the dedicated server avoids all of it.
- [health-go's go.mod pulls many driver modules into go.sum] → they're never built or linked; govulncheck scans only reachable code.

## Migration Plan

1. PR 1, httpserver: drain delay, draining state, `Ready`, `Done`, the running group. 0.5.0 to 0.6.0 (new exports). Merge; CI tags `http/httpserver/v0.6.0`.
2. PR 2, httphealth and httprouter: the new module at 0.1.0, requiring httpserver v0.6.0, plus docs, root README and go.work; httprouter's `Mount`, `RegisterFunc` and `ErrInvalidPrefix`, 0.7.0 to 0.8.0; and this change archived on the same branch. The two modules don't require each other, so they share a tier: httphealth's tests mount its handler with `http.StripPrefix` on an httpserver server rather than through httprouter, since CI builds with `GOWORK=off` against published versions and `Mount` isn't published yet.
3. No rollback concern: with no drain delay and no httphealth listed, every existing app behaves as before.
4. Outside the repo: the create-go-project skill's `internal/health` and its 204 probes can be replaced by httphealth once it's published.

## Rollup at archive

Into `docs/http.md`, a "Health probes and drain" section: why drain is httpserver's and not kernelrun's or an OnStop hook's (Decision 1), why the health server bypasses the app's Provider (Decision 5), why it stops last (Decision 7), why the running group has no `ProvideX` (Decision 4), and why probes on an app's router go through `httprouter.Mount` listed by the app, with a required prefix (Decision 10). It also says that on Kubernetes the drain delay, not readiness, closes the refused-connection gap: a terminating pod's EndpointSlice endpoint is set `ready: false` by the deletion itself, whatever its probe says, so the 503 during the drain only reaches the `serving` condition, load balancers that poll readiness, and anyone watching. Nobody should drop the delay thinking readiness covers it.

## Review fixes

From the review of the planning artifacts against main at 01ae36c:

1. The done-signal requirement implied Close fires Done on a server that never bound. Reworded: an unserved server signals once Close has released its listener, a never-bound one never does; Close's contract is unchanged. Added the scenario "Not done when never bound" and the case to task 2.2; Decision 3 says so.
2. A listener failure during the drain delay had no scenario. Added "A listener failure ends the drain delay" to the shutdown requirement (now "Shutdown drains within the drain delay and shutdown_timeout", see item 7); task 1.1 and Decision 1 say the wait must also select on serve returning.
4. A server sits out its drain delay however its context ended, a crash elsewhere at start included, which slows a crashloop by the delay. Harmless and left as is; task 1.3's Shutdown note says so.
5. On Kubernetes, endpoint removal follows pod deletion, not readiness (checked against the Kubernetes tutorial on pods and endpoint termination: terminating endpoints always have `ready: false`). The rollup above and task 10.1 now say the delay, not readiness, is the fix there.

7. `openspec validate --strict` failed on the shutdown requirement, already 682 characters in the main spec. Split at Saif's request: "Requests outlive the serve context" and "A failure while serving stops the command" are added as requirements of their own, and task 1.2 covers them. On re-check, the scenarios "Requests see the serve context's values" and "One server failing stops the other" moved from the modified requirement to those two, since their behaviour lives there now; the first replaced the new request-context scenario, which said the same thing, and the second sits beside "Serve returns the listener's failure", which alone doesn't check that the other runners stop. OpenSpec refuses that move inside a MODIFIED block (a MODIFIED requirement must keep every scenario the current spec has, and archive won't drop them), and rejects a requirement both REMOVED and ADDED under one name. So "Graceful shutdown bounded by shutdown_timeout" is REMOVED, with its reason and migration, and its drain and timeout behaviour is ADDED as "Shutdown drains within the drain delay and shutdown_timeout", with "Draining finishes in time", "Draining runs out of time" and the three drain-delay scenarios.

Noted without change: a listener failure leaves the state serving until Serve's deferred cleanup runs, so Ready can report nil for a moment before Serve returns; the spec asserts only after Serve returns, and no guard is added.

### Review fixes (Decision 10 planning)

From the review of the Decision 10 planning edits on feat/httphealth at 4d44ca8:

- Bare prefix: `Mount("/health", h)` registers `/health/*`, which doesn't match `GET /health`. Checked through httprouter's real router (.scratch/2026-12-04-echo-bare-prefix/runs/): `/health` and `/health/` get the router's 404 problem, `/health/healthz` reaches the handler as `/healthz`. Added the scenario "The bare prefix" to "A net/http handler mounts under a prefix", the case to task 9.2's tests and a line to 9.3's README note.
- Naming: the function adapter was `HandlerFunc`, which in an Echo layer reads as a request handler (`echo.HandlerFunc` is `func(*echo.Context) error`), beside `echo.WrapHandler` in the root-probe recipe. Renamed `RegisterFunc`, after `Handler.Register`, at Saif's confirmation, across Decision 10, the proposal and tasks 8.3 and 9.1 to 9.3 (test filter `TestRegisterFunc`). The httprouter spec names no type and is unchanged.
- Branch: the review asked to move the edits off feat/httphealth as cut before #64. Not acted on: feat/httphealth is at 4d44ca8, origin/main itself, #64 included.

### Code review fixes (httpserver)

From the review of groups 1 to 4, uncommitted on feat/add-httphealth over 38f87df:

1. "http server draining" was logged inside `drain`, so after the drain delay, leaving the delay silent while readiness already failed. It's now logged at Info in the serve context's AfterFunc, as the state moves to draining, with `slog.Duration("drain_delay", ...)`, and `drain` no longer logs it. The README's Logging paragraph says so; `TestLogsDrainingWhenTheContextEnds` checks the record arrives within the first second of a 2s delay with `drain_delay` 2s, and `TestLogsTheLifecycle` checks `drain_delay` 0s.
2. `TestReadyThroughTheDrain` waited on `entered` bare, so a refused second connection hung until go test's timeout, and it didn't release the handler on an early failure. It now waits through `waitEntered` (5s, then `require.FailNow`) and releases through a `sync.OnceFunc` registered with `t.Cleanup`.
3. `TestDrainDelayKeepsAccepting` took its start time after `cancel()`, so the elapsed time it compared with the delay could read short. It's taken before `cancel()`.
4. Serve's godoc had a line of about 170 characters. Reflowed to 120 columns, and "ends it" now reads "ends the delay early".
5. Task 1.2 carried a stray planning fragment mid-sentence. Removed.

### Implementation fixes (httphealth)

Found while applying groups 5 to 8 on feat/httphealth over 37289d4:

- Dependency cycle when mounting: with `New` taking the running group, probes mounted on a server the command runs closed a cycle (server → Handler → Checker → group → server), and dig overflowed the stack (`fatal error: stack overflow`) rather than reporting it, in the tests for "Probes on a server the command runs" and "Alongside the health server". `Params` no longer has `Running`; `Checker.Follow` registers the server checks through health-go's `Register`, called by an `fx.Invoke` in the Module and by a standalone app itself. Decisions 5 and 10 and tasks 6.1 and 7.3 say so. No spec change.
- Eager build, from the review of groups 5 to 10 at 94fe948: the cycle fix's invoke took the `*Checker`, so any command listing the Module built the Checker, every `ProvideCheck` constructor and everything they take, even a `migrate` command serving no probes. Reproduced in .scratch/2026-12-04-httphealth-eager/ (scripts/probe/main.go, runs/): "err=<nil> db_client_built=1" with no runner and nothing mounted. Fixed with a private holder, `*followed`, that depends on nothing: the invoke, `collect`, takes the holder and the running group and stores the group; the Module's Checker constructor, `newChecker`, takes the holder; and the Checker calls `Follow` once, on its first readiness request, through a `sync.Once` in the handler `Readiness` returns, which `/readyz` also uses. A failure to follow, which only a repeated name could cause, answers 500. No cycle remains (holder ← Checker ← Handler ← mounted server ← group ← invoke). New tests `TestModuleBuildsNoCheckWhereNothingServesTheProbes` and `TestModuleBuildsNoCheckWhereAServerRunsWithoutTheProbes` failed before the fix and pass after it; the scenario "No check built where the probes aren't served" joins "Checks are added by name". Decisions 5 and 10, ProvideCheck's godoc, the README's Module row and docs/http.md say so.

## Outcome

- Shipped in two pull requests, as the Migration Plan says: #64 (httpserver 0.6.0: drain delay, `Ready`, `Done`, the running group) and the pull request archiving this change (httphealth 0.1.0, httprouter 0.8.0, docs).
- Deviations: health-go records a failed check's error as an `exception` event on its span without setting the span's status, so the tracing test asserts the event; the spec asks only that the span record the error. httphealth requires OpenTelemetry at telemetry's v1.47.0, though `go mod tidy` reached for v1.48.0 and health-go needs only v1.35.0. The router's "Mount on several servers" test and httpserver's running-group tests run under `kernelrun.Run`, not `fxtest.New`, since their servers have to serve.
- Follow-ups: replace the create-go-project skill's `internal/health` with httphealth. tls/tlsconfig's `TestEndToEnd` failed once in 60 runs during the sweep, on code this change doesn't touch; not investigated.
