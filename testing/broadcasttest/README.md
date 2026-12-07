# testing/broadcasttest

Test doubles for code that uses [broadcast](../../broadcast/README.md): a spy that records what the code under test broadcasts, and an in-memory hub that links several apps in one test as replicas of one service, through broadcast's real core and without Redis or HTTP.

## Configuration

None. The doubles take no settings: an app on a hub selects its connector with broadcast's own mode, as production does.

## Exported Members

| Name | Description |
|------|-------------|
| Spy | A broadcast.Sender that records every broadcast's topic and value, in order, and fails each with the error SetError set until it's cleared. The zero Spy records and succeeds. Safe for concurrent use. |
| Spy.Broadcast | Records the topic and value, and returns the error SetError set, if any. A failed broadcast is recorded too. |
| Spy.Calls | Every broadcast recorded so far, in order. |
| Spy.SetError | Makes every later broadcast fail with an error; nil clears it. |
| Call | One recorded broadcast: Topic and Value. |
| Hub | An in-memory transport whose connectors all reach each other, so apps that register one act as replicas. Delivers each frame, before Publish returns, to every subscription on its topic, the sender's own included, so the core's echo drop runs. Safe for concurrent use. |
| NewHub | Returns an empty Hub. |
| Hub.Connector | Returns a connector on the Hub, for broadcast.ProvideConnector. |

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

Swap the Spy in for the app's broadcaster with fx.Decorate, keeping the rest of the app's wiring:

```go
spy := &broadcasttest.Spy{}

app := fxtest.New(t,
	broadcast.Module,
	fx.Supply(broadcast.Config{Mode: "local"}),
	cacheModule,
	fx.Decorate(func(broadcast.Sender) broadcast.Sender { return spy }),
)
```

To run several apps as replicas, give each the same Hub's connector under a name and select it with mode. Each app runs broadcast's runner, so the apps exchange broadcasts through the real core: framing, origins, per-topic ordering, queues, codecs, and the drop of a sender's own echo, which the Hub always delivers.

```go
hub := broadcasttest.NewHub()

replica := func() fx.Option {
	return fx.Options(
		broadcast.Module,
		broadcast.ProvideRunner(),
		fx.Supply(broadcast.Config{Mode: "memory"}),
		broadcast.ProvideConnector("memory", hub.Connector),
		cacheModule,
	)
}
```

Start each app, run its runners (kernelrun.Run does, or a test can call the runner's Func), and wait for Receiver.Check to pass before broadcasting: a frame published before an app's receiver opened never reaches it, as in production. Apps on different Hubs never see each other's broadcasts.
