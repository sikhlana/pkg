# testing/queuetest

Test doubles for code that uses [queue](../../queue/README.md): a spy that records what the code under test sends, and an in-memory hub that links several apps in one test as services on one broker, through queue's real core and policy and without RabbitMQ.

## Configuration

None. The doubles take no settings: an app on a hub selects its backend with queue's own mode, as production does.

## Exported Members

| Name | Description |
|------|-------------|
| Spy | A queue.Sender that records every send's queue and value, in order, and fails each with the error SetError set until it's cleared. The zero Spy records and succeeds. Takes any queue name, declared or not. Safe for concurrent use. |
| Spy.Send | Records the queue and value, and returns the error SetError set, if any. A failed send is recorded too. Send options are ignored. |
| Spy.Calls | Every send recorded so far, in order. |
| Spy.SetError | Makes every later send fail with an error; nil clears it. |
| Call | One recorded send: Queue and Value. |
| Hub | An alias of queue.Memory: an in-memory broker whose backends all reach the same queues, so apps that register one act as services on one broker. Its zero value is ready to use; safe for concurrent use; separate Hubs share nothing. Its methods are queue.Memory's: Backend for queue.ProvideBackend, and DeadLetters for the messages dead-lettered on a queue so far. |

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

Swap the Spy in for the app's producer with fx.Decorate, keeping the rest of the app's wiring. The decorator takes no Sender, so the real Producer is never built and the configured backend never opens, whatever the mode. queue.Module still selects a backend while the app is built, so the app lists one, such as queue.ProvideLocal():

```go
spy := &queuetest.Spy{}

app := fxtest.New(t,
	queue.Module,
	queue.ProvideLocal(),
	fx.Supply(queue.Config{}),
	checkoutModule,
	fx.Decorate(func() queue.Sender { return spy }),
)
```

**The Spy takes undeclared queues.** It records a send to any queue name, so it doesn't catch a queue the app sends to but never declares with queue.DeclareQueue or a handler: only the real Producer refuses that, with queue.ErrUndeclared. A test that should catch it runs the real Producer, on a Hub.

To run several apps as services, give each the same Hub's backend under a name and select it with mode. The consuming app lists queue's runner and its handlers, and an app that only sends declares the queues it sends to with queue.DeclareQueue, as in production, so the apps exchange messages through the real core: declared queues, codecs, retries with their backoff, timeouts, dead letters and the attempt count. The policy comes from each app's queue.Settings and its handlers' queue.WithPolicy, as in production; a test shortens the waits through them.

```go
hub := &queuetest.Hub{}

service := func(opts ...fx.Option) fx.Option {
	return fx.Options(
		queue.Module,
		fx.Supply(queue.Config{Mode: "memory"}),
		queue.ProvideBackend("memory", hub.Backend),
		fx.Options(opts...),
	)
}

// The consuming service, whose handlers declare the queues they handle:
service(queue.ProvideRunner(), fulfilmentModule)

// The sending service:
service(queue.DeclareQueue("orders"), checkoutModule)
```

Start the consuming app first, run its runners (kernelrun.Run does, or a test can call the runner's Func), and wait for Worker.Check to pass before sending: a send succeeds only while some app's worker receives the queue, and fails with queue.ErrNoRoute otherwise, as on a broker with no such queue. Then assert on what the handler did, or on what it gave up on:

```go
require.Eventually(t, func() bool { return len(hub.DeadLetters("orders")) == 1 }, 5*time.Second, 10*time.Millisecond)
```

Apps on different Hubs never see each other's messages.
