# broadcast

Delivers messages on topics to every replica of a service, so replicas can keep in-process state such as caches and key sets in step. Delivery is best-effort and at most once, ordered per topic within a replica, and the same whatever carries it: a backend the operator selects by name moves opaque frames, and everything else, the sender's own subscribers included, is the core's.

## Configuration

broadcast's own keys sit in the app's broadcast section, beside one section per backend the app registers.

| Field | Type | Description |
|-------|------|-------------|
| mode | string | The name of the backend that carries broadcasts, among those the app registers with ProvideLocal or ProvideBackend, such as redis or http. Unset, it selects the only registered backend; with several registered it's required, failing startup with ErrChoiceRequired. A mode naming no registered backend fails startup with ErrUndeclared, and no registered backend at all with ErrNothingDeclared, each naming the registered backends. |

The queue size and the heartbeat's pace are the developer's Settings, the same in every environment:

| Field | Type | Description |
|-------|------|-------------|
| QueueSize | int | How many messages each topic queues awaiting its subscribers in a replica. A message arriving at a full queue is dropped and counted, and the first drop of each run logs. Zero means 100. |
| HeartbeatInterval | time.Duration | How often a receiving replica broadcasts its heartbeat, and how long each has to be sent before it's abandoned. Zero means 10s. |
| HeartbeatTimeout | time.Duration | How long the heartbeat check waits for a heartbeat before it fails. Must be longer than the interval, or building the Receiver fails with ErrHeartbeatTimeout. At two intervals or less, one abandoned heartbeat can count as an outage. Zero means three intervals. |

A negative setting fails building the Receiver, naming its field path, such as Settings.QueueSize.

The app's broadcast section embeds Config, squashed, and holds each backend's section under the backend's name, marked `validate:"-"`. A backend validates its own section when one of its halves opens, so a section the mode doesn't select is never checked, and an operator can stage the next backend's settings before switching mode:

```go
type BroadcastConfig struct {
	broadcast.Config `mapstructure:",squash"`

	Redis redisbroadcast.Config `mapstructure:"redis" validate:"-"`
	HTTP  httpbroadcast.Config  `mapstructure:"http" validate:"-"`
}
```

```yaml
broadcast:
  mode: redis
  redis:
    channel_prefix: orders
    client:
      addrs: [redis:6379]
```

Forgetting `validate:"-"` on a backend section makes configloader check it whatever the mode, so a staged, incomplete section fails startup.

Upgrading to 0.5.2: each heartbeat now has one interval to be sent. With httpbroadcast, upgrade it to 0.4.1 at the same time: a heartbeat's deadline now ends before the HTTP client's timeout, and httpbroadcast 0.4.0 neither counts nor logs a peer still hanging when a broadcast's deadline passes, so heartbeats would stop reporting a hung peer.

Upgrading to 0.5.0: Module no longer registers the local backend. List `broadcast.ProvideLocal()` wherever mode may be local, or startup fails with ErrNothingDeclared. mode is no longer required when the app registers one backend, and resolves to it. ErrUnknownMode is gone: an unknown mode fails with ErrUndeclared, and an unset one among several backends with ErrChoiceRequired. Backend names are now lowercase letters, digits, - and _, so a name with a capital or a dot fails startup with ErrInvalidName; topics keep their own rule. `queue_size`, `heartbeat_interval` and `heartbeat_timeout` are no longer operator config: set them in code, as Settings.QueueSize, Settings.HeartbeatInterval and Settings.HeartbeatTimeout through `broadcast.WithSettings`, and remove them from the config file, where they fail startup as unknown keys unless the app allows unknown keys, and from the environment, where a stale variable is ignored without a word. NewReceiver takes the Settings before its Params. Broadcast now refuses, with ErrUndeclared, a topic no subscriber in the app subscribes to, so a command that broadcasts must list the subscribers its peers have, as one graph for every command does.

## Exported Members

| Name | Description |
|------|-------------|
| Config | broadcast's operator config: mode. |
| Settings | The developer's queue size and heartbeat pace. Each unset field means its default. |
| Settings.QueueSize | How many messages each topic queues. Unset means DefaultQueueSize. |
| Settings.HeartbeatInterval | How often the heartbeat is sent, and how long each has to be sent before it's abandoned. Unset means DefaultHeartbeatInterval. |
| Settings.HeartbeatTimeout | How long the heartbeat check waits for a heartbeat. At two intervals or less, one abandoned heartbeat can count as an outage. Unset means DefaultHeartbeatTimeoutIntervals intervals. |
| Settings.Validate | Returns ErrHeartbeatTimeout, under HeartbeatTimeout, when the resolved timeout isn't longer than the resolved interval. NewReceiver calls it. |
| WithSettings | Supplies the app's Settings to Module. |
| AsSettings | Annotates a Settings value for fx.Supply, or a constructor returning one first for fx.Provide, to provide the app's Settings. Panics on anything else, such as a constructor returning a pointer. |
| DefaultQueueSize | 100, the queue size when Settings.QueueSize is zero. |
| DefaultHeartbeatInterval | 10s, the heartbeat interval when Settings.HeartbeatInterval is zero. |
| DefaultHeartbeatTimeoutIntervals | 3, how many intervals make the heartbeat timeout when Settings.HeartbeatTimeout is zero. |
| Module | Provides one Broadcaster, as itself and as Sender, and one Receiver built with the app's Settings, over the backend Config.Mode selects among the registered ones, registering none itself. Takes Config from the graph. Fails startup with ErrNothingDeclared, ErrChoiceRequired, ErrUndeclared or ErrDuplicateBackend for a mode that selects no single backend. |
| ProvideLocal | Registers a Local as the backend named local, for mode to select. With no other backend registered, an unset mode selects it. |
| ProvideRunner | Opts a command in to receiving, as the kernelrun runner DefaultRunnerName: opens the backend's subscribe half while the app starts, serves it until the runner's context ends, and closes it when the app stops. |
| DefaultRunnerName | broadcast, the runner name ProvideRunner registers. |
| Sender | The interface consumers inject to broadcast, which Broadcaster and broadcasttest's spy implement. |
| Sender.Broadcast | Sends a value on a topic to every replica. |
| Broadcaster | Sends values on topics through the selected backend. Safe for concurrent use. |
| NewBroadcaster | Returns a Broadcaster that opens the backend's publish half when the app starts and closes it when the app stops, and draws the process's origin. Fails when the codec chain can't be built. |
| BroadcasterParams | NewBroadcaster's input: Lifecycle, Config, the selected Backend, the Receiver for local copies and the subscribed topics (nil sends no copies and refuses every topic), the Codecs group, and optional TracerProvider, MeterProvider and Propagator. |
| Broadcaster.Broadcast | Encodes a value through the codec chain and sends it on a topic. A nil error means the backend accepted it. Once it has, the process's own subscribers get it too while the receiver serves. Fails with ErrInvalidTopic or ErrReservedTopic, then with ErrUndeclared for a topic no subscriber in the app subscribes to, sending nothing; with ErrEncodeFailed, ErrNotStarted or the backend's error, and makes no local copy when it fails. |
| Receiver | Hands each message the backend delivers to every subscriber of its topic, one message at a time per topic. Building it opens nothing. |
| NewReceiver | Returns a Receiver for its subscribers, sized and paced by the Settings it takes before its Params. Checks the Settings, failing with an error naming each problem's field path, ErrHeartbeatTimeout among them. Fails with ErrInvalidTopic or ErrReservedTopic for a subscriber's topic, or when the codec chain can't be built. |
| ReceiverParams | NewReceiver's input: Config, the selected Backend, the Subscribers and Codecs groups, and optional Logger, TracerProvider, MeterProvider and Propagator. |
| Receiver.Start | Opens the backend's subscribe half for the subscribed topics and the heartbeat's. ProvideRunner calls it while the app starts. |
| Receiver.Serve | Serves the subscription Start opened until its context ends, handing messages to subscribers and sending the heartbeat through the Broadcaster built over the Receiver. Drops the messages still queued when it returns, so a later Serve starts empty. Fails with ErrNotServing before Start. ProvideRunner runs it. |
| Receiver.Stop | Closes the subscribe half once Serve has returned. ProvideRunner calls it when the app stops. |
| Receiver.Check | A check that fails with ErrNotServing until the runner serves the subscription, and whenever it stops serving. |
| Receiver.HeartbeatCheck | A check that fails with ErrNotServing while the receiver doesn't serve, and with ErrNoHeartbeat when no heartbeat arrived through the backend within the timeout. Passes while serving under the local backend. Not in readiness unless the app adds it. |
| Subscriber | A handler for one topic, decoding each message into its own type. |
| NewSubscriber | Returns a Subscriber of a topic that decodes each message into a new T, or the type T points to, and calls a handler with it. |
| SubscriberOption | An optional behaviour of a subscriber. |
| SkipSelf | Makes a subscriber skip messages its own process broadcast. |
| ProvideSubscriber | Registers the handler a constructor builds from the graph as a subscriber of a topic. |
| SubscriberGroup | The fx group tag subscribers are registered in. |
| Local | The backend ProvideLocal registers as local, for a single replica: its publish half sends nowhere and its subscribe half receives nothing, so the process's own subscribers still run through the local copy. Both halves of itself, and directly constructible. |
| Local.OpenPublisher | Returns a publish half that discards every frame. |
| Local.OpenSubscriber | Returns a subscribe half that receives nothing. |
| Local.Publish | Discards the frame. |
| Local.Serve | Waits for its context to end, delivering nothing. |
| Local.Close | Does nothing. |
| Backend | Carries frames between replicas, through a publish half and a subscribe half that open separately. Building one opens nothing. |
| Backend.OpenPublisher | Opens the publish half. An error fails startup. |
| Backend.OpenSubscriber | Opens the subscribe half for the subscribed topics and the heartbeat's, returning once it can serve. An error fails startup. |
| Publisher | A backend's open publish half. |
| Publisher.Publish | Sends a frame on a topic to every replica. A nil error means the backend accepted it. Must return when its context ends, since a heartbeat's ends after one interval so the next goes out on time, and stopping the Broadcaster waits for publishes in flight. |
| Publisher.Close | Releases what OpenPublisher acquired. |
| Subscription | A backend's open subscribe half. |
| Subscription.Serve | Hands every frame received to deliver until its context ends. deliver returns quickly and may be called from any goroutine. |
| Subscription.Close | Releases what OpenSubscriber acquired. |
| ProvideBackend | Registers the backend a constructor builds from the graph under a name of lowercase letters, digits, - and _, for mode to select. Takes fx annotations for the constructor's inputs and hooks, such as fx.ParamTags; one that converts or tags the result fails startup. |
| BackendGroup | The fx group tag backends are registered in. |
| ProvideCodec | Adds the codec a constructor builds from the graph to the broadcast codec chain. |
| CodecGroup | The fx group tag codecs join the broadcast codec chain through. JSON is always in the chain. |
| ErrNothingDeclared | No backend registered, whatever mode says. Names the module. fxwiring's sentinel, re-exported. |
| ErrChoiceRequired | mode unset while several backends are registered. Names the registered backends. fxwiring's sentinel, re-exported. |
| ErrUndeclared | mode naming no registered backend, carrying the mode and the registered backends, or a broadcast on a topic no subscriber in the app subscribes to, carrying the topic. fxwiring's sentinel, re-exported. |
| ErrDuplicateBackend | Two backends registered under one name. Carries the name. |
| ErrInvalidName | A backend name that is empty or holds a character other than a lowercase letter, a digit, - or _. Carries the name. fxwiring's sentinel, re-exported. |
| ErrInvalidTopic | A topic that is empty or holds a character other than a letter, a digit, -, _ or the dot. Carries the topic. |
| ErrReservedTopic | A topic starting broadcast., which the module keeps for its own use. Carries the topic. |
| ErrUnreadableCodec | A codec in the chain writes a media type no codec in the chain claims. Carries the codec, named as written rather than as the Ordered wrapping it, and the media type. |
| ErrHeartbeatTimeout | The resolved heartbeat timeout isn't longer than the resolved interval. Carries both. |
| ErrNotStarted | A broadcast while the publish half isn't open. |
| ErrNotServing | The Receiver's checks while its subscription isn't serving, and Receiver.Serve before Receiver.Start. |
| ErrNoHeartbeat | The heartbeat check when no heartbeat arrived within the timeout. Carries how long ago the last one did. |
| ErrNoDecoder | A subscriber's failure when no codec decodes the message's media type into its type. Logged and counted. |
| ErrInvalidJSON | A subscriber's failure when a JSON or +json body fails to decode: broken JSON; through the standard JSON or protojson codec, a value followed by anything but whitespace; or valid JSON the target can't take, such as the wrong shape or an error from the type's own UnmarshalJSON. A +json codec decides its own strictness about what follows the value. Carries the codec's error. Logged and counted. |
| ErrSubscriberPanic | A subscriber's failure when its handler, or decoding its copy, panicked. Recovered, logged with its stack and counted, and the topic's other subscribers still run. Carries the panic value. |
| ErrEncodeFailed | Broadcaster.Broadcast's failure when the chosen codec can't encode the value. Recorded as a failed send. Carries the value's type and the codec's error. |
| framepb.Frame | The protobuf frame every message travels in: topic, origin, content type, metadata and body. |

## Usage

### Standalone

Config's mode only labels the telemetry when the constructors are called by hand, and tells the Receiver whether the backend is local. NewReceiver checks its Settings.

```go
cfg := broadcast.Config{Mode: "local"}
```

A Broadcaster sends only on topics its Receiver's subscribers subscribe to, so even a process that only broadcasts builds a Receiver with the subscribers its peers have, and never serves it. A lifecycle opens the publish half. Local, the backend the local mode selects, keeps everything in the process; any other Backend, such as one a backend module's constructor returns, goes in its place.

```go
receiver, err := broadcast.NewReceiver(broadcast.Settings{}, broadcast.ReceiverParams{
	Config:      cfg,
	Backend:     broadcast.Local{},
	Subscribers: []broadcast.Subscriber{broadcast.NewSubscriber("cache.evict", evict)},
})
if err != nil {
	return err
}

b, err := broadcast.NewBroadcaster(broadcast.BroadcasterParams{
	Lifecycle: lc,
	Config:    cfg,
	Backend:   broadcast.Local{},
	Receiver:  receiver,
})
if err != nil {
	return err
}

if err := lc.Start(ctx); err != nil {
	return err
}

defer lc.Stop(context.WithoutCancel(ctx))

err = b.Broadcast(ctx, "cache.evict", key)
```

`lc` is an `fx.Lifecycle` you start and stop yourself: starting it opens the backend's publish half, and stopping it closes it once the publishes in flight have returned. In a test, pass `fxtest.NewLifecycle(t)`. fxtest is for tests only, so outside one pass your own: fx.Lifecycle is just `Append(fx.Hook)`, so a type that keeps the hooks it's given, runs each OnStart in order to start and each OnStop in reverse to stop, will do.

To receive too, as a second bus beside the app's does, the Broadcaster binds the process's origin and heartbeat to the Receiver handed to it. Then do what ProvideRunner does: Start opens the subscribe half, Serve serves it until its context ends, and Stop closes it once Serve has returned.

```go
receiver, err := broadcast.NewReceiver(broadcast.Settings{QueueSize: 500}, broadcast.ReceiverParams{
	Config:      cfg,
	Backend:     broadcast.Local{},
	Subscribers: []broadcast.Subscriber{broadcast.NewSubscriber("cache.evict", evict)},
})
if err != nil {
	return err
}

b, err := broadcast.NewBroadcaster(broadcast.BroadcasterParams{
	Lifecycle: lc,
	Config:    cfg,
	Backend:   broadcast.Local{},
	Receiver:  receiver,
})
if err != nil {
	return err
}

if err := lc.Start(ctx); err != nil {
	return err
}

if err := receiver.Start(ctx); err != nil {
	return errors.Join(err, lc.Stop(context.WithoutCancel(ctx)))
}

serveCtx, cancel := context.WithCancel(ctx)
served := make(chan error, 1)

go func() { served <- receiver.Serve(serveCtx) }()

// ... broadcast with b until it's time to stop, then:

cancel()

stopCtx := context.WithoutCancel(ctx)
serveErr := <-served

if errors.Is(serveErr, context.Canceled) {
	serveErr = nil
}

return errors.Join(serveErr, receiver.Stop(stopCtx), lc.Stop(stopCtx))
```

### With fx

List the Module, the backends and the subscribers everywhere, and the runner only in the commands that receive. Take Config from the app's config, and give Settings only to change a default:

```go
fx.Options(
	broadcast.Module,
	redisbroadcast.Module,
	broadcast.WithSettings(broadcast.Settings{QueueSize: 500}),
	fx.Provide(func(c AppConfig) broadcast.Config { return c.Broadcast.Config }),
	fx.Provide(func(c AppConfig) redisbroadcast.Config { return c.Broadcast.Redis }),
)

// In the serve command only:
broadcast.ProvideRunner()
```

A command without the runner still broadcasts, but opens no subscription and calls no subscriber, its own included. Its subscribers still count as subscribing, so it may broadcast on their topics.

#### The local backend

A service that runs one replica, or a command-line tool, lists the local backend in place of a backend module: nothing leaves the process, and in a command that also lists the runner, every broadcast reaches the process's own subscribers. With no other backend registered, mode needs no config and resolves to local:

```go
fx.Options(
	broadcast.Module,
	broadcast.ProvideLocal(),
	fx.Provide(func(c AppConfig) broadcast.Config { return c.Broadcast }),
)

// In each command whose subscribers should be called:
broadcast.ProvideRunner()
```

As with any backend, a command without the runner calls no subscriber, its own included; with only the local backend, its broadcasts then reach nobody. Listed beside a backend module, ProvideLocal makes local one more backend the operator may select, and with several registered, mode is required. Module never registers it on its own.

#### Broadcasting

Inject Sender, so a test can swap in broadcasttest's spy:

```go
func NewCache(s broadcast.Sender) *Cache { return &Cache{sender: s} }

func (c *Cache) Evict(ctx context.Context, key string) error {
	c.drop(key)

	return c.sender.Broadcast(ctx, "cache.evict", key)
}
```

Topics are letters, digits, -, _ and the dot; topics starting broadcast. are reserved. A topic must have a subscriber in the app, one that skips its own process's messages included, or Broadcast fails with ErrUndeclared and sends nothing, so a misspelt topic fails at its first broadcast rather than reaching nobody. A nil error means the backend accepted the message, not that every replica got it: a replica that wasn't connected, a lost message or a full queue loses it for good.

#### Subscribing

A subscriber's constructor takes what it needs from the graph and returns its handler. Several modules may subscribe to one topic, each decoding into its own type:

```go
broadcast.ProvideSubscriber[string]("cache.evict", func(c *Cache) func(context.Context, string) error {
	return func(_ context.Context, key string) error {
		c.drop(key)

		return nil
	}
})
```

By default a replica's subscribers run for its own broadcasts too, once, whatever the backend does with the sender's copy: the core hands the sender's subscribers a local copy after the backend accepts the message, and drops the copy a backend echoes back. A subscriber whose process already acted before broadcasting, as Evict above does, opts out with broadcast.SkipSelf(). A copy every subscriber of its topic skips is neither queued nor counted, so it never takes the place of a peer's message.

A topic's subscribers are called one message at a time, in the order the replica received the messages; each topic has its own queue and worker, so a slow topic doesn't hold up another, but fills its own queue and drops. A handler's error or panic, or a message no codec decodes into its type, is counted; it never reaches the sender and doesn't stop the topic's other subscribers. Logs stay quiet under load: a subscriber's first failure logs at Warn, naming the topic and the type the subscriber decodes into, with the stack when it panicked, and its next success ends the episode, the first drop from a full queue logs until the topic next queues a message, and the first undecodable frame logs until a frame decodes again. The counters carry the volume.

#### Codecs

The chain always holds the standard JSON codec, so plain structs travel as JSON. Add protobuf to send proto messages in their binary encoding, and subscribe with the message's pointer type:

```go
broadcast.ProvideCodec(func() codec.Codec { return protobuf.Codec{} }),
broadcast.ProvideCodec(func() codec.Codec { return protobuf.JSONCodec{} }),
```

Every replica needs the codecs its peers encode with. A codec that writes a media type no codec in the chain claims fails startup with ErrUnreadableCodec. A JSON body decoded by the protojson or standard JSON codec must hold exactly one value; a +json codec decides its own strictness about what follows the value.

#### Checks

Receiver.Check fails until the runner serves the subscription; add it to readiness so a replica isn't ready before it receives. Receiver.HeartbeatCheck fails when the backend stopped carrying messages: every receiving replica broadcasts a heartbeat each interval and counts its own echo and its peers'. A heartbeat not sent within an interval is abandoned, so a backend that hangs delays neither the next one nor the report of an outage. The check is left out of readiness on purpose: one Redis or network outage would take every replica out of rotation at once, turning a best-effort side channel into a service outage. Missed heartbeats are logged at Warn once per outage and counted, for alerting. An app that prefers to gate readiness on the transport adds it:

```go
httphealth.ProvideCheck("broadcast", func(r *broadcast.Receiver) httphealth.CheckFunc { return r.Check() })
httphealth.ProvideCheck("broadcast-heartbeat", func(r *broadcast.Receiver) httphealth.CheckFunc {
	return r.HeartbeatCheck()
})
```

#### Instrumentation

With a trace.TracerProvider, metric.MeterProvider or propagation.TextMapPropagator in the graph, each broadcast records a producer span, publish <topic>, whose context travels in the frame's metadata, and each subscriber call a consumer span, process <topic>, parented on it. Metrics follow OpenTelemetry's messaging conventions, labelled with messaging.system broadcast.<mode> and the topic as messaging.destination.name, or invalid for a broadcast on a topic no subscriber has: messaging.client.sent.messages, messaging.client.consumed.messages and messaging.process.duration, with error.type on failed sends and calls (not_started, undeclared, encode_failed, no_decoder, invalid_json or subscriber_panic for broadcast's own failures, and OpenTelemetry's reading of the error's type for a backend's or handler's), plus broadcast.dropped.messages, with broadcast.drop.reason queue_full, undecodable_frame, or not_serving for a broadcast's local copy that a subscriber would have taken while the receiver doesn't serve, and broadcast.heartbeat.missed. Without them nothing is recorded, and OpenTelemetry's globals are never read.

#### Writing a backend

A backend carries each frame's bytes unchanged beside its topic; framing, origins, ordering, queues and codecs are the core's. Register it under a name for mode to select, taking its config and any Providers from the graph:

```go
broadcast.ProvideBackend("nats", func(cfg natsbroadcast.Config) broadcast.Backend {
	return &natsBackend{cfg: cfg}
})
```

Every registered backend is built, so its constructor only keeps its inputs. OpenPublisher and OpenSubscriber do the work, building clients, reading files and binding ports, and validate the backend's section, reporting each problem under the backend's name (nats.url). OpenSubscriber returns once the subscription can serve; Serve hands each frame to deliver, which returns quickly, until its context ends.

## Test Helpers

[testing/broadcasttest](../testing/broadcasttest/README.md) holds two doubles. Spy is a Sender that records what the code under test broadcasts and fails broadcasts on demand; swap it in with fx.Decorate. Hub is an in-memory transport whose backend, registered with ProvideBackend and selected by mode, links several apps in one test as replicas through this module's real core, the drop of a sender's own echo included.

```go
spy := &broadcasttest.Spy{}

fx.Decorate(func(broadcast.Sender) broadcast.Sender { return spy })
```

```go
hub := broadcasttest.NewHub()

broadcast.ProvideBackend("memory", hub.Backend) // with broadcast.Config{Mode: "memory"}
```
