# http/httprestclient

REST clients for an fx app on [resty](https://resty.dev), as a layer over [http/httpclient](../httpclient/README.md). One call declares a client by name with its base URL and retry policy, and the httpclient client of the same name, built from the same spec, carries its requests, so the transport, TLS, proxy and middleware stay httpclient's.

## Configuration

One Config per client. It embeds httpclient's Config, so a client's tls, proxy and external keys sit beside its base URL in one block; see [http/httpclient](../httpclient/README.md#configuration) for those. configloader validates it when it loads it; the Provider checks the whole Spec it's handed too, the Config and the Settings, reporting every problem together.

| Field | Type | Description |
|-------|------|-------------|
| base_url | string | The absolute http or https URL a request's relative URL is joined under, whether or not the path starts with a slash, keeping the request's query. It can't carry a query or a fragment of its own, and a host without a scheme, such as localhost:8080, fails validation. A request with an absolute URL goes to that URL unchanged. Required. |

The retry policy is the developer's, since whether a call is safe to retry is the code's to say, and so are the httpclient client's timeouts and pool limits: they're Settings in the client's Spec, beside its Config, with no mapstructure keys. Settings embeds httpclient's Settings, so its Timeout, MaxIdleConnsPerHost and the rest sit beside the retry fields; see [http/httpclient](../httpclient/README.md#configuration) for those.

| Field | Type | Description |
|-------|------|-------------|
| RetryCount | int | How many times a failed request is retried. Zero turns retry off: each request is sent once, whatever the answer. |
| RetryWaitTime | time.Duration | The least wait between attempts. Zero means 100ms, or RetryMaxWaitTime when that's set and smaller. |
| RetryMaxWaitTime | time.Duration | The most wait between attempts, which a Retry-After header can exceed. Zero means 2s or RetryWaitTime, whichever is larger. A non-zero value below RetryWaitTime fails the build. |
| RetryAllowNonIdempotent | bool | Lets requests with a non-idempotent method, such as POST or PATCH, retry too. No effect while RetryCount is zero. |

A negative count or wait fails the client's build, named by its field path, such as Settings.RetryCount. Every problem with a spec is reported at once, as one configvalidator.Errors: the Config's under their keys, the embedded keys' and the tls section's included, and the Settings' under their field paths, the embedded httpclient settings' included, such as Settings.Timeout.

Upgrading to 0.6.0: `retry_count`, `retry_wait_time`, `retry_max_wait_time` and `retry_allow_non_idempotent` are no longer operator config: each is the Settings field of the same name in Go (`Settings.RetryCount`, `Settings.RetryWaitTime`, `Settings.RetryMaxWaitTime`, `Settings.RetryAllowNonIdempotent`), set in code in the client's Spec, and the embedded httpclient keys that httpclient 0.5.0 moved, such as `timeout` and `max_idle_conns_per_host`, are fields of its embedded Settings. Remove them from config files, where they now fail startup as unknown keys unless the app allows unknown keys, and from the environment, such as `MY_SVC_BILLING_RETRY_COUNT`: a stale variable is ignored without a word, and the client falls back to its Settings or the defaults, so a client that retried stops retrying. A `ProvideClient` constructor returns an `httprestclient.Spec` instead of an `httprestclient.Config`, and one still returning a Config fails startup with ErrInvalidBuild; the Provider takes the Spec. Client names are now lowercase letters, digits, `-` and `_` only: a capital or a dot fails startup with ErrInvalidName.

**What retries.** With RetryCount above zero, a request retries on a refused or reset connection, a temporary network error such as a timeout before the response headers arrive, a 429, and a 5xx other than 501. It doesn't retry another status, a 501, a TLS certificate verification failure, or a timeout while the response body is read, since the server may already have acted on the request. Waits back off with jitter between RetryWaitTime and RetryMaxWaitTime.

**Retry-After isn't capped.** A 429 or 503 with a Retry-After header, in seconds or as an HTTP date, waits as long as the header asks, past RetryMaxWaitTime. A server asking for an hour is waited on for an hour. Put a deadline on the context of any request that retries.

**Timeout bounds each attempt.** The embedded httpclient Timeout applies to every attempt on its own, so a request can take up to (RetryCount + 1) × Timeout plus the waits. The request's context bounds the whole request, retries and waits included.

**A retry starts with an empty error result.** The value given to SetResultError, or the one resty makes of a client's own type, holds the last answer's fields only, and none once a retry succeeds. It's emptied as the next attempt starts, so a request whose context ends during the wait keeps the answer it got. A value filled in before the request goes out loses what it held when the request retries.

**TLS and pools come from httpclient's.** Set them in the embedded Config's tls keys and the embedded Settings' pool limits, not through resty: with telemetry in the app the client's transport is instrumented and isn't an `*http.Transport`, so resty's transport-typed helpers, such as HTTPTransport, SetTLSClientConfig and SetRootCertificates, return ErrNotHttpTransportType or only log.

**Read bodies in a way that reports errors.** Decode responses through SetResult or SetResultError, or read res.Body yourself and check the error. res.String() and res.Bytes() read the body lazily and discard a read error, so a body cut off by the timeout or a reset connection comes back empty or truncated with no error.

## Exported Members

| Name | Description |
|------|-------------|
| Module | Provides the Provider. Builds no client itself. List it beside httpclient.Module. |
| ProvideClient | Provides a REST client under a name, built from the Spec a constructor returns, optionally with an error. Checks the whole Spec first, so every problem with it is reported whichever client is injected, then declares the httpclient client of the same name from the Spec's embedded httpclient Config and Settings, and builds the REST client through the app's Provider around it, so a decoration of the Provider at the app's root applies to it. Nothing is built unless something injects either client. Every build failure names it. Fails startup with ErrInvalidName for an invalid name, when a name is provided twice, and in every command with ErrInvalidBuild for a constructor that doesn't return a Spec. Further fx annotations apply to the constructor after its own. |
| NameTag | Returns the name tag a REST client is provided under: name:"httprestclient:client:NAME". |
| Provider | Builds a *resty.Client from a Spec around a given *http.Client. Checks the Spec, reporting every problem with its Config and its Settings together, and fails with ErrNilClient for a nil client. Sets the base URL and, with Settings.RetryCount above zero, the retry policy, and discards resty's own logging. Leaves the given client as it is. Encodes and decodes through the codecs' chains, and fails with httpnegotiation.ErrDuplicateMediaType when two of equal order claim overlapping media types. |
| ProviderParams | NewProvider's input: the codecs. |
| ProviderParams.Codecs | The codecs every REST client encodes and decodes through: the app's httpnegotiation.CodecGroup under fx, where httpnegotiation.Module plugs in JSON. Without a codec claiming application/json, JSON stays resty's own. A nil codec is left out. |
| NewProvider | Returns a Provider whose clients register a chain-walking encoder and decoder for each media type ProviderParams.Codecs claim and set each request's Accept and Content-Type from them, as Negotiation describes. |
| Spec | What a REST client is built from: the operator's Config beside the developer's Settings. A ProvideClient constructor returns one, and the Provider takes one. |
| Spec.Config | The client's operator config, as configloader loads it. |
| Settings | A REST client's developer settings, embedded in its Spec: httpclient's Settings, embedded, and the retry fields described under Configuration. Each zero means its default; a negative one fails the build, named by its field path. |
| Settings.Settings | The httpclient client's settings: its timeouts, pool limits and reload interval. Its Timeout bounds each attempt. |
| Config | A REST client's operator config: httpclient's Config, embedded, and base_url. Checked by validate tags alone, so every problem is reported together. |
| DefaultRetryWaitTime | 100ms, used when Settings.RetryWaitTime is zero. |
| DefaultRetryMaxWaitTime | 2s, used when Settings.RetryMaxWaitTime is zero, unless Settings.RetryWaitTime is larger. |
| ErrNilClient | A Provider given a nil *http.Client. |
| ErrInvalidName | A ProvideClient name that's empty or holds a character other than a lowercase letter, a digit, - or _. Carries the name. fxwiring's sentinel, so it also matches another module's invalid name. |
| ErrInvalidBuild | A ProvideClient constructor that doesn't return a Spec, optionally followed by an error, such as one returning a bare Config. Fails startup in every command, naming the client and the types. fxwiring's sentinel. |

## Usage

### Standalone

Build the `*http.Client` through httpclient's Provider from the embedded Config and Settings, then wrap it:

```go
spec := httprestclient.Spec{
	Config: httprestclient.Config{BaseURL: "https://billing.internal/v1"},
	Settings: httprestclient.Settings{
		Settings:   httpclient.Settings{Timeout: 5 * time.Second},
		RetryCount: 2,
	},
}

hc, err := httpclient.NewProvider(httpclient.ProviderParams{Logger: logger})(
	httpclient.Spec{Config: spec.Config.Config, Settings: spec.Settings.Settings},
	httpclient.WithName("billing"),
)
if err != nil {
	return err
}

c, err := httprestclient.NewProvider(httprestclient.ProviderParams{
	Codecs: []httpnegotiation.Codec{
		httpnegotiation.JSON{}, httpnegotiation.Text{},
		protobuf.Codec{}, protobuf.JSONCodec{},
	},
})(spec, hc)
if err != nil {
	return err
}

ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
defer cancel()

res, err := c.R().SetContext(ctx).SetResult(&invoice).Get("invoices/7")
```

The deadline matters: with 2 retries and a 5s timeout, the request can take 15s plus its waits, and a Retry-After header can make a wait as long as the server likes.

### Negotiation

A client encodes and decodes through [http/httpnegotiation](../httpnegotiation/README.md)'s codecs: under fx, every codec the app plugs in, listed once. List [httpnegotiation.Module](../httpnegotiation/README.md#with-fx) for JSON, plus httpnegotiation/protobuf.Module for a proto app. A request body and a response carrying a media type the codecs claim go through that type's chain, the first codec that can take the value handling it, application/json included. Every JSON-like type, application/problem+json and application/json; charset=utf-8 among them, goes through the JSON chain, so a plain proto message gets the proto3 JSON mapping and a problem body still decodes into a plain struct. Without a codec claiming application/json, JSON stays resty's own. A response is decoded by its Content-Type into the request's result, or its error result for a 4xx or 5xx.

Unless the request or the client sets one, each request carries:

| Header | Value |
|--------|-------|
| Accept | The first claimed media type of each codec that writes and can decode the result, in chain order, each once, with q falling by 0.1 after the first; none when there's no result or no codec can decode it, as without codecs |
| Content-Type | The written media type of the first codec, in chain order, that can encode the body; for a string, []byte or io.Reader body, or one no codec can encode, the type resty detects |

Codec order is the client's preference too. With both modules, a proto message result asks for application/x-protobuf, application/json;q=0.9, and a plain-struct result for application/json. A file download or a request without a result carries no Accept, as resty sends none by default. A proto message body goes out as application/x-protobuf, to every server, a third-party JSON-only API included; set Content-Type: application/json on the request to send it as JSON, through protojson or the message's own JSON methods. A []byte body keeps the type resty sniffs, such as image/png, and a string body goes out as text/plain; charset=utf-8.

SetJSONEscapeHTML(false) makes resty encode JSON request bodies itself, bypassing the codecs, protojson included.

A JSON response with anything but whitespace after its value, such as a second value, fails to decode under codec 0.2.0 or later, the version an app's build selects once it requires httpnegotiation 0.5.0: the standard JSON codec fails with codec.ErrTrailingData, as protojson always failed. An upstream API that sends trailing data needs a codec of the app's own for its media type.

resty looks a decoder up by the response's whole Content-Type, parameters included. A client has one for each type its codecs claim and each they write, parameters included, which is how httprouter answers with the same codecs. A server answering with other parameters, such as application/x-protobuf; charset=binary, finds no decoder and the body isn't decoded: call SetResponseForceContentType on the request.

### With fx

A module that calls a service owns its client. Its `Module` provides the client with `ProvideClient` and a constructor that returns the client's Spec: the operator's Config, usually embedded in the module's own, beside the module's own Settings:

```go
package billing

// Config is the billing module's operator config: its REST client's.
type Config struct {
	httprestclient.Config `mapstructure:",squash"`
}

var Module = fx.Module("billing",
	httprestclient.ProvideClient("billing", func(c Config) httprestclient.Spec {
		return httprestclient.Spec{
			Config: c.Config,
			Settings: httprestclient.Settings{
				Settings:   httpclient.Settings{Timeout: 5 * time.Second, MaxIdleConnsPerHost: 32},
				RetryCount: 3,
			},
		}
	}),
	fx.Provide(fx.Annotate(NewService, fx.ParamTags(httprestclient.NameTag("billing")))),
)

func NewService(c *resty.Client) *Service {
	return &Service{client: c}
}
```

The app lists `httpclient.Module`, `httprestclient.Module` and `httpnegotiation.Module` once. One block configures both layers:

```toml
[billing]
base_url = "https://billing.internal/v1"

[billing.proxy]
url = "http://proxy.internal:3128"
```

The httpclient client `billing` is the one the REST client sends through, so it takes middleware, auth, tracing and signing among them, through `httpclient.ProvideMiddleware("billing", ...)`, and that middleware runs on every attempt, retries included. It can be injected under `httpclient.NameTag("billing")` too, for an SDK that takes a `*http.Client`.

#### Adding resty middleware

The REST client is one instance that every consumer of its name injects. Request or response middleware added from a consumer's constructor runs for every consumer, and in an order that depends on which constructor fx happens to run first. Add it once instead, with an `fx.Decorate` on the client's name tag at the app's root, beside `ProvideClient` when that is at the root. It runs once, before any consumer gets the client. fx scopes a decoration to the module that declares it and its children, so one declared inside a module reaches only that module's consumers, and every other consumer gets the client undecorated:

```go
fx.Decorate(fx.Annotate(
	func(c *resty.Client) *resty.Client {
		return c.AddRequestMiddleware(func(_ *resty.Client, r *resty.Request) error {
			r.SetHeader("X-Tenant", "acme")

			return nil
		})
	},
	fx.ParamTags(httprestclient.NameTag("billing")),
	fx.ResultTags(httprestclient.NameTag("billing")),
))
```

Prefer httpclient middleware for anything that touches the wire request, since it sees every attempt.

#### Decorating the Provider

Every client `ProvideClient` provides is built through the Provider, so an `fx.Decorate` of the Provider at the app's root applies to every REST client, and receives each one's Spec and `*http.Client`.

#### Testing REST clients

[testing/httpclienttest](../../testing/httpclienttest/README.md) fakes the httpclient client a REST client sends through. List `fake.Option()` beside the app's modules and every attempt, retries included, goes through the fake beneath the client's httpclient middleware, so each one is answered and recorded:

```go
fake := httpclienttest.New(t)
fake.Handle("GET billing.internal/v1/invoices/{id}", httpclienttest.Sequence(
	httpclienttest.Status(http.StatusServiceUnavailable),
	httpclienttest.Value(http.StatusOK, Invoice{ID: "inv_1"}),
))

app := fxtest.New(t,
	httpclient.Module, httprestclient.Module, httpnegotiation.Module,
	billing.Module,
	fx.Supply(billing.Config{Config: httprestclient.Config{BaseURL: "https://billing.internal/v1"}}),
	fake.Option(),
)
```

The client retries as billing's Spec says. A GET retries on its own; a canned 503 for a POST or PATCH is retried only with Settings.RetryAllowNonIdempotent set.

- **Keep retry waits short.** Retry waits are the Spec's Settings, code rather than config, so a module whose tests retry takes its waits from a value its tests can shrink to a millisecond: zero means the 100ms and 2s defaults, and the fake's waits are real.
- **Leave Retry-After off canned 429 and 503 answers**, or set it to 0 with `WithHeader("Retry-After", "0")`: it's followed without a cap, so a canned `Retry-After: 60` stalls the test for a minute.
- **`FailedConnection()` is retried** like a real refused connection, so it exercises the connection-failure retry path.
- **A `Delay` longer than the client's timeout** exercises the per-attempt timeout: each attempt times out on its own and is retried while retries remain.

#### Logging

resty's own log output is discarded. Neither layer logs per request; add logging as httpclient middleware. Clients are instrumented by httpclient 0.3.0 or later when the app has telemetry: each request gets a client span and the HTTP client metrics, with no middleware to add (see httpclient's [Instrumentation](../httpclient/README.md#instrumentation)).
