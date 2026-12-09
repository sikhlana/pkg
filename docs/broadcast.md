# Broadcast

[broadcast/README.md](../broadcast/README.md) says how to broadcast, subscribe and write a connector; [redis/redisbroadcast/README.md](../redis/redisbroadcast/README.md) and [http/httpbroadcast/README.md](../http/httpbroadcast/README.md) say how to configure the two connectors, and [testing/broadcasttest/README.md](../testing/broadcasttest/README.md) how to test code that broadcasts. This page says why the module makes the promises it does, and why the connectors are shaped around them. The full discussion is in the [add-broadcast](../openspec/changes/archive/2026-12-07-add-broadcast/design.md) change.

## At most once, ordered per topic

broadcast is for keeping in-process state in step across a service's replicas: evicting a cache entry, reloading a key set. Those messages are cheap to lose and harmful to repeat or reorder. A lost eviction leaves an entry until its TTL; a replayed one, or an eviction arriving before the write it follows, can leave a replica worse off than the loss would have. So the contract is at most once, and best-effort: nothing is retried once it may have arrived, nothing is replayed to a replica that wasn't connected, and a full queue drops the newest message rather than blocking.

Blocking was the alternative to dropping. It would keep a slow subscriber's messages, at the cost of stalling every topic behind it, and the Redis connector would drop them anyway: go-redis gives up on a subscription channel that stays full for a minute. Dropping, counted per topic, makes a stuck subscriber visible on a dashboard instead of in every other topic's latency.

Ordering is per topic, within one replica: each topic has one worker, calling its subscribers one message at a time in the order the replica received them, so a slow topic never holds up another. That's the whole ordering promise. Two senders broadcasting at once may reach different replicas in different orders, and nothing in the module reconciles them; state that needs a total order belongs in a store, with broadcast only telling replicas to reread it.

Anything needing more, durable delivery, acknowledgement, replay to a replica that was down, is a message bus's job, not this module's.

## The sender's own subscribers run once, whatever the connector

The Redis connector delivers a sender's message back to it; the HTTP connector does whenever the sender's own address is in the service's DNS answer; a third party's may or may not. If whether a sender's subscribers ran depended on that, an app's behaviour would change with its mode. So the core decides: after the connector accepts a broadcast, it hands the sender's subscribers a local copy, and it drops every frame carrying its own origin that comes back through the connector. A subscriber whose process already acted before broadcasting opts out with SkipSelf.

## Connectors carry opaque frames

Every message travels as one protobuf frame, holding the topic, the sender's origin, the content type, metadata such as trace context, and the body, and the core frames and unframes it. A connector only moves bytes beside a topic. That keeps the delivery contract in one place: ordering, queues, codecs, the echo drop and telemetry are the same whatever carries the bytes, a third party's connector included, and a connector is a few dozen lines.

One protobuf frame for every connector, rather than HTTP headers for one and a Redis-specific envelope for another, also gives one wire format that proto's field rules version: during a rolling deploy, old and new replicas read each other's frames. Headers would have been a second format, with canonicalisation and size limits of their own.

The frame's `.proto` lives at a package-shaped path, `saifmahmud/pkg/broadcast/v1/frame.proto`, not at the buf module's root. protobuf-go registers every generated file in one global registry by that path and panics at start-up when two files share one, so a bare `frame.proto` crashed any binary that also linked another library's `frame.proto`. A path built from the proto package is unique the way the package name is; a file name prefix would be unique only by convention. queue's frame follows the same rule ([fix-broadcast-frame-path](../openspec/changes/archive/2026-12-09-fix-broadcast-frame-path/design.md)).

A connector opens in two halves, its publish half with the Broadcaster and its subscribe half only with the receiver's runner. One Start-and-Stop connector would open the subscribe side in every command that broadcasts, binding HTTP ports in a CLI job. And because connectors are registered by name and built from Providers and config, an unselected connector costs nothing: nothing dials, binds or reads a file until mode selects it, and its config section is validated only then, so an operator can stage the next connector's settings before switching.

A connector's tests live in its own module and check it against the doc comments on broadcast's Connector, Publisher and Subscription, which are the checklist. There's no shared conformance suite in broadcast or broadcasttest: one would tie every connector's tests to an exported harness, make each new check a breaking change for third-party connectors, and have the core's test kit know this repo's connectors. A new connector is audited against the comments instead ([add-connector-integration-tests](../openspec/changes/archive/2026-12-09-add-connector-integration-tests/design.md)).

## redisbroadcast: plain pub/sub, a publish bounded by its context

Plain PUBLISH and SUBSCRIBE cross a Redis cluster: a message published on any node reaches subscribers on every node. In cluster mode go-redis sends a PUBLISH to any node but a SUBSCRIBE to the node owning the first channel's hash slot, so replicas of one service, subscribing to the same channels, all subscribe through the same node.

go-redis bounds a command by its context's deadline only, so a broadcast on a cancelled context with no deadline would wait as long as a silent Redis does, on a partition with no reset, for example. Publish therefore waits on the context itself and runs the command on its own goroutine, except when the context can never end. An abandoned command ends when Redis answers or the publisher closes, holding a pooled connection meanwhile, and may still publish the frame: the other replicas then get a broadcast the sender reported as failed and didn't deliver to its own subscribers, which a publish whose deadline passes after Redis received it could already do. A default socket timeout in redisclient would have changed timeouts for every Redis client, so the bound stays in the connector ([add-connector-integration-tests](../openspec/changes/archive/2026-12-09-add-connector-integration-tests/design.md)).

## The heartbeat stays out of readiness

Every receiving replica broadcasts a heartbeat each interval, and its check fails when none arrived, its own echo or a peer's, within the timeout. It tells whether the connector carries messages at all, which nothing else does: a broadcast's nil error only says the connector accepted the frame.

The check isn't added to readiness by default. A Redis outage, or a network partition, stops heartbeats on every replica at once, so gating readiness on them would take the whole service out of rotation over a best-effort side channel. Missed heartbeats are logged once per outage and counted, for alerting; an app whose replicas genuinely can't serve without broadcasts adds the check to readiness itself.

## httpbroadcast retries only what certainly wasn't delivered

An HTTP post that timed out may have been received and queued: the peer answers 202 once a frame is queued, before any subscriber runs, and a response can be lost after that. Retrying it could deliver the frame twice, breaking at-most-once. So the HTTP connector retries a peer only when the connection never opened, or the peer answered 503 because it wasn't serving: still starting, its server already answering, or draining; anything else, a timeout after the request went out included, is final for that broadcast. A general-purpose REST client retries exactly the timeout case, which is why the connector sends through httpclient rather than httprestclient.

The same reasoning sets what counts as success. The sender posts to its own address, so its heartbeat's echo comes back, but its own answer doesn't count: a broadcast succeeds when another peer accepted it, or there's no other peer, and otherwise fails naming each peer that didn't.

Peers come from DNS on every broadcast, uncached. Broadcasts are rare and cluster DNS already caches; a cache in the connector would keep posting to pods that have gone, and the saving isn't worth that.
