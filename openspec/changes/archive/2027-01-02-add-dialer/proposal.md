# Proposal

## Why

The client modules connect straight to their servers. An app whose database or broker sits behind a bastion or a SOCKS5
proxy needs a tunnel run beside it, or its own dialling code in every driver, and that code is easy to get wrong: through an
SSH connection as it comes, Redis, MySQL and AMQP fail on their first use and a cancelled Postgres query hangs.
`ssh/sshclient` is out, so the way through a bastion can now be a config choice.

## What Changes

- New module `dialer`: named ways out of the process, which the operator defines under the app's `dialers` section. Each
  entry picks a backend with `mode` and holds a section per backend, as cache's entries do with their stores.
- Every backend is registered through the fx graph, ours included, and the app lists those it wants: `native` from `dialer`
  itself, `ssh` from the new `ssh/sshdialer` and `socks5` from the new `socks5/socks5dialer`. An app registers one of its own
  the same way, with its own config section.
- The client modules for Redis, Postgres, MySQL, AMQP and HTTP take a `dialer` key naming an entry. Unset connects directly,
  as today. A name that isn't an entry fails the client's build, and nothing ever falls back to a direct connection.
- A dialer connects when something first dials through it, is proved to work at startup when a client uses it, and connects
  again on the next dial after a loss. Everything using one dialer shares its connection.
- New module `testing/dialertest`: a suite that proves a backend's connections behave as the drivers need, for authors of
  their own.
- `fx/fxwiring` takes over the code cache has for registering factories and handing each its config section, which `dialer`
  needs too. Cache keeps its API and behaviour.
- The constitution gains an exception to "operator config names only what code declares": the operator's dialer names, which
  only other config keys refer to. It also names `dialer` as a contract module that clients may import.
- Out of scope:
  - telemetry's exporters. OTLP over HTTP takes only a whole client, which drops the exporter's own timeout and TLS
    handling, so they need a design of their own;
  - a dialer that goes through another, WireGuard and OpenVPN, which an app can register as its own backend;
  - one dialer for every client by default, and dialers for servers, which accept connections rather than open them;
  - SFTP.

## Capabilities

### New Capabilities

- `dialer`: the operator's named dialers, the backends an app registers for them, and when they connect and close.
- `sshdialer`: a dialer whose connections go through an SSH server.
- `socks5dialer`: a dialer whose connections go through a SOCKS5 proxy.
- `dialertest`: the suite that proves a backend keeps the dialer contract.

### Modified Capabilities

- `redisclient`, `postgresclient`, `mysqlclient`, `amqpclient`, `httpclient`: each can connect through a named dialer.
- `amqpclient`: a dropped connection waits 1s by default before it first tries again, where it waited 5s.
- `fxwiring`: modules register named factories and read their config sections through it.

## Impact

Exported API changes, all additions:

- `fx/fxwiring` 0.2.0: the factories and sections.
- `redis/redisclient`, `postgres/postgresclient`, `mysql/mysqlclient` 0.4.0, `amqp/amqpclient` 0.3.0 and `http/httpclient`
  0.6.0: `Config.Dialer` and `ProviderParams.Dialers`. Each requires `dialer`.

Behaviour behind an unchanged API:

- `amqp/amqpclient` 0.4.0: the default reconnect interval, for every connection, through a dialer or not.

Internals only:

- `cache` 0.7.0, moved onto fxwiring's factories. Minor only because it requires the new fxwiring.
- `cmd/pkg` 0.1.8 to 0.1.11, one per pull request: its generated index, and where a scaffold wires a dialer and its backends.
- `ssh/sshclient` 0.1.1, a README pointer to `ssh/sshdialer` where it says its connections refuse deadlines.

New modules, all at 0.1.0:

- `dialer`: a singleton, `Dialers`, with a `Module`, a `Config` and no runner. Needs only modules the clients have already. Its
  README's test helper and its links to the backends take it to 0.1.1 and 0.1.2.
- `ssh/sshdialer`: a `Module` that registers the `ssh` backend, whose section is sshclient's `Config`. No runner.
- `socks5/socks5dialer`: a `Module` that registers the `socks5` backend, a `Config` and no runner. Needs `golang.org/x/net`, and
  `github.com/things-go/go-socks5` as the proxy in its tests.
- `testing/dialertest`: a test helper, with no `Module`, `Config` or runner. Needs `golang.org/x/net`.

Modules that embed a changed client's config gain the key with no change of their own: `redis/rediscache`,
`redis/redislock`, `redis/redisbroadcast` and `amqp/amqpqueue` through their clients, and `llm/llmclient`,
`http/httprestclient` and `http/httpbroadcast` through httpclient. One path doesn't: an llmclient built without fx and without an
`HTTPClient` makes its own, with no dialers, so a `dialer` in its config fails the build. Such an app passes an `HTTPClient` built
through httpclient's Provider, as it can today.

Four new root README rows, `go.work` registrations, `docs/dialer.md`, and edits to `docs/config.md`, `docs/data-clients.md`,
`docs/ssh.md`, `docs/wiring.md` and `openspec/config.yaml`.
