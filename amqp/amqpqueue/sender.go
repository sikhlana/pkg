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
	conn *rabbitmq.Conn
	pub  *rabbitmq.Publisher

	// shut is set once Close has begun, so a publish fails at once rather than waiting on a channel that won't come
	// back; closed tells the Backend the half has closed.
	shut      atomic.Bool
	closed    func()
	closeOnce sync.Once

	// cause is the exception the publisher's channel was last closed with, as go-rabbitmq reports it, and causes counts
	// them, so a publish can tell one that arrived while it ran.
	cause  atomic.Pointer[amqp.Error]
	causes atomic.Int64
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

	s := &sender{conn: conn}

	s.pub, err = rabbitmq.NewPublisher(conn,
		rabbitmq.WithPublisherOptionsConfirm,
		rabbitmq.WithPublisherOptionsLogger(&libraryLogger{logger: logger, closed: s.channelClosed}),
	)
	if err != nil {
		_ = conn.Close()

		return nil, fmt.Errorf("building publisher: %w", amqpfaults.From(err))
	}

	return s, nil
}

// Send publishes m, persistent and not mandatory, to the default exchange with the queue name as its routing key,
// carrying its ID, content type, a timestamp and its metadata as headers, and returns once the broker confirms it. A
// queue that doesn't exist can't be told apart: the broker confirms the message and drops it.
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

// Close closes the publisher and the connection, once; later calls do nothing.
func (s *sender) Close(context.Context) error {
	var err error

	s.closeOnce.Do(func() {
		s.shut.Store(true)
		s.pub.Close()

		if closeErr := s.conn.Close(); closeErr != nil {
			err = fmt.Errorf("closing connection: %w", closeErr)
		}

		s.closed()
	})

	return err
}

// publishRetryDelay is how long publish waits before trying again on a channel that's reconnecting.
const publishRetryDelay = 100 * time.Millisecond

// publish publishes p to routingKey on the default exchange and waits for the broker's confirm. A failure that may
// pass, retryable says which, is tried again every publishRetryDelay until ctx ends, when the last failure is
// returned, with the exception the channel was last closed with while it ran: ErrNacked when the broker kept refusing
// the message. A channel closed meanwhile with an exception retrying can't fix, such as 403 when the user may not
// write to the default exchange, fails it at once with that exception, through amqpfaults. It fails at once with
// ErrSendNotOpen once the send half has closed.
func (s *sender) publish(ctx context.Context, routingKey string, p publishing) error {
	since := s.causes.Load()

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

		if cause := s.causeSince(since); cause != nil {
			if c, ok := faults.CategoryOf(cause); ok && c != faults.Unknown && !c.Transient() {
				return fmt.Errorf("publishing: %w", cause)
			}
		}
	}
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

// publishOnce publishes p once and waits for its confirm.
func (s *sender) publishOnce(ctx context.Context, routingKey string, p publishing) error {
	confirms, err := s.pub.PublishWithDeferredConfirmWithContext(ctx, p.body, []string{routingKey},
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
		return fmt.Errorf("publishing: %w", amqpfaults.From(err))
	}

	return confirmed(ctx, confirms)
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
