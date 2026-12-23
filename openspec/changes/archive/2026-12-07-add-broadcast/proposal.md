# Proposal

## Why

A service's replicas need to tell each other things that change in-process state, such as a cache entry to evict or a key set to reload, and nothing in the repo carries a message to every replica of one service. The earlier library's `broadcast` did, but its sender received its own messages only by accident of the transport, its Redis receiver lost ordering and had no namespace, and its transport was an operator switch over clients wired just in case. This brings the idea over on the repo's own HTTP, Redis, codec and telemetry modules.

## What Changes

- New module `broadcast`, the core:
  - a Broadcaster that encodes a value through a chain of codecs and sends it on a topic to every replica, and a Receiver, opted in to running by `ProvideRunner`, that hands each message to every subscriber of its topic;
  - a contract of best-effort, at-most-once delivery, ordered per topic: one worker per topic per process, a bounded queue that drops the newest message when full, and a handler's failure logged and counted, never returned to the sender;
  - several subscribers per topic in one process, each choosing whether it also runs for messages its own process sent; the core always drops its own message when a transport echoes it back;
  - connectors registered under unique names, the operator's `mode` choosing one, each connector reading its own config section with publish and subscribe settings; a connector's publish half opens with the Broadcaster and its subscribe half only with the Receiver;
  - one protobuf frame (topic, origin, content type, metadata, body), framed and unframed by the core, so every connector, a third party's included, carries opaque bytes;
  - a built-in `local` connector for a single replica;
  - a heartbeat on a reserved topic, whose freshness check an app can add to its readiness probe;
  - its own codec group, with JSON always present and protobuf opt-in;
  - spans and metrics following OpenTelemetry's messaging conventions, by injection.
- New module `redis/redisbroadcast`: a connector over Redis pub/sub, on channels named by a required prefix and the topic.
- New module `http/httpbroadcast`: a connector over HTTP between replicas, finding peers through a headless service's DNS name, sending through httpclient to a server of its own on httpserver, authenticated by mutual TLS or a pre-shared key list, and refusing to receive with neither.
- New module `testing/broadcasttest`: a spy Broadcaster, and an in-memory connector that links several apps in one test as replicas.

## Capabilities

### New Capabilities

- `broadcast`: delivering messages on topics to every replica of a service, best-effort and ordered per topic, through a connector the operator selects.
- `redisbroadcast`: carrying broadcast frames over Redis pub/sub.
- `httpbroadcast`: carrying broadcast frames over HTTP between a service's replicas, with peer discovery and authentication.
- `broadcasttest`: recording broadcasts and linking several apps in one test as replicas, which consumers' tests depend on.

### Modified Capabilities

None.

## Impact

- `broadcast`, new at 0.1.0: a singleton Broadcaster and Receiver from its Module, a `ProvideRunner` for receiving, a Config (`mode`, `queue_size`, `heartbeat_interval`, `heartbeat_timeout`), and helpers to register connectors, subscribers and codecs. Requires `codec`, `kernelrun`, `google.golang.org/protobuf`, fx and OpenTelemetry's API.
- `redis/redisbroadcast`, new at 0.1.0: a Module registering the `redis` connector; no Provider or runner of its own; its Config is the app's `redis` section under broadcast's. Requires `broadcast`, `redis/redisclient`, `config/configvalidator` and `github.com/redis/go-redis/v9`.
- `http/httpbroadcast`, new at 0.1.0: a Module registering the `http` connector; no Provider or runner of its own; its Config is the app's `http` section under broadcast's. Requires `broadcast`, `http/httpserver`, `http/httpclient`, `config/configvalue`, `config/configvalidator`, `tls/tlsconfig` and `github.com/cenkalti/backoff/v5`.
- `testing/broadcasttest`, new at 0.1.0: test doubles only, no Module, Config or runner. Requires `broadcast`.
- No existing module changes. All four are registered in `go.work` and get root README rows.
- Two pull requests: `broadcast` first, since the other three require it published; then the connectors, the test double and the archive.
