# grpc/grpcserver

Serves gRPC services for an fx app on [http/httpserver](../../http/httpserver/README.md) servers, through [connect-go v2](https://connectrpc.com/docs/go/getting-started). One call declares a server, its spec and the services it serves; plain gRPC clients connect with or without TLS, calls are bounded by their deadline and a cap, streams end cleanly when the server shuts down, and internal error text stays off the wire.

## Configuration

One Config per server, holding the server's operator config beside the gRPC server's. configloader validates it when it loads it; the Provider validates the Config it's handed too.

| Field | Type | Description |
|-------|------|-------------|
| host, port, shutdown_timeout, tls, trusted_proxies, public_endpoint | httpserver.Config | The server's operator config, squashed into the same block, validated as httpserver defines it. See [http/httpserver](../../http/httpserver/README.md#configuration). |
| reflection | bool | Serves the gRPC server reflection service, so grpcurl, Postman and other tools call the API without its protos. Off by default, since it publishes the API's schema. |

The server's message and call limits are the developer's, the same in every environment, so they're Settings in the server's Spec, beside its Config, with no mapstructure keys. Settings embeds httpserver's Settings, so the server's timeouts, drain delay and TLS reload interval sit beside the limits; see [http/httpserver](../../http/httpserver/README.md#configuration) for those.

| Field | Type | Description |
|-------|------|-------------|
| MaxMessageSize | configsize.Bytes | Bounds an incoming message, such as 8 * configsize.MiB; a larger one is refused with ResourceExhausted before it reaches the handler. Zero means 4 MiB, gRPC's own default. |
| MaxCallDuration | time.Duration | Ends a call the client's deadline hasn't ended first, with DeadlineExceeded. Zero means 5m. Lower it on a public server: a slow client can hold a stream for this long. |
| ReadTimeout, WriteTimeout | time.Duration | httpserver's settings, checked as it checks them, but they don't bound calls: MaxCallDuration replaces them, so a stream isn't cut after seconds. |
| UnencryptedHTTP2 | bool | httpserver's setting, ignored here: ProvideServer always turns it on, since gRPC clients speak HTTP/2 with prior knowledge without TLS. |

A negative MaxMessageSize or MaxCallDuration fails the server's build, named by its field path, such as Settings.MaxMessageSize; httpserver's Settings are checked by httpserver's Provider when it builds the server.

Upgrading to 0.3.0: `max_message_size` and `max_call_duration` are no longer operator config: each is the Settings field of the same name in Go (`Settings.MaxMessageSize`, `Settings.MaxCallDuration`), set in code in the server's Spec, and httpserver 0.11.0's moved keys, `read_timeout`, `read_header_timeout`, `write_timeout` and `idle_timeout`, are fields of its embedded Settings. Remove them from config files, where they now fail startup as unknown keys unless the app allows unknown keys, and from the environment, such as `MY_SVC_GRPC_MAX_MESSAGE_SIZE`: a stale variable is ignored without a word, so the limit drops to 4 MiB. A `ProvideServer` constructor returns a `grpcserver.Spec` instead of a `grpcserver.Config`, and one still returning a Config fails startup with ErrInvalidBuild; the Provider takes the Spec. The drain delay is the Spec's Settings.DrainDelay. Server and interceptor names are now lowercase letters, digits, `-` and `_` only: a capital or a dot fails startup with ErrInvalidName.

Upgrading to 0.2.0: `max_message_bytes` is now `max_message_size`, and takes a size such as 8MiB as well as a number of bytes. Rename the key in the config file, where the old one fails startup unless the app allows unknown keys, and its environment variable, such as `MY_SVC_GRPC_MAX_MESSAGE_BYTES` to `MY_SVC_GRPC_MAX_MESSAGE_SIZE`: a stale variable is ignored without a word, so the limit drops to 4 MiB.

## Exported Members

| Name | Description |
|------|-------------|
| Module | Provides the Provider, over the app's *slog.Logger when it has one, and checks at startup that every ProvideInterceptor names a provided server. List it beside httpserver.Module. |
| ProvideServer | Provides the httpserver server under a name, serving the Services the service constructors return through a handler built from the Spec a constructor returns, with the name's interceptors; the server is built from the Spec's embedded httpserver Config and Settings. The server speaks unencrypted HTTP/2 without TLS, whatever the Settings' UnencryptedHTTP2 says, and runs, takes middleware and is injected through httpserver under the same name; it's built only when something injects it. The Services are built for that server alone; a service constructor listed for two servers builds one for each, and one returning a nil Service leaves it out. An invalid name fails startup with ErrInvalidName, a name httpserver.ProvideServer also provides fails it, a constructor that doesn't return a Spec fails it in every command with ErrInvalidBuild, and so does a service constructor whose result isn't a Service. Every failure to build the server names it. Takes no fx annotations. |
| ProvideInterceptor | Adds the Interceptor a constructor builds to the named server's. The constructor returns any type implementing Interceptor and runs only when the server is built; one returning a nil Interceptor leaves it out. Fails startup with ErrUnknownServer for a name no ProvideServer provides and ErrInvalidName for an invalid one. Further fx annotations apply to the constructor after its own, for its inputs and hooks. |
| InterceptorGroup | Returns the group tag a server collects its interceptors from, group:"grpcserver:interceptor:NAME", for injecting it elsewhere. Add to it with ProvideInterceptor: registering into the group directly skips the unknown-name check. |
| Service | Registers its procedures on a server's connect.Server: Register(s *connect.Server). |
| Service.Register | Registers the service, usually by calling its generated register function with itself. A panic, such as connect's for a procedure registered twice, fails the build with ErrServiceRegistration. |
| RegisterFunc | Adapts a function taking the server's connect.Server to a Service. |
| RegisterFunc.Register | Calls the function. |
| Interceptor | Wraps every call a server serves, before any message is decoded: Intercept(next connect.ServerFunc) connect.ServerFunc. Runs once, when the server is built; per-call state belongs in the function it returns. |
| Interceptor.Intercept | Returns the function serving a call around next. |
| InterceptorFunc | Adapts a function to an Interceptor. A connect.ServerInterceptor converts to it. |
| InterceptorFunc.Intercept | Calls the function. |
| OrderedInterceptor | An Interceptor with Order() int. Lower orders run first, outermost; an Interceptor without it counts as 0. Equal orders keep their given order within a slice and run in an unspecified relative order across a server's group. |
| Ordered | Returns an Interceptor at a given order, replacing any order it declares. Given its own result, it replaces the order rather than wrapping again. |
| Provider | Builds a server's handler, an http.Handler for an httpserver server, from a Spec, Services and any Options. Validates the Config, then checks the Settings but httpserver's, leaves out a nil Service (or a nil pointer or func), and fails with ErrServiceRegistration when a service panics while registering. Skips a nil Option. A decoration passes the Options on to keep them. |
| Option | A per-build setting of a Provider. |
| WithName | Names the server: every record it logs carries the name as server. An empty name adds nothing. ProvideServer passes it for every server. |
| WithInterceptors | Adds interceptors to the server's, inside the built-in ones, lowest order outermost, keeping their given order for ties. Leaves out a nil Interceptor, a nil pointer, func, map, slice or channel behind one, and either wrapped by Ordered. Given more than once, the interceptors add up. ProvideServer passes the server's InterceptorGroup. |
| ProviderParams | NewProvider's input: an optional Logger. |
| ProviderParams.Logger | Receives the servers' records: failures the client can't see, panics with their stacks, and a warning when a call's deadlines can't be set. Nil discards them. |
| NewProvider | Returns a Provider whose servers log through ProviderParams.Logger. |
| Spec | What a gRPC server is built from: the operator's Config beside the developer's Settings. A ProvideServer constructor returns one, and the Provider takes one. |
| Spec.Config | The server's operator config, as configloader loads it. |
| Settings | A gRPC server's developer settings, embedded in its Spec: httpserver's Settings, embedded, and MaxMessageSize and MaxCallDuration. Each zero means its default; a negative limit fails the build, named by its field path. |
| Settings.Settings | The server's httpserver.Settings: its timeouts, drain delay and TLS reload interval. Its UnencryptedHTTP2 is ignored. |
| Config | A gRPC server's operator config, its httpserver server's among them, and reflection. |
| Config.Config | The server's httpserver.Config, squashed into the gRPC server's block. |
| Config.Validate | Returns the server's problems, each under its config key, as httpserver.Config.Validate reports them. configvalidator calls Validate only once every validate tag passed. |
| DefaultMaxMessageSize | 4 MiB, a configsize.Bytes, used when Settings.MaxMessageSize is zero. |
| DefaultMaxCallDuration | 5m, used when Settings.MaxCallDuration is zero. |
| ErrInvalidName | A ProvideServer or ProvideInterceptor name that's empty or holds a character other than a lowercase letter, a digit, - or _. Carries the name. fxwiring's sentinel, so it also matches another module's invalid name. |
| ErrInvalidBuild | A ProvideServer constructor that doesn't return a Spec, optionally followed by an error, such as one returning the Config. Fails startup in every command, naming the server and the types. fxwiring's sentinel. |
| ErrUnknownServer | A ProvideInterceptor naming no server ProvideServer provided. Carries the name. |
| ErrServiceRegistration | A service panicked while registering, as connect does for a procedure registered twice, or a service does for a nil dependency. Names the service's type and wraps the panic, which for a duplicate names the procedure; ProvideServer adds the server's name. |

## Usage

Every server serves calls the same way, whatever its services:

1. It answers the gRPC, gRPC-Web and Connect protocols, so plain gRPC clients work unchanged, and Connect's protocol also works over HTTP/1.1.
2. The request's span, httpserver's, is named after the procedure and records the code the client receives.
3. A streaming call ends with Unavailable when the server shuts down.
4. A failure the client receives without a message of the handler's is logged.
5. A panic is recovered, logged with its stack and answered with Internal.
6. The interceptors given run inside those, lowest order outermost, then the handler.

A call to an unknown method of a served service fails with Unimplemented through the interceptors; a call to an unknown service gets net/http's 404, which clients read as Unimplemented.

### Standalone

Build a server's handler through a Provider and serve it through an httpserver Provider from the Spec's embedded httpserver Config and Settings, with UnencryptedHTTP2 set, so plain gRPC clients reach it without TLS:

```go
spec := grpcserver.Spec{
	Config:   grpcserver.Config{Config: httpserver.Config{Port: 8081}},
	Settings: grpcserver.Settings{MaxMessageSize: 8 * configsize.MiB},
}

h, err := grpcserver.NewProvider(grpcserver.ProviderParams{Logger: logger})(
	spec,
	[]grpcserver.Service{&sites{store: store}},
	grpcserver.WithName("grpc"),
)
if err != nil {
	return err
}

settings := spec.Settings.Settings
settings.UnencryptedHTTP2 = true

s, err := httpserver.NewProvider(httpserver.ProviderParams{Logger: logger})(
	httpserver.Spec{Config: spec.Config.Config, Settings: settings, Handler: h},
	httpserver.WithName("grpc"),
)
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

Generate the service's code with `protoc-gen-go` and v2's `protoc-gen-connect-go` (`connectrpc.com/connect/v2/cmd/protoc-gen-connect-go`). A service implements the generated handler interface and `Register`, which calls the generated register function with itself:

```go
type sites struct {
	acmev1connect.UnimplementedSitesServiceHandler

	store *Store
}

func NewSites(store *Store) *sites {
	return &sites{store: store}
}

func (s *sites) Register(srv *connect.Server) {
	acmev1connect.RegisterSitesServiceHandler(srv, s)
}
```

`ProvideServer` declares the server, its spec and its services in one place. The server is httpserver's: list `httpserver.ProvideRunner` in the commands that serve it, and wire middleware that wraps the whole server through `httpserver.ProvideMiddleware`:

```go
package acme

// Config is the gRPC server's operator config.
type Config struct {
	grpcserver.Config `mapstructure:",squash"`
}

var Module = fx.Module("acme",
	fx.Provide(NewStore),
	grpcserver.ProvideServer("grpc",
		func(c Config) grpcserver.Spec {
			return grpcserver.Spec{
				Config: c.Config,
				Settings: grpcserver.Settings{
					Settings:        httpserver.Settings{DrainDelay: 5 * time.Second},
					MaxMessageSize:  8 * configsize.MiB,
					MaxCallDuration: 2 * time.Minute,
				},
			}
		},
		NewSites,
		NewUsers,
	),
)
```

```go
app := kernel.New(kernel.Options{
	// ...
	Shared: fx.Options(httpserver.Module, grpcserver.Module, acme.Module),
})

cmd.AddCommand(app.Command("serve", "Serve the gRPC API", httpserver.ProvideRunner("grpc")))
```

```toml
[grpc]
port = 8081
reflection = true
```

A gRPC server never shares a port with an httprouter server: give each its own name and port.

#### Without TLS

Without TLS the server speaks unencrypted HTTP/2 with prior knowledge beside HTTP/1.1, which is how gRPC clients connect without TLS (grpc-go's `insecure.NewCredentials()`). With TLS it negotiates HTTP/2 through ALPN. A proxy or load balancer in front must speak HTTP/2 to the server: h2c to a plaintext server, as Envoy and most cloud load balancers can, or TLS. One that speaks only HTTP/1.1 to backends breaks gRPC, though Connect's protocol still works through it.

#### Deadlines and shutdown

Each call runs under the earlier of the client's deadline and Settings.MaxCallDuration, and fails with DeadlineExceeded when either passes; the handler's context ends then. A streaming handler blocked at that moment doesn't have to watch its context: one waiting to receive stops waiting at once, and one blocked sending to a client that stopped reading is reset within a second. The request's read and write deadlines fall a second past MaxCallDuration, as a backstop for a handler that ignores its context, so httpserver's ReadTimeout and WriteTimeout don't bound calls, while ReadHeaderTimeout and IdleTimeout still apply. A middleware that hands the server a response writer without `Unwrap` hides the connection's deadlines: the call then runs under httpserver's timeouts, and the server logs a warning once.

When the server shuts down, after the drain delay in the Spec's Settings, every streaming call still open ends with Unavailable and the message "server shutting down", so clients reconnect elsewhere: the handler's context ends, a handler waiting to receive stops waiting, and one blocked sending to a client that stopped reading is reset within a second. Unary calls are left to finish within shutdown_timeout. A stream doesn't need to watch for the shutdown itself; one that ends on its context's end finishes cleanly, and Serve returns without a shutdown timeout. A stream whose handler returns at the moment its server shuts down may still be answered Unavailable rather than with the handler's own result, and the client retries it, so keep streaming handlers idempotent.

#### Errors

Only an error a handler builds with `connect.NewError` or `connect.Errorf` reaches the client with its message and details, so return one for every failure the client should understand, with a message that's safe to show:

```go
func (s *sites) Get(ctx context.Context, req *acmev1.GetRequest) (*acmev1.GetResponse, error) {
	site, err := s.store.Site(ctx, req.GetName())

	switch {
	case errors.Is(err, ErrNoSite):
		return nil, connect.NewError(connect.CodeNotFound, "site not found")
	case err != nil:
		return nil, err
	}

	return &acmev1.GetResponse{Name: site.Name}, nil
}
```

Any other error reaches the client as a bare code with none of its text: a context error as Canceled or DeadlineExceeded, an error a downstream Connect call returned as Internal, and the rest as Unknown. The server logs each at Error with the procedure, unless it's a context error after the call's own context ended, the caller's choice or the server's limit. A panic reaches the client as Internal with the message "internal error", and is logged with its stack. A Connect error the handler built is its deliberate answer and isn't logged, a cause added with `WithCause` included, so log that cause yourself when it matters.

#### Interceptors

`ProvideInterceptor` adds to one server's interceptors, which run inside the built-in ones and see every call before any message is decoded, so an auth interceptor can refuse a call from its headers alone. Declare `Order() int` where the place matters; lower runs outer:

```go
type auth struct {
	verifier *Verifier
}

func (auth) Order() int {
	return -100
}

func (a auth) Intercept(next connect.ServerFunc) connect.ServerFunc {
	return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
		info, _ := connect.CallInfoForServerContext(ctx)

		if err := a.verifier.Verify(info.RequestHeader().Get("Authorization")); err != nil {
			return connect.NewError(connect.CodeUnauthenticated, "invalid credentials")
		}

		return next(ctx, spec, stream)
	}
}

grpcserver.ProvideInterceptor("grpc", func(v *Verifier) auth { return auth{verifier: v} })
```

A `connect.ServerInterceptor` you didn't write converts with `grpcserver.InterceptorFunc`, and `Ordered` places it. A constructor whose interceptor depends on a condition known only when the server is built returns the `Interceptor` interface, nil to leave it out. A `ProvideInterceptor` whose name matches no `ProvideServer` fails startup with `ErrUnknownServer`, without building anything.

#### Reflection

Set `reflection = true` to serve the gRPC server reflection service, v1 and v1alpha. It lists every service the server serves and describes them from their generated descriptors, which register themselves when their package is imported, so nothing lists them by hand. It runs through the server's interceptors, so an auth interceptor guards it too. Reflection is bidi, so it's served over HTTP/2 only:

```sh
grpcurl -plaintext localhost:8081 list
```

#### Telemetry

grpcserver takes no telemetry providers: when the app has telemetry, httpserver instruments the server (see its [Instrumentation](../../http/httpserver/README.md#instrumentation)), and grpcserver names the request's span after the procedure, such as acme.v1.SitesService/Get, with rpc.system.name (grpc for gRPC and gRPC-Web, connectrpc for Connect), rpc.method and rpc.response.status_code, the code the client receives by its gRPC name. The span's status is an error for Unknown, DeadlineExceeded, Unimplemented, Internal, Unavailable and DataLoss. A Connect GET answered with connect's not-modified error, a 304, is recorded as OK. rpc.method reaches the HTTP server metrics too. A method no service registered is recorded as _OTHER, keeping the name the client sent on the span alone, as rpc.method_original, so a client can't add metric series. No second span is started.

#### Logging

Records go through the app's `*slog.Logger`, each carrying the server's name as `server`: `grpc call failed` at Error with the `procedure`, the `code` the client received and the `error`; `grpc handler panicked` at Error with the `procedure`, the `panic` and its `stack`; and `grpc call deadlines not set; calls run under the server's timeouts` at Warn, once, with the `error`. httpserver logs the server's own lifecycle.

The server logs no line per call. It reports each one to httpserver's [requestinfo](../../http/httpserver/README.md#what-a-request-was) when middleware asks for it, as [http/httpaccesslog](../../http/httpaccesslog/README.md) does to log a line per call: the procedure, or `_OTHER` for a method the service doesn't have, the code the client receives and that code's HTTP equivalent as the Connect protocol defines it, whichever protocol carried the call. The code is the final one: `INTERNAL` for a panic, `UNAVAILABLE` for a stream the shutdown ended, and an interceptor's own for a call it refused. A Connect GET answered as not modified is reported as `OK` with a 304. A call refused before the interceptors run, such as one whose deadline has already passed, reports nothing.
