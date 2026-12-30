# testing/httproutertest

Serves an fx app's [http/httprouter](../../http/httprouter/README.md) servers in-process for handler tests, built from the modules the app's main lists, so a test exercises the codecs, validators, problem rendering, middleware and telemetry production runs instead of a router it assembled by hand. Handlers then only need fakes for their own dependencies.

## Configuration

None. The harness takes no settings of its own: the server's Config is whatever the test supplies to the server's module, as the app's config loader would.

Upgrading to 0.4.0: the harness requires http/httpvalidation 0.5.0, so ValidationErrors returns entries with `Path` in place of `Field` and without `Message`. A test asserting on `fields[0].Field` stops compiling: assert on `fields[0].Path`, built from `httpvalidation.NameSegment` and `httpvalidation.IndexSegment`, or on `fields[0].Path.String()` (`items.1.qty`), as [httpvalidation's 0.5.0 note](../../http/httpvalidation/README.md#configuration) says.

Upgrading to 0.3.0: the harness runs on httprouter 0.15.0 and httpserver 0.11.0, whose ProvideServer constructors return a Spec rather than a Config, and whose Provider takes the Spec. NewHandler's server is built from a zero httprouter.Spec, an empty Config with default Settings, and a server of the same name among its options fails startup on fx's error that the name is already wired.

## Exported Members

| Name | Description |
|------|-------------|
| New | Builds and starts an fx app from the test's options, which must be ones fx accepts in a module (fx.StartTimeout, fx.StopTimeout, fx.RecoverFromPanics, fx.Logger and fx.WithLogger are top-level only and fail startup), and returns an Env serving the named httpserver server's Server.Handler: its router wrapped in its httpserver middleware and, when the app has a tracer provider, meter provider or propagator, the server's telemetry, as the server serves it, with each request carrying the client IP resolver its TrustedProxies build and, when its Config enables TLS, a completed TLS connection state. Adds no module of its own, binds no socket, and builds only the named server and its dependencies. Do and Decode use the codec group as the router gets it, decorations included. The app stops when the test ends. The test's options sit in a module beneath the harness's decoration of httpserver.Provider, so the app's own decorations of it stack on it. A build or start failure, or a name no server is provided under, fails the test with fx's error; a server whose module replaced httpserver.Provider without calling it fails the test, naming the server. |
| NewHandler | Serves one handler constructor on a server of its own, named httproutertest, built from a zero httprouter.Spec, an empty Config with default Settings, with no server middleware, wrapped, when the app has a tracer provider, meter provider or propagator, in the server's telemetry, from the test's options, which must be ones fx accepts in a module, as for New. A server of the same name among them fails startup with fx's error that the name is already wired. |
| Env | Serves one server's production handler in-process. One Env serves every subtest of the test that built it. |
| Env.Do | Sends a request and returns its httptest.ResponseRecorder. The request carries the calling test's context values, without its cancellation so a request from t.Cleanup arrives live, and the server's client IP resolver. It arrives over TLS only when the server's Config enables it, whatever the target's scheme, with the host, minus any port, as the TLS server name, or none for an IP address. A nil body sends none, with no Content-Type. A string, []byte or io.Reader body is sent unchanged, under the content type WithContentType sets, if any; a *bytes.Buffer's, *bytes.Reader's or *strings.Reader's length is sent, and any other reader's is left unknown. Any other body is encoded by the first app codec, in chain order, that can encode it, under its content type, or by the first claiming the content type WithContentType sets; a body no codec can encode fails the test, naming its type. An encoded body is set after the options run, so no option can change it. Accept stays unset unless WithAccept sets it. A handler's http.ResponseController can flush, set deadlines and enable full duplex, as on a running server, though a deadline never passes; it can't hijack the connection, since there's none. |
| Env.Decode | Decodes a response's body into a target through the first app codec claiming its content type that can decode into the target, leaving the body unread. A missing or unclaimed content type, claiming codecs that can't decode into the target, and a decode error each fail the test, showing the status and the body. |
| Env.Problem | Checks a response is application/problem+json and returns its httpproblem.Details. Any other response fails the test, showing the status and the body. |
| Env.ValidationErrors | Checks a response is a problem with code validation_failed and an errors member that isn't null, and returns the member as []httpvalidation.FieldError, each path segment keeping its kind, a name or an index. Any other response fails the test, showing the status and the body. |
| RequestOption | Adjusts a request Do sends, after Do has built it, so a header an option sets wins over Do's own. A body Do encodes is set after the options, so an option can't change it; WithContentType still picks its codec. |
| WithHeader | Sets a header, replacing any value it had. Host sets the request's host, where net/http keeps it and a router reads it. |
| WithCookie | Adds a cookie to the request. |
| WithAccept | Sets the Accept header. Without it the server answers with its own default. |
| WithContentType | Sets the Content-Type header: a raw body is sent under it, and any other body is encoded by the first codec claiming it that can encode the body. |
| WithRemoteAddr | Sets the request's remote address, host:port, which the server's trusted proxies are checked against. Without it the address is 192.0.2.1:1234. |

## Usage

The harness never adds a module: a test lists what the app's main lists, the server's own module among them, with the server's Config and fakes. If it added any, a test listing the same module would fail on a duplicate provide.

### Standalone

None. The harness serves what an fx app builds, so there's nothing to use without fx; a handler built by hand can be tested with net/http/httptest directly.

### With fx

A service's server package declares its module, as main lists it:

```go
// package public
var Module = fx.Options(
	httprouter.ProvideServer("public", func(cfg Config) httprouter.Spec {
		return httprouter.Spec{Config: cfg.Router, Settings: httprouter.Settings{BodyLimit: 64 * configsize.KiB}}
	}, NewSites),
	httpserver.ProvideMiddleware("public", NewAuthMiddleware),
)
```

Its test serves that server from the same modules, the server's Config and fakes for the handlers' dependencies:

```go
func TestCreateSite(t *testing.T) {
	env := httproutertest.New(t, "public",
		httpserver.Module, httprouter.Module, httpnegotiation.Module, httpvalidation.Module,
		public.Module,
		fx.Supply(public.Config{}),
		fx.Supply(fx.Annotate(&fakeStore{}, fx.As(new(sites.Store)))),
		fx.Decorate(func() public.Authenticator { return allowAll{} }),
	)

	rec := env.Do(t, http.MethodPost, "/sites", CreateSite{Domain: "a.test"})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	var site Site
	env.Decode(t, rec, &site)
	assert.Equal(t, "a.test", site.Domain)
}
```

Auth isn't built in: supply or decorate the service's own fake gate, as the last option above does, or leave the auth middleware's module out.

A handler can be served on its own, without its package's module, on a server built from a zero router spec:

```go
env := httproutertest.NewHandler(t, sites.NewHandler,
	httpserver.Module, httprouter.Module, httpnegotiation.Module,
	fx.Supply(fx.Annotate(&fakeStore{}, fx.As(new(sites.Store)))),
)
```

Problems and validation failures read back as the app renders them:

```go
p := env.Problem(t, env.Do(t, http.MethodPost, "/sites", CreateSite{Domain: "taken.test"}))
assert.Equal(t, "site_exists", p.Code)

fields := env.ValidationErrors(t, env.Do(t, http.MethodPost, "/sites", CreateSite{}))
assert.Equal(t, "domain", fields[0].Path.String())
```

Requests can carry headers, cookies, a chosen content type or Accept, and a remote address for the trusted-proxy path:

```go
rec := env.Do(t, http.MethodGet, "/sites", nil,
	httproutertest.WithHeader("Authorization", "Bearer token"),
	httproutertest.WithAccept("application/json"),
	httproutertest.WithRemoteAddr("10.1.2.3:1234"),
)
```

A body that's a string, []byte or io.Reader goes as it is, so a test can send a malformed body:

```go
rec := env.Do(t, http.MethodPost, "/sites", `{"domain":`, httproutertest.WithContentType("application/json"))
assert.Equal(t, http.StatusBadRequest, env.Problem(t, rec).Status)
```

A server whose middleware needs infrastructure, such as a tracer provider, needs it supplied too, or a no-op for it.
