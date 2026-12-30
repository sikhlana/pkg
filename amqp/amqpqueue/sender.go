package amqpqueue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"sync"
	"sync/atomic"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/wagslane/go-rabbitmq"

	"go.saifmahmud.name/pkg/amqp/amqpclient"
	"go.saifmahmud.name/pkg/amqp/amqpfaults"
	"go.saifmahmud.name/pkg/faults"
	"go.saifmahmud.name/pkg/queue"
)

// sender is the amqp backend's send half: a connection and a publisher in confirm mode on it, which every send and
// every republish goes through.
type sender struct {
	conn   *rabbitmq.Conn
	logger *slog.Logger

	// pub is the publisher in use. renew replaces it, one replacement at a time while renewing is set.
	pub      atomic.Pointer[rabbitmq.Publisher]
	renewing atomic.Bool

	// writing holds an element while a publish is being written to the connection, one at a time.
	writing chan struct{}

	// alone holds an element while a publish runs on a channel of its own, one at a time.
	alone chan struct{}

	// shut is set once Close has begun, so a publish fails at once rather than waiting on a channel that won't come
	// back; closed tells the Backend the half has closed.
	shut      atomic.Bool
	closed    func()
	closeOnce sync.Once

	// cause is the exception the publisher's channel was last closed with, as go-rabbitmq reports it, and causes counts
	// them, so a publish can tell one that arrived while it ran.
	cause  atomic.Pointer[amqp.Error]
	causes atomic.Int64

	// unblocked is what causes counted before the last publish go-rabbitmq didn't refuse as blocked. A refusal once
	// causes has moved past it may outlive the connection the broker blocked.
	unblocked atomic.Int64
}

// publishing is a message as it's published: the properties a send sets and a republish keeps. A republish also
// keeps a message's other producer-set properties, from another producer say, all but user-id, which the broker checks
// against the publishing connection's user.
type publishing struct {
	id          string
	contentType string
	timestamp   time.Time
	headers     rabbitmq.Table
	body        []byte

	contentEncoding string
	correlationID   string
	replyTo         string
	messageType     string
	appID           string
	priority        uint8
}

// newSender builds the queue-send connection for cfg through provider, at amqpclient's default developer settings, and
// a confirming publisher on it.
func newSender(provider amqpclient.Provider, cfg amqpclient.Config, logger *slog.Logger) (*sender, error) {
	conn, err := provider(amqpclient.Spec{Config: cfg}, amqpclient.WithName("queue-send"))
	if err != nil {
		return nil, fmt.Errorf("building connection: %w", err)
	}

	s := &sender{conn: conn, logger: logger, writing: make(chan struct{}, 1), alone: make(chan struct{}, 1)}

	pub, err := s.newPublisher(s.channelClosed)
	if err != nil {
		_ = conn.Close()

		return nil, err
	}

	s.pub.Store(pub)

	return s, nil
}

// Send publishes m, persistent and not mandatory, to the default exchange with the queue name as its routing key,
// carrying its ID, content type, a timestamp and its metadata as headers, and returns once the broker confirms it. A
// queue that doesn't exist can't be told apart: the broker confirms the message and drops it. Once ctx ends it returns
// an error, even while the broker doesn't read the connection; the message may still be sent then, and m.Body read, so
// the caller mustn't reuse it.
func (s *sender) Send(ctx context.Context, name string, m queue.Message) error {
	headers := rabbitmq.Table{}

	for k, v := range m.Metadata {
		headers[k] = v
	}

	return s.publish(ctx, name, publishing{
		id:          m.ID,
		contentType: m.ContentType,
		timestamp:   time.Now(),
		headers:     headers,
		body:        m.Body,
	})
}

// Close closes the publisher and the connection, once; later calls do nothing. When ctx ends first it returns, leaving
// them to finish in the background.
func (s *sender) Close(ctx context.Context) error {
	var err error

	s.closeOnce.Do(func() {
		s.shut.Store(true)
		s.closed()

		err = closeHalf(ctx, func() error {
			s.pub.Load().Close()

			return s.conn.Close()
		})
	})

	return err
}

// newPublisher builds a publisher in confirm mode on a channel of its own on the connection, handing closed each
// exception that closes the channel.
func (s *sender) newPublisher(closed func(err *amqp.Error)) (*rabbitmq.Publisher, error) {
	pub, err := rabbitmq.NewPublisher(s.conn,
		rabbitmq.WithPublisherOptionsConfirm,
		rabbitmq.WithPublisherOptionsLogger(&libraryLogger{logger: s.logger, closed: closed}),
	)
	if err != nil {
		return nil, fmt.Errorf("building publisher: %w", amqpfaults.From(err))
	}

	return pub, nil
}

// renew replaces the publisher with a new one on the same connection, which starts unblocked. go-rabbitmq lifts a
// publisher's block only when the broker says so, and a broker that drops the connection it blocked never does, so the
// publisher would refuse every publish on the next connection too. While the broker does block the connection it
// answers nothing on it, so renew waits there: call it on its own goroutine. When it fails, as it does until the
// connection is back, the next refused publish starts it again.
func (s *sender) renew() {
	defer s.renewing.Store(false)

	pub, err := s.newPublisher(s.channelClosed)
	if err != nil {
		return
	}

	s.pub.Swap(pub).Close()

	// Close may have closed the old publisher rather than this one. Closing one twice does nothing.
	if s.shut.Load() {
		pub.Close()
	}
}

// publishRetryDelay is how long publish waits before trying again on a channel that's reconnecting.
const publishRetryDelay = 100 * time.Millisecond

// publish publishes p to routingKey on the default exchange and waits for the broker's confirm. A failure that may
// pass, retryable says which, is tried again every publishRetryDelay until ctx ends, when the last failure is
// returned, with the exception the channel was last closed with while it ran: ErrNacked when the broker kept refusing
// the message. When the channel was closed meanwhile with an exception retrying can't fix, such as 406 for a message
// over the broker's size limit, any publish on it may be the cause, so p is tried again on a channel of its own, and
// fails at once with the exception that closes that one, through amqpfaults. It fails at once with ErrSendNotOpen once
// the send half has closed.
func (s *sender) publish(ctx context.Context, routingKey string, p publishing) error {
	since := s.causes.Load()
	seen := since

	for {
		if s.shut.Load() {
			return ErrSendNotOpen
		}

		err := s.publishOnce(ctx, routingKey, p)

		if err == nil || !retryable(err) {
			return err
		}

		select {
		case <-ctx.Done():
			if cause := s.causeSince(since); cause != nil {
				return fmt.Errorf("%w: channel closed with: %w", err, cause)
			}

			return err
		case <-time.After(publishRetryDelay):
		}

		if permanent(s.causeSince(seen)) {
			seen = s.causes.Load()

			err = s.publishAlone(ctx, routingKey, p)

			if err == nil || !retryable(err) {
				return err
			}
		}
	}
}

// publishAlone publishes p on a channel of its own and waits for its confirm, until ctx ends. It fails with the
// exception that closes the channel when retrying can't fix it, which can only be p's own. The other publishes hit by
// the same exception wait their turn, so however many there are, they open one channel at a time. go-rabbitmq reopens
// the shared channel only after its reconnect interval, and this doesn't wait for that.
func (s *sender) publishAlone(ctx context.Context, routingKey string, p publishing) error {
	select {
	case s.alone <- struct{}{}:
	case <-ctx.Done():
		return fmt.Errorf("publishing: %w", ctx.Err())
	}

	done := make(chan error, 1)

	// Opening the channel takes no context either, and waits while the broker blocks the connection.
	go func() {
		defer func() { <-s.alone }()

		done <- s.publishOnItsOwnChannel(ctx, routingKey, p)
	}()

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return fmt.Errorf("publishing: %w", ctx.Err())
	}
}

// publishOnItsOwnChannel opens a channel, publishes p on it, waits for its confirm and closes the channel.
func (s *sender) publishOnItsOwnChannel(ctx context.Context, routingKey string, p publishing) error {
	exceptions := make(chan *amqp.Error, 1)

	pub, err := s.newPublisher(func(e *amqp.Error) {
		select {
		case exceptions <- e:
		default:
		}
	})
	if err != nil {
		return err
	}

	defer pub.Close()

	confirms, err := p.write(ctx, pub, routingKey)
	if err == nil {
		err = confirmed(ctx, confirms)
	}

	if err == nil || !retryable(err) {
		return err
	}

	// The confirm fails as the channel closes, and go-rabbitmq reports the exception just after.
	select {
	case e := <-exceptions:
		if cause := amqpfaults.From(e); permanent(cause) {
			return fmt.Errorf("publishing: %w", cause)
		}
	case <-time.After(publishRetryDelay):
	}

	return err
}

// permanent reports whether cause is an exception that publishing again can't fix.
func permanent(cause error) bool {
	c, ok := faults.CategoryOf(cause)

	return ok && c != faults.Unknown && !c.Transient()
}

// channelClosed records the exception the publisher's channel was closed with.
func (s *sender) channelClosed(err *amqp.Error) {
	s.cause.Store(err)
	s.causes.Add(1)
}

// causeSince returns the exception the publisher's channel was last closed with, through amqpfaults, when it was closed
// since the count was since, and nil otherwise.
func (s *sender) causeSince(since int64) error {
	if s.causes.Load() == since {
		return nil
	}

	return amqpfaults.From(s.cause.Load())
}

// written is how writing a publish went: the confirms to wait for, or the failure.
type written struct {
	confirms []*amqp.DeferredConfirmation
	err      error
}

// publishOnce publishes p once and waits for its confirm, until ctx ends. A write to a connection the broker doesn't
// read, as under a memory alarm, blocks until it does or the connection ends, and amqp091 can't interrupt it. So the
// write runs on its own goroutine, and when ctx ends it's left to finish there, still sending the message if it can.
// Publishes take turns to write, as amqp091 has them do on one channel anyway, so a blocked one keeps a single
// goroutine and body, and those behind it return when their own ctx ends.
func (s *sender) publishOnce(ctx context.Context, routingKey string, p publishing) error {
	select {
	case s.writing <- struct{}{}:
	case <-ctx.Done():
		return fmt.Errorf("waiting for an earlier publish to be written: %w", ctx.Err())
	}

	done := make(chan written, 1)

	go func() {
		defer func() { <-s.writing }()

		confirms, err := s.write(ctx, routingKey, p)

		done <- written{confirms: confirms, err: err}
	}()

	select {
	case w := <-done:
		if w.err != nil {
			return w.err
		}

		return confirmed(ctx, w.confirms)
	case <-ctx.Done():
		return fmt.Errorf("publishing: %w", ctx.Err())
	}
}

// write writes p to the publisher's connection. When the publisher refuses it as blocked and its channel has closed
// since it last didn't, it has the publisher renewed for the next try.
func (s *sender) write(
	ctx context.Context,
	routingKey string,
	p publishing,
) ([]*amqp.DeferredConfirmation, error) {
	causes := s.causes.Load()
	confirms, err := p.write(ctx, s.pub.Load(), routingKey)

	if !errors.Is(err, rabbitmq.ErrPublishBlocked) {
		s.unblocked.Store(causes)
	} else if s.unblocked.Load() != causes && s.renewing.CompareAndSwap(false, true) {
		go s.renew()
	}

	return confirms, err
}

// write writes p to pub's channel with routingKey, returning the confirms to wait for.
func (p publishing) write(
	ctx context.Context,
	pub *rabbitmq.Publisher,
	routingKey string,
) ([]*amqp.DeferredConfirmation, error) {
	confirms, err := pub.PublishWithDeferredConfirmWithContext(ctx, p.body, []string{routingKey},
		rabbitmq.WithPublishOptionsPersistentDelivery,
		rabbitmq.WithPublishOptionsContentType(p.contentType),
		rabbitmq.WithPublishOptionsMessageID(p.id),
		rabbitmq.WithPublishOptionsTimestamp(p.timestamp),
		rabbitmq.WithPublishOptionsHeaders(maps.Clone(p.headers)),
		rabbitmq.WithPublishOptionsContentEncoding(p.contentEncoding),
		rabbitmq.WithPublishOptionsCorrelationID(p.correlationID),
		rabbitmq.WithPublishOptionsReplyTo(p.replyTo),
		rabbitmq.WithPublishOptionsType(p.messageType),
		rabbitmq.WithPublishOptionsAppID(p.appID),
		rabbitmq.WithPublishOptionsPriority(p.priority),
	)
	if err != nil {
		return nil, fmt.Errorf("publishing: %w", amqpfaults.From(err))
	}

	return confirms, nil
}

// confirmed waits for every confirm, failing with ErrNacked for a negative one and with ErrUnconfirmed for a missing
// one: go-rabbitmq installs a reconnected channel before it turns confirm mode back on, and a publish on a channel not
// in confirm mode gives no confirmation, so the message went out unconfirmed.
func confirmed(ctx context.Context, confirms []*amqp.DeferredConfirmation) error {
	for _, c := range confirms {
		if c == nil {
			return ErrUnconfirmed
		}

		acked, err := c.WaitContext(ctx)
		if err != nil {
			return fmt.Errorf("waiting for confirm: %w", amqpfaults.From(err))
		}

		if !acked {
			return ErrNacked
		}
	}

	return nil
}

// retryable reports whether a publish's failure may pass if the message is published again: the publisher's channel
// closed and reconnecting, publishing paused while the broker blocks the connection or slows the channel, or a
// negative or missing confirmation. amqp091 resolves the confirms outstanding when a channel shuts down as negative
// ones, which can't be told apart from the broker's own basic.nack, and a publish on a channel whose confirm mode isn't
// back on yet after a reconnect gives none, so both are tried again: a copy the broker did take is a duplicate, which
// at-least-once allows.
func retryable(err error) bool {
	return errors.Is(err, amqp.ErrClosed) ||
		errors.Is(err, rabbitmq.ErrPublishBlocked) ||
		errors.Is(err, rabbitmq.ErrPublishFlowPaused) ||
		errors.Is(err, ErrNacked) ||
		errors.Is(err, ErrUnconfirmed)
}
