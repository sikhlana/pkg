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
- Receiving: an `http.Handler` on a server built through `httpserver.Provider` with `WithName("broadcast")`, bound in `OpenSubscriber` and served in `Serve`. It answers 503 whenever `deliver` isn't set, from the moment `OpenSubscriber` binds it (the server serves from then, so a starting peer refuses quickly rather than holding connections in its backlog; PR 2 review fix), then checks authentication (401), `Content-Type` (415), the body limit through `http.MaxBytesReader` (413), and the frame (400), and answers 202 once `deliver` has queued it. httprouter was rejected: negotiation, problem bodies and validation serve API clients, not replicas.
- Authentication (peer name added in PR 2 review, Saif's call): a client certificate also has to name `subscribe.peer_name` among its DNS SANs, usually the shared name in `publish.tls.server_name`, so a cluster-wide issuer doesn't let other workloads in; relying on certificates alone with no peer name fails `OpenSubscriber`. A request passes with a verified client certificate (`r.TLS.VerifiedChains` non-empty under `require_and_verify`) or a bearer key matching any of `Subscribe.PreSharedKeys`, compared in constant time. `OpenSubscriber` fails with `ErrNoAuthentication` when the server's TLS isn't `require_and_verify` and there are no keys. The sender sends `Publish.PreSharedKeys[0]` when set. Rotation: add the new key to every receiver's list, then make it every sender's first, then drop the old one. Keys work over plain HTTP (Saif's call in review, for clusters whose mesh or network policy already encrypts and restricts pod traffic); the README warns that without TLS a key travels in the clear, and anyone who can read pod traffic can take it and inject frames.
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

## Review-fix record

### Decided during implementation

Accepted by the reviewing session in round 1:

- Five sentinels beyond those Decision 1-12 name, since the constitution wants an exported `Err*` for every failure: `ErrNotStarted` (a broadcast while the publish half isn't open), `ErrNotServing` (both checks while the receiver doesn't serve), `ErrNoHeartbeat`, and the subscriber decode failures `ErrNoDecoder` and `ErrInvalidJSON`.
- Exports so the constructors work without fx: `NewBroadcaster`, `NewReceiver`, `BroadcasterParams`, `ReceiverParams`, `Subscriber`, `NewSubscriber`, `SubscriberOption` and `DefaultHeartbeatTimeoutIntervals`. The local connector stayed unexported until round 3 exported it as `Local`.
- `frame.proto` stays at `broadcast/framepb/frame.proto`, as task 1.3 names, with buf's `PACKAGE_DIRECTORY_MATCH` ignored by a comment on its `package` line giving the reason.
- `broadcast.dropped.messages` carries `broadcast.drop.reason` (`queue_full` or `undecodable_frame`).
- Heartbeats record no spans and no sent counts, and none is sent under `local`, where the heartbeat check passes while the receiver serves.
- Test-only dependencies: `config/configvalidator`, OpenTelemetry's SDK, and `codec/protobuf`.
- A subscriber that ignores its context holds up the runner's stop, as any kernelrun runner ignoring its context does.
- The origin is drawn by `NewBroadcaster` and handed to the Receiver it's given, before the app starts.
- Only `ProvideConnector` takes `anns ...fx.Annotation` (decided in round 2). `ProvideSubscriber`'s variadic is already `...SubscriberOption`, so it can't take them too, and it registers into broadcast's own group the way `httphealth.ProvideCheck` takes options; `ProvideCodec` matches `httpnegotiation.ProvideCodec`.

### Round 1

1. A panicking subscriber crashed the process from its topic's worker goroutine, which kernelrun doesn't recover, and every replica gets the same message, so every replica would crash at once. `Receiver.call` now recovers a panic in decoding or the handler as that subscriber's failure, `ErrSubscriberPanic` carrying the panic value, logged and counted like a returned error; the topic's other subscribers still run.
2. `Broadcaster.publish` read the publisher under the read lock and released it before `Publish`, so a stop could close the publisher under a publish in flight. It now holds the read lock across `Publish`: closing waits for publishes in flight, and later broadcasts fail with `ErrNotStarted`. A `-race` test overlapping broadcasts and the stop fails on the old code.
3. Two ticked scenarios lacked tests. The `ErrNoDecoder` scenario now has one: a frame no codec decodes for one subscriber's type fails that subscriber, logged and counted, while a subscriber a codec decodes for still runs. "Not in readiness by default" can only be approximated in broadcast's own tests: the constitution keeps a module from importing a sibling just to integrate with it, so broadcast never imports httphealth and has no way to add a check to readiness; an app adds one only by wiring `Receiver.HeartbeatCheck` itself. The tests, named `TestNotInReadinessByDefault...`, assert that whole guarantee: no httphealth module is linked into broadcast, and a failing heartbeat fails only `HeartbeatCheck`, leaving `Receiver.Check` passing and the app broadcasting.
4. The README's Standalone section built a Receiver for local copies, but a hand-built Receiver never serves, since only `ProvideRunner` runs it. A standalone process now builds a Broadcaster alone.
5. `ProvideConnector` registers a caller's constructor into broadcast's machinery, so per the constitution it takes `anns ...fx.Annotation` after the constructor, applied after its own `fx.As` and result tag; one that repeats them fails startup with fx's error.

### Round 2

1. Heartbeat ages were measured by rebuilding a stored `UnixNano` with `time.Unix`, which has no monotonic reading, so a wall-clock step forward failed a healthy check and a step back hid an outage. The Receiver now keeps a monotonic clock, elapsed time since it was built from a `time.Now` base, and stores each heartbeat's reading of it; ages are differences of readings, so the wall clock never enters. The clock and the heartbeat ticker are unexported fields tests replace through `export_test.go`.
2. A topic's worker could keep taking queued messages after its context ended, since `select` picks at random among ready cases, so subscribers ran on a cancelled context and stopping waited on them. The worker now drops a message taken once its context has ended. A test that stops a receiver with a full queue failed in 17 of 30 runs on the old loop.
3. Every broadcast failure reported `error.type` `*errors.errorString`, `semconv.ErrorType`'s reading of a sentinel. Broadcast's own failures now report a short stable name, `not_started`, `no_decoder`, `invalid_json` or `subscriber_panic`, and anything else, a connector's or handler's own error, keeps `semconv.ErrorType`'s reading.
4. Every queue-full drop, undecodable frame and subscriber failure logged at Warn, so a stuck subscriber on a busy topic flooded the log. Each now logs only the first of its episode: a topic's drops until it next queues a message, undecodable frames until a frame decodes, and each subscriber's failures until it next succeeds. The counters carry the volume, as the heartbeat's once-per-outage log already did.
5. A hand-built Receiver could never serve, since only `ProvideRunner`'s hooks reached its unexported open, serve and close, so Decision 2's second bus built by hand couldn't receive. They're now `Receiver.Start`, `Receiver.Serve` and `Receiver.Stop`, which `ProvideRunner` calls; `NewBroadcaster` binds the Receiver's heartbeat to itself along with the origin, and `Serve` before `Start` fails with `ErrNotServing`. The README's Standalone section shows a hand-built Receiver receiving, and a test does it.
6. The heartbeat tests ran on 10ms ticks and a 50ms timeout under `-race`, asserted exactly one warning per outage, and indexed the published frames unchecked. They now drive the heartbeat through the injected clock and ticker, assert at least one warning per outage, and require a published frame before reading one.
7. Round 1's build-list test, asserting no httphealth module is linked into broadcast, checked the build rather than behaviour, and is deleted. The behavioural test, a failing heartbeat failing only `HeartbeatCheck`, and round 1's explanation (finding 3) are the guarantee.

### Round 3

Nits, with no further review round.

1. A failing subscriber was logged by its index in the subscriber group, which dig orders differently per start and per replica. It's now named by the type it decodes into, captured in `NewSubscriber`, beside the topic.
2. A recovered panic kept only its value. It now becomes an unexported `panicError`, as kernelrun's is, holding the value and `debug.Stack()` and unwrapping to `ErrSubscriberPanic`; the Warn record carries the stack.
3. A Config built by hand skips configloader's validation, and a negative queue size or heartbeat interval panics when the receiver serves. The README's Standalone section now says to pass it through `configvalidator.Validate` first; the constructors still trust their input, per the constitution.
4. `Serve` said queued messages were dropped when it stopped, but left them in the topic channels, so a later `Serve` on the same Receiver handed them out. It now drains each queue once the workers have stopped; a test serving again after stopping with messages queued failed every run without the drain.
5. A broadcast's local copy skipped because the receiver wasn't serving went uncounted. It's now counted on `broadcast.dropped.messages` with reason `not_serving`, for a topic the process subscribes to.
6. An encode failure returned before the producer span and the sent count. Encoding now runs inside the span, and its failure, a new `ErrEncodeFailed` carrying the value's type and the codec's error, counts as a failed send with `error.type` `encode_failed`.
7. Stopping the Broadcaster waits for publishes in flight whatever its context says. `Publisher.Publish`'s godoc now requires it to return when its context ends, and the Broadcaster's close says it waits; the locking is unchanged.
8. The Standalone receive example deferred `Stop` while `Serve` ran on, discarded `Serve`'s error and never stopped the lifecycle. It now cancels `Serve`, waits for its result, then stops the subscribe half and the lifecycle, joining their errors.
9. The constitution keeps mode-dispatched implementations exported and directly constructible, so the local connector is now `broadcast.Local`, which `Module` registers, with README rows, and the Standalone examples use it.

### Pull request 2

Decided while implementing sections 3 to 5, beyond what Decisions 10, 11 and 13 name, and accepted in review:

- redisbroadcast reports an invalid `channel_prefix` with an exported `ErrInvalidChannelPrefix`, under `redis.channel_prefix`: configvalidator has no tag for the character set, a field problem needs an error to carry, and the constitution makes every failure an exported sentinel; a prefix problem also reads better than reusing broadcast's topic error. Task 3.2 now names it as the module's one sentinel. Emptiness is checked in `Config.Validate` too, as redisclient checks `addrs`, rather than by a required tag, which would skip the client section's own Validate problems in the same report.
- Each connector validates its section wrapped under its key (`struct{ Redis Config \`mapstructure:"redis"\` }`), so problems read `redis.channel_prefix` and `http.publish.tls.server_name` as the spec says.
- Both connectors export `Connector`, `New` and `Params`, so a connector is directly constructible, as the constitution keeps mode-dispatched implementations. httpbroadcast's injectable resolver is an exported `Resolver` interface with `AsResolver` and `WithResolver`, the constitution's developer-wiring pair.
- httpbroadcast adds `ErrPeerRefused`, carrying the status, for a peer that answered other than 202 or kept answering 503: every failure is an exported sentinel.
- httpbroadcast counts peers that didn't accept on `broadcast.http.peer.failures`, with `error.type`, through an optional `metric.MeterProvider`, so the module requires OpenTelemetry's metric API, which Decision 11's dependency list doesn't name; the spec requires those peers to be counted.
- tlsconfig verifies client certificates itself and leaves `ConnectionState.VerifiedChains` empty, so a request passes by certificate when the server's policy requires and verifies them and the handshake completed with a peer certificate, which tlsconfig has then verified.
- httpbroadcast's server answers 503 from the moment its receiver stops, through the drain, and in the brief window before `Serve` hands it `deliver`. Before `Serve` starts, connections wait in the listener's backlog rather than being answered 503, since httpserver serves nothing until `Serve`; a starting peer is still covered by the 503 retry once it serves, and by the client's timeout before then. Superseded by pull request 2's review, round 1, finding 1: the server now serves from `OpenSubscriber`. The server also answers 405 to a method other than POST.
- The redis tests run Redis through testcontainers, as redisclient's do, so testcontainers is a test dependency. Cluster delivery across nodes, a spec scenario, isn't tested: it needs a multi-node cluster, and the connector uses plain PUBLISH and SUBSCRIBE, which Redis relays across a cluster.
- broadcasttest's `Spy` records `Call` values (`Topic`, `Value`), read with `Calls` and failed with `SetError`.

### Pull request 2, round 1

1. A peer that had bound but not yet served held connections in its listen backlog, so a post to it lasted the whole client timeout, and every other replica's broadcasts and heartbeats waited on it while it started. The server now starts serving in `OpenSubscriber`, on a context of its own, answering 503 until `Serve` hands it `deliver`; `Serve` blocks until its context ends, the server answering 503 again from then, and `Close` stops it, draining. A test posts to a bound, unserved peer and gets 503 in well under a second, and a broadcast to it and a healthy peer returns within the retry budget, not the client's 30s timeout.
2. Under mTLS any certificate chaining to client_ca was accepted, so another workload holding a certificate from a cluster-wide issuer could inject frames. `subscribe.peer_name` is the DNS name a client certificate must carry among its SANs; with it empty, no certificate authenticates, and relying on certificates alone fails `OpenSubscriber` with `ErrNoPeerName`. Tests cover a matching certificate (202), another workload's and a nameless one (401), and certificates alone without a peer name (startup fails).
3. `LookupHost` answers with A and AAAA records, so a dual-stack pod got each frame twice. The sender posts to the IPv4 addresses when the answer has any, and to the IPv6 ones otherwise; tests cover a pod answering both families (posted once, over IPv4) and IPv6-only peers (each posted).
4. `error.type` on `broadcast.http.peer.failures` held Go type names that changed with `retry_attempts`. A peer's answer is now an unexported `statusError` keeping its code and matching `ErrPeerRefused`, and failures report `refused`, `unavailable`, `dial_failed` or `timeout`, falling back to `semconv.ErrorType`; a test gets the same three distinct values with one attempt and with three.
5. `subscribe.port` left at 0 listened on a random port nobody dials. `Config.Validate` now requires it, under `http.subscribe.port`, and fails one differing from `publish.port` with a new `ErrPortMismatch`. With `Config` a Validator, it validates both halves through `ValidateField`. Tests that bind a server now pick a free port for both keys.
6. Every failed peer logged a Warn per broadcast, heartbeats included. The publisher now logs only a peer's first failure of an episode, which its next 202 ends, and counts every failure; a test shows a burst logs once, and a 202 starts a new episode.
7. A listener failure read "serving subscription: serving: serving: ...". The subscription now returns httpserver's error as it is, from `Serve` and `Close`, so only the core's "serving subscription" and httpserver's own "serving" remain.
8. The README, `docs/broadcast.md` and the publisher's godoc now say 503 means not serving: still starting, with the server already answering, or draining.

Also: the tests' servers kept a 1s shutdown timeout, which flaked once in 90 runs when a heartbeat cancelled as an app stopped left a connection accepted but never sent a request; net/http counts that as active until it's 5s old. The tests now keep httpserver's 10s default, as production does.

### Pull request 2, round 2

Nits, with no further review round.

1. The handler loaded `deliver` before authenticating and reading the body, and called that value even if `Serve` had returned meanwhile, so a frame could be queued after the receiver stopped and reach a later `Serve`. It now loads `deliver` again once the body is read and decoded, answering 503 when it's gone; a test stopping the receiver while half a frame is in failed every run on the old handler.
2. Posts cancelled because the broadcast's own context ended, as heartbeats are at shutdown, were logged and counted as peer failures. `Publish` now returns the context's error before judging any peer, so they're neither logged, counted nor start a failure run.
3. The failing-peer map was never pruned, so a gone pod's address stayed marked and a pod reusing it had its first failure go unlogged. Each resolution now drops the peers missing from the answer; a test resolves a refusing address away and back and gets a second log record.
4. A failed validate tag stopped configvalidator calling `Config.Validate`, hiding the rest of the report. httpbroadcast's own checks (service, port, retry settings, body_limit, server_name, subscribe.port) are no longer tags but a `problems` function `Config.Validate` uses, and `PublishConfig.Validate` is folded into it. The connector's `validate` also adds any of them a library's own tag kept the walk from reaching, once each. redisbroadcast had the same gap, a negative redisclient timeout hiding the prefix's problem, and adds the prefix's problem the same way. Tests show one report listing every problem, and the redis one fails on the old `validate`.
5. The tests picked a free port, closed it and bound it later, which the constitution forbids and which can race. Configs now keep matching fixed ports, which validation requires, and the tests' server Providers bind every server on 127.0.0.1:0, reached through the test network, which routes by host.
6. `peer_name` was compared case-sensitively against a certificate's DNS names. It's now compared without case; a test passes a SAN differing only in case.
7. A listener failure was returned by both `Serve` and `Close`, and so logged twice. `Close` now returns nil for an error `Serve` already returned; a test covers both orders.

## Open Questions

- CI runs golangci-lint but no buf. The frame's `buf lint` runs locally in task 2.8; wiring `buf lint` and `buf breaking` into `.github/workflows/ci.yaml` is a workflow change for Saif to decide on separately, since it adds a linter the repo's CI doesn't run today.

## Outcome

Shipped in two pull requests, as the Migration Plan said: sikhlana/pkg#96 (`broadcast` 0.1.0, released 2026-12-07) and the pull request that archives this change (`redis/redisbroadcast`, `http/httpbroadcast` and `testing/broadcasttest` at 0.1.0, `broadcast` 0.1.1).

Deviations from the reviewed proposal, each recorded above with its reason: the additions decided during implementation (sentinels, fx-free exports, `broadcast.Local` exported, `Receiver.Start`/`Serve`/`Stop`), `subscribe.peer_name` for mutual TLS (Saif's call in review), posting to one address family per DNS answer, and the httpbroadcast server answering 503 from the moment it binds.

Open follow-ups:

- CI doesn't run buf (Open Questions).
- Untested against real infrastructure: Redis cluster delivery across nodes, a Kubernetes headless service with `publishNotReadyAddresses`, and sending over TLS with certificates carrying the shared name.
- An `Ordered`-wrapped codec's `ErrUnreadableCodec` names the wrapper; fixing it needs an unwrap exported from `codec`.
- The `json.Valid` trailing-data check could move into `codec`, where httpnegotiation has the same gap.
