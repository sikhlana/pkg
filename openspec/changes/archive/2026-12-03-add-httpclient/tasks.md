# Tasks

## 1. Scaffold

The module is new, so it starts at 0.1.0 with no bump task. No sibling module changes, so none gets a bump. No mocked interface is involved, so there's no go generate task. Nothing is copied from the earlier library's `http/client`; the middleware code follows httpserver's, rewritten for round trippers, with fresh godoc.

- [x] 1.1 Run `git fetch`, then branch `add-httpclient` off `origin/main` (`~/.ai/tools/branch_from_origin.py add-httpclient`). Done when `git log -1` shows `origin/main`'s head.
- [x] 1.2 Create `http/httpclient/` with:
  - a `go.mod` for `github.com/sikhlana/pkg/http/httpclient`, with the go directive from `.go-version`;
  - a `VERSION` containing `0.1.0`;
  - a `README.md` with the constitution's sections, filled in by later groups as their exports land;
  - the files laid out per the constitution: `httpclient.go` (package doc), `config.go`, `middleware.go`, `provider.go`, `options.go`, `proxy.go`, `client.go`, `errors.go`, `module.go`.

  Register `./http/httpclient` in the root `go.work` and add its row to the root README's Modules table, alphabetically. Require the published `tls/tlsconfig` v0.2.1, `config/configvalue` v0.1.1 and `config/configvalidator` v0.2.0, `golang.org/x/net`, fx and testify at the versions httpserver uses. Done when `go build ./...` passes in the module.

## 2. Config

- [x] 2.1 `config.go`, per design Decision 7:
  - `Config` with `timeout`, `dial_timeout`, `keep_alive`, `tls_handshake_timeout`, `response_header_timeout`, `idle_conn_timeout`, `max_idle_conns`, `max_idle_conns_per_host`, `max_conns_per_host` (each limit tagged `gte=0`), `tls` (`tlsconfig.ClientConfig`) and `proxy` (`ProxyConfig`);
  - `ProxyConfig` with `url` (`configvalue.String`) and `no_proxy` (`[]string`). `URL`'s godoc says that loopback targets always go direct, and that with the TLS section enabled and a CA set, an `https://` proxy is verified against that CA too, not the system roots (design Decision 5);
  - `DefaultTimeout` (30s), `DefaultDialTimeout` (30s), `DefaultKeepAlive` (30s), `DefaultTLSHandshakeTimeout` (10s) and `DefaultIdleConnTimeout` (90s), each with an unexported resolver;
  - `Validate` returning `ErrNegativeTimeout` under each negative timeout's key, joined with the TLS section's errors through `configvalidator.ValidateField`.

  `ErrNegativeTimeout` goes in `errors.go`. Done when the package builds.
- [x] 2.2 Tests in `config_test.go` for the spec's "Timeout defaults and validation" and "Connection pool limits" validation scenarios: zero values resolving to the defaults, each negative timeout under its key, a negative limit naming its field, an incomplete TLS key pair under `tls`, and a config loaded through configloader failing on a negative `timeout`. Done when `go test -run 'TestConfig' -v ./...` passes.
- [x] 2.3 Add the Configuration table, with the `proxy` and `tls` sub-tables, and the Config, Validate, ProxyConfig, Default* and ErrNegativeTimeout rows to the module README. Done when every Config field and export from this group has a row.

## 3. Middleware

- [x] 3.1 `middleware.go`, per design Decisions 1 and 2:
  - `Middleware`, `OrderedMiddleware`, `MiddlewareFunc` and its `RoundTrip`, and `Ordered` (unwrapping its own result);
  - `Decorator` with a `RoundTrip` that wraps per call, its godoc saying `Chain` binds it once instead;
  - `Chain(rt, mws...)`, dropping absent members (nil, or a nil pointer, func, map, slice or channel behind one, wrapped by `Ordered` or not), sorting stably by order, and folding from the innermost: a `Decorator`, unwrapped from `Ordered`, is called once with its position's next, and anything else becomes a link.

  Done when the package builds.
- [x] 3.2 Tests in `middleware_test.go` for the spec's "Middleware runs in order around the transport" and "The rest of the chain is built once" scenarios, on hand-built chains: orders 200, 10 and 100 recording 10, 100, 200; undeclared counting as 0; `Ordered` overriding and unwrapping; stable ties within a slice; nil, nil-pointer and nil-func members left out, bare and under `Ordered`; short-circuiting without reaching the transport; the same next across concurrent requests (run with `-race`); a counting Decorator called once across 100 requests, bare and under `Ordered`; a Decorator's own `RoundTrip` working outside `Chain`. Done when `go test -race -run 'TestChain|TestOrdered|TestDecorator' -v ./...` passes.
- [x] 3.3 Add the Middleware, OrderedMiddleware, MiddlewareFunc, MiddlewareFunc.RoundTrip, Ordered, Decorator, Decorator.RoundTrip and Chain rows to the module README. Done when every export from this group has a row.

## 4. Provider, transport and proxy

- [x] 4.1 `options.go` with `Option`, `WithName` and `WithReloadInterval` (design Decision 8), skipping a nil Option. Done when the package builds.
- [x] 4.2 `proxy.go`, per design Decision 5: open `proxy.url` with `configvalue.Open`, whose parse function strips trailing `\r` and `\n` from the raw contents, parses the URL, requires scheme http, https or socks5 and a non-empty host, and builds an `httpproxy.Config{HTTPProxy: u, HTTPSProxy: u, NoProxy: strings.Join(noProxy, ",")}.ProxyFunc()`, returning `ErrInvalidProxyURL` alone, never url's error or the text, and give the reloader no describer. An unset `proxy.url` gives a nil proxy func. `ErrInvalidProxyURL` goes in `errors.go`. Done when the package builds.
- [x] 4.3 `provider.go`, per design Decisions 3, 4 and 9: `Provider`, `ProviderParams` (optional Logger, discarding when nil) and `NewProvider`. The Provider validates the Config, clones `http.DefaultTransport`, sets the dialer, the timeouts and the non-zero pool limits, sets `TLSClientConfig` from `cfg.TLS.TLSConfig` with the reload interval, always replaces `Proxy` (calling the reloader's `Get` with the request's context per request), wraps the transport in no middleware, and returns an `*http.Client` with `Timeout` set. Records carry `client=<name>` when named. Done when the package builds.
- [x] 4.4 Tests in `provider_test.go` against `httptest` servers on 127.0.0.1:0, one per spec scenario of:
  - "The overall timeout always bounds an exchange": a slow response and a slow body;
  - "Connection pool limits": connection reuse counted through `httptrace`, and `max_conns_per_host` serialising requests;
  - "TLS through tlsconfig, with HTTP/2": a private CA, HTTP/2 against an HTTP/2 TLS server, an unreadable CA matching `fs.ErrNotExist`;
  - "Proxy settings never come from the environment": an internal test of the built transport's `Proxy` func, with `HTTP_PROXY` and `HTTPS_PROXY` set through `t.Setenv` and no proxy configured, returning nil for a request to `http://example.test/`;
  - "The proxy comes from config": one end-to-end request to `http://example.test/` answered by a test proxy, and an internal test of the `Proxy` func with `no_proxy` listing `bypass.test`, returning nil for `bypass.test` and `api.bypass.test` and the proxy URL for `example.test`;
  - "Loopback targets always go direct": a request to an httptest server on 127.0.0.1 with a proxy configured and an empty `no_proxy` reaching the server while the test proxy receives nothing, and the `Proxy` func returning nil for `http://localhost:8080/`;
  - "An invalid proxy URL fails the build": `ftp://proxy.test` and `http://` each failing with `ErrInvalidProxyURL`, and a proxy file ending in `\n` working for a request to `http://example.test/`;
  - "A rotating proxy URL is picked up", every request to `http://example.test/`: new credentials reaching a credential-checking test proxy after the interval (pinning design Decision 5's connection-key claim), a broken rotation keeping the last proxy with a Warn record, a missing file;
  - "Proxy credentials stay out of errors and records": the build error and every captured record free of the user and password, the rotations sending requests to `http://example.test/`;
  - "Logging through the injected logger": a rotation record carrying `client=billing`, no record per request at Debug;
  - "The reload interval is developer wiring": a 10ms interval rotating to a second test proxy for requests to `http://example.test/`, a negative one failing the build.

  Done when `go test -run 'TestProvider' -v ./...` passes.
- [x] 4.5 Add the Provider, ProviderParams, ProviderParams.Logger, NewProvider, Option, WithName, WithReloadInterval and ErrInvalidProxyURL rows to the module README, and its Standalone usage. Done when every export from this group has a row and the Standalone example compiles as an `Example` test.

## 5. Named clients under fx

- [x] 5.1 `client.go` and `module.go`, per design Decision 3:
  - `NameTag(name)`, `ProvideClient(name, constructor, anns...)` building through the app's Provider with `WithName(name)`, every failure wrapped with the client's name;
  - `MiddlewareGroup(name)` and `ProvideMiddleware(name, constructor, anns...)`, the result annotated as `Middleware`;
  - both supplying the name into private string groups, with `Module` (`fx.Module("httpclient", ...)`) providing `NewProvider` and checking the groups for unknown names;
  - `ErrInvalidName` (name rules per the constitution) and `ErrUnknownClient`, both in `errors.go`, and private tags with the double-colon action segment.

  Done when the package builds.
- [x] 5.2 Tests in `client_test.go` and `module_test.go`, running the real Module under `fxtest.New`, for the spec's "Clients are named and built only where injected", "Names that match no client fail startup", "A decoration of the Provider applies to every client" and the fx scenarios of "Middleware runs in order around the transport" and "Middleware runs on every redirect hop": a client with a missing CA file not built when not injected; a build failure naming the client; two clients with their own timeouts; a misspelled middleware name failing with `ErrUnknownClient`; `billing:v2` failing with `ErrInvalidName`; a name provided twice; middleware staying with its client; a nil-returning middleware constructor; a Decorator registered through `ProvideMiddleware` under `Ordered`; a redirect recording `/old` then `/new`; a root decoration counting two builds and seeing both names; `fx.ParamTags` reaching a constructor. Done when `go test -run 'TestProvideClient|TestProvideMiddleware|TestModule' -v ./...` passes.
- [x] 5.3 Add the Module, ProvideClient, NameTag, ProvideMiddleware, MiddlewareGroup, ErrInvalidName and ErrUnknownClient rows to the module README, and its With fx usage, including otelhttp wired at a low order as `Decorator(func(next http.RoundTripper) http.RoundTripper { return otelhttp.NewTransport(next, otelhttp.WithTracerProvider(tp)) })`, with `tp` an injected `trace.TracerProvider`. The otelhttp example lives in an `Example` test, so `go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp` is a test-only requirement. Done when every export has a row, the README's tables pass the constitution's table rules, and the example compiles and runs under `go test -run Example ./...`.

## 6. Verification

- [x] 6.1 In `http/httpclient`: `modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`. Done when every step passes with no new warnings.
- [x] 6.2 Run `go test -short ./...` across every module in `go.work`. If it fails, fix and repeat 6.1 and 6.2 until it passes. Done when every module passes.

## 7. Review fixes

- [x] 7.1 Move the negative-timeout checks to `gte=0` tags and drop `Config.Validate` and `ErrNegativeTimeout`, so a failing tag never hides another problem or the TLS section's; update Decision 7, the spec and the README. Done when `TestConfigReportsEveryProblemAtOnce` passes, comparing the joined keys exactly.
- [x] 7.2 Pass `CloseIdleConnections` on from a chain's links. Done when `TestChainPassesCloseIdleConnectionsOn` passes.
- [x] 7.3 Fall back to a transport with net/http's default settings when `http.DefaultTransport` isn't an `*http.Transport`; note it in Decision 4. Done when `TestProviderBuildsWhenDefaultTransportIsReplaced` passes.
- [x] 7.4 Document that `tls.server_name` names an https proxy too, in `ProxyConfig.URL`'s godoc, the README and Decision 5.
- [x] 7.5 Drop the dead `reflect.Interface` case from `isNil`.
- [x] 7.6 Re-run 6.1 and 6.2, and record the fixes in design.md's Review fixes section.

## Workflow follow-up

- At archive, record in design.md what actually happened, and roll Decisions 2, 5 and 6 into a clients section of `docs/http.md`.
- httprestclient follows in its own change, on the published `http/httpclient`.
