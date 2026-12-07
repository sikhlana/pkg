# Design

## Context

See proposal.md for why. It follows the patterns `add-data-clients` set (docs/data-clients.md): a `Provider` plus `ProvideClient(name, ...)`/`NameTag` built through the app's Provider with `WithName`, separate config fields with predictable defaults, passwords as `configvalue.String` opened into a `Reloader`, TLS from `tlsconfig.ClientConfig`, and `WithReloadInterval` feeding both. The decisions below were settled with Saif in explore and review on 2026-12-07.

wagslane/go-rabbitmq v0.16.1 wraps amqp091-go v1.12; the reviewer checked these against the source:

- `NewClusterConn(resolver, opts...)` dials while building. Its `Resolver` is `Resolve() ([]string, error)`, asked for URLs on every connect and reconnect, which tries them in turn.
- Reconnects back off exponentially from a base interval, capped at 16x with 25% jitter.
- `Close` stops the reconnect loop through a done channel, but:
  - a second `Close` blocks forever;
  - `Close` waits on the lock a reconnect holds through a whole dial;
  - during an outage the underlying close returns `amqp.ErrClosed`.
- Its logger interface is printf-style (`Fatalf`, `Errorf`, `Warnf`, `Infof`, `Debugf`). The library never calls `Fatalf` in v0.16.1. Its one log line carrying a URL already passes `url.Redacted()`, and its default logger writes to the standard `log` package. amqp091's dial errors carry host:port, not the URL.
- amqp091's `DialConfig` writes the dialled host into a shared `TLSClientConfig.ServerName` when it's empty. It uses `Config.Properties` as given when non-empty, and prefers `Config.Vhost` over the URL path.
- `Conn.IsClosed` takes the lock a reconnect holds through a dial.

## Goals / Non-Goals

**Goals:** a connection that survives broker restarts and network drops, rotating credentials, TLS across several brokers, one config shape with the data clients.

**Non-Goals:**

- Publishers and consumers. Saif's requeue, dead-letter and drop policy for them is parked in memory for that change.
- Payloads and content types.
- Declaring topology.
- Telemetry; per-message spans and propagation come with publishers and consumers.
- Wrapping `*rabbitmq.Conn` in a type of our own.

## Decisions

### 1. Build on go-rabbitmq and hand out `*rabbitmq.Conn`

Reconnecting, recovering channels, re-declaring topology on reconnect, and confirms whose delivery tags reset on reconnect are solved, fiddly problems that go-rabbitmq solves below the publishers and consumers we'll build later. The cost is a pre-1.0 type in the API: a breaking go-rabbitmq release means a minor bump here. Wrapping it now would be speculative, since our own later modules are its only consumers (Saif's choice).

### 2. Config

| Key | Default | Maps to |
|-----|---------|---------|
| addrs (host:port) | required | the Resolver's URLs, one per address, in order |
| user | required | URL user info |
| password (configvalue.String) | none | URL user info, read on every Resolve |
| vhost | / | amqp.Config.Vhost |
| tls (tlsconfig.ClientConfig) | disabled | TLS in the dial (Decision 3) |
| connect_timeout | 10s | the dial's deadline, TLS and AMQP handshakes included |
| heartbeat | 10s | amqp.Config.Heartbeat |
| reconnect_interval | 5s | the base reconnect interval |

`addrs` has redisclient's key and rule, as Saif chose. Each entry is split with `net.SplitHostPort` into a non-empty host (an IPv6 address in brackets) and a port from 1 to 65535. A bad entry is reported under `addrs[i]` with an exported `ErrInvalidAddress` in errors.go, and an empty list fails as a required field. There's no default port.

Zero means the default through resolvers beside `Default*` constants. Negative durations fail under their own key, and a heartbeat between zero and 1s fails too, since amqp091 reads it as "use the server's interval". Heartbeats can't be turned off. Every problem is reported at once.

The vhost goes in `amqp.Config.Vhost`, which amqp091 prefers over the URL path, so there's no path escaping. Channel max, frame size and locale keep the library's defaults. `amqp.Config.Recovery` stays nil, since amqp091's experimental recovery would race go-rabbitmq's reconnect loop.

### 3. TLS in the dial, verified per address

amqp091 writes the first dialled host into a shared `TLSClientConfig.ServerName`, so with several brokers every later dial would verify against the first broker's name. So the URLs use the `amqp://` scheme and TLS happens in `amqp.Config.Dial`:

1. dial TCP with the connect timeout's deadline;
2. `tls.Client(conn, cfg)` on a clone of tlsconfig's config, whose server name is the dialled host unless `server_name` is set;
3. the handshake runs under the same deadline;
4. the deadline stays on the connection, so the AMQP handshake runs under it too, and amqp091 clears it once the connection is open, as its own `DefaultDial` relies on. A broker that accepts TCP and TLS and then stalls fails the dial within `connect_timeout`, rather than hanging the build or a reconnect for good.

tlsconfig's verifier checks the connection's server name, so each broker is verified under its own name. A cloned config can't send an IP address as the server name. tlsconfig's own verifier, which it installs when a CA is set, then falls back to `server_name`. So with a CA set and several addresses, any of them an IP, `server_name` is required, and validation fails without it. With the system roots, crypto/tls checks an IP server name against the certificate's IP addresses itself, so no rule is needed. A single IP address follows the data clients' rule: the host is copied into the TLS settings before the config is built.

### 4. Credentials through the Resolver

The Provider builds a `Resolver` whose `Resolve` returns one `amqp://user:password@host:port` URL per address, built with `net/url` from the fields and `Reloader.Get`'s password. A rotated password file is picked up by the next connection made after the reload interval, as docs/data-clients.md says for the data clients. An unset password gives URLs with the user only. Errors the Provider returns name the address, never the URL.

### 5. Building connects, and closing is bounded

go-rabbitmq dials when the connection is built, so a named connection connects when something injects it, before start, and an unreachable broker or rejected credentials fail building the app. Building blocks graph construction for up to the number of addresses × `connect_timeout`, and fx's start timeout doesn't cover it; the README says so. Saif accepted this.

`OnStop` closes in the background, bounded by its context, as postgresclient does. It returns an error naming the client when the context ends first, and treats `amqp.ErrClosed` as closed. The module hands out the raw connection, so a named connection must not be closed by its users: the app closes it on stop, and the README says so. If a user closed it anyway, the library's second close would block, and the bounded close returns the error naming the client, leaving the blocked goroutine behind.

Closing waits on the lock a reconnect holds through a dial. If addresses time out rather than refuse, as on a black-holed network, that wait can outlast the stop timeout, up to addresses × `connect_timeout`. Stop then returns the error naming the client. The README says so beside how long building can block. A connection built by hand registers no hooks; its caller closes it.

The client name is added as `connection_name` to `amqp.NewConnectionProperties()`, which keeps the default product, version and platform properties, so the broker's management UI shows it. That's developer wiring through `WithName`, and `ProvideClient` passes the name.

### 6. Logging

The adapter is always passed to go-rabbitmq, discarding when there's no logger, so the library's default logger, which writes to the standard `log` package, is never used. Following mysqlclient and redisclient, each record has:

- a fixed message, `amqp client`;
- the formatted line under `text`;
- the client name under `client`;
- level Error for errors and fatals, never `os.Exit`, Warn for warnings, Debug for info and debug.

Before formatting, a string argument that parses as a URL with user info goes through `urlmask.Raw`. That covers any URL go-rabbitmq might pass in a later version, without scanning free text.

### 7. Health

The README's readiness check runs `IsClosed` bounded by the check's context, since `IsClosed` waits on the lock a reconnect holds through a dial. A timeout counts as unhealthy.

### 8. Tests

The unit tests cover:

- config validation and defaults;
- the address rule (each IPv6 and port case);
- URL building;
- two dials to different hosts verifying under their own names;
- argument masking in the adapter;
- fx wiring.

Integration tests use testcontainers-go's RabbitMQ module, skipped under `-short`:

- connect;
- a reconnect after the management API force-closes the connection, and after a broker restart with `rabbitmqctl stop_app` and `start_app` inside the container, which keeps its port mapping;
- password rotation (`rabbitmqctl change_password`, rewriting the file, then a forced close);
- no password in any record or error during a rejected-password build and reconnect;
- TLS with a private CA;
- several addresses with the first unreachable, on the first connect and after a forced close;
- `connection_name` visible through the management API;
- stopped while the broker is down: stop returns promptly without error and nothing reconnects;
- closed on stop with no reconnect.

### Dependencies

| Requires | Why |
|----------|-----|
| github.com/wagslane/go-rabbitmq | reconnects and channel recovery (Decision 1); brings amqp091-go |
| config/configvalidator, config/configvalue, tls/tlsconfig, url/urlmask | config, rotation, TLS, masking |
| go.uber.org/fx, testify | wiring and tests |
| testcontainers-go and its RabbitMQ module | integration tests |

## Risks / Trade-offs

- [A breaking go-rabbitmq release] → contained in this module, at the price of a minor bump (Decision 1).
- [Reconnect goroutines behind a connection built before a failed start] → accepted, as for the data clients.
- [Several IP-addressed brokers with TLS and a CA] → need a shared `server_name` every certificate carries; validation enforces it.

## Migration Plan

New module, one pull request; it requires only published siblings.

## Decided during implementation

Task 1.1 checked design.md's Context against the module cache sources of go-rabbitmq v0.16.1 and amqp091-go v1.12.0 on 2026-12-07. Every claim there holds:

- `NewClusterConn` dials inside `NewConnectionManager` before returning; `Resolver` is `Resolve() ([]string, error)`, called by `dial` on the first connect and on every `reconnect`, trying the URLs in order and joining the errors.
- `backoff.Delay` shifts the base by `min(attempt, 4)` and subtracts up to a quarter as jitter.
- `Conn.Close` sends on the reconnect subscriber's close channel, which only one receive drains, so a second `Close` blocks forever. `ConnectionManager.Close` then takes the write lock that `reconnect` holds across `dial`, and returns the underlying `Connection.Close`, which is `amqp.ErrClosed` for a connection already dropped. `IsClosed` takes the same write lock.
- The logger interface is `Fatalf`, `Errorf`, `Warnf`, `Infof`, `Debugf`, all printf-style; nothing outside the library's own `stdDebugLogger` calls `Fatalf`. Its default logger writes through the standard `log` package.
- amqp091's `DialConfig` writes the URI host into `TLSClientConfig.ServerName` only for an `amqps://` URL; it prefers a non-empty `Config.Vhost` over the URI's, and keeps a non-empty `Config.Properties`.

What was open:

- A custom `Config.Dial` with an `amqp://` URL: amqp091 calls it with `("tcp", host:port)`, IPv6 hosts rejoined in brackets, and does no TLS of its own, since its TLS branch runs only for `amqps://`. `TLSClientConfig` stays nil and is never touched, so the TLS in the dial is the only TLS.
- The deadline: amqp091's `openComplete` clears it through a `SetDeadline` type assertion on the connection it was given, which a `*tls.Conn` satisfies and passes to the TCP connection. So the deadline the dial sets covers the TLS handshake and the AMQP handshake, and is gone once the connection is open.
- Where a URL reaches a log line or error: go-rabbitmq logs a failed dial with `url.Redacted()` (the password becomes `xxxxx`), and the adapter's masking runs on that string too. Its resolver error wraps whatever `Resolve` returns, and ours returns none. amqp091's `ParseURI` errors could carry a URL through `*url.Error`, but the URLs are built with `net/url`, which escapes spaces and every other character `ParseURI` rejects, so they always parse. amqp091's dial errors are the dialler's, which name `host:port`; a rejected login is `amqp.ErrCredentials`, which names nothing.
- A heartbeat under 1s: `openTune` negotiates in whole seconds with `pick`, so it becomes 0, and `pick(0, server)` takes the server's interval; `DialConfig` turns a zero `Config.Heartbeat` into 10s. Hence the 1s floor, and no way to turn heartbeats off.
- crypto/tls's `hostnameInSNI` drops an IP address, so `ConnectionState.ServerName` is empty for a dialled IP, and tlsconfig's verifier falls back to `server_name`, as Decision 3 says.

Found while checking, recorded rather than acted on:

- `openTune` writes a `capabilities` entry into the `Config.Properties` map it's given. Dials of one connection are serialised under go-rabbitmq's lock, and each build makes its own map, so nothing races.
- With no password, amqp091's `ParseURI` keeps its default password, `guest`, for a URL that has a user and no password, so the login sends `guest` rather than an empty password. RabbitMQ's internal backend refuses any password login for a user without a password hash, so for such a user the result is the same refusal either way.

Implementation, 2026-12-07:

- The Config carries no validate tags; `Config.Validate` checks everything, `user` and the negative durations included, and the tls section through `configvalidator.ValidateField`. configvalidator skips a Validator when a tag failed on or beneath it, so with tags a negative heartbeat would have hidden a missing address, against "every problem at once". Required and negative values report as the `required` and `gte` rules would; the heartbeat floor reports as `min=1s`, so it needs no sentinel.
- The server-name error is `ErrServerNameRequired`, reported under `tls.server_name`.
- A single address's host goes into the TLS settings whether it's an IP address or a name, as redisclient does; for a name the dial would set the same server name anyway.
- The dialler wraps a failed TLS handshake as `handshaking with <host:port>`, so it names the address like a failed TCP dial does. Errors after the transport is open, such as `amqp.ErrCredentials`, come from amqp091 and name nothing.
- The unit tests drive the fx wiring and the bounded stop against a minimal fake broker in helpers_test.go that completes the AMQP handshake on 127.0.0.1, so they run under `-short`. The stop test closes the connection as its user first, so the app's close is the library's blocking second one; the error naming the client is read from fx's OnStopExecuted event, since fx returns the context's error once the stop context ends, as postgresclient's test does.
- `TestDialVerifiesEachHostUnderItsOwnName` routes two host names to two TLS listeners through a dial function the test supplies, since the host can't resolve arbitrary names; export_test.go exposes the dialler with that seam.
- go.mod requires amqp091-go v1.14.0 directly, above the v1.12.0 go-rabbitmq v0.16.1 requires: govulncheck reports GO-2026-6372, called through the module, and ten more in v1.12.0, fixed by v1.13.0 and v1.14.0. Every Context claim above was rechecked against v1.14.0's source and holds; v1.14.0 also zeroes the SASL password on the connection's own config copy once it opens, which touches nothing the resolver builds.

Review fixes, round 1 (2026-12-07):

1. An address that passed the host:port rule but not amqp091's `ParseURI`, such as `[127.0.0.1]:5672`, failed every connect with a `*url.Error` holding the whole URL, password included, which go-rabbitmq joined into the build error and logged with `%v`. Validation now runs `amqp.ParseURI` on the URL the resolver builds, through the same `amqpURL` function, with a placeholder user, and reports `ErrInvalidAddress` under `addrs[i]`. As defence in depth, the logger adapter walks an error argument's tree for `*url.Error`s and replaces each one's URL, raw and quoted, with its urlmask form, which is `***` for a URL that doesn't parse; it scans no other text. Task 1.1's claim that the URLs always parse was wrong for such addresses.
2. The README says, beside "Building connects", that a named connection built before a failed build or a rolled-back start stays connected and reconnecting, as the Risks accept.
3. `ErrServerNameRequired` applies only when tlsconfig installs its CA verifier: TLS enabled, a CA set and insecure_skip_verify off.
4. The integration tests poll the management API with `require.EventuallyWithT`, and the request helpers take a `require.TestingT`, so a failing request reports its error rather than only timing out.
5. The logger adapter's comments that restated their line are gone.

Review fixes, final nits (2026-12-07):

1. The Password godoc and the README say an unset password authenticates with amqp091's default password, guest.
2. The tests' unreachable address is a listener held for the whole test that resets each connection as it's accepted, replacing a freed ephemeral port that a parallel test's :0 bind could reuse. A bound socket that never listens was tried first: macOS drops the SYN rather than resetting, so connects waited out connect_timeout.
3. The stop hook's godoc and the README say a close can also wait on a half-open connection for a close-ok until heartbeats time out, about three heartbeat intervals, still bounded by the stop context.
4. ErrServerNameRequired's godoc is rewrapped at 120 columns, and ErrInvalidAddress's names addresses amqp091 can't parse.

## Rollup at archive

Widen docs/data-clients.md to cover data and messaging clients, keeping its file name so links stay valid (Saif's choice). Retitle it, adjust its introduction, and add an AMQP section: why the client builds on go-rabbitmq and hands out its connection, credentials through the Resolver, TLS verified per address, and building connects.

## Outcome

What happened against this design, recorded at archive (2026-12-07):

- Shipped in one pull request: amqp/amqpclient at 0.1.0, registered in go.work with a root README row.
- Deviations: amqp091-go bumped to v1.14.0 for govulncheck; Config validates without tags; an unset password sends amqp091's default, guest (see "Decided during implementation").
- Review fixes: see the review-fix entries above (proposal review 23 findings; implementation review 2 rounds).
- Rollup: docs/data-clients.md widened to "Data and messaging clients" with an AMQP section, as Saif chose. Its link to add-data-clients now points at the archive.
- Follow-ups: publishers and consumers, with the ack policy parked in memory; TLS across two real brokers is unit-tested only.
