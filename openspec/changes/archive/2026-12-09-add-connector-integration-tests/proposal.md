# Proposal

## Why

Two gaps in how broadcast and queue connectors are tested.

The add-broadcast and add-queue archives list behaviour that was only ever tested against a single broker or in process: Redis pub/sub delivery across a cluster's nodes, sending a broadcast over TLS end to end, a RabbitMQ cluster losing a node under a running queue, and a RabbitMQ older than 4.3 relying on the `consumer-timeout` policy the amqpqueue README prescribes. Each can run under testcontainers (or in process, for TLS), so the guarantees the specs already state get tested on the infrastructure they're written for, with one scenario reworded to match its requirement.

No connector is checked against its interface's contract, the doc comments on `broadcast.Connector` and `queue.Connector`. Each connector's tests prove what its author thought of: an audit of every connector's tests against those comments (design.md Decision 7) finds that redisbroadcast's publish ignores a cancelled context with no deadline, so a broadcast on a request's context blocks while Redis is silent (a contract violation, fixed here), a receive that must return when its context ends, the prefetch bound and settling after the receiver closes untested on RabbitMQ, and smaller gaps in the two in-memory connectors, which consumers' own tests trust to behave like the real brokers.

## What Changes

Topology tests (first pull request):

- `redis/redisbroadcast`: a test against a three-node Redis cluster on one Docker network, one app publishing through one node and another subscribed through a different node, checking delivery across nodes.
- `http/httpbroadcast`: an end-to-end test of two apps broadcasting to each other with TLS on the publish half (`server_name` set to the shared name, a client certificate) and mutual TLS on the subscribe half, built through the real httpclient and tlsconfig path with certificates generated in the test.
- `amqp/amqpqueue`: a test against a three-node RabbitMQ 4.3 cluster in which the node the app is connected to, also the queue's leader, stops while messages flow, checking sends and handling move to another node and nothing confirmed is lost; and a test against RabbitMQ 4.1 with a low node-wide consumer timeout and the README's `consumer-timeout` policy, with a control run showing the redelivery the policy prevents.
- `redis/redisbroadcast`: a test with both apps' clients in cluster mode on a one-node cluster, as redisclient's `TestRedisClusterBehindOneEndpoint` builds one, so the connector's go-redis `ClusterClient` path publishes and subscribes.
- The redisbroadcast cluster scenario is reworded: replicas of one service subscribe to the same channels, so in cluster mode go-redis subscribes them through the same node; "publish through one node, subscribe through another" is what the requirement's text promises and what the test checks.

Contract tests (second pull request), each in the connector's own module, closing the gaps the audit found:

- `redis/redisbroadcast`: a publish returns when its context ends, by deadline or cancellation, while Redis doesn't answer, with the fix that makes a cancellation count (design.md Decision 9); closing the subscribe half unsubscribes.
- `amqp/amqpqueue`: Receive returns its context's error on an empty queue; a receiver fetches no more messages ahead than its concurrency; concurrent Receive calls get every message, each once; settling after the receiver closes fails with `queue.ErrLeaseLost`, publishing nothing, and the message reaches the next receiver as the next attempt.
- `queue` (`Memory`, which `queuetest.Hub` aliases): the content type round-trips; an acknowledged message never comes back; settling a held delivery after the receiver closes takes effect without panicking (Memory has no lease, so nothing else can have taken it).
- `testing/broadcasttest` (`Hub`): Serve returns nil when its context ends; a closed subscription receives nothing more.
- `http/httpbroadcast`: none; the audit found its tests cover the contract.

No module behaviour changes but redisbroadcast's publish on a cancelled context; tests and their helpers otherwise, unless a contract test finds another violation, which is then fixed in the same pull request (design.md Decision 6). Every container test skips under `-short`; the in-process tests don't need to.

Left out, each with its reason:

- A Kubernetes headless service with `publishNotReadyAddresses` for httpbroadcast: it needs a real cluster (testcontainers' k3s module), a test-app image and about a minute per run, while the module's side of the contract (a DNS lookup per broadcast, its own address recognised) is covered with the resolver fake.
- A go-redis cluster-mode client against the multi-node cluster: the node addresses it learns from the cluster are container addresses the host can't reach on Docker Desktop.
- amqpqueue's "definitions file imported in production": the tests already import `testdata/definitions.json` into a broker; a production import isn't testable here.
- A shared connector test suite exported from `broadcasttest` or `queuetest`: each connector stays isolated and tests its broker its own way, the core modules and their test kits know none of this project's connectors, and no exported harness becomes semver surface.
- `broadcast.Local` and `queue.Local`: Local delivers nothing to other replicas by design, and queue's Local is a `Memory` of its own, covered by Memory's tests.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `redisbroadcast`: the cluster scenario's wording, matching its requirement; a stated guarantee that a broadcast returns when its context ends, by deadline or cancellation, while Redis doesn't answer, which the connector meets today for a deadline only and meets for a cancellation after this change's fix.
- `amqpqueue`: a stated guarantee that a delivery settled after its receiver closed fails with the lease-lost error and the message is delivered again, which the connector already meets.

## Impact

- `redis/redisbroadcast`, `http/httpbroadcast`, `amqp/amqpqueue`: patch bumps for test-only changes in the first pull request; amqpqueue again in the second, test-only. No API change; no behaviour change but redisbroadcast's below.
- `redis/redisbroadcast` in the second pull request: a patch bump for a behaviour fix, its publish returning when a context with no deadline is cancelled; no API change.
- `queue`, `testing/broadcasttest`: patch bumps for test-only changes in the second pull request; no API or behaviour change.
- CI time: the RabbitMQ cluster and the Redis cluster each add containers to their module's full test run (estimated 30 to 60s each); the contract tests add a few seconds per module; `make sweep` is unaffected (`-short`).
- Two pull requests, the second after the first merges.
