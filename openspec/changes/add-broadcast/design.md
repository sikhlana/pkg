# Design

## Context

See proposal.md for why. The decisions below were settled with Saif in explore on 2026-12-07; where a default was proposed and not argued over, it says so.

go-modules' `broadcast` (read from idio/go-modules origin/main) is the prior art, ported as an idea, not as code:

- `Config.Mode` switched between `noop`, `http` and `redis`, and both clients' Providers were optional dependencies wired just in case.
- The HTTP mode resolved a headless service and POSTed JSON to every address, the sender's own included, with a plain-string pre-shared key and its own server on its own port. A failed handler answered 400 with the handler's error text.
- The Redis mode published JSON on the raw topic name and started a goroutine per received message, so two messages on one topic could be handled out of order, and two services on one Redis read each other's topics.
- A sender received its own message on Redis and on HTTP whenever its pod was in the service's DNS answer, so whether its handler ran depended on the transport.

What this repo has to build on (origin/main):

- `codec` 0.1.0: `Codec`, `Chain` (`NewChain`, `Encoder`, `Decoder`, `Claimed`, `All`), `JSON`, and `codec/protobuf`. `JSON.Decode` reads one value and ignores what follows it; `NewChain` doesn't check that a codec's written type is one the chain claims.
- `redis/redisclient.Provider func(Config, ...Option) (redis.UniversalClient, error)`, `http/httpserver.Provider func(Config, http.Handler, ...Option) (*Server, error)`, `http/httpclient.Provider func(Config, ...Option) (*http.Client, error)`: all build nothing until called.
- go-redis v9.24.1's `PubSub` resubscribes after a reconnect, and drops a message when its channel stays full for a minute (`pubsub.go`, `WithChannelSendTimeout`).
- `tls/tlsconfig`: `client_auth: require_and_verify` on servers, `server_name` on clients, and `ErrNoServerName` when a client dials an address with a CA and no server name.
- `kernelrun.ProvideRunner`, `httphealth.CheckFunc` and `ProvideCheck`, `config/configvalue` for file-backed values, `config/configvalidator.Validate`.
- OpenTelemetry semconv v1.43.0, which the repo's modules import, with messaging attributes.

## Goals / Non-Goals

**Goals:**

- One delivery contract whatever the connector: best-effort, at most once, ordered per topic, the sender's echo always dropped.
- A connector, ours or a third party's, moves opaque bytes; everything else is the core's.
- Nothing outside the selected connector opens, binds, dials or reads a file.

**Non-Goals:**

- Durable or acknowledged delivery, replay, or delivery to a replica that wasn't connected. That's messagebus's territory.
- Sharded Redis pub/sub (`SPUBLISH`); it can join later as an option.
- Peer discovery other than DNS (the Kubernetes API, gossip).
- Fan-out across services. broadcast stays inside one service's replicas.
- Per-tenant buses. One broadcast per fx graph; a second can be built by hand.

## Decisions

### 1. Modules and where they live

`broadcast` sits at the repo root, as `codec` does: its connectors span groups (`redis/`, `http/`), so no group directory owns it. Connectors live under their transport's group as `redis/redisbroadcast` and `http/httpbroadcast`, so the core never imports Redis or HTTP. The test double is `testing/broadcasttest`.

### 2. One broadcast per graph

`broadcast.Module` provides a `*Broadcaster`, as itself and as `Sender`, and a `*Receiver`, one each. Consumers inject `Sender`, so a test swaps in the spy with `fx.Decorate(func(broadcast.Sender) broadcast.Sender { return spy })`. The constitution's run-loop rule splits receiving out: `broadcast.ProvideRunner()` opts a command in under `DefaultRunnerName` (`broadcast`). Several buses per graph would need every `ProvideSubscriber` keyed by a bus name for a case nobody has; a second bus can still be built by hand from the exported constructors.

### 3. Connectors: registered by name, opened by half

```go
type Connector interface {
	OpenPublisher(ctx context.Context) (Publisher, error)
	OpenSubscriber(ctx context.Context, topics []string) (Subscription, error)
}

type Publisher interface {
	Publish(ctx context.Context, topic string, frame []byte) error
	Close(ctx context.Context) error
}

type Subscription interface {
	Serve(ctx context.Context, deliver func(ctx context.Context, frame []byte)) error
	Close(ctx context.Context) error
}
```

- `ProvideConnector(name, constructor)` registers into `ConnectorGroup` (`group:"broadcast:connector"`), beside `SubscriberGroup` (`group:"broadcast:subscriber"`) and `CodecGroup` (`group:"broadcast:codec"`), each an exported constant; the name comes from the call, not the connector, and is checked like an instance name (`ErrInvalidName`). `broadcast.Module` registers `local` itself.
- The Broadcaster's constructor picks the registration whose name equals `Config.Mode`, failing with `ErrUnknownMode` (naming the mode and the registered names) or `ErrDuplicateConnector`. The Receiver uses the same selection.
- The Broadcaster opens the publish half in OnStart and closes it in OnStop. The subscribe half's OnStart and OnStop hooks are appended inside `ProvideRunner`'s constructor, as `httpserver.ProvideRunner` does, not in the Receiver's: the Receiver's constructor only collects subscribers and builds the codec chain, so injecting `*Receiver` (the Broadcaster does, for the local copy; an app does, for a check) opens nothing. The runner's hook opens the subscribe half with every subscribed topic plus the heartbeat's, the runner serves it, and its OnStop closes it, as the constitution's loop rule says. A command without the runner never opens the subscribe half (Saif accepted that its own subscribers don't run then either).
- Connector constructors take Providers and their Config, never built clients, so constructing an unselected connector costs nothing. Opening is where clients are built, files read and ports bound.
- `deliver` never blocks for long: it unframes, checks the origin and enqueues, dropping when the topic's queue is full. A Subscription calls it from its own goroutine, one call at a time or concurrently.

The alternative of one interface with Start/Serve/Stop would open the subscribe side in publish-only commands, binding HTTP ports in a CLI job.

### 4. Config: mode in the core, sections in the app

```go
type Config struct {
	Mode              string        `mapstructure:"mode" validate:"required"`
	QueueSize         int           `mapstructure:"queue_size" validate:"gte=0"`
	HeartbeatInterval time.Duration `mapstructure:"heartbeat_interval" validate:"gte=0"`
	HeartbeatTimeout  time.Duration `mapstructure:"heartbeat_timeout" validate:"gte=0"`
}
```

Zero means the default for the last three (`DefaultQueueSize` 100, `DefaultHeartbeatInterval` 10s, three intervals). A resolved timeout no longer than the resolved interval fails startup with `ErrHeartbeatTimeout`, checked when the Receiver is built rather than in a `Validate` method, which would be promoted into every app section embedding `Config` (docs/http.md says why that bites). The heartbeat check's clock starts when the subscription starts serving. Each connector has its own Config type and takes it from the graph. The app puts the sections under its broadcast section, which embeds the core's Config, and marks each connector section `validate:"-"`, the constitution's pattern for mode-specific fields:

```go
type BroadcastConfig struct {
	broadcast.Config `mapstructure:",squash"`

	Redis redisbroadcast.Config `mapstructure:"redis" validate:"-"`
	HTTP  httpbroadcast.Config  `mapstructure:"http" validate:"-"`
}
```

A connector validates its own section with `configvalidator.Validate` when one of its halves opens, and reports each problem under its name (`redis.channel_prefix`). So a staged section is never checked until `mode` selects it, and a selected one fails startup with every problem at once. Saif decided the shape (mode, sections keyed by connector name, custom connectors' configs embedding the core's), and, in review, this validation placement. It is a deliberate exception to the constitution's mode-dispatching pattern, where the app's section validates only the active one with `ValidateField` at load and fx-wired constructors trust their input: that would make every app write a `Validate` choosing sections by mode, a custom connector's included. The cost is that a selected section's problems surface in OnStart rather than at load, still before the app counts as started.

### 5. The frame

A generated protobuf message, proto package `saifmahmud.pkg.broadcast.v1` so it can't collide with a consumer's own messages in the global registry, in a package of the `broadcast` module, `broadcast/framepb`, holding `topic`, `origin`, `content_type`, `metadata` (map of string to string) and `body`. The core frames on broadcast and unframes in `deliver`; connectors carry bytes. HTTP sends the frame as the body with `Content-Type: application/x-protobuf`, Redis as the message. One wire format versioned by proto field rules survives rolling deploys where old and new replicas read each other; headers would have been a second format with canonicalisation and size limits. `buf lint` runs locally on `broadcast` (breaking checks wait for CI, see Open Questions), generated through `go:generate` as the repo's test fixtures already are, with the generated file committed. Saif chose both the protobuf framing and one frame for both connectors.

`origin` is a random identifier drawn once per process when the Broadcaster is built.

### 6. Delivery: workers, queues, self-delivery

- One worker goroutine per subscribed topic, started by the runner, each reading a queue of `QueueSize`. A full queue drops the newest message, logs at Warn and counts `dropped` for the topic (Saif chose drop over block: blocking stalls every topic, and go-redis drops after a minute anyway).
- A topic's worker calls its subscribers in turn, each decoding the body into its own type through the chain's decoder for the frame's content type. A decode failure or a subscriber error is logged and counted for that subscriber; the rest still run.
- `ProvideSubscriber[T](topic, constructor, opts...)` registers a subscriber; several per topic are allowed. `SkipSelf()` is its option to not run for the process's own broadcasts; the default runs (Saif chose per-subscriber control; the default is the proposed one).
- On `Broadcast`, after the connector accepts the frame, the core enqueues it locally for the topic, marked as its own, when the receiver serves. Heartbeats never get this local copy: only a frame arriving through `deliver` counts as a heartbeat received. Workers skip `SkipSelf` subscribers for marked messages. `deliver` drops any frame whose `origin` is the process's own, except on the heartbeat topic.
- A broadcast whose connector fails returns the error, and the local copy isn't enqueued, so a sender's subscribers never run for a message no other replica could have received.

### 7. Codecs

`group:"broadcast:codec"` with `ProvideCodec`, collected into a `codec.Chain` that always includes `codec.JSON`. Protobuf joins through `ProvideCodec` with `codec/protobuf`'s codecs; the core imports only `codec`. Two checks cover the add-codec review's notes: building fails when a codec's written media type, parsed, isn't `Claimed` by the chain (`ErrUnreadableCodec`); and before decoding a body whose media type is `application/json` or ends in `+json`, the core checks it with `json.Valid`, which rejects a second value, since a frame's body is a whole value and the codec's streaming decoder can't report what it left unread. The same gap exists in httpnegotiation; moving the check into `codec` is a candidate follow-up.

### 8. The heartbeat

On the reserved topic `broadcast.heartbeat` (topics starting `broadcast.` are reserved, `ErrReservedTopic`; every topic is letters, digits, `-`, `_` and `.`, `ErrInvalidTopic`, and so is `channel_prefix`, so `<prefix>:<topic>` can never collide), every process whose receiver serves broadcasts an empty-bodied frame each interval. The Receiver records the time of the last heartbeat it received, its own echo or a peer's, and `Receiver.HeartbeatCheck()` returns a check that fails when it's older than the timeout; with `local` it passes while the receiver serves. Missed intervals are logged at Warn once per outage and counted. The check isn't added to readiness: one Redis outage would take every replica out of rotation at once, turning a best-effort side channel into a service outage. An app that prefers that wires it with `httphealth.ProvideCheck` (Saif chose opt-in). `Receiver.Check()` separately fails until the runner serves the subscription. Both return `func(context.Context) error`, so the core doesn't import httphealth.

### 9. The local connector

Registered by `broadcast.Module` as `local`. Its publish half accepts and discards; its subscribe half serves until its context ends. Self-delivery is the core's, so a single replica still runs its own subscribers. `mode` has no default: a production config that forgets it fails startup instead of broadcasting to nobody.

### 10. The redis connector

- `redisbroadcast.Config` holds `ChannelPrefix` (`channel_prefix`, required) and `Client` (`client`, a `redisclient.Config`). Each half builds its own client from it when it opens, so the halves open and close independently, and both always reach the same Redis. Saif chose one client section over separate publish and subscribe sections, which would let an operator point the halves at different servers and silently deliver nothing; go-redis already gives a subscription its own connection.
- The constructor takes `redisclient.Provider`. Opening builds the client with `redisclient.WithName("broadcast-publish")` / `("broadcast-subscribe")` and closes it on Close.
- Channels are `<prefix>:<topic>`. The subscribe half `SUBSCRIBE`s exactly its topics and waits for Redis's confirmation before returning from `OpenSubscriber`; `Serve` reads the PubSub channel, delivering each payload.
- Plain `PUBLISH` and `SUBSCRIBE` on every topology; a cluster relays published messages to every node.
- The rest are proposed defaults Saif didn't argue over.

### 11. The http connector

- `httpbroadcast.Config.Publish` holds `Service`, `Port`, `PreSharedKeys` (a list of `configvalue.String`), `RetryAttempts` (zero means 3), `RetryMaxDelay` (zero means 1s) and the httpclient Config squashed. `Subscribe` holds the httpserver Config squashed, `PreSharedKeys`, and `BodyLimit` (zero means 1 MiB).
- Sending: a `net.Resolver` lookup of `Service` per broadcast (no cache: broadcasts are rare, cluster DNS caches, and a cache would post to pods that have gone), then a concurrent POST of the frame to `scheme://address:port/`, `https` when the client's TLS is enabled. Each POST retries, with `cenkalti/backoff/v5` (maintained, already in the repo's dependency graph through telemetry's exporters, and capped jittered backoff isn't worth hand-rolling beside it), only when the dial failed or the peer answered 503; a timeout after the request is written isn't retried, since the peer may have queued it, which would break at-most-once (resty's policy retries exactly that, so httprestclient was rejected). The sender recognises its own address by comparing the resolved addresses with its interfaces' addresses (`net.InterfaceAddrs`), still posts to itself so its heartbeat's echo comes back, but doesn't count its own 202: the broadcast succeeds when another peer answered 202 or there is no other peer, and otherwise fails with every other peer's failure joined (`ErrNoPeers` when the name resolves to nothing). Each peer that didn't accept is logged at Warn and counted.
- Wiring: the connector takes `httpserver.Provider` and `httpclient.Provider`, so the app lists `httpserver.Module` and `httpclient.Module` beside `httpbroadcast.Module`, as httprestclient asks for httpclient's. `publish.port` and `subscribe.port` must agree, which the README calls out; they're separate keys because they configure different halves. The receiving server is built by hand through the Provider, so it isn't in httpserver's running group: httphealth's readiness and drain tracking don't follow it, and the Receiver's own check stands in for readiness.
- Receiving: an `http.Handler` on a server built through `httpserver.Provider` with `WithName("broadcast")`, bound in `OpenSubscriber` and served in `Serve`. It answers 503 before `Serve` hands it `deliver`, then checks authentication (401), `Content-Type` (415), the body limit through `http.MaxBytesReader` (413), and the frame (400), and answers 202 once `deliver` has queued it. httprouter was rejected: negotiation, problem bodies and validation serve API clients, not replicas.
- Authentication: a request passes with a verified client certificate (`r.TLS.VerifiedChains` non-empty under `require_and_verify`) or a bearer key matching any of `Subscribe.PreSharedKeys`, compared in constant time. `OpenSubscriber` fails with `ErrNoAuthentication` when the server's TLS isn't `require_and_verify` and there are no keys. The sender sends `Publish.PreSharedKeys[0]` when set. Rotation: add the new key to every receiver's list, then make it every sender's first, then drop the old one. Keys work over plain HTTP (Saif's call in review, for clusters whose mesh or network policy already encrypts and restricts pod traffic); the README warns that without TLS a key travels in the clear, and anyone who can read pod traffic can take it and inject frames.
- TLS on the publish half requires `tls.server_name`, reported as `http.publish.tls.server_name`, since peers are dialled by address and tlsconfig would otherwise fail every handshake with `ErrNoServerName`.
- The README requires `publishNotReadyAddresses: true` on the service: a starting pod isn't in a headless service's answer until it's ready, so its own heartbeat could never come back, and peers would skip it until then.

### 12. Telemetry

Optional `trace.TracerProvider`, `metric.MeterProvider` and `propagation.TextMapPropagator` in the Broadcaster's and Receiver's Params. A producer span `publish <topic>` per broadcast, its context injected into the frame's metadata; a consumer span `process <topic>` per subscriber call, parented on the extracted context. Metrics use semconv v1.43.0's messaging instruments where they exist: `messaging.client.sent.messages`, `messaging.client.consumed.messages` and `messaging.process.duration` (with `error.type` on failed sends and subscriber calls), attributed with the messaging system (`broadcast.<connector>`) and destination (the topic). Two have no semconv instrument and are named by the module: `broadcast.dropped.messages` (full queue, undecodable frame) and `broadcast.heartbeat.missed`. Without providers, nothing is recorded and no global is read. httpserver's and httpclient's own spans nest inside, as their instrumentation already propagates through headers.

### 13. The test double

`broadcasttest.Spy` implements `broadcast.Sender` (below), recording calls and failing with a set error. `broadcasttest.NewHub()` returns a hub whose `Connector()` registers as a connector (`ProvideConnector("memory", hub.Connector)`), so several apps on one hub act as replicas through the real core. The hub delivers every frame to every app on it, its sender included, so consumers' tests exercise the echo drop.

So that a consumer can take either, `broadcast` exports a small interface, `Sender` (`Broadcast(ctx, topic, v) error`), which `*Broadcaster` and the spy satisfy.

## Risks / Trade-offs

- [A Redis or network outage loses every message sent meanwhile] → the contract says so; the heartbeat makes it visible in metrics and logs, and an app can gate readiness on it.
- [A slow subscriber drops its topic's messages] → per-topic queues keep other topics flowing, and drops are counted per topic for alerting.
- [An app forgets `validate:"-"` on a connector section] → a staged, invalid section fails startup loudly; the README's example carries the tag.
- [DNS lookups per broadcast] → broadcasts are rare and cluster DNS caches; a cache would cost correctness for a saving nobody needs.
- [The first production protobuf in the repo] → buf lint on `broadcast` from the start, breaking checks once CI runs buf, the generated file committed and regenerated by `go generate`.
- [A peer that accepted but crashed before handling] → lost, as at-most-once allows.

## Migration Plan

1. Pull request 1: `broadcast` 0.1.0 with the local connector, registered in `go.work`, with its README row. Merging publishes it.
2. Pull request 2, once `broadcast/v0.1.0` is tagged: `redis/redisbroadcast`, `http/httpbroadcast` and `testing/broadcasttest` at 0.1.0, the docs, and the archive.

broadcast's own tests use a fake connector inside its test files, since they can't import `broadcasttest` (each module would require the other).

## Docs rollup at archive

A `docs/broadcast.md`: why the contract is at-most-once and ordered per topic, why connectors carry opaque frames, why the heartbeat stays out of readiness, why httpbroadcast retries only what certainly wasn't delivered, and that ordering is per topic per replica only: concurrent broadcasts from different senders may reach different replicas in different orders.

## Open Questions

- CI runs golangci-lint but no buf. The frame's `buf lint` runs locally in task 2.8; wiring `buf lint` and `buf breaking` into `.github/workflows/ci.yaml` is a workflow change for Saif to decide on separately, since it adds a linter the repo's CI doesn't run today.
