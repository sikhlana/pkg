# testing/queuetest

Test doubles for code that uses [queue](../../queue/README.md): a spy that records what the code under test sends, and an in-memory hub that links several apps in one test as services on one broker, through queue's real core and policy and without RabbitMQ.

## Configuration

None. The doubles take no settings: an app on a hub selects its connector with queue's own mode, as production does.

## Exported Members

| Name | Description |
|------|-------------|
| Spy | A queue.Sender that records every send's queue and value, in order, and fails each with the error SetError set until it's cleared. The zero Spy records and succeeds. Safe for concurrent use. |
| Spy.Send | Records the queue and value, and returns the error SetError set, if any. A failed send is recorded too. Send options are ignored. |
| Spy.Calls | Every send recorded so far, in order. |
| Spy.SetError | Makes every later send fail with an error; nil clears it. |
| Call | One recorded send: Queue and Value. |
| Hub | An alias of queue.Memory: an in-memory broker whose connectors all reach the same queues, so apps that register one act as services on one broker. Its zero value is ready to use; safe for concurrent use; separate Hubs share nothing. Its methods are queue.Memory's: Connector for queue.ProvideConnector, and DeadLetters for the messages dead-lettered on a queue so far. |

## Usage

### Standalone

Hand the Spy to the code under test wherever it takes a queue.Sender, then read what it sent:

```go
spy := &queuetest.Spy{}
checkout := NewCheckout(spy)

require.NoError(t, checkout.Place(t.Context(), order))
assert.Equal(t, []queuetest.Call{{Queue: "orders", Value: order}}, spy.Calls())
```

To test how the code handles a send that fails, set an error first; sends fail with it, and are still recorded, until SetError(nil):

```go
spy.SetError(queue.ErrNoRoute)
```

### With fx

Swap the Spy in for the app's producer with fx.Decorate, keeping the rest of the app's wiring. The decorator takes no Sender, so the real Producer is never built and the configured connector never opens, whatever the mode:

```go
spy := &queuetest.Spy{}

app := fxtest.New(t,
	queue.Module,
	fx.Supply(queue.Config{Mode: "local"}),
	checkoutModule,
	fx.Decorate(func() queue.Sender { return spy }),
)
```

To run several apps as services, give each the same Hub's connector under a name and select it with mode. The consuming app lists queue's runner and its handlers, so the apps exchange messages through the real core: codecs, retries with their backoff, timeouts, dead letters and the attempt count.

```go
hub := &queuetest.Hub{}

service := func(opts ...fx.Option) fx.Option {
	return fx.Options(
		queue.Module,
		fx.Supply(queue.Config{Mode: "memory"}),
		queue.ProvideConnector("memory", hub.Connector),
		fx.Options(opts...),
	)
}

// The consuming service:
service(queue.ProvideRunner(), fulfilmentModule)
```

Start the consuming app first, run its runners (kernelrun.Run does, or a test can call the runner's Func), and wait for Worker.Check to pass before sending: a send succeeds only while some app's worker receives the queue, and fails with queue.ErrNoRoute otherwise, as on a broker with no such queue. Then assert on what the handler did, or on what it gave up on:

```go
require.Eventually(t, func() bool { return len(hub.DeadLetters("orders")) == 1 }, 5*time.Second, 10*time.Millisecond)
```

Apps on different Hubs never see each other's messages.
