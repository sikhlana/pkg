# http/httphealth

Liveness and readiness probes for an fx app. Readiness runs the app's own checks and follows every [http/httpserver](../httpserver/README.md) server the command runs, so it fails until they serve and from the moment they start draining; the probes answer on a dedicated health server that keeps answering until the app's other servers have drained, and can be mounted on the app's own routers too.

## Configuration

The health server's Config is an httpserver Config, squashed so its keys sit directly in the module's section, and validated as httpserver validates a server's, each problem under its key. It's read only in a command that runs the health server.

| Field | Type | Description |
|-------|------|-------------|
| host | string | The address to listen on. See [http/httpserver](../httpserver/README.md#configuration). |
| port | int | The TCP port. Set it explicitly: 0 picks a free port. |
| shutdown_timeout | duration | As for any httpserver server. |
| tls | tlsconfig.ServerConfig | As for any httpserver server; usually off on an internal health port. |
| trusted_proxies | clientip.TrustedProxies | As for any httpserver server. |
| public_endpoint | bool | Inherited from httpserver's Config, and has no effect: the health server isn't instrumented. |

The health server serves with httpserver's default developer settings: its read, read header, write and idle timeouts are httpserver's defaults, and it has no drain delay, since it drains last. Nothing in the module changes them, and they aren't config keys.

Upgrading to 0.4.0: `read_timeout`, `read_header_timeout`, `write_timeout` and `idle_timeout` are no longer keys of the module's section, since httpserver 0.11.0 made them developer settings, and the health server keeps httpserver's defaults for them. Remove them from config files, where they now fail startup as unknown keys unless the app allows unknown keys, and from the environment, such as `MY_SVC_HEALTH_READ_TIMEOUT`: a stale variable is ignored without a word. Check names are now lowercase letters, digits, `-` and `_` only: a capital or a dot fails startup with ErrInvalidName. An app that gave its servers a drain delay by decorating the httpserver Provider with `WithDrainDelay` sets `Settings.DrainDelay` in each server's Spec instead, as below.

## Exported Members

| Name | Description |
|------|-------------|
| Module | Provides the Checker, the Handler and the health server. The Checker and Handler, and so every check's constructor and what it takes, are built only in a command that serves the probes, running the health server or mounting them on a server of its own. The health server is built only in a command that lists ProvideRunner, so a command that doesn't run it needs no Config. The Checker follows every server in httpserver.RunningGroup from its first measurement. The health server is built from Config at httpserver's default settings, through an httpserver Provider of its own, so a decoration of the app's Provider doesn't reach it, and httpserver.ProvideMiddleware can't target it. Logs through the app's *slog.Logger when there is one. |
| ProvideRunner | Opts a command in to running the health server as the kernelrun runner DefaultRunnerName: binds in OnStart, so a bind failure fails startup naming the address, and serves in the runner. Once the runner's context ends, it keeps answering until every server in httpserver.RunningGroup is done, then drains and returns, so probes see readiness fail rather than a refused connection. Releases an unserved listener in OnStop. |
| DefaultRunnerName | httphealth: the runner's name, and the server name on the health server's records. |
| Config | The health server's operator settings: an embedded, squashed httpserver.Config. |
| Checker | Measures readiness, running every check one at a time, each within its timeout. Safe for concurrent use; concurrent measurements wait for each other. |
| New | Returns a Checker for Params, built through health-go with system information, one check at a time, and the component. Returns ErrNoTracerProvider when tracing is on with no tracer provider. |
| Checker.Follow | Adds a check named httpserver:NAME per server, failing unless httpserver.Server.Ready reports it ready. Under fx the Checker calls it with the running group on its first measurement; call it yourself only for a Checker built without fx, before serving probes. |
| Params | New's input. |
| Params.Checks | The checks: CheckGroup under fx. A check with a nil CheckFunc is left out. |
| Params.ComponentName | The component name every readiness body reports. Empty when unset. |
| Params.ComponentVersion | The component version every readiness body reports. Empty when unset. |
| Params.Tracing | Records a span per measurement, with a child span per check that records a failed check's error. Off by default. |
| Params.TracerProvider | The tracer provider tracing uses. Required when Tracing is on; OpenTelemetry's global one is never read. |
| Handler | Serves GET /healthz, answering 200 OK without running any check, and GET /readyz, running every check and answering 200 when all pass and 503 when any fails or runs out of time, with health-go's JSON body: status, timestamp, failures by check name, system information and the component. Paths are relative to where it's mounted. Any other path gets a 404. |
| Handler.ServeHTTP | Serves the two probes. |
| Handler.Liveness | Returns the liveness probe on its own, for an exact path. |
| Handler.Readiness | Returns the readiness probe on its own, for an exact path. |
| HandlerParams | NewHandler's input: the Checker. |
| HandlerParams.Checker | The Checker readiness measures through. |
| NewHandler | Returns a Handler for a Checker. |
| CheckFunc | A check: nil when the dependency is healthy, an error saying why when it isn't. Runs under a context that ends at its timeout. |
| Check | A named check, with its Timeout and CheckFunc. |
| Check.Name | The name failures are reported under. |
| Check.Timeout | How long the check may run before it counts as failed. Zero means DefaultCheckTimeout. |
| Check.CheckFunc | The check itself. Nil leaves the check out. |
| CheckGroup | The group tag, group:"httphealth:check", New collects checks from. Add to it with ProvideCheck. |
| ProvideCheck | Adds a named check from a constructor returning a CheckFunc, optionally with an error, that can take any dependency from the graph. A nil CheckFunc leaves it out. A name added twice fails startup with fx's error naming its tag, and an invalid one with ErrInvalidName. |
| CheckNameTag | Returns the name tag a check's CheckFunc is provided under: name:"httphealth:check:NAME". |
| CheckOption | A setting of a check ProvideCheck adds. |
| WithCheckTimeout | Sets a check's timeout. Zero means DefaultCheckTimeout. |
| DefaultCheckTimeout | 5s, a check's timeout when none is set. |
| AsComponentName | Annotates a string, or a constructor returning one, as the component name. Wrap it in fx.Supply or fx.Provide. |
| WithComponentName | Supplies the component name. |
| AsComponentVersion | Annotates a string, or a constructor returning one, as the component version. Wrap it in fx.Supply or fx.Provide. |
| WithComponentVersion | Supplies the component version. |
| AsTracing | Annotates a bool, or a constructor returning one, as the tracing switch. Wrap it in fx.Supply or fx.Provide. |
| WithTracing | Traces the checks through the graph's trace.TracerProvider: on with no argument, or as given. On with no tracer provider in the graph fails startup with ErrNoTracerProvider. |
| ErrInvalidName | A ProvideCheck name that's empty or holds a character other than a lowercase letter, a digit, - or _. Carries the name. fxwiring's sentinel, so it also matches another module's invalid name. |
| ErrNoTracerProvider | Tracing turned on with no tracer provider. |

## Usage

### Standalone

Build a Checker from checks, follow any servers readiness should watch, and mount the Handler wherever the probes should answer:

```go
checker, err := httphealth.New(httphealth.Params{
	Checks:        []httphealth.Check{{Name: "db", CheckFunc: db.Ping, Timeout: time.Second}},
	ComponentName: "notary",
})
if err != nil {
	return err
}

if err := checker.Follow(httpserver.Running{Name: "api", Server: api}); err != nil {
	return err
}

probes := httphealth.NewHandler(httphealth.HandlerParams{Checker: checker})

mux.Handle("/health/", http.StripPrefix("/health", probes))
```

### With fx

List the Module once, in the shared options, and `ProvideRunner` in the command that serves. The module's section takes the health server's listen settings. A module exposes its ping, and the app adds it as a check under a name:

```go
app := kernel.New(kernel.Options{
	// ...
	Shared: fx.Options(
		httpserver.Module,
		httphealth.Module,
		httphealth.WithComponentName("notary"),
		httphealth.WithComponentVersion(version),
		httphealth.ProvideCheck("db", func(c *db.Client) httphealth.CheckFunc { return c.Ping },
			httphealth.WithCheckTimeout(time.Second)),
		api.Module,
	),
})

cmd.AddCommand(
	app.Command("serve", "Serve the API",
		httpserver.ProvideRunner("api"),
		httphealth.ProvideRunner(),
	),
	app.Command("migrate", "Migrate the database", migrate.ProvideRunner()),
)
```

```go
type Config struct {
	fx.Out

	API    api.Config        `mapstructure:"api"`
	Health httphealth.Config `mapstructure:"health"`
}
```

```toml
[health]
port = 9090
```

`serve` answers `/healthz` and `/readyz` on port 9090. Readiness fails until `api` serves, and from the moment it starts draining; `migrate` binds nothing, runs no check and needs no `[health]` section. Every server a command runs through `httpserver.ProvideRunner`, httprouter's included, is followed; servers it doesn't run aren't.

**Keep check timeouts short.** Checks run one at a time and every request runs them all, so a probe takes as long as the checks added together, and the kubelet's `timeoutSeconds` bounds them all. A probe that times out counts as not ready, the same as a 503.

**Give the app's servers a drain delay.** The health server answers through the other servers' drain, so readiness fails while they still accept connections. Set the delay in each of the app's servers' Settings, in the Spec its constructor returns; the health server, which drains last, needs none and keeps httpserver's default of none:

```go
httpserver.ProvideServer("api", func(c Config, h http.Handler) httpserver.Spec {
	return httpserver.Spec{
		Config:   c.API,
		Settings: httpserver.Settings{DrainDelay: 5 * time.Second},
		Handler:  h,
	}
})
```

A router's Settings embed httpserver's, so an httprouter server takes the same field in its own Spec.

Keep the drain delay plus shutdown_timeout under the orchestrator's grace period. [docs/http.md](../../docs/http.md#health-probes-and-drain) says why the delay matters even where readiness fails.

**Tracing** is off by default. `httphealth.WithTracing()` records a span per readiness request through the graph's `trace.TracerProvider`, with a child span per check; without one in the graph, startup fails with `ErrNoTracerProvider`.

The health server is httpserver's, so its records carry `server` as `httphealth`, but it's not the app's: `httpserver.ProvideMiddleware("httphealth", ...)` fails startup with `httpserver.ErrUnknownServer`, and neither the app's instrumentation nor a decoration of the app's Provider reaches it. It isn't instrumented even when the app has telemetry, so no kubelet probe on it gets a server span or the HTTP server metrics, and the `public_endpoint` key it inherits from httpserver's Config has no effect there.

#### Probes on your own router

An app can serve the probes from one of its own routers, as well as or instead of the health server. List them with the router's other handlers: `httprouter.Mount` serves the Handler under a prefix, here `/health/healthz` and `/health/readyz`:

```go
httprouter.ProvideServer("internal",
	func(c Config) httprouter.Spec { return httprouter.Spec{Config: c.Config} },
	func(h *httphealth.Handler) httprouter.Handler { return httprouter.Mount("/health", h) },
)
```

The prefix is required. For probes at the router's root, register each at its exact path:

```go
func(h *httphealth.Handler) httprouter.Handler {
	return httprouter.RegisterFunc(func(g *echo.Group) {
		g.GET("/healthz", echo.WrapHandler(h.Liveness()))
		g.GET("/readyz", echo.WrapHandler(h.Readiness()))
	})
}
```

Every place the probes are served shares the one Checker, and a server the command runs is followed like any other, so its `/readyz` answers 503 through its own drain delay. The probes do take on what the app's server brings with it:

- Its httpserver middleware runs on them: auth answers the kubelet with a 401.
- Its instrumentation covers them: when the app has telemetry, every probe mounted there gets a server span and the HTTP server metrics.
- Its router middleware runs too.
- The router's context timeout, 2.5s by default, cancels the checks through the request's context, which reads as a 503.
- `/readyz` reports check errors and system information, so mount it on an internal server, never a public one.

The health server avoids all of this.
