# redisbroadcast Specification

## Purpose

Carries broadcast frames between a service's replicas over Redis pub/sub, on channels namespaced so that services sharing one Redis never read each other's messages.

## Requirements

### Requirement: Registered as the redis backend

The module SHALL register a broadcast backend named `redis`, for broadcast's `mode` to select among the backends the app registers, configured from the `redis` section of broadcast's config, whose one `client` setting both halves connect with, at redisclient's default developer settings, so publishing and subscribing always reach the same Redis.

#### Scenario: Selected
- **WHEN** the module is listed and `mode` is `redis`
- **THEN** broadcasts travel over Redis

#### Scenario: Not selected
- **WHEN** the module is listed and `mode` is another backend's
- **THEN** no Redis client is built and no file is read

#### Scenario: The only backend
- **WHEN** the module is listed, no other broadcast backend is registered, and `mode` is unset
- **THEN** broadcasts travel over Redis

#### Scenario: The client runs at redisclient's defaults
- **WHEN** a half opens
- **THEN** its client uses redisclient's default timeouts and connection lifetimes, which the `redis.client` section holds no key for

### Requirement: Channels are namespaced by a required prefix

Each topic SHALL travel on the channel named by `channel_prefix`, a colon and the topic. A `channel_prefix` that is empty or holds anything other than letters, digits, `-`, `_` and `.` SHALL fail startup, reported under its key, when the backend is selected. Two services with different prefixes on one Redis SHALL NOT receive each other's messages.

#### Scenario: Two services on one Redis
- **WHEN** services with prefixes `orders` and `billing` both broadcast on `cache.evict` through one Redis
- **THEN** each service's replicas receive only their own service's messages

#### Scenario: No prefix
- **WHEN** `mode` is `redis` and `channel_prefix` is empty
- **THEN** startup fails with a config problem under `redis.channel_prefix`

### Requirement: Subscribes to exactly the subscribed topics

The subscribe half SHALL subscribe to one channel per topic the app has subscribers for, the heartbeat's included, and to no pattern, and SHALL count as open only once Redis has confirmed the subscription.

#### Scenario: A topic nobody handles
- **WHEN** another replica broadcasts on a topic this replica has no subscriber for
- **THEN** this replica's Redis connection doesn't receive it

### Requirement: Works on a single node, a Sentinel setup or a cluster

The backend SHALL publish and subscribe with Redis's plain publish and subscribe commands on every topology redisclient supports, so a message published on any cluster node reaches subscribers on every node.

#### Scenario: A cluster
- **WHEN** one replica publishes through one node of a cluster and another replica is subscribed through a different node
- **THEN** the subscribed replica receives every message

#### Scenario: Clients in cluster mode
- **WHEN** two replicas' clients both target a cluster in cluster mode and one broadcasts
- **THEN** the other receives the message

### Requirement: Reconnects without replaying

When the subscription's connection drops, the backend SHALL resubscribe when it reconnects, and messages published while it was disconnected SHALL be lost, not replayed.

#### Scenario: A dropped connection
- **WHEN** a replica's subscription connection drops and reconnects, and a message was published in between
- **THEN** the replica receives messages published after it reconnects, and never the one in between

### Requirement: A broadcast returns when its context ends

A publish SHALL return an error once its context ends, by deadline or cancellation, even while Redis doesn't answer, so stopping the broadcaster never waits on an unresponsive Redis.

#### Scenario: Redis stops answering
- **WHEN** Redis stops answering commands and a broadcast's context reaches its deadline or is cancelled
- **THEN** the publish returns an error at once, without waiting for Redis
