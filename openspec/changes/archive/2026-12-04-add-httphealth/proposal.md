## Why

An app built on these modules has no liveness or readiness probes: every service hand-writes a health handler (the create-go-project scaffold's answers 204 to both) whose readiness knows nothing about the app's dependencies or its own servers. Shutdown has a gap too: a server stops accepting connections the moment its runner's context ends, so a load balancer still routing to a terminating pod gets refused connections until the endpoint change propagates. The earlier library's `healthcheck` solved the probes on health-go, but it couldn't see its servers' lifecycles. This change ports it as `http/httphealth` and gives httpserver the lifecycle hooks readiness needs.

## What Changes

- `http/httpserver`:
  - A drain delay, set per server as developer wiring (an Option, as the TLS reload interval is): once a server's context ends it keeps accepting connections for the delay before it drains. A zero delay, the default, keeps today's behaviour.
  - A server reports whether it's ready: only while serving, not before Serve takes its listener and not once its context has ended, each case with its own sentinel.
  - A server reports when it's done: a signal that fires once Serve has returned or Close has released its listener.
  - Every server a command runs through `ProvideRunner` joins an exported group with its name, so another module can watch the servers the command runs, and only those.
- New module `http/httphealth` (`github.com/sikhlana/pkg/http/httphealth`), starting at 0.1.0, ported from the earlier library's `healthcheck`:
  - `/healthz` (liveness) answers 200 whenever the server answers, running no checks; `/readyz` (readiness) runs every check on each request through hellofresh/health-go, answering 200 when all pass and 503 when any fails or times out, with health-go's JSON body (status, timestamp, failures by check name, system info, component name and version).
  - Checks: `ProvideCheck(name, constructor, WithCheckTimeout(d))` adds a named check to a group, 5s timeout by default, a nil check left out. Each server the command runs adds a built-in check backed by its readiness, so readiness fails while the app starts and for the whole drain.
  - Its own server, built from its own Config (an embedded httpserver Config) through httpserver's Provider constructed directly, not the app's Provider: app-wide decorations don't reach it and it's never in the group it watches.
  - A runner that keeps the health server answering after its context ends, until every watched server is done, then drains it: probes see 503 through the whole drain, not a refused connection.
  - Component name and version, and opt-in tracing of the checks through an injected tracer provider, as developer wiring.
  - The dedicated server is opt-in: listing the Module builds nothing and needs no Config until a command lists `ProvideRunner`.
  - Probes on the app's own servers: the handler answers relative to where it's mounted, and exports liveness and readiness as plain handlers for exact paths. Mounting needs no health server, and every place the probes are served shares one checker.
- `http/httprouter`:
  - `Mount(prefix, handler)`: a handler that serves a net/http handler under a prefix, stripping it, listed with a server's other handlers. The prefix is required and well formed, so a mount can't take over the router's unknown-path handling; anything else fails the build with `ErrInvalidPrefix`.
  - `RegisterFunc`: a function registering routes, usable as a handler.
  - Routes stay private to each server's declaration: httphealth exports no way to add routes to a router from outside it.
- Left out of the port: the earlier library's `<module>/health` subpackages (`WithHealthCheck`), since a module doesn't import a sibling to integrate with it and the app wires `ProvideCheck` itself; and Datadog tracing, which an injected OpenTelemetry tracer provider replaces.

## Capabilities

### New Capabilities

- `httphealth`: liveness and readiness probes on a dedicated server; readiness built from the app's checks and the lifecycle of every server the command runs; the health server answering until the other servers have drained.

### Modified Capabilities

- `httpserver`: a per-server drain delay before shutdown, a readiness and a done signal on each server, and a group of the servers a command runs.
- `httprouter`: a net/http handler mounted under a required prefix, and a function usable as a handler.

## Impact

- **`http/httpserver`:** exported API grows: `WithDrainDelay`, `Server.Ready`, `Server.Done`, sentinels for not serving and draining, and the running-servers group constant and its member type. Internals: a draining state between serving and shutdown, and `ProvideRunner` contributes to the group. Existing behaviour is unchanged with no drain delay. Minor bump.
- **`http/httphealth` (new module):** all of its exported API is new. Exposure shape: singleton, a `Module` providing the health checker and the health server, with a `Config` (the server's listen settings) and a runner opted in to through `ProvideRunner` under `DefaultRunnerName`, and a check group with its `ProvideCheck` helper. It's a layer over httpserver and imports it, and imports neither httprouter nor Echo; its handler also exports liveness and readiness as plain handlers.
- **`http/httprouter`:** exported API grows: `Mount`, `RegisterFunc` and `ErrInvalidPrefix`. Internals unchanged; its servers already join the running group through `httpserver.ProvideRunner`. Minor bump. It doesn't need httpserver v0.6.0.
- **New dependency:** `github.com/hellofresh/health-go/v5`, in httphealth alone.
- **Docs and repo files:** `docs/http.md` (health probes and drain), `README.md` (a Modules row), `go.work` (`use ./http/httphealth`).
- **Release:** two tiers. httpserver publishes first (done, #64); httphealth then requires its published version, and httprouter's additions ship in the same pull request, since neither module requires the other.
