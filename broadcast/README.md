# broadcast

Delivers messages on topics to every replica of a service, so replicas can keep in-process state such as caches and key sets in step. Delivery is best-effort and at most once, ordered per topic within a replica, and the same whatever carries it: a backend the operator picks by name moves opaque frames, and everything else, the sender's own subscribers included, is the core's.

## Configuration

broadcast's own keys sit in the app's broadcast section, beside one section per backend the app registers.

| Field | Type | Description |
|-------|------|-------------|
| backend | string | The backend that carries broadcasts, among those the app lists: local, or the name of a backend module such as redis or http. Unset, it's the only one listed; with several, it's required, and startup fails with ErrChoiceRequired. A name the app doesn't list fails startup with ErrUndeclared, and an app that lists no backend with ErrNothingDeclared, each naming the key and the listed backends. |

The queue size and the heartbeat's pace are the developer's Settings, the same in every environment:

| Field | Type | Description |
|-------|------|-------------|
| QueueSize | int | How many messages each topic queues awaiting its subscribers in a replica. A message arriving at a full queue is dropped and counted, and the first drop of each run logs. Zero means 100. |
| HeartbeatInterval | time.Duration | How often a receiving replica broadcasts its heartbeat, and how long each has to be sent before it's abandoned. Zero means 10s. |
| HeartbeatTimeout | time.Duration | How long the heartbeat check waits for a heartbeat before it fails. Must be longer than the interval, or building the Receiver fails with ErrHeartbeatTimeout. At two intervals or less, one abandoned heartbeat can count as an outage. Zero means three intervals. |

A negative setting fails building the Receiver, naming its field path, such as Settings.QueueSize.

The app names the sections its backends take in a struct of its own, `broadcast.Config`'s type parameter, one field per backend, tagged with the backend's name and marked `validate:"-"`:

```go
type BroadcastBackends struct {
	Redis redisbroadcast.Config `mapstructure:"redis" validate:"-"`
	HTTP  httpbroadcast.Config  `mapstructure:"http" validate:"-"`
}

type AppConfig struct {
	Broadcast broadcast.Config[BroadcastBackends] `mapstructure:"broadcast"`
}
```

```yaml
broadcast:
  backend: redis
  redis:
    channel_prefix: orders
    client:
      addrs: [redis:6379]
```

Only the picked backend's section is checked, once something uses the Broadcaster or the Receiver, and a problem there fails startup under its full key, such as `broadcast.redis.channel_prefix`. So an operator can stage the next backend's settings before switching, and environments can differ by `backend` alone. Forgetting `validate:"-"` on a section makes configloader check it whichever backend is picked. A section for a backend the app doesn't list fails startup with ErrUndeclared, in every command. An app that lists one backend, one that takes no section, needs no config at all.

Upgrading to 0.5.2: each heartbeat now has one interval to be sent. With httpbroadcast, upgrade it to 0.4.1 at the same time: a heartbeat's deadline now ends before the HTTP client's timeout, and httpbroadcast 0.4.0 neither counts nor logs a peer still hanging when a broadcast's deadline passes, so heartbeats would stop reporting a hung peer.

## Exported Members

| Name | Description |
|------|-------------|
| Config | broadcast's operator config, over the app's struct of backend sections: the backend it picks, and the sections. |
| ProvideConfig | Gives Module the app's Config from a constructor taking anything fx can supply. A constructor returning anything else, such as a struct that embeds a Config, or a Config whose sections aren't a struct, fails startup with ErrInvalidBuild, and so does one whose own inputs are missing, with fx's error. Without it, the config is empty. |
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
| Module | Provides one Broadcaster, as itself and as Sender, and one Receiver built with the app's Settings, both over the one backend the app's Config picks among those it lists, registering none itself. In every command, as the app is built, checks the app's backend sections against the listed backends and resolves the backend. Builds it once something injects the Broadcaster or the Receiver. |
| ProvideLocal | Registers Local as the backend local. |
| ProvideRunner | Opts a command in to receiving, as the kernelrun runner DefaultRunnerName: opens the backend's subscribe half while the app starts, serves it until the runner's context ends, and closes it when the app stops. |
| DefaultRunnerName | broadcast, the runner name ProvideRunner registers. |
| Sender | The interface consumers inject to broadcast, which Broadcaster and broadcasttest's spy implement. |
| Sender.Broadcast | Sends a value on a topic to every replica. |
| Broadcaster | Sends values on topics through its backend. Safe for concurrent use. |
| NewBroadcaster | Returns a Broadcaster that opens the backend's publish half when the app starts and closes it when the app stops, and draws the process's origin. Fails when the codec chain can't be built. |
| BroadcasterParams | NewBroadcaster's input: Lifecycle, the Backend with its name, the Receiver for local copies and the subscribed topics (nil sends no copies and refuses every topic), the Codecs group, and optional TracerProvider, MeterProvider and Propagator. |
| Broadcaster.Broadcast | Encodes a value through the codec chain and sends it on a topic. A nil error means the backend accepted it. Once it has, the process's own subscribers get it too while the receiver serves. Fails with ErrInvalidTopic or ErrReservedTopic, then with ErrUndeclared for a topic no subscriber in the app subscribes to, sending nothing; with ErrEncodeFailed, ErrNotStarted or the backend's error, and makes no local copy when it fails. |
| Receiver | Hands each message the backend delivers to every subscriber of its topic, one message at a time per topic. Building it opens nothing. |
| NewReceiver | Returns a Receiver for its subscribers, sized and paced by the Settings it takes before its Params. Checks the Settings, failing with an error naming each problem's field path, ErrHeartbeatTimeout among them. Fails with ErrInvalidTopic or ErrReservedTopic for a subscriber's topic, or when the codec chain can't be built. |
| ReceiverParams | NewReceiver's input: the Backend with its name, the Subscribers and Codecs groups, and optional Logger, TracerProvider, MeterProvider and Propagator. |
| Receiver.Start | Opens the backend's subscribe half for the subscribed topics and the heartbeat's. ProvideRunner calls it while the app starts. |
| Receiver.Serve | Serves the subscription Start opened until its context ends, handing messages to subscribers and sending the heartbeat through the Broadcaster built over the Receiver. Drops the messages still queued when it returns, so a later Serve starts empty. Fails with ErrNotServing before Start. ProvideRunner runs it. |
| Receiver.Stop | Closes the subscribe half once Serve has returned. ProvideRunner calls it when the app stops. |
| Receiver.Check | A check that fails with ErrNotServing until the runner serves the subscription, and whenever it stops serving. |
| Receiver.HeartbeatCheck | A check that fails with ErrNotServing while the receiver doesn't serve, and with ErrNoHeartbeat when no heartbeat arrived through the backend within the timeout. Passes while serving on the local backend. Not in readiness unless the app adds it. |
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
| NamedBackend | A backend and the name it's registered under, which a Broadcaster and a Receiver take. |
| NamedBackend.Name | Labels spans and metrics, as broadcast.name. A Receiver needs no heartbeat on one named local. |
| NamedBackend.Backend | The backend itself, built and not opened. |
| Backend | Carries frames between replicas, through a publish half and a subscribe half that open separately. Building one opens nothing. |
| Backend.OpenPublisher | Opens the publish half. An error fails startup. |
| Backend.OpenSubscriber | Opens the subscribe half for the subscribed topics and the heartbeat's, returning once it can serve. An error fails startup. |
| Publisher | A backend's open publish half. |
| Publisher.Publish | Sends a frame on a topic to every replica. A nil error means the backend accepted it. Must return when its context ends, since a heartbeat's ends after one interval so the next goes out on time, and stopping the Broadcaster waits for publishes in flight. |
| Publisher.Close | Releases what OpenPublisher acquired. |
| Subscription | A backend's open subscribe half. |
| Subscription.Serve | Hands every frame received to deliver until its context ends. deliver returns quickly and may be called from any goroutine. |
| Subscription.Close | Releases what OpenSubscriber acquired. |
| ProvideBackend | Registers a backend under a name of lowercase letters, digits, - and _. The constructor takes anything fx can supply and returns a factory: a func taking the backend's section and returning the backend, optionally followed by an error, which checks the section and opens nothing. It runs once, only when the backend is picked and something uses the Broadcaster or the Receiver. Takes fx annotations for the constructor's inputs; one that tags the result fails startup. |
| ProvideCodec | Adds the codec a constructor builds from the graph to the broadcast codec chain. |
| CodecGroup | The fx group tag codecs join the broadcast codec chain through. JSON is always in the chain. |
| ErrNothingDeclared | No backend registered, whatever backend says. Names the module. fxwiring's sentinel, re-exported. |
| ErrChoiceRequired | backend unset while several backends are registered. Names the key and the registered backends. fxwiring's sentinel, re-exported. |
| ErrUndeclared | backend, or a field of the app's backend sections, naming no registered backend, or a broadcast on a topic no subscriber in the app subscribes to. Names the key, field or topic. fxwiring's sentinel, re-exported. |
| ErrInvalidBuild | A backend constructor that doesn't return a factory of a Backend, a config constructor that doesn't return a Config, or a section of another type than its backend's. Names the types. fxwiring's sentinel, re-exported. |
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

The constructors take a backend with a name, which labels the telemetry. NewReceiver checks its Settings.

```go
backend := broadcast.NamedBackend{Name: "local", Backend: broadcast.Local{}}
```

A Broadcaster sends only on topics its Receiver's subscribers subscribe to, so even a process that only broadcasts builds a Receiver with the subscribers its peers have, and never serves it. A lifecycle opens the publish half. Local keeps everything in the process; any other Backend, such as one a backend module's constructor returns, goes in its place.

```go
receiver, err := broadcast.NewReceiver(broadcast.Settings{}, broadcast.ReceiverParams{
	Backend:     backend,
	Subscribers: []broadcast.Subscriber{broadcast.NewSubscriber("cache.evict", evict)},
})
if err != nil {
	return err
}

b, err := broadcast.NewBroadcaster(broadcast.BroadcasterParams{
	Lifecycle: lc,
	Backend:   backend,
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
	Backend:     backend,
	Subscribers: []broadcast.Subscriber{broadcast.NewSubscriber("cache.evict", evict)},
})
if err != nil {
	return err
}

b, err := broadcast.NewBroadcaster(broadcast.BroadcasterParams{
	Lifecycle: lc,
	Backend:   backend,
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

List the Module, the backends and the subscribers everywhere, and the runner only in the commands that receive. Hand over the broadcast section whole, and give Settings only to change a default:

```go
fx.Options(
	broadcast.Module,
	broadcast.ProvideConfig(func(c AppConfig) broadcast.Config[BroadcastBackends] { return c.Broadcast }),
	redisbroadcast.Module,
	httpbroadcast.Module,
	broadcast.WithSettings(broadcast.Settings{QueueSize: 500}),
)

// In the serve command only:
broadcast.ProvideRunner()
```

A command without the runner still broadcasts, but opens no subscription and calls no subscriber, its own included. Its subscribers still count as subscribing, so it may broadcast on their topics.

#### The local backend

A service that runs one replica, or a command-line tool, lists the local backend in place of a backend module: nothing leaves the process, and in a command that also lists the runner, every broadcast reaches the process's own subscribers. With no other backend listed, it needs no config:

```go
fx.Options(
	broadcast.Module,
	broadcast.ProvideLocal(),
)

// In each command whose subscribers should be called:
broadcast.ProvideRunner()
```

As with any backend, a command without the runner calls no subscriber, its own included; with only the local backend, its broadcasts then reach nobody. Listed beside a backend module, ProvideLocal makes local one more backend the operator may pick, and with several listed, backend is required. Module never registers it on its own.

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

With a trace.TracerProvider, metric.MeterProvider or propagation.TextMapPropagator in the graph, each broadcast records a producer span, publish <topic>, whose context travels in the frame's metadata, and each subscriber call a consumer span, process <topic>, parented on it. Metrics follow OpenTelemetry's messaging conventions, labelled with messaging.system broadcast.<backend> and the topic as messaging.destination.name, or invalid for a broadcast on a topic no subscriber has: messaging.client.sent.messages, messaging.client.consumed.messages and messaging.process.duration, with error.type on failed sends and calls (not_started, undeclared, encode_failed, no_decoder, invalid_json or subscriber_panic for broadcast's own failures, and OpenTelemetry's reading of the error's type for a backend's or handler's), plus broadcast.dropped.messages, with broadcast.drop.reason queue_full, undecodable_frame, or not_serving for a broadcast's local copy that a subscriber would have taken while the receiver doesn't serve, and broadcast.heartbeat.missed. Without them nothing is recorded, and OpenTelemetry's globals are never read.

#### Writing a backend

A backend carries each frame's bytes unchanged beside its topic; framing, origins, ordering, queues and codecs are the core's. Register it under a name with a constructor that takes what it needs from the graph and returns its factory, which builds the backend from its section:

```go
broadcast.ProvideBackend("nats", func(logger *slog.Logger) func(natsbroadcast.Config) (broadcast.Backend, error) {
	return func(cfg natsbroadcast.Config) (broadcast.Backend, error) {
		if err := configvalidator.Validate(&cfg); err != nil {
			return nil, err
		}

		return &natsBackend{cfg: cfg, logger: logger}, nil
	}
})
```

The factory runs once, only when the operator picks the backend and something broadcasts or receives. It checks its section and returns what configvalidator reports as it is, so broadcast can put each problem under its full key (broadcast.nats.url), and it opens nothing. OpenPublisher and OpenSubscriber do the work, building clients, reading files and binding ports. OpenSubscriber returns once the subscription can serve; Serve hands each frame to deliver, which returns quickly, until its context ends.

## Test Helpers

[testing/broadcasttest](../testing/broadcasttest/README.md) holds two doubles. Spy is a Sender that records what the code under test broadcasts and fails broadcasts on demand; swap it in with fx.Decorate. Hub is an in-memory transport whose backend, registered with ProvideBackend, links several apps in one test as replicas through this module's real core, the drop of a sender's own echo included.

```go
spy := &broadcasttest.Spy{}

fx.Decorate(func(broadcast.Sender) broadcast.Sender { return spy })
```

```go
hub := broadcasttest.NewHub()

broadcast.ProvideBackend("hub", hub.Factory) // picked by backend: hub, or by being the only one listed
```
