## Why

Apps built on this repo can serve HTTP but have no shared way to call it: every outbound client hand-builds its transport, TLS and timeouts, and has nowhere to plug in tracing or signing. The earlier library has `http/client`, but it is a resty factory with logging and Datadog spans built in. This change adds a lower layer, `http/httpclient`, on net/http alone: named `*http.Client`s with operator-tuned transports and an ordered RoundTripper middleware chain, shaped like httpserver's. A resty layer, `httprestclient`, follows in its own change and sits on it.

## What Changes

- New module `http/httpclient` (`github.com/sikhlana/pkg/http/httpclient`), starting at 0.1.0:
  - **Config.** A mandatory overall `timeout` (30s when zero, never off), dial, keep-alive, TLS handshake and response header timeouts, the connection pool's limits, `tls` (`tlsconfig.ClientConfig`) and a `proxy` block. Negative timeouts and limits fail validation.
  - **Transport.** Cloned from `http.DefaultTransport`, so HTTP/2 over TLS keeps working, with the Config applied over it.
  - **Proxy from config only.** The environment's `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY` are never read. `proxy.url` (a `configvalue.String`, since proxy URLs carry credentials) and `proxy.no_proxy` choose the proxy, with `NO_PROXY` matching semantics; an unset `proxy.url` connects directly. A file-backed `proxy.url` is picked up as it rotates, and a rotated value that doesn't parse keeps the last good proxy.
  - **Middleware.** `RoundTrip(r, next)`, with `OrderedMiddleware`, `Ordered`, `MiddlewareFunc` and `Chain`, following the constitution's rule for ordered groups: lowest order outermost, ties allowed, nil means off. A `Decorator` adapts a `func(http.RoundTripper) http.RoundTripper` and is bound once when the chain is built, not per request; an ecosystem wrapper constructor such as `otelhttp.NewTransport` becomes one through a one-line closure.
  - **Provider.** Builds a `*http.Client` from a Config and any Options (`WithName`, `WithReloadInterval`); the one way to build a client, standalone or under fx.
  - **Named clients.** `ProvideClient(name, constructor)` provides a client under `NameTag(name)`, built from the Config its constructor returns; `ProvideMiddleware(name, constructor)` adds to that client's chain. An unknown or invalid name fails startup.
- Left out: a base URL, retry, built-in request logging and tracing, closing idle connections on stop, and custom dialers (the earlier library's SSH dialer). Base URL and retry belong to `httprestclient`, where resty already handles them.

## Capabilities

### New Capabilities

- `httpclient`: named clients declared once and built only when injected; config defaults and validation; a transport that never reads proxy settings from the environment; proxy selection from config, with loopback targets always direct; invalid proxy URLs, a missing host included, failing the build; picking up a rotating proxy URL, trailing newline and all, and keeping the last good one; TLS from tlsconfig, rotating; the overall timeout always bounding an exchange; ordered middleware per client, with nil members left out and decorators bound once; middleware running on every redirect hop; unknown and invalid names failing startup; proxy credentials never appearing in errors or records.

### Modified Capabilities

None.

## Impact

- **`http/httpclient` (new module):** all of its exported API is new. Exposure shape: Provider, for a `*http.Client` built per Config, with `ProvideClient` building one per named client. It has a `Module` and a `Config`, and no runner: a client owns no loop.
- **`tls/tlsconfig`, `config/configvalue`, `config/configvalidator`:** untouched; exported API unchanged. httpclient requires their published releases.
- **`http/httpserver`:** untouched. httpclient copies its middleware shape rather than importing it, as `docs/middleware.md` decided for log and httpserver.
- **New dependency:** `golang.org/x/net` (for `http/httpproxy`).
- **Docs and repo files:** `docs/http.md` (a section on clients), `README.md` (a Modules row), `go.work` (`use ./http/httpclient`).
- **Release:** one pull request. Merging publishes `http/httpclient/v0.1.0`.
