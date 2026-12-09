# Design

## Context

- redisclient tests a one-node cluster (`TestRedisClusterBehindOneEndpoint`), announcing `127.0.0.1` and the mapped port so redirects reach the test process. That doesn't scale to several nodes: nodes gossip and redirect to announced addresses, and a node announcing `127.0.0.1` is unreachable from the others inside Docker. A restarted testcontainers container gets a new host port.
- go-redis v9.24.1 sends PUBLISH (keyless) to any node, but `ClusterClient` sends SUBSCRIBE to the node owning the first channel's hash slot, so replicas subscribing to the same channels in cluster mode subscribe through the same node. redisbroadcast's reconnect is already covered by `TestReconnectsWithoutReplaying`.
- httpbroadcast's tests cover mutual TLS on the subscribe half with generated certificates (`newAuthority`, `mtls`, `issue`, which always adds `127.0.0.1` to a certificate). The test network's `clients()` Provider returns a bare transport and discards the client config's TLS, so no test sends a broadcast through the real TLS client path.
- amqpqueue's tests run one `rabbitmq:4.3-management-alpine` through `startBroker`, which is hardwired to `tcrabbitmq.Run` with admin credentials and replaces a container whose port never maps. testcontainers' rabbitmq module sets `RABBITMQ_CONFIG_FILE` to its own config file holding the default user. amqpclient tries its addresses in order.
- The connector contracts are the doc comments on `broadcast.Connector`, `Publisher`, `Subscription` (`broadcast/connector.go`) and `queue.Connector`, `SendCloser`, `Receiver`, `Delivery`, `Lease` (`queue/connector.go`). The real connectors are built with `New(Params)` and their tests already drive the halves directly (`openHalves` in amqpqueue, `opened` in httpbroadcast, `New` in redisbroadcast's `TestOnlySubscribedTopicsReachTheConnection`). go-redis bounds a command by its context's deadline only: as redisclient's docs say, cancelling a context with no deadline doesn't interrupt a blocking read, and a single node has no socket timeout by default. redisbroadcast's Publish says it returns when the deadline passes, so a cancelled publish to a Redis that stops answering blocks until Redis answers, which breaks `broadcast.Publisher`'s "must return when ctx ends".
- Settled in the spike (task 1.1); the dated notes under Decisions 2, 4 and 5 record the answers. Unconfirmed before it: whether `redis-cli --cluster create` accepts hostnames; whether a broker before 4.3 enforces the consumer timeout on its channel tick (60s by default) and closes the channel rather than cancelling the consumer; whether a mounted Erlang cookie is readable by the rabbitmq user; whether a `conf.d` drop-in is read beside the module's `RABBITMQ_CONFIG_FILE`, and if not, whether `rabbitmqctl eval 'application:set_env(rabbit, consumer_timeout, 5000).'` sets it instead; whether RabbitMQ 4.1 accepts and ignores the `x-consumer-timeout` consumer argument on a quorum queue rather than refusing the consumer; whether 4.3 needs `reset` between `stop_app` and `join_cluster`.

## Goals / Non-Goals

**Goals:** each archived "untested against real infrastructure" item that can run in a test, tested; every connector but Local tested against each point of its interface's contract it can meet.

**Non-Goals:** the items the proposal leaves out; a Redis Sentinel test; load or soak testing; running the contract tests on every topology (they run on one node; the topology tests stay their own).

## Decisions

### 1. A spike first

Before any test is written, a spike in `.scratch/` brings up each topology by hand and records what works: the Redis cluster create command, the RabbitMQ cluster join and cookie, and the 4.1 timeout's timing and effect. Its findings are written into this design (a dated note per decision) and the tests follow them. The decisions below state the intended approach and its fallback.

### 2. Redis: a cluster on the Docker network, apps pinned to nodes

Three `redis:7.4-alpine` containers with `--cluster-enabled yes` on one testcontainers network, joined with `redis-cli --cluster create <ip>:6379 ... --cluster-replicas 0 --cluster-yes` using each container's IP on that network (CLUSTER MEET takes addresses, so IPs rather than aliases), waiting for `cluster_state:ok`. Each app is configured with a plain single-node `redisclient` section pointing at one node's mapped port: an app publishing through node 1 must reach an app subscribed through node 2, which is the requirement's promise. A second test runs both apps with the cluster flag set against a one-node cluster announcing `127.0.0.1` and its mapped port, as redisclient's `TestRedisClusterBehindOneEndpoint` does, so the connector's `ClusterClient` path (SUBSCRIBE to the slot owner, PUBLISH to any node) runs too. No restart and no prefix test: reconnects and prefixes don't depend on topology and are covered already.

Spike note (2026-12-09): `redis-cli --cluster create node1:6379 node2:6379 node3:6379 --cluster-replicas 0 --cluster-yes` on `redis:7.4-alpine`, run in node 1 with the containers' network aliases, creates the cluster and reaches `cluster_state:ok` within a few seconds; a PUBLISH on node 1 reached a SUBSCRIBE on node 2. redis-cli resolves the names, so the cluster is created over aliases rather than looked-up IPs, amending the approach above; the apps still reach each node through its own mapped port.

### 3. httpbroadcast: TLS end to end, through the real client path

A test Provider builds clients with `httpclient.NewProvider(httpclient.ProviderParams{})` and replaces `DialContext` on the returned `*http.Transport` (unwrapped, since the test gives no telemetry providers) with the test network's dialler, so `tlsconfig` builds the TLS settings from the publish config as in production. One CA from `newAuthority` issues a certificate for the shared DNS name only (a new option on `issue` leaves out `127.0.0.1`), used as both halves' key pair: publish TLS with `server_name` set to the shared name, the CA and that key pair; subscribe TLS `require_and_verify` with `peer_name` set to the shared name. Two apps exchange a broadcast and a heartbeat.

### 4. RabbitMQ cluster

`startBroker` is generalised to take the image, network, alias, hostname, environment and files, with its replace-on-missing-port retry applied per container before any join. Three `rabbitmq:4.3-management-alpine` containers on one network, each with its hostname set to its alias so `rabbit@nodeN` matches, sharing a cookie passed as `-setcookie` through `RABBITMQ_SERVER_ADDITIONAL_ERL_ARGS` and `RABBITMQ_CTL_ERL_ARGS` (a mounted `.erlang.cookie` owned by root isn't readable by the rabbitmq user). Nodes two and three join node one (`stop_app`, `reset` if the spike finds 4.3 needs it, `join_cluster rabbit@node1`, `start_app`), or `classic_config` peer discovery if the spike finds it simpler. Queues are provisioned through node 1 only after both have joined, so each quorum queue has three members; the test confirms node 1 leads it (`rabbitmq-queues quorum_status`). amqpqueue's `client.addrs` lists node 1 first, so the app connects there. With messages flowing, node 1 stops: the connection moves to another address and a new leader is elected together. The test runs two fx services as `TestTwoServicesOnOneBroker` does, one sending through queue's Producer and one handling through queue's real worker, so lease-lost settlement and redelivery run end to end; it checks sends resume, handling continues, and every send that returned nil is handled at least once.

Spike note (2026-12-09): three `rabbitmq:4.3-management-alpine` containers with `--hostname nodeN`, alias `nodeN` and `-setcookie <cookie>` in both `RABBITMQ_SERVER_ADDITIONAL_ERL_ARGS` and `RABBITMQ_CTL_ERL_ARGS` form a cluster with `rabbitmqctl stop_app`, `rabbitmqctl join_cluster rabbit@node1`, `rabbitmqctl start_app` on nodes two and three; `reset` isn't needed on a fresh 4.3 node (node two joined without it, node three with it, both exit 0), so the test leaves it out. `cluster_status` listed all three running, and a quorum queue declared through node 1 showed node 1 as `leader` and the other two as `follower` voters in `rabbitmq-queues quorum_status`. A cookie copied into the container (`docker cp`) was also readable, but the Erlang arguments are what the test uses, since they need no file ownership.

### 5. RabbitMQ 4.1 with the policy

One `rabbitmq:4.1-management-alpine` with a drop-in under `/etc/rabbitmq/conf.d/` setting `consumer_timeout = 5000` (milliseconds; the main file is the module's own and keeps the default user), and the README's `consumer-timeout` policy applied to the queue above the handler's hold. If the spike confirms the timeout is checked on the channel tick, the drop-in or an `advanced.config` lowers `channel_tick_interval`, or the hold grows past the tick plus the timeout. The policy run: a handler holding its message past the node timeout isn't redelivered and its acknowledgement succeeds. The control run without the policy: the broker closes the channel (the pre-4.3 behaviour), the held settlement fails with `queue.ErrLeaseLost`, and the message comes back as attempt 2, which also exercises amqpqueue's recovery on a closed channel for the first time.

Spike note (2026-12-09), on `rabbitmq:4.1-management-alpine` (4.1.8) run as testcontainers runs it (`RABBITMQ_CONFIG_FILE` set to the module's file):
- The drop-in is read: the startup log lists the module's file, `conf.d/10-defaults.conf` and `conf.d/90-consumer-timeout.conf`, and `rabbitmqctl eval 'application:get_env(rabbit, consumer_timeout).'` returns `{ok,5000}`; the default user from the module's file still exists. The `rabbitmqctl eval` fallback isn't needed.
- The timeout is enforced on the channel tick (`channel_tick_interval`, `{ok,60000}` by default): with a 5s timeout, a held message's channel closed at 60.0s. The broker closes the channel with `406 PRECONDITION_FAILED - delivery acknowledgement on channel 1 timed out`; it doesn't cancel the consumer. An acknowledgement afterwards fails with `channel/connection is not open`.
- `/etc/rabbitmq/advanced.config` holding `[{rabbit, [{channel_tick_interval, 1000}]}].` lowers the tick (`{ok,1000}`); with it, the channel closed at 5.0s. The test mounts that file rather than holding past a minute.
- With the README's policy (`set_policy consumer-timeout '^<queue>$' '{"consumer-timeout":60000}' --apply-to queues`), a 12s hold under the 5s node timeout and the 1s tick kept the message, the acknowledgement succeeded, and the queue was empty after it; with a 600000 policy and the default tick, a 75s hold did the same.
- 4.1 accepts and ignores the `x-consumer-timeout` consumer argument on a quorum queue: a consumer with it set to 600000 was not refused, and its channel still closed at the node timeout's tick, so amqpqueue's consumer argument changes nothing on 4.1.
- Twice, a 4.1 container started right after `docker rm -f` of a same-named container failed in prelaunch reading `/var/lib/rabbitmq/.erlang.cookie` (`eacces`); fresh names started cleanly. testcontainers names containers uniquely and `startBroker` replaces a failed start, so the test needs nothing for it.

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

- redisbroadcast, Publish on context end: `CLIENT PAUSE <ms> WRITE` (amended from ALL, see the section 2 review fixes) from the raw client stops Redis answering the publish client's PUBLISH; a Publish with a short deadline, and one cancelled, return an error well before the pause ends. Close: after the subscription closes, `PUBSUB NUMSUB` for its channel is 0.
- amqpqueue, through `openHalves` on one broker: Receive with a short deadline on an empty queue returns `context.DeadlineExceeded`; with concurrency 2 and three messages sent and none received, the queue's ready count settles at 1; with concurrency 4 and four goroutines receiving and acknowledging 100 messages, each ID is seen exactly once under `-race`; a held delivery settled by each of Ack, Retry, Release and DeadLetter after `Close` fails with `queue.ErrLeaseLost`, the DLQ stays empty, and a new receiver gets the message as attempt 2, the broker's redelivery after the closed connection.
- queue.Memory: the existing round-trip test also asserts the content type; an acknowledged message isn't received again within a short deadline; after `Close`, each settlement of a held delivery returns nil with its effect: Ack forgets the message (a receiver opened afterwards gets nothing within a short deadline), Retry and Release requeue it for that receiver with the next and the same attempt, DeadLetter adds it to `DeadLetters`.
- broadcasttest.Hub: Serve returns nil once its context is cancelled; after a subscription's Close returns, a publish on its topic isn't delivered to it (a Publish racing Close may still deliver, which the contract allows).

### 9. redisbroadcast's publish returns on cancellation

Found in the proposal review (2026-12-09): go-redis bounds a command by its context's deadline only, so a broadcast on a context that's cancelled, with no deadline, blocks while Redis is silent, as on a network partition with no reset. Publish therefore runs the PUBLISH in a goroutine and waits for it or for `ctx.Done()`, returning the context's error on the latter. The abandoned command ends when Redis answers, or when the publisher's Close closes the client; meanwhile it holds a pool connection, so the pool size bounds how many can be stuck; redisclient sets no pool timeout of its own (a command's context decides), so a further publish waits for a free connection until its own context ends and then returns, its goroutine with it, since go-redis's wait for a connection watches the context. A command that completed as the context ended reports its own result, and an abandoned one may still read the frame, so a caller mustn't reuse it; the core builds a fresh frame per broadcast, so Publish doesn't copy it. A cancelled publish whose abandoned command Redis later accepts reaches the other replicas, while the sender, seeing an error, skips its own local copy (the Broadcaster enqueues it only on success): the same divergence a publish whose deadline passes after Redis received it already has. Per broadcast this costs one goroutine and one buffered channel. Rejected: a default socket timeout for single-node clients in redisclient, which would change timeout behaviour for every redisclient consumer; narrowing the requirement to deadlines, which leaves the connector breaking `broadcast.Publisher`'s contract.

### Review fixes (round 1, 2026-12-09)

1. startLegacyBroker copied its drop-in and advanced.config from readers built once, and testcontainers drains a reader when it copies it, so a container startBroker started as a replacement got empty files and ran with the default timeout and tick. The files are now written to the test's temporary directory and copied by path, so every attempt gets them; no test, since one would need a forced failed start.
2. The node-loss test stopped node 1 with Docker's grace period, so RabbitMQ shut down in order (exit 0, checked). It now stops it with a zero timeout, killing it, and asserts exit code 137. Killed, node 1 took with it a message checked out to its consumer: a quorum queue returns the messages a consumer on an unreachable node holds only after `consumer_disconnected_timeout` (default 60000 ms in 4.3.8's `rabbit.app`, in the schema beside `consumer_timeout`), so the test's final wait failed whenever a message was in flight (seen as `messages_unacknowledged` 1 for over a minute). startCluster now passes `-rabbit consumer_disconnected_timeout 5000` in `RABBITMQ_SERVER_ADDITIONAL_ERL_ARGS` (checked as `{ok,5000}`), amending Decision 4's node setup; the node loss itself was detected at once (`node rabbit@node1 down: connection_closed`), so `net_ticktime` needs no change. This minute-long hold on a lost node is broker behaviour a consumer sees, for docs/queue.md at archive beside the 4.3 timeout behaviour.
3. startCluster's wait for every node running and redisbroadcast's waitClusterOK ran commands that fail the test with require inside testify's condition goroutine. Both now use require.EventuallyWithT over non-failing `output` helpers, so a command failing while a node starts is retried.
4. The leader check ran once right after provisioning and could find no leader yet. It now waits, with require.EventuallyWithT, for rabbit@node1.
5. redisbroadcast's redis-cli helper returned Docker's multiplexed stream with its frame headers. It now passes `tcexec.Multiplexed()`; waitClusterOK checks that CLUSTER INFO's output starts with `cluster_state:ok`, which fails with the headers left in (checked).
6. startBroker calls TerminateContainer on a replaced container unconditionally, since it ignores a nil container.

### Review fixes (round 2, 2026-12-09)

1. `broker.get` called require inside a require.Eventually condition, the off-goroutine failure round 1 fixed elsewhere; it now uses require.EventuallyWithT with assertions on the CollectT.
2. The "not redelivered" checks in TestPolicyKeepsAHeldMessageOnABrokerBefore43 and TestHandlerOutlastsALoweredConsumerTimeout read the queue's ready count, which an open receiver's prefetch of a redelivery would leave at zero, so they couldn't fail. Both now Receive on the still-open receiver with a one-second deadline and require context.DeadlineExceeded (`requireNothingMore`).
3. TestClusterLosingTheConnectedNode deferred only the send loop's cancel; it now defers cancel and the wait together, so a failed assertion stops the loop before the services' cleanup.
4. amqpqueue's `exec` had only `rabbitmqctl` as a caller and forwarded to `output` with a require, so it's inlined into `rabbitmqctl`.
5. A full-module `-race` run of amqpqueue hung once in six (2026-12-09) until the test timeout, in TestAttemptHeadersDroppedOnRepublish's `rabbitmqctl close_all_connections`. The goroutine dump shows the test in testcontainers' `Exec` (v0.45.0 `docker.go:603`), waiting for its copy of the exec's attached stream, which sat in a read on the hijacked connection (`docker.go:599`) with no end of stream after five minutes; the dump can't tell a `rabbitmqctl` still running in the container from an attach that never delivered its end once the process exited. Ten further full-module `-race` runs, each probed with `docker top` and exec inspection past 150s, didn't recur, so the cause stays unpinned. The helpers now bound every exec at 30s (`execAttempt`), failing with the command named rather than hanging (checked: an exec of `sleep 45` failed after 30.0s and the container took a fresh exec at once), and idempotent rabbitmqctl commands (close_all_connections, set_policy, import_definitions, set_permissions) go through `rabbitmqctlIdempotent`, which runs a timed-out command once more on a fresh exec; stop_app, join_cluster, start_app and add_user still run once. The waits on cluster_status and quorum_status already retry through require.EventuallyWithT, and the bound ends each stuck attempt.

### Contract test results (2026-12-09)

Section 2's contract tests found one violation, the one Decision 9 names: with Redis paused (`CLIENT PAUSE 5000 ALL` then, `WRITE` since the review fixes below), redisbroadcast's Publish on a cancelled context with no deadline didn't return within a second of the cancellation, while its deadline case returned at once. Publish now runs the command on its own goroutine and returns the context's error, as Decision 9 says, and its doc comment says so. Every other test passed against the code as it was: amqpqueue's Receive on context end, prefetch bound, concurrent receives and settle-after-Close; Memory's content type, acknowledged message and settle-after-Close; the Hub's Serve on context end and closed subscription. So task 2.5 had nothing to fix. amqpqueue's `requireNothingMore`, added by review round 2, duplicated the existing `halves.none`, so its two callers use `none` and it's gone.

### Review fixes (section 2, round 1, 2026-12-09)

1. Two waits on a queue's depth (TestReceiverFetchesNoMoreAheadThanItsConcurrency and the earlier TestStopWithPrefetchedMessagesKeepsTheirAttempt) called the failing `depth` inside require.Eventually; both use `waitDepth`, which retries a failing read through require.EventuallyWithT, and the second no longer dials a channel per tick.
2. Publish's select chose at random when the command completed as the context ended, so it could report the context's error for a frame Redis accepted. Its context branch now takes the command's result when it's already there. No test: the window is a scheduling race a test can't hit reliably.
3. Publish's doc comment says an abandoned command may still read the frame, so a caller mustn't reuse it; the frame isn't copied, since the core builds one per broadcast.
4. and 5. The publish test paused Redis with `CLIENT PAUSE ... ALL`, which, checked with redis-cli on redis:7.4-alpine, holds every command from every client for the whole pause: a connection dialled under it stalled on its handshake (one of the two parallel subtests dials, since the warm-up left one connection), and the cleanup's CLIENT UNPAUSE waited out the pause, even on the issuing connection. The test now pauses with `WRITE`, which holds PUBLISH (3.02s under a 3s pause) but not the handshake (HELLO, CLIENT SETNAME, CLIENT SETINFO: 0.00s) or CLIENT UNPAUSE (0.00s, lifting the pause at once), so each subtest stalls on PUBLISH itself, dialled or not, and the warm-up publish is gone. Decision 8's `CLIENT PAUSE <ms> ALL` is amended to `WRITE`.
6. Decision 9 said a further publish fails on the pool timeout; redisclient sets none of its own (`noPoolTimeout`), so it's reworded: a further publish waits for a connection until its own context ends. Publish's doc comment says the same.

### Review fixes (section 2, round 2, 2026-12-09)

1. On a deadline, the command's socket read and the context end together, so Publish returned either the context's error or go-redis's i/o timeout, which doesn't wrap it. A failed command after the context ended now wraps both, so the error matches the context's with errors.Is, and the test's deadline case asserts context.DeadlineExceeded.
2. Decision 9 now says that a cancelled publish Redis later accepts reaches the other replicas while the sender skips its own local copy, the divergence a late deadline already has. Documentation only.
3. A context that can't end (Done() nil) publishes on the caller's goroutine, so Publish costs no goroutine or channel then.
4. waitDepth's comment no longer claims a failed read is retried: the broker closes the channel on a failed passive declare, so it says the wait reports the last read's error instead.
5. TestClosingTheSubscriptionUnsubscribes's message matches its check, which allows the subscriber count up to ten seconds to drop.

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

The pre-4.3 timeout behaviour the spike pins down (tick-based enforcement, a closed channel rather than a cancelled consumer) goes into `docs/queue.md` beside the 4.3 behaviour, as does the lost-node hold (a quorum queue returns the unacknowledged messages of a consumer on a crashed node only after `consumer_disconnected_timeout`, 60s by default), and the cluster-mode SUBSCRIBE routing into `docs/broadcast.md`. Decision 9's reasoning (go-redis reads only the deadline, so Publish waits on the context itself and an abandoned command may still complete) goes into `docs/broadcast.md`. Decision 6's reasoning (contract tests per connector module, no shared suite) goes into both, with a pointer to the interface comments as the checklist a new connector is audited against.

## What happened (2026-12-09)

- Shipped in two pull requests as planned: section 1 as #108, section 2 with this archive.
- Deviations from the design: the Redis cluster is created over network aliases rather than IPs (Decision 2's spike note); the RabbitMQ cluster needs no `reset`, kills node 1 rather than stopping it, and lowers `consumer_disconnected_timeout` to 5s (Decision 4's notes and section 1's review fixes); the publish test pauses Redis with `CLIENT PAUSE ... WRITE`, not `ALL` (section 2's review fixes).
- Contract violations found: one, redisbroadcast's publish ignoring a cancelled context, found in the proposal review and fixed per Decision 9. Every other contract test passed against the existing code.
- Review fixes are listed under each round's section above; the proposal review's seven findings were folded into the decisions before the proposal was committed.
- Rolled into docs: `docs/queue.md` (the pre-4.3 timeout, the lost-node hold, contract tests per connector) and `docs/broadcast.md` (contract tests per connector, cluster SUBSCRIBE routing, Decision 9).
- Follow-ups left open: the cause of the one `docker exec` hang in section 1 is unknown (bounded and retried, not reproduced in ten runs); redisbroadcast's container start has no port-mapping retry, raised twice in review and dropped for lack of a failure; amqpqueue still never returns `ErrPolicyUnsupported` or `ErrInvalidQueue` (Decision 7). Storing Memory's dead-letter reason and requeueing a delivery nobody settled at Close were dropped by Saif.
