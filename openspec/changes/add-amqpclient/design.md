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

(Filled in by task 1.1 and the implementation.)

## Rollup at archive

Widen docs/data-clients.md to cover data and messaging clients, keeping its file name so links stay valid (Saif's choice). Retitle it, adjust its introduction, and add an AMQP section: why the client builds on go-rabbitmq and hands out its connection, credentials through the Resolver, TLS verified per address, and building connects.
