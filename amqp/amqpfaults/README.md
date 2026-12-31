# amqp/amqpfaults

Turns AMQP 0-9-1 channel and connection exceptions, and messages the broker returns as unroutable, into faults: each common reply code matches a named sentinel with `errors.Is`, carries the [faults](../../faults/README.md) category that says how to retry it, and has a message that never carries the broker's reason text, which names queues, exchanges and virtual hosts. amqp091-go's error stays in the chain, so existing matches on it keep working.

## Configuration

None. `amqpfaults` is a set of plain functions and sentinels with nothing for an operator to set.

## Exported Members

| Name | Description |
|------|-------------|
| From | Turns an error into an \*Error when its chain holds amqp.ErrClosed, matched by identity, or an \*amqp.Error with a mapped reply code. Returns nil for nil and for the nil \*amqp.Error that NotifyClose yields after a normal close, and any other error as it is, including one whose chain already holds an \*Error. |
| FromReturn | Turns a message the broker returned into an \*Error, always: ErrNoRoute for reply code 312, and for any other code a fault in the unknown category that matches no sentinel. Its Unwrap is nil. |
| Code | Returns the reply code of the \*amqp.Error in an error's chain, mapped or not, or an empty string without one or for a nil one. Gives 504 for amqp.ErrClosed. |
| Error | An AMQP failure turned into a fault. It matches its code's sentinel, shared or this package's own, and unwraps to the error From was given. |
| Error.Error | The fault's message: the sentinel's text, or the category's name for an unmapped return, and the reply code, such as not found (AMQP 404). Never the broker's reason text. |
| Error.Is | Reports whether a target is the sentinel of the fault's code. An unmapped return matches no sentinel. |
| Error.Unwrap | Returns the error From was given, or nil for a fault FromReturn built. |
| Error.FaultCode | Returns the reply code, or CLOSED for amqp.ErrClosed. Implements faults.FaultCoder. |
| Error.Category | Returns the fault's faults.Category. Implements faults.Categorizer. |
| ErrConnectionForced | A connection the broker closed, such as on shutdown or an operator's request. |
| ErrInternalError | A broker that hit an internal error and closed the connection. |
| ErrClosed | amqp.ErrClosed: a call on a channel or connection that isn't open. |
| ErrResourceLocked | An exclusive queue held by another connection. The lock holds until that connection closes, so back off before retrying, despite the Contention category. |
| ErrResourceError | The broker's own resource error: it ran out of a resource it needed for the call. |
| ErrPreconditionFailed | A declare whose arguments differ from the existing entity's, or another call the broker's state forbids. |
| ErrContentTooLarge | A message body larger than the broker accepts, as brokers other than RabbitMQ report it. RabbitMQ closes the channel with 406 for an oversized message, which matches ErrPreconditionFailed instead. |
| ErrNotFound | A call naming a queue or exchange that doesn't exist. |
| ErrInvalidPath | A connection to a virtual host that doesn't exist, as brokers other than RabbitMQ report it. RabbitMQ refuses a missing virtual host with 530, which matches faults.ErrAccessDenied instead. |
| ErrNoRoute | A mandatory message returned because no queue was bound to take it. Given by FromReturn. |

The mapped codes. A sentinel written faults.Err... lives in [faults](../../faults/README.md), since other stores report the same failure; the rest live here:

| Sentinel | Code | Category |
|----------|------|----------|
| ErrConnectionForced | 320 | Unavailable |
| ErrInternalError | 541 | Unavailable |
| ErrClosed | amqp.ErrClosed, fault code CLOSED | Unavailable |
| ErrResourceLocked | 405 | Contention |
| ErrResourceError | 506 | Capacity |
| ErrPreconditionFailed | 406 | Constraint |
| ErrContentTooLarge | 311, from brokers other than RabbitMQ | Input |
| ErrNotFound | 404 | Missing |
| ErrInvalidPath | 402 | Missing |
| ErrNoRoute | 312, through FromReturn | Missing |
| faults.ErrAccessDenied | 403, 530 | Denied |

Any other code passes through unchanged. The protocol errors (501 to 505, 540) are client bugs, and 313 (no consumers) comes only from the immediate flag, which RabbitMQ doesn't support. amqp.ErrClosed is raised by the library itself with code 504, so it's matched by identity rather than by code: a server's 504 means the client misused a channel and passes through.

RabbitMQ also sends 406 for an unknown delivery tag, a consumer bug, and when a delivery's acknowledgement times out. ErrPreconditionFailed stays Constraint in both cases, since the same call won't succeed; a consumer that sees one reopens its channel.

amqp.ErrChannelMax, which amqp091-go raises when the connection's channel ids run out, is a client-side 504 too, but not ErrClosed, so it passes through unmapped.

A fault's code and `Code` differ only for amqp.ErrClosed: the fault's code is CLOSED, so a log line never confuses it with a server's 504, while `Code` reports the raw 504 it carries.

## Usage

### Standalone

Call `From` where the call is made, so the fault's message is the whole message and the caller's own context goes around it:

```go
_, err := ch.QueueDeclarePassive("orders", true, false, false, false, nil)

switch err := amqpfaults.From(err); {
case errors.Is(err, amqpfaults.ErrNotFound):
	return ErrQueueMissing
case err != nil:
	return fmt.Errorf("checking queue: %w", err)
}
```

Reconnect on a transient failure, and stop on a permanent one, from the category:

```go
if category, ok := faults.CategoryOf(err); ok && category.Transient() {
	return reconnect(ctx)
}

return err
```

amqp091-go's error is still in the chain for its reason, which names the broker's resources, so log it with care:

```go
if amqpErr, ok := errors.AsType[*amqp.Error](err); ok && amqpErr.Server {
	// the broker closed the channel
}
```

What amqp091-go's NotifyClose yields can go straight to `From`. After a normal close that's a nil \*amqp.Error, for which `From` returns nil:

```go
closes := conn.NotifyClose(make(chan *amqp.Error, 1))

return amqpfaults.From(<-closes)
```

A return isn't an error, so `FromReturn` turns one into a fault. go-rabbitmq's Return embeds amqp.Return, so pass its `Return` field:

```go
publisher.NotifyReturn(func(r rabbitmq.Return) {
	err := amqpfaults.FromReturn(r.Return)

	if errors.Is(err, amqpfaults.ErrNoRoute) {
		logger.Warn("message unroutable", slog.String("exchange", r.Exchange))
	}
})
```

A fault adds nothing to an HTTP problem: none of its methods is one httpproblem reads, so a fault returned unhandled from a handler renders as a plain 500. Which faults mean what to a client is the app's choice, per endpoint, with an error of its own that implements httpproblem's interfaces and wraps the fault.

### With fx

Nothing to wire: `amqpfaults` has no Module and holds no state. Call `From` and `FromReturn` beside the connection that [amqp/amqpclient](../amqpclient/README.md) provides.
