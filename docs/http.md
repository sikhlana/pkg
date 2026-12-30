# HTTP servers and clients

[http/httpserver/README.md](../http/httpserver/README.md) says how to declare, run and wrap a server. This page says why the module is shaped that way. The full discussion, including the alternatives rejected and the code reviews, is in the archived [add-httpserver](../openspec/changes/archive/2026-10-20-add-httpserver/design.md) and [httpserver-spec-constructor](../openspec/changes/archive/2026-10-20-httpserver-spec-constructor/design.md) changes. Outbound clients are at the end, under [httpclient: outbound clients](#httpclient-outbound-clients) and [httprestclient is a layer over httpclient](#httprestclient-is-a-layer-over-httpclient), content negotiation, shared by both sides, under [httpnegotiation: one codec set for the whole app](#httpnegotiation-one-codec-set-for-the-whole-app), and error rendering, shared by routers and plain net/http middleware, under [httpproblem: one problem shape inside and outside the router](#httpproblem-one-problem-shape-inside-and-outside-the-router), and request validation under [httpvalidation: explicit validation, one failure shape](#httpvalidation-explicit-validation-one-failure-shape), with validation as the user types under [Precognition: validating as the user types](#precognition-validating-as-the-user-types). Liveness and readiness probes, and why a server drains after a delay, are under [Health probes and drain](#health-probes-and-drain). Testing handlers on the app's own wiring is under [httproutertest: handler tests on the app's own wiring](#httproutertest-handler-tests-on-the-apps-own-wiring). Testing clients against faked upstreams is under [httpclienttest: client tests on the app's own clients](#httpclienttest-client-tests-on-the-apps-own-clients).

## The runner owns the lifecycle

A server goes through three steps: bind, serve, release. `Server` exposes them as `Listen`, `Serve` and `Close`, and building one does none of them. Under fx, `ProvideRunner(name)` does all three: it appends an OnStart hook that calls `Listen`, registers `Serve` as the kernelrun runner `httpserver:<name>`, and appends an OnStop hook that calls `Close`. It registers through `kernelrun.ProvideRunner`, forwarding `fx.ParamTags` for the server's name tag ([kernel.md](kernel.md#named-instances-register-through-providerunner-too) says why kernelrun forwards them). The Provider that builds the server appends nothing.

Binding in OnStart, not in `Serve`, follows the constitution's rule for loops: setup that can fail (a port someone else holds) fails startup, before any runner runs, and an app that finished starting is accepting connections. Binding inside `Serve` would surface a port conflict as a runner crash after startup had already reported success.

Keeping the hooks out of the Provider matters because injecting a server isn't running it. A command might inject a server to read its config or decorate it without serving it. If building the server appended the hooks, that command would bind a socket nobody serves: the kernel accepts connections into the backlog and clients hang until they time out. With the runner owning the hooks, a server binds only in the commands that list `ProvideRunner` for it.

`Close` only releases a listener that `Serve` never took over. That's the case where a later start hook fails: fx rolls back by running the OnStop hooks of what already started, and the socket has to be freed though no runner ran. Once `Serve` has the listener, it drains and closes it itself, and `Close` is a no-op.

Every server is named and there's no default runner name. The prefix keeps a server named `migrate` from colliding with another module's runner of that name.

## Checking names without building anything

`ProvideMiddleware` and `ProvideRunner` name a server as a string, so a typo would otherwise do nothing: middleware that never runs, or a command that serves nothing. Both fail startup with `ErrUnknownServer` instead, without building anything a command doesn't use.

`ProvideServer(name)` and `ProvideMiddleware(name)` each supply `name` into an unexported string group, and `Module` invokes a check over those two groups alone. Supplied strings cost nothing to build, so the check runs in every command without constructing a server, a middleware or a TLS configuration, and a command that doesn't use a server never reads its key files. `ProvideRunner`'s constructor takes the named server as optional and returns `ErrUnknownServer` when it's missing; it needs the server anyway, so no separate check is needed there.

Names are also checked for shape: non-empty, letters, digits, `-`, `_` and `.`, failing with `ErrInvalidName`. A name ends up inside struct tags and runner names, where a quote breaks fx's tag parsing with an error that doesn't point at the name, and a colon could make a name tag equal one of the module's private tags. That happened once: the constructor's private result tag was `httpserver:server:built`, exactly the name tag of a server named `built`, which made a dependency cycle. Private tags now set off an action segment with a double colon (`httpserver:spec::built`), and names can't hold `:`, so the two can't meet.

## Middleware order comes from the middleware

A server's middleware is a value group per server, so its order lives on the middleware, with `Ordered(n, m)` as the app's override, ties allowed; [middleware.md](middleware.md) says why, and log orders its middleware the same way. Here lower runs outer, so recovery declares a low order to wrap everything else.

## Why next is a parameter

`Middleware` is `ServeHTTP(w, r, next)` rather than the ecosystem's `func(http.Handler) http.Handler`. httpserver builds each position's `next` once, when it builds the chain, so it's the same handler for every request and nothing in the chain is rebuilt per request. The signature reads like net/http's own, and a type can't be both an `http.Handler` and a `Middleware`, since the two `ServeHTTP` methods clash, which stops a handler being registered as middleware by mistake.

Ecosystem middleware still adapts through `MiddlewareFunc`, calling the wrapper per request. otelhttp's `NewMiddleware` does its setup once and returns a wrapper that only allocates a closure, so that costs one small allocation per request, not enough to justify a second middleware shape.

## Leaving middleware out

A middleware constructor that returns nil leaves its middleware out, as [middleware.md](middleware.md) describes; `Chain` drops it once, when it builds the chain. Conditional middleware is common here (CORS behind a flag, say), and its condition comes from the server's config, known only when the server is built. Without the filter a nil would panic on every request, and net/http logs that only at Debug. Failing startup on a nil was tried first, in add-httpserver, and reversed. A nil pointer whose methods would have worked is dropped too, since returning one almost always means none.

That's also why httpserver has no `WithMiddleware` beside `ProvideMiddleware`, as log does: a server's middleware usually depends on config known only when the server is built, so a constructor is the form that fits.

## Cut requests are a crash, however the run ended

When the drain runs out of `shutdown_timeout`, `Serve` closes what's left and returns `ErrShutdownTimeout`, which kernelrun reports as a crash: requests were dropped, and the operator should hear about it. It deliberately doesn't match `context.DeadlineExceeded`. kernelrun counts an error matching the run context's own as clean, so a run ended by a deadline would otherwise have counted the same cut requests as clean while a run ended by a signal counted them as a crash.

Requests see the serve context's values, through `BaseContext`, but not its cancellation: ending the context starts the drain, it doesn't cancel the requests in flight.

## The module builds every server itself

`ProvideServer`'s constructor returns a `Spec`, the server's `Config` and handler, and the module builds the server: it wraps the handler in the server's middleware, then calls the app's Provider with `WithName(name)`. The name puts `server=<name>` on the logger the server is built with, so the server's own records, net/http's error log and tlsconfig's key pair records all name the server. With two TLS servers, a failed rotation would otherwise say which files but not which server. The name has to reach the build, not the built server, because tlsconfig logs while the Provider builds the TLS configuration.

Calling the Provider itself is what lets the module pass the name without replacing anything. When the constructor called the Provider, the only way to name the server was to hand that constructor a Provider of the module's own, through an `fx.Decorate` that swallowed any decoration the app made: metrics wrapped around the Provider never reached a server built through `ProvideServer`. Now there's one Provider in the graph, and a decoration at the app's root applies to every server. fx scopes a decoration to the module that declares it and the modules inside it, so one inside a sibling module reaches no server built elsewhere; the README says where to declare it. The name travels as an option, so a decoration passes `opts...` on without knowing what's in them, and the Provider's next per-build setting won't change its signature. The constitution generalises this: a helper that builds named instances builds each one through the module's Provider and never decorates it.

The middleware wraps the handler before the build, so a server is never modified after it's built, and a decoration that wraps the handler wraps the whole chain. Its wrap runs outside the middleware, recovery and auth included, which suits something that applies to every server, such as metrics. Middleware that has to run inside recovery or auth is a middleware with an order, not a decoration.

Building the TLS configuration in `Listen` instead, so the name could be set after the build, was considered and rejected: it would move a bad key pair's failure from build to start, and a decoration still couldn't influence a build it didn't make. So was a constructor returning a `Config` and an `http.Handler` in either order, found by reflection: a struct says the same thing with types, and fails at compile time rather than with a panic at startup.

The module checks the `Spec`'s handler before building, with the same reflection check `Chain` uses for middleware, so a nil `*Handler` or nil `HandlerFunc` behind the interface fails startup with `ErrNilHandler` rather than starting a server that panics on every request and logs it only at Debug. The check runs before the Provider, so a decoration can't hide a missing handler, and every failure to build is wrapped with the server's name.

## Timeouts and the TLS handshake

net/http bounds each TLS handshake by the smallest of the read header, read and write timeouts, and a handshake that runs out of time is only logged at Debug. The read header timeout defaults to 5s, matching the read timeout, rather than something as tight as 1s, so a distant client's handshake isn't cut silently; a whole request is bounded by the same 5s anyway. Timeouts can't be turned off: handlers that stream or take large uploads extend their own deadlines with `http.ResponseController`, leaving the rest of the server protected from slow clients.

## The client IP rides on the request's context

Each server builds a client IP resolver from its `trusted_proxies` and puts it on the base context every request starts with, so `clientip.FromRequest` works from the outermost middleware inwards without being middleware itself, and costs nothing until something asks. The remote address has to be trusted before `X-Forwarded-For` is read. [client-ip.md](client-ip.md) says why, and what to trust.

## httprouter is a layer over httpserver

[http/httprouter/README.md](../http/httprouter/README.md) says how to declare a router server. The full discussion is in the archived [add-httprouter](../openspec/changes/archive/2026-12-02-add-httprouter/design.md) change.

`httprouter.ProvideServer(name, spec, handlers...)` builds the router and registers it through `httpserver.ProvideServer(name, ...)`, so the server is httpserver's in every respect but its handler: it runs through `httpserver.ProvideRunner`, takes middleware through `httpserver.ProvideMiddleware` and is injected under `httpserver.NameTag`. The constitution says a module doesn't import a sibling just to integrate with it, but httprouter isn't integrating with httpserver: sitting on it is its only job, as telemetry/trace sits on telemetry, and the constitution names that exception. The import-free shapes, a named handler the app's own httpserver constructor takes or a Provider every server's constructor calls, both put the same server in two declarations, with its name in three places.

### Handlers are private to their server

Each handler constructor is annotated into a private group, `group:"httprouter:handler::provided:<name>"`, which the server's constructor collects. The call is then the one place a server's routes are listed: nothing else can inject them, a typo'd server name can't contribute routes to a server that doesn't exist, and a constructor listed for two servers builds an instance for each. `ProvideServer` takes no annotations, because its variadic is the handlers and an annotation would have no single constructor to apply to; a constructor that needs a tagged dependency takes an `fx.In` struct with static tags, and the constitution names that exception too.

Dig shuffles groups, so the order handlers register in is unspecified, and nothing may depend on it. Two things make that hold. `echo.New` lets a later route replace an earlier one with the same method and path, so the Provider builds Echo with a router that refuses the second, and the refusal fails startup with `ErrRouteRegistration` rather than letting dig pick the winner. And each handler registers on a group of its own, `e.Group("")`, not on the `*echo.Echo`: its `Use` reaches only the routes it adds to that group afterwards, and it can't touch `e.Use`, `e.Pre`, the error handler or the IP extractor. With a `Register(e *echo.Echo)`, one handler's `e.Use` would run on every route on the server, innermost, at a position dig chose.

### Why groups don't register not-found routes

Echo's `Group.Use` normally registers not-found routes for the group's prefix, so the group's middleware runs on unknown paths under it. Every handler's group has the empty prefix, so the first handler to call `Use` would claim every unknown path on the server, which handler's middleware ran would depend on dig's order, and auth on one handler's group would answer 401 for any path nobody routes. The Provider sets `NoGroupAutoRegister404Routes`, so a group's middleware runs only on the routes registered through it. An unknown path gets the router's 404 every time. That stops per-group CORS answering preflights on unmatched paths, which is why CORS is router-wide, in the Config's `cors` block and the Settings' `CORS`.

### Where decorated middleware lands

A decoration of the Provider at the app's root reaches every router, as it reaches every httpserver server, and gets the `*echo.Echo` to change. Its `e.Use` runs innermost: the Provider has already installed the standard stack, and Echo appends a later `Use`, so it runs after CORS, the body limit, CSRF and the context timeout, just before the route, and inside the panic recovery and the span reporting. Middleware that has to see a request before CORS or CSRF, such as auth that must check a preflight, belongs in httpserver's chain instead.

### Tracing is split between the two

httpserver's Provider wraps every server in otelhttp when the app has telemetry, outside the server's middleware chain, so its span covers every request, including those httpserver middleware turns away before Echo sees them ([telemetry.md](telemetry.md#http-servers-and-clients-instrument-themselves)). The router starts no span and needs no tracer provider: its first middleware after routing enriches whatever span the request's context carries, naming it `<METHOD> <route template>`, setting `http.route`, recording the error the rest of the chain returns, and setting the status to error for a 5xx only, as OpenTelemetry's server-span rules ask. It also adds `http.route` to otelhttp's labeler, sampled or not, so the server metrics carry the route. Only Echo knows the route template, and only after routing, which is why that middleware is the first `Use`, not a `Pre`.

Echo sets `c.Path()` even when no route matched: to the node's template for a 405, and to `/*` for a request a not-found route caught. The route info's name and method decide instead, so the router never names a span after a route that didn't serve the request. Echo puts the same template in `req.Pattern`, though, and otelhttp names the span and labels the metrics from it after the handler returns, so a 405's span is still named after the route's template, without `http.route` on the span. Starting the span in the router was rejected because it would need the tracer provider and propagator injected, and would miss requests rejected before Echo; echo-otel was rejected because it starts a second span inside otelhttp's.

### Server errors are logged as well as recorded

The span can't be the only record of a server error. With no OTLP endpoint set the tracer is a no-op, and a sampled-out span records nothing, so an error the client saw as a bare 500 would be lost. The same middleware therefore logs one Error record for each error that renders as a 5xx, traced or not, and one for a recovered panic. It logs there rather than in the error handler, which never sees the panic's stack or an error returned after the response was sent, and which any middleware can call twice.

What counts is the status the error renders with, not the one that was sent. A handler that fails after sending a 200 is the failure a client can least detect, while Echo's own `RequestLogger` can render a 404 and then return the same error, which is no failure at all. An error a handler built on purpose is logged too, unlike in grpcserver: an `*echo.HTTPError` hides the error it wraps, so a deliberate 503 can carry a cause nobody sees.

An error the client's own disconnect causes is left out, but a cancelled context doesn't prove a disconnect: net/http also cancels it when the server's read or write timeout cuts an HTTP/1.1 connection. So an error is skipped only when the context is cancelled, the error isn't a deadline's, and it's either the cancellation itself or came after the response had started, when it's most likely a failed write. Anything else is logged even though the client has gone, because clients give up most when a dependency is slow, which is when its errors matter. Where net/http can't say what happened, a stray record is better than a lost one.

## httpaccesslog: one line per request, and no tokens in it

[httpaccesslog](../http/httpaccesslog/README.md) is middleware an app adds to the servers it wants logged. It isn't part of httpserver, which settled on a general chain over a slot for each concern, and an app behind a load balancer that keeps its own log may want none.

### The layers inside report outwards

The access log has to run outermost, to see the requests auth and CORS turn away and the 500 a recovered panic became. From there it can't know which route matched or how a gRPC call ended. So it puts a record on the request's context, httpserver's `requestinfo.Info`, and httprouter and grpcserver report to it when it's there.

An Echo middleware and a gRPC interceptor for the app to add were rejected: an app's own run inside the ones that decide the outcome, so they'd miss the route of a request the body limit refused and the final code of a call that panicked. The record lives in httpserver because both layers already require it, so neither depends on the access log. `req.Pattern` can't stand in for it: middleware that copies the request hides it, Echo sets it for a 405 too, and an RPC has none.

### Names are listed as safe, never as secret

Every value from the URL is `***` until someone lists its name. A list of secret names fails open: the first `reset_token` nobody thinks of is in the logs for as long as they're kept. Forgetting a safe name costs a `***` the first time someone needs it.

One list per server doesn't scale past a few handlers, and it can't say that `id` is a number on one route and an invitation's secret on another. So the server's settings list only what's safe on every route, and the handler that owns a route lists the rest where it registers it. A handler's names belong to the route they were listed on, its template and its values, so a router inside another never shows its own `:id` because the outer one listed that name.

The path is never logged. When a route matched, its template and masked values say all the path does. When none did, nothing knows which segment is a secret, and `/reste/8F3A1C` is a mistyped reset link.

### The level is the operator's

The app's own level is a flag of the run, but how loud an access log should be differs between environments, so its level is config. Production can set it to debug, and see nothing until a run is started with the debug flag. Every line has the one level, whatever its status, since most failures already have an Error record and a second would alert twice.

## Health probes and drain

[http/httphealth/README.md](../http/httphealth/README.md) says how to serve the probes, and httpserver's README how to set a drain delay. The full discussion is in the archived [add-httphealth](../openspec/changes/archive/2026-12-04-add-httphealth/design.md) change.

### Drain is httpserver's

A server stopped accepting connections the moment its runner's context ended, so a load balancer still routing to a terminating instance got refused connections until the endpoint change reached it. A drain delay, the server's `Settings.DrainDelay`, closes the gap inside the server: once its context ends it moves to a draining state, keeps accepting for the delay, then drains as before, with the shutdown timeout starting after the delay. A listener failure during the delay ends it, so a broken server doesn't sit it out.

Two other places were rejected. A grace period in kernelrun, firing a stopping signal and cancelling runners only later, would touch every runner, and a queue consumer has no reason to wait for HTTP endpoints to propagate. Flipping readiness in an OnStop hook is too late: kernelrun runs OnStop only after every runner has returned, by which time the servers have stopped accepting. A `preStop` sleep in the pod spec works on Kubernetes, but readiness can't report it and every deployment repeats it.

**On Kubernetes the delay, not readiness, is what closes the gap.** Deleting a pod marks its EndpointSlice endpoint not ready straight away, whatever its probe says, so the 503 readiness answers during the drain only reaches the endpoint's `serving` condition, load balancers that poll readiness themselves, and anyone watching. The endpoint change still takes time to reach every proxy and load balancer, and the delay is what keeps the server accepting meanwhile. Don't drop the delay thinking readiness covers it.

### Readiness follows the servers a command runs

`httpserver.ProvideRunner(name)` adds the server to `RunningGroup`, and httphealth adds one `httpserver:<name>` check per member, backed by `Server.Ready`: nil only while serving, `ErrDraining` from the context ending until `Serve` returns. dig builds group members only when something injects the group, so a command without httphealth pays nothing, and only servers a command runs join, so a `migrate` command's readiness never waits on an API server it doesn't serve.

The constitution says a new group ships a `ProvideX` helper. This one deliberately doesn't: a server added without being run would never be ready, and would hold readiness down for good. `ProvideRunner` is its only producer.

The Checker doesn't take the group when it's built. An app may mount the probes on a server the command runs; that server depends on the Handler, the Handler on the Checker, and the group on that server, so a Checker that took the group would close a cycle, which dig reports by overflowing the stack. Instead the module provides a private holder that depends on nothing: an invoke takes the holder and the group and stores the group in it, and the Checker takes the holder and registers the `httpserver:<name>` checks, through `Checker.Follow`, on its first measurement. Every invoke has run before the app starts, so the group is complete by the first probe. The invoke builds only the servers the command runs, which their runners build anyway, so a command that serves no probes never builds the Checker, its check constructors or what they take, such as a database client.

### The health server is outside the app's Provider

The dedicated health server is built through an httpserver Provider constructed on the spot, not the app's, and not through `httpserver.ProvideServer`. The app's Provider instruments every server when the app has telemetry, and a decoration of it can wrap every server too, so either would otherwise span every kubelet probe, and app-wide middleware such as auth could reject one. It never joins the running group it watches, and `httpserver.ProvideMiddleware("httphealth", ...)` fails with `ErrUnknownServer`. It's built only in a command that lists `httphealth.ProvideRunner`, so a command that doesn't needs no config for it.

### The health server stops last

Once its runner's context ends, the health server keeps serving on a context of its own until every server in the running group has signalled `Done`, then drains. Probes then see readiness fail through the other servers' drain, never a refused connection while another server still accepts. It needs no drain delay of its own: by the time it drains, nothing else is serving. The wait is bounded by the other servers' drain delays plus shutdown timeouts, and stays within the runner phase, so OnStop and kernelrun's stop timeout are unaffected. Serving until the process exits was rejected: it would break the OnStart and OnStop pairing, and leak a bound listener and a goroutine across in-process `kernelrun.Run` tests.

### Probes on an app's router go through Mount

Routes stay private to each router's declaration ([Handlers are private to their server](#handlers-are-private-to-their-server)), so httphealth offers no way to add routes to a router from outside it: that would bring back route injection, and make httphealth import httprouter and Echo only to integrate. The app lists `httprouter.Mount("/health", h)` with the router's other handlers instead. `Mount` is generic, for any net/http handler, and its prefix is required: a net/http handler doesn't say which paths it serves, so a mount is a wildcard, and at the root it would take every unknown path from the router, with net/http's plain 404 in place of the router's problem and a span named `GET /*` for every stray request. Probes at the root use `Handler.Liveness` and `Handler.Readiness` at exact paths through `httprouter.RegisterFunc`.

## httpclient: outbound clients

[http/httpclient/README.md](../http/httpclient/README.md) says how to declare a client and wrap its transport. The full discussion is in the archived [add-httpclient](../openspec/changes/archive/2026-12-03-add-httpclient/design.md) change.

A client is httpserver turned around: a named `*http.Client` built through a Provider, only in commands that inject it, with an ordered middleware chain per name and the same startup checks on names. It has no runner, since it owns no loop, and no lifecycle hooks: closing idle connections on stop buys nothing when the process is exiting.

### The chain mirrors the server's, and binds decorators once

`Middleware` is `RoundTrip(r, next)`, ordered and filtered as httpserver's is, and copied rather than shared, for the reasons in [middleware.md](middleware.md). Passing `next` keeps the same property as on the server: a type can't be both an `http.RoundTripper` and a `Middleware`, so a transport can't be registered as middleware by mistake.

The difference is `Decorator`. Client-side middleware in the ecosystem wraps a round tripper, a constructor or a struct such as `oauth2.Transport{Source, Base}`, and many do real setup when built. Adapted through `MiddlewareFunc`, that setup would run on every request. A `Decorator` is a `func(next http.RoundTripper) http.RoundTripper`, and `Chain` calls it once, with its position's next, when it builds the chain. Wrappers rarely match the shape exactly, so wiring one takes a one-line closure. The server side has no equivalent because otelhttp's server middleware does its setup up front.

### Proxies come from config alone

net/http's default proxy func reads `HTTP_PROXY` on the module's behalf, and the constitution lets only telemetry read the environment. So the cloned transport's `Proxy` is always replaced, from the `proxy` block: `url`, a configvalue because proxy URLs carry credentials, and `no_proxy`. The matching is `golang.org/x/net/http/httpproxy`, the code net/http itself uses, fed from a struct. It brings one rule along: a loopback target always goes direct, which is also why tests of proxying use a non-loopback name.

A file-backed URL rotates through `configvalue.Open`: the parse function trims the trailing newline a Kubernetes Secret file carries, requires a host and a supported scheme, and builds the proxy func. A round tripper around the transport calls `Get` per request, and moves to a clone of the transport when the proxy has changed. Calling it from `Transport.Proxy` alone isn't enough: net/http keys idle HTTP/1.1 connections by proxy URL, user information included, but looks for an open HTTP/2 connection by host and port alone, before it asks for the proxy, so a busy client would never notice the rotation. Closing idle connections isn't either, since it leaves a busy HTTP/2 one open. A rotation that doesn't parse keeps the last good proxy. A client whose URL isn't file-backed keeps the plain transport. Parse errors are a bare sentinel, since url's errors quote the text and so any password in it.

An https proxy is dialled with the client's TLS settings: a configured CA replaces the system roots for the proxy too, and a configured `server_name` names the proxy as well as the backend. Neither is checked at build, because a file-backed URL can rotate to https afterwards.

### No base URL in the base client

net/http has no base URL, and rewriting relative URLs in the transport breaks `http.Client`, which reads `req.URL` before the transport runs: redirects compare hosts to decide whether to strip `Authorization` and `Cookie`, the cookie jar matches by host, and a relative `Location` resolves against the request's URL. Resolving before the request exists means a client type of the module's own, with its own join rules. resty already resolves before building the request, so the base URL lives in httprestclient, the resty layer over httpclient.

### Every config problem at once

configvalidator skips a Validator when a tag beneath it fails, so a `Config.Validate` that checks timeouts and delegates to TLS is hidden by any failing tag. httpclient's Config has no `Validate`, so tlsconfig's own `Validate` runs on its branch whatever its siblings' tags say. The timeouts and limits are the developer's Settings, `gte=0` tags checked when the client is built, and the Provider joins the Config's problems and the Settings' into one error, so a failing setting never hides a config problem. A layer that embeds the Config keeps that only if it stays tag-only too, or calls `configvalidator.ValidateField` for the embedded Config from its own `Validate`.

## httprestclient is a layer over httpclient

[http/httprestclient/README.md](../http/httprestclient/README.md) says how to declare a REST client. The full discussion is in the archived [add-httprestclient](../openspec/changes/archive/2026-12-03-add-httprestclient/design.md) change.

`httprestclient.ProvideClient(name, spec)` registers `httpclient.ProvideClient(name, ...)` from the Spec's embedded httpclient Config and Settings, then wraps the client that builds in a `*resty.Client` under its own name tag. It's the same relationship httprouter has with httpserver, for the same reason: one declaration, one name, and the base module's machinery (transport, TLS, proxy, RoundTripper middleware, name checks) applies unchanged. `resty.NewWithClient` keeps the `*http.Client` as it is, and httprestclient calls none of resty's setters that would change it, so the client injected through httpclient is exactly the one the REST client sends through.

### One block, tag-only validation

The Config embeds httpclient's, squashed, so an operator writes `base_url` beside httpclient's `tls`, `proxy` and `external`, and the Settings embed httpclient's, so the retry fields sit beside its `Timeout`. The Config has no `Validate` of its own, as httpclient's doesn't: configvalidator calls only the outermost Validator in a branch and skips one when a tag beneath it fails, so a `Validate` here would hide tlsconfig's and be hidden by any failing tag. Under fx the httpclient client is built first and checks only its own Spec, so the build that hands it the embedded Config and Settings checks the whole REST Spec first, and every problem fails on one start whichever client a command injects.

The two retry waits resolve against each other, because resty's backoff raises any delay below the wait to the wait: a zero maximum resolves to 2s or the wait, whichever is larger, and a zero wait to 100ms or the maximum, whichever is smaller. Either default alone would let a set value turn the jittered backoff into a fixed wait.

### What a retry retries

resty's default condition retries only errors that report themselves temporary, mostly timeouts, so a retry count alone does almost nothing against a backend answering 503. With retry on, httprestclient adds resty's 429 and 5xx conditions (5xx skips 501) and its own for refused and reset connections, the shape of a backend restarting. Idempotency gates all of them; `Settings.RetryAllowNonIdempotent` is the developer's switch for POST and PATCH, since whether a call is safe to retry is the code's to say.

Two limits come from resty and are documented, not worked around. `Retry-After` on a 429 or 503 is honoured before the backoff, so the maximum wait doesn't cap it and only the request's context bounds it. And a timeout while the body is read isn't retried, since resty reads the body after its retry decision; without `SetResult` it reads lazily and drops the read error altogether.

### Timeouts stay per attempt

resty calls `hc.Do` once per attempt, so httpclient's `Settings.Timeout` bounds each attempt, not the request. resty's own `SetTimeout` is per attempt too, so it stays unset rather than become a second setting that could disagree. The request's context is what bounds the whole call, retries and waits included.

## httpnegotiation: one codec set for the whole app

[http/httpnegotiation/README.md](../http/httpnegotiation/README.md) says how to bind, respond and plug in a codec. The full discussion is in the [add-httpnegotiation](../openspec/changes/archive/2026-12-04-add-httpnegotiation/design.md) change, and the codec chain in the [rework-negotiation-chain](../openspec/changes/archive/2026-12-04-rework-negotiation-chain/design.md) change. The codecs and the chain rules now live in the codec module; [codec.md](codec.md) says why they sit outside http and why each consumer owns its codec group.

### The consumers import the core package

httprouter and httprestclient import httpnegotiation's core package and collect its codec group, `group:"httpnegotiation:codec"`, through their Providers. The other way round, the negotiation module would import the router, which would own the binder and responder interfaces, and the app would wire binders per server. Here a codec reaches every router and client without naming one, which only works if the consumers collect the group. The core package imports neither Echo nor resty, only the standard library, contenttype, codec and fx, which both layers already import, so importing it costs them nothing. The constitution's rule that a module doesn't import a sibling just to integrate with it isn't at stake: httpnegotiation is a primitive both layers are built on, not a peer they integrate with. The protobuf codecs, which pull in google.golang.org/protobuf, live in `codec/protobuf`; httpnegotiation's protobuf subpackage keeps only their `Module` and its aliases of them, so an app that doesn't list it doesn't build it.

### Codecs speak io, and say what they support

A codec decodes from an `io.Reader` and encodes to an `io.Writer`, the seam both Echo and resty already use, so one implementation serves a router's requests and responses and a REST client's. An encoder that took an `echo.Context` and wrote the response itself would be tied to Echo and leave resty without one.

A codec says, before anything is read or written, whether it can decode into a target (`CanDecode`) and whether it can encode a value (`CanEncode`). That is what makes wiring a codec globally safe. With binders wired per server, a protobuf body bound into a non-protobuf target would be a 500: wiring the binder would mean the server's developer had declared that it took protobuf. Plugged in for the whole app, nobody declared that, so the mismatch is the client's, a 415. The same predicates decide which codecs a response can be offered in, and which `Accept` and `Content-Type` a client sends, with no trial encoding.

Two shapes were rejected. A `Decode` returning `(handled bool, err)` to pass a body on would leave the next codec an empty stream once the first had read it, and gives `Respond` and a client's `Accept` nothing to ask before there are bytes to try. Separate decoder and encoder groups would need two groups and a `ProvideCodec` registering one result into both; an empty `ContentType` says "decode-only" with one interface, which is all the text codec needs.

### Every codec comes through the group, in a chain by order

No codec has a special status. JSON, text and protobuf are ordinary members of the codec group: the core `Module` plugs in JSON and text, and an app that doesn't list it has no JSON at all. That fails loudly, since every `Respond` returns a 500, while an unclaimed JSON body still binds through Echo. Codecs claiming one media type, exactly or through a `type/*` range, form a chain, and the first that can take a value handles it. So protojson can claim `application/json` for proto messages only and hand every other value to the standard JSON codec, which one-codec-per-type couldn't express.

A codec takes its place from an optional `Order() int`, lowest first, with `Ordered` to replace it, the constitution's shape for ordered groups. Unlike middleware ([why middleware ties don't fail](middleware.md#equal-orders-dont-fail-startup)), two codecs of equal order whose claims overlap fail the build with `ErrDuplicateMediaType`, naming both. For middleware a tie only moves a link most middleware doesn't care about; for codecs a tie decides which codec decodes a body or answers `*/*`, a behaviour change from one start to the next. Equal orders on claims that don't overlap are placed by the type each writes, then by the first it claims, so offers are deterministic too. The shipped orders put binary protobuf (10) ahead of protojson (20) ahead of the standard JSON codec and text (100), and a codec that declares none at 0, ahead of them all, the useful default for a codec an app writes to take over a type.

The text codec claims `text/*` and takes only a target with a `body`-tagged field, so a `text/xml` body into a target without one is a 415 rather than Echo's XML binding; `application/xml` stays unclaimed. The protobuf codecs merge into a pre-filled target, as JSON does: binary decodes with `Merge: true`, and protojson, whose `Unmarshal` resets its target, decodes into a fresh message and `proto.Merge`s it. protojson discards unknown fields, matching `encoding/json`'s leniency, so adding a field never 400s older clients, and it defers to a message's own `MarshalJSON` and `UnmarshalJSON`, so messages generated with a JSON plugin encode byte for byte as before. The standard JSON codec stays on `encoding/json` v1 for that leniency, which consumers rely on: v1 matches field names case-insensitively and accepts duplicate names and invalid UTF-8, all of which v2 rejects by default. That's a choice, not a constraint: on Go 1.27 `encoding/json/v2` is enabled by default and needs no `GOEXPERIMENT`.

### Without the protobuf modules, proto messages degrade silently

The core packages can't recognise a proto message without importing protobuf. Without `httpnegotiation/protobuf`, a proto message's JSON is plain `encoding/json`'s field-by-field encoding: snake_case names, numeric enums, timestamps as `{"seconds":…}`, and correct proto3 JSON bodies that fail to decode or bind nothing. Without `httpvalidation/protobuf`, its constraints go unchecked. Neither fails, so both READMEs say a proto app lists both `protobuf` modules.

### Respond offers in chain order, filtered by the value

`Respond` asks contenttype for the best match to `Accept` among offers built once, in chain order: each codec that writes, under its `ContentType`, parameters included, and every other exact type it claims, since contenttype knows no aliases. Per request the offers are filtered by `CanEncode(v)` first, then each media type is kept once, for the first codec that remains. The order matters: deduplicating once at build time would keep only protojson for `application/json`, and every plain struct would get a 406 once the protobuf module was listed. contenttype breaks the ties a client leaves open by offer order, after q-values and the client's own listing order, so an absent `Accept` or `*/*` goes to the first codec that can encode the value: binary for a proto message, JSON for a plain struct. A client wanting JSON for proto messages sends `Accept: application/json`, and an app can reorder with `Ordered`.

An offer carries its parameters, so `application/json; charset=utf-8` matches an `Accept` naming that charset, because contenttype follows RFC 9110 and an `Accept` naming a parameter matches only an offer carrying it. contenttype implements RFC 9110's matching (q-values, `type/*` and `*/*`, parameter precedence), a solved and fiddly problem; it has no dependencies. The value is encoded into a buffer before anything is written, so an encoding failure renders as a 500 problem instead of a truncated 200.

Negotiation failures render as conformant problems: a 400 `malformed_body`, a 415 `unsupported_media_type` with a `supported` member, and a 406 `not_acceptable` with an `available` member. The error implements httpproblem's interfaces by shape and no `Detailer`, so a decoder's message, which can name Go types, never reaches the client. Responding with no codec that writes is `ErrNoCodec`, a 500: the server's fault, so no client-facing code.

`Respond` takes an `Exchange`, a request and a response writer, which `*echo.Context` satisfies as it is, so the core package needn't import Echo and a plain net/http handler can call it. It finds the Negotiator on the request's context; without one there are no codecs, and it fails with `ErrNoCodec`.

### httprouter hands unclaimed requests to Echo whole

Every router's Binder asks the negotiator first whether a codec claims the body. An unclaimed request goes to `(&echo.DefaultBinder{}).Bind` untouched, so urlencoded and multipart forms, `application/xml`, map targets and Echo's query-method rule behave byte for byte as before. A claimed body that every claiming codec declines is a 415, `text/xml` into a target without a `body` field included: the text codec is a chain member, so Echo's `text/xml` binding is gone, and XML clients send `application/xml`. Only a claimed body repeats Echo's path-and-query step, through its exported `BindPathValues` and `BindQueryParams`, binding query values for GET, DELETE, HEAD and QUERY alone, as Echo's unexported `bindPathAndQuery` does; a test pins that rule. Copying Echo's logic for every request would have duplicated unexported behaviour on the path that should stay untouched, and drifted as Echo changes.

With the core module listed, JSON is claimed by the app's codecs, so a malformed JSON body renders the shared 400 rather than Echo's message, and decoding goes through the chain rather than `e.JSONSerializer`. Without it JSON is unclaimed, and Echo binds it. The router puts its negotiator on the request's context only when it has codecs: without any, `Respond` fails with `ErrNoCodec` either way, and the request copy would be wasted. Routers no longer build a struct validator: `httpvalidation.Module` puts it in the validator group with the app's rules, and `ProviderParams.Rules` is gone.

### httprestclient walks the chain through resty's registry

Every REST client registers, for each exact claimed media type, one encoder and one decoder that walk that type's chain, `CanEncode` on the body and `CanDecode` on the result. resty looks an encoder up by the full lowercased Content-Type, parameters included, then by the fallback key `json` for any type containing "json", where its own JSON lives. When a codec claims `application/json`, the client registers that chain under `json` too: otherwise `application/json; charset=utf-8`, which the routers now send, would miss the exact key and reach resty's JSON, skipping protojson. Every type resty already treated as JSON, `application/problem+json` included, then decodes through the chain, where problem bodies, plain structs, go to the standard JSON codec as before. Without such a codec, as in an app without the core module, nothing is registered under `json` and JSON stays resty's.

A request middleware, run before resty merges the client's headers, sets `Accept` from the first claimed type of each writing codec that can decode the result, in chain order, with q falling by 0.1, so order is the client's preference too: a proto result asks for `application/x-protobuf, application/json;q=0.9`, derived rather than hard-coded. `Content-Type` is the written type of the first codec that can encode the body, except for `string`, `[]byte` and `io.Reader` bodies, which resty writes as they are and labels itself; the standard JSON codec takes any value, so without that exception file uploads would go out as `application/json`. A caller- or client-set header wins over both.

## httpproblem: one problem shape inside and outside the router

[http/httpproblem/README.md](../http/httpproblem/README.md) says how an error shapes its problem and how to plug in an extractor. The full discussion is in the [add-httpproblem](../openspec/changes/archive/2026-12-04-add-httpproblem/design.md) change.

### A module of its own, usable from plain net/http

httpproblem doesn't import Echo. Its writer takes an `http.ResponseWriter` and an `*http.Request`, so middleware wrapped around a router through httpserver, which runs outside Echo, writes the same problems a handler does. Rendering inside httprouter alone would have left an auth middleware rejecting a request before the router answering in plain text, while the handlers behind it answer in problems, in the same API.

### Rendering lives in httprouter, not in a plug

Every router always renders through httpproblem, the way it always binds through httpnegotiation, so httprouter owns the Echo bridge in its own `problem.go` and imports the core. An `httpproblem/echoproblem` sub-package plugged into an optional error handler, or an `fx.Decorate` of the Provider swapping the handler, were both rejected. Problem rendering isn't optional, and a switch would give httprouter two rendering behaviours to specify. A decoration reaches only its own scope and below, and two of them would fight over the handler.

### Status is Echo's `StatusCode() int`

The status comes from Echo's `StatusCode()`, not a method of httpproblem's own, so Echo's `HTTPError` and `ProblemError`, httpnegotiation's errors and httpproblem all agree on one method: an error written for Echo's handler renders the same here, and the status Echo resolves for a response is the one its problem carries. Each of the other interfaces is found with `errors.AsType`, the outermost match in the chain winning.

### Each error owns its `type`

`Typer` returns the full URI reference, written as given, and an error without one is `about:blank`. Turning a slug into `urn:{service}:{slug}` instead would need a service name in the graph, and an answer for a malformed one. Nothing needs a graph value, and an error carries its whole identity wherever it's rendered. The cost is that `code` can't default to a type's slug: it's the error's own `Coder` value, or the status's text in snake_case.

### No Module: extractors plug in through a group

httpproblem has no debug mode, logs nothing and needs no service name, so there's nothing for a Module to own, and it's shaped like httpnegotiation's codecs: a writer built from extractors, whose zero value has none, and the group `group:"httpproblem:extractor"` that httprouter's Provider collects. An extractor provided once reaches every router without naming a server. `ProvideExtractor` tags its constructor's result with `fx.ResultTags` alone: `fx.As` takes interfaces, and `Extractor` is a func type, so the constructor must return `httpproblem.Extractor` itself, or its result lands under an unnamed func type and never reaches the group. There are no request-id, Cloudflare-ray or Datadog extractors: telemetry covers request ids, Datadog is out of scope, and any of them can join the group later.

### Only what the error says, always answered

A problem's detail and title come only from errors that opt in, and there's no debug mode surfacing the error chain: a message never reaches a client in any environment, and httprouter's span reporting records the error instead. A status of 0 means none, as it does in Echo, so an error that forgot its status renders as a 500 rather than reaching `WriteHeader(0)`, which panics and drops the connection.

The body is encoded before anything is written. When an extension member can't be encoded, the problem is encoded again without its extension members, so an error never leaves the response unwritten, which net/http would send as an empty 200. Before writing, the writer removes `Content-Encoding`, `Content-Length` and `Content-Disposition`, as Echo's handler does: they described the body the handler meant to send, and a failed download would otherwise save the problem as a file or fail on the length. It's in the core writer, so routers and plain net/http middleware both get it.

An error can carry the response headers its problem is written with, through `Headerer`, so an error raised where no `ResponseWriter` is at hand can still say when to retry (`Retry-After`) or how to authenticate (`WWW-Authenticate`). The outermost one in the chain counts, as for every member, and each name replaces what was set earlier, repeating headers included, so an error carries only headers it means to own. The writer applies them before its own, so `Content-Type` and the three headers it clears stay the writer's. httprouter takes them from the error a handler returned rather than from the adapter it renders Echo's errors through, so a `Headerer` wrapping an Echo error keeps them.

### Echo's errors render as before

The bridge resolves in the order Echo's own handler does, and httprouter's span reporting calls the same resolution, so the span's status can't drift from the response. A committed response renders nothing. Echo's `ProblemError`, or the problem a `ProblemErrorer` returns, keeps its members. An `HTTPError` renders through an adapter carrying its status, and its message as the detail when it has one, that unwraps to the error it wraps: being the outermost match, the adapter's status and detail win, and the wrapped error contributes the rest. That keeps today's rendering of an HTTP error's message, and lets an error shaping its own problem, such as a validation failure, travel inside one. Every other error goes to httpproblem as it is.

## httpvalidation: explicit validation, one failure shape

[http/httpvalidation/README.md](../http/httpvalidation/README.md) says how to validate, plug in a rule and read a failure. The full discussion is in the [add-httpvalidation](../openspec/changes/archive/2026-12-04-add-httpvalidation/design.md) change, and support and merging in the [rework-negotiation-chain](../openspec/changes/archive/2026-12-04-rework-negotiation-chain/design.md) change.

### The core owns the interface, and routers collect it

httpvalidation's core defines `Validator`, imports neither Echo nor a router, and exposes the rule and validator groups. httprouter imports it, collects the groups in its Provider and sets every router's `echo.Validator`, as it does for httpnegotiation's codecs, and a plain net/http handler builds the same `Set` and calls it. Having the router own the interface, and validation modules import the router, would only reach every router if the router collected the group anyway.

`Validator` has two methods. `Supports(v)` says which values it checks, and `Validate(ctx, v)` takes a context because go-playground's `StructCtx` and Echo's `ValidateCtx` both pass one. Echo's context-free `Validate` gets `context.Background()`, so a rule that reads the request's context needs `c.ValidateCtx`.

### Every supporting validator runs, and failures merge

A `Set` runs every validator that supports the value and merges their failures into one 422, sorted by path segment by segment, entries without a path first, an index before a name at one position and indices in numeric order, then by rule, `in` and `param`. A string sort put `items[10]` before `items[2]`. A first-failure rule would depend on order, and dig shuffles the group, so once two validators owned one value, as the struct validator and protovalidate do for a proto message with a struct rule, the failure a client saw changed from one start to the next. Validation doesn't pick one validator, so it needs no priority, unlike codecs. A validator's own fault, any error that isn't a failure, wins and renders as a 500.

The struct validator joins the group through the core `Module`, built from the rule group, so an app that doesn't list it checks no `validate` tags, silently; the README lists it first. It supports a struct only when the struct, or a type it reaches through exported fields, pointers, slices, arrays or maps, carries a `validate` tag or has a struct rule, worked out once per type and cached on the validator; types come from the app's code, not from clients, so the cache is bounded. Proto messages carry `protobuf` tags, so they skip the go-playground walk unless an app registers a struct rule on their type. Over-approximating is safe, since go-playground passes what it finds nothing to check on.

The struct validator turns on go-playground's required structs, as configvalidator does, so `required` on a struct field fails at its zero value.

### Rules reach the struct validator, through one sealed group

go-playground panics on a tag it doesn't know, and the struct validator sees every tagged struct, so an app's custom tags have to reach the struct validator itself; an app can't carry them in a validator of its own. `FieldRule` and `StructRule` are the only constructors of the sealed `Rule`, and one group carries both. They take go-playground's own function types: wrapping them would be a pass-through.

dig shuffles groups, so two rules for one tag, or two struct rules for one type, fail the build rather than letting registration order pick one. Struct rules compare types the way go-playground registers them, a pointer as its element type, and register through a zero value of the type, so a nil pointer works where go-playground's own dereference would panic. go-playground also panics, rather than returning an error, on a reserved or empty tag, on a tag holding any character of its restricted set (every punctuation mark it parses tags with, not only the `,` and `|` separators), and on a nil function. Inside an fx build a panic crashes startup instead of failing it, so the rules check all of those first and fail the build with `ErrInvalidRule`, naming the tag. Any other built-in tag may be reused, which go-playground documents as replacing it: it exposes no list of built-in tags to check against.

A nil pointer field tagged with a custom rule fails with the rule's tag without calling it, because that's what go-playground does for every tag, built-in ones such as `gte` included. Making custom tags pass a nil field instead would give them a nil behaviour of their own, so a field would pass or fail depending on whether its tag came from the app or the library. A field that may be absent says so the way it does for a built-in tag, with `omitnil` or `omitempty` before the rule.

### The failure is a 422 problem, rendered through httpproblem's interfaces

`*Error` implements `StatusCode`, `Code` and `Extensions`, which httpproblem reads without the core importing it, so httprouter needs no adapter and no 400 `HTTPError` wrapper. There's no detail or title of its own: a fixed "Validation failed" would only repeat the status.

422 rather than 400 because RFC 9110 defines it for content the server understood but can't process, and it separates the stages: a body that can't be bound stays 400, a value that breaks a rule is 422, and clients tell them apart by status alone. A validator's own fault, such as a constraint that won't compile, is returned as it is and renders as a 500: it isn't the client's to fix.

### Fields are named as the client sent them

A struct field is named by the first of its `json`, `param`, `query`, `form` and `header` tags, `json` first because a field with two binding tags is almost always a body field that also accepts a query value, and `in` says which. The path is go-playground's namespace without the validated type's Go name, and without the segment for an embedded struct that has no binding tag, since encoding/json and Echo's binder both flatten it. Leaf names alone wouldn't say where a nested field sits, and Go names are ones the client never sent.

An entry names its field by `path`, an array of segments, a string for a field's name or a map key and a number for a list index (`["items", 1, "qty"]`), not by a string. Form libraries key fields differently: Nuxt UI joins a Standard Schema issue path with dots and React Hook Form accepts only dots (`items.1.qty`), TanStack Form and VeeValidate want brackets around indices (`items[1].qty`), and Radix takes whatever name the app gives a field. No one string serves them all, and an array, the Standard Schema issue path's own shape, is one line of mapping for each. A string beside it would be a second copy of the same fact, and a lossy one: a map key holding a dot can't be told from two segments. The struct validator works out each segment's kind from the field's type, so a map keyed by int still gives its key as a name, and keeps a binding name or a map key holding dots or brackets whole, as far as go-playground's namespace, which writes keys unescaped, allows; where it can't split the text back, the rest becomes one name, so a path never turns a client's failure into a validator fault.

No entry carries a message, from either validator: a client translates `rule` and `param`, in the user's language. go-playground's English translations would need a translator and a fallback for untranslated tags that leaks the Go type name, and protovalidate's messages are fixed English that read differently from anything else; a frontend that already holds its own copy for each rule gains nothing from either.

### Proto fields carry their proto3 JSON names

The protobuf validator walks each violation's path from the message's descriptor and names each field by its proto3 JSON name, which protojson, the mfridman go-json plugin and protobuf-es all use, so it's the name a client sees in JSON and in TypeScript; protovalidate's own path uses proto names. A oneof, which JSON has no name for, keeps its proto name. A list index is an index segment and a map key a name segment, an integer key in decimal and a bool key as `true` or `false`, taken from protovalidate's path elements rather than parsed, so struct and proto entries write paths alike. The validator lives in a subpackage because protovalidate brings cel-go, which apps that don't import it never build.

`param` leaves out a constraint's bool value, except `bool.const`'s. protovalidate gives flag constraints such as `required`, `enum.defined_only` and `string.email` the value `true`, which only switches the rule on, so passing it through made a missing required proto field read `{"rule":"required","param":"true"}` where a struct field reads `{"rule":"required"}`. `bool.const`'s bool is the value the field must hold, a real parameter, so it stays.

## Precognition: validating as the user types

[http/httprouter/README.md](../http/httprouter/README.md#precognition) says how to put a route under precognition. The full discussion is in the archived [add-precognition](../openspec/changes/archive/2026-12-22-add-precognition/design.md) change.

`httprouter/precognition` speaks Laravel's Precognition protocol: a form sends `Precognition: true`, the route's middleware and validation run, the action doesn't, and the answer is a 204 with `Precognition-Success: true` or the validation failure. The headers and statuses are Laravel's, so its client library accepts our answers. The body isn't: a failure is httpvalidation's 422 problem, the one shape every validation failure has, precognitive or not, rather than Laravel's map of field names to messages.

### The middleware names the type

Laravel can stop before the action because a FormRequest is one of the action's parameters: resolving it validates, then the dispatcher aborts. Our handlers bind and validate inside their bodies, so nothing outside a handler knows what it validates, and a middleware can't run "only the validation part" of one. `For[T]` is therefore told the type the handler binds into. For a precognitive request it binds a new `T` through the router's own binder, validates it through the router's validators and answers, never calling the handler; any other request passes through with its body unread, so each request is decoded once.

Two alternatives were rejected. Having the router's validator return a "passed" error after a clean validation, as Laravel's Validate-Only hook does, names the type once, but runs the handler up to its validation, and a handler that never validates runs whole: a real write on every field the user edits. A typed handler that binds and validates before calling the handler with the value never runs the handler either, but changes how every handler is written. The price of the choice is the type named twice, on the route and in the handler.

`For` is route middleware, so the router's and the group's middleware, authentication, CSRF and rate limits, run first: an unauthenticated client can't probe the rules. Route middleware listed after `For` never runs on a precognitive request, so `For` goes last. The cost is that a 401, 403 or 429 from earlier middleware doesn't carry `Precognition: true`, which Laravel's client treats as an error.

### Validate-Only filters entries, after validating

A form asks about the fields the user has touched through `Precognition-Validate-Only`, in dot or bracket syntax with `*` for one segment. Laravel filters its rules before validating, so unrelated rules don't run. Neither of our validators can do that by path: go-playground's partial validation names Go fields, not the client's names, and protovalidate's filter decides per field descriptor, so it can't tell list element 0 from element 3. The middleware validates everything and keeps the entries whose path matches, comparing segment text, which treats both validators alike. A rule with a costly lookup can ask `IsPrecognitive(ctx)` and skip it while the user types. A pattern that isn't a path is a 400 rather than matching nothing, as it would in Laravel, so a client bug isn't answered with a 204.

## httproutertest: handler tests on the app's own wiring

[testing/httproutertest/README.md](../testing/httproutertest/README.md) says how to serve a server in a test and read its responses. The full discussion is in the [add-httproutertest](../openspec/changes/archive/2026-12-06-add-httproutertest/design.md) change.

### The handler is captured, not rebuilt

A handler test that builds its router with `httprouter.NewProvider` picks its own codecs, validators and problem extractors, and passes while production renders a 422 or negotiates protobuf differently. The harness instead builds an fx app from the modules the app's main lists, the server's own module among them, and serves the handler httpserver serves. An `fx.Invoke` on the server's name tag makes fx build that one server, and the harness serves its `Server.Handler()`: the router wrapped in the server's middleware and, when the app has a tracer provider, meter provider or propagator, the server's telemetry, so a test with a recording tracer provider sees the server span production records. A decoration of the app's `httpserver.Provider` records the Config each server was built from against the `*httpserver.Server` it returns; the harness reads the server's trusted proxies and TLS setting from it. Building a server opens no socket, since only `httpserver.ProvideRunner`, which a test doesn't list, calls `Listen`. Requests then carry the server's client IP resolver, and TLS state when its config enables TLS, as a served request would.

`Server.Handler()` leaves out what `Serve` adds per connection, the client IP resolver among it, so the harness adds the resolver itself with `clientip.NewContext`. Folding the resolver into `Handler()` wouldn't spare the harness the Config, which it still reads for `TLS.Enabled`, and would make `Handler()` differ from the handler `Serve` hands net/http. An exported function applying the server's telemetry, for the harness to call on the handler it captured, was rejected: it duplicates the Provider's wrap, and the two would drift. The full discussion is in the [expose-served-handler](../openspec/changes/archive/2026-12-07-expose-served-handler/design.md) change.

Rebuilding the boundary per handler constructor fixes the plug-in set inside the harness, which drifts from the app's, and can't serve a documented server, whose handlers take httpopenapi's per-server document. Binding the server on a free port is just as faithful, but slower, and turns handler tests into network tests.

### The test's options sit in a module of their own

fx allows one decoration of a type per scope, and an app may decorate `httpserver.Provider` at its root, as httpserver's README shows for metrics around every server. The harness keeps its Provider decoration at the root and puts the test's options, with its capture of the server and the codec group, in a module of its own, so the app's decoration stacks on the harness's and a decorated codec group reaches the router and the harness alike. The cost is that fx's top-level-only options, such as `fx.StopTimeout`, can't be passed.

### The harness requires nothing it doesn't name

The harness imports only the core packages its helpers name. A documented server's `httpopenapi.ProvideServer`, its schema sources and the protobuf codecs arrive through the test's own options. Go has no test-only requirements, so the harness's own tests use a small test codec instead of protobuf and no httpopenapi, keeping both out of its go.mod; httpopenapi's tests can then use the harness without the two modules requiring each other.

## httpclienttest: client tests on the app's own clients

[testing/httpclienttest/README.md](../testing/httpclienttest/README.md) says how to stub upstreams and read what a client sent. The full discussion, including the spike and four review rounds, is in the [add-httpclienttest](../openspec/changes/archive/2026-12-10-add-httpclienttest/design.md) change.

### The fake goes beneath the client's middleware

`httpclient.ProvideClient` calls the app's `httpclient.Provider`, then chains the client's middleware around the transport the Provider returned. The fake decorates the Provider: the real Provider still builds the client, so an invalid config fails as in production, and the fake then wraps the transport it built. Every middleware therefore runs around the fake on every attempt, and so do httprestclient's retries, which go through the httpclient client of the same name. Allowed strays leave through the wrapped, instrumented transport. The decoration reaches every Provider build, not only `ProvideClient`'s, so httpbroadcast's publisher is faked too.

An exported base-transport seam on httpclient would have kept client spans and could have passed the client's name, but it widens httpclient's production API for tests alone, the reason httproutertest didn't add a handler accessor to httpserver. Decorating each named `*http.Client` instead puts the fake outside the middleware chain, so middleware wouldn't run on faked requests. The cost of the decoration is that faked requests get no client span and records carry the host rather than the client's name, since a Provider decoration can't read its build options.

### A stray fails the test, not only the call

Laravel Go's fake answers an unstubbed request with an empty 200 unless told otherwise, and even then only returns an error, which code under test can log and drop. This fake fails the test the moment a stray is sent, through testify's `assert` because the request may run on a goroutine other than the test's, and also returns `ErrNotFaked`. A swallowed error, or a retry loop that gives up quietly, still fails the test. Stubs are `net/http` ServeMux patterns matched by a ServeMux, so most-specific-wins, conflict detection and path wildcards come from the standard library rather than a hand-written glob matcher.

### The fake requires nothing it doesn't name

As for httproutertest, Go has no test-only requirements. A test import of httprestclient would put it and resty in the fake's go.mod, and httprestclient's tests could then never adopt the fake without the two modules requiring each other. The fake's own tests use a middleware that resends on a 503 for retries and a small test codec for negotiation, never httprestclient, resty or protobuf. Answers and recorded bodies go through httpnegotiation's exported `Respond` and `Negotiator.Bind`, so a value answer is negotiated against the request's Accept exactly as a router would, with no chain walk of the fake's own.
