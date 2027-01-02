# httpclient Specification

## Purpose

Calls HTTP for an fx app: named net/http clients declared once, built only where injected, with timeouts and connection pools the developer sets, rotating TLS and proxies taken from operator config alone, and a per-client ordered middleware chain around the transport.

## Requirements

### Requirement: Timeout defaults and validation

A client's settings, given in its spec, SHALL take an overall timeout and dial, keep-alive, TLS handshake, response header and idle connection timeouts; its operator config SHALL NOT. The overall, dial, keep-alive, TLS handshake and idle connection timeouts SHALL fall back to 30s, 30s, 30s, 10s and 90s when zero; a zero response header timeout SHALL leave that phase bounded only by the overall timeout. A negative timeout SHALL fail the client's build, naming its Go field path.

#### Scenario: Zero timeouts use the defaults
- **WHEN** a client is built from a spec with zero settings
- **THEN** its exchanges are bounded by a 30s overall timeout, its dials by 30s and its TLS handshakes by 10s

#### Scenario: A negative timeout
- **WHEN** a client's settings set a dial timeout of `-1s`
- **THEN** its build fails, naming `Settings.DialTimeout`

#### Scenario: Loaded through configloader
- **WHEN** an app loads a client config file that sets `timeout`
- **THEN** loading fails with configloader's unknown-keys error, naming `timeout`

### Requirement: Every problem with a client's spec is reported together

Every problem with a client's spec, in its config or in its settings, SHALL be reported together: a negative timeout or limit SHALL NOT hide another, or the TLS section's.

#### Scenario: Every problem at once
- **WHEN** a client's settings set a timeout of `-1s` and a maximum of `-1` idle connections, and its config enables TLS with a cert but no key
- **THEN** its build fails naming `Settings.Timeout`, `Settings.MaxIdleConns` and the TLS section together

### Requirement: The overall timeout always bounds an exchange

The overall timeout SHALL bound every exchange, from sending the request to reading the end of the response body, including redirects. It SHALL NOT be possible to turn it off through a client's settings: zero means the default, and negative is invalid. A caller that needs a longer exchange SHALL set a larger timeout or a context deadline, which bounds the exchange too.

#### Scenario: A slow server
- **WHEN** a client with a 100ms timeout requests from a server that waits 1s before responding
- **THEN** the request fails after about 100ms with an error reporting a timeout

#### Scenario: A slow body
- **WHEN** a client with a 100ms timeout receives headers at once and then a body that takes 1s to arrive
- **THEN** reading the body fails after about 100ms

### Requirement: Connection pool limits

A client's settings SHALL take the maximum idle connections in total, the maximum idle connections per host and the maximum connections per host; its operator config SHALL NOT. A zero limit SHALL leave net/http's default in place: 100 idle in total, 2 idle per host and no limit on connections per host. A negative limit SHALL fail the client's build, naming its Go field path.

#### Scenario: Raising the idle connections per host
- **WHEN** a client's settings allow 16 idle connections per host and 16 concurrent requests to one host complete
- **THEN** the next 16 concurrent requests to that host reuse those connections rather than dialling

#### Scenario: Limiting connections per host
- **WHEN** a client's settings allow 1 connection per host and two requests to one host are sent concurrently
- **THEN** the second waits until the first's connection is free

#### Scenario: A negative limit
- **WHEN** a client's settings set a maximum of `-1` idle connections
- **THEN** its build fails, naming `Settings.MaxIdleConns`

#### Scenario: A limit in a config file
- **WHEN** an app loads a client config file that sets `max_conns_per_host`
- **THEN** loading fails with configloader's unknown-keys error, naming `max_conns_per_host`

### Requirement: TLS through tlsconfig, with HTTP/2

A client's TLS section SHALL be validated and built as tlsconfig defines for a client, with its problems reported under the config's own key, and its CA, certificate and key SHALL be re-read as they rotate. A client SHALL negotiate HTTP/2 with servers that offer it over TLS, whether or not its TLS section is enabled. Material that can't be loaded SHALL fail the build with tlsconfig's error.

#### Scenario: A private CA
- **WHEN** a client's TLS section is enabled with a CA that signed the test server's certificate
- **THEN** a request to that server succeeds

#### Scenario: HTTP/2 with custom TLS
- **WHEN** a client with its TLS section enabled requests from a server offering HTTP/2 and HTTP/1.1
- **THEN** the response's protocol is HTTP/2

#### Scenario: An unreadable CA
- **WHEN** a client is built with TLS enabled and a CA file that doesn't exist
- **THEN** the build fails with an error matching `fs.ErrNotExist`

### Requirement: Proxy settings never come from the environment

A client SHALL NOT read `HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY` or their lowercase forms. With no proxy URL in its config, a client SHALL connect to every host directly. Directly, here and below, means through no proxy: a client with a dialer still connects through that.

#### Scenario: Environment proxy ignored
- **WHEN** `HTTPS_PROXY` and `HTTP_PROXY` name a proxy, and a client with no proxy configured chooses a proxy for `http://example.test/`
- **THEN** it chooses none, and the request would go directly to `example.test`

### Requirement: The proxy comes from config

A client SHALL send requests through the proxy its config names, for both http and https targets, with scheme http, https or socks5. Hosts listed as bypassing the proxy SHALL be reached directly, matched as `NO_PROXY` matches them: an IP address or CIDR range, a domain and its subdomains, a leading dot for subdomains only, an optional port, or `*` for every host.

#### Scenario: Through the proxy
- **WHEN** a client's `proxy.url` names a test proxy that answers for `example.test`, and it requests `http://example.test/`
- **THEN** the response comes from the test proxy, which received the request for `example.test`

#### Scenario: A bypassed host
- **WHEN** a client's `proxy.url` names a test proxy and `proxy.no_proxy` lists `bypass.test`
- **THEN** it chooses no proxy for `http://bypass.test/` and `http://api.bypass.test/`, and the test proxy for `http://example.test/`

### Requirement: Loopback targets always go direct

A request to `localhost` or to a loopback address, with or without a port, SHALL go directly to its target, whatever `proxy.url` and `proxy.no_proxy` say. This matches net/http's own proxy selection.

#### Scenario: Loopback with a proxy configured
- **WHEN** a client's `proxy.url` names a test proxy, `proxy.no_proxy` is empty, and it requests a server on 127.0.0.1
- **THEN** the request reaches the server directly and the test proxy receives nothing

#### Scenario: localhost by name
- **WHEN** a client's `proxy.url` names a test proxy and it chooses a proxy for `http://localhost:8080/`
- **THEN** it chooses none

### Requirement: An invalid proxy URL fails the build

A proxy URL SHALL be read with trailing carriage returns and line feeds removed. One that doesn't parse, has a scheme other than http, https or socks5, or has no host SHALL fail the build with an exported sentinel.

#### Scenario: An unsupported scheme
- **WHEN** a client is built with `proxy.url` set to `ftp://proxy.test`
- **THEN** the build fails with an error matching the invalid-proxy-URL sentinel

#### Scenario: No host
- **WHEN** a client is built with `proxy.url` set to `http://`
- **THEN** the build fails with an error matching the invalid-proxy-URL sentinel

#### Scenario: A file ending in a newline
- **WHEN** a client's `proxy.url` comes from a file containing the test proxy's URL followed by a line feed, and it requests `http://example.test/`
- **THEN** the request goes through the test proxy

### Requirement: A rotating proxy URL is picked up

A proxy URL given from a file SHALL be re-read at most once per reload interval as requests are sent, and requests after a change SHALL use the new proxy, credentials included. A rotated file whose contents don't form a valid proxy URL SHALL be reported and SHALL leave the last valid proxy in use. A file that can't be read when the client is built SHALL fail the build.

#### Scenario: New credentials
- **WHEN** a client's `proxy.url` comes from a file naming a credential-checking test proxy, the file is rewritten with new credentials, and a request to `http://example.test/` is sent after the reload interval
- **THEN** the test proxy receives the new credentials

#### Scenario: A broken rotation
- **WHEN** the file is rewritten with `not a url` and a request to `http://example.test/` is sent after the reload interval
- **THEN** the request goes through the last valid proxy and a warning is logged

#### Scenario: A missing file
- **WHEN** a client is built with `proxy.url` naming a file that doesn't exist
- **THEN** the build fails with an error matching `fs.ErrNotExist`

### Requirement: Proxy credentials stay out of errors and records

No error a client's build or its proxy selection returns, and no record it logs, SHALL contain the proxy URL's user information, whether the URL is a literal or read from a file.

#### Scenario: An invalid URL with credentials
- **WHEN** a client is built with `proxy.url` set to `ftp://user:s3cret@proxy.test`
- **THEN** the build's error contains neither `user` nor `s3cret`

#### Scenario: Records while rotating
- **WHEN** a file-backed proxy URL with credentials rotates, validly and then invalidly, with requests to `http://example.test/` sent after each change
- **THEN** no record logged during either refresh contains the credentials

### Requirement: Clients are named and built only where injected

Under fx, every client SHALL be provided under a name and SHALL be injectable by it. A client's constructor SHALL return its spec, the operator's config beside the developer's settings, and the module SHALL build the client from it through the app's Provider. A client SHALL be built, and its constructor, middleware constructors and files touched, only in a command that injects it. Every failure to build a client SHALL name it. Constructors SHALL accept annotations for their inputs and hooks.

#### Scenario: Not built when not needed
- **WHEN** client `billing` has TLS enabled with a CA file that doesn't exist, and a command doesn't inject `billing`
- **THEN** that command starts and runs normally

#### Scenario: A build failure names the client
- **WHEN** a command injects client `billing`, whose CA file doesn't exist
- **THEN** startup fails with an error naming `billing` and matching `fs.ErrNotExist`

#### Scenario: Two clients, two configs
- **WHEN** clients `billing` and `search` are provided with specs whose settings set timeouts of 1s and 5s
- **THEN** each injected client is bounded by its own timeout

### Requirement: Middleware runs in order around the transport

A named client's transport SHALL be wrapped in every middleware provided for that name, and in no other client's. Middleware SHALL run from the lowest order, outermost and seeing the request first, to the highest, with the transport innermost. Declared orders, orders set at wiring time, order 0 for undeclared, unspecified ties and leaving out nil middleware SHALL behave as for httpserver's middleware, for fx-provided and hand-built chains alike.

#### Scenario: Lower orders run outer
- **WHEN** client `billing` has middleware with orders 200, 10 and 100, each recording its order before calling the next round tripper
- **THEN** a request records 10, 100, 200, then reaches the transport

#### Scenario: An order set at wiring time
- **WHEN** a middleware that declares order 100 is wrapped with order 1 for client `billing`, beside a middleware with order 50
- **THEN** a request passes through the wrapped one first

#### Scenario: A constructor returns no middleware
- **WHEN** client `billing` has a middleware constructor that returns nil and one that returns a middleware
- **THEN** a request succeeds and passes through only the returned middleware

#### Scenario: Middleware stays with its client
- **WHEN** a middleware is provided for client `search` only
- **THEN** requests from `billing` don't pass through it

#### Scenario: Short-circuiting
- **WHEN** a middleware returns a response without calling the next round tripper
- **THEN** the caller receives that response and no connection is made

### Requirement: The rest of the chain is built once

Each middleware SHALL receive, as its next round tripper, the rest of the chain for its position, built once and the same for every request. A middleware written in the ecosystem's form, a function that wraps a round tripper and returns one, SHALL be adaptable so that the function is called once when the chain is built, with its position's next round tripper, and never per request.

#### Scenario: The same next every time
- **WHEN** a middleware records the next round tripper it receives across many concurrent requests
- **THEN** it receives the same one every time

#### Scenario: A wrapping function called once
- **WHEN** a wrapping function that counts its calls is adapted, given order 5 for client `billing`, and 100 requests are sent
- **THEN** the function was called once, and every request passed through what it returned

### Requirement: Middleware runs on every redirect hop

When a client follows a redirect, every request it sends, the first and each redirected one, SHALL pass through the whole middleware chain.

#### Scenario: One redirect
- **WHEN** client `billing` has a middleware that records each request's path, and requests `/old`, which redirects to `/new`
- **THEN** the middleware records `/old`, then `/new`

### Requirement: Names that match no client fail startup

Adding middleware for a name that no client is provided under SHALL fail startup with an error matching an exported sentinel that carries the name, in every command, without building any client. A client or middleware name that is empty or holds a character other than a lowercase letter, a digit, `-` or `_` SHALL fail startup with an error matching an exported sentinel. A name provided twice SHALL fail startup.

#### Scenario: A misspelled name
- **WHEN** middleware is added for `biling` and only `billing` is provided
- **THEN** startup fails with an error matching the unknown-client sentinel, naming `biling`

#### Scenario: An invalid name
- **WHEN** a client is provided under the name `billing:v2`
- **THEN** startup fails with an error matching the invalid-name sentinel

#### Scenario: A capital or a dot
- **WHEN** a client is provided under the name `Billing`, or middleware is added for `billing.v2`
- **THEN** startup fails with an error matching the invalid-name sentinel

### Requirement: Logging through the injected logger

A client SHALL log only through the app's logger, and SHALL discard its records when the app has none. Every record about a named client, its TLS material's and proxy URL's included, SHALL carry the client's name. A client SHALL NOT log requests or responses itself.

#### Scenario: A rotation names the client
- **WHEN** client `billing`'s proxy URL file rotates
- **THEN** the record reporting it carries `client=billing`

#### Scenario: No request logging
- **WHEN** client `billing` sends a request at Debug level with no middleware
- **THEN** no record is logged for it

### Requirement: The reload interval is developer wiring

The least time between checks of a client's rotating files, TLS material and proxy URL alike, SHALL come from the client's settings, set per client in its spec, not from config, and SHALL default to 30s. A negative interval SHALL fail the build of a client that has a file to check, naming its Go field path.

#### Scenario: A shorter interval
- **WHEN** a client whose settings set a 10ms reload interval is built and its proxy URL file rotates to a second test proxy
- **THEN** a request to `http://example.test/` sent 20ms later goes through the second test proxy

#### Scenario: A negative interval
- **WHEN** a client with a file-backed proxy URL is built from settings with a reload interval of `-1s`
- **THEN** the build fails, naming `Settings.ReloadInterval`

#### Scenario: Per client
- **WHEN** clients `billing` and `search` both have file-backed proxy URLs, and only `billing`'s settings set a 10ms reload interval
- **THEN** after both files rotate, a request from `billing` sent 20ms later goes through its new proxy, and one from `search` still goes through its old one

### Requirement: A decoration of the Provider applies to every client

A decoration of the Provider at the app's root SHALL apply to every named client, and SHALL receive the spec each client is built from and the per-build options the module passes, the client's name included.

#### Scenario: Wrapping every client
- **WHEN** an app decorates the Provider to count builds and provides clients `billing` and `search`, both injected
- **THEN** the decoration counts two builds, each with its own spec, and sees each client's name

### Requirement: Clients are instrumented when the app has telemetry

When a tracer provider, a meter provider or a propagator is given to the Provider, through the fx graph or by hand, every request a client it builds sends SHALL get a client span and the HTTP client metrics, and the trace context SHALL be injected into the outgoing request. An absent provider or propagator SHALL be replaced by a no-op, never by OpenTelemetry's globals. With none given, the transport SHALL NOT be wrapped.

#### Scenario: A tracer provider in the graph
- **WHEN** the app provides a recording tracer provider and the W3C propagator, and a client sends a request from a context carrying span S
- **THEN** the provider records a client span whose parent is S, and the server receives a `traceparent` naming that client span

#### Scenario: A meter provider in the graph
- **WHEN** the app provides a recording meter provider and a client sends a request
- **THEN** the provider records `http.client.request.duration` for the request

#### Scenario: Nothing given
- **WHEN** the Provider is given no tracer provider, meter provider or propagator, and OpenTelemetry's globals hold recording providers
- **THEN** a request is sent without a `traceparent`, and the globals record nothing

### Requirement: Client instrumentation sits inside the middleware

The instrumentation SHALL wrap the transport itself, inside every middleware, so each attempt a middleware makes and each redirect hop SHALL get its own client span. `http.Client`'s `CloseIdleConnections` SHALL still reach the transport.

#### Scenario: A retrying middleware
- **WHEN** a middleware calls the next round tripper twice for one request and the app provides a recording tracer provider
- **THEN** the provider records two client spans

#### Scenario: A redirect
- **WHEN** a request is redirected once and the app provides a recording tracer provider
- **THEN** the provider records a client span for each hop

#### Scenario: Idle connections close through the instrumentation
- **WHEN** an instrumented client has an idle connection and its `CloseIdleConnections` is called
- **THEN** the idle connection is closed

### Requirement: An external client sends no baggage

When a client's config sets `external`, an instrumented client SHALL inject the trace context into each request without the baggage in the request's context, so the caller's baggage doesn't reach hosts outside the system. Unset, the client SHALL inject both. It's configured per client and only matters when the client is instrumented.

#### Scenario: An external client
- **WHEN** a client with `external` set, given a recording tracer provider and the W3C trace context and baggage propagator, sends a request from a context carrying a span and baggage
- **THEN** the server receives a `traceparent` and no `baggage` header

#### Scenario: An internal client
- **WHEN** a client without `external`, given a recording tracer provider and the W3C trace context and baggage propagator, sends a request from a context carrying a span and baggage
- **THEN** the server receives a `traceparent` and the `baggage` header

#### Scenario: Per client
- **WHEN** an app has an external client with `external` set and an internal client without it, and each sends a request from a context carrying baggage
- **THEN** only the internal client's request carries the `baggage` header

### Requirement: A constructor that returns no spec fails startup

A client's constructor that doesn't return the module's spec, such as one returning a bare config, SHALL fail startup in every command, without building any client, with an error matching an exported sentinel that names the client.

#### Scenario: A constructor returning a config
- **WHEN** client `billing` is provided with a constructor returning a config rather than a spec, and a command doesn't inject `billing`
- **THEN** that command's startup fails with an error matching the invalid-build sentinel, naming `billing`

### Requirement: A client can connect through a named dialer

The config SHALL take the name of one of the app's dialers. Every connection the client makes SHALL then go through it, within
the client's dial timeout, leaving host names to be resolved on the dialer's far side, where loopback addresses are the far
side's own. Unset, the client SHALL connect as it does without dialers. A name no dialer has SHALL fail the client's build under
`dialer`.

#### Scenario: Through a dialer

- **GIVEN** a server whose name resolves only on the far side of the dialer private
- **WHEN** a client with `dialer: private` requests it, over http and over https
- **THEN** both requests succeed, and the https one over HTTP/2 when the server offers it

#### Scenario: A slow dialer

- **WHEN** a client with a dial timeout of 1s uses a dialer that doesn't answer
- **THEN** its request fails after 1s, not after the overall timeout

#### Scenario: A mistyped dialer

- **WHEN** a client's `dialer` names no dialer
- **THEN** its build fails, naming the key and the dialers there are, together with any other problem in its spec

### Requirement: A dialer and a proxy work together

A client with both a proxy and a dialer SHALL reach the proxy through the dialer, and the hosts that bypass the proxy through
the dialer too.

#### Scenario: A proxy behind a bastion

- **GIVEN** a proxy whose name resolves only on the far side of the dialer private
- **WHEN** a client with that proxy and `dialer: private` requests `http://example.test/`
- **THEN** the proxy receives the request
