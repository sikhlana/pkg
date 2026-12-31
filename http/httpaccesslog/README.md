# http/httpaccesslog

Logs one line for each request on the httpserver servers an app adds it to, HTTP or gRPC, with the route, the status the caller understands and a call's code. Values from the URL are masked unless the developer lists their names as safe to show, and the path is never logged.

## Configuration

One Config per logged server, the operator's: which requests to log and at what level. configloader validates it when it loads it; the Provider validates the Config it's handed too. The names whose values are shown are the developer's, in code: the server's in its [Settings](#settings), beside the Config in the Spec, and a handler's where it registers its routes (see [Showing values](#showing-values)).

| Field | Type | Description |
|-------|------|-------------|
| min_status | int | The lowest status logged, from 100 to 599, such as 500 for server errors alone. Zero, the default, logs every request. A request that was aborted is logged whatever it is. |
| level | slog.Level | The level every line is logged at, whatever its status: debug, info, warn or error. The default is info, and any other level, such as info+2 or 500, fails startup. An app logging at Info shows no debug line until it's started with its debug flag; see [Production](#production). |

There's no key to turn the log off: an app that wants no access log on a server doesn't add it, and `level: debug` hides it wherever the app logs at Info.

### Settings

The developer's Settings are the same in every environment, so they're code, not operator config. The Provider checks them, reporting each problem under its field path, such as Settings.Show[0]; under fx, a problem fails startup in the commands that build the server.

| Field | Type | Description |
|-------|------|-------------|
| Show | []string | The names whose values are logged as they are on every route of the server, path values and query values alike. A handler lists the rest for its own routes; any other value is logged as \*\*\*. An empty name fails the build. See [Showing values](#showing-values). |

## Exported Members

### httpaccesslog

| Name | Description |
|------|-------------|
| Module | Provides the Provider, over the app's *slog.Logger when it has one. List it beside httpserver.Module. |
| ProvideMiddleware | Logs the requests of the httpserver server with the given name, through an access log built from the Spec a constructor returns. Fails startup in every command with httpserver's ErrUnknownServer for a name no server has, ErrInvalidName for an invalid one and ErrInvalidBuild for a constructor returning anything but a Spec, and fails it when one server is given two. Further fx annotations apply to the constructor after its own, for its inputs and hooks, such as fx.ParamTags for a tagged dependency. |
| Spec | What an access log is built from. A ProvideMiddleware constructor returns one, and a Provider takes one. |
| Spec.Config | The operator's Config. |
| Spec.Settings | The developer's Settings, embedded. The zero Settings shows no value. |
| Settings | An access log's developer settings, described under Settings. |
| Settings.Show | The names whose values are safe to log as they are on every route of the server. |
| Show | Lists names as safe to show for the request a context belongs to, beside the server's. Calls add up, and an empty name is left out. The names count for the route matched when they're listed, and no longer once another is reported. Does nothing without an access log. |
| Config | One server's operator settings. |
| Provider | Builds a Middleware from a Spec and any Options. Validates the Config and the Settings. Skips a nil Option. |
| Option | A per-build setting of a Provider. |
| WithName | Names the server: every line carries the name as server. An empty name adds nothing. ProvideMiddleware passes it for every server; pass it yourself to one built without fx. |
| ProviderParams | NewProvider's input. |
| ProviderParams.Logger | Receives the lines. Nil logs nothing. |
| NewProvider | Returns a Provider whose access logs write to ProviderParams.Logger. |
| Middleware | An httpserver middleware that logs one line for each request it passes on, once the rest of the chain has returned. |
| Middleware.Order | Returns -2000, which places it outside a recovery middleware and auth. |
| Middleware.ServeHTTP | Passes the request on and logs it, or passes it straight through when the logger doesn't handle the configured level. |
| ErrInvalidName | A ProvideMiddleware name that's empty or holds a character other than a lowercase letter, a digit, - or _. Carries the name. fxwiring's sentinel, so it also matches another module's invalid name. |
| ErrInvalidBuild | A ProvideMiddleware constructor that doesn't return a Spec, optionally followed by an error, such as one returning the Config. Names the server and the types. fxwiring's sentinel, so it also matches another module's invalid build. |

### httpaccesslog/route

Apart from the module's root, so an app with no Echo router doesn't build Echo.

| Name | Description |
|------|-------------|
| Show | Returns Echo middleware that lists names as safe to show for each request it handles, through httpaccesslog.Show. On a handler's group it covers the routes added after it, and on a route that route alone. Lists nothing for a request that matched no route. |

## Usage

### Standalone

Build the middleware through a Provider and put it in the server's chain, which places it by its order. `WithName` puts the server's name on its lines, as `ProvideMiddleware` does under fx:

```go
p := httpaccesslog.NewProvider(httpaccesslog.ProviderParams{Logger: logger})

accessLog, err := p(httpaccesslog.Spec{
	Config:   httpaccesslog.Config{MinStatus: http.StatusInternalServerError},
	Settings: httpaccesslog.Settings{Show: []string{"page"}},
}, httpaccesslog.WithName("public"))
if err != nil {
	return err
}

handler := httpserver.Chain(router, accessLog, recovery{logger: logger})
```

### With fx

List the Module once, and add the access log to each server that should have one. No other server logs anything. Its Config is a section of the server's own:

```go
type Config struct {
	httprouter.Config `mapstructure:",squash"`

	AccessLog httpaccesslog.Config `mapstructure:"access_log"`
}

fx.Options(
	httpserver.Module, httprouter.Module, httpaccesslog.Module,
	httprouter.ProvideServer("public", newServer, NewUsers),
	httpaccesslog.ProvideMiddleware("public", func(c Config) httpaccesslog.Spec {
		return httpaccesslog.Spec{
			Config:   c.AccessLog,
			Settings: httpaccesslog.Settings{Show: []string{"page"}},
		}
	}),
)
```

```toml
[public]
port = 8080

[public.access_log]
min_status = 500
```

Nothing connects the router or the gRPC server to the access log: [httprouter](../httprouter/README.md), from 0.18.0, and [grpcserver](../../grpc/grpcserver/README.md), from 0.4.0, report what a request was to httpserver's [requestinfo](../httpserver/README.md#what-a-request-was), which the access log reads.

#### What a line holds

Each line's message is `http request`. It's logged through the app's `*slog.Logger` once the request has been handled, with the request's context, so a log middleware that adds trace ids adds them here too:

| Key | Value | Present |
|-----|-------|---------|
| server | The server's name | With a name |
| method | The HTTP method | Always |
| route | The matched route's template, such as /users/:id | When a route was reported |
| params | A group of the route's path values by name, masked | When the route has any |
| query | The query, masked | When there is one |
| procedure | The RPC's procedure, such as acme.v1.SitesService/Get | For an RPC |
| code | The code the caller received, by its gRPC name | For an RPC that returned |
| status | The status sent, or an RPC's code as its HTTP equivalent | Unless the request was aborted before one was sent |
| duration | From the request reaching the middleware until its handler returned | Always |
| response_size | The bytes of body the handler wrote | Always |
| client_ip | The client IP, resolved through the server's trusted_proxies | Always |
| user_agent | The User-Agent header | When one was sent |
| aborted | true | When a panic left the middleware |

It holds nothing else from the request: no other header, no body or message field, and no error's text. The failure's own record, from httprouter or grpcserver, says what went wrong. The client IP can be personal data, so keep the lines no longer than you may keep that. A client chooses its query's names, so a secret sent as a name, such as `?sk_live_abc`, is masked, but one sent as a name with a value, such as `?sk_live_abc=1`, is logged.

The access log runs outside a recovery middleware at -1000 and auth, so a recovered panic is logged as the 500 the client got, and a refusal as its 401. A panic nothing recovers, such as `http.ErrAbortHandler`, is logged with `aborted` whatever `min_status` is, and carries on.

#### Production

Staging usually logs every request at Info, which is the default. An app that logs at Info in production too has two set-ups to choose from:

- `level: debug` shows nothing until a run is started with the app's debug flag, then every request. What it leaves out until then is every line, and some failures have no other: a Connect error a gRPC handler built, such as its own `Internal`, a stream the shutdown ended, and a 5xx that a handler, or middleware ahead of the router, wrote itself.
- `min_status: 500` at Info keeps a line for each request whose logged status is a 5xx, and for each aborted one. It leaves out a request that failed after its 200 went out, whose error httprouter logs when the handler returns it, and the calls connect refuses before the interceptors run, which are logged as the 200 they were answered with.

```toml
# Nothing, until a run is started with --debug.
[public.access_log]
level = "debug"

# Server errors and aborted requests alone.
[private.access_log]
min_status = 500
```

Every line has the one level, whatever its status, since most failures already have an Error record of their own, and a second would alert twice for one request.

#### Showing values

Every value from the URL is logged as `***` until someone lists its name, so a name nobody thought of shows up as a `***` the first time you need it, rather than as a leaked token. List the names that help you debug and are safe to keep, in one of two places, by how widely the name is safe.

`Settings.Show` is for names whose values are safe on every route of the server, such as a page number:

```go
httpaccesslog.Settings{Show: []string{"page"}}
```

Everything else goes with the routes it's safe on, where the handler registers them. An `id` can be a number on one route and an invitation's secret on another, and only the code that owns the route knows which. [httpaccesslog/route](#httpaccesslogroute)'s `Show` is Echo middleware that lists names for a handler's routes, through its group, or for one of them:

```go
func (h *Users) Register(g *echo.Group) {
	g.Use(route.Show("id"))

	g.GET("/users/:id", h.get)
	g.GET("/users/:id/posts", h.posts, route.Show("sort"))
}
```

With both, `GET /users/42/posts?page=2&sort=name&email=a@b.c` logs `params.id` as `42` and `query` as `page=2&sort=name&email=***`, while `/invites/:id`, registered by a handler that lists nothing, still logs its `id` as `***`. `g.Use` covers only the routes added to the group after it, so call it first. A handler lists its names whether or not its server has an access log.

Put `route.Show` ahead of a guard or a limiter, so its names also count for the requests those refuse. The values of a request refused before it, by a guard ahead of it, the body limit or CSRF, stay masked:

```go
g.GET("/orders/:id", h.get, route.Show("id"), h.guard.Middleware())
```

A handler outside Echo lists names for the request it's serving, with `httpaccesslog.Show`:

```go
func (h *Search) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	httpaccesslog.Show(r.Context(), "sort")

	h.search(w, r)
}
```

The lists add up, and none takes a name out of another. Path values and query values share them, and names match exactly, case included, as [url/urlmask](../../url/urlmask/README.md) compares them. A handler's names belong to the route that was matched when it listed them: a router inside that route reports its own, whose `:id` is another value, so the outer handler's names don't count for it, and neither do names listed before routing. A router that reports no route, such as a plain Echo router or an `http.ServeMux`, is the exception: inside a reported route, its handlers' names count for that route, so one that lists `id` inside `/invites/:id/*` shows the invite's.

`route.Show` lists nothing for a request that matched no route. That matters on a plain Echo router, which runs a group's middleware for those too; httprouter turns that off. A not-found handler that wants names shown calls `httpaccesslog.Show` itself.

Two names don't belong in any list. On a gRPC server, never list `message`: a Connect GET request carries its whole message in that query parameter. And `*` doesn't mean everything: it's the name of a mounted path's remainder, as `httprouter.Mount` routes one, so listing it logs the rest of the path, which can hold a token.

#### RPCs

A failed gRPC call is an HTTP 200 with its code in the trailers. The line's `status` is the code's HTTP equivalent instead, as the Connect protocol defines it, so `INTERNAL` is a 500, and `min_status` and a search on `status` find it. That differs from a load balancer's log, which records the 200 on the wire; `code` marks the line as a call.

connect refuses some calls before any interceptor runs: an unsupported compression, a malformed timeout or a deadline that has already passed. grpcserver never sees them, so they're logged as the HTTP response they got, a 200 over gRPC, with no `procedure` or `code`.

A Connect GET that a handler answers with connect's not-modified error is logged as `code=OK` and `status=304`, so `min_status: 500` leaves a service's ETag revalidations out.

#### Requests without a route

The path is never logged, matched or not. When a route matched, its template and masked values say all the path does. When none did, nothing knows which segment is a secret, and `/reste/8F3A1C` is a mistyped reset link. The request's span has the path when you need it.

A server whose handler doesn't report a route, such as an `http.ServeMux`, logs none. The handler can [report it itself](../httpserver/README.md#what-a-request-was).

#### Streams and hijacked connections

A line is logged when the handler returns, so a stream has one line at its end, with its whole duration, and none while it runs. A hijacked connection, such as a WebSocket, is logged the same way when its handler returns: as a 101, or as a 200 when the library writes the handshake to the connection itself. What it sends once hijacked isn't in `response_size`, and a status written after the hijack isn't logged, since the client never gets it: a handler that returns its failed read's error to httprouter when the client leaves logs no 500 here, though httprouter still logs the error.
