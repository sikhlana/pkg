# http/httpserver

Named HTTP servers for an fx app. An app declares its servers once, for every command, and each command opts in to the ones it runs. A server binds its port while the app starts, serves until the app stops, then drains in-flight requests. Each server has its own ordered middleware chain and its own trusted proxies, through which every request resolves its client IP, and TLS comes from [tls/tlsconfig](../../tls/tlsconfig/README.md), with rotating key pairs and HTTP/2.

## Configuration

One Config per server, holding what follows from the operator's infrastructure: where it listens, how long it may drain, its TLS and the proxies in front of it. configloader validates it when it loads it; the Provider validates the Config it's handed too. The request timeouts, the drain delay, the TLS reload interval and unencrypted HTTP/2 are the developer's [Settings](#settings), set in code beside the Config in the server's Spec.

| Field | Type | Description |
|-------|------|-------------|
| host | string | The hostname or IP address to listen on, IPv6 written bare (::1). Empty listens on every interface. |
| port | int | The TCP port, from 0 to 65535. 0 picks a free port, which Server.Addr reports once bound, so set it explicitly in production: a forgotten port listens somewhere random rather than failing. |
| shutdown_timeout | duration | Bounds draining in-flight requests once the server is told to stop. Zero means 10s. See the note on shutdown below. |
| tls | tlsconfig.ServerConfig | Serves HTTPS when enabled, offering HTTP/2 and HTTP/1.1 through ALPN, and re-reads the key pair and client CAs as they rotate. Its problems are reported under tls. See [tls/tlsconfig](../../tls/tlsconfig/README.md) for its fields. |
| trusted_proxies | clientip.TrustedProxies | The proxies whose X-Forwarded-For entries the server believes when it resolves a request's client IP. Trusts nothing by default. See below. |
| public_endpoint | bool | Marks a server facing clients you don't control. On an instrumented server, each request's span starts a new trace linked to the caller's instead of continuing it, and the caller's baggage is dropped, so a client can't force sampling or push baggage downstream. Set it on any server that faces clients you don't control, such as a public API. Does nothing on a server that isn't instrumented. See Instrumentation below. |

A negative shutdown_timeout fails validation with ErrNegativeTimeout under its key. Plaintext servers speak HTTP/1.1 only and don't serve cleartext HTTP/2 (h2c), unless built with unencrypted HTTP/2; see [Unencrypted HTTP/2](#unencrypted-http2).

Upgrading to 0.11.0: `read_timeout`, `read_header_timeout`, `write_timeout` and `idle_timeout` are no longer operator config; they're `Settings.ReadTimeout`, `Settings.ReadHeaderTimeout`, `Settings.WriteTimeout` and `Settings.IdleTimeout` in the server's Spec, with the same defaults. Remove them from the config file, where they fail startup as unknown keys unless the app allows unknown keys, and from the environment, such as `MY_SVC_API_READ_TIMEOUT`: a stale variable is ignored without a word, so the timeout reverts to its default. `WithDrainDelay`, `WithTLSReloadInterval` and `WithUnencryptedHTTP2` are gone: set `Settings.DrainDelay`, `Settings.TLSReloadInterval` and `Settings.UnencryptedHTTP2` in each server's Spec, per server, rather than by decorating the Provider for every server at once. `UnencryptedHTTP2` moved into the Spec's embedded Settings, so a Spec literal sets it as `Settings: httpserver.Settings{UnencryptedHTTP2: true}`. The Provider takes the Spec in place of the Config and the handler, and a ProvideServer constructor returning anything but a Spec fails startup with ErrInvalidBuild. Names, of servers, middleware targets and runners, are lowercase letters, digits, `-` and `_`: one with a capital or a dot now fails startup with ErrInvalidName.

### Settings

The developer's Settings are the same in every environment, so they're code, not operator config. Each zero field means its default. The Provider checks them, reporting each problem under its field path, such as Settings.ReadTimeout; under fx, a problem fails startup in the commands that build the server.

| Field | Type | Description |
|-------|------|-------------|
| ReadTimeout | time.Duration | Bounds reading a whole request, body included. Zero means 5s. |
| ReadHeaderTimeout | time.Duration | Bounds reading a request's headers. Zero means 5s. With TLS it can bound the handshake too; see below. |
| WriteTimeout | time.Duration | Bounds writing a response, from the end of the request's headers. Zero means 10s. |
| IdleTimeout | time.Duration | Bounds the wait for a keep-alive connection's next request. Zero means 60s. |
| DrainDelay | time.Duration | How long the server keeps accepting connections once its runner's context ends, before it drains. Zero, the default, drains at once. See the note on shutdown below. |
| TLSReloadInterval | time.Duration | The least time between checks of the server's TLS files for changes, passed to tlsconfig as it is. Zero means 30s. |
| UnencryptedHTTP2 | bool | Makes a server with TLS disabled accept HTTP/2 with prior knowledge beside HTTP/1.1; see [Unencrypted HTTP/2](#unencrypted-http2). |

A negative timeout fails with ErrNegativeTimeout, a negative drain delay with ErrNegativeDrainDelay, and a negative reload interval with tlsconfig.ErrNegativeReloadInterval, whether or not TLS is enabled.

**Timeouts can't be turned off.** Zero means the default, so every server bounds reads and writes. A handler that streams (server-sent events, long polling) or takes large uploads extends its own deadlines per request with `http.ResponseController`'s `SetWriteDeadline` and `SetReadDeadline`, leaving the rest of the server protected from slow clients.

**TLS handshakes share the shortest timeout.** net/http bounds each TLS handshake by the smallest of ReadHeaderTimeout, ReadTimeout and WriteTimeout, 5s with the defaults. Lowering any of them lowers the handshake's bound too: a handshake that runs out of time, from a client on a high-latency link or with client certificates to verify, fails with an i/o timeout that's logged only at Debug. Keep all three above a second or two when serving TLS to distant clients.

**Shutdown.** When a server's runner is cancelled it first keeps accepting connections for its drain delay (Settings.DrainDelay, zero by default), so a load balancer still routing to a terminating instance reaches a server rather than a refused connection. It does so however the runner's context ended, including when another runner crashed at start, so a crashloop is slowed by the delay. Then it stops accepting and waits up to shutdown_timeout for in-flight requests, whose contexts carry the runner context's values but aren't cancelled with it. Connections still active then are closed, and the runner returns an error matching ErrShutdownTimeout, which kernelrun reports as a crash: requests were cut, and the process exits non-zero. A long-lived handler, such as a stream or a server-sent events feed, would hold the drain until it's cut, so it watches ShuttingDown and ends itself; see [Long-lived requests](#long-lived-requests). The shutdown timeout starts once the delay has passed, so keep the drain delay plus shutdown_timeout below your orchestrator's grace period (Kubernetes' terminationGracePeriodSeconds, 30s by default), so the drain finishes before a SIGKILL. With the delay set, a preStop sleep in the pod spec is unnecessary.

### trusted_proxies

Every switch is off by default, so a server trusts nothing and every request resolves to its remote address.

| Field | Type | Description |
|-------|------|-------------|
| cloudflare | bool | Trusts Cloudflare's published edge ranges, as realclientip-go lists them. Safe only when the [preconditions](../../docs/client-ip.md#preconditions) hold. |
| loopback | bool | Trusts 127.0.0.0/8 and ::1/128. |
| link_local | bool | Trusts 169.254.0.0/16 and fe80::/10. |
| private | bool | Trusts 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 and fc00::/7. |
| additional | list of strings | Trusts each IP address or CIDR range listed, without zones. An entry that is neither fails validation under its index, such as trusted_proxies.additional[1], alongside the config's other field problems. |

The remote address is the last hop: X-Forwarded-For is read only when it's trusted, and otherwise the client IP is the remote address. **Trust the ingress that forwards to the server too**, not just the proxies in front of it: trusting Cloudflare alone, behind an ingress, resolves every request to the ingress. Trust only proxies that append to the header, and check a real request before choosing; [docs/client-ip.md](../../docs/client-ip.md#which-proxies-to-trust) says which to enable for common setups. Each server's setting applies to that server only, so a public server behind Cloudflare and an internal port reached directly can trust different proxies.

## Exported Members

### httpserver

| Name | Description |
|------|-------------|
| Module | Provides the Provider and checks at startup that every ProvideMiddleware names a provided server. Builds no server itself. Takes the app's *slog.Logger when there is one. |
| ProvideServer | Provides a server under a name, built from the Spec a constructor returns, optionally with an error. Wraps the Spec's handler in that name's middleware, then builds the server through the app's Provider with WithName, so the server's, net/http's and tlsconfig's records carry the name, and a decoration of the Provider at the app's root, or in a module enclosing ProvideServer, applies to the server. The Spec's Settings apply to that server alone. Built only when something injects it. A name provided twice fails startup, a constructor returning anything but a Spec, such as the Config or a pointer to a Spec, fails it with ErrInvalidBuild, a Spec whose handler is nil (or a nil pointer or func) fails it with ErrNilHandler, every build failure names the server, and an invalid name fails it with ErrInvalidName. Further fx annotations apply to the constructor after its own, for its inputs and hooks, such as fx.ParamTags for a tagged dependency. |
| ProvideRunner | Opts a command in to running the named server as the kernelrun runner httpserver:name: binds in OnStart, serves in the runner, releases an unserved listener in OnStop. Adds the server to RunningGroup. Fails startup with ErrUnknownServer for an unknown name and ErrInvalidName for an invalid one, and with the server's own error when it can't be built, such as fx's for a missing dependency. |
| RunningGroup | The group tag, group:"httpserver:running", listing the servers the command runs, for a module that watches them, such as httphealth. Only ProvideRunner adds to it; there's no helper to add a server by hand, since one that nothing runs would never be ready. |
| Running | A member of RunningGroup: a server the command runs. |
| Running.Name | The name the server was provided under. |
| Running.Server | The server. |
| ProvideMiddleware | Adds the middleware a constructor builds to the named server's chain. The constructor returns any type implementing Middleware and runs only when the server is built. A constructor returning a nil Middleware leaves it out. Fails startup with ErrUnknownServer for an unknown name and ErrInvalidName for an invalid one. Further fx annotations apply to the constructor after its own, for its inputs and hooks, such as fx.ParamTags for a tagged dependency. |
| Spec | What a server is built from: the operator's Config, the developer's Settings and the handler. A ProvideServer constructor returns one, and a Provider takes one. |
| Spec.Config | The server's Config. |
| Spec.Settings | The server's Settings, embedded, so their fields read as the Spec's. |
| Spec.Handler | The handler the server serves, before its middleware. Must not be nil. |
| Settings | A server's developer settings, described under Settings. Zero fields mean the defaults. |
| Settings.ReadTimeout | Bounds reading a whole request. Zero means DefaultReadTimeout. |
| Settings.ReadHeaderTimeout | Bounds reading a request's headers. Zero means DefaultReadHeaderTimeout. |
| Settings.WriteTimeout | Bounds writing a response. Zero means DefaultWriteTimeout. |
| Settings.IdleTimeout | Bounds the wait for a keep-alive connection's next request. Zero means DefaultIdleTimeout. |
| Settings.DrainDelay | How long the server keeps accepting connections once its runner's context ends, before it drains. The shutdown timeout starts once it has passed. |
| Settings.TLSReloadInterval | The least time between checks of the server's TLS files for changes. Zero means tlsconfig's default, 30s. |
| Settings.UnencryptedHTTP2 | Makes a server with TLS disabled accept HTTP/2 with prior knowledge beside HTTP/1.1, as gRPC clients speak it without TLS. Changes nothing with TLS enabled, since ALPN already offers both. |
| NameTag | Returns the name tag a server is provided under: name:"httpserver:server:NAME". |
| MiddlewareGroup | Returns the group tag a server collects its middleware from, group:"httpserver:middleware:NAME", for injecting it elsewhere. Add to it with ProvideMiddleware: registering into the group directly skips the unknown-name check. |
| Provider | Builds a Server from a Spec and any Options. Validates the Config and the Settings, reads the TLS key pair and client CAs to build the TLS configuration, which re-reads files as they rotate, builds the server's client IP resolver from trusted_proxies, and fails for a nil handler (or a nil pointer or func) or a key pair that can't be loaded. Skips a nil Option. A decoration passes the Spec and the Options on to keep them. |
| Option | A per-build setting of a Provider. |
| WithName | Names the server: every record it logs, net/http's and tlsconfig's included, carries the name as server. An empty name adds nothing. ProvideServer passes it for every server; pass it yourself to a server built without fx. |
| ProviderParams | NewProvider's input: an optional Logger, and the optional providers that instrument the servers. |
| ProviderParams.Logger | Receives the servers' records, and net/http's own error reports, such as failed TLS handshakes, at Debug. Nil discards them. |
| ProviderParams.TracerProvider | Starts a server span for every request, outside every middleware, when set. Under fx, the app's trace.TracerProvider, when there is one. |
| ProviderParams.MeterProvider | Records the HTTP server metrics for every request when set. Under fx, the app's metric.MeterProvider, when there is one. |
| ProviderParams.Propagator | Extracts an incoming trace context and baggage when set. Under fx, the app's propagation.TextMapPropagator, when there is one. With any of the three set the servers are instrumented, each absent one a no-op, never OpenTelemetry's global; with none set they aren't. |
| NewProvider | Returns a Provider whose servers log through ProviderParams.Logger and are instrumented through its providers. |
| Server | An HTTP server split into Listen, Serve and Close. Building one opens no socket. Used once; safe for concurrent use. |
| Server.Listen | Binds the configured host and port and logs http server listening at Info with the bound address. Fails with ErrAlreadyListening once the server has bound, and with net.Listen's error, which names the address, when the bind fails. |
| Server.Serve | Serves on the bound listener, over TLS when enabled, until its context ends, then keeps accepting for the drain delay, and drains for up to shutdown_timeout. A listener failure during the delay ends it. Requests' contexts carry its context's values, not its cancellation, the server's client IP resolver for clientip.FromRequest, and its shutdown signal for ShuttingDown. Returns nil after a clean drain, an error matching ErrShutdownTimeout when the drain runs out of time, and a listener failure wrapped. Fails with ErrNotListening before Listen or after Close, and ErrAlreadyServing while serving. |
| Server.Close | Releases a listener Listen bound that Serve never took over. A no-op otherwise. |
| Server.Ready | Returns nil while the server serves, ErrDraining from the moment its context ends until Serve returns, and ErrNotServing before Serve takes its listener or once it has returned. Never waits on requests in flight. |
| Server.Done | Returns a channel closed once Serve has returned, however it ended, or Close has released a listener Serve never took over. A server that never bound is never done. |
| Server.Addr | Returns the bound address, with the real port, or nil before Listen. |
| Server.Handler | Returns the handler the server serves: the handler its Provider was given, inside its telemetry when it's instrumented, and exactly that handler when it isn't. Leaves out what Serve adds per connection: the client IP resolver and the shutdown signal, TLS and the timeouts. For in-process serving, such as tests; add the resolver with clientip.NewContext. Without the signal, ShuttingDown returns nil. |
| ShuttingDown | Returns a channel that closes when the server that served a request shuts down: once its runner's context has ended and its drain delay has passed, as it stops accepting connections and starts draining. Unlike Server.Ready's ErrDraining, which starts as soon as the context ends and covers the drain delay, it stays open through the delay, while the server still accepts connections. A listener failure while serving never closes it, since Serve closes every connection instead, ending their requests' contexts. Returns nil, which never closes, for a context no server gave. |
| Config | A server's operator settings. |
| Config.Validate | Returns ErrNegativeTimeout for a negative shutdown_timeout and the tls settings' own errors, each under its config key. Host, port and each trusted_proxies.additional entry are checked by their validate tags. |
| DefaultReadTimeout | 5s, used when Settings.ReadTimeout is zero. |
| DefaultReadHeaderTimeout | 5s, used when Settings.ReadHeaderTimeout is zero. |
| DefaultWriteTimeout | 10s, used when Settings.WriteTimeout is zero. |
| DefaultIdleTimeout | 60s, used when Settings.IdleTimeout is zero. |
| DefaultShutdownTimeout | 10s, used when shutdown_timeout is zero. |
| Middleware | Handles a request on its way to the handler: ServeHTTP(w, r, next). Calls next to pass it on, or writes a response and returns to end it there. next is built once per position in the chain, the same for every request. |
| OrderedMiddleware | A Middleware with Order() int. Lower orders run first, outermost. A Middleware without it counts as 0. Equal orders run in an unspecified relative order. |
| MiddlewareFunc | Adapts a function to a Middleware. |
| MiddlewareFunc.ServeHTTP | Calls the function. |
| Ordered | Returns a Middleware at a given order, replacing any order it declares. |
| Chain | Wraps a handler in middleware, lowest order outermost, keeping the given order for ties. For servers built without fx. Leaves out a nil Middleware, a nil pointer, func, map, slice or channel behind one, and either wrapped by Ordered. |
| ErrNegativeTimeout | A negative timeout: shutdown_timeout under its key, or a Settings timeout under its field path, such as Settings.ReadTimeout. |
| ErrNegativeDrainDelay | Returned by a Provider handed a negative Settings.DrainDelay, under Settings.DrainDelay. |
| ErrNilHandler | Returned by a Provider handed a nil handler, rather than serving http.DefaultServeMux. Fails startup for a ProvideServer whose Spec has no handler, naming the server. |
| ErrNotListening | Server.Serve on a server that hasn't bound, or has been closed. |
| ErrAlreadyListening | Server.Listen on a server that has bound. |
| ErrAlreadyServing | Server.Serve on a server another call is serving. |
| ErrNotServing | Server.Ready on a server that hasn't started serving, or whose Serve has returned. |
| ErrDraining | Server.Ready on a server whose context has ended while Serve still runs, through the drain delay and the drain. |
| ErrShutdownTimeout | Returned by Server.Serve when connections were still active once shutdown_timeout passed, and were closed. Deliberately doesn't match context.DeadlineExceeded, so kernelrun reports it as a crash however the run ended. |
| ErrInvalidName | A ProvideServer, ProvideMiddleware or ProvideRunner name that's empty or holds a character other than a lowercase letter, a digit, - or _. Carries the name. fxwiring's sentinel, so it also matches another module's invalid name. |
| ErrInvalidBuild | A ProvideServer constructor that doesn't return a Spec, optionally followed by an error, such as one returning the Config or a pointer to a Spec. Names the server and the types. fxwiring's sentinel, so it also matches another module's invalid build. |
| ErrUnknownServer | A ProvideMiddleware or ProvideRunner naming no provided server. Carries the name. |

### httpserver/clientip

| Name | Description |
|------|-------------|
| FromRequest | Returns a request's client IP, resolved through the trusted proxies of the server that served it, from any middleware or handler. A request no server served, or whose context a handler replaced, resolves to its remote address without its port. Resolves on every call. Assignable to Echo's IPExtractor. |
| TrustedProxies | The trust settings: Cloudflare, Loopback, LinkLocal, Private and Additional, the trusted_proxies keys above. The zero value trusts nothing. |
| Resolver | Resolves client IPs through a set of trusted proxies. The zero value trusts nothing. Immutable and safe for concurrent use. |
| New | Returns a Resolver for a TrustedProxies, copying Cloudflare's ranges when called. Returns ErrInvalidTrustedProxy for a bad Additional entry. The Provider calls it for every server; call it yourself only when serving without httpserver. |
| Resolver.ClientIP | Returns a request's client IP: when its remote address is trusted, the rightmost of the last 20 X-Forwarded-For entries, across every line, outside the trusted ranges; otherwise, or when the header is missing, every entry it looks at is trusted, or the rightmost untrusted entry doesn't parse, the remote address without its port. |
| NewContext | Returns a context carrying a Resolver, for FromRequest. The server adds its own to every request's base context. |
| ErrInvalidTrustedProxy | An Additional entry that is neither an IP address nor a CIDR range. Carries the entry and its index. |

### httpserver/requestinfo

| Name | Description |
|------|-------------|
| Info | The record of one request that the layers inside a server report its route or RPC to. The zero Info holds nothing and is ready to use. Safe for concurrent use. |
| NewContext | Returns a context carrying an Info, for a middleware to pass on. Hides an Info the context already carries, so use that one when FromContext finds it. The server itself never adds one. |
| FromContext | Returns the Info a context carries, and false when nothing records the request, so a layer has nothing to report to. |
| Info.SetRoute | Reports the route the request matched, replacing an earlier one. Keeps the Values slice it's given, so pass a copy of one that's reused. |
| Info.Route | Returns the route last reported, and false when none was. |
| Info.SetRPC | Reports the call the request made, replacing an earlier one. |
| Info.RPC | Returns the call last reported, and false when none was. |
| Route | The route a request matched. |
| Route.Template | The route as it was registered, such as /users/:id. |
| Route.Values | The request's path values, in the route's order. |
| Value | One path value. |
| Value.Name | The value's name in the route. |
| Value.Value | The value the request sent. |
| RPC | The call a request made. |
| RPC.Procedure | The full name of the method called, without a leading slash. |
| RPC.Code | The code the caller received, by its gRPC name. Empty until the call returns. |
| RPC.Status | The code's HTTP equivalent, which can differ from the status sent. Zero until the call returns. |

## Usage

### Standalone

Build a server through a Provider, bind it, and serve it until the context ends. `WithName` puts the name on its records, as `ProvideServer` does under fx. Close releases the listener if something fails before Serve takes it over:

```go
p := httpserver.NewProvider(httpserver.ProviderParams{Logger: logger})

s, err := p(httpserver.Spec{
	Config:   httpserver.Config{Port: 8080},
	Settings: httpserver.Settings{DrainDelay: 5 * time.Second},
	Handler:  httpserver.Chain(mux, recovery{logger: logger}, requestCounter{}),
}, httpserver.WithName("api"))
if err != nil {
	return err
}

if err := s.Listen(ctx); err != nil {
	return err
}

defer s.Close()

return s.Serve(ctx)
```

### With fx

A module that serves HTTP owns its server. Its Config embeds `httpserver.Config`, squashed so the server's keys sit beside the module's own, and its `Module` provides the server with `ProvideServer` and a constructor that says what to serve: the server's Config, its Settings and its handler. `ProvideServer` wraps the handler in the server's middleware and builds the server itself:

```go
package api

// Config is the API's operator settings, the server's among them.
type Config struct {
	httpserver.Config `mapstructure:",squash"`

	MaxUploadSize int64 `mapstructure:"max_upload_size" validate:"gte=0"`
}

var Module = fx.Module("api",
	fx.Provide(NewHandler),
	httpserver.ProvideServer("api", newServer),
)

func newServer(c Config, h *Handler) httpserver.Spec {
	return httpserver.Spec{
		Config:   c.Config,
		Settings: httpserver.Settings{WriteTimeout: 30 * time.Second, DrainDelay: 5 * time.Second},
		Handler:  h,
	}
}
```

A constructor that can fail building its handler returns an error after the Spec, which fails startup in the commands that build the server:

```go
func newServer(c Config, store *Store) (httpserver.Spec, error) {
	h, err := NewHandler(store, c.MaxUploadSize)
	if err != nil {
		return httpserver.Spec{}, fmt.Errorf("building handler: %w", err)
	}

	return httpserver.Spec{Config: c.Config, Handler: h}, nil
}
```

Return a `Spec` value, not a `*Spec` or the Config: anything else fails startup with `ErrInvalidBuild`, naming the server and the types.

The app's config gives each module its section, and embeds `fx.Out` so configloader provides each one on its own. Each module's Config is its own type, so no name tags are needed:

```go
type Config struct {
	fx.Out

	API   api.Config   `mapstructure:"api"`
	Admin admin.Config `mapstructure:"admin"`
}
```

```toml
[api]
port = 8443
max_upload_size = 10485760

[api.tls]
enabled = true
cert = "file:///etc/notary/tls/tls.crt"
key = "file:///etc/notary/tls/tls.key"

[admin]
host = "127.0.0.1"
port = 9090
```

Loaded under `notary`, the env names follow the keys: `NOTARY_API_PORT`, `NOTARY_API_MAX_UPLOAD_SIZE`, `NOTARY_API_TLS_CERT` and `NOTARY_API_TLS_KEY`, which take inline PEM or a `file:` URI. Loading reads none of the TLS files: they're read when a server with TLS enabled is built. The TLS section takes no `reload_interval`; the interval is developer wiring, `Settings.TLSReloadInterval`.

Embedding `httpserver.Config` gives `api.Config` its `Validate` method, so configvalidator calls it for the whole `api` section and looks no deeper for other `Validate` methods; tags on every field still run. When the module's Config holds another section with its own `Validate`, give the Config a `Validate` that checks both (see configvalidator's [Embedding a Validator](../../config/configvalidator/README.md#embedding-a-validator)):

```go
func (c Config) Validate() error {
	return errors.Join(
		configvalidator.ValidateField(&c, &c.Config),
		configvalidator.ValidateField(&c, &c.Storage),
	)
}
```

The app lists the modules once, in `kernel.Options.Shared`, and each command lists `ProvideRunner` for the servers it runs. A command that neither runs nor injects a server never builds it, its middleware or its TLS configuration, and never binds its port:

```go
app := kernel.New(kernel.Options{
	Format: log.FormatJSON,
	Config: func(path string) fx.Option {
		return configloader.Provide(configloader.Options[Config]{Name: "notary", Filename: path})
	},
	Shared: fx.Options(
		httpserver.Module,
		api.Module,
		admin.Module,
	),
})

cmd := app.RootCommand("notary", "Notarises documents")

cmd.AddCommand(
	app.Command("serve", "Serve the API and the admin endpoints",
		httpserver.ProvideRunner("api"),
		httpserver.ProvideRunner("admin"),
	),
	app.Command("serve-admin", "Serve the admin endpoints only", httpserver.ProvideRunner("admin")),
	app.Command("migrate", "Migrate the database", migrate.ProvideRunner()),
)
```

`serve` binds both ports before either runner starts, so a port in use fails startup naming the server and the address. If either server fails while serving, the other drains and the app's error names the failed runner, `httpserver:api` or `httpserver:admin`. Injecting a server elsewhere, under its `NameTag`, builds it without binding anything.

Each `ProvideRunner` also adds its server to `RunningGroup`, so a module that watches the servers a command runs, such as httphealth's readiness check, sees `api` and `admin` under `serve` and only `admin` under `serve-admin`. Inject the group through an `fx.In` field tagged with it; only `ProvideRunner` adds to it.

#### Unencrypted HTTP/2

A plaintext server speaks HTTP/1.1 only. A server whose clients speak HTTP/2 without TLS, such as gRPC clients, sets `UnencryptedHTTP2` in its Spec's `Settings`, so with TLS disabled it also accepts HTTP/2 with prior knowledge. It's per-server wiring, set by the code that knows what the server serves, never by the operator, and it applies to that server alone: the app's other plaintext servers stay HTTP/1.1-only. With TLS enabled it changes nothing, since ALPN already offers HTTP/2:

```go
func newServer(c Config, h *Handler) httpserver.Spec {
	return httpserver.Spec{Config: c.Config, Settings: httpserver.Settings{UnencryptedHTTP2: true}, Handler: h}
}
```

A server built without fx sets it the same way, in the Spec it hands the Provider.

#### Long-lived requests

A request still running when the drain's shutdown_timeout passes is cut, and the runner reports a crash. A handler that runs as long as its client stays, such as a stream or a server-sent events feed, watches `ShuttingDown` and ends itself when it closes, once the drain delay has passed, so it finishes within shutdown_timeout:

```go
func (h *Events) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	shuttingDown := httpserver.ShuttingDown(r.Context())

	for {
		select {
		case event := <-h.events:
			h.write(w, event)
		case <-shuttingDown:
			return
		case <-r.Context().Done():
			return
		}
	}
}
```

The channel stays open through the drain delay, while the server still accepts connections, and closes as the server stops accepting; `Server.Ready` reports `ErrDraining` from the start of the delay instead. A listener failure while the server serves never closes it: Serve closes every connection instead, which ends their requests' contexts, so the handler watches `r.Context().Done()` too, as above. A request no server served, such as one sent straight to `Server.Handler`, gets nil, which never closes.

#### Middleware

`ProvideMiddleware` adds to one server's chain. Most middleware doesn't care where it runs and declares no order, counting as 0:

```go
type requestCounter struct {
	count *atomic.Int64
}

func (c requestCounter) ServeHTTP(w http.ResponseWriter, r *http.Request, next http.Handler) {
	c.count.Add(1)
	next.ServeHTTP(w, r)
}

httpserver.ProvideMiddleware("api", func(m *Metrics) requestCounter {
	return requestCounter{count: m.Requests}
})
```

A constructor whose middleware depends on a condition known only when the server is built, such as a config flag, returns nil to leave it out. The constructor has to return the `Middleware` interface for that, since fx keeps whatever it's given:

```go
httpserver.ProvideMiddleware("api", func(c api.Config) httpserver.Middleware {
	if !c.CORS.Enabled {
		return nil
	}

	return newCORS(c.CORS)
})
```

A nil pointer, func, map, slice or channel behind the interface is left out the same way, and so is either wrapped by `Ordered`.

Middleware that has to run at a particular place declares `Order() int`; lower runs outer. A recovery middleware belongs outermost: net/http reports a panicking handler only through its error log, which this module logs at Debug, so without one a panic shows up as a dropped connection and a Debug record:

```go
type recovery struct {
	logger *slog.Logger
}

func (recovery) Order() int {
	return -1000
}

func (m recovery) ServeHTTP(w http.ResponseWriter, r *http.Request, next http.Handler) {
	defer func() {
		v := recover()

		switch {
		case v == nil:
		case v == http.ErrAbortHandler:
			panic(v)
		default:
			m.logger.LogAttrs(r.Context(), slog.LevelError, "handler panicked", slog.Any("panic", v))
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		}
	}()

	next.ServeHTTP(w, r)
}

httpserver.ProvideMiddleware("api", func(logger *slog.Logger) recovery {
	return recovery{logger: logger}
})
```

Middleware with equal orders run in an unspecified order, which can change between starts, so give one an order when its place matters. `Ordered` sets or overrides the order at wiring time, for middleware you didn't write. Middleware written as `func(http.Handler) http.Handler`, as most of the ecosystem's is, adapts through `MiddlewareFunc`. The adapter calls the wrapper on every request, so do its setup once, outside. Tracing and HTTP metrics aren't middleware to add: servers are instrumented when the app has telemetry (see [Instrumentation](#instrumentation)).

A `ProvideMiddleware` or `ProvideRunner` whose name matches no `ProvideServer` fails startup with `ErrUnknownServer`, without building anything.

#### Instrumentation

When the app provides a `trace.TracerProvider`, a `metric.MeterProvider` or a `propagation.TextMapPropagator`, as [telemetry](../../telemetry/README.md)'s modules do, the Provider wraps every server's handler in otelhttp. Each request gets a server span and the HTTP server metrics, such as `http.server.request.duration`, and an incoming W3C trace context is continued. There's nothing to list: an app that lists telemetry has instrumented servers, and one that doesn't has none. A provider the app doesn't have is a no-op, never OpenTelemetry's global, so an app that lists only the trace signal records no metrics, and one with only telemetry's propagator still continues the caller's trace context into its logs.

The wrap sits around the server's whole middleware chain, so every middleware, whatever its order, runs inside the span, and the measured duration covers it. Spans are named by otelhttp's default, the method; [httprouter](../httprouter/README.md) renames them after the matched route. Spans and metrics carry the server's name as `server.address` (`http.server` when it has none), with its configured port as `server.port` (none when the port is 0), rather than the request's Host header, so a client can't add metric series by varying it. A span's `client.address` is the client IP the server resolves through its `trusted_proxies`, as `clientip.FromRequest` returns it, not otelhttp's unchecked first X-Forwarded-For entry. It's set once the span has started, so a sampler, or a span processor that reads start attributes, still sees otelhttp's unchecked value. A server built without fx is instrumented the same way when its `ProviderParams` sets any of the three.

Set `public_endpoint` on a server facing clients you don't control. Its spans then start a new trace that links to the caller's span instead of continuing it, so a caller's sampled flag can't force sampling, and the caller's baggage is dropped before any middleware sees it, so the app's instrumented clients don't forward it downstream. With tracing off, or only a propagator, the caller's span context is dropped too, so its trace id doesn't reach the logs. Internal servers, called by the app's own services, leave it unset and continue their callers' traces. [docs/telemetry.md](../../docs/telemetry.md#http-servers-and-clients-instrument-themselves) says why it's shaped this way.

```toml
[api]
port = 8080
public_endpoint = true

[admin]
port = 8090
```

#### Decorating the Provider

Every server `ProvideServer` provides is built through the Provider, so an `fx.Decorate` of the Provider applies to them, such as metrics around every server's handler. fx scopes a decoration to the module that declares it and the modules inside it: declare it at the app's root, or in a module that encloses the `ProvideServer` calls it should reach. A decoration inside a sibling module, such as a `metrics` module next to `api.Module`, reaches no server and reports nothing. Pass the Spec and the build's options on, or the server loses its Settings, or its name on its records:

```go
fx.Decorate(func(p httpserver.Provider, m *Metrics) httpserver.Provider {
	return func(spec httpserver.Spec, opts ...httpserver.Option) (*httpserver.Server, error) {
		spec.Handler = m.Instrument(spec.Handler)

		return p(spec, opts...)
	}
})
```

A server's Settings, such as its drain delay and TLS reload interval, come from its own Spec, not from a decoration, so each server sets its own.

The handler a decoration wraps already runs the server's middleware, so its wrap runs outside every middleware, recovery and auth included, though still inside the server span: recovery doesn't catch a panic in the wrap, and the wrap sees the requests auth answered with a 401. Middleware that has to run inside recovery or auth belongs in `ProvideMiddleware` with an order, not in a decoration.

#### Client IP

`clientip.FromRequest` returns a request's client IP, resolved through its server's `trusted_proxies`. The server carries its resolver on every request's context, so it works in any middleware, whatever its order, and in handlers:

```go
type rateLimit struct {
	limiter *Limiter
}

func (rateLimit) Order() int {
	return -500
}

func (m rateLimit) ServeHTTP(w http.ResponseWriter, r *http.Request, next http.Handler) {
	if !m.limiter.Allow(clientip.FromRequest(r)) {
		http.Error(w, http.StatusText(http.StatusTooManyRequests), http.StatusTooManyRequests)

		return
	}

	next.ServeHTTP(w, r)
}
```

Its type is Echo's `IPExtractor`, so an Echo router served by httpserver gets the client IP from `c.RealIP()`:

```go
e.IPExtractor = clientip.FromRequest
```

A handler that replaces its request's context with one not derived from it, such as `context.Background()`, drops the resolver and gets the remote address. Serving without httpserver, build a `Resolver` with `clientip.New` and call its `ClientIP`, or put it on each request's context with `clientip.NewContext`. [docs/client-ip.md](../../docs/client-ip.md) says how resolution works and what to trust.

#### What a request was

Middleware outside a router can't see which route matched, and middleware outside an RPC server can't see which call was made or how it ended. `requestinfo` carries both outwards: the middleware puts an `Info` on the request's context, a layer inside reports to it, and the middleware reads it once the rest of the chain has returned. This one names the route of a slow request:

```go
type slowLog struct {
	logger *slog.Logger
}

func (slowLog) Order() int {
	return -2000
}

func (m slowLog) ServeHTTP(w http.ResponseWriter, r *http.Request, next http.Handler) {
	inner := r

	info, ok := requestinfo.FromContext(r.Context())
	if !ok {
		info = new(requestinfo.Info)
		inner = r.WithContext(requestinfo.NewContext(r.Context(), info))
	}

	// otelhttp names the span, and net/http removes an upload's temporary files, through the request they passed in.
	// Deferred, it also serves a middleware further out that recovers a panic.
	defer func() {
		r.Pattern, r.MultipartForm = inner.Pattern, inner.MultipartForm
	}()

	start := time.Now()

	next.ServeHTTP(w, inner)

	if route, routed := info.Route(); routed && time.Since(start) > time.Second {
		m.logger.WarnContext(r.Context(), "slow request", slog.String("route", route.Template))
	}
}
```

It uses the `Info` another middleware has already added, when there is one, since a second would hide the first from the layers inside. A layer finds the `Info` with `FromContext`, however many middleware copied the request in between, and reports nothing when there's none. A handler behind a router that doesn't report, such as `http.ServeMux`, can do it itself:

```go
func (h *Users) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	if info, ok := requestinfo.FromContext(r.Context()); ok {
		info.SetRoute(requestinfo.Route{
			Template: "/users/{id}",
			Values:   []requestinfo.Value{{Name: "id", Value: id}},
		})
	}

	h.write(w, id)
}
```

A path value can be a secret, such as a reset token, so mask the values before logging them: [url/urlmask](../../url/urlmask/README.md)'s `Masker.Param` takes the name and the value. A middleware that answers before the handler has returned, as a timeout does, can read the `Info` while the handler still reports to it.

#### Logging

Records go through the app's `*slog.Logger`, each carrying the server's name as `server`: `http server listening` at Info with the bound `address`, `http server draining` at Info as soon as the runner's context ends, with the `drain_delay` it keeps accepting for before it stops accepting, and `http server stopped` at Debug after a clean drain. net/http's own error reports, such as TLS handshakes from scanners, are logged at Debug through the same logger and never reach the standard library's `log` package. tlsconfig logs key pair loads and rotations with their file paths, through the same named logger, so with several TLS servers each rotation names its server. A server built without fx carries a name when it's built with `WithName`.
