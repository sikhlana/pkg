# redisbroadcast Specification Delta

## MODIFIED Requirements

### Requirement: Registered as the redis backend

The module SHALL register a broadcast backend named `redis`, for broadcast's `backend` to pick among the backends the app registers, configured from the `redis` section of broadcast's config, whose one `client` setting both halves connect with, at redisclient's default developer settings, so publishing and subscribing always reach the same Redis.

#### Scenario: Selected
- **WHEN** the module is listed and `backend` is `redis`
- **THEN** broadcasts travel over Redis

#### Scenario: Not selected
- **WHEN** the module is listed and `backend` is another backend's
- **THEN** no Redis client is built and no file is read

#### Scenario: The only backend
- **WHEN** the module is listed, no other broadcast backend is registered, and `backend` is unset
- **THEN** broadcasts travel over Redis

#### Scenario: The client runs at redisclient's defaults
- **WHEN** a half opens
- **THEN** its client uses redisclient's default timeouts and connection lifetimes, which the `redis.client` section holds no key for

### Requirement: Channels are namespaced by a required prefix

Each topic SHALL travel on the channel named by `channel_prefix`, a colon and the topic. A `channel_prefix` that is empty or holds anything other than letters, digits, `-`, `_` and `.` SHALL fail startup, reported under its key, when the backend is picked and used. Two services with different prefixes on one Redis SHALL NOT receive each other's messages.

#### Scenario: Two services on one Redis
- **WHEN** services with prefixes `orders` and `billing` both broadcast on `cache.evict` through one Redis
- **THEN** each service's replicas receive only their own service's messages

#### Scenario: No prefix
- **WHEN** `backend` is `redis`, the app broadcasts, and `channel_prefix` is empty
- **THEN** startup fails with a config problem under `broadcast.redis.channel_prefix`
