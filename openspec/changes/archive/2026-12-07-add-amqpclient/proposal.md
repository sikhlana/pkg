# Proposal

## Why

Services publish to and consume from RabbitMQ, and amqp091-go connections never reconnect: the earlier library's amqp provider dialled once, its publisher opened a channel per message, and its consumer returned an error when the channel closed, leaving a restart as the only recovery. The publisher and consumer modules that come later need a connection underneath them that survives broker restarts and network drops, with the same config, credential rotation and TLS rules as the data clients (`add-data-clients`).

## What Changes

- New module `amqp/amqpclient`: an AMQP 0-9-1 connection built on wagslane/go-rabbitmq, handed out as its `*rabbitmq.Conn` so the later publisher and consumer modules use go-rabbitmq's channel recovery, confirms and consumer drain on top of it.
- It reconnects on its own with backoff, re-reading its password as it connects, so a rotated secret file is picked up by the next connection after the reload interval, and verifies TLS through `tlsconfig.ClientConfig`.
- Config with separate fields only, no URL:
  - `addrs` (host:port, tried in turn on each connect, the same key and rule as redisclient), `user`, an optional `password` (`configvalue.String`), `vhost`, `tls` (each broker verified under its own name);
  - `connect_timeout` (10s), `heartbeat` (10s), `reconnect_interval` (5s base, the library backing off up to 16x with jitter).
- A `Provider` for connections built by hand (the caller closes them), and `ProvideClient(name, ...)` with `NameTag(name)` for named connections, built where injected and closed on stop. The name becomes RabbitMQ's `connection_name`.
- The connection's log output goes through the app's logger, with credentials masked.
- Out of scope:
  - publishers and consumers, including the requeue, dead-letter and drop policy decided for them;
  - payloads and content types;
  - declaring exchanges, queues and bindings;
  - telemetry, which is per publish and per delivery, so it comes with the publisher and consumer changes.

## Capabilities

### New Capabilities

- `amqpclient`: building, configuring and keeping alive AMQP connections, with rotating credentials and TLS.

### Modified Capabilities

None.

## Impact

- New module `amqp/amqpclient` at 0.1.0, registered in `go.work` and given a root README row. Exposure shapes are Provider and named instances; it has a Module, a Config and no runner.
- New dependencies, in that module only: `github.com/wagslane/go-rabbitmq` (and through it `github.com/rabbitmq/amqp091-go`), plus testcontainers-go and its RabbitMQ module for the integration tests. It also uses the published `config/configvalidator`, `config/configvalue`, `tls/tlsconfig` and `url/urlmask`.
- No existing module changes.
