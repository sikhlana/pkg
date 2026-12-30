package amqpqueue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/wagslane/go-rabbitmq"

	"go.saifmahmud.name/pkg/amqp/amqpclient"
	"go.saifmahmud.name/pkg/amqp/amqpfaults"
	"go.saifmahmud.name/pkg/queue"
)

// defaultConsumerTimeoutMargin is added to twice the worker's hold on a message for the consumer timeout RabbitMQ
// applies, so the broker never takes back a message a winding-down attempt still settles.
const defaultConsumerTimeoutMargin = time.Minute

// receiverParams is newReceiver's input.
type receiverParams struct {
	provider amqpclient.Provider
	client   amqpclient.Config
	tiers    []time.Duration
	name     string
	opts     queue.ReceiveOptions
	margin   time.Duration
	sender   *sender
	logger   *slog.Logger
}

// receiver is the amqp backend's receiving half for one queue: a connection and a consumer on it whose handler hands
// each delivery to a Receive and leaves its settlement to the worker. go-rabbitmq resumes the consumer on a new channel
// when its channel closes or the broker cancels it, past its consumer timeout say.
type receiver struct {
	name        string
	conn        *rabbitmq.Conn
	sender      *sender
	tiers       []time.Duration
	logger      *slog.Logger
	concurrency int
	timeout     int64
	deliveries  chan rabbitmq.Delivery
	done        chan struct{}
	closeOnce   sync.Once

	// capped is set once a retry delay beyond the longest tier has been logged.
	capped atomic.Bool

	consumer *rabbitmq.Consumer

	mu sync.Mutex

	// channel is the channel the consumer's latest delivery arrived on, and tag the consumer's tag on it: go-rabbitmq
	// exposes neither otherwise. channelClosed is ready once channel has closed. cancelled is the channel the consumer
	// was last cancelled on by the receiver itself.
	channel       *amqp.Channel
	channelClosed <-chan *amqp.Error
	tag           string
	cancelled     *amqp.Channel

	// cancelDone closes once the consumer's cancel on the cancelled channel has completed, so no handler hands a
	// delivery back before the broker has stopped sending to the consumer, which would deliver it straight back.
	cancelDone chan struct{}
}

// newReceiver builds the queue-receive connection and starts a consumer on p.name that declares nothing, returning once
// it consumes, or with the broker's error when it can't, such as for a queue that doesn't exist.
func newReceiver(ctx context.Context, p receiverParams) (*receiver, error) {
	conn, err := p.provider(amqpclient.Spec{Config: p.client}, amqpclient.WithName("queue-receive"))
	if err != nil {
		return nil, fmt.Errorf("building connection: %w", err)
	}

	r := &receiver{
		name:        p.name,
		conn:        conn,
		sender:      p.sender,
		tiers:       p.tiers,
		logger:      p.logger,
		concurrency: p.opts.Concurrency,
		// Twice the hold: the broker counts from when it sends a message, and one sent after a dropped channel can wait
		// for a worker still holding the message the drop took back.
		timeout:    (2*p.opts.HandlerTimeout + p.margin).Milliseconds(),
		deliveries: make(chan rabbitmq.Delivery),
		done:       make(chan struct{}),
	}

	r.consumer, err = r.start(ctx)
	if err != nil {
		return nil, errors.Join(err, r.closeConnection())
	}

	return r, nil
}

// Receive returns the next delivery, waiting until ctx ends. It passes over one whose channel has closed, since the
// broker has taken it back and may have given it to another consumer.
func (r *receiver) Receive(ctx context.Context) (queue.Delivery, error) {
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case d := <-r.deliveries:
			if next := newDelivery(r, d); !next.channelClosed() {
				return next, nil
			}
		}
	}
}

// Close stops consuming and closes the connection. It cancels the consumer first, when a delivery has shown its
// channel, so the broker sends nothing more; a delivery go-rabbitmq hands over meanwhile goes back to the queue at
// once, without counting as a redelivery. One a stuck attempt still holds is redelivered by the broker when the
// connection closes, and its later settlement fails with queue.ErrLeaseLost.
func (r *receiver) Close(ctx context.Context) error {
	var err error

	r.closeOnce.Do(func() {
		close(r.done)
		r.cancelConsumer()
		r.consumer.CloseWithContext(ctx)

		err = r.closeConnection()
	})

	return err
}

// start builds a consumer on the connection and runs it, returning once it consumes, or with its error.
func (r *receiver) start(ctx context.Context) (*rabbitmq.Consumer, error) {
	lib := &libraryLogger{logger: r.logger, started: make(chan struct{})}

	consumer, err := rabbitmq.NewConsumer(r.conn, r.name,
		rabbitmq.WithConsumerOptionsQueueNoDeclare,
		rabbitmq.WithConsumerOptionsConcurrency(r.concurrency),
		rabbitmq.WithConsumerOptionsQOSPrefetch(r.concurrency),
		rabbitmq.WithConsumerOptionsLogger(lib),
		func(o *rabbitmq.ConsumerOptions) {
			o.RabbitConsumerOptions.Args = rabbitmq.Table{"x-consumer-timeout": r.timeout}
		},
	)
	if err != nil {
		return nil, fmt.Errorf("building consumer: %w", amqpfaults.From(err))
	}

	ran := make(chan error, 1)

	go func() { ran <- consumer.Run(r.handle) }()

	select {
	case <-lib.started:
		return consumer, nil
	case err = <-ran:
		err = fmt.Errorf("consuming %q: %w", r.name, amqpfaults.From(err))
	case <-ctx.Done():
		err = fmt.Errorf("consuming %q: %w", r.name, ctx.Err())
	}

	consumer.CloseWithContext(context.WithoutCancel(ctx))

	return nil, err
}

// closeConnection closes the receiving half's connection.
func (r *receiver) closeConnection() error {
	if err := r.conn.Close(); err != nil {
		return fmt.Errorf("closing connection: %w", err)
	}

	return nil
}

// handle hands d to a Receive, leaving its settlement to the worker, or hands it back to the queue once the receiver
// has closed. It drops d when d's channel closes first, since the broker has taken it back. It hands d back itself,
// inside the handler, since go-rabbitmq waits only for handlers before closing the channel, and only after cancelling
// the consumer, so the broker doesn't deliver it straight back: a message still held when the channel closes counts as
// a redelivery, which RabbitMQ's basic.nack doesn't.
func (r *receiver) handle(d rabbitmq.Delivery) rabbitmq.Action {
	channelClosed := r.watch(d)

	select {
	case r.deliveries <- d:
	case <-channelClosed: //nolint:errcheck // go-rabbitmq logs the exception.
	case <-r.done:
		r.cancelConsumer()

		if err := d.Nack(false, true); err != nil {
			r.logger.LogAttrs(context.Background(), slog.LevelWarn, "handing back a queue message on close",
				slog.String("queue", r.name), slog.String("error", err.Error()))
		}
	}

	return rabbitmq.Manual
}

// watch records the channel and consumer tag d arrived through, for Close to cancel the consumer on, and returns a
// channel that's ready once d's channel has closed.
func (r *receiver) watch(d rabbitmq.Delivery) <-chan *amqp.Error {
	ch := d.Acknowledger.(*amqp.Channel) //nolint:errcheck,forcetypeassert // go-rabbitmq's deliveries carry their channel.

	r.mu.Lock()
	defer r.mu.Unlock()

	// Once per channel, since amqp091 keeps every listener until the channel closes. It sends the exception, when there
	// is one, and then closes the listener, so every delivery waiting on it learns.
	if ch != r.channel {
		r.channelClosed = ch.NotifyClose(make(chan *amqp.Error, 1))
	}

	r.channel, r.tag = ch, d.ConsumerTag

	return r.channelClosed
}

// cancelConsumer cancels the consumer on the channel its latest delivery showed, once per channel; a caller arriving
// while that cancel runs waits for it to complete. A channel that has closed since, go-rabbitmq having resumed the
// consumer on a new one that no delivery has shown yet, has nothing to cancel.
func (r *receiver) cancelConsumer() {
	r.mu.Lock()
	ch, tag := r.channel, r.tag

	if ch == nil {
		r.mu.Unlock()

		return
	}

	if ch == r.cancelled {
		done := r.cancelDone
		r.mu.Unlock()

		<-done

		return
	}

	done := make(chan struct{})
	r.cancelled, r.cancelDone = ch, done
	r.mu.Unlock()

	defer close(done)

	if ch.IsClosed() {
		return
	}

	if err := ch.Cancel(tag, false); err != nil && !errors.Is(err, amqp.ErrClosed) {
		r.logger.LogAttrs(context.Background(), slog.LevelWarn, "cancelling a queue consumer on close",
			slog.String("queue", r.name), slog.String("error", err.Error()))
	}
}

// tier returns the tier a retry after delay waits on: the shortest at or above it, or the longest, logged once per
// queue, when delay is longer than every tier.
func (r *receiver) tier(delay time.Duration) time.Duration {
	for _, t := range r.tiers {
		if t >= delay {
			return t
		}
	}

	longest := r.tiers[len(r.tiers)-1]

	if r.capped.CompareAndSwap(false, true) {
		r.logger.LogAttrs(context.Background(), slog.LevelWarn, "queue retry delay capped at the longest retry tier",
			slog.String("queue", r.name),
			slog.Duration("delay", delay),
			slog.Duration("tier", longest))
	}

	return longest
}
