# http/httpclient

Named outbound HTTP clients for an fx app. An app declares its clients once, and each is built only where it's injected, as a plain `*http.Client` with operator-tuned timeouts and connection pools, rotating TLS from [tls/tlsconfig](../../tls/tlsconfig/README.md), a proxy taken from config alone, and its own ordered middleware chain around the transport.

## Configuration

One Config per client. configloader validates it when it loads it; the Provider validates the Config it's handed too.

| Field | Type | Description |
|-------|------|-------------|
| timeout | duration | Bounds a whole exchange, from sending the request to reading the end of the response body, redirects included. Zero means 30s. |
| dial_timeout | duration | Bounds opening a connection. Zero means 30s. |
| keep_alive | duration | The interval between TCP keep-alive probes on open connections. Zero means 30s. |
| tls_handshake_timeout | duration | Bounds a TLS handshake. Zero means 10s. |
| response_header_timeout | duration | Bounds the wait for a response's headers once the request is written. Zero leaves it bounded by timeout alone. |
| idle_conn_timeout | duration | Bounds how long an idle connection stays in the pool. Zero means 90s. |
| max_idle_conns | int | Limits the idle connections kept across every host. Zero means net/http's 100. |
| max_idle_conns_per_host | int | Limits the idle connections kept per host. Zero means net/http's 2, which is low for a client that talks to one backend: raise it to the concurrency you expect. |
| max_conns_per_host | int | Limits the connections per host, dialling, active and idle; a request over the limit waits for one to free up. Zero means no limit. |
| tls | tlsconfig.ClientConfig | Sets the client's TLS settings when enabled, re-reading the CA and key pair as they rotate. Its problems are reported under tls. See [tls/tlsconfig](../../tls/tlsconfig/README.md) for its fields. |
| proxy | ProxyConfig | Chooses the proxy requests go through. See below. |
| external | bool | Marks a client that calls hosts outside the system, such as third-party APIs. On an instrumented client its requests carry the trace context but not the caller's baggage. Does nothing on a client that isn't instrumented. See Instrumentation below. |

A negative timeout or limit fails validation under its own key. Every problem is reported at once: a failing timeout or limit never hides the tls section's.

**The timeout can't be turned off.** Zero means 30s, so every exchange is bounded. A caller that streams a long download sets a larger timeout, or a deadline on the request's context, which bounds the exchange too.

**HTTP/2.** The transport is cloned from net/http's default, so it negotiates HTTP/2 with servers that offer it over TLS, whether or not the tls section is enabled. Plaintext requests use HTTP/1.1.

### proxy

The environment's HTTP_PROXY, HTTPS_PROXY and NO_PROXY, in either case, are never read: a client with no proxy.url connects directly.

| Field | Type | Description |
|-------|------|-------------|
| url | configvalue.String | The proxy every request goes through, http and https targets alike, with scheme http, https or socks5, and any credentials as user information. Takes the URL or a file: URI; a file is re-read as it rotates, with trailing line breaks removed. Unset connects directly. |
| no_proxy | list of strings | The hosts reached directly, matched as NO_PROXY matches them: an IP address or CIDR range, a domain and its subdomains, a leading dot for subdomains only, an optional port, or * for every host. |

**Loopback targets always go direct.** A request to localhost or a loopback address skips the proxy whatever url and no_proxy say, as under net/http's own proxy selection.

**An invalid URL fails the build** with ErrInvalidProxyURL: one that doesn't parse, has another scheme, or has no host. A rotated file that doesn't hold a valid URL is logged at Warn and the last good proxy stays in use. New credentials apply to the next request: net/http never reuses a connection dialled with the old ones.

**Credentials stay out of errors and records.** Neither ever contains the URL; records name the file's path.

**TLS to an https proxy.** An https proxy is dialled with the tls section's settings. With a CA set, the proxy's certificate is verified against that CA too, not the system roots, so a public-certificate proxy in front of a private-CA backend fails its handshake. With server_name set, the proxy is verified under that name rather than its own host, and is offered the client key pair, since net/http names the proxy only when server_name is empty. Neither is checked at build: a file-backed url can rotate to https afterwards.

## Exported Members

| Name | Description |
|------|-------------|
| Module | Provides the Provider and checks at startup that every ProvideMiddleware names a provided client. Builds no client itself. Takes the app's *slog.Logger when there is one. |
| ProvideClient | Provides a client under a name, built from the Config a constructor returns, optionally with an error. Builds it through the app's Provider with WithName, so its records carry the name and a decoration of the Provider at the app's root applies to it, then wraps its transport in that name's middleware. Nothing is built, and no file read, unless something injects the client. Every build failure names it. Fails startup with ErrInvalidName for an invalid name, and when a name is provided twice. Further fx annotations apply to the constructor after its own. |
| NameTag | Returns the name tag a client is provided under: name:"httpclient:client:NAME". |
| ProvideMiddleware | Adds the middleware a constructor builds to the named client's chain. The constructor returns any type implementing Middleware and runs only when the client is built. A constructor returning a nil Middleware leaves it out. Fails startup with ErrUnknownClient for an unknown name and ErrInvalidName for an invalid one. Further fx annotations apply to the constructor after its own. |
| MiddlewareGroup | Returns the group tag a client collects its middleware from, group:"httpclient:middleware:NAME", for injecting it elsewhere. Add to it with ProvideMiddleware: registering into the group directly skips the unknown-name check. |
| Provider | Builds a *http.Client from a Config and any Options. Validates the Config, reads the TLS material and a file-backed proxy URL, which are then re-read as they rotate, and fails for material that can't be loaded or an invalid proxy URL. The transport has no middleware. Skips a nil Option. |
| Option | A per-build setting of a Provider. |
| WithName | Names the client: every record it logs, tlsconfig's and the proxy URL's included, carries the name as client. An empty name adds nothing. ProvideClient passes it for every client. |
| WithReloadInterval | Sets the least time between checks of the client's TLS files and proxy URL file for changes. Zero means 30s. A negative interval fails the build of a client with TLS enabled or a proxy URL set. Developer wiring, not operator config: under fx, set it through a decoration of the Provider. |
| ProviderParams | NewProvider's input: an optional Logger, and the optional providers that instrument the clients. |
| ProviderParams.Logger | Receives the clients' records: tlsconfig's and the proxy URL's, as they load and rotate. Nil discards them. |
| ProviderParams.TracerProvider | Starts a client span for every round trip when set. Under fx, the app's trace.TracerProvider, when there is one. |
| ProviderParams.MeterProvider | Records the HTTP client metrics for every round trip when set. Under fx, the app's metric.MeterProvider, when there is one. |
| ProviderParams.Propagator | Injects the trace context into every request when set. Under fx, the app's propagation.TextMapPropagator, when there is one. With any of the three set the clients are instrumented, each absent one a no-op, never OpenTelemetry's global; with none set they aren't. |
| NewProvider | Returns a Provider whose clients log through ProviderParams.Logger and are instrumented through its providers. |
| Config | A client's operator settings. Its timeouts and limits are checked by validate tags and its tls section by its own Validate, so every problem is reported together. |
| ProxyConfig | The proxy section: URL and NoProxy, the url and no_proxy keys above. |
| DefaultTimeout | 30s, used when timeout is zero. |
| DefaultDialTimeout | 30s, used when dial_timeout is zero. |
| DefaultKeepAlive | 30s, used when keep_alive is zero. |
| DefaultTLSHandshakeTimeout | 10s, used when tls_handshake_timeout is zero. |
| DefaultIdleConnTimeout | 90s, used when idle_conn_timeout is zero. |
| Middleware | Handles a request on its way to the transport: RoundTrip(r, next). Calls next to pass it on, or returns a response to end it there. next is built once per position in the chain, the same for every request. |
| OrderedMiddleware | A Middleware with Order() int. Lower orders run first, outermost. A Middleware without it counts as 0. Equal orders run in an unspecified relative order. |
| MiddlewareFunc | Adapts a function to a Middleware. |
| MiddlewareFunc.RoundTrip | Calls the function. |
| Decorator | Adapts a func(http.RoundTripper) http.RoundTripper, the ecosystem's usual shape, to a Middleware. Chain calls it once, with the rest of the chain after it, so its setup runs when the chain is built rather than per request. |
| Decorator.RoundTrip | Wraps next and sends the request through the result, calling the function on every request. Correct but slow; Chain never calls it. |
| Ordered | Returns a Middleware at a given order, replacing any order it declares. |
| Chain | Wraps a round tripper in middleware, lowest order outermost, keeping the given order for ties, and calls each Decorator once. Passes CloseIdleConnections on to the transport, through any Decorator result that passes it on too. For clients built without fx. Leaves out a nil Middleware, a nil pointer, func, map, slice or channel behind one, and either wrapped by Ordered. |
| ErrInvalidProxyURL | A proxy URL that doesn't parse, has a scheme other than http, https or socks5, or has no host. Never carries the URL. |
| ErrInvalidName | A ProvideClient or ProvideMiddleware name that's empty or holds a character other than a letter, a digit, -, _ or the full stop. Carries the name. |
| ErrUnknownClient | A ProvideMiddleware naming no provided client. Carries the name. |

## Usage

### Standalone

Build a client through a Provider. `WithName` puts the name on its records, as `ProvideClient` does under fx, and `Chain` wraps its transport in middleware:

```go
p := httpclient.NewProvider(httpclient.ProviderParams{Logger: logger})

c, err := p(httpclient.Config{Timeout: 5 * time.Second}, httpclient.WithName("billing"))
if err != nil {
	return err
}

c.Transport = httpclient.Chain(c.Transport, userAgent("billing/1.0"))
```

The result is a plain `*http.Client`, for net/http and any SDK that takes one.

### With fx

A module that calls a service owns its client. Its `Module` provides the client with `ProvideClient` and a constructor that returns the client's Config, usually embedded in the module's own:

```go
package billing

// Config is the billing module's operator config: its client's settings.
type Config struct {
	httpclient.Config `mapstructure:",squash"`
}

var Module = fx.Module("billing",
	httpclient.ProvideClient("billing", func(c Config) httpclient.Config {
		return c.Config
	}),
	fx.Provide(fx.Annotate(NewService, fx.ParamTags(httpclient.NameTag("billing")))),
)

func NewService(c *http.Client) *Service {
	return &Service{client: c}
}
```

The app lists `httpclient.Module` once. A command that never injects the client never builds it, never calls its middleware constructors and never reads its files:

```toml
[billing]
timeout = "10s"
max_idle_conns_per_host = 32

[billing.proxy]
url = "file:///etc/billing/proxy-url"
no_proxy = ["10.0.0.0/8", ".internal"]
```

#### Middleware

`ProvideMiddleware` adds to one client's chain, in the same shape as httpserver's: lower orders run outer, undeclared counts as 0, `Ordered` sets an order at wiring time, and a constructor returning nil leaves its middleware out. Every request passes through the whole chain, each redirect hop included.

A wrapper in the ecosystem's shape, which wraps a round tripper, becomes a `Decorator`. `Chain` calls it once, so a wrapper that does setup does it once rather than per request. Wrappers rarely match the type exactly, so wire one through a closure, such as `oauth2.Transport` with the app's token source injected:

```go
httpclient.ProvideMiddleware("billing", func(src oauth2.TokenSource) httpclient.Middleware {
	return httpclient.Decorator(func(next http.RoundTripper) http.RoundTripper {
		return &oauth2.Transport{Source: src, Base: next}
	})
})
```

`oauth2.Transport` doesn't pass `CloseIdleConnections` on, so behind it `http.Client`'s `CloseIdleConnections` no longer reaches the transport.

A `ProvideMiddleware` whose name matches no `ProvideClient` fails startup with `ErrUnknownClient`, without building anything.

#### Instrumentation

When the app provides a `trace.TracerProvider`, a `metric.MeterProvider` or a `propagation.TextMapPropagator`, as [telemetry](../../telemetry/README.md)'s modules do, the Provider wraps every client's transport in otelhttp. Each round trip gets a client span, a child of the span in the request's context, and the HTTP client metrics, such as `http.client.request.duration`, and the trace context is injected into the request. There's nothing to list, and nothing to add as middleware: an app that lists telemetry has instrumented clients, and one that doesn't has none. A provider the app doesn't have is a no-op, never OpenTelemetry's global.

The instrumentation wraps the transport itself, inside every middleware, so each call a middleware makes to the next round tripper, such as a retry, and each redirect hop gets its own span. `CloseIdleConnections` still reaches the transport through it. A client built without fx is instrumented the same way when its `ProviderParams` sets any of the three. Send requests with the incoming request's context, so their spans join its trace. [docs/telemetry.md](../../docs/telemetry.md#http-servers-and-clients-instrument-themselves) says why it's shaped this way.

Set `external` on a client that calls hosts outside the system. Its requests still carry `traceparent`, but not the baggage in the request's context, so baggage set by the app's own callers doesn't reach third-party APIs. Clients that call the app's own services leave it unset and propagate both.

```toml
[payments]
external = true
```

#### Decorating the Provider

Every client `ProvideClient` provides is built through the Provider, so an `fx.Decorate` of the Provider at the app's root applies to every client. It's how fx-built clients get per-build options, such as a shorter reload interval:

```go
fx.Decorate(func(p httpclient.Provider) httpclient.Provider {
	return func(cfg httpclient.Config, opts ...httpclient.Option) (*http.Client, error) {
		return p(cfg, append(opts, httpclient.WithReloadInterval(10*time.Second))...)
	}
})
```

The client a decoration returns is wrapped in its middleware afterwards, so a transport a decoration installs runs inside the middleware. A decoration that replaces the client's transport replaces its instrumentation too.

#### Logging

Records go through the app's `*slog.Logger`, each carrying the client's name as `client`: tlsconfig's as the TLS material loads and rotates, and `proxy url loaded` and `proxy url reloaded` at Info, with `parsing proxy url failed, keeping the last good one` at Warn. The client logs nothing per request; add logging as middleware. Tracing and metrics need none: see [Instrumentation](#instrumentation).

## Test Helpers

[testing/httpclienttest](../../testing/httpclienttest/README.md) fakes the outgoing side of an app's clients: requests are answered by ServeMux pattern through the app's own codecs, every request is recorded, and a request nobody stubbed fails the test. Under fx, `Option()` decorates the Provider, so every client it builds sends through the fake beneath its own middleware; without fx, `Transport(next)` wraps a hand-built client's transport.

```go
fake := httpclienttest.New(t)
fake.Handle("GET api.test/users/{id}", httpclienttest.Value(http.StatusOK, User{ID: "42"}))

app := fxtest.New(t,
	httpclient.Module, httpnegotiation.Module,
	users.Module,
	fake.Option(),
)
```
