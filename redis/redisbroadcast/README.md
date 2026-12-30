# redis/redisbroadcast

A [broadcast](../../broadcast/README.md) backend that carries frames between a service's replicas over Redis pub/sub, on a single node, a Sentinel setup or a cluster. Each topic travels on a channel named by a required prefix and the topic, so services sharing one Redis never read each other's messages, and each replica subscribes to exactly the topics it has subscribers for.

## Configuration

The backend's section sits under redis in the app's broadcast section, beside broadcast's own keys, and is marked `validate:"-"` there. The backend validates it when one of its halves opens, and only when mode is redis, reporting each problem under redis., such as redis.channel_prefix: a staged section never fails startup until mode selects it.

| Field | Type | Description |
|-------|------|-------------|
| channel_prefix | string | Namespaces the service's channels: a topic travels on the channel prefix:topic. Required, and limited to letters, digits, -, _ and the dot, so no service's prefix and topic can make another's channel; anything else fails with ErrInvalidChannelPrefix. Give every service sharing a Redis its own. |
| client | redisclient.Config | The Redis client both halves connect with, so publishing and subscribing always reach the same Redis, at redisclient's default developer settings, so its timeouts and connection lifetimes are redisclient's defaults. See [redis/redisclient](../redisclient/README.md) for its fields; its problems are reported under redis.client. |

```yaml
broadcast:
  mode: redis
  redis:
    channel_prefix: orders
    client:
      addrs: [redis:6379]
      password: file:///var/run/secrets/redis/password
```

Upgrading to 0.3.0: the client section's connect_timeout, read_timeout, write_timeout, pool.conn_max_lifetime and pool.conn_max_idle_time, which redisclient 0.3.0 moved to its Settings, have no home here: both halves' clients run at redisclient's defaults. Remove them from config files, where they now fail startup as unknown keys unless the app allows unknown keys, and from the environment, such as `MY_SVC_BROADCAST_REDIS_CLIENT_READ_TIMEOUT`: a stale variable is ignored without a word. broadcast 0.5.0 registers no local backend, so with redisbroadcast the only backend listed an unset mode selects redis, and an app that also broadcasts within the process lists `broadcast.ProvideLocal()` and sets mode.

## Exported Members

| Name | Description |
|------|-------------|
| Config | The backend's section: ChannelPrefix and Client. |
| Config.Validate | Returns every problem, each under its key: a missing channel_prefix, an invalid one with ErrInvalidChannelPrefix, and the client's own problems, so one report lists every problem. |
| Module | Registers the backend, built by New, as redis for broadcast's mode to select, or for an unset mode to resolve to when it's the only backend registered. Takes Config and a redisclient.Provider from the graph. |
| Backend | The redis backend. Building it connects to nothing; each half validates the whole Config and builds its own client, at redisclient's default developer settings, when it opens. |
| New | Returns a Backend over its Params. |
| Params | New's input: Config and the redisclient.Provider each half builds its client through, at redisclient's default developer settings. |
| Backend.OpenPublisher | Validates the Config and builds the publishing client, named broadcast-publish. |
| Backend.OpenSubscriber | Validates the Config, builds the subscribing client, named broadcast-subscribe, and subscribes to one channel per topic, returning once Redis has confirmed every subscription. |
| ErrInvalidChannelPrefix | A channel_prefix holding a character other than a letter, a digit, -, _ or the dot. Reported under redis.channel_prefix. |

## Usage

### Standalone

Build the backend with redisclient's Provider and hand it to broadcast's constructors as their Backend:

```go
backend := redisbroadcast.New(redisbroadcast.Params{
	Config:   cfg.Broadcast.Redis,
	Provider: redisclient.NewProvider(redisclient.ProviderParams{Logger: logger}),
})
```

### With fx

List the module beside broadcast's and redisclient's, whose Provider it builds its clients through, and take its Config from the app's broadcast section:

```go
fx.Options(
	broadcast.Module,
	redisbroadcast.Module,
	redisclient.Module,
	fx.Provide(func(c AppConfig) broadcast.Config { return c.Broadcast.Config }),
	fx.Provide(func(c AppConfig) redisbroadcast.Config { return c.Broadcast.Redis }),
)
```

Each half builds its own client when it opens, with redisclient's tracing when the app has a TracerProvider, and closes it when it closes, so a command without broadcast's runner never opens a subscription. go-redis gives a subscription its own connection anyway.

#### Channels and topologies

The subscribe half subscribes with plain SUBSCRIBE to exactly one channel per subscribed topic, the heartbeat's included, and to no pattern, so a topic this replica doesn't handle never reaches its connection. Broadcasts go out with plain PUBLISH. That works on every topology redisclient supports: a cluster relays a message published on any node to subscribers on every node.

#### At most once, also across reconnects

When the subscription's connection drops, go-redis reconnects and resubscribes on its own. Messages published while it was down are lost, not replayed: Redis pub/sub keeps nothing for an absent subscriber, as broadcast's at-most-once contract allows. A replica's heartbeat check shows the outage when it lasts longer than the heartbeat timeout. go-redis also drops a message when the subscription's channel stays full for a minute, which broadcast's per-topic queues, dropping themselves when full, keep from happening.

A PUBLISH is sent once. When its connection fails before Redis answers, in a failover say, go-redis would send it again and every other replica could handle the message twice, so the broadcast fails instead. It may have reached the other replicas all the same, so broadcasting it again after an error can deliver it twice.
