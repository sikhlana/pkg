package amqpqueue

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/wagslane/go-rabbitmq"

	"go.saifmahmud.name/pkg/amqp/amqpfaults"
	"go.saifmahmud.name/pkg/queue"
)

// Headers the backend reads and writes.
const (
	// attemptHeader holds the attempts a republished message has used, as the backend counts them.
	attemptHeader = "x-attempt"

	// reasonHeader holds why a dead letter was dead-lettered.
	reasonHeader = "x-dead-letter-reason"
)

// delivery is one delivery from a receiver.
type delivery struct {
	r       *receiver
	d       rabbitmq.Delivery
	msg     queue.Message
	attempt int
}

// newDelivery wraps d, reading its message and attempt number from its properties and headers.
func newDelivery(r *receiver, d rabbitmq.Delivery) *delivery {
	metadata := map[string]string{}

	for k, v := range d.Headers {
		if s, ok := v.(string); ok && !brokerHeader(k) {
			metadata[k] = s
		}
	}

	return &delivery{
		r: r,
		d: d,
		msg: queue.Message{
			ID:          d.MessageId,
			ContentType: d.ContentType,
			Metadata:    metadata,
			Body:        d.Body,
		},
		attempt: attemptOf(d.Headers),
	}
}

// Message returns the delivered message.
func (d *delivery) Message() queue.Message {
	return d.msg
}

// Attempt returns one plus the attempts the backend's republishes recorded, plus the broker's redeliveries of this
// copy after a lost channel or connection.
func (d *delivery) Attempt() int {
	return d.attempt
}

// Ack acknowledges the delivery, failing with queue.ErrLeaseLost when its channel has closed.
func (d *delivery) Ack(context.Context) error {
	if err := d.d.Ack(false); err != nil {
		return settleError("acknowledging", err)
	}

	return nil
}

// Retry republishes the message to its queue's retry queue for the shortest tier at or above after, or the longest,
// as the next attempt, then acknowledges the delivery. A zero after republishes it straight to the queue.
func (d *delivery) Retry(ctx context.Context, after time.Duration) error {
	target := d.r.name

	if after > 0 {
		target = d.r.name + ".retry." + strconv.FormatInt(int64(d.r.tier(after)/time.Second), 10)
	}

	return d.republish(ctx, target, d.attempt, "")
}

// Release republishes the message straight to its queue, recording one attempt fewer than this one so the next
// delivery reports the same attempt number, then acknowledges the delivery.
func (d *delivery) Release(ctx context.Context) error {
	return d.republish(ctx, d.r.name, d.attempt-1, "")
}

// DeadLetter republishes the message to its queue's dead-letter queue with reason, then acknowledges the delivery.
func (d *delivery) DeadLetter(ctx context.Context, reason string) error {
	return d.republish(ctx, d.r.name+".dlq", d.attempt, reason)
}

// republish publishes the message to target through the send half, keeping its properties but user-id, which the broker
// checks against the send half's user, with attempts recorded and
// reason when it's set, and the headers brokerHeader names dropped, then acknowledges the delivery once the broker has
// confirmed the copy. It fails with queue.ErrLeaseLost, publishing nothing, when the delivery's channel has already
// closed, since the broker has requeued the original and a copy would make two. When the copy can't be published, it
// hands the delivery back to the queue with basic.reject, so it doesn't hold a prefetch slot and its next delivery
// counts as a redelivery, so a settlement that keeps failing still uses up attempts; then it returns the failure.
func (d *delivery) republish(ctx context.Context, target string, attempts int, reason string) error {
	if d.channelClosed() {
		return settleError("republishing", amqp.ErrClosed)
	}

	headers := rabbitmq.Table{}

	for k, v := range d.d.Headers {
		if !brokerHeader(k) {
			headers[k] = v
		}
	}

	headers[attemptHeader] = int64(attempts)

	if reason != "" {
		headers[reasonHeader] = reason
	}

	err := d.r.sender.publish(ctx, target, publishing{
		id:              d.d.MessageId,
		contentType:     d.d.ContentType,
		timestamp:       d.d.Timestamp,
		headers:         headers,
		body:            d.d.Body,
		contentEncoding: d.d.ContentEncoding,
		correlationID:   d.d.CorrelationId,
		replyTo:         d.d.ReplyTo,
		messageType:     d.d.Type,
		appID:           d.d.AppId,
		priority:        d.d.Priority,
	})
	if err != nil {
		err = fmt.Errorf("republishing to %q: %w", target, err)

		if rejectErr := d.d.Reject(true); rejectErr != nil {
			return errors.Join(err, settleError("handing back", rejectErr))
		}

		return err
	}

	return d.Ack(ctx)
}

// channelClosed reports whether the channel the delivery arrived on has closed.
func (d *delivery) channelClosed() bool {
	return d.d.Acknowledger.(*amqp.Channel).IsClosed() //nolint:errcheck,forcetypeassert // go-rabbitmq's deliveries carry their channel.
}

// brokerHeader reports whether key is a header a republish drops or rewrites: one the broker or a previous settlement
// wrote, which are the delivery counts, the dead-letter history, and the backend's attempt count and reason, or CC,
// which would have the broker route the copy to every queue the producer named as well.
func brokerHeader(key string) bool {
	switch key {
	case "x-delivery-count", "x-acquired-count", "x-death", attemptHeader, reasonHeader, "CC":
		return true
	default:
		return strings.HasPrefix(key, "x-first-death-") || strings.HasPrefix(key, "x-last-death-")
	}
}

// attemptOf returns the attempt a delivery with headers is: one, plus the backend's recorded attempts, plus the
// broker's redeliveries of the copy after a crash or a lost channel, from x-delivery-count. x-acquired-count isn't
// read: RabbitMQ raises it for every assignment, a requeue on stop included, which must not use up an attempt.
func attemptOf(headers amqp.Table) int {
	return 1 + intOf(headers[attemptHeader]) + intOf(headers["x-delivery-count"])
}

// intOf returns v as an int when it's one of the integer types a header decodes to, and zero otherwise.
func intOf(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int8:
		return int(n)
	case int16:
		return int(n)
	case int32:
		return int(n)
	case int64:
		return int(n)
	case uint8:
		return int(n)
	case uint16:
		return int(n)
	case uint32:
		return int(n)
	default:
		return 0
	}
}

// settleError wraps a failed settlement's err, as queue.ErrLeaseLost when the delivery's channel has closed, so the
// broker has requeued the message.
func settleError(op string, err error) error {
	if errors.Is(err, amqp.ErrClosed) {
		return fmt.Errorf("%s: %w: %w", op, queue.ErrLeaseLost, amqpfaults.From(err))
	}

	return fmt.Errorf("%s: %w", op, amqpfaults.From(err))
}
