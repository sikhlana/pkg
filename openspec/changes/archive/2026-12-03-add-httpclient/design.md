# Design

## Context

See proposal.md for why. The shapes this change copies already exist: httpserver's named instances, its ordered middleware chain and its Provider ([docs/http.md](../../../docs/http.md), [docs/middleware.md](../../../docs/middleware.md)); tlsconfig's client TLS, which presents its key pair through `GetClientCertificate` and so rotates without rebuilding; and configvalue's `Reloader`, which refreshes lazily inside `Get` with no goroutine. The earlier library's `http/client` is the predecessor in spirit only: it builds resty clients, logs every request and carries a Datadog span, none of which this module keeps.

## Goals / Non-Goals

**Goals:**

- One way to build an outbound `*http.Client`, standalone or under fx, with every knob an operator would tune in Config and nothing read from the environment.
- A middleware chain that costs nothing per request beyond the middleware's own work, including for ecosystem RoundTripper wrappers.
- A base that `httprestclient` can sit on: it takes a named `*http.Client` and adds resty's base URL, retry and hooks.

**Non-Goals:**

- A base URL, retry, request logging or tracing (see Decisions 6 and 9).
- `ExpectContinueTimeout`, `DisableCompression`, `DisableKeepAlives` and the other rarer Transport fields: they keep the cloned defaults until someone needs one. Promoting a knob to Config later is cheap.
- A cookie jar or a custom `CheckRedirect`: the returned client uses net/http's defaults (no jar, at most 10 redirects). An app needing either decorates the Provider.
- Custom dialers (the earlier library's SSH dialer). A later `WithDialContext` option can add one without changing Config.
- A push or event mechanism on configvalue. Decided in explore: consumers pull with `Get` at use time, and a real push is the parked watcher problem.

## Decisions

### 1. The middleware shape mirrors httpserver's, as an own copy

`Middleware` is `RoundTrip(r *http.Request, next http.RoundTripper) (*http.Response, error)`, with `OrderedMiddleware`, `Ordered`, `MiddlewareFunc` and `Chain` behaving as httpserver's do: lowest order outermost, ties unspecified, nil members (and nil pointers, funcs, maps, slices or channels behind one, wrapped by `Ordered` or not) left out, and `next` built once per position. Because the method takes `next`, a type can't be both an `http.RoundTripper` and a `Middleware`, so a transport can't be registered as middleware by mistake, the same property httpserver gets from its `ServeHTTP` clash.

The code is copied, not shared: docs/middleware.md already rejected a shared middleware module, since generics can't abstract over the call shapes and what's left to share is a sort and a fold. httpclient doesn't import httpserver.

Alternative: the ecosystem's `func(http.RoundTripper) http.RoundTripper` as the middleware type itself. Rejected: it loses the method clash, can't carry an order without a wrapper anyway, and breaks symmetry with the server side for no gain once Decision 2 exists.

### 2. Decorator adapts ecosystem wrappers, bound once

Client-side middleware in the ecosystem is usually a constructor that wraps a round tripper: `otelhttp.NewTransport(base, opts...) *Transport`, a request-signing transport. Most do real setup when called: otelhttp builds its tracer, meter and instruments. Adapting one through `MiddlewareFunc` would call it per request.

`Decorator` is a named type of the shape `func(next http.RoundTripper) http.RoundTripper`. Constructors rarely match it exactly (otelhttp's is variadic and returns `*Transport`), so wiring one usually takes a one-line closure: `Decorator(func(next http.RoundTripper) http.RoundTripper { return otelhttp.NewTransport(next, otelhttp.WithTracerProvider(tp)) })`. The closure is the cost of a named type; without one, the setup would run per call. It implements `Middleware` (so `ProvideMiddleware` and `Ordered` accept it), and `Chain` recognises it, unwrapping `Ordered`, and calls it once with its position's `next`, splicing the result into the chain in place of a link. Its own `RoundTrip`, reached only if something calls it outside `Chain`, wraps per call, which is correct but slow; the godoc says so.

This is the one place httpclient's `Chain` does more than httpserver's. The server side accepted otelhttp's per-request closure (docs/http.md, "Why next is a parameter") because otelhttp's server middleware does its setup up front; the client side has no such luck, and wrapping a round tripper is the norm rather than the exception. Roll this rationale into docs/http.md at archive.

### 3. Return *http.Client from a Provider; constructors return a Config

`Provider` is `func(cfg Config, opts ...Option) (*http.Client, error)`, the constitution's shape for the same kind of client built per config. It returns `*http.Client` because that's what third-party SDKs accept and what resty wraps (`resty.NewWithClient`).

`ProvideClient(name, constructor, anns...)` provides the client under `NameTag(name)` (`name:"httpclient:client:<name>"`). The constructor returns the client's `Config`, optionally with an error, not a Spec: a client has nothing else to say, and httprouter's config constructor already returns its Config directly. The module builds each client itself through the app's Provider with `WithName(name)`, so a root decoration applies to every client, per the constitution. `ProvideMiddleware(name, constructor, anns...)` adds to `MiddlewareGroup(name)` (`group:"httpclient:middleware:<name>"`). Unknown names are caught as httpserver catches them: both helpers supply the name into private string groups, and `Module` checks them in every command without building a client. Private tags use the double-colon action segment (`httpclient:config::built`).

Alternative: a Spec struct for room to grow. Rejected as speculative; the module is pre-1.0, and httprestclient extends by embedding Config, as httprouter embeds httpserver's.

### 4. The transport is cloned from http.DefaultTransport

`http.DefaultTransport.(*http.Transport).Clone()` keeps `ForceAttemptHTTP2`, which net/http needs to offer HTTP/2 on a Transport with a custom `TLSClientConfig` or dialer; a Transport built from scratch silently drops to HTTP/1.1. Config is applied over the clone: a `net.Dialer` with the dial and keep-alive timeouts, the handshake, response header and idle timeouts, the pool limits where non-zero, `TLSClientConfig` from tlsconfig when enabled, and `Proxy` always replaced (Decision 5), so the clone's `ProxyFromEnvironment` never survives.

The assertion is comma-ok: when something has replaced `http.DefaultTransport` with another round tripper, as httpmock and similar libraries do, the Provider builds a `*http.Transport` carrying net/http's default settings instead (`ForceAttemptHTTP2`, `MaxIdleConns` 100, the idle and handshake timeouts, a 1s `ExpectContinueTimeout`) rather than panicking.

Checked: net/http clones `TLSClientConfig` for each dial and fills in `ServerName` from the host. tlsconfig's warning to set `Time` on its configuration rather than a copy doesn't bite here, because its verification and certificate hooks are closures over shared state, which every clone carries.

### 5. The proxy comes from config, through httpproxy and configvalue

Constitution: no module but telemetry reads the environment, and net/http's default proxy func reads `HTTP_PROXY` on the module's behalf. The `proxy` block replaces it: `url` (a `configvalue.String`, since proxy URLs carry `user:pass@`) and `no_proxy` (a list of strings).

New dependency, `golang.org/x/net/http/httpproxy`: its `Config{HTTPProxy, HTTPSProxy, NoProxy}.ProxyFunc()` is exactly net/http's own `NO_PROXY` matching (net/http vendors it), fed from a struct rather than the environment. It inherits one rule from that matching: a target whose host is `localhost` or a loopback address always goes direct, whatever the config says (`proxy.go`'s `useProxy`), as it does under `http.ProxyFromEnvironment`. The spec states it, and tests that check proxying target a non-loopback name such as `example.test`, since a loopback httptest server would pass whether or not the proxy code works. For the same reason, bypass and environment-ignored are checked by calling the transport's `Proxy` func directly: `http.ProxyFromEnvironment` reads the environment once per process, so a `t.Setenv` after any earlier use would never be seen. Hand-rolling the matching (CIDRs, ports, leading dots, `*`) would re-implement a solved, fiddly problem. `x/net` is small, maintained by the Go team and scanned by govulncheck like any other dependency.

Rotation: the Provider opens `proxy.url` with `configvalue.Open`. Its parse function strips trailing `\r` and `\n` first, because the package-level `Open` hands parse the raw contents (the trimming `Value[string].Open` does lives in its unexported decoder) and a Kubernetes Secret file usually ends in a newline. It then parses the URL, requires scheme http, https or socks5 (the ones Transport supports) and a non-empty host, since `url.Parse` accepts `http://` and `not a url` without error, and returns the built proxy func; `no_proxy` is captured, joined with commas. `Transport.Proxy` calls `reloader.Get(r.Context())` per request, so a rotated file is picked up within one reload interval at no per-request cost, and a rotation that fails parse keeps the last good func, with configvalue's own once-only warning. An unset `proxy.url` sets `Proxy` to nil: direct.

TLS to an https proxy: net/http dials an `https://` proxy with a clone of `TLSClientConfig`, `ServerName` set to the proxy's host. With the client's TLS section enabled and a CA set, that CA replaces the system roots for the proxy too, so a public-certificate proxy in front of a private-CA backend fails its handshake. Likewise, net/http's `addTLS` sets `ServerName` to the proxy's host only when it's empty, so with `tls.server_name` set the proxy is verified under the backend's name and is offered the client key pair. Both are noted, not worked around or rejected: a file-backed `proxy.url` can rotate to https after the build, so a build-time check couldn't be complete. `ProxyConfig.URL`'s godoc and the README say so.

Credentials: `url.Parse` quotes its input in its errors, and that input may carry a password, so parse returns `ErrInvalidProxyURL` alone, never wrapping url's error or naming the text. configvalue's records name the file path, never contents, and the reloader isn't given a describer.

New credentials apply to the next request: net/http keys its idle connections by connect method, which includes the proxy URL with its user information, so a changed URL can't reuse a connection dialled with the old one; those expire after `idle_conn_timeout`. This is from reading net/http, and the spec's rotation scenario pins it with a test against a proxy that checks credentials.

Alternatives: keep `ProxyFromEnvironment` (rejected by Saif in explore: operator config is the one route), or read `proxy.url` once (rejected: rebuilding is a parse function away, since configvalue does the caching and last-good handling).

### 6. No base URL

Considered and dropped in explore; recorded here so httprestclient inherits the reasoning. net/http has no base URL, so it could go in two places:

- **A, rewritten in the transport.** `http.Client` reads `req.URL` before the transport runs: its redirect logic compares the previous request's host with the target's to decide whether to strip `Authorization` and `Cookie`, so an empty host treats every redirect as cross-host; its cookie jar files and matches by host; and it resolves a relative `Location` against the request's URL. A relative URL breaks all three without an error.
- **B, resolved before the request exists.** A `*Client` type with `NewRequest(ctx, method, ref, body)`, `Do` and `HTTP()`. Correct, but it changes what the module returns and adds join and foreign-host rules.

Saif chose to leave it out: resty's `SetBaseURL` resolves before the request is built, which is B done by a library, so httprestclient gets it for free.

### 7. Timeouts and limits

The overall `timeout` is `http.Client.Timeout`, 30s when zero, and can't be turned off, as httpserver's timeouts can't: a streaming caller raises it or uses a context deadline. Defaults for dial (30s), keep-alive (30s), TLS handshake (10s) and idle connection (90s) are DefaultTransport's, exported as `Default*` constants with resolvers. A zero `response_header_timeout` means none, a legitimate value, since the overall timeout still bounds the exchange, so it has no Default constant.

The pool limits keep net/http's meaning of zero: the clone's 100 idle in total, net/http's 2 idle per host, and no limit per host. 2 per host is low for a client that talks to one backend; Saif chose to keep net/http's default and make it operator-configurable rather than pick our own.

Negative timeouts and limits fail `gte=0` validate tags under their key. Config has no `Validate` of its own: configvalidator skips a Validator when a tag beneath it fails, so a `Config.Validate` checking timeouts and delegating to TLS would have hidden both behind a negative limit. Without one, the walk calls `tlsconfig.ClientConfig.Validate` on its own branch, under `tls`, whatever its siblings' tags say. This departs from httpserver, whose Config still has the hiding problem; there is no `ErrNegativeTimeout`.

### 8. One reload interval for every rotating file

`WithReloadInterval(d)` sets the least time between checks of the client's TLS material and its proxy URL file, passed to tlsconfig and to configvalue as it is; zero means their 30s default and a negative value fails the build of a client that has a file to check. httpserver calls its option `WithTLSReloadInterval` because TLS is its only rotating input; a client has two, and an operator would never want them on different intervals.

### 9. No hooks, no runner, no logging

A client owns no loop, so there's no runner, and the Provider takes no Lifecycle: closing idle connections on stop buys nothing when the process is exiting. The client logs nothing per request, as httpserver ships no access log; an app adds logging or otelhttp as middleware, with injected providers. The Provider's optional logger receives tlsconfig's and configvalue's records, carrying `client=<name>`.

## Risks / Trade-offs

- [Decorator is a special case inside Chain] → Kept to one type check that unwraps `Ordered`; the fallback `RoundTrip` keeps it correct anywhere else; tests cover both paths.
- [A stale proxy credential lingers on idle connections] → Those connections were authenticated already; they close after `idle_conn_timeout`, and the connection key stops new requests reusing them (Decision 5), pinned by a test.
- [The overall timeout can't be turned off, so a long download needs a big timeout] → Deliberate, matching httpserver; a context deadline per request gives finer control.
- [Cloning DefaultTransport inherits whatever net/http changes there] → That's the point: new protocol defaults (HTTP/2 tuning) arrive with Go releases. Every field Config names is set explicitly, so operator settings don't drift.

## Review fixes

From the review of c16fd85 against origin/main:

1. **Every config problem reported at once.** configvalidator skips a Validator when a tag beneath it fails, so `Config.Validate` (negative timeouts, then TLS) was hidden by a negative pool limit. Timeouts now carry `gte=0` tags, `Config.Validate` and `ErrNegativeTimeout` are gone, and TLS is reported by `tlsconfig.ClientConfig.Validate` on its own branch (Decision 7). The spec's "Timeout defaults and validation" names the field rather than a sentinel and gains an "Every problem at once" scenario. Tested by `TestConfigReportsEveryProblemAtOnce`, which compares the joined keys exactly, through `configvalidator.Validate` and the Provider; it also replaces `TestConfigValidateReportsEveryNegativeTimeout`, whose substring check matched the sentinel text and couldn't fail.
2. **CloseIdleConnections through middleware.** `http.Client.CloseIdleConnections` needs its transport to implement it, and a chain's `link` didn't, so it was a no-op once any middleware was present. `link` now passes it on to the rest of the chain when that implements it. Tested by `TestChainPassesCloseIdleConnectionsOn`, with a MiddlewareFunc and a Decorator in the chain.
3. **A replaced http.DefaultTransport.** The forced type assertion panicked when a mocking library had replaced it; it's now comma-ok with a fallback (Decision 4). Tested by `TestProviderBuildsWhenDefaultTransportIsReplaced`, a non-parallel test that swaps the global and restores it.
4. **server_name and https proxies.** Documented beside the CA caveat (Decision 5, `ProxyConfig.URL`, the README), not rejected.
5. Folded into 1.
6. **Dead reflect.Interface case** dropped from httpclient's `isNil`: `reflect.ValueOf` never returns that kind. httpserver's copy is pre-existing and left alone.

## Migration Plan

One pull request adds the module and its docs; merging publishes `http/httpclient/v0.1.0`. Its in-repo requirements (`tls/tlsconfig`, `config/configvalue`, `config/configvalidator`) are already published, so no tier waits. Nothing consumes it yet; httprestclient follows in its own change.

At archive, roll Decisions 2, 5 and 6 into a clients section of docs/http.md.

## What actually happened

- **Shipped as designed** in #53 (e0bc387), published as `http/httpclient/v0.1.0`. The exported API matches Decisions 1 to 9, apart from the review fixes above: `Config` has no `Validate` and there's no `ErrNegativeTimeout`.
- **Test-only requirements in go.mod.** The otelhttp `Example` (task 5.3) and the configloader scenario put `go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp`, `go.opentelemetry.io/otel/trace` and `config/configloader` in httpclient's go.mod. Go doesn't separate test requirements, so consumers' module graphs list them, though graph pruning keeps them out of their builds. Accepted for the compile check on the README's example.
- **Proxy tests** follow the plan review: proxying is checked against `example.test` with a test proxy answering for it, and bypass, loopback and environment-ignored through the transport's `Proxy` func, since a loopback target is always direct and `http.ProxyFromEnvironment` caches the environment.
- **Rationale rolled up** into docs/http.md's "httpclient: outbound clients" section (Decisions 1, 2, 5, 6 and 7).

Follow-ups left open:

- httpserver still validates its timeouts in `Validate`, so a failing tag hides them and its tls section; parked as its own change.
- httpserver's `isNil` keeps the dead `reflect.Interface` case removed here.
- httprestclient embeds this Config. If its own Config grows a `Validate`, that becomes the outermost Validator and hides tlsconfig's; it must stay tag-only or call `configvalidator.ValidateField` for the embedded Config.
- Request logging for the base client comes later, as middleware.
