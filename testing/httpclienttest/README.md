# testing/httpclienttest

Fakes the outgoing side of an app's [http/httpclient](../../http/httpclient/README.md) clients for tests: requests are answered by ServeMux pattern through the app's own codecs, every request is recorded, and a request nobody stubbed fails the test, so client code is tested without the network but with the client, middleware and encoding production runs.

## Configuration

None. The fake takes no settings of its own: under fx each client is still built from whatever Spec its constructor returns, Config and Settings alike, as in production.

## Exported Members

| Name | Description |
|------|-------------|
| New | Returns a Fake belonging to a test: its failures, stray requests among them, fail that test. Codecs NewNegotiator rejects fail the test at once. |
| Option | Sets up a Fake that New returns. |
| WithCodecs | Gives the fake the codecs Value answers encode with and Record.Decode decodes through, for a fake used without fx. Under fx, Fake.Option replaces them with the app's codec group. A fake without codecs fails the test on a Value answer or a Record.Decode. |
| Fake | Answers, records and polices the requests of the clients sending through it. Safe for concurrent use: clients may send from any goroutine while the test registers answers. |
| Fake.Handle | Answers requests matching a net/http ServeMux pattern, such as GET api.test/users/{id}: an optional method, an optional host and a path with wildcards. The host is the one the request goes on the wire with, its Host or else its URL's host, without the port, and an empty path matches as /. The most specific pattern wins, a GET pattern answers HEAD without a body, and the query takes no part. A pattern ServeMux rejects, one conflicting with another, one whose host has a port, which could never match, and a nil answer each fail the test, naming the pattern. A matched request whose context has already ended is recorded and gets the context's error, as from a real transport. |
| Fake.AllowStray | Lets requests matching any of the given patterns, and no answer's pattern, through to the wrapped round tripper unchanged, and records them. With nothing wrapped they're strays. Patterns match hosts without their port, so use 127.0.0.1/ for an httptest server, not its URL's host and port. |
| Fake.Transport | Returns a round tripper that answers through the fake and sends allowed strays through the one given, which may be nil. Its CloseIdleConnections reaches the wrapped one. |
| Fake.Option | Returns an fx option decorating httpclient.Provider: the real Provider builds each client from its Spec, so an invalid Config or invalid Settings fail as in production, then the fake wraps its transport, beneath the client's middleware. The fake answers through the app's codec group, decorations included. |
| Fake.Requests | Returns every request the fake handled, answered or stray, in the order sent. |
| Fake.Matched | Returns the requests matched by one pattern, exactly as registered, in the order sent. |
| Record | One request as the client sent it. |
| Record.Pattern | The pattern that matched the request: an answer's, an exhausted Sequence's included, or an allowed stray's. Empty when none matched. |
| Record.Method | The request's method, GET for one sent with an empty method, as net/http sends it. |
| Record.URL | The request's URL. |
| Record.Header | A copy of the request's header, with every client middleware's headers. |
| Record.Body | The request's whole body, nil without one or with an empty one. |
| Record.Decode | Decodes the body through the first of the fake's codecs claiming its Content-Type that can decode into the target. A missing or unclaimed content type, an empty body, claiming codecs that can't decode into the target, and a decode error each fail the test, showing the content type and the body. |
| Answer | How the fake answers a pattern's requests. Only this package's constructors make one. |
| Response | An Answer with a status, headers and, for Body and Value, a body. A HEAD request gets the status and headers without the body. |
| Response.WithHeader | Returns a copy of the response with a header value added, for a Retry-After or the like. A Content-Length set here goes out as it is to a HEAD request, as the response's length, and on a 304, so a test can give a size without the body; without one a response carries its body's length. On any other response one that isn't the body's length fails the test, naming the method, URL and pattern, and the client gets an error matching ErrNotFaked. |
| Status | Answers with a status and an empty body. |
| Body | Answers with a status and bytes unchanged under a content type, whatever the codecs. An empty content type sends no Content-Type. |
| Value | Answers with a status and a value encoded as httpnegotiation.Respond would: by the codec best matching the request's Accept among those able to encode it, or the first without one. An Accept nothing on offer matches fails the test, naming the header and the types on offer, and the client gets an error matching httpnegotiation.ErrNotAcceptable. Any other encoding failure fails the test the same way. |
| FailedConnection | Fails the request with a *net.OpError for a TCP dial wrapping syscall.ECONNREFUSED, so network-error checks and retry policies treat it as a real refused connection. |
| Delay | Answers with another answer after a delay, or fails the request with its context's error as soon as the context ends, so client timeouts and caller deadlines apply. |
| Sequence | Answers a pattern's requests with its answers in turn, one each. A request after the last is a stray, recorded under the pattern, and its client gets an error matching both ErrNotFaked and ErrSequenceExhausted. |
| Func | Answers with the Answer a function picks from the request, given as the pattern matched it, so PathValue reads its wildcards and its Body holds the whole body. A nil pick, a pick returning nil, and a nil answer in a Sequence or Delay each fail the test, naming the method, URL and pattern, and the client gets an error matching ErrNotFaked. |
| ErrNotFaked | The error a client gets for a request the fake couldn't answer, after it has failed the test: a stray, a request an exhausted Sequence matched, one whose answer turned out nil, or one whose answer's Content-Length contradicts its body. It carries the method and URL. |
| ErrSequenceExhausted | The error, besides ErrNotFaked, a client gets for a request matched by a Sequence with no answers left. |

## Usage

A request no pattern matches fails the test at the moment it's sent, naming its method and URL, and the client's call returns an error matching ErrNotFaked. So does one whose URL lacks an http or https scheme or a host, such as a client whose base URL is missing from its config, since no transport could send it. Failing the test, not only the call, catches code that logs and drops the error, and retry loops that give up quietly.

Patterns are net/http ServeMux patterns, matched by a ServeMux the fake owns:

- the host is the one the request goes on the wire with, its Host header when it sets one, without the port, and a pattern whose host has a port fails the test, so api.test/users matches https://api.test:8443/users, and https://10.0.0.1/users sent with Host api.test;
- an empty path matches as /, as it's sent, so api.test/{$} answers https://api.test, and a REST client whose base URL has no path;
- a GET pattern answers HEAD requests too, with the answer's status and headers and no body;
- a path the mux would redirect, such as /users against a /users/ pattern, is a stray rather than a redirect;
- the query string takes no part; a Func answer can branch on it.

### Standalone

Wrap a client's transport, giving the fake the codecs Value answers and Record.Decode use:

```go
func TestFetchUser(t *testing.T) {
	fake := httpclienttest.New(t, httpclienttest.WithCodecs(httpnegotiation.JSON{}))
	fake.Handle("GET api.test/users/{id}", httpclienttest.Func(func(r *http.Request) httpclienttest.Answer {
		return httpclienttest.Value(http.StatusOK, User{ID: r.PathValue("id")})
	}))
	fake.Handle("POST api.test/users", httpclienttest.Sequence(
		httpclienttest.Status(http.StatusServiceUnavailable).WithHeader("Retry-After", "0"),
		httpclienttest.Value(http.StatusCreated, User{ID: "7"}),
	))

	client := users.NewClient(&http.Client{Transport: fake.Transport(nil)})

	u, err := client.Fetch(t.Context(), "42")
	require.NoError(t, err)
	assert.Equal(t, "42", u.ID)

	_, err = client.Create(t.Context(), CreateUser{Name: "a"})
	require.NoError(t, err)

	records := fake.Matched("POST api.test/users")
	require.Len(t, records, 2, "the 503 was retried")

	var sent CreateUser

	records[1].Decode(t, &sent)
	assert.Equal(t, "a", sent.Name)
}
```

Passing a real transport, `fake.Transport(http.DefaultTransport)`, lets allowed strays out, such as requests to a local httptest server:

```go
fake.AllowStray("127.0.0.1/")
```

### With fx

`Option()` sits beside the app's modules. Every client the app's httpclient.Provider builds then sends through the fake, beneath its own middleware, so middleware headers reach the records and httprestclient clients and their retries go through the fake too:

```go
func TestBilling(t *testing.T) {
	fake := httpclienttest.New(t)
	fake.Handle("POST billing.internal/v1/invoices", httpclienttest.Value(http.StatusCreated, Invoice{ID: "inv_1"}))

	var svc *billing.Service

	app := fxtest.New(t,
		httpclient.Module, httprestclient.Module, httpnegotiation.Module,
		billing.Module,
		fx.Supply(billing.Config{Config: httprestclient.Config{BaseURL: "https://billing.internal/v1"}}),
		fake.Option(),
		fx.Populate(&svc),
	)
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	_, err := svc.Invoice(t.Context(), 100)
	require.NoError(t, err)

	records := fake.Matched("POST billing.internal/v1/invoices")
	require.Len(t, records, 1)
	assert.NotEmpty(t, records[0].Header.Get("Authorization"), "billing's auth middleware ran")
}
```

With httproutertest, a handler that calls an upstream is tested with both fakes: the inbound side served in-process and the outbound side faked. The test's options already sit in httproutertest's own module, so the fake's decoration of httpclient.Provider doesn't clash with httproutertest's of httpserver.Provider:

```go
fake := httpclienttest.New(t)
fake.Handle("GET billing.internal/v1/invoices/{id}", httpclienttest.Value(http.StatusOK, Invoice{ID: "inv_1"}))

env := httproutertest.New(t, "public",
	httpserver.Module, httprouter.Module, httpnegotiation.Module,
	httpclient.Module, httprestclient.Module,
	public.Module, billing.Module,
	fx.Supply(public.Config{}, billingConfig),
	fake.Option(),
)
```

Limits under fx:

- **One decoration of httpclient.Provider per scope.** fx rejects two in one scope, so an app that decorates the Provider itself puts either decoration in an fx.Module. A decoration applies only to clients provided in its own scope or beneath, so list `Option()` at or above the modules providing the clients.
- **Every Provider build is faked**, not only httpclient.ProvideClient's: httpbroadcast's publisher builds its client through the Provider too, so a test listing httpbroadcast sees its publishes as strays unless it stubs them or allows them with AllowStray.
- **A client's transport becomes the fake's own type.** An app decoration nested beneath the fake's that type-asserts the transport to *http.Transport no longer finds one.
- **Records carry no headers the instrumentation injects**, such as traceparent: the fake sits above the client's instrumentation, and faked requests get no client spans.
- **Waits are real.** Retry backoff and Delay take wall time; httprestclient's README says how to keep them short.
