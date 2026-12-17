# testing/broadcasttest

Test doubles for code that uses [broadcast](../../broadcast/README.md): a spy that records what the code under test broadcasts, and an in-memory hub that links several apps in one test as replicas of one service, through broadcast's real core and without Redis or HTTP.

## Configuration

None. The doubles take no settings: an app on a hub selects its backend with broadcast's own mode, as production does.

## Exported Members

| Name | Description |
|------|-------------|
| Spy | A broadcast.Sender that records every broadcast's topic and value, in order, and fails each with the error SetError set until it's cleared. The zero Spy records and succeeds. Takes any topic, subscribed or not. Safe for concurrent use. |
| Spy.Broadcast | Records the topic and value, and returns the error SetError set, if any. A failed broadcast is recorded too. |
| Spy.Calls | Every broadcast recorded so far, in order. |
| Spy.SetError | Makes every later broadcast fail with an error; nil clears it. |
| Call | One recorded broadcast: Topic and Value. |
| Hub | An in-memory transport whose backends all reach each other, so apps that register one act as replicas. Delivers each frame, before Publish returns, to every subscription on its topic, the sender's own included, so the core's echo drop runs. Safe for concurrent use. |
| NewHub | Returns an empty Hub. |
| Hub.Backend | Returns a backend on the Hub, for broadcast.ProvideBackend. |

## Usage

### Standalone

Hand the Spy to the code under test wherever it takes a broadcast.Sender, then read what it broadcast:

```go
spy := &broadcasttest.Spy{}
cache := NewCache(spy)

require.NoError(t, cache.Evict(t.Context(), "a"))
assert.Equal(t, []broadcasttest.Call{{Topic: "cache.evict", Value: "a"}}, spy.Calls())
```

To test how the code handles a broadcast that fails, set an error first; broadcasts fail with it, and are still recorded, until SetError(nil):

```go
spy.SetError(errors.New("redis down"))
```

### With fx

Swap the Spy in for the app's broadcaster with fx.Decorate, keeping the rest of the app's wiring. broadcast.Module still selects a backend while the app is built, so the app lists one, such as broadcast.ProvideLocal():

```go
spy := &broadcasttest.Spy{}

app := fxtest.New(t,
	broadcast.Module,
	broadcast.ProvideLocal(),
	fx.Supply(broadcast.Config{}),
	cacheModule,
	fx.Decorate(func(broadcast.Sender) broadcast.Sender { return spy }),
)
```

**The Spy takes unsubscribed topics.** It records a broadcast on any topic, so it doesn't catch one no subscriber in the app subscribes to: only the real Broadcaster refuses that, with broadcast.ErrUndeclared. A test that should catch it runs the real core, on a Hub.

To run several apps as replicas, give each the same Hub's backend under a name and select it with mode. Each app runs broadcast's runner, so the apps exchange broadcasts through the real core: framing, origins, per-topic ordering, queues, codecs, the refusal of a topic no subscriber in the app subscribes to, and the drop of a sender's own echo, which the Hub always delivers. Replicas of one service subscribe to the topics they broadcast, so each app lists the subscribers.

```go
hub := broadcasttest.NewHub()

replica := func() fx.Option {
	return fx.Options(
		broadcast.Module,
		broadcast.ProvideRunner(),
		fx.Supply(broadcast.Config{Mode: "memory"}),
		broadcast.ProvideBackend("memory", hub.Backend),
		cacheModule,
	)
}
```

Start each app, run its runners (kernelrun.Run does, or a test can call the runner's Func), and wait for Receiver.Check to pass before broadcasting: a frame published before an app's receiver opened never reaches it, as in production. Apps on different Hubs never see each other's broadcasts.
