# pkg

Reusable Go modules I reach for day to day, built around [Uber fx](https://uber-go.github.io/fx/). Each subdirectory is an independently versioned Go module, so importing one never pulls in the dependencies of another.

## Modules

Each module gets a row here, in alphabetical order, as it lands. Import paths follow `go.saifmahmud.name/pkg/<dir>`.

| Module | Description |
|--------|-------------|
| [amqp/amqpclient](./amqp/amqpclient) | AMQP 0-9-1 connections for fx apps on go-rabbitmq, named or built by hand: built only where injected and connected as they're built, configured from separate fields rather than a URL, tried across several brokers in turn, reconnecting on their own with backoff, with a password re-read on every connect and TLS verified per broker |
| [amqp/amqpfaults](./amqp/amqpfaults) | Turns AMQP 0-9-1 channel and connection exceptions, and returned unroutable messages, into faults: a named sentinel per common reply code, a category saying how to retry, and a message that never carries the broker's reason text |
| [amqp/amqpqueue](./amqp/amqpqueue) | A queue backend over RabbitMQ on queues the operator provisions: confirmed, persistent sends, retries that wait on the broker in one retry queue per configured delay tier, dead letters with their reason, attempt counts across retries and redeliveries, and a per-consumer acknowledgement timeout from the handler timeout |
| [broadcast](./broadcast) | Delivers messages on topics to every replica of a service through a backend the operator selects by name: best-effort, at most once and ordered per topic, with the sender's own subscribers run once whatever the backend, payloads through a codec chain, a heartbeat an app can add to readiness, and spans and metrics by injection |
| [cache](./cache) | Keeps values by key for a lifetime as JSON, in store instances the app declares by name and the operator configures, a cache per instance: typed reads, read-through with one load per key per process, stale-while-revalidate refreshed by one replica, atomic adds and counters, a byte-bounded in-process memory store and a discard store, and spans and metrics by injection |
| [cache/tieredcache](./cache/tieredcache) | A layered cache store, one per tiered instance the app declares: a byte-bounded in-process copy in front of another declared instance, copies capped by a lifetime the app sets and never outliving their value, counters and compare-and-swap on the store beneath, and drops of changed keys broadcast to every layer over the changed instance on the service's replicas |
| [cli](./cli) | Cobra scaffolding for a program's main: signal handling, exit codes, root and version commands, build info |
| [codec](./codec) | Encodes and decodes values by media type through ordered chains of codecs, independent of any transport: JSON, protobuf and protojson codecs, and chains that reject malformed or overlapping claims and find the codec to decode a media type into a target or to encode a value |
| [config/configloader](./config/configloader) | Loads the app's config struct from typed defaults, a config file and the environment, then validates it |
| [config/configsize](./config/configsize) | Byte sizes an operator writes with an SI or IEC unit, such as 64MiB or 64MB, or as a number of bytes, decoded into one field type that validate tags still check as a byte count |
| [config/configvalidator](./config/configvalidator) | Validates a config struct with its validate tags and Validate methods, reporting every violation by config key |
| [config/configvalue](./config/configvalue) | Config values an operator gives inline or as a file: URI, opened by the module that uses them and re-read as their files rotate, keeping the last good value |
| [crypt](./crypt) | Authenticated encryption and signed, optionally expiring tokens under keys the operator lists and rotates, as standard JOSE through jwx: every value bound to a purpose, separate encryption and signing keys derived from each listed key, every header pinned, previous keys reported for lazy re-encryption, and typed values as JSON |
| [dialer](./dialer) | Named ways out of the process for an app's clients, defined by the operator as entries that each pick a backend, direct or one the app registers, and hold its settings: connected on the first dial, proved to work as the app starts, closed after the clients that use them, with failures a client retries as it does a direct connection's |
| [dialer/socks5dialer](./dialer/socks5dialer) | The socks5 backend for dialer: an app's connections through a SOCKS5 proxy, such as a VPN's sidecar, host names left to the proxy, each still a TCP connection whose socket drivers can check, and a password re-read as its file rotates |
| [faults](./faults) | The vocabulary every store's faults share: a category per failure that says whether and how to retry it, sentinels for failures several stores report, and lookups that classify an error from any store without importing its module |
| [filesystem](./filesystem) | Named disks for an app's files, declared in code and each put by the operator on one of the drivers the app lists, a directory no name or symbolic link leads out of, the process's memory, or one of its own over any afero backend: an afero.Fs with afero's functions as methods, io.Copy between disks, and the same names, errors and refusals on every driver, so what works in a test on the memory driver works on a disk |
| [fx/fxwiring](./fx/fxwiring) | How this repo's modules wire themselves into fx, never imported by their consumers: one name rule for instance and declared names, the per-instance tags, named instances built from their spec, singletons with optional settings, registered factories that build what an instance runs on from its config section, and startup checks that operator config names only what code declared |
| [grpc/grpcserver](./grpc/grpcserver) | gRPC services from the fx graph on named httpserver servers through connect-go v2: plain gRPC clients over h2c without TLS or HTTP/2 with it, calls bounded by their deadline and max_call_duration, streams that end with Unavailable when the server shuts down, ordered interceptors, internal errors kept off the wire and logged, optional reflection, and httpserver's span named after the procedure |
| [http/httpaccesslog](./http/httpaccesslog) | Logs one line for each request on the httpserver servers an app adds it to, HTTP or gRPC: the matched route, the status the caller understands and a call's code, filtered by status, at a level the operator chooses, with every value from the URL masked unless its name is listed as safe to show, and never the path |
| [http/httpauth](./http/httpauth) | Bearer-token guards that handlers attach to their own httprouter routes as Echo middleware: access keys in a prefixed, checksummed format looked up by SHA-256 through the app's own function, JWTs verified against the JWKS of issuers the operator names, the app's own principal type on the request's context, RFC 6750 refusals that never say which check failed, failures to check a token never answered 401, and guards httpopenapi documents |
| [http/httpbroadcast](./http/httpbroadcast) | A broadcast backend over HTTP between a service's replicas: peers found through a headless service's DNS name on every broadcast, frames posted to each, retried only when they certainly weren't delivered, and accepted only from peers authenticated by mutual TLS or a rotating pre-shared key |
| [http/httpclient](./http/httpclient) | Named outbound net/http clients for fx apps: built only where injected, with operator-tuned timeouts and pools, rotating TLS, a proxy from config alone and per-client ordered middleware |
| [http/httphealth](./http/httphealth) | Liveness and readiness probes for fx apps on a dedicated health server that answers until the app's other servers have drained, with readiness built from the app's checks and every server the command runs, and probes mountable on the app's own routers |
| [http/httpnegotiation](./http/httpnegotiation) | Content negotiation shared by httprouter and httprestclient: request bodies decoded by Content-Type, responses encoded by Accept with a JSON default, and codecs such as protobuf plugged in once for the whole app |
| [http/httpopenapi](./http/httpopenapi) | OpenAPI 3.1 documents of httprouter servers, served on each server's own router and built from the structs and, when plugged in, proto messages its handlers already accept and return, with parameters, validate-tag keywords, problem responses and media types from the code |
| [http/httppagination](./http/httppagination) | Offset, simple and keyset cursor pagination over SQL the caller writes: page and cursor parsing with per-endpoint caps, navigation and counts in Link and Pagination-* headers with query-only links, and cursors signed with the app's crypt keyring and bound to their listing |
| [http/httpproblem](./http/httpproblem) | RFC 9457 problem details for routers and plain net/http middleware alike: errors opt in to every member a client sees, carry their own type, code and extension members, and extractors add members to every problem |
| [http/httpratelimit](./http/httpratelimit) | Token-bucket rate limits that handlers attach to their own httprouter routes as Echo middleware: limits the operator sets per named limiter, buckets keyed by a developer's function and kept in a cache instance the operator names so every replica shares them, time on the store's clock, 429 problems with Retry-After and X-RateLimit headers, and requests let through when the cache fails |
| [http/httprestclient](./http/httprestclient) | resty REST clients for fx apps, declared in one call over an httpclient client of the same name: a base URL, and retry on network errors, 429 and 5xx with backoff and Retry-After |
| [http/httprouter](./http/httprouter) | Echo v5 routers for httpserver servers, declared with their routes in one call: per-handler middleware scopes, opt-in CORS and CSRF, RFC 9457 errors, the route on the request's span, and Laravel-style precognitive requests validated without running the handler |
| [http/httpserver](./http/httpserver) | Named HTTP servers for fx apps: bound and served only by the commands that run them, with per-server ordered middleware, client IP resolution through trusted proxies, graceful shutdown and rotating TLS with HTTP/2 |
| [http/httpvalidation](./http/httpvalidation) | Request validation for routers and plain net/http handlers: structs checked against their tags and app-wide custom rules, proto messages against protovalidate constraints when plugged in, and failures rendered as a 422 problem naming each field by its path, as the client sent it, with codes the client translates |
| [kernel](./kernel) | Turns cobra commands into fx apps run by kernelrun, with the logging flags, the event logger, opt-in config loading through Options.Config, and failures reported once in the log's format |
| [kernelrun](./kernelrun) | Runs an fx app's named runners between its start and stop: the first to return stops the rest, panics become crashes, and OnStop hooks see the outcome |
| [llm/llmclient](./llm/llmclient) | Named model clients over providers registered by name, openai and anthropic built in: completion, streaming, structured answers validated against their full schema with one retry carrying the violations, embeddings, every attempt's usage recorded through OpenTelemetry and an app Recorder, per-call failures carrying a faults category, client-side pacing, HTTP through httpclient, and API keys re-read as they rotate, never from the environment |
| [llm/llmprompt](./llm/llmprompt) | Renders a package's markdown prompt templates from an fs.FS as one set, so prompts include each other by file name, under an allowlisted, deterministic function set with a missing map key an error |
| [llm/llmschema](./llm/llmschema) | Structured-output schemas generated strict from Go types and proto messages or made strict from published fragments: open objects and recursion refused, runtime enums by path, wire forms per provider with removed limits written into descriptions in property order, and answers validated against the full schema with every violation by JSON Pointer |
| [lock](./lock) | Named lease locks across a service's replicas, in a store the operator picks by name: owner-checked acquire, refresh and release, waiting with jittered backoff, functions run under a lease kept alive and cancelled when it's lost, an in-process memory store, and spans and metrics by injection |
| [log](./log) | Builds the app's slog logger from developer wiring: level, format, destination, pluggable text handlers and record middleware |
| [migrate](./migrate) | Applies SQL migrations with goose to any database reached through a *sql.DB: named sets of .sql files, an app's own and its libraries', each with its own version table and checked before a database is used, under a lock held in the database itself, in named groups over one database or a list found at run time, from a one-shot command or a start hook |
| [mysql/mysqlclient](./mysql/mysqlclient) | Named MySQL pools for fx apps through database/sql, or one per tenant by hand: built only where injected, pinged at start, configured from separate fields rather than a DSN, with a password re-read per connection, rotating TLS and times scanned in UTC |
| [mysql/mysqlfaults](./mysql/mysqlfaults) | Turns MySQL errors into faults: a named sentinel per common error number, shared with the other stores where they report the same failure, a category saying how to retry, and a message that never repeats a value from the failed call |
| [password](./password) | Hashes passwords with argon2id under cost parameters the operator tunes, into PHC strings carrying their own parameters: verification under each hash's own parameters in constant time, a rehash flag when they differ from the configured ones, every stored field checked against fixed bounds before deriving, a cap on concurrent hashes, and overlong passwords refused |
| [postgres/postgresclient](./postgres/postgresclient) | Named Postgres pools for fx apps, or one per tenant by hand: built only where injected, pinged at start, configured from separate fields and never the PG* environment, with a password re-read per connection, rotating TLS and no plaintext fallback |
| [postgres/postgresfaults](./postgres/postgresfaults) | Turns Postgres errors into faults: a named sentinel per common SQLSTATE, shared with the other stores where they report the same failure, a category saying how to retry, the constraint's name, and a message that never repeats a value from the failed call |
| [proto/protoenum](./proto/protoenum) | Projects a generated protobuf enum into its full value names in enum order, the zero value withheld unless asked for, and resolves names back to values, failing closed |
| [proto/protoschema](./proto/protoschema) | Builds JSON Schemas from protobuf messages in protojson's shape, carrying their protovalidate rules and .proto comments, inline for a tool's input or as $refs with definitions for a document |
| [queue](./queue) | Sends messages to named queues and has each handled at least once by one consumer, through the brokers the app declares, each on a backend the operator picks by name: one retry, timeout, lease and dead-letter policy whatever the backend, per-queue overrides, payloads through a codec chain, an in-memory backend, and spans and metrics by injection |
| [redis/redisbroadcast](./redis/redisbroadcast) | A broadcast backend over Redis pub/sub on single node, Sentinel or cluster: channels namespaced by a required prefix so services sharing one Redis never read each other's messages, exactly the subscribed topics, and resubscribing after a reconnect without replaying what was missed |
| [redis/rediscache](./redis/rediscache) | A cache store over Redis on single node, Sentinel or cluster, one per cache instance that uses it, each with its own client and a key prefix no other instance shares: values under a required prefix and a cache segment, so services sharing one Redis never read each other's values and a service's cache keys never meet its locks, reads returning the remaining lifetime, single-key scripts for compare-and-swap and increment, pipelined batches, and a flush that deletes only the prefix's cache keys on every primary |
| [redis/redisclient](./redis/redisclient) | Named Redis clients for fx apps, single node, cluster or Sentinel as the config says: built only where injected, pinged at start, configured from separate fields rather than a URL, with a password re-read per connection, rotating TLS and commands bounded by their context's deadline alone on a single node, and by a 30s socket timeout too on a cluster or Sentinel unless the config sets one |
| [redis/redisfaults](./redis/redisfaults) | Turns Redis error replies and go-redis's nil reply and failed transaction into faults: a named sentinel per common reply, matched by its exact code word, a category saying how to retry, and a message that never repeats the reply's text |
| [redis/redislock](./redis/redislock) | A lock store over Redis on single node, Sentinel or cluster: one single-key Lua script each for owner-checked acquire, refresh and release, keys namespaced by a required prefix so services sharing one Redis never contend for each other's names, and leases expiring on Redis's own clock |
| [schedule](./schedule) | Runs a service's cron jobs, fixed in code or listed as keyed entries by the app's own sources, once per tick across its replicas through lock: each tick claimed under the instant its clock time first occurs in its IANA timezone, so a late replica, a repeated daylight-saving hour or a timezone change that keeps the tick on the same instant never runs it twice, runs capped per replica, overlapping runs skipped unless a job allows them, the tick on the run's context for idempotent work, and spans and metrics by injection |
| [ssh/sshclient](./ssh/sshclient) | Connects to SSH servers from operator config with their host keys checked against a known hosts file, runs commands on them with every argument quoted and opens connections through them: connecting bounded handshake and all, keepalives, and rotated keys and known hosts read per connection |
| [ssh/sshdialer](./ssh/sshdialer) | The ssh backend for dialer: an app's connections through an SSH server, host names left to the server, over one SSH connection that all of a dialer's clients share and the next dial makes again once it's lost, each with working deadlines and closing, so database drivers run over it as they do over TCP |
| [ssh/sshfilesystem](./ssh/sshfilesystem) | The sftp driver for filesystem: a disk's files on an SFTP server, over one SSH connection that the next call makes again once it's lost, with errors that say what the server's didn't, a copy that's cut off never taken for a whole one, and reading ahead, so any function of io is quick over a long link |
| [telemetry](./telemetry) | Sets OpenTelemetry up through fx: resource, W3C propagation and OTLP trace and metric export over HTTP or gRPC, configured from operator config over the OTEL_* variables, and off until an endpoint is set |
| [testing/broadcasttest](./testing/broadcasttest) | Test doubles for code that uses broadcast: a spy Sender that records broadcasts and fails them on demand, and an in-memory hub whose backend links several apps in one test as replicas through broadcast's real core |
| [testing/cachetest](./testing/cachetest) | Test helpers for cache: a conformance suite that proves a store honours cache's store contract, and a fake store that keeps values in-process and lets a test make the store fail |
| [testing/dialertest](./testing/dialertest) | Test helper for dialer: a conformance suite that proves a backend's connections keep net.Conn's contract, deadlines and closing included, that their remote address leads back to the same server, and that the backend dials, ends with its context and closes as dialer's contract asks |
| [testing/filesystemtest](./testing/filesystemtest) | Test helpers for filesystem: a disk in memory that a test gets in one line, and a conformance suite that proves a driver gives names, files, every function of io, renaming, appending, listings and errors the meaning filesystem's contract says, and says what the driver's storage can't do |
| [testing/httpclienttest](./testing/httpclienttest) | Fakes the outgoing side of an app's httpclient clients for tests: requests answered by ServeMux pattern through the app's own codecs, every request recorded, and a request nobody stubbed failing the test |
| [testing/httproutertest](./testing/httproutertest) | Serves an httprouter server's production handler in-process for handler tests, built from the modules the app lists, with requests and responses through the app's own codecs and problems and validation failures read back as the app renders them |
| [testing/llmclienttest](./testing/llmclienttest) | Provider-shaped answers for httpclienttest's fake, so llmclient consumers script OpenAI and Anthropic text, tool calls, streams, refusals, embeddings and errors, every error answer telling the SDKs not to retry it |
| [testing/locktest](./testing/locktest) | Test helpers for lock: a conformance suite that proves a store honours lock's store contract, and a fake store that locks in-process and lets a test hold a name for another owner or make the store fail |
| [testing/queuetest](./testing/queuetest) | Test doubles for code that uses queue: a spy Sender that records what the code under test sends and fails sends on demand, and an in-memory hub linking several apps as services on one broker through queue's real core and policy, with dead letters a test can inspect |
| [tls/tlsconfig](./tls/tlsconfig) | Turns client and server TLS settings into a tls.Config that re-reads rotating key pairs and CA files during handshakes, with client certificate policies |
| [url/urlmask](./url/urlmask) | Turns a URL into a string that's safe to log, masking query and path parameter values, passwords and fragments while keeping its shape |

[docs/faults.md](./docs/faults.md) says why the faults modules match and classify store errors the way they do.
[docs/lock.md](./docs/lock.md) says why lock, redislock and locktest make the promises they do.
[docs/cache.md](./docs/cache.md) says why cache, rediscache, tieredcache and cachetest make the promises they do.
[docs/rate-limiting.md](./docs/rate-limiting.md) says why httpratelimit and Cache.Update make the promises they do.
[docs/crypt.md](./docs/crypt.md) says why crypt makes the promises it does.
[docs/password.md](./docs/password.md) says why password makes the promises it does.
[docs/llm.md](./docs/llm.md) says why llmschema, llmprompt and llmclient make the promises they do.
[docs/auth.md](./docs/auth.md) says why httpauth and httpopenapi's Guarded make the promises they do.
[docs/grpc.md](./docs/grpc.md) says why grpcserver and httpserver's unencrypted HTTP/2 and shutdown signal make the promises they do.
[docs/wiring.md](./docs/wiring.md) says why fxwiring wires modules the way it does.
[docs/schedule.md](./docs/schedule.md) says why schedule makes the promises it does.
[docs/migrate.md](./docs/migrate.md) says why migrate makes the promises it does.
[docs/ssh.md](./docs/ssh.md) says why sshclient makes the promises it does.
[docs/dialer.md](./docs/dialer.md) says why dialer, sshdialer, socks5dialer and dialertest make the promises they do.
[docs/filesystem.md](./docs/filesystem.md) says why filesystem, sshfilesystem and filesystemtest make the promises they do.

## Installation

Import only what you need:

```bash
go get go.saifmahmud.name/pkg/<module>@latest
```

## Skills

Agent skills that build on these modules, installable with the [skills CLI](https://github.com/vercel-labs/skills) for Claude Code and the other agents it supports. [docs/skills.md](./docs/skills.md) says why they're shaped the way they are.

| Skill | Description |
|-------|-------------|
| [create-go-project](./skills/create-go-project/SKILL.md) | Scaffolds a Go service or CLI on these modules: the fx graph, operator config, httprouter servers, httphealth probes with a drain delay, tests, lint, make targets, Dockerfile and CI |

```bash
npx skills add sikhlana/pkg --skill create-go-project
```

## Commands

Released commands built on these modules, run straight from the module proxy with only Go installed (and git, for release).

| Command | Description |
|---------|-------------|
| [pkg](./cmd/pkg) | Writes create-go-project scaffolds, prints a module's recipes at the version a project uses, and checks module READMEs against their outline |
| [release](./cmd/release) | Plans, checks and publishes the module releases of a repository laid out like this one, public or private, and scans its modules for known vulnerabilities |

```bash
go run go.saifmahmud.name/pkg/cmd/pkg@latest --help
```

## How a module is shaped

fx is the integration layer, not a requirement. Every module works both ways:

```go
// With fx: list the module and supply what it needs.
app := fx.New(
    mymodule.Module,
    fx.Supply(mymodule.Config{Address: "localhost:6379"}),
    fx.Invoke(func(c *mymodule.Client) { /* ... */ }),
)

// Standalone: constructors take a plain Params struct.
c, err := mymodule.New(mymodule.Params{Config: cfg, Logger: logger})
```

Each module's README documents its Configuration, its Exported Members, and both usage styles. The conventions every module follows (how types are exposed, what goes in `Config` and what's wired in code, how long-running loops opt in to running) live in [openspec/config.yaml](./openspec/config.yaml).

## Versioning and releases

This is a multi-module repository. Each module has its own `go.mod`, `README.md`, `VERSION` file and `Makefile`, and is tagged on its own as `<module>/v<version>` (for example `log/v0.1.0`, or `http/httpserver/v0.2.0` for a module below the root).

Versions follow [semver](https://semver.org/):

- **Patch** (`0.1.0` to `0.1.1`): bug fixes, internal refactors, dependency updates, doc and test changes.
- **Minor** (`0.1.0` to `0.2.0`): new exported types, functions or methods.
- **Major** (`1.2.0` to `2.0.0`): breaking changes to a 1.x module. Before 1.0, breaking changes take a minor bump. A v2+ module's import path gains a `/vN` suffix, so majors are a last resort: v2 of `log` is a new module in `log/v2`, starting at `2.0.0` and tagged `log/v2.0.0`, as the go command expects.

CI sets a floor under the bump: [gorelease](https://pkg.go.dev/golang.org/x/exp/cmd/gorelease) compares the module's exported API with its last release and suggests the lowest version that change allows. `VERSION` can go higher (a behaviour change behind an unchanged API still deserves a minor), never lower.

Release flow:

1. Change a module and bump its `VERSION` in the same PR. A new module starts at `0.1.0`. Title the PR as a [Conventional Commit](https://www.conventionalcommits.org/en/v1.0.0/), such as `feat(cli): add Main`: squash merges make it the commit on `main`, and CI checks it.
2. CI lints, tests and scans the changed modules with `GOWORK=off`, so each builds against its siblings' published versions, and checks each `VERSION` against the API-diff floor and the repo's invariants. [cmd/release](./cmd/release/README.md) lists every check.
3. Merge to `main`. CI creates the `<module>/v<version>` tag and a GitHub release for every version not yet released, with notes listing that module's own commits.

Tags are never created by hand. The tool that checks and creates them is [cmd/release](./cmd/release), which [another repository](./cmd/release/README.md#in-another-repository) can pin and run too.

## Adding a module

1. Create the directory with a `go.mod` for `go.saifmahmud.name/pkg/<dir>`, a `VERSION` containing `0.1.0`, and a two-line `Makefile` including the shared targets:

   ```make
   REPO_ROOT := $(shell git rev-parse --show-toplevel)
   include $(REPO_ROOT)/make/module.mk
   ```

2. Write its `README.md` from the outline with `go run ./cmd/pkg readme new <dir>`, then replace each TODO; `make lint` checks it against the outline.
3. Run `make gowork`, which rewrites the root `go.work` to list every module directory and regenerates `cmd/pkg`'s module index, then bump `cmd/pkg/VERSION` by a patch. A command under `cmd/` needs no bump, since the index leaves commands out.
4. Add a row to the [Modules](#modules) table, or to [Commands](#commands) for a command under `cmd/`.
5. Follow the layout and conventions in [openspec/config.yaml](./openspec/config.yaml).

## Working in this repo

Every tool is pinned in [mise.toml](./mise.toml): run `mise install` once, then `make -C <module> fix lint test`, or `make sweep` across every module. Changes are spec-driven with [OpenSpec](https://github.com/Fission-AI/OpenSpec): each module's behavioural guarantees live in `openspec/specs/<module>/spec.md`, and changes are proposed, applied and archived under `openspec/changes/`. [AGENTS.md](./AGENTS.md) is the entry point for AI agents (CLAUDE.md links to it).

## Security

Report a vulnerability privately, as the [security policy](./.github/SECURITY.md) describes, not in a public issue.

## License

[MIT](./LICENSE)
