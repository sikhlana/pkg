# Design

## Context

- redisclient tests a one-node cluster (`TestRedisClusterBehindOneEndpoint`), announcing `127.0.0.1` and the mapped port so redirects reach the test process. That doesn't scale to several nodes: nodes gossip and redirect to announced addresses, and a node announcing `127.0.0.1` is unreachable from the others inside Docker. A restarted testcontainers container gets a new host port.
- go-redis v9.24.1 sends PUBLISH (keyless) to any node, but `ClusterClient` sends SUBSCRIBE to the node owning the first channel's hash slot, so replicas subscribing to the same channels in cluster mode subscribe through the same node. redisbroadcast's reconnect is already covered by `TestReconnectsWithoutReplaying`.
- httpbroadcast's tests cover mutual TLS on the subscribe half with generated certificates (`newAuthority`, `mtls`, `issue`, which always adds `127.0.0.1` to a certificate). The test network's `clients()` Provider returns a bare transport and discards the client config's TLS, so no test sends a broadcast through the real TLS client path.
- amqpqueue's tests run one `rabbitmq:4.3-management-alpine` through `startBroker`, which is hardwired to `tcrabbitmq.Run` with admin credentials and replaces a container whose port never maps. testcontainers' rabbitmq module sets `RABBITMQ_CONFIG_FILE` to its own config file holding the default user. amqpclient tries its addresses in order.
- The connector contracts are the doc comments on `broadcast.Connector`, `Publisher`, `Subscription` (`broadcast/connector.go`) and `queue.Connector`, `SendCloser`, `Receiver`, `Delivery`, `Lease` (`queue/connector.go`). The real connectors are built with `New(Params)` and their tests already drive the halves directly (`openHalves` in amqpqueue, `opened` in httpbroadcast, `New` in redisbroadcast's `TestOnlySubscribedTopicsReachTheConnection`). go-redis bounds a command by its context's deadline only: as redisclient's docs say, cancelling a context with no deadline doesn't interrupt a blocking read, and a single node has no socket timeout by default. redisbroadcast's Publish says it returns when the deadline passes, so a cancelled publish to a Redis that stops answering blocks until Redis answers, which breaks `broadcast.Publisher`'s "must return when ctx ends".
- Unconfirmed, to settle in the spike (task 1.1): whether `redis-cli --cluster create` accepts hostnames; whether a broker before 4.3 enforces the consumer timeout on its channel tick (60s by default) and closes the channel rather than cancelling the consumer; whether a mounted Erlang cookie is readable by the rabbitmq user; whether a `conf.d` drop-in is read beside the module's `RABBITMQ_CONFIG_FILE`, and if not, whether `rabbitmqctl eval 'application:set_env(rabbit, consumer_timeout, 5000).'` sets it instead; whether RabbitMQ 4.1 accepts and ignores the `x-consumer-timeout` consumer argument on a quorum queue rather than refusing the consumer; whether 4.3 needs `reset` between `stop_app` and `join_cluster`.

## Goals / Non-Goals

**Goals:** each archived "untested against real infrastructure" item that can run in a test, tested; every connector but Local tested against each point of its interface's contract it can meet.

**Non-Goals:** the items the proposal leaves out; a Redis Sentinel test; load or soak testing; running the contract tests on every topology (they run on one node; the topology tests stay their own).

## Decisions

### 1. A spike first

Before any test is written, a spike in `.scratch/` brings up each topology by hand and records what works: the Redis cluster create command, the RabbitMQ cluster join and cookie, and the 4.1 timeout's timing and effect. Its findings are written into this design (a dated note per decision) and the tests follow them. The decisions below state the intended approach and its fallback.

### 2. Redis: a cluster on the Docker network, apps pinned to nodes

Three `redis:7.4-alpine` containers with `--cluster-enabled yes` on one testcontainers network, joined with `redis-cli --cluster create <ip>:6379 ... --cluster-replicas 0 --cluster-yes` using each container's IP on that network (CLUSTER MEET takes addresses, so IPs rather than aliases), waiting for `cluster_state:ok`. Each app is configured with a plain single-node `redisclient` section pointing at one node's mapped port: an app publishing through node 1 must reach an app subscribed through node 2, which is the requirement's promise. A second test runs both apps with the cluster flag set against a one-node cluster announcing `127.0.0.1` and its mapped port, as redisclient's `TestRedisClusterBehindOneEndpoint` does, so the connector's `ClusterClient` path (SUBSCRIBE to the slot owner, PUBLISH to any node) runs too. No restart and no prefix test: reconnects and prefixes don't depend on topology and are covered already.

### 3. httpbroadcast: TLS end to end, through the real client path

A test Provider builds clients with `httpclient.NewProvider(httpclient.ProviderParams{})` and replaces `DialContext` on the returned `*http.Transport` (unwrapped, since the test gives no telemetry providers) with the test network's dialler, so `tlsconfig` builds the TLS settings from the publish config as in production. One CA from `newAuthority` issues a certificate for the shared DNS name only (a new option on `issue` leaves out `127.0.0.1`), used as both halves' key pair: publish TLS with `server_name` set to the shared name, the CA and that key pair; subscribe TLS `require_and_verify` with `peer_name` set to the shared name. Two apps exchange a broadcast and a heartbeat.

### 4. RabbitMQ cluster

`startBroker` is generalised to take the image, network, alias, hostname, environment and files, with its replace-on-missing-port retry applied per container before any join. Three `rabbitmq:4.3-management-alpine` containers on one network, each with its hostname set to its alias so `rabbit@nodeN` matches, sharing a cookie passed as `-setcookie` through `RABBITMQ_SERVER_ADDITIONAL_ERL_ARGS` and `RABBITMQ_CTL_ERL_ARGS` (a mounted `.erlang.cookie` owned by root isn't readable by the rabbitmq user). Nodes two and three join node one (`stop_app`, `reset` if the spike finds 4.3 needs it, `join_cluster rabbit@node1`, `start_app`), or `classic_config` peer discovery if the spike finds it simpler. Queues are provisioned through node 1 only after both have joined, so each quorum queue has three members; the test confirms node 1 leads it (`rabbitmq-queues quorum_status`). amqpqueue's `client.addrs` lists node 1 first, so the app connects there. With messages flowing, node 1 stops: the connection moves to another address and a new leader is elected together. The test runs two fx services as `TestTwoServicesOnOneBroker` does, one sending through queue's Producer and one handling through queue's real worker, so lease-lost settlement and redelivery run end to end; it checks sends resume, handling continues, and every send that returned nil is handled at least once.

### 5. RabbitMQ 4.1 with the policy

One `rabbitmq:4.1-management-alpine` with a drop-in under `/etc/rabbitmq/conf.d/` setting `consumer_timeout = 5000` (milliseconds; the main file is the module's own and keeps the default user), and the README's `consumer-timeout` policy applied to the queue above the handler's hold. If the spike confirms the timeout is checked on the channel tick, the drop-in or an `advanced.config` lowers `channel_tick_interval`, or the hold grows past the tick plus the timeout. The policy run: a handler holding its message past the node timeout isn't redelivered and its acknowledgement succeeds. The control run without the policy: the broker closes the channel (the pre-4.3 behaviour), the held settlement fails with `queue.ErrLeaseLost`, and the message comes back as attempt 2, which also exercises amqpqueue's recovery on a closed channel for the first time.

### 6. Contract tests live in each connector's module

Each connector tests its contract in its own module, with its own helpers, in the style its existing tests use. There's no shared suite: an exported harness in `broadcasttest` or `queuetest` would tie every connector's tests to one API with capability flags (no-route detection, leases, retry granularity, peer discovery) and make each new check a semver change for third-party connectors, while the core modules and their test kits should know none of this project's connectors. The checklist lives in Decision 7 instead, and a future connector's change audits against it.

A contract test that finds a violation is a bug: the fix goes in the same pull request, with a dated note here and a patch bump that's no longer test-only, and the reviewer sees both.

### 7. The checklist and the audit (2026-12-09)

Each point comes from the interface's doc comments; where a comment is general ("Close releases what OpenSubscriber acquired"), the row names what that means for the connector and the test checks that. A point a connector's broker can't meet by design (a Memory delivery has no lease; RabbitMQ can't tell a missing queue) isn't a gap. Audited from each module's test bodies:

```
broadcast                                   redisbroadcast    httpbroadcast       broadcasttest.Hub
------------------------------------------  ----------------  ------------------  -----------------
building opens nothing                      covered           covered             n/a
OpenSubscriber returns once ready           covered           covered (503/401)   by construction
Publish reaches every other replica         covered           covered             covered
Publish returns when ctx ends               GAP               covered             never blocks
Serve returns nil/ctx err when ctx ends     covered           covered             GAP
Close releases the subscription            GAP (unsubscribe) covered (503)       GAP (leave Hub)

queue                                       amqpqueue         queue.Memory
------------------------------------------  ----------------  ------------------
building opens nothing                      covered           n/a
OpenReceiver ready / fails on a bad queue   covered           covered (no route)
fetch no more ahead than Concurrency        GAP               fetches nothing ahead
message fields round-trip                   covered           content type GAP
Send: ErrNoRoute when it can tell          can't tell        covered
Send after Close fails promptly             covered           Close is a no-op
Send returns when ctx ends                  covered           never blocks
Receive returns ctx error when ctx ends     GAP               covered
concurrent Receive: every message, once     GAP               covered
Ack: the message never comes back           covered           GAP
Retry not before after, next attempt        covered           covered
Release: same attempt                       covered           covered
DeadLetter: off the queue, into DLQ         covered           covered
settle on a lost lease: ErrLeaseLost        covered           no lease
settle after Close: fails cleanly           GAP               no lease: succeeds
```

httpbroadcast has no gap. The subscribe half receiving only subscribed topics isn't in the contract (httpbroadcast takes every frame and the core discards the rest); it's redisbroadcast's own requirement and already covered.

Noted, not acted on: amqpqueue never returns `queue.ErrPolicyUnsupported`, leaving `x-delivery-limit` against `max_attempts` to the operator as its README says, and never `queue.ErrInvalidQueue`, since every name the core allows is a valid RabbitMQ queue name. `Memory.DeadLetter` drops its reason, so a consumer's test can't read why a message was dead-lettered; making it readable changes `Memory`'s exported API, so it's a separate change if wanted. A delivery Memory handed out and nobody settled is lost when its receiver closes, where RabbitMQ redelivers it; requeueing it changes Memory's behaviour, so it's a separate change too if wanted.

### 8. How each gap is tested

- redisbroadcast, Publish on context end: `CLIENT PAUSE <ms> ALL` from the raw client stops Redis answering the publish client; a Publish with a short deadline, and one cancelled, return an error well before the pause ends. Close: after the subscription closes, `PUBSUB NUMSUB` for its channel is 0.
- amqpqueue, through `openHalves` on one broker: Receive with a short deadline on an empty queue returns `context.DeadlineExceeded`; with concurrency 2 and three messages sent and none received, the queue's ready count settles at 1; with concurrency 4 and four goroutines receiving and acknowledging 100 messages, each ID is seen exactly once under `-race`; a held delivery settled by each of Ack, Retry, Release and DeadLetter after `Close` fails with `queue.ErrLeaseLost`, the DLQ stays empty, and a new receiver gets the message as attempt 2, the broker's redelivery after the closed connection.
- queue.Memory: the existing round-trip test also asserts the content type; an acknowledged message isn't received again within a short deadline; after `Close`, each settlement of a held delivery returns nil with its effect: Ack forgets the message (a receiver opened afterwards gets nothing within a short deadline), Retry and Release requeue it for that receiver with the next and the same attempt, DeadLetter adds it to `DeadLetters`.
- broadcasttest.Hub: Serve returns nil once its context is cancelled; after a subscription's Close returns, a publish on its topic isn't delivered to it (a Publish racing Close may still deliver, which the contract allows).

### 9. redisbroadcast's publish returns on cancellation

Found in the proposal review (2026-12-09): go-redis bounds a command by its context's deadline only, so a broadcast on a context that's cancelled, with no deadline, blocks while Redis is silent, as on a network partition with no reset. Publish therefore runs the PUBLISH in a goroutine and waits for it or for `ctx.Done()`, returning the context's error on the latter. The abandoned command ends when Redis answers, or when the publisher's Close closes the client; meanwhile it holds a pool connection, so the pool size bounds how many can be stuck and a further publish fails on the pool timeout rather than piling up. Per broadcast this costs one goroutine and one buffered channel. Rejected: a default socket timeout for single-node clients in redisclient, which would change timeout behaviour for every redisclient consumer; narrowing the requirement to deadlines, which leaves the connector breaking `broadcast.Publisher`'s contract.

## Risks / Trade-offs

- [Cluster setup flakes in CI] → bounded waits on `cluster_state:ok` and `rabbitmqctl cluster_status`, the per-container start retry, and each test independent.
- [CI time] → the clusters run only in their own modules' full runs; `-short` skips them. The contract tests reuse each module's single broker and add seconds.
- [A spike finding contradicts a decision] → the decision is amended in this design before the test is written, and the reviewer of the implementation sees the dated note.
- [An abandoned publish completes after Publish returned an error] → the broadcast may still reach replicas, as a publish whose deadline passes after Redis received it already can today; a caller that retries a failed broadcast may deliver it twice either way, so cancellation adds no new case.
- [`CLIENT PAUSE` outlives a failed test and stalls its neighbours] → each contract test starts its own Redis, as redisbroadcast's tests already do.
- [The checklist drifts from the interface comments] → it's derived from them and kept only here; at archive it moves to the docs below, which point at the comments rather than copying them.

## Migration Plan

Two pull requests. The first carries section 1 of the tasks: the topology tests and patch bumps for redisbroadcast, httpbroadcast and amqpqueue. The second carries section 2, the contract tests, branched from main after the first merges, since both bump redisbroadcast's and amqpqueue's `VERSION`.

## Docs rollup at archive

The pre-4.3 timeout behaviour the spike pins down (tick-based enforcement, a closed channel rather than a cancelled consumer) goes into `docs/queue.md` beside the 4.3 behaviour, and the cluster-mode SUBSCRIBE routing into `docs/broadcast.md`. Decision 9's reasoning (go-redis reads only the deadline, so Publish waits on the context itself and an abandoned command may still complete) goes into `docs/broadcast.md`. Decision 6's reasoning (contract tests per connector module, no shared suite) goes into both, with a pointer to the interface comments as the checklist a new connector is audited against.
