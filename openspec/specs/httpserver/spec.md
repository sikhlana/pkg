# httpserver Specification

## Purpose

Serves HTTP for an fx app: named servers provided once for every command, bound and served only by the commands that run them, with operator-configured hosts, ports and rotating TLS, request timeouts and a drain delay the developer sets, a per-server middleware chain, and graceful shutdown.

## Requirements

### Requirement: Config defaults and validation

A server config SHALL take a host, a hostname or IP address that MAY be empty to listen on every interface, and a port from 0 to 65535, where 0 picks a free port; any other host or port SHALL make the config invalid, naming its field. A zero shutdown timeout SHALL fall back to its default. A negative one SHALL make it invalid with an error matching an exported sentinel naming the field. A config loaded through configloader SHALL be validated at startup.

#### Scenario: Zero timeouts use the defaults
- **WHEN** a server is built from a spec whose config sets only a host and whose settings set nothing
- **THEN** it serves with a 5s read timeout, a 5s read header timeout, a 10s write timeout, a 60s idle timeout and a 10s shutdown timeout

#### Scenario: A malformed host or port
- **WHEN** an app loads a server config whose host is `localhost:80`, or whose port is `65536`
- **THEN** startup fails, naming the host or the port field

#### Scenario: A negative timeout
- **WHEN** a config sets `shutdown_timeout` to `-1s`
- **THEN** validating it fails with an error matching the negative-timeout sentinel, naming `shutdown_timeout`

### Requirement: The TLS section is validated through tlsconfig

A server config's TLS section SHALL be validated as tlsconfig defines for a server, and its problems SHALL be reported under the config's own key.

#### Scenario: An incomplete TLS section
- **WHEN** a config enables TLS without a key file
- **THEN** validating it fails with an error matching tlsconfig's missing-key-pair sentinel

### Requirement: Building a server binds nothing

Building a server SHALL NOT open a socket, and SHALL fail for a nil handler rather than fall back to a default one. Building it SHALL read its TLS files once when TLS is enabled, and a key pair that can't be loaded SHALL fail the build with tlsconfig's error. The server SHALL bind only when told to listen, and SHALL serve only on the listener it bound.

#### Scenario: Built, not listening
- **WHEN** a server is built for host `127.0.0.1` and port 0 and never told to listen
- **THEN** no socket is open for it

#### Scenario: An unreadable key pair
- **WHEN** a server is built with TLS enabled and a key file that doesn't exist
- **THEN** the build fails with an error matching `fs.ErrNotExist`

#### Scenario: No handler
- **WHEN** a server is built with a nil handler
- **THEN** the build fails with an error matching the nil-handler sentinel

#### Scenario: Serving before listening
- **WHEN** a server is told to serve without having been told to listen
- **THEN** serving fails with an error matching the not-listening sentinel, and no socket is opened

#### Scenario: Listening twice
- **WHEN** a server that is listening is told to listen again
- **THEN** the second call fails with an error matching the already-listening sentinel, and the first listener keeps serving

#### Scenario: Serving twice
- **WHEN** a server that is serving is told to serve again
- **THEN** the second call fails with an error matching the already-serving sentinel, and the first keeps serving

### Requirement: Servers are named and run only where a command opts in

Under fx, every server SHALL be provided under a name, and SHALL be injectable by that name. Providing a server SHALL NOT run it. A command SHALL run a named server only when it opts in to that name, and in a command that neither runs nor injects a named server, that server's constructor, its middleware constructors and its TLS files SHALL NOT be touched. A server that is built but not run SHALL NOT bind a socket. A running server's runner SHALL be named `httpserver:<name>`.

#### Scenario: Provided for every command, run by one
- **WHEN** servers `api` and `admin` are provided in options shared by every command, the `serve` command opts in to both, and the `migrate` command opts in to neither
- **THEN** `serve` binds and serves both, and `migrate` builds neither and binds nothing

#### Scenario: Not built when not needed
- **WHEN** server `api` has TLS enabled with a key file that doesn't exist, and a command neither runs nor injects `api`
- **THEN** that command starts and runs normally

#### Scenario: Injected, not run
- **WHEN** a command injects server `api` without opting in to run it
- **THEN** `api` is built and no socket is bound for it

#### Scenario: The runner's name
- **WHEN** the running server `api` fails while serving
- **THEN** the app's error names the runner `httpserver:api`

### Requirement: A server's constructor gives its config, settings and handler

A server's constructor SHALL return its spec, the operator's config, the developer's settings and the handler, and the module SHALL build the server from it through the app's Provider. A constructor giving no handler, or a nil pointer or function as one, SHALL fail startup with an error matching the nil-handler sentinel, and one returning anything but the spec with an error matching the invalid-build sentinel, each naming the server. Every other failure to build it SHALL name it too.

#### Scenario: A constructor returns no server
- **WHEN** the constructor for server `api` gives a spec with no handler, so no server can be built, and a command runs `api`
- **THEN** startup fails with an error matching the nil-handler sentinel, naming `api`

#### Scenario: A constructor returning the config
- **WHEN** the constructor for server `api` returns the server's config, or a pointer to its spec, rather than the spec
- **THEN** startup fails with an error matching the invalid-build sentinel, naming `api`

### Requirement: Constructors accept annotations

Server and middleware constructors SHALL accept annotations for their inputs and hooks, applied after the helper's own, so they can take dependencies provided under name tags.

#### Scenario: Constructors take tagged dependencies
- **WHEN** server `api`'s constructor takes its config through an annotation naming the tag it's provided under, and a middleware constructor for `api` takes a string the same way
- **THEN** the server is built from that config and serves through that middleware

### Requirement: Binding happens at start

A server a command runs SHALL bind its address while the app starts, before any runner runs. A bind failure SHALL fail startup with an error naming the server and the address. Once the app has started, every server it runs SHALL be accepting connections. A server that bound but never served, because a later step of startup failed, SHALL release its socket when the app stops, and so SHALL a server whose serving fails before it accepts its first connection.

#### Scenario: Accepting once started
- **WHEN** a command runs server `api` on `127.0.0.1:0` and the app finishes starting
- **THEN** a connection to the server's bound address succeeds

#### Scenario: The address is taken
- **WHEN** a command runs a server on an address another socket already holds
- **THEN** startup fails with an error naming the server and the address, and no runner runs

#### Scenario: A later start step fails
- **WHEN** a server binds and a start hook after it fails
- **THEN** startup fails and the server's socket is released

### Requirement: TLS through tlsconfig, with HTTP/2

With TLS enabled, a server SHALL serve TLS using the `tls.Config` tlsconfig builds from its TLS section, so key pairs and client CAs rotate and client certificates are checked as tlsconfig defines. It SHALL offer HTTP/2 and HTTP/1.1 through ALPN. With TLS disabled, it SHALL serve plaintext HTTP/1.1 and SHALL NOT offer cleartext HTTP/2, unless it was built with unencrypted HTTP/2 enabled.

#### Scenario: HTTP/2 over TLS
- **WHEN** a client offering `h2` and `http/1.1` connects to a server with TLS enabled
- **THEN** the connection negotiates HTTP/2

#### Scenario: HTTP/1.1 over TLS
- **WHEN** a client offering only `http/1.1` connects to a server with TLS enabled
- **THEN** the request is served over HTTP/1.1

#### Scenario: A rotated key pair
- **WHEN** a running server's key pair files are replaced with a new valid pair and the reload interval passes
- **THEN** a new connection is served with the new certificate

#### Scenario: Plaintext
- **WHEN** a client connects to a server with TLS disabled
- **THEN** the request is served over plaintext HTTP/1.1

#### Scenario: No cleartext HTTP/2 by default
- **WHEN** a client sends the HTTP/2 connection preface to a server with TLS disabled and unencrypted HTTP/2 not enabled
- **THEN** the connection isn't served as HTTP/2

### Requirement: Middleware runs in order around the handler

A named server's handler SHALL be wrapped in every middleware provided for that name, and in no other server's, running from the lowest order, outermost, to the highest, innermost, with the handler inside them all. A middleware SHALL use the order it's wrapped with at wiring time, else the order it declares, else 0. Middleware with equal orders SHALL run in an unspecified relative order, and SHALL NOT fail startup. The same ordering SHALL apply to a chain built by hand, outside fx.

#### Scenario: Lower orders run outer
- **WHEN** server `api` has middleware with orders 200, 10 and 100, each recording its order before calling the next handler
- **THEN** a request records 10, 100, 200, then reaches the handler

#### Scenario: Undeclared order counts as zero
- **WHEN** server `api` has a middleware that declares no order and one with order 5
- **THEN** a request passes through the undeclared one first

#### Scenario: An order set at wiring time
- **WHEN** a middleware that declares order 100 is wrapped with order 1 for server `api`, beside a middleware with order 50
- **THEN** a request passes through the wrapped one first

#### Scenario: Equal orders
- **WHEN** server `api` has two middleware that both declare no order
- **THEN** the app starts, and every request passes through both before reaching the handler

#### Scenario: Middleware stays with its server
- **WHEN** a middleware is provided for server `admin` only
- **THEN** requests to `api` don't pass through it

### Requirement: Each middleware receives the rest of the chain

Each middleware SHALL receive, as the next handler, the rest of the chain for its position: built once, the same for every request, and safe for concurrent use. A middleware that doesn't call the next handler SHALL end the request there.

#### Scenario: Short-circuiting
- **WHEN** a middleware writes a 401 response without calling the next handler
- **THEN** the client receives the 401 and the handler and later middleware don't run

#### Scenario: Built once
- **WHEN** a middleware records the next handler it receives across many concurrent requests
- **THEN** it receives the same next handler every time

### Requirement: A constructor that returns no middleware leaves it out

A middleware constructor SHALL run only when its server is built. One that returns no middleware, as a nil value or as a nil pointer, function, map, slice or channel, wrapped with an order or not, SHALL leave its middleware out, and the server SHALL serve without it. The same leaving out SHALL apply to a chain built by hand, outside fx.

#### Scenario: A constructor returns no middleware
- **WHEN** server `api` has a middleware constructor that returns nil because its feature is off, one that returns a nil pointer, and one that returns a middleware
- **THEN** a request to `api` succeeds and passes through only the returned middleware

### Requirement: Names that match no server fail startup

Providing middleware for a name, or opting a command in to running a name, when no server is provided under that name SHALL fail startup with an error matching the unknown-server sentinel that names it. The check SHALL NOT build any server or middleware.

#### Scenario: A misspelled middleware name
- **WHEN** a server is provided as `api` and middleware is provided for `apii`
- **THEN** startup fails with an error matching the unknown-server sentinel, naming `apii`

#### Scenario: A misspelled runner name
- **WHEN** a server is provided as `api` and a command opts in to running `apii`
- **THEN** startup fails with an error matching the unknown-server sentinel, naming `apii`

#### Scenario: The check builds nothing
- **WHEN** a command neither runs nor injects any server, and every name used matches a provided server
- **THEN** startup succeeds without building any server or middleware

### Requirement: Names hold only safe characters

A name SHALL be non-empty and hold only lowercase letters, digits, `-` and `_`; providing a server, providing middleware or opting in to running under any other name SHALL fail startup with an error matching the invalid-name sentinel that names it. Every valid name SHALL work, whatever words it holds.

#### Scenario: An invalid name
- **WHEN** a server is provided as `a b`, or middleware is provided for `a:b`, or a command opts in to running the empty name
- **THEN** startup fails with an error matching the invalid-name sentinel, naming the name

#### Scenario: A name with a capital or a dot
- **WHEN** a server is provided as `API`, or middleware is provided for `api.v1`, or a command opts in to running `Admin`, and no server has the middleware's or runner's name
- **THEN** startup fails with an error matching the invalid-name sentinel, naming the name, not the unknown-server sentinel

#### Scenario: A name that matches an internal word
- **WHEN** a server is provided as `built` and a command runs it
- **THEN** the server binds and serves like any other

### Requirement: Logging through the injected logger

A server SHALL log through the injected logger, with the server's name on every record it logs when it has one, tlsconfig's records about its key pair and client CAs included. Under fx every server has one; a server built by hand has one when it's given one. It SHALL log at Info when it starts listening, with the bound address, and when it starts draining. net/http's own error reports SHALL be logged at Debug through the same logger, never through the standard library's `log` package.

#### Scenario: Listening
- **WHEN** server `api` binds `127.0.0.1:0`
- **THEN** an Info record names the server `api` and the bound address with its real port

#### Scenario: A failed handshake
- **WHEN** a client sends plaintext to a server with TLS enabled, so net/http reports a failed TLS handshake
- **THEN** a Debug record from the injected logger names the server and the handshake error, and nothing is written to the standard library's log output

#### Scenario: Key pair records name the server
- **WHEN** server `api` is built under fx with TLS enabled
- **THEN** tlsconfig's record of loading the key pair names the server `api`

#### Scenario: A server built by hand with a name
- **WHEN** a server is built without fx and given the name `admin`, then binds
- **THEN** its listening record names the server `admin`

### Requirement: A decoration of the Provider applies to every server

Every server the module builds under fx SHALL be built through the app's Provider as the app provides it, so a decoration of the Provider applies to every named server within its reach: one declared at the app's root, or in a module that encloses the server's registration. A decoration declared in a sibling module SHALL NOT apply. A decoration that wraps the handler SHALL see it already wrapped in the server's middleware, and its wrap SHALL run outside that middleware.

#### Scenario: Metrics around every server
- **WHEN** an app decorates the Provider to wrap each handler in a counter, and runs servers `api` and `admin`
- **THEN** requests to either server are counted

#### Scenario: Outside the middleware
- **WHEN** a decoration's wrap records requests, and server `api` has a middleware that answers 401 without calling the next handler
- **THEN** the decoration's wrap records the request that got the 401

#### Scenario: A decoration in a sibling module
- **WHEN** a decoration of the Provider is declared in one module and server `api` is registered in a sibling module
- **THEN** the decoration doesn't apply, as fx scopes decorations, and requests to `api` don't pass through it

### Requirement: A decoration keeps the server's name

A decoration of the Provider that passes the build's options on SHALL keep the server's name on its records.

#### Scenario: The name survives a decoration
- **WHEN** a decoration passes the build's options on, and server `api` binds
- **THEN** its listening record names the server `api`

### Requirement: The TLS reload interval is developer wiring

A server's TLS reload interval SHALL come from that server's developer settings, not operator config, and SHALL be passed to tlsconfig unchanged. A server whose settings leave it zero SHALL use tlsconfig's default. A negative interval SHALL fail the build with tlsconfig's negative-reload-interval error.

#### Scenario: A short interval
- **WHEN** a server with TLS enabled is built from settings with a reload interval of 100 milliseconds, its key pair files are replaced, and a client connects after 100 milliseconds
- **THEN** the connection is served with the new certificate

#### Scenario: No interval set
- **WHEN** a server with TLS enabled is built from settings with no reload interval, and its key pair files are replaced
- **THEN** a client connecting straight away is served with the old certificate

#### Scenario: Through a decoration
- **WHEN** an app decorates the Provider, passing each server's spec on, and server `api` with TLS enabled has a reload interval in its settings
- **THEN** `api` refreshes its key pair at that interval

#### Scenario: A negative interval
- **WHEN** a server with TLS enabled is built from settings with a reload interval of -1s
- **THEN** the build fails with an error matching tlsconfig's negative-reload-interval error, naming `Settings.TLSReloadInterval`

### Requirement: A server's TLS settings load without reading files

A server's TLS section SHALL take `cert`, `key` and `client_ca` as inline PEM or `file:` URIs, through the config file or their env names, and SHALL NOT accept `reload_interval`, `cert_file`, `key_file` or `client_ca_file`. Loading the config SHALL NOT read any file. Files SHALL be read only when a server with TLS enabled is built.

#### Scenario: URIs from the environment
- **WHEN** the env names of a server's `tls.cert` and `tls.key` are `file:` URIs of a valid key pair, TLS is enabled, and the config is loaded and the server built
- **THEN** the server presents that pair

#### Scenario: Loading reads no TLS files
- **WHEN** a config whose server has TLS enabled, with `cert` and `key` naming files that don't exist, is loaded
- **THEN** the load succeeds, and building the server fails with an error naming both the certificate and key paths

#### Scenario: A reload interval in the config file
- **WHEN** the config file sets `reload_interval` in a server's TLS section
- **THEN** loading the config fails naming the key as unknown

#### Scenario: A removed _file key in the config file
- **WHEN** the config file sets `cert_file` in a server's TLS section
- **THEN** loading the config fails naming the key as unknown

### Requirement: Trusted proxies are configured per server

A server's config SHALL take trusted proxies under `trusted_proxies`: switches for Cloudflare's published ranges, loopback, link-local and private ranges, each off by default, and `additional`, a list where each entry is an IP address or a CIDR range. An `additional` entry that is neither SHALL make the config invalid, named by its key and index, and SHALL be reported with the config's other field problems. Each server's trusted proxies SHALL apply only to that server.

#### Scenario: Nothing trusted by default
- **WHEN** a server is built from a config with no `trusted_proxies` section
- **THEN** it trusts no proxy

#### Scenario: A malformed additional entry
- **WHEN** an app loads a server config whose `trusted_proxies.additional` is `["10.0.0.0/8", "proxy.internal"]`
- **THEN** startup fails, naming `trusted_proxies.additional[1]`

#### Scenario: Reported with the other field problems
- **WHEN** a server config has port `65536` and `trusted_proxies.additional` of `["nope"]`
- **THEN** validating it reports both the port and `trusted_proxies.additional[0]`

#### Scenario: Two servers, two trust settings
- **WHEN** server `public` trusts Cloudflare, server `internal` trusts nothing, and each receives a request from a Cloudflare address with `X-Forwarded-For: 203.0.113.7`
- **THEN** `public` resolves the client IP `203.0.113.7`, and `internal` resolves the Cloudflare address

### Requirement: The client IP is resolved through trusted proxies

For every request a server serves whose remote address is trusted, the module SHALL resolve the client IP as the rightmost `X-Forwarded-For` entry outside the server's trusted proxies, reading the header across all its lines. It SHALL fall back to the remote address without its port when the server trusts nothing, the header is missing, or every entry it looks at is trusted. Resolution SHALL work at any point in the request, including in middleware of any order.

#### Scenario: Behind a trusted proxy chain
- **WHEN** a server trusting Cloudflare receives a request from a Cloudflare address with `X-Forwarded-For: 6.6.6.6, 203.0.113.7, 172.68.1.1`, where `172.68.1.1` is a Cloudflare address
- **THEN** the client IP is `203.0.113.7`

#### Scenario: A forged header on an untrusting server
- **WHEN** a server trusting nothing receives a request from `10.0.0.5:51000` with `X-Forwarded-For: 203.0.113.9`
- **THEN** the client IP is `10.0.0.5`

#### Scenario: Every entry trusted
- **WHEN** a server trusting private ranges receives a request from `10.0.0.5:51000` with `X-Forwarded-For: 10.0.0.7, 192.168.1.2`
- **THEN** the client IP is `10.0.0.5`

#### Scenario: No forwarding header
- **WHEN** a server trusting Cloudflare receives a request from `198.51.100.4:443` with no `X-Forwarded-For`
- **THEN** the client IP is `198.51.100.4`

#### Scenario: An unparseable entry where the client should be
- **WHEN** a server trusting Cloudflare receives a request from a Cloudflare address with `X-Forwarded-For: 203.0.113.7, garbage`
- **THEN** the client IP is the Cloudflare address

#### Scenario: Resolved from the outermost middleware
- **WHEN** a server trusting Cloudflare has middleware at the lowest order that records the client IP, and a request arrives from a Cloudflare address with `X-Forwarded-For: 203.0.113.7`
- **THEN** the middleware records `203.0.113.7`

#### Scenario: A header split across lines
- **WHEN** a server trusting Cloudflare receives a request from a Cloudflare address with two `X-Forwarded-For` lines, `6.6.6.6` then `203.0.113.7`
- **THEN** the client IP is `203.0.113.7`

### Requirement: The forwarding header is honoured only from a trusted peer

The module SHALL treat the remote address as the last hop. When it is outside the server's trusted proxies, the client IP SHALL be the remote address without its port, and `X-Forwarded-For` SHALL be ignored.

#### Scenario: A forged header from an untrusted peer
- **WHEN** a server trusting Cloudflare receives a request from `198.51.100.4:443`, which is not a Cloudflare address, with `X-Forwarded-For: 203.0.113.7`
- **THEN** the client IP is `198.51.100.4`

#### Scenario: Behind Cloudflare, a translating load balancer and an ingress
- **WHEN** a server trusting Cloudflare and private ranges receives a request from the ingress at `10.42.0.15:8080` with `X-Forwarded-For: 203.0.113.7, 10.1.2.3`, where `10.1.2.3` is the load balancer the ingress saw in place of Cloudflare's edge
- **THEN** the client IP is `203.0.113.7`

### Requirement: The forwarding header is read within a bound

Resolution SHALL consider only the last 20 `X-Forwarded-For` entries, across every line of the header, so a long forged header costs no more than a short one. The remote address is checked on its own and doesn't count towards the 20. When all 20 are trusted, the client IP SHALL fall back to the remote address.

#### Scenario: A long forged header
- **WHEN** a server trusting private ranges receives a request from `10.0.0.5:51000` whose `X-Forwarded-For` holds `203.0.113.7` followed by 20 private addresses
- **THEN** the client IP is `10.0.0.5`, not `203.0.113.7`

#### Scenario: Within the bound
- **WHEN** the same server receives `X-Forwarded-For` holding `203.0.113.7` followed by 19 private addresses
- **THEN** the client IP is `203.0.113.7`

### Requirement: The client IP outside a server is the remote address

A request no server served, or one whose context doesn't come from the one its server gave it, SHALL resolve to its remote address without its port, ignoring forwarding headers.

#### Scenario: A request built in a test
- **WHEN** the client IP is resolved for a request built with `httptest.NewRequest`, remote address `192.0.2.1:1234` and `X-Forwarded-For: 203.0.113.7`
- **THEN** the client IP is `192.0.2.1`

#### Scenario: A handler that replaced the context
- **WHEN** a handler on a server trusting Cloudflare replaces its request's context with `context.Background()`, and the request came from a Cloudflare address with `X-Forwarded-For: 203.0.113.7`
- **THEN** the client IP resolved from the replaced request is the Cloudflare address

### Requirement: Shutdown drains within the drain delay and shutdown_timeout

When a running server's context ends, it SHALL keep accepting connections for its drain delay, then stop accepting, let in-flight requests finish for up to its shutdown timeout, and return cleanly. Requests still in flight when the shutdown timeout passes SHALL have their connections closed, and serving SHALL return an error matching the shutdown-timeout sentinel, which SHALL NOT match `context.DeadlineExceeded`, so the cut requests are reported as a crash however the run ended.

#### Scenario: Draining finishes in time
- **WHEN** a request is in flight, the server's context ends, and the request finishes within the shutdown timeout
- **THEN** the request completes, new connections are refused, and serving returns without an error

#### Scenario: Draining runs out of time
- **WHEN** a request is still in flight when the shutdown timeout passes
- **THEN** its connection is closed and serving returns an error matching the shutdown-timeout sentinel and not `context.DeadlineExceeded`

#### Scenario: Connections are accepted through the drain delay
- **WHEN** a server built with a drain delay of 2s has its context end, and a client connects and sends a request 1s later
- **THEN** the request is served, and new connections are refused only once the 2s have passed

#### Scenario: No drain delay stops accepting at once
- **WHEN** a server built without a drain delay has its context end
- **THEN** new connections are refused without waiting

#### Scenario: A listener failure ends the drain delay
- **WHEN** a server built with a drain delay of 2s has its context end, and its listener fails 500ms later
- **THEN** Serve returns the listener's failure without waiting out the rest of the delay

### Requirement: Requests outlive the serve context

Requests' contexts SHALL carry the values of the context the server serves with, but SHALL NOT be cancelled when it ends.

#### Scenario: Requests see the serve context's values
- **WHEN** the context a server serves with carries a value, and a request is in flight when that context ends
- **THEN** the request's context carries the value and isn't cancelled, and the request completes

### Requirement: A failure while serving stops the command

A server that fails while serving SHALL return that failure, which stops every other runner in the command.

#### Scenario: Serve returns the listener's failure
- **WHEN** a server's listener fails while serving
- **THEN** Serve returns an error wrapping the listener's failure, not matching the shutdown-timeout sentinel

#### Scenario: One server failing stops the other
- **WHEN** a command runs servers `api` and `admin`, and `admin`'s listener fails while serving
- **THEN** `api` shuts down gracefully and the app's error names `httpserver:admin`

### Requirement: The drain delay is developer wiring

A server's drain delay SHALL come from that server's developer settings, not operator config, and SHALL default to zero. A server's config SHALL NOT accept a drain delay. A negative drain delay SHALL fail the build with an error matching an exported sentinel. The shutdown timeout SHALL start once the drain delay has passed, so the two add up.

#### Scenario: The delay is set at build time
- **WHEN** a server is built from settings with a drain delay of 5s
- **THEN** it keeps accepting for 5s after its context ends, then drains

#### Scenario: Through a decoration
- **WHEN** an app decorates the Provider, passing each server's spec on, and server `api` has a drain delay in its settings
- **THEN** `api` keeps accepting for that delay after its context ends

#### Scenario: A drain delay in the config file
- **WHEN** the config file sets `drain_delay` in a server's section
- **THEN** loading the config fails naming the key as unknown

#### Scenario: A negative delay fails the build
- **WHEN** a server is built from settings with a drain delay of -1s
- **THEN** the build fails with an error matching the negative-drain-delay sentinel, naming `Settings.DrainDelay`

### Requirement: A server reports whether it's ready

A server SHALL report itself ready only while it serves: after Serve has taken its listener and before its context ends. From the moment its context ends until Serve returns, through the drain delay and the drain, it SHALL report an error matching an exported draining sentinel. At any other time, before serving or once stopped, it SHALL report an error matching an exported not-serving sentinel. Asking SHALL be safe from any goroutine and SHALL NOT block on requests in flight.

#### Scenario: Not ready before serving
- **WHEN** a server has been built, or has bound its listener without serving yet
- **THEN** it reports an error matching the not-serving sentinel

#### Scenario: Ready while serving
- **WHEN** a server is serving and its context hasn't ended
- **THEN** it reports no error

#### Scenario: Not ready through the drain
- **WHEN** a server built with a drain delay has its context end, and is asked within the delay and again while requests drain
- **THEN** both times it reports an error matching the draining sentinel, while still serving requests

#### Scenario: Not ready after a listener failure
- **WHEN** a server's listener fails while serving and Serve returns
- **THEN** it reports an error matching the not-serving sentinel

#### Scenario: Not ready once drained
- **WHEN** a server's context ends and Serve returns after the drain
- **THEN** it reports an error matching the not-serving sentinel

### Requirement: A server signals when it's done

A server SHALL signal once it's done: when Serve has returned, however it ended, or when Close has released a listener Serve never took over. The signal SHALL be observable by any number of goroutines, SHALL fire once, and SHALL stay fired. A server that never served SHALL NOT signal until Close has released its listener, and a server that never bound SHALL NOT signal at all.

#### Scenario: Done after a drain
- **WHEN** a serving server's context ends and its drain finishes
- **THEN** the done signal fires once Serve has returned

#### Scenario: Done after Close of an unserved listener
- **WHEN** a server bound its listener, never served, and Close is called
- **THEN** the done signal fires

#### Scenario: Not done while serving
- **WHEN** a server is serving, or is within its drain delay
- **THEN** the done signal hasn't fired

#### Scenario: Not done when never bound
- **WHEN** a server is built and Close is called without Listen
- **THEN** the done signal hasn't fired

### Requirement: Servers a command runs join a group

Under fx, every server a command opts in to running SHALL be added, with its name, to an exported group, and no server the command doesn't run SHALL be. A server SHALL be added only when the command runs it, so a command that runs no servers adds nothing to the group.

#### Scenario: Only run servers are listed
- **WHEN** an app provides servers `api` and `admin` and a command opts in to running only `api`
- **THEN** the group holds `api` alone, with its name

#### Scenario: A command that runs no servers
- **WHEN** a command opts in to running no servers
- **THEN** the group is empty

### Requirement: Servers are instrumented when the app has telemetry

When a tracer provider, a meter provider or a propagator is given to the Provider, through the fx graph or by hand, every request a server it builds serves SHALL get a server span and the HTTP server metrics. An incoming W3C trace context SHALL be continued. An absent provider or propagator SHALL be replaced by a no-op, never by OpenTelemetry's globals. With none given, the handler SHALL NOT be wrapped.

#### Scenario: A tracer provider in the graph
- **WHEN** the app provides a recording tracer provider and a server serves a request carrying a `traceparent` with trace id T
- **THEN** the provider records one server span for the request, with trace id T and the incoming span as its parent

#### Scenario: A meter provider in the graph
- **WHEN** the app provides a recording meter provider and a server serves a request
- **THEN** the provider records `http.server.request.duration` for the request

#### Scenario: Only a propagator
- **WHEN** the app provides only a propagator and a server serves a request carrying a `traceparent` with trace id T
- **THEN** the handler's request context carries a span context with trace id T, and nothing is recorded

#### Scenario: Nothing given
- **WHEN** the Provider is given no tracer provider, meter provider or propagator, and OpenTelemetry's globals hold recording providers
- **THEN** the handler's request context carries no otelhttp labeler, and the globals record nothing

#### Scenario: The globals stay out of a partial set
- **WHEN** the Provider is given only a tracer provider, and OpenTelemetry's global meter provider records
- **THEN** a request is traced, and the global meter provider records nothing

### Requirement: The server span covers the whole chain

The instrumentation SHALL sit outside every server middleware, so the server span is active in the context every middleware and the handler receive, and the measured duration covers them.

#### Scenario: The outermost middleware runs inside the span
- **WHEN** a server has a middleware with order -1000 and the app provides a recording tracer provider
- **THEN** that middleware's request context carries the server span

### Requirement: A public server starts its own traces

When a server's config sets `public_endpoint`, its server span SHALL start a new trace that links to the incoming span context instead of continuing it, the incoming span context SHALL NOT reach the handler's request context unless the server span replaced it, and the incoming baggage SHALL NOT reach it at all. Unset, the incoming trace context and baggage SHALL be continued. It's configured per server and only matters when the server is instrumented.

#### Scenario: A public server
- **WHEN** a server with `public_endpoint` set and a recording tracer provider serves a request carrying a sampled `traceparent` with trace id T and a `baggage` header
- **THEN** the recorded server span has a trace id other than T, is a root span with a link to the incoming span, and the handler's request context carries no baggage

#### Scenario: A server that isn't public
- **WHEN** a server without `public_endpoint` and with a recording tracer provider serves a request carrying a `traceparent` with trace id T and a `baggage` header
- **THEN** the recorded server span has trace id T, and the handler's request context carries the baggage

#### Scenario: Per server
- **WHEN** an app has a public server with `public_endpoint` set and an internal server without it, and each serves a request carrying a `traceparent` with trace id T
- **THEN** only the internal server's span has trace id T

#### Scenario: A public server with tracing off
- **WHEN** a server with `public_endpoint` set is given a no-op tracer provider and a propagator, and serves a request carrying a `traceparent` with trace id T and a `baggage` header
- **THEN** the handler's request context carries no span context with trace id T and no baggage

#### Scenario: A public server with only a propagator
- **WHEN** a server with `public_endpoint` set is given only a propagator and serves a request carrying a `traceparent` with trace id T and a `baggage` header
- **THEN** the handler's request context carries no span context with trace id T and no baggage

### Requirement: A server exposes the handler it serves

A server SHALL return, on request, the handler serving uses: the handler its Provider was given, inside its telemetry when it's instrumented. It SHALL NOT include what serving adds per connection: the client IP resolver and the shutdown signal in each request's context, TLS and the timeouts. With no telemetry, it SHALL return exactly the handler the Provider was given.

#### Scenario: An instrumented server
- **WHEN** a server is built with a recording tracer provider and a request is sent straight to the handler it returns
- **THEN** the provider records a server span for the request

#### Scenario: A server with no telemetry
- **WHEN** a server is built with no tracer provider, meter provider or propagator
- **THEN** the handler it returns is the handler its Provider was given

#### Scenario: No resolver outside serving
- **WHEN** a server whose config trusts `10.0.0.0/8` is built with a recording tracer provider, and a request from `10.1.2.3:1234` with `X-Forwarded-For: 203.0.113.7` is sent straight to the handler it returns, without a resolver in its context
- **THEN** the recorded span's `client.address` is `10.1.2.3`, the remote address

#### Scenario: No shutdown signal outside serving
- **WHEN** a request is sent straight to the handler a server returns, and checks the shutdown signal
- **THEN** it never fires

### Requirement: Unencrypted HTTP/2 is per-server wiring

A server SHALL be buildable with unencrypted HTTP/2 enabled in that server's developer settings, and never by its config. Built so with TLS disabled, it SHALL accept HTTP/2 with prior knowledge beside HTTP/1.1. With TLS enabled the setting SHALL change nothing. Under fx, a named server's settings SHALL enable it for that server alone.

#### Scenario: Prior-knowledge HTTP/2 over plaintext

- **GIVEN** a server whose settings enable unencrypted HTTP/2, with TLS disabled
- **WHEN** a client connects speaking HTTP/2 with prior knowledge
- **THEN** the request is served over HTTP/2

#### Scenario: HTTP/1.1 still served

- **GIVEN** a server whose settings enable unencrypted HTTP/2, with TLS disabled
- **WHEN** a client sends an HTTP/1.1 request
- **THEN** it's served over HTTP/1.1

#### Scenario: One named server only

- **GIVEN** named servers `grpc`, whose settings enable unencrypted HTTP/2, and `api`, whose settings don't, both without TLS
- **WHEN** a client speaks HTTP/2 with prior knowledge to each
- **THEN** `grpc` serves it over HTTP/2 and `api` doesn't

#### Scenario: Not an operator setting

- **WHEN** the config file sets `unencrypted_http2` in a server's section
- **THEN** loading the config fails naming the key as unknown

### Requirement: Requests can see their server shut down

A request a server serves SHALL be able to get, from its context, a signal that fires once when that server shuts down:
after its serve context has ended and its drain delay has passed, as it stops accepting connections. The signal SHALL
NOT fire before then, during the drain delay included, and SHALL never fire for a context no server gave.

#### Scenario: A request open at shutdown

- **GIVEN** a server with a 200ms drain delay serving a request that waits on the shutdown signal
- **WHEN** the server's context ends
- **THEN** the signal fires about 200ms later, and the request can still finish and respond

#### Scenario: Not before shutdown

- **GIVEN** a running server whose context hasn't ended
- **WHEN** a request checks the shutdown signal
- **THEN** it hasn't fired

#### Scenario: Outside a server

- **WHEN** code checks the shutdown signal on a context no server gave
- **THEN** it never fires

### Requirement: Request timeouts are developer settings

A server's read, read header, write and idle timeouts SHALL come from the developer's settings in the server's spec, and operator config SHALL hold none of them. A zero timeout SHALL mean its default, and a negative one SHALL fail the server's build with an error matching the negative-timeout sentinel, naming its settings field.

#### Scenario: Set by the developer
- **WHEN** a server is built from a spec whose settings set a 1s write timeout and leave the other timeouts zero
- **THEN** it serves with a 1s write timeout and the default read, read header and idle timeouts

#### Scenario: A negative setting
- **WHEN** a server is built from a spec whose settings set a read timeout of -1s
- **THEN** the build fails with an error matching the negative-timeout sentinel, naming `Settings.ReadTimeout`

#### Scenario: Not operator config
- **WHEN** the config file sets `read_timeout` or `write_timeout` in a server's section
- **THEN** loading the config fails naming the key as unknown

### Requirement: Layers inside a server can report what a request was

A middleware SHALL be able to put a record on a request's context that the layers inside it, a router or an RPC server,
report the matched route with its path values, or the RPC's procedure, code and HTTP equivalent, to. The middleware
SHALL read what was reported once the request has been handled, however deep the layer was and whether or not another
middleware copied the request in between. A later report of the same kind SHALL replace an earlier one.

#### Scenario: A route reported from inside
- **WHEN** a middleware puts a record on the request's context, a second middleware copies the request, and the handler
  reports the route `/users/:id` with `id` as `42`
- **THEN** the first middleware reads that route and value after the handler returns

#### Scenario: Nothing reported
- **WHEN** no layer reports anything for a request
- **THEN** the middleware reads that there is no route and no RPC

#### Scenario: A handler still running
- **WHEN** a timeout middleware answers for a handler that is still running, and the handler then reports its route while
  the outer middleware reads the record
- **THEN** neither fails, and no data race occurs

### Requirement: Reporting is off unless something asks for it

A server SHALL NOT put a record on a request's context itself, and a layer SHALL be able to tell that there is none, so a
request nobody records costs a layer one context lookup.

#### Scenario: No record
- **WHEN** a request is served with no middleware that records it
- **THEN** a layer inside the server finds no record, and the request is handled as usual
